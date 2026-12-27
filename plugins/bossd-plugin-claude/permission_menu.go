package main

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"

	"github.com/recurser/bossalib/contract/plugin/answertext"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// Claude Code's tool-approval (permission) dialog, as `tmux capture-pane -p`
// draws it:
//
//	────────────────────────────────────────────────────────
//	 Bash command
//	 Tip: auto mode handles these prompts for you …
//	 Create test file and write text to it
//	╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
//	 │ mkdir -p /tmp/x && rm -rf /tmp/x
//	╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
//	 │ Claude Code can't be sure it read this command …
//
//	 Do you want to proceed?
//	 ❯ 1. Yes
//	   2. No
//
//	 Esc to cancel · Tab to amend
//
// A digit key selects its numbered row at once; only a plan approval has a row
// that takes typed words (plan_menu.go).
//
// Claude Code 2.1.358 draws the footer in lower case with its parts the other
// way round, "tab to amend · … · esc to cancel", and a "ctrl+x r to report
// unwanted prompt" hint there or, for a subagent's prompt, at the right of the
// title.
//
// A web fetch's prompt ends "enter to confirm · esc to cancel", as other menus
// do (the usage limit's): only a dashed rule over the question tells it apart.
var (
	permFooterRe     = regexp.MustCompile(`(?i)^\s*(?:tab to amend\s*·\s*(?:[^·]+·\s*)*)?esc to cancel(?:\s*·.*)?\s*$`)
	permConfirmRe    = regexp.MustCompile(`(?i)^\s*enter to confirm\s*·\s*esc to cancel\s*$`)
	permDashedRuleRe = regexp.MustCompile(`^\s*╌{3,}\s*$`)
	// permAboutRe heads a connected tool's own description, which the dialog
	// draws where a caution goes, two lines of it over permExpandHintRe.
	permAboutRe      = regexp.MustCompile(`^\s*About the .+:\s*$`)
	permExpandHintRe = regexp.MustCompile(`^\s*\(ctrl\+o to expand description\)\s*$`)
	permReportHintRe = regexp.MustCompile(`\s{2,}ctrl\+x r to report\b.*$`)
	permRuleRe       = regexp.MustCompile(`^\s*[─╌]{3,}\s*$`)
	permGutterRe     = regexp.MustCompile(`^\s*│(?: |$)`)
	// paneNameRe is the line under a dialog in a session that has a name, which
	// Claude Code gives one once a plan is approved: "──── add-a-note ─".
	paneNameRe        = regexp.MustCompile(`^\s*─+\s+\S.*\s─+\s*$`)
	permSelectorRowRe = regexp.MustCompile(`^\s*❯\s*(\d+)\.\s+(\S.*?)\s*$`)
	// permMoreLinesRe is the count under a dialog taller than its pane:
	// "↑ 88 more lines".
	permMoreLinesRe = regexp.MustCompile(`^\s*[↑↓]\s*\d+ more lines?\s*$`)
	// permCountdownRe is the time left in the caution on an unattended
	// session's prompt, "will automatically block this request in 1:44, to
	// avoid holding up …". It changes every second.
	permCountdownRe = regexp.MustCompile(`(?i)(automatically block this request in)[^,.\n]*`)
)

const (
	questionKindQuestion   = "question"
	questionKindPermission = "permission"
	maxPermHeaderLines     = 12
)

// permissionMenu is a tool-approval dialog at the bottom of a pane.
type permissionMenu struct {
	title     string
	detail    string
	warning   string
	words     string
	rows      []menuRow
	truncated bool
	// isPlan is set for the approval of a plan, whose detail is the plan.
	isPlan bool
	// cursor is the index into rows of the row "❯" marks.
	cursor int
}

// dialogLines is the pane's lines down to the last one of the dialog it ends
// on, without the session's name under it.
func dialogLines(pane string) []string {
	lines := strings.Split(strings.TrimRight(pane, " \t\r\n"), "\n")
	if last := len(lines) - 1; last > 0 && paneNameRe.MatchString(normalizeSpaces(lines[last])) {
		return strings.Split(strings.TrimRight(strings.Join(lines[:last], "\n"), " \t\r\n"), "\n")
	}
	return lines
}

// parsePermissionMenu reads a Claude Code permission dialog at the bottom of
// the pane. It returns false when the pane ends on anything else.
func parsePermissionMenu(pane string) (permissionMenu, bool) {
	lines := dialogLines(pane)
	footer := len(lines) - 1
	footerWords := normalizeSpaces(lines[footer])
	isPlan, isConfirm := planFooterRe.MatchString(footerWords), permConfirmRe.MatchString(footerWords)
	if !isPlan && !isConfirm && !permFooterRe.MatchString(footerWords) {
		return permissionMenu{}, false
	}
	bottomRule := -1
	for i := footer - 1; i >= 0; i-- {
		if permRuleRe.MatchString(normalizeSpaces(lines[i])) {
			bottomRule = i
			break
		}
	}
	if bottomRule < 0 || (isConfirm && !permDashedRuleRe.MatchString(normalizeSpaces(lines[bottomRule]))) {
		return permissionMenu{}, false
	}

	body := lines[bottomRule+1 : footer]
	firstRow := findFirstNumberedRow(body)
	if firstRow < 0 {
		return permissionMenu{}, false
	}
	rows, cursor := parsePermissionRows(body[firstRow:])
	if len(rows) < 2 || cursor < 0 {
		return permissionMenu{}, false
	}
	caution, about := splitAbout(body[:firstRow])
	words, warning, ok := splitQuestionAndWarning(caution)
	if !ok {
		return permissionMenu{}, false
	}

	menu := permissionMenu{warning: warning, words: words, rows: rows, isPlan: isPlan, cursor: cursor}
	if isPlan {
		menu.title = planTitle
		menu.detail, menu.truncated = extractPlan(lines[:bottomRule])
	} else {
		menu.title, menu.detail, menu.truncated = extractPermissionHeaderAndDetail(lines[:bottomRule])
	}
	if about != "" {
		menu.detail = strings.TrimSpace(menu.detail + "\n\n" + about)
	}
	return menu, true
}

func normalizeSpaces(s string) string {
	return strings.ReplaceAll(s, "\u00a0", " ")
}

func findFirstNumberedRow(lines []string) int {
	for i, raw := range lines {
		m := menuRowRe.FindStringSubmatch(normalizeSpaces(raw))
		if m != nil && m[1] == "1" {
			return i
		}
	}
	return -1
}

// parsePermissionRows reads the dialog's numbered rows and the index of the
// one "❯" marks, -1 for none.
func parsePermissionRows(lines []string) ([]menuRow, int) {
	var rows []menuRow
	cursor := -1
	for _, raw := range lines {
		norm := normalizeSpaces(raw)
		trimmed := strings.TrimSpace(norm)
		if trimmed == "" {
			continue
		}
		if m := menuRowRe.FindStringSubmatch(norm); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil && n == len(rows)+1 {
				if permSelectorRowRe.MatchString(norm) {
					cursor = len(rows)
				}
				rows = append(rows, menuRow{first: m[2], block: m[2]})
				continue
			}
		}
		if len(rows) > 0 && !permRuleRe.MatchString(norm) && !permMoreLinesRe.MatchString(norm) {
			rows[len(rows)-1].block += " " + trimmed
		}
	}
	return rows, cursor
}

// splitQuestionAndWarning splits the lines between the bottom rule and row 1
// into the question (the last contiguous non-blank block, ending in "?") and
// any caution text above it.
func splitQuestionAndWarning(lines []string) (words, warning string, ok bool) {
	end := len(lines)
	for end > 0 && strings.TrimSpace(normalizeSpaces(lines[end-1])) == "" {
		end--
	}
	if end == 0 {
		return "", "", false
	}
	start := end
	for start > 0 && strings.TrimSpace(normalizeSpaces(lines[start-1])) != "" {
		start--
	}
	var qParts []string
	for _, raw := range lines[start:end] {
		qParts = append(qParts, strings.TrimSpace(normalizeSpaces(raw)))
	}
	words = strings.Join(qParts, " ")
	if !strings.HasSuffix(words, "?") {
		return "", "", false
	}
	warning = formatWarningLines(lines[:start])
	return words, warning, true
}

// splitAbout takes a connected tool's description out of the lines over the
// question. It is the tool's word for itself, never a caution from the agent.
func splitAbout(lines []string) (rest []string, about string) {
	for i, line := range lines {
		if !permAboutRe.MatchString(normalizeSpaces(line)) {
			continue
		}
		end := i + 1
		for end < len(lines) && permGutterRe.MatchString(normalizeSpaces(lines[end])) {
			end++
		}
		about = strings.TrimSpace(normalizeSpaces(line)) + "\n" + formatWarningLines(lines[i+1:end])
		if end < len(lines) && permExpandHintRe.MatchString(normalizeSpaces(lines[end])) {
			end++
		}
		return append(append([]string{}, lines[:i]...), lines[end:]...), about
	}
	return lines, ""
}

func formatWarningLines(lines []string) string {
	var paragraphs []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			paragraphs = append(paragraphs, strings.Join(cur, " "))
			cur = nil
		}
	}
	for _, raw := range lines {
		line := normalizeSpaces(raw)
		line = permGutterRe.ReplaceAllString(line, "")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			flush()
			continue
		}
		cur = append(cur, trimmed)
	}
	flush()
	return strings.Join(paragraphs, "\n")
}

func extractPermissionHeaderAndDetail(aboveBottomRule []string) (title, detail string, truncated bool) {
	topInnerRule := -1
	for i := len(aboveBottomRule) - 1; i >= 0; i-- {
		if permRuleRe.MatchString(normalizeSpaces(aboveBottomRule[i])) {
			topInnerRule = i
			break
		}
	}
	if topInnerRule < 0 {
		return "", formatPermissionDetail(aboveBottomRule), true
	}

	detail = formatPermissionDetail(aboveBottomRule[topInnerRule+1:])
	if topInnerRule == 0 {
		return "", detail, true
	}

	outerTopRule := -1
	floor := max(0, topInnerRule-maxPermHeaderLines)
	for i := topInnerRule - 1; i >= floor; i-- {
		if permRuleRe.MatchString(normalizeSpaces(aboveBottomRule[i])) {
			outerTopRule = i
			break
		}
	}
	var headerLines []string
	if outerTopRule >= 0 {
		headerLines = aboveBottomRule[outerTopRule+1 : topInnerRule]
	} else {
		headerLines = aboveBottomRule[floor:topInnerRule]
	}
	title = formatPermissionHeader(headerLines)
	if title == "" {
		return "", detail, true
	}
	return title, detail, false
}

func formatPermissionHeader(lines []string) string {
	var parts []string
	for _, raw := range lines {
		trimmed := strings.TrimSpace(permReportHintRe.ReplaceAllString(normalizeSpaces(raw), ""))
		if trimmed == "" || strings.HasPrefix(trimmed, "Tip:") {
			continue
		}
		parts = append(parts, trimmed)
	}
	return strings.Join(parts, " · ")
}

func formatPermissionDetail(lines []string) string {
	start := 0
	for start < len(lines) && strings.TrimSpace(normalizeSpaces(lines[start])) == "" {
		start++
	}
	end := len(lines)
	for end > start && strings.TrimSpace(normalizeSpaces(lines[end-1])) == "" {
		end--
	}
	if start >= end {
		return ""
	}
	trimmed := lines[start:end]

	allGutter := true
	for _, raw := range trimmed {
		norm := normalizeSpaces(raw)
		if strings.TrimSpace(norm) == "" {
			continue
		}
		if !permGutterRe.MatchString(norm) {
			allGutter = false
			break
		}
	}
	if allGutter {
		out := make([]string, len(trimmed))
		for i, raw := range trimmed {
			out[i] = strings.TrimRight(permGutterRe.ReplaceAllString(normalizeSpaces(raw), ""), " \t\r")
		}
		return strings.Join(out, "\n")
	}

	minIndent := -1
	for _, raw := range trimmed {
		norm := normalizeSpaces(raw)
		if strings.TrimSpace(norm) == "" {
			continue
		}
		indent := len(norm) - len(strings.TrimLeft(norm, " "))
		if minIndent < 0 || indent < minIndent {
			minIndent = indent
		}
	}
	if minIndent < 0 {
		minIndent = 0
	}
	out := make([]string, len(trimmed))
	for i, raw := range trimmed {
		norm := strings.TrimRight(normalizeSpaces(raw), " \t\r")
		if len(norm) >= minIndent {
			norm = norm[minIndent:]
		}
		out[i] = norm
	}
	return strings.Join(out, "\n")
}

func (m permissionMenu) question() *bossanovav1.ChatQuestion {
	rows, feedback := m.rows, m.feedbackRow()
	if feedback >= 0 {
		rows = rows[:feedback]
	}
	opts := make([]string, len(rows))
	for i, row := range rows {
		opts[i] = row.block
	}
	return &bossanovav1.ChatQuestion{
		Kind:              questionKindPermission,
		Title:             m.title,
		Text:              m.words,
		Detail:            m.detail,
		Warning:           m.warning,
		IsDetailTruncated: m.truncated,
		Options:           opts,
		Id:                permissionID(m.title, m.detail, m.warning, m.words, opts, m.truncated),
		IsAnswerable:      len(opts) > 0 && len(m.rows) <= maxDigitMenuRow && m.feedbackWords() == "",
		HasFreeText:       feedback >= 0,
		FreeText:          m.feedbackWords(),
	}
}

// permissionID names a permission prompt by everything the user sees to decide:
// its title, command/diff detail, warning, question, truncation state and
// options, so an answer meant for one command is refused if another appears.
// The time left before Claude Code blocks the request is not part of it: a
// prompt read a second ago is still the same prompt.
func permissionID(title, detail, warning, words string, options []string, truncated bool) string {
	sum := sha256.New()
	trunc := "0"
	if truncated {
		trunc = "1"
	}
	warning = permCountdownRe.ReplaceAllString(warning, "$1")
	parts := append([]string{questionKindPermission, title, detail, warning, words, trunc}, options...)
	for _, part := range parts {
		sum.Write([]byte(squash(part)))
		sum.Write([]byte{0})
	}
	return "perm-" + hex.EncodeToString(sum.Sum(nil))[:16]
}

// planPermissionAnswer plans the digit key that selects an option in a
// permission dialog, refusing typed text (a plan approval takes it, as what to
// change) or rows that open a terminal editor.
//
// A prompt whose command the pane cut off goes by two ids: with the whole
// command, or with the visible part when the transcript did not have it yet.
// An answer to either is an answer to this prompt.
func planPermissionAnswer(menu permissionMenu, req *bossanovav1.PlanQuestionAnswerRequest) *bossanovav1.PlanQuestionAnswerResponse {
	question := menu.question()
	whole := menu.withWholeDetail(req.GetWorkDir(), req.GetAgentSessionId()).question()
	if req.GetQuestionId() != question.GetId() && req.GetQuestionId() != whole.GetId() {
		return notPending("the agent is no longer waiting on this permission prompt")
	}
	if !question.GetIsAnswerable() {
		return &bossanovav1.PlanQuestionAnswerResponse{
			IsQuestionPending: true,
			Reason:            "answer this permission prompt in the terminal",
		}
	}
	switch answer := req.GetAnswer().(type) {
	case *bossanovav1.PlanQuestionAnswerRequest_OptionIndex:
		idx := int(answer.OptionIndex)
		if idx >= len(question.GetOptions()) {
			return &bossanovav1.PlanQuestionAnswerResponse{
				IsQuestionPending: true,
				Reason:            "the permission prompt has no such option",
			}
		}
		if rowRequiresTerminalInput(question.GetOptions()[idx]) {
			return &bossanovav1.PlanQuestionAnswerResponse{
				IsQuestionPending: true,
				Reason:            "answer this option in the terminal: it waits for typed instructions",
			}
		}
		if row := menu.feedbackRow(); row >= 0 && menu.cursor == row {
			return plannedStep(true, append(cursorMoves(row, idx), paneNamedKey("Enter"))...)
		}
		return &bossanovav1.PlanQuestionAnswerResponse{
			IsQuestionPending: true,
			Inputs:            []*bossanovav1.PaneInput{paneKey(idx + 1)},
		}
	case *bossanovav1.PlanQuestionAnswerRequest_Text:
		if menu.feedbackRow() >= 0 {
			words := answertext.OneLine(answer.Text)
			if words == "" {
				return stepRefused("a typed answer needs words")
			}
			return menu.planFeedbackStep(words)
		}
		return &bossanovav1.PlanQuestionAnswerResponse{
			IsQuestionPending: true,
			Reason:            "choose one of the permission options; this prompt does not take typed text",
		}
	default:
		return &bossanovav1.PlanQuestionAnswerResponse{
			IsQuestionPending: true,
			Reason:            "the answer names neither an option nor words",
		}
	}
}

// rowRequiresTerminalInput reports whether selecting a permission row opens an
// inline instruction input in the terminal (e.g. after pressing Tab to amend).
func rowRequiresTerminalInput(label string) bool {
	return strings.Contains(strings.ToLower(label), "tell claude what to do next")
}
