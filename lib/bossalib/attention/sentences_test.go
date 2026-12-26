package attention

import (
	"testing"
	"unicode/utf8"
)

// sentenceMaxRunes is what a list row can show of a reason without losing
// what it names.
const sentenceMaxRunes = 90

func TestFaultSentencesNameTheThing(t *testing.T) {
	t.Parallel()
	long := []string{"bazel / Test (ubuntu-latest, shard 3 of 8)", "lint", "unit-tests"}
	for _, tc := range []struct{ name, got, want string }{
		{"conflict", ConflictSentence("main"), "Conflicts with main"},
		{"conflict with an unknown base", ConflictSentence(""), "Merge conflict"},
		{"failing checks", FailingSentence([]string{"lint", "unit-tests", "lint"}), "lint, unit-tests failing"},
		{"failing with no names", FailingSentence(nil), "Checks failing"},
		{"a long check name", FailingSentence(long), "bazel / Test (ubuntu-latest, shard 3 of… and 2 more failing"},
		{"repair gave up on checks", RepairExhaustedSentence(RepairFault{IsFailing: true, FailingChecks: []string{"lint"}}, 5), "lint still failing after 5 repair attempts"},
		{"repair gave up on a conflict", RepairExhaustedSentence(RepairFault{IsConflict: true, Base: "main"}, 5), "Still conflicts with main after 5 repair attempts"},
		{"repair gave up on a review", RepairExhaustedSentence(RepairFault{IsChangesRequested: true}, 5), "Review still requests changes after 5 repair attempts"},
		{"repair gave up on an unreadable PR", RepairExhaustedSentence(RepairFault{}, 5), "Automatic repair gave up after 5 repair attempts"},
		{"signed out", SignedOutSentence("claude"), "claude cannot sign in · log in again on this machine"},
		{"one check", mergeSentenceFor(Input{ChecksTotal: 1, Verified: true}), "1 check passed, ready to merge"},
		{"no check count", mergeSentenceFor(Input{Verified: true}), "Ready to merge"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, tc.got, tc.want)
		}
		if n := utf8.RuneCountInString(tc.got); n > sentenceMaxRunes {
			t.Errorf("%s: %d runes, over %d", tc.name, n, sentenceMaxRunes)
		}
	}
}

// A paused repair's row word comes from the sentence bossd writes, so the two
// have to agree on each fault.
func TestPausedRepairPhraseFollowsTheSentence(t *testing.T) {
	t.Parallel()
	for sentence, want := range map[string]string{
		ConflictSentence("main") + " · auto-repair is paused":                "conflict",
		ConflictSentence("") + " · auto-repair is paused":                    "conflict",
		ChangesRequestedSentence + " · auto-repair is paused":                "findings",
		FailingSentence([]string{"lint"}) + " · auto-repair is off for this": "failing",
	} {
		if got := fixShort(RepairPausedAlertKey, sentence); got != want {
			t.Errorf("fixShort(%q) = %q, want %q", sentence, got, want)
		}
	}
}
