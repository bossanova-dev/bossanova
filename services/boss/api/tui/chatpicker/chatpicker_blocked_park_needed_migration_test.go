package chatpicker

import "testing"

// An open-checklist park says so and what the operator can do, then lists
// each open item in the plain words the park note recorded.
func TestBlockedParkNeededListsEachOpenItemAsABullet_ChatPicker_AC533701(t *testing.T) {
	a := parkSession("ledger-open", "The Acceptance criteria section is missing.", "Open question: which region first?")
	want := "The pull request's checklist is not finished.\nWhat you can do: Ask a chat to finish it.\n  • The Acceptance criteria section is missing.\n  • Open question: which region first?"
	if got := fixNeeded(a); got != want {
		t.Fatalf("fixNeeded = %q, want %q", got, want)
	}
}
