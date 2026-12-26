package upstream

import (
	"strings"

	"github.com/google/go-github/v76/github"
)

// payloadPullRequest returns the PR number a payload names, or 0. It only
// chooses which PR to read from GitHub.
func payloadPullRequest(eventType string, payload []byte) int {
	event, err := github.ParseWebHook(eventType, payload)
	if err != nil {
		return 0
	}
	switch e := event.(type) {
	case *github.PullRequestEvent:
		return e.GetPullRequest().GetNumber()
	case *github.PullRequestReviewEvent:
		return e.GetPullRequest().GetNumber()
	case *github.IssueCommentEvent:
		if e.GetIssue().IsPullRequest() {
			return e.GetIssue().GetNumber()
		}
	case *github.CheckRunEvent:
		if prs := e.GetCheckRun().PullRequests; len(prs) > 0 {
			return prs[0].GetNumber()
		}
	case *github.CheckSuiteEvent:
		if prs := e.GetCheckSuite().PullRequests; len(prs) > 0 {
			return prs[0].GetNumber()
		}
	}
	return 0
}

// payloadSaysPREnded reports whether a payload claims its PR was merged or
// closed. The claim is never acted on: it only earns re-reads (recheckPREnd).
func payloadSaysPREnded(eventType string, payload []byte) bool {
	if eventType != "pull_request" {
		return false
	}
	event, err := github.ParseWebHook(eventType, payload)
	if err != nil {
		return false
	}
	pr, ok := event.(*github.PullRequestEvent)
	return ok && pr.GetAction() == "closed"
}

// pushedBranch returns the branch a push event moved. ok is false for an
// unparsable payload, a tag push or a branch deletion.
func pushedBranch(payload []byte) (branch string, ok bool) {
	event, err := github.ParseWebHook("push", payload)
	if err != nil {
		return "", false
	}
	push, isPush := event.(*github.PushEvent)
	if !isPush || push.GetDeleted() {
		return "", false
	}
	branch, ok = strings.CutPrefix(push.GetRef(), "refs/heads/")
	return branch, ok && branch != ""
}
