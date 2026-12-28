package statusdetect

import (
	"bytes"
	"regexp"
)

// waitingOnSubagentsRe matches Claude Code's current background-subagent wait
// row, e.g. "◯ general-purpose (+1)  waiting on 1 subagent · <task> · since 8:33 PM"
// or the shorter form without trailing middle-dot segments. Anchoring the
// leading status glyph and end of line rejects composer drafts, Claude response
// markers, output bullets, diffs, and unpunctuated prose.
var waitingOnSubagentsRe = regexp.MustCompile(
	`(?m)^[ \t]*[◯○✻✽✢✳✶∗][ \t]+(?:[^"` + "`" + `\n]*?[ \t]+)?waiting on [0-9]+ subagents?(?:[ \t]+·[^\n]*)?[ \t]*$`,
)

const (
	// backgroundTasksInlinePrefix matches Claude Code footer segments that can
	// precede an inline "· N background tasks · ↓ to manage" segment on the
	// statusline (permission mode, shortcut/shell hints, PR badge, agent or
	// background-work counts), without admitting prose, prompts, or diffs.
	backgroundTasksInlinePrefix = `(?:[⏵⏸]|PR #[0-9]+|\? for shortcuts|! for shell mode|← (?:[0-9]+ agents?|for agents)|[0-9]+ (?:shells?|monitors?|(?:local )?agents?|tasks?))[^"` + "`" + `\n]*?[ \t]+[·•][ \t]+`

	// backgroundTasksTrailing accepts end-of-line padding, another middle-dot
	// statusline segment (e.g. "· ← 1 agent"), or a right-aligned footer column
	// (2+ spaces or an effort glyph such as "◐ medium · /effort").
	backgroundTasksTrailing = `(?:[ \t]*$|[ \t]+[·•][ \t]+[^"` + "`" + `\n]*$|[ \t]{2,}[^"` + "`" + `\n]*$|[ \t]+[◐◯◉●][ \t]+[^"` + "`" + `\n]*$)`
)

// backgroundTasksRowRe matches Claude Code's CLI-drawn live background-tasks
// segment ("2 background tasks · ↓ to manage"), whether rendered as a
// standalone row or inline on the statusline alongside mode, PR, agent, or
// right-aligned effort segments. Anchoring the row structure rejects composer
// drafts, diffs, and prose that quote the phrase, as well as the frozen
// transcript row "⎿  Backgrounded agent (↓ to manage · ctrl+o to expand)".
var backgroundTasksRowRe = regexp.MustCompile(
	`(?m)^[ \t]*(?:(?:[·•][ \t]+)?|` + backgroundTasksInlinePrefix + `)[0-9]+ background tasks? · ↓ to manage` + backgroundTasksTrailing,
)

// backgroundCountRowRe matches the same segment as newer Claude Code versions
// draw it, naming what runs: "⏵⏵ bypass permissions on · 2 shells · ↓ to manage",
// with key hints sometimes between the two ("· 1 shell · /tasks to see subagents ·
// ↓ to manage"). A bare "· ↓ to manage" carries no count and is not live work.
var backgroundCountRowRe = regexp.MustCompile(
	`(?m)^[ \t]*(?:(?:[·•][ \t]+)?|` + backgroundTasksInlinePrefix + `)[0-9]+ (?:shells?|monitors?|(?:local )?agents?)(?: · [^·"` + "`" + `\n]+){0,2} · ↓ to manage` + backgroundTasksTrailing,
)

// agentPanelRowRe matches a background agent in the panel below the status
// line: "◯ general-purpose  Reading the docs      33m 49s · ↓ 104.2k tokens",
// or, while the agent itself waits, "◯ reviewer  waiting on 1 shell · Review
// the PR · since 4:49 PM". ● and ⏺ mark the agent on screen, and also open Claude's
// replies, so only the timer proves such a row. The main agent's row ("● main")
// has none.
var agentPanelRowRe = regexp.MustCompile(
	`(?m)^[ \t]*(?:[◯●⏺][ \t]+[^\n]*?[ \t]{2,}(?:[0-9]+h )?(?:[0-9]+m )?[0-9]+s · ↓(?: [0-9.]+[kKmM]? tokens)?|◯[ \t]+[^\n]*?[ \t]waiting on [0-9]+ (?:shells?|monitors?|(?:sub)?agents?)(?: · [^\n]*)?)[ \t]*$`,
)

// inputBoxBorderRe matches the rule that closes the input box.
var inputBoxBorderRe = regexp.MustCompile(`^[ \t]*[╰└]?[─━]{10,}`)

// regionBelowInputBox returns what the CLI draws below the closed input box, or
// nil when no closed box is on screen. A copy of a status row in the transcript
// or in a draft is above that rule.
func regionBelowInputBox(tail []byte) []byte {
	lines := bytes.Split(StatusRegionBelowPrompt(tail), []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if inputBoxBorderRe.Match(lines[i]) {
			return bytes.Join(lines[i+1:], []byte("\n"))
		}
	}
	return nil
}

func backgroundTasksRowIsLive(tail []byte) bool {
	if lastFooterIsLive(tail, backgroundTasksRowRe, turnEndedAfterFooter) {
		return true
	}
	below := regionBelowInputBox(tail)
	return lastFooterIsLive(below, backgroundCountRowRe, turnEndedAfterFooter) ||
		lastFooterIsLive(below, agentPanelRowRe, turnEndedAfterFooter)
}

// HasLiveBackgroundTasks reports whether the current screen tail shows a live
// Claude Code row for background work: "· N background task(s) · ↓ to manage",
// the same with shells, monitors or agents, or an agent in the panel below.
// It uses the same ANSI-stripped tail window as HasWorkingIndicator so the
// daemon poller can distinguish a live tasks row from a frozen completed-turn
// "still running" summary.
func HasLiveBackgroundTasks(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	return backgroundTasksRowIsLive(LastNLines(StripANSI(data), workingTailLines))
}

func isBackgroundStatusRow(line []byte) bool {
	return waitingOnSubagentsRe.Match(line) || backgroundTasksRowRe.Match(line) ||
		backgroundCountRowRe.Match(line) || agentPanelRowRe.Match(line)
}
