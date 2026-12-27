package main

import (
	"regexp"
	"strings"
	"unicode"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// Claude Code's plan approval, as 2.1.358 draws it once plan mode has a plan:
//
//	 Ready to code?
//	 Here is Claude's plan:
//	╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
//	 1. Read the file.
//	╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
//	────────────────────────────────────────
//	 Would you like to proceed?
//
//	 ❯ 1. Yes, and use auto mode
//	   2. Yes, manually approve edits
//	   3. Tell Claude what to change
//	      shift+tab to approve with this feedback
//
//	 ctrl+g to edit in Vim · ~/.claude/plans/a-b-c.md · esc to cancel
//
// It is a permission dialog with a plan for its detail and a row that takes
// typed words. A plan taller than the pane scrolls inside it, with "↓" or "↑"
// at the right of its last or first line and no second dashed rule.
var (
	planFooterRe = regexp.MustCompile(`(?i)^\s*(?:ctrl\+g to edit\b.*|\S*\.md)\s*·\s*esc to cancel\s*$`)
	planHeadRe   = regexp.MustCompile(`^\s*Ready to code\?\s*$`)
	planScrollRe = regexp.MustCompile(`\s{2,}[↑↓]\s*$`)
)

const (
	planTitle            = "Claude's plan"
	planFeedbackRowLabel = "Tell Claude what to change"
	planFeedbackRowHint  = "to approve with this feedback"
	// minPlanLetters is how many of a plan's letters and digits must be on
	// screen to find the rest of it in the transcript.
	minPlanLetters = 8
)

// extractPlan is the plan drawn over a plan approval's question, and whether
// the pane shows only a part of it.
func extractPlan(aboveQuestion []string) (plan string, truncated bool) {
	head := -1
	for i, line := range aboveQuestion {
		if planHeadRe.MatchString(normalizeSpaces(line)) {
			head = i
		}
	}
	top := head + 1
	for i := top; head >= 0 && i < len(aboveQuestion); i++ {
		if permRuleRe.MatchString(normalizeSpaces(aboveQuestion[i])) {
			top = i + 1
			break
		}
	}
	truncated = head < 0
	lines := make([]string, 0, len(aboveQuestion)-top)
	for _, line := range aboveQuestion[top:] {
		if planScrollRe.MatchString(line) {
			line, truncated = planScrollRe.ReplaceAllString(line, ""), true
		}
		lines = append(lines, line)
	}
	for len(lines) > 0 {
		last := normalizeSpaces(lines[len(lines)-1])
		if strings.TrimSpace(last) != "" && !permRuleRe.MatchString(last) {
			break
		}
		lines = lines[:len(lines)-1]
	}
	return formatPermissionDetail(lines), truncated
}

// feedbackRow is the index of the plan approval's row that takes typed words;
// -1 when the menu has none.
func (m permissionMenu) feedbackRow() int {
	last := len(m.rows) - 1
	if m.isPlan && last > 0 && strings.Contains(m.rows[last].block, planFeedbackRowHint) {
		return last
	}
	return -1
}

// feedbackWords is what someone has typed into the feedback row; empty while
// it shows its placeholder.
func (m permissionMenu) feedbackWords() string {
	row := m.feedbackRow()
	if row < 0 || m.rows[row].first == planFeedbackRowLabel {
		return ""
	}
	return m.rows[row].first
}

// withWholePlan is the approval with the plan as Claude wrote it, which has
// the lines the pane cut off and none of the line breaks it added. Claude Code
// records the plan before it asks about it. The approval is returned as it was
// when the transcript's waiting plan is not the one on screen.
func (m permissionMenu) withWholePlan(workDir, agentSessionID string) permissionMenu {
	visible := lettersAndDigits(m.detail)
	if len(visible) < minPlanLetters {
		return m
	}
	path, err := transcriptPath(workDir, agentSessionID)
	if err != nil {
		return m
	}
	plans, err := waitingCalls(path, "ExitPlanMode", func(p proposedPlan) bool { return p.Plan != "" })
	if err != nil || len(plans) != 1 {
		return m
	}
	for _, p := range plans {
		if strings.Contains(lettersAndDigits(p.Plan), visible) {
			m.detail, m.truncated = strings.TrimSpace(p.Plan), false
		}
	}
	return m
}

// proposedPlan is the ExitPlanMode tool call's input.
type proposedPlan struct {
	Plan string `json:"plan"`
}

// planFeedbackStep types words into the feedback row and sends them. A digit
// typed while the cursor is on that row would land in the words, so the row's
// own digit is pressed only from another row.
func (m permissionMenu) planFeedbackStep(words string) *bossanovav1.PlanQuestionAnswerResponse {
	inputs := []*bossanovav1.PaneInput{paneText(words), paneNamedKey("Enter")}
	if row := m.feedbackRow(); m.cursor != row {
		inputs = append([]*bossanovav1.PaneInput{paneKey(row + 1)}, inputs...)
	}
	return plannedStep(true, inputs...)
}

// lettersAndDigits drops everything else, so a plan's Markdown compares equal
// to how the pane renders it.
func lettersAndDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, s)
}
