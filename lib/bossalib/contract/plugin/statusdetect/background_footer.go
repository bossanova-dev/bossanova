package statusdetect

import "regexp"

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

func backgroundTasksRowIsLive(tail []byte) bool {
	return lastFooterIsLive(tail, backgroundTasksRowRe, turnEndedAfterFooter)
}

// HasLiveBackgroundTasks reports whether the current screen tail shows a live
// Claude Code background-tasks row ("· N background task(s) · ↓ to manage").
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
	return waitingOnSubagentsRe.Match(line) || backgroundTasksRowRe.Match(line)
}
