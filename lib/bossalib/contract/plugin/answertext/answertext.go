// Package answertext fits words someone typed as the answer to an agent's
// question into the menu's free-text row, which takes one line: a raw line
// break would submit the row early, and other control characters would be
// read as keys.
package answertext

import (
	"strings"
	"unicode"
)

// OneLine is text as one line for a free-text row: each run of whitespace,
// line breaks and tabs included, becomes one space, other control characters
// are dropped, and the ends are trimmed. Text with no words is "".
func OneLine(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	pendingSpace := false
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			pendingSpace = b.Len() > 0
		case unicode.IsControl(r):
		default:
			if pendingSpace {
				b.WriteByte(' ')
				pendingSpace = false
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}
