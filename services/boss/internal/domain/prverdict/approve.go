package prverdict

import (
	"fmt"
	"strings"
	"unicode"
)

// ApproveCommand is the shell command that accepts pr as it stands. repo keeps
// it to one session when two repositories share a PR number.
func ApproveCommand(pr int32, repo string) string {
	if pr <= 0 {
		return ""
	}
	if repo == "" || containsControlChar(repo) {
		return fmt.Sprintf("boss pr approve %d", pr)
	}
	return fmt.Sprintf("boss pr approve %d --repo %s", pr, ShellQuoteRepo(repo))
}

func containsControlChar(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// ShellQuoteRepo quotes a repository slug only when a shell would split it.
func ShellQuoteRepo(s string) string {
	if s == "" {
		return "''"
	}
	for _, r := range s {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '_' || r == '.' || r == '/' || r == '-':
		default:
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
	}
	return s
}
