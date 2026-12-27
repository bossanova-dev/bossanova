package main

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// Codex's approval menu, as `tmux capture-pane -p` draws it
// (testdata/panes/question.txt):
//
//   - Running printf 'hello' > /tmp/a.txt
//
//     Would you like to run the following command?
//
//     $ printf 'hello' > /tmp/a.txt
//
//     › 1. Yes, proceed (y)
//     2. No, and tell Codex what to do differently (esc)
//
//     Press enter to confirm or esc to cancel
//
// The menu replaces the composer, so a live one's footer is the pane's last
// line, and everything it says is indented under it.
var (
	codexApprovalFooterRe = regexp.MustCompile(`^\s*Press enter to confirm or esc to cancel\s*$`)
	codexApprovalAskRe    = regexp.MustCompile(`^\s{2}\S.*\?\s*$`)
	codexApprovalKeyRe    = regexp.MustCompile(`\s+\((?:[a-z]|esc)\)$`)
)

const codexApprovalKind = "permission"

type codexApprovalMenu struct {
	question *bossanovav1.ChatQuestion
	cursor   int
}

func parseCodexApproval(pane []byte) (codexApprovalMenu, bool) {
	active := codexUnicodeSpace.ReplaceAll(codexQuestionActivePane(pane), []byte(" "))
	lines := strings.Split(strings.TrimRight(string(active), " \t\r\n"), "\n")
	footer := len(lines) - 1
	if !codexApprovalFooterRe.MatchString(lines[footer]) {
		return codexApprovalMenu{}, false
	}
	first := codexApprovalFirstRow(lines[:footer])
	if first < 0 {
		return codexApprovalMenu{}, false
	}
	menu := codexApprovalMenu{cursor: codexUnknownCursorMark}
	options := menu.readRows(lines[first:footer])
	block, isWhole := codexApprovalBlock(lines[:first])
	ask, detail := splitCodexApproval(block)
	if ask == "" {
		return codexApprovalMenu{}, false
	}
	menu.question = &bossanovav1.ChatQuestion{
		Id: codexApprovalID(ask, detail, options), Kind: codexApprovalKind, Text: ask, Detail: detail, Options: options,
		IsDetailTruncated: !isWhole, IsAnswerable: isWhole && menu.cursor >= 0,
	}
	return menu, true
}

// codexApprovalFirstRow finds the row numbered 1 nearest the footer, so a
// numbered list in the command is not read as the answers.
func codexApprovalFirstRow(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if row := codexCardRowRe.FindStringSubmatch(lines[i]); row != nil && row[2] == "1" {
			return i
		}
	}
	return -1
}

func (m *codexApprovalMenu) readRows(lines []string) []string {
	var options []string
	for _, line := range lines {
		row := codexCardRowRe.FindStringSubmatch(line)
		switch {
		case row != nil && row[2] == strconv.Itoa(len(options)+1):
			if row[1] != "" {
				m.cursor = len(options)
			}
			options = append(options, row[3])
		case strings.TrimSpace(line) != "" && len(options) > 0:
			options[len(options)-1] += " " + strings.TrimSpace(line)
		}
	}
	for i, option := range options {
		options[i] = codexApprovalKeyRe.ReplaceAllString(option, "")
	}
	return options
}

// codexApprovalBlock is the menu's text above its rows: every indented line up
// to the last thing codex drew at the pane's edge. isWhole is false when the
// capture starts inside it, so its top may be missing.
func codexApprovalBlock(above []string) (block []string, isWhole bool) {
	for i := len(above) - 1; i >= 0; i-- {
		if line := above[i]; line != "" && !strings.HasPrefix(line, " ") {
			return above[i+1:], true
		}
	}
	return above, false
}

// splitCodexApproval takes the block's first question as what the menu asks and
// the lines after it as what it asks about. The first, because the command
// under it can hold a question of its own.
func splitCodexApproval(block []string) (ask, detail string) {
	for i, line := range block {
		if codexApprovalAskRe.MatchString(line) {
			return strings.TrimSpace(line), strings.Trim(strings.Join(block[i+1:], "\n"), "\n")
		}
	}
	return "", ""
}

func codexApprovalID(ask, detail string, options []string) string {
	sum := sha256.New()
	for _, part := range append([]string{ask, detail}, options...) {
		sum.Write([]byte(codexSquash(part)))
		sum.Write([]byte{0})
	}
	return "perm-" + hex.EncodeToString(sum.Sum(nil))[:16]
}

func (m codexApprovalMenu) planStep(req *bossanovav1.PlanQuestionAnswerRequest) *bossanovav1.PlanQuestionAnswerResponse {
	answer, isOption := req.GetAnswer().(*bossanovav1.PlanQuestionAnswerRequest_OptionIndex)
	switch {
	case m.question.GetId() != req.GetQuestionId():
		return codexNotPending("the agent is no longer waiting on this permission prompt")
	case !m.question.GetIsAnswerable():
		return codexStepRefused("answer this permission prompt in the terminal")
	case !isOption:
		return codexStepRefused("choose one of the permission options; this prompt does not take typed text")
	case int(answer.OptionIndex) >= len(m.question.GetOptions()):
		return codexStepRefused("the permission prompt has no such option")
	case m.cursor != int(answer.OptionIndex):
		return codexPlannedStep(false, codexCursorMoves(m.cursor, int(answer.OptionIndex))...)
	}
	return codexPlannedStep(true, codexPaneKey("Enter"))
}
