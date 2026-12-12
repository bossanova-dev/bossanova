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
// restyle or forge the lines around it, and the result is cut to
// DisplayTextMaxRunes runes.
func DisplayText(value string) string {
	out := make([]rune, 0, min(len(value), DisplayTextMaxRunes))
	for _, r := range value {
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			continue
		}
		if len(out) == DisplayTextMaxRunes {
			break
		}
		out = append(out, r)
	}
	return string(out)
}
