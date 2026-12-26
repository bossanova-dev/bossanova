package statusdetect

import "regexp"

// Claude Code 2.1.339 and later draw an AskUserQuestion menu in the "Ask"
// layout:
//
//	Ask · Colour                    (or the tab bar "Ask  Size ✔   Toppings   Submit")
//
//	Pick a colour
//	❯ 1. Red
//	  2. Type something else
//
//	↑/↓ to navigate · enter to select · esc to cancel
//
// A narrow pane drops the footer's first part. A question need not hold a "?",
// so the frame is the evidence.
var (
	askHeaderRe  = regexp.MustCompile(`(?m)^[ ]+Ask(?: · | {2,})\S`)
	askFreeRowRe = regexp.MustCompile(`(?m)^[ ]+(?:❯ )?[0-9]+\.[ ]+(?:\[.\][ ]+)?Type something else[ ]*$`)
	askCursorRe  = regexp.MustCompile(`(?m)^[ ]+❯ `)
	askFooterRe  = regexp.MustCompile(`(?m)^[ ]+(?:↑/↓ to navigate · |enter to )[^\n]*\besc to cancel[ ]*$`)
)

// hasAskMenu reports whether an Ask menu has the keyboard. The header scrolls
// off a short pane, so the free-text row stands in for it. The caller must have
// ruled out a live input box, since Claude can quote a menu in a reply.
func hasAskMenu(clean, tail []byte) bool {
	footers := askFooterRe.FindAllIndex(tail, -1)
	if len(footers) == 0 {
		return false
	}
	above := tail[:footers[len(footers)-1][0]]
	return askCursorRe.Match(above) && (askHeaderRe.Match(clean) || askFreeRowRe.Match(above))
}
