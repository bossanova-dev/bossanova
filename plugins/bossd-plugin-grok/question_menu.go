package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// Grok's panels, as `tmux capture-pane -p` draws them (testdata/panes). A
// question:
//
//	┃  Which fruits?
//	┃
//	┃  1 [x] Apple  Red
//	┃  2 [ ] Pear   Green
//	┃  z [ ] Type your answer here
//
// draws "( )" for one choice and "[ ]" for several. A key selects its row: on
// one choice it answers at once, on several it ticks. "z" moves to the
// free-text row, which then reads "z (●) ❯ words". A call with several
// questions shows one at a time and does not say which.
//
// A permission prompt opens with "›" and numbers its rows with gaps:
//
//	┃  ›  Run the requested command
//	┃  │ python3 -c "print(1)"·
//	┃  ┆ --long-argument
//	┃  ←/→ widen/narrow scope · e edit pattern
//	┃
//	┃  Auto-review blocked this action: Deletes a path  Ctrl+F to expand
//	┃
//	┃  2 (●) Yes, proceed
//	┃  3 (○) No, reject (type to add feedback)
//	┃    (○) Yes, and don't ask again for anything (always-approve mode)
//
// The unnumbered row turns every later prompt off, so it is left out: that is a
// setting to change on purpose, not an answer to one command.
var (
	panelRowRe    = regexp.MustCompile(`^\s+([1-9a-z]) ([\[(])(.)[\])] (.*)$`)
	unnumberedRe  = regexp.MustCompile(`^\s+[\[(].[\])] `)
	permTitleRe   = regexp.MustCompile(`^\s+›\s+(\S.*)$`)
	permDetailRe  = regexp.MustCompile(`^\s+([│┆]) ?(.*)$`)
	permScopeRe   = regexp.MustCompile(`^\s+(?:[←→/]+ .*scope\b.*|e edit pattern)$`)
	permExpandRe  = regexp.MustCompile(`\s*(?:… )?Ctrl\+F to expand$`)
	labelGapRe    = regexp.MustCompile(`\s{2,}`)
	signInLinkRe  = regexp.MustCompile(`^https://[\w./?=&%-]+user_code=([\w-]+)$`)
	planKeysRe    = regexp.MustCompile(`^a approve · s request changes · q quit plan$`)
	planCommentRe = regexp.MustCompile(`^(?:enter request changes · )?tab plan · esc back$`)
)

const (
	freeTextKey         = "z"
	freeTextPlaceholder = "Type your answer here"
	rowUnselected       = "○ "

	kindQuestion   = "question"
	kindPermission = "permission"

	questionPrefix   = "menu-"
	permissionPrefix = "perm-"
	planPrefix       = "plan-"
	signInPrefix     = "login-"

	planApprove = "Approve the plan"
	planQuit    = "Drop the plan"
	planTitle   = "Plan"
)

// menu is what a pane asks: the question for the apps, and the key that picks
// each option.
type menu struct {
	question *bossanovav1.ChatQuestion
	keys     []string
	isPlan   bool
	// isTextOpen is set when typed keys go to the free-text field.
	isTextOpen bool
}

// ReadQuestionMenu reads the question the pane asks. See the RPC in
// plugin.proto.
func (s *Server) ReadQuestionMenu(_ context.Context, req *bossanovav1.ReadQuestionMenuRequest) (*bossanovav1.ReadQuestionMenuResponse, error) {
	p := readPane(req.GetPaneContent())
	q := p.question()
	if q == nil && p.isSignIn() {
		q = p.signInQuestion()
	}
	return &bossanovav1.ReadQuestionMenuResponse{Question: q}, nil
}

func (p pane) question() *bossanovav1.ChatQuestion {
	if m, ok := p.menu(); ok {
		return m.question
	}
	return nil
}

func (p pane) menu() (menu, bool) {
	if m, ok := p.planMenu(); ok {
		return m, true
	}
	first := slices.IndexFunc(p.panel, panelRowRe.MatchString)
	if first < 0 {
		return menu{}, false
	}
	head, rows := p.panel[:first], p.panel[first:]
	if i := slices.IndexFunc(head, permTitleRe.MatchString); i >= 0 {
		return permissionMenu(head[i:], rows), true
	}
	return questionMenu(head, rows)
}

func questionMenu(head, rows []string) (menu, bool) {
	q := &bossanovav1.ChatQuestion{Kind: kindQuestion, Text: joinTrimmed(head)}
	m := menu{question: q}
	for i, line := range rows {
		row := panelRowRe.FindStringSubmatch(line)
		if row == nil {
			continue
		}
		key, box, mark, text := row[1], row[2], row[3], strings.TrimSpace(row[4])
		q.IsMultiSelect = q.IsMultiSelect || box == "["
		if key == freeTextKey {
			q.HasFreeText = true
			if typed, isOpen := strings.CutPrefix(text, composerMark); isOpen {
				m.isTextOpen = true
				q.FreeText = typedWords(append([]string{typed}, rows[i+1:]...))
			} else if text != freeTextPlaceholder {
				q.FreeText = text
			}
			break
		}
		if !strings.Contains(rowUnselected, mark) {
			q.SelectedOptionIndexes = append(q.SelectedOptionIndexes, uint32(len(q.Options)))
		}
		q.Options = append(q.Options, labelGapRe.Split(text, 2)[0])
		m.keys = append(m.keys, key)
	}
	if q.Text == "" || len(q.Options) == 0 {
		return menu{}, false
	}
	if !q.IsMultiSelect {
		// The mark on a single choice only shows where the cursor rests.
		q.SelectedOptionIndexes = nil
	}
	q.Id = questionID(questionPrefix, q.Text, q.Options...)
	q.IsAnswerable = q.FreeText == ""
	return m, true
}

func permissionMenu(head, rows []string) menu {
	q := &bossanovav1.ChatQuestion{
		Kind:         kindPermission,
		Text:         permTitleRe.FindStringSubmatch(head[0])[1],
		IsAnswerable: true,
	}
	m := menu{question: q}
	var warning []string
	for _, line := range head[1:] {
		detail := permDetailRe.FindStringSubmatch(line)
		switch {
		case detail != nil && detail[1] == "│":
			q.Detail = joinNonEmpty("\n", q.Detail, detail[2])
		case detail != nil:
			// "┆" continues a wrapped line; a "·" before it was a space.
			if head, ok := strings.CutSuffix(q.Detail, "·"); ok {
				q.Detail = head + " "
			}
			q.Detail += detail[2]
		case strings.TrimSpace(line) == "" || permScopeRe.MatchString(line):
		case strings.HasPrefix(strings.TrimSpace(line), "… "):
			q.IsDetailTruncated = true
		case q.Detail == "" && len(warning) == 0 && !strings.HasSuffix(q.Text, "?"):
			q.Text += " " + strings.TrimSpace(line)
		default:
			warning = append(warning, permExpandRe.ReplaceAllString(line, ""))
		}
	}
	q.Warning = joinTrimmed(warning)
	for _, line := range rows {
		if row := panelRowRe.FindStringSubmatch(line); row != nil {
			q.Options = append(q.Options, strings.TrimSpace(row[4]))
			m.keys = append(m.keys, row[1])
		} else if unnumberedRe.MatchString(line) {
			break
		}
	}
	q.Id = questionID(permissionPrefix, strings.Join([]string{q.Text, q.Detail, q.Warning}, "\n"), q.Options...)
	return m
}

// planMenu reads the plan approval: a line saying what is waiting, over a line
// of keys. "s" swaps the keys for a field to type the changes into, which draws
// its words below them.
func (p pane) planMenu() (menu, bool) {
	tail := p.lines
	for i := len(tail) - 1; i > max(len(tail)-liveRegionRows, 0); i-- {
		line := strings.TrimSpace(tail[i])
		isComment := planCommentRe.MatchString(line)
		if !isComment && !planKeysRe.MatchString(line) {
			continue
		}
		q := &bossanovav1.ChatQuestion{
			Kind:        kindPermission,
			Title:       planTitle,
			Text:        strings.TrimSpace(tail[i-1]),
			Options:     []string{planApprove, planQuit},
			HasFreeText: true,
		}
		if isComment {
			q.FreeText = typedWords(tail[i+1:])
		} else if i != len(tail)-1 {
			return menu{}, false
		}
		q.Id = questionID(planPrefix, planEnd(tail[:i-1]))
		q.IsAnswerable = q.FreeText == ""
		return menu{question: q, keys: []string{"a", "q"}, isPlan: true, isTextOpen: isComment}, true
	}
	return menu{}, false
}

// planEnd is the end of the plan shown above its approval, which tells one plan
// from the next. Only a few lines count: the start scrolls away in a short pane.
func planEnd(above []string) string {
	const lines = 8
	var end []string
	for i := len(above) - 1; i >= 0 && len(end) < lines; i-- {
		if !activityRe.MatchString(above[i]) {
			end = append(end, above[i])
		}
	}
	return strings.Join(end, "\n")
}

// signInQuestion asks the person to approve a signed-out grok's sign-in. The
// link sits in the question's words because that is where every app makes links
// tappable, so it can be approved on whichever device they are holding. It has
// no options and counts as answerable: opening the link is the whole answer,
// and an app would otherwise send them to the terminal for one.
func (p pane) signInQuestion() *bossanovav1.ChatQuestion {
	for _, line := range p.tail(liveRegionRows) {
		m := signInLinkRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		link, code := m[0], m[1]
		return &bossanovav1.ChatQuestion{
			Id:           questionID(signInPrefix, link),
			Kind:         kindQuestion,
			Text:         "Grok is signed out. [Sign in to Grok](" + link + ") and check that the page shows **" + code + "**. This chat starts once you do.",
			IsAnswerable: true,
		}
	}
	return nil
}

// idLabelRunes is how much of each label an id covers. A narrow pane cuts a
// long label short, and the transcript's id must match the pane's.
const idLabelRunes = 20

func questionID(prefix, words string, options ...string) string {
	sum := sha256.New()
	sum.Write([]byte(unspaced(words)))
	for _, option := range options {
		label := []rune(strings.TrimSuffix(unspaced(option), "…"))
		sum.Write([]byte{0})
		sum.Write([]byte(string(label[:min(len(label), idLabelRunes)])))
	}
	return prefix + hex.EncodeToString(sum.Sum(nil))[:16]
}

// unspaced drops all whitespace, because a pane also wraps inside a word that
// has a hyphen or slash.
func unspaced(s string) string { return strings.Join(strings.Fields(s), "") }

func joinTrimmed(lines []string) string {
	return strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
}

// typedWords reads a free-text field: its lines, without the scroll bar.
func typedWords(lines []string) string {
	words := make([]string, 0, len(lines))
	for _, line := range lines {
		words = append(words, scrollbarRe.ReplaceAllString(line, ""))
	}
	return joinTrimmed(words)
}

func joinNonEmpty(sep, a, b string) string {
	if a == "" {
		return b
	}
	return a + sep + b
}
