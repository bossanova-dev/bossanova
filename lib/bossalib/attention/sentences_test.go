package attention

import (
	"testing"
	"unicode/utf8"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// sentenceMaxRunes is what a list row can show of a reason without losing
// what it names.
const sentenceMaxRunes = 110

func TestFaultSentencesNameTheThing(t *testing.T) {
	t.Parallel()
	long := []string{"bazel / Test (ubuntu-latest, shard 3 of 8)", "lint", "unit-tests"}
	for _, tc := range []struct{ name, got, want string }{
		{"conflict", ConflictSentence("main"), "It conflicts with main, and no agent is resolving it."},
		{"conflict with an unknown base", ConflictSentence(""), "It has a merge conflict, and no agent is resolving it."},
		{"one review problem", FaultSentence(Fault{IsFailing: true, IsReview: true, ReviewProblems: 1}, NoFixerRunning), "The review found 1 problem, and no agent is fixing it."},
		{"review problems", FaultSentence(Fault{IsFailing: true, IsReview: true, ReviewProblems: 3}, NoFixerRunning), "The review found 3 problems, and no agent is fixing them."},
		{"a review without a count", FaultSentence(Fault{IsFailing: true, IsReview: true}, NoFixerPaused), "The review found problems. Automatic fixes are paused for this session."},
		{"changes requested", FaultSentence(Fault{IsChangesRequested: true}, NoFixerRunning), "Its review asked for changes, and no agent is making them."},
		{"failing checks", FaultSentence(Fault{IsFailing: true, FailingChecks: []string{"lint", "unit-tests", "lint"}}, NoFixerRunning), "Its checks fail (lint, unit-tests), and no agent is fixing them."},
		{"failing with no names", FaultSentence(Fault{IsFailing: true}, NoFixerInRepo), "Its checks fail. Agents don’t fix that by themselves in this repository."},
		{"a long check name", FaultSentence(Fault{IsFailing: true, FailingChecks: long}, NoFixerRunning), "Its checks fail (bazel / Test (ubuntu-latest, shard 3 of… and 2 more), and no agent is fixing them."},
		{"repair gave up on checks", RepairExhaustedSentence(Fault{IsFailing: true, FailingChecks: []string{"lint"}}, 5), "An agent tried 5 times and couldn’t fix the checks (lint)."},
		{"repair gave up on a conflict", RepairExhaustedSentence(Fault{IsConflict: true, Base: "main"}, 5), "An agent tried 5 times and couldn’t resolve the conflict with main."},
		{"repair gave up on requested changes", RepairExhaustedSentence(Fault{IsChangesRequested: true}, 5), "An agent tried 5 times and couldn’t make the changes its review asked for."},
		{"repair gave up on the review", RepairExhaustedSentence(Fault{IsFailing: true, IsReview: true}, 5), "An agent tried 5 times and couldn’t fix what the review found."},
		{"repair gave up on an unreadable PR", RepairExhaustedSentence(Fault{}, 5), "An agent tried 5 times and couldn’t fix this pull request."},
		{"signed out", SignedOutSentence("claude"), "claude cannot sign in · log in again on this machine"},
		{"a repair to come", RepairDueSentence(Fault{IsFailing: true, IsReview: true, ReviewProblems: 1}), "The review found 1 problem. An agent starts fixing it in a few minutes."},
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
// have to agree on each fault, also with what an older bossd wrote.
func TestPausedRepairPhraseFollowsTheSentence(t *testing.T) {
	t.Parallel()
	for sentence, want := range map[string]string{
		FaultSentence(Fault{IsConflict: true, Base: "main"}, NoFixerPaused):  "conflict",
		FaultSentence(Fault{IsConflict: true}, NoFixerPaused):                "conflict",
		FaultSentence(Fault{IsChangesRequested: true}, NoFixerPaused):        "findings",
		FaultSentence(Fault{IsFailing: true, IsReview: true}, NoFixerPaused): "findings",
		FaultSentence(Fault{IsFailing: true}, NoFixerInRepo):                 "failing",
		"Conflicts with main · auto-repair is paused":                        "conflict",
		"Merge conflict · auto-repair is paused":                             "conflict",
		"Review requested changes · auto-repair is paused":                   "findings",
		"lint failing · auto-repair is off for this repo":                    "failing",
	} {
		if got := fixShort(RepairPausedAlertKey, sentence); got != want {
			t.Errorf("fixShort(%q) = %q, want %q", sentence, got, want)
		}
	}
}

func TestSupervisedKeepsWhatAsksThePerson_Sessions_AC569402(t *testing.T) {
	supervised := SupervisedSentence("SO Supervisor", "It conflicts with next.")
	if want := "SO Supervisor looks after this. It conflicts with next."; supervised != want {
		t.Fatalf("sentence = %q, want %q", supervised, want)
	}
	fault := &FixFact{AlertKey: MergeConflictAlertKey, Sentence: "It conflicts with next."}
	for name, tc := range map[string]struct {
		in   Input
		want pb.AttentionKind
	}{
		"nothing asked": {Input{Fix: fault, Supervised: supervised}, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS},
		"a question":    {Input{Fix: fault, Supervised: supervised, QuestionChatID: "c", QuestionText: "Which?"}, pb.AttentionKind_ATTENTION_KIND_QUESTION},
		"a task":        {Input{Fix: fault, Supervised: supervised, Task: &TaskFact{}}, pb.AttentionKind_ATTENTION_KIND_QUESTION},
		// Its MERGE would be refused while the fault stands.
		"a sign-off": {Input{Fix: fault, Supervised: supervised, ParkCodes: []string{"human-merge"}}, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS},
		"a sign-in":  {Input{Fix: &FixFact{AlertKey: AuthWedgeAlertKey}}, pb.AttentionKind_ATTENTION_KIND_FIX},
	} {
		if got := Compute(tc.in); got.GetKind() != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}
