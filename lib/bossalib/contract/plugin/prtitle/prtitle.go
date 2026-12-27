// Package prtitle asks an agent for a pull request title and reads its reply.
package prtitle

import (
	"strings"
	"unicode/utf8"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// maxLen caps a suggested title, in runes.
const maxLen = 80

// Prompt asks for one title line and nothing else, or the current title back
// when it already fits.
func Prompt(req *bossanovav1.SuggestPRTitleRequest) string {
	orNone := func(s string) string {
		if strings.TrimSpace(s) == "" {
			return "(none)"
		}
		return s
	}
	var b strings.Builder
	b.WriteString("You are titling a pull request. Output ONLY the pull request title on a single line: the title text itself and nothing else. ")
	b.WriteString("No quotes, no markdown, no preamble, and no sentence that comments on the title. Do not use any tools.\n\n")
	b.WriteString("When the CURRENT TITLE below already describes the whole change well, repeat it back exactly. ")
	b.WriteString("Otherwise write a new concise title (at most 70 characters) that summarizes the whole change, not just the last commit.\n\n")
	b.WriteString("CURRENT TITLE:\n" + orNone(req.GetCurrentTitle()) + "\n\n")
	b.WriteString("BASE BRANCH: " + orNone(req.GetBaseBranch()) + "\n\n")
	b.WriteString("PR DESCRIPTION:\n" + orNone(req.GetPrBody()) + "\n\n")
	b.WriteString("COMMITS (oldest to newest):\n" + orNone(req.GetGitLog()) + "\n")
	return b.String()
}

// Clean reads the title out of a model's reply: it keeps the first non-empty line, strips quoting, and
// returns "" for
// commentary about the title instead of a title.
func Clean(out string) string {
	var line string
	for l := range strings.SplitSeq(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			line = l
			break
		}
	}
	line = strings.TrimSpace(strings.Trim(line, "\"'`*#"))
	lower := strings.ToLower(line)
	for _, prefix := range []string{"the current title", "the title", "current title", "this title"} {
		if strings.HasPrefix(lower, prefix) {
			return ""
		}
	}
	for _, commentary := range []string{"already describes", "accurately describes", "already fits", "already accurate"} {
		if strings.Contains(lower, commentary) {
			return ""
		}
	}
	if utf8.RuneCountInString(line) > maxLen {
		line = strings.TrimSpace(string([]rune(line)[:maxLen]))
	}
	return line
}
