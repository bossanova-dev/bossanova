package upstream

import (
	"os"
	"path/filepath"
	"testing"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()

	payload, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}

	return payload
}

func TestPayloadPullRequest(t *testing.T) {
	for _, tc := range []struct {
		eventType string
		payload   []byte
		want      int
	}{
		{"pull_request", loadFixture(t, "pull_request_closed_draft_203.json"), 203},
		{"pull_request_review", loadFixture(t, "pull_request_review_changes_requested.json"), 345},
		{"issue_comment", loadFixture(t, "issue_comment_pr.json"), 345},
		{"issue_comment", loadFixture(t, "issue_comment_plain_issue.json"), 0},
		{"check_run", loadFixture(t, "check_run_completed_failure.json"), 345},
		{"check_run", []byte(`{"check_run":{}}`), 0},
		{"check_suite", loadFixture(t, "check_suite_completed_success.json"), 345},
		{"push", []byte(`{"ref":"refs/heads/main"}`), 0},
		{"made_up", []byte(`{"number":15}`), 0},
		{"pull_request", []byte(`{`), 0},
	} {
		if got := payloadPullRequest(tc.eventType, tc.payload); got != tc.want {
			t.Errorf("payloadPullRequest(%q, %s) = %d, want %d", tc.eventType, tc.payload, got, tc.want)
		}
	}
}

func TestPayloadSaysPREnded(t *testing.T) {
	for _, tc := range []struct {
		eventType string
		payload   []byte
		want      bool
	}{
		{"pull_request", loadFixture(t, "pull_request_closed_merged.json"), true},
		{"pull_request", loadFixture(t, "pull_request_closed_unmerged.json"), true},
		{"pull_request", loadFixture(t, "pull_request_synchronize_conflict.json"), false},
		{"pull_request_review", loadFixture(t, "pull_request_closed_merged.json"), false},
		{"pull_request", []byte(`{`), false},
	} {
		if got := payloadSaysPREnded(tc.eventType, tc.payload); got != tc.want {
			t.Errorf("payloadSaysPREnded(%q, %s) = %v, want %v", tc.eventType, tc.payload, got, tc.want)
		}
	}
}
