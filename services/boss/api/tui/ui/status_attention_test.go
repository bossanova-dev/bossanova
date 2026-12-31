package ui

import (
	"context"
	"slices"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestProof_Sessions_AC208704(t *testing.T) {
	session := &pb.Session{Attention: &pb.SessionAttention{ProofUrl: "https://proof.test/page", Actions: []pb.AttentionAction{pb.AttentionAction_ATTENTION_ACTION_PROOF}}}
	for _, details := range []bool{false, true} {
		if got := AttentionFooter(session, details); len(got) != 1 || got[0] != "[p] review page" {
			t.Fatalf("missing proof control: %v", got)
		}
		if b, ok := AttentionBinding(session, "p", details); !ok || b.Action != pb.AttentionAction_ATTENTION_ACTION_PROOF {
			t.Fatal("proof shortcut is unavailable")
		}
	}
	var opened string
	got := AttentionActionCmd(t.Context(), nil, session, pb.AttentionAction_ATTENTION_ACTION_PROOF, func(url string) error { opened = url; return nil })()
	if opened != session.Attention.ProofUrl {
		t.Fatalf("opened %q, want proof page", opened)
	}
	if result, ok := got.(AttentionActionResultMsg); !ok || result.Err != nil || result.Action != pb.AttentionAction_ATTENTION_ACTION_PROOF {
		t.Fatalf("unexpected proof result %v", got)
	}
	if _, ok := AttentionBinding(&pb.Session{}, "p", true); ok {
		t.Fatal("proof shortcut must not act when unavailable")
	}
}

// proofCases is a session for each ProofTarget case, in its order: a proof
// page, a legacy video, then sessions with no proof target. A verify park on
// a PR with neither a page nor a video has none: [g]ithub opens its PR.
func proofCases() []struct {
	name    string
	session *pb.Session
	want    string
} {
	pr := "https://github.com/org/repo/pull/7"
	review := pb.AttentionKind_ATTENTION_KIND_REVIEW
	github, proof, video, merge := pb.AttentionAction_ATTENTION_ACTION_GITHUB, pb.AttentionAction_ATTENTION_ACTION_PROOF, pb.AttentionAction_ATTENTION_ACTION_VIDEO, pb.AttentionAction_ATTENTION_ACTION_MERGE
	return []struct {
		name    string
		session *pb.Session
		want    string
	}{
		{"proof page", &pb.Session{PrUrl: &pr, Attention: &pb.SessionAttention{Kind: review, ParkCodes: []string{"human-review:ui"}, Actions: []pb.AttentionAction{github, proof, merge}, ProofUrl: "https://proof.test/page", EvidenceUrl: "https://proof.test/video.mp4"}}, "https://proof.test/page"},
		{"legacy video", &pb.Session{PrUrl: &pr, Attention: &pb.SessionAttention{Kind: review, ParkCodes: []string{"human-review:ui"}, Actions: []pb.AttentionAction{github, video, merge}, EvidenceUrl: "https://proof.test/video.mp4"}}, "https://proof.test/video.mp4"},
		{"blocked park without proof", &pb.Session{PrUrl: &pr, Attention: &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_FIX, ParkCodes: []string{"ledger-open"}, Actions: []pb.AttentionAction{github}}}, ""},
		{"review park without proof", &pb.Session{PrUrl: &pr, Attention: &pb.SessionAttention{Kind: review, ParkCodes: []string{"human-review:ui"}, Actions: []pb.AttentionAction{github, merge}}}, ""},
		{"proof action without page", &pb.Session{PrUrl: &pr, Attention: &pb.SessionAttention{Kind: review, ParkCodes: []string{"human-review:ui"}, Actions: []pb.AttentionAction{github, proof, video, merge}}}, ""},
		{"none", &pb.Session{PrUrl: &pr, Attention: &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_MERGE, Actions: []pb.AttentionAction{merge, github}}}, ""},
	}
}

func TestProofTargetOrder_Sessions_AC208902(t *testing.T) {
	for _, tc := range proofCases() {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ProofTarget(tc.session)
			if got != tc.want || ok != (tc.want != "") {
				t.Fatalf("ProofTarget = %q, %v; want %q", got, ok, tc.want)
			}
			for _, details := range []bool{false, true} {
				footer := AttentionFooter(tc.session, details)
				if slices.Contains(footer, "[p] review page") != ok {
					t.Errorf("details=%v footer %v, want [p] proof listed exactly when there is a target", details, footer)
				}
				for _, label := range footer {
					if strings.HasPrefix(label, "[v]") {
						t.Errorf("details=%v footer offers %q", details, label)
					}
				}
				if _, bound := AttentionBinding(tc.session, "v", details); bound {
					t.Errorf("details=%v: v is bound", details)
				}
				b, bound := AttentionBinding(tc.session, "p", details)
				if bound != ok {
					t.Fatalf("details=%v: p bound=%v, want %v", details, bound, ok)
				}
				if !bound {
					continue
				}
				var opened string
				msg := AttentionActionCmd(t.Context(), nil, tc.session, b.Action, func(url string) error { opened = url; return nil })()
				if result, _ := msg.(AttentionActionResultMsg); opened != tc.want || result.Text != "Opened review page" {
					t.Errorf("details=%v: p opened %q (%q), want %q", details, opened, result.Text, tc.want)
				}
			}
		})
	}
}

// TestProofStandsWhereTheDaemonListedIt_Sessions_AC208902 keeps [p] proof between github and
// merge whether the daemon served PROOF or VIDEO.
func TestProofStandsWhereTheDaemonListedIt_Sessions_AC208902(t *testing.T) {
	for _, tc := range proofCases()[:2] {
		if got, want := AttentionFooter(tc.session, true), []string{"[g] github", "[p] review page"}; !slices.Equal(got[:min(2, len(got))], want) {
			t.Errorf("%s: details footer = %v, want it to open %v", tc.name, got, want)
		}
	}
}

type markReadyStub struct {
	AttentionClient
	marked string
}

func (s *markReadyStub) MarkDraftReady(_ context.Context, id string) error {
	s.marked = id
	return nil
}

func TestMarkReadyTakesTheDraftOutOfDraftOnceConfirmed_Sessions_AC568004(t *testing.T) {
	pr := int32(7)
	sess := &pb.Session{Id: "s1", PrNumber: &pr, Attention: &pb.SessionAttention{
		Kind: pb.AttentionKind_ATTENTION_KIND_FIX, Actions: []pb.AttentionAction{pb.AttentionAction_ATTENTION_ACTION_MARK_READY},
	}}
	stub := &markReadyStub{}
	for _, details := range []bool{false, true} {
		if got := AttentionFooter(sess, details); !slices.Contains(got, "[v] mark ready") {
			t.Errorf("details=%v footer = %v", details, got)
		}
	}
	state, _, ok := AttentionActionState{}.Start(t.Context(), stub, sess, "v", false, nil)
	if !ok || !state.Confirm.Active || stub.marked != "" {
		t.Fatalf("start = %+v, %v, marked %q", state, ok, stub.marked)
	}
	msg, _ := AttentionActionCmd(t.Context(), stub, sess, state.Action, nil)().(AttentionActionResultMsg)
	if stub.marked != "s1" || msg.Text != "PR #7 is ready for review" || msg.Err != nil {
		t.Fatalf("marked %q, result %+v", stub.marked, msg)
	}
}
