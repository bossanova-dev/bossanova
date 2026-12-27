package userturn

import (
	"regexp"
	"strings"
)

var (
	// leadingPath is a file path a message starts with, its spaces escaped as
	// a terminal's drag and drop does. A slash command has only one "/".
	leadingPath = regexp.MustCompile(`^/(?:\\.|[^\\\s'/])+/(?:\\.|[^\\\s'])+`)
	// quotedLeadingPath is one QuoteLeadingPath wrote.
	quotedLeadingPath = regexp.MustCompile(`^'(/[^'\n/]+/[^'\n]+)'(?:\s|$)`)
	onlyPictures      = regexp.MustCompile(`(?i)^(?:/(?:\\.|[^\\\s])+\.(?:png|jpe?g|gif|webp)(?:\s+|$))+$`)

	unescapePath = regexp.MustCompile(`\\(.)`)
	escapePath   = strings.NewReplacer(`\`, `\\`, ` `, `\ `)
)

// QuoteLeadingPath puts quotes round a file path a message starts with. Claude
// Code takes anything that starts with "/" for a command, and holds a command
// until its turn ends, so a message with a file would wait while it works.
// Pictures without words stay as they are: Claude Code attaches those itself.
func QuoteLeadingPath(message string) string {
	path := leadingPath.FindString(message)
	if path == "" || onlyPictures.MatchString(message) {
		return message
	}
	rest := message[len(path):]
	if rest != "" && !strings.ContainsAny(rest[:1], " \t\n") {
		return message
	}
	return "'" + unescapePath.ReplaceAllString(path, "$1") + "'" + rest
}

// UnquoteLeadingPath undoes QuoteLeadingPath on a recorded message, so a
// reader finds the path as it was sent.
func UnquoteLeadingPath(message string) string {
	m := quotedLeadingPath.FindStringSubmatchIndex(message)
	if m == nil {
		return message
	}
	return escapePath.Replace(message[m[2]:m[3]]) + message[m[3]+1:]
}
