package callback

import (
	"strconv"
	"strings"
	"testing"

	"github.com/recurser/bossd/internal/domain"

	"github.com/recurser/bossalib/contract/plugin/userturn"
	"github.com/recurser/bossalib/models"
)

func TestBuildCallbackPrompt_ContainsStructuredFields(t *testing.T) {
	group := "grp-123"
	cb := &domain.GitHubCallback{
		ID:           "cb-abc",
		GroupID:      &group,
		TargetChatID: "chat-1",
		RepoOwner:    "acme",
		RepoName:     "widgets",
		PRNumber:     42,
		Trigger:      models.GitHubCallbackTriggerMerged,
		Message:      "please rebase the follow-up branch",
	}

	got := BuildCallbackPrompt(cb, "merged")

	want := "GitHub callback: merged (verified) · acme/widgets#42 · id cb-abc · group grp-123\n" +
		"https://github.com/acme/widgets/pull/42\n\n" +
		"please rebase the follow-up branch\n"
	if got != want {
		t.Errorf("prompt = %q, want %q", got, want)
	}
}

func TestBuildCallbackPrompt_UngroupedOmitsGroup(t *testing.T) {
	cb := &domain.GitHubCallback{
		ID:        "cb-1",
		RepoOwner: "o",
		RepoName:  "r",
		PRNumber:  1,
		Trigger:   models.GitHubCallbackTriggerClosed,
		Message:   "x",
	}
	got := BuildCallbackPrompt(cb, "closed")
	if strings.Contains(got, "group") {
		t.Errorf("ungrouped callback should not render group\n%s", got)
	}
}

func TestBuildCallbackPrompt_DivergingVerifiedStateIsReadable(t *testing.T) {
	cb := &domain.GitHubCallback{
		ID:        "cb-1",
		RepoOwner: "o",
		RepoName:  "r",
		PRNumber:  1,
		Trigger:   models.GitHubCallbackTriggerClosed,
		Message:   "x",
	}

	got := BuildCallbackPrompt(cb, "merged")
	if !strings.Contains(got, "GitHub callback: closed (verified merged) · o/r#1 · id cb-1") {
		t.Errorf("diverging verified state should be visible in header\n%s", got)
	}
}

func TestBuildCallbackPrompt_RetrySaysItRepeats(t *testing.T) {
	cb := &domain.GitHubCallback{
		ID:        "cb-retry",
		RepoOwner: "o",
		RepoName:  "r",
		PRNumber:  1,
		Trigger:   models.GitHubCallbackTriggerClosed,
		Message:   "x",
	}
	waitID := "wait-1"
	for _, blocked := range []*string{nil, &waitID} {
		cb.BlockedGitHubCallbackID = blocked
		for attempts, want := range []bool{false, true} {
			cb.AttemptCount = attempts
			header, _, _ := strings.Cut(BuildCallbackPrompt(cb, "closed"), "\n")
			if got := strings.HasSuffix(header, " · repeat delivery, attempt 2"); got != want {
				t.Errorf("blocked=%v attempts=%d: header = %q, says it repeats = %v, want %v", blocked != nil, attempts, header, got, want)
			}
		}
	}
}

func TestBuildCallbackPrompt_ReproducesTheMessageVerbatim(t *testing.T) {
	message := "line one\n  indented «two»\n\nlast"
	cb := &domain.GitHubCallback{
		ID:        "cb-2",
		RepoOwner: "o",
		RepoName:  "r",
		PRNumber:  7,
		Trigger:   models.GitHubCallbackTriggerChecksFailed,
		Message:   message,
	}
	if got := BuildCallbackPrompt(cb, "checks_failed"); !strings.HasSuffix(got, "\n\n"+message+"\n") {
		t.Errorf("message not reproduced verbatim: %q", got)
	}
}

// The transcript readers recognise a callback only by the header this prompt
// writes, so a change to the header must keep them recognising it.
func TestBuildCallbackPrompt_ReadsBackAsAGitHubEvent(t *testing.T) {
	group := "grp-123"
	for _, cb := range []*domain.GitHubCallback{
		{ID: "cb-1", RepoOwner: "acme", RepoName: "widgets.go", PRNumber: 42, Trigger: models.GitHubCallbackTriggerChecksPassed, Message: "merge it"},
		{ID: "cb-2", GroupID: &group, RepoOwner: "acme", RepoName: "widgets", PRNumber: 7, Trigger: models.GitHubCallbackTriggerMerged, Message: "", AttemptCount: 2},
	} {
		got := userturn.Classify(BuildCallbackPrompt(cb, "checks_failed"))
		want := userturn.Turn{Kind: userturn.Event, Event: userturn.Notice{
			Source: userturn.SourceGitHub,
			Text:   strings.ReplaceAll(string(cb.Trigger), "_", " ") + " on acme/" + cb.RepoName + "#" + strconv.Itoa(cb.PRNumber),
			URL:    "https://github.com/acme/" + cb.RepoName + "/pull/" + strconv.Itoa(cb.PRNumber),
		}}
		if got != want {
			t.Errorf("Classify(prompt for %s) = %+v, want %+v", cb.ID, got, want)
		}
	}
}
