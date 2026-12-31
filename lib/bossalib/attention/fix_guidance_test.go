package attention

import (
	"slices"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const approve = "boss pr approve 12 --repo acme/web"

func TestEveryParkFaultSaysWhatIsWrongAndWhatToDo(t *testing.T) {
	for code, info := range knownParkCodes {
		if info.signOff {
			continue
		}
		problems, choice := FixGuidance(&pb.SessionAttention{ParkCodes: []string{code}, Sentence: "raw sentence"}, approve)
		if len(problems) != 1 || problems[0] == unknownParkGuidance.problem || choice == "" {
			t.Errorf("%s: problems = %q, choice = %q, want its own words", code, problems, choice)
		}
	}
}

func TestFixGuidance(t *testing.T) {
	resume := []pb.AttentionAction{pb.AttentionAction_ATTENTION_ACTION_RESUME}
	for _, tc := range []struct {
		name     string
		a        *pb.SessionAttention
		problems []string
		choice   string
	}{
		{
			name:     "a waivable park names the command that accepts it",
			a:        &pb.SessionAttention{ParkCodes: []string{"extension-failed"}, ConfidenceLevel: pb.ConfidenceLevel_CONFIDENCE_LEVEL_HIGH},
			problems: []string{parkFixGuidance["extension-failed"].problem},
			choice:   "If you are happy with the pull request, accept it without that check:\n  " + approve,
		},
		{
			name:     "sign-offs beside a fault are not faults",
			a:        &pb.SessionAttention{ParkCodes: []string{"human-review:ui,repair-exhausted"}},
			problems: []string{parkFixGuidance["repair-exhausted"].problem},
			choice:   parkFixGuidance["repair-exhausted"].choice,
		},
		{
			name:     "a trial park cannot be approved, whatever else failed",
			a:        &pb.SessionAttention{ParkCodes: []string{"extension-failed", "trial-policy"}},
			problems: []string{parkFixGuidance["extension-failed"].problem, parkFixGuidance["trial-policy"].problem},
			choice:   parkFixGuidance["trial-policy"].choice,
		},
		{
			name:     "a ticket outside verify's selection reads the rule it failed",
			a:        &pb.SessionAttention{ParkCodes: []string{ParkCodeTicketNotSelected}, Sentence: ticketNotSelectedSentences["creators"]},
			problems: []string{"Ticket's creator is outside verify's selection."},
			choice:   "Merge by hand.",
		},
		{
			name:     "a cut sentence keeps its ellipsis",
			a:        &pb.SessionAttention{AlertKey: BlockedAlertKey, Sentence: "Run blocked: no space…", Actions: resume},
			problems: []string{"Run blocked: no space…"},
			choice:   "Open a chat and tell the agent how to go on.",
		},
		{
			name:     "an unknown code",
			a:        &pb.SessionAttention{ParkCodes: []string{"brand-new", "brand-newer"}},
			problems: []string{unknownParkGuidance.problem},
			choice:   unknownParkGuidance.choice,
		},
		{
			name:     "a conflict",
			a:        &pb.SessionAttention{AlertKey: MergeConflictAlertKey, Sentence: ConflictSentence("main"), Actions: resume},
			problems: []string{"It conflicts with main, and no agent is resolving it."},
			choice:   "Ask a chat to resolve the conflict.",
		},
		{
			name:     "a signed-out agent",
			a:        &pb.SessionAttention{AlertKey: AuthWedgeAlertKey, Sentence: "Claude is signed out", Actions: resume},
			problems: []string{"Claude is signed out."},
			choice:   "Sign the agent in again, then open a chat and tell it to carry on.",
		},
		{
			name:     "a session that lost its files",
			a:        &pb.SessionAttention{AlertKey: BlockedAlertKey, Sentence: "Agent ended before setup", Actions: []pb.AttentionAction{pb.AttentionAction_ATTENTION_ACTION_DISMISS, pb.AttentionAction_ATTENTION_ACTION_TRACKER}},
			problems: []string{"Agent ended before setup."},
			choice:   "This session's files are gone, so no chat can carry on with it. Archive it.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problems, choice := FixGuidance(tc.a, approve)
			if !slices.Equal(problems, tc.problems) || choice != tc.choice {
				t.Errorf("FixGuidance = %q, %q; want %q, %q", problems, choice, tc.problems, tc.choice)
			}
		})
	}
}

// A bare "⨯ fix" says nothing, so every known fault has words that fit.
func TestEveryParkFaultHasAStatusThatNamesIt(t *testing.T) {
	for code, info := range knownParkCodes {
		if info.signOff {
			continue
		}
		phrase, _ := fixStatus(&pb.SessionAttention{ParkCodes: []string{code}})
		if phrase == phraseFix || !strings.HasPrefix(phrase, ProblemMark) {
			t.Errorf("%s reads %q", code, phrase)
		}
	}
}
