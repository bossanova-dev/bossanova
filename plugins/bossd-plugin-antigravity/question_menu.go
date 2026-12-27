package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// agy's ask_question menu, as `tmux capture-pane -p` draws it in the live
// status region below the last rule (the captures under
// testdata/panes/askquestion):
//
//	Question 2/2: Which effects should the button have?
//
//	> 1. [x] Shadow (depth)
//	  2. [ ] Glow (light)
//	  3. Write-in...
//
//	  ↑/↓ Navigate · ← Back · space Toggle · enter Submit All · esc Skip
//	esc to cancel
//
// ">" marks the row the cursor is on. A call with several questions shows one
// at a time, counted in its first line. A several-choice question draws a box
// on each option; a single-choice question the menu went back to marks its
// choice "✓". Text wider than the pane wraps to the first column. Enter on
// "Write-in..." opens a "Your answer:" field under the rows, with the footer
// "enter Submit · esc Back".
//
// agy's approval menu draws in the same live status region
// (testdata/panes/question-create-file.txt) starting with the file, diff and
// reason lines rather than "Question i/N:", and is read as a "permission"
// question when parseAskMenu does not match.
var (
	askHeaderRe  = regexp.MustCompile(`^Question\s+([0-9]+)/([0-9]+):\s+(\S.*)$`)
	menuRowRe    = regexp.MustCompile(`^(>\s*)?([0-9]+)\.\s+(\S.*)$`)
	askBoxRe     = regexp.MustCompile(`^\[(.)\]\s+`)
	askWriteInRe = regexp.MustCompile(`^(?:\[.\]\s+|✓\s+)?Write-in\.\.\.(?:\s+(\S.*))?$`)
)

const (
	askAnswerLabel       = "Your answer:"
	askWriteInFooter     = "enter Submit · esc Back"
	askChosenMark        = "✓ "
	askQuestionKind      = "question"
	askStatusTailRows    = 2
	approvalQuestionKind = "permission"
	approvalIDPrefix     = "agy-approval-"
	noCursor             = -1
)

// menuRows are a menu's numbered rows, each unwrapped to one line.
type menuRows struct {
	labels []string
	// cursor is the index into labels of the row ">" marks, or noCursor.
	cursor int
}

// readMenuRows reads the rows numbered from 1 that lines hold. A line that is
// not the next row continues the row above it. before are the lines above the
// first row.
func readMenuRows(lines []string) (rows menuRows, before []string) {
	rows.cursor = noCursor
	for _, line := range lines {
		line = strings.TrimSpace(line)
		row := menuRowRe.FindStringSubmatch(line)
		switch {
		case row != nil && row[2] == strconv.Itoa(len(rows.labels)+1):
			if row[1] != "" {
				rows.cursor = len(rows.labels)
			}
			rows.labels = append(rows.labels, row[3])
		case len(rows.labels) == 0:
			before = append(before, line)
		default:
			rows.labels[len(rows.labels)-1] += " " + line
		}
	}
	return rows, before
}

type askMenu struct {
	number, count int
	question      *bossanovav1.ChatQuestion
	cursor        int
	// isWriteInOpen says the "Your answer:" field takes the keys.
	isWriteInOpen bool
}

// ReadQuestionMenu reads the ask_question or approval menu the pane shows. See
// the RPC in plugin.proto.
func (s *Server) ReadQuestionMenu(_ context.Context, req *bossanovav1.ReadQuestionMenuRequest) (*bossanovav1.ReadQuestionMenuResponse, error) {
	st := parsePane(req.GetPaneContent())
	if menu, ok := parseAskMenu(st.status); ok {
		return &bossanovav1.ReadQuestionMenuResponse{Question: menu.question}, nil
	}
	if menu, ok := parseApprovalMenu(st); ok {
		return &bossanovav1.ReadQuestionMenuResponse{Question: menu.question}, nil
	}
	return &bossanovav1.ReadQuestionMenuResponse{}, nil
}

func parseAskMenu(status []string) (askMenu, bool) {
	if len(status) < askStatusTailRows+2 {
		return askMenu{}, false
	}
	header := askHeaderRe.FindStringSubmatch(strings.TrimSpace(status[0]))
	footer := strings.TrimSpace(status[len(status)-askStatusTailRows])
	isMenuFooter := strings.HasPrefix(footer, menuNavigation) || footer == askWriteInFooter
	if header == nil || !isMenuFooter {
		return askMenu{}, false
	}
	menu := askMenu{question: &bossanovav1.ChatQuestion{Kind: askQuestionKind}}
	menu.number, _ = strconv.Atoi(header[1])
	menu.count, _ = strconv.Atoi(header[2])
	body := status[1 : len(status)-askStatusTailRows]
	for i, line := range body {
		if strings.TrimSpace(line) == askAnswerLabel {
			menu.isWriteInOpen = true
			menu.question.FreeText = joinTrimmed(body[i+1:])
			body = body[:i]
			break
		}
	}
	rows, more := readMenuRows(body)
	menu.cursor = rows.cursor
	for i, label := range rows.labels {
		menu.addRow(label, i == len(rows.labels)-1)
	}
	menu.describe(strings.Join(append([]string{header[3]}, more...), " "))
	return menu, len(menu.question.GetOptions()) > 0 && menu.number >= 1 && menu.number <= menu.count
}

func (m *askMenu) addRow(label string, isLast bool) {
	q := m.question
	if writeIn := askWriteInRe.FindStringSubmatch(label); isLast && writeIn != nil {
		q.HasFreeText = true
		if !m.isWriteInOpen {
			q.FreeText = writeIn[1]
		}
		return
	}
	index := uint32(len(q.Options))
	if box := askBoxRe.FindStringSubmatch(label); box != nil {
		q.IsMultiSelect = true
		label = label[len(box[0]):]
		if box[1] != " " {
			q.SelectedOptionIndexes = append(q.SelectedOptionIndexes, index)
		}
	} else if chosen, ok := strings.CutPrefix(label, askChosenMark); ok {
		label = chosen
		q.SelectedOptionIndexes = append(q.SelectedOptionIndexes, index)
	}
	q.Options = append(q.Options, label)
}

func (m *askMenu) describe(words string) {
	q := m.question
	q.Text = words
	q.Id = askQuestionID(words, q.GetOptions())
	q.IsAnswerable = m.cursor != noCursor && !m.isTypedInTerminal()
	if m.count > 1 {
		for i := 1; i <= m.count; i++ {
			q.Tabs = append(q.Tabs, &bossanovav1.ChatQuestionTab{Title: "Question " + strconv.Itoa(i), IsActive: i == m.number})
		}
	}
}

// isTypedInTerminal reports words standing in the open "Your answer:" field.
func (m *askMenu) isTypedInTerminal() bool {
	return m.isWriteInOpen && m.question.GetFreeText() != ""
}

func joinTrimmed(lines []string) string {
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, " ")
}

// squash drops the whitespace of s, so text reads the same however wide the
// pane wrapped it.
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

func squashedDigest(parts ...string) string {
	sum := sha256.New()
	for _, part := range parts {
		sum.Write([]byte(squash(part)))
		sum.Write([]byte{0})
	}
	return hex.EncodeToString(sum.Sum(nil))
}

func askQuestionID(words string, options []string) string {
	return "menu-" + squashedDigest(append([]string{words}, options...)...)[:16]
}

type approvalMenu struct {
	question *bossanovav1.ChatQuestion
	cursor   int
}

// parseApprovalMenu reads the menu agy asks an approval with: its title above
// the rule, what it wants to do, the question, and the numbered answers. A
// menu whose rule has scrolled away may be missing the top of what it asks to
// do, so it is shown as cut off and left to the terminal.
func parseApprovalMenu(st paneState) (approvalMenu, bool) {
	if !st.question || askHeaderRe.MatchString(strings.TrimSpace(st.status[0])) {
		return approvalMenu{}, false
	}
	first, footer := approvalRowBounds(st.status)
	if first <= 0 {
		return approvalMenu{}, false
	}
	rows, _ := readMenuRows(st.status[first:footer])
	text := strings.TrimSpace(st.status[first-1])
	detail := strings.Join(st.status[:first-1], "\n")
	isWhole := st.title != ""
	return approvalMenu{cursor: rows.cursor, question: &bossanovav1.ChatQuestion{
		Id:                approvalIDPrefix + squashedDigest(append([]string{st.title, detail, text}, rows.labels...)...),
		Kind:              approvalQuestionKind,
		Title:             st.title,
		Detail:            detail,
		IsDetailTruncated: !isWhole,
		Text:              text,
		Options:           rows.labels,
		IsAnswerable:      isWhole && rows.cursor != noCursor,
	}}, true
}

// approvalRowBounds finds the row numbered 1 nearest above the menu's footer,
// so a numbered list in what the menu asks about is not read as its answers.
func approvalRowBounds(status []string) (first, footer int) {
	footer = noCursor
	for i := len(status) - 1; i >= 0; i-- {
		line := strings.TrimSpace(status[i])
		if footer < 0 {
			if strings.HasPrefix(line, menuNavigation) {
				footer = i
			}
			continue
		}
		if row := menuRowRe.FindStringSubmatch(line); row != nil && row[2] == "1" {
			return i, footer
		}
	}
	return noCursor, footer
}
