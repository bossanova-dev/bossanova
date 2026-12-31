package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	// taskPRName is a pull request named in a title, "PR #12" or "#12", and what is
	// said of it in parentheses. A word before it is not a name for certain:
	// "reverting PR #12" is another request.
	taskPRName = `(?:(?:PR|pull request) ?#?|#)(\d+)(?: \(([^()]*)\))?`
	// taskPRVerbs is what a person does to a pull request only while it is open.
	taskPRVerbs = taskPRVerb + `(?:(?: and | or |, or )` + taskPRVerb + `)*`
	taskPRVerb  = `(?:approve|review|merge|fix|repair|rebase|reject|close|send back|hand off|decide on)`
	taskPRReady = `ready(?: for review)?(?: if it is still a draft)?`
)

var (
	// taskPRTitles are the titles that ask for nothing but the pull request. Each
	// is the whole title: words after it can ask for something else, and no list
	// of words tells those apart.
	taskPRTitles = []*regexp.Regexp{
		// "Review and approve PR #12 (verify held it)"
		regexp.MustCompile(`(?i)^` + taskPRVerbs + ` ` + taskPRName + `[?.]?$`),
		// "Mark PR #12 ready for review if it is still a draft"
		regexp.MustCompile(`(?i)^mark ` + taskPRName + ` ` + taskPRReady + `[?.]?$`),
		// "PR #12: approve or merge it?", "PR #12: mark it ready for review"
		regexp.MustCompile(`(?i)^` + taskPRName + `: (?:mark it ` + taskPRReady + `|` + taskPRVerbs + `(?: it)?)[?.]?$`),
	}
	// taskPRReason is the only thing the parentheses may say, "verify held it: UI
	// behaviour unproven". Any other words in them can be a request of their own.
	taskPRReason = regexp.MustCompile(`(?i)^verify (?:held|failed|stopped)(?: it)?(?:: [\w -]+ (?:unproven|unverified|untested))?$`)
)

// NeedsOpenPR reports whether a task's title asks only for something about pull
// request number that nobody needs once it is merged or closed. A task closed by
// mistake is worse than one too many, so any other title counts as asking for more.
func NeedsOpenPR(title string, number int) bool {
	title = strings.TrimSpace(title)
	return slices.ContainsFunc(taskPRTitles, func(form *regexp.Regexp) bool {
		m := form.FindStringSubmatch(title)
		return m != nil && m[1] == strconv.Itoa(number) && (m[2] == "" || taskPRReason.MatchString(m[2]))
	})
}

// ErrPRMerged refuses a task about a pull request that is merged.
func ErrPRMerged(number int) error {
	return fmt.Errorf("%w: PR #%d is already merged, so nobody has to approve, fix or merge it. If you still need a person for something else, ask for that, and say in the title that the PR is merged",
		ErrHumanTaskInvalid, number)
}
