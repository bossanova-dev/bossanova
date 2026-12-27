package deviceroster

import (
	"unicode"
	"unicode/utf8"
)

const (
	// DisplayTextMaxRunes caps a device or join label printed on a terminal, so a
	// hostile requester cannot flood the screen.
	DisplayTextMaxRunes = 80

	// HostedServiceListLabel is the list label clients show for a hosted-service
	// roster device so users know it receives plaintext and runs commands.
	HostedServiceListLabel = "Hosted service: receives plaintext and runs commands"
)

// DisplayText makes a requester-supplied label safe to print on a terminal.
// Control and format characters, line and paragraph separators and invalid
// bytes are removed, so an escape sequence or a line break in a label cannot
// restyle or forge the lines around it. A run of blanks becomes one space, so
// blanks cannot carry a label's words to the start of a wrapped line. The
// result has no blank at either end and is cut to DisplayTextMaxRunes runes.
func DisplayText(value string) string {
	out := make([]rune, 0, min(len(value), DisplayTextMaxRunes))
	isAfterBlank := false
	for _, r := range value {
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			continue
		}
		if isBlank(r) {
			isAfterBlank = len(out) > 0
			continue
		}
		next := []rune{' ', r}
		if !isAfterBlank {
			next = next[1:]
		}
		if len(out)+len(next) > DisplayTextMaxRunes {
			break
		}
		out, isAfterBlank = append(out, next...), false
	}
	return string(out)
}

// isBlank also names the letters and symbols that draw nothing but take up a
// column: the Hangul fillers and the empty braille pattern.
func isBlank(r rune) bool {
	switch r {
	case '\u115f', '\u1160', '\u2800', '\u3164', '\uffa0':
		return true
	}
	return unicode.IsSpace(r)
}
