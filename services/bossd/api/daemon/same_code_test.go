package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/prstack"
	"github.com/recurser/bossd/internal/samecode"
)

// sameCodeWorld is a stackWorld whose two sessions both change cartTotal; a
// started first. Each has a chat of its own name, and told records what the
// chats were sent.
type sameCodeWorld struct {
	*stackWorld
	srv  *Server
	repo *models.Repo
	told []string
	// reviewed is the pull request somebody reviewed.
	reviewed int
}

func (w *sameCodeWorld) IsReviewed(_ context.Context, _ string, pr int) (bool, error) {
	return pr == w.reviewed, nil
}

func (w *sameCodeWorld) OwnWork(_ context.Context, _, branch, _ string) (samecode.Work, error) {
	const cart = "function cartTotal() {\n  return 1\n}\n"
	if branch != "a" && branch != "b" {
		return samecode.Work{}, nil
	}
	return samecode.Work{CommittedAt: time.Now(), Functions: samecode.Changed("cart.ts", cart, []samecode.Span{{Start: 2, Count: 1}})}, nil
}

// noPairs stores nothing; the daemon serves its own copy.
type noPairs struct{}

func (noPairs) Upsert(context.Context, domain.SameCodePair) error   { return nil }
func (noPairs) List(context.Context) ([]domain.SameCodePair, error) { return nil, nil }
func (noPairs) Delete(context.Context, string, string) error        { return nil }

// chatPerSession gives each session one chat of the same name.
type chatPerSession struct{ keepCurrentChatStore }

func (*chatPerSession) ListBySession(_ context.Context, id string) ([]*domain.AgentChat, error) {
	return []*domain.AgentChat{{AgentSessionID: id}}, nil
}

func newSameCodeWorld(t *testing.T) *sameCodeWorld {
	t.Helper()
	inner, srv, repo := newStackWorld(t)
	w := &sameCodeWorld{stackWorld: inner, srv: srv, repo: repo}
	w.sessions["a"].Title, w.sessions["b"].Title = "Coupons", "Gift cards"
	w.sessions["b"].CreatedAt = w.sessions["a"].CreatedAt.Add(time.Hour)
	srv.agentChats = &chatPerSession{}
	srv.SetSameCode(w, noPairs{})
	srv.provider = w
	repo.ShouldStackSameCode = true
	srv.tellAgent = func(_ context.Context, chat, text string) bool {
		w.told = append(w.told, chat+": "+text)
		return true
	}
	w.at("a", pb.ChatStatus_CHAT_STATUS_WORKING)
	w.at("b", pb.ChatStatus_CHAT_STATUS_WORKING)
	return w
}

func (w *sameCodeWorld) at(session string, status pb.ChatStatus) {
	w.srv.chatStatus.Update(session, status, time.Now())
}

func (w *sameCodeWorld) served(t *testing.T) *pb.SameCode {
	t.Helper()
	row, err := w.srv.sessions.Get(t.Context(), "b")
	if err != nil {
		t.Fatal(err)
	}
	p := &pb.Session{}
	w.srv.hydrateSameCode(t.Context(), p, row)
	return p.GetSameCode()
}

func (w *sameCodeWorld) assertTold(t *testing.T, want ...string) {
	t.Helper()
	if len(w.told) != len(want) {
		t.Fatalf("told %q; want %d messages", w.told, len(want))
	}
	for i, text := range want {
		chat, part, _ := strings.Cut(text, ": ")
		if !strings.HasPrefix(w.told[i], chat+": ") || !strings.Contains(w.told[i], part) {
			t.Errorf("message %d = %q; want %q", i, w.told[i], text)
		}
	}
	w.told = nil
}

func (w *sameCodeWorld) decide(t *testing.T, ignore bool) error {
	t.Helper()
	return w.srv.stackChange(t.Context(), &pb.UpdateSessionRequest{Id: "b", SameCode: &pb.SameCodeRequest{OtherSessionId: "a", ShouldIgnore: ignore}})
}

// A person sees it on the newer session, and one answer stacks it: both agents
// are told, and the branch moves once the newer one's turn is over.
func TestSameCode_APersonStacks_Sessions_AC559903(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newSameCodeWorld(t)
		w.srv.keepSameCode(t.Context(), w.repo)
		w.assertDid(t)
		w.assertTold(t)
		if got := w.served(t); got.GetState() != pb.SameCodeState_SAME_CODE_STATE_FOUND || got.GetFunctionName() != "cartTotal" || got.GetFile() != "cart.ts" || got.GetPrNumber() != 1 || got.GetOtherTitle() != "Coupons" {
			t.Fatalf("served %v; want cartTotal, shared with Coupons", got)
		}

		if err := w.decide(t, false); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		w.assertTold(t, `b: boss session stack-on "$BOSS_SESSION_ID" 1`, "a: Carry on with your task")
		w.assertDid(t)
		if got := w.served(t); got.GetState() != pb.SameCodeState_SAME_CODE_STATE_STACKING || !got.GetIsTold() || !got.GetIsOtherTold() {
			t.Fatalf("served %v; want it on its way, with both told", got)
		}

		w.at("b", pb.ChatStatus_CHAT_STATUS_IDLE)
		w.srv.keepSameCode(t.Context(), w.repo)
		w.assertDid(t, "move b main>a", "base #2 a", "link #2 on #1")
		if got := w.served(t); got.GetState() != pb.SameCodeState_SAME_CODE_STATE_STACKED {
			t.Errorf("served %v; want it stacked", got)
		}

		// Taking it off again is the last word.
		if err := w.srv.stackChange(t.Context(), &pb.UpdateSessionRequest{Id: "b", StackOn: &pb.StackOnRequest{}}); err != nil {
			t.Fatal(err)
		}
		w.did = nil
		w.at("b", pb.ChatStatus_CHAT_STATUS_WORKING)
		w.srv.keepSameCode(t.Context(), w.repo)
		w.assertDid(t)
		if got := w.served(t); got != nil {
			t.Errorf("still served %v", got)
		}
	})
}

func TestSameCode_Ignored_Sessions_AC559904(t *testing.T) {
	w := newSameCodeWorld(t)
	w.srv.keepSameCode(t.Context(), w.repo)
	if err := w.decide(t, true); err != nil {
		t.Fatal(err)
	}
	w.srv.keepSameCode(t.Context(), w.repo)
	w.assertDid(t)
	w.assertTold(t)
	if got := w.served(t); got != nil {
		t.Errorf("served %v after Ignore", got)
	}
	if err := w.decide(t, false); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("stacking what is no longer offered: %v", err)
	}
}

// Nobody watches an unattended session, so it is stacked without asking. When
// the two conflict its agent is asked once to put that right.
func TestSameCode_Unattended_Sessions_AC559905(t *testing.T) {
	w := newSameCodeWorld(t)
	w.sessions["b"].IsTmuxUnattended = true
	w.at("b", pb.ChatStatus_CHAT_STATUS_WORKING)
	w.srv.keepSameCode(t.Context(), w.repo)
	w.assertTold(t, "b: stack-on", "a: Push once your change")

	w.moveErr = domain.ErrRebaseConflict
	w.at("b", pb.ChatStatus_CHAT_STATUS_IDLE)
	for i := range 3 {
		w.results["b"] = prstack.Result{PRNumber: 2, HeadSHA: fmt.Sprint("head-", i)}
		w.srv.keepSameCode(t.Context(), w.repo)
	}
	w.assertTold(t, "b: the two conflict")
	if want := []string{"move b main>a", "move b main>a", "move b main>a"}; !slices.Equal(w.did, want) {
		t.Errorf("did %q; want one try for each new commit", w.did)
	}
}

// Moving a reviewed pull request changes the commits the review is about, so it
// waits for a person, also when the review comes after the decision.
func TestSameCode_ReviewedWaitsForAPerson_Sessions_AC568401(t *testing.T) {
	for name, isLate := range map[string]bool{"reviewed before": false, "reviewed while the move waits": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newSameCodeWorld(t)
				w.sessions["b"].IsTmuxUnattended = true
				if isLate {
					w.srv.keepSameCode(t.Context(), w.repo)
					w.assertTold(t, "b: stack-on", "a: Push once your change")
				}
				w.reviewed = 2
				if isLate {
					// Its agent is done too, so nothing would find the pair again.
					w.at("b", pb.ChatStatus_CHAT_STATUS_IDLE)
				}
				w.srv.keepSameCode(t.Context(), w.repo)
				w.srv.keepSameCode(t.Context(), w.repo)
				w.assertDid(t)
				w.assertTold(t)
				if got := w.served(t); got.GetState() != pb.SameCodeState_SAME_CODE_STATE_FOUND || !got.GetIsReviewed() {
					t.Fatalf("served %v; want it left to a person because it was reviewed", got)
				}

				if err := w.decide(t, false); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				w.at("b", pb.ChatStatus_CHAT_STATUS_IDLE)
				w.srv.keepSameCode(t.Context(), w.repo)
				w.assertDid(t, "move b main>a", "base #2 a", "link #2 on #1")
			})
		})
	}
}

// Sessions that are not in each other's way are left alone.
func TestSameCode_LeftAlone_Sessions_AC559906(t *testing.T) {
	for name, change := range map[string]func(w *sameCodeWorld){
		"the newer one is finished":    func(w *sameCodeWorld) { w.at("b", pb.ChatStatus_CHAT_STATUS_IDLE) },
		"an epic run orders it":        func(w *sameCodeWorld) { w.sessions["b"].EpicTrackerID = new("ACM-1") },
		"it is stacked already":        func(w *sameCodeWorld) { w.sessions["b"].BaseBranch = "elsewhere" },
		"the older one stands on it":   func(w *sameCodeWorld) { w.sessions["a"].BaseBranch = "b" },
		"they change different things": func(w *sameCodeWorld) { w.sessions["b"].BranchName = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			w := newSameCodeWorld(t)
			change(w)
			w.srv.keepSameCode(t.Context(), w.repo)
			if got := w.served(t); got != nil {
				t.Errorf("served %v", got)
			}
		})
	}
}

// Where the repository's switch is off nothing moves by itself, also what was
// decided before. A person can still stack the two.
func TestSameCode_SwitchedOffWaitsForAPerson_Sessions_AC568801(t *testing.T) {
	for name, isLate := range map[string]bool{"off before": false, "switched off while the move waits": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newSameCodeWorld(t)
				w.sessions["b"].IsTmuxUnattended = true
				if isLate {
					w.srv.keepSameCode(t.Context(), w.repo)
					w.assertTold(t, "b: stack-on", "a: Push once your change")
				}
				w.repo.ShouldStackSameCode = false
				if isLate {
					w.at("b", pb.ChatStatus_CHAT_STATUS_IDLE)
				}
				w.srv.keepSameCode(t.Context(), w.repo)
				w.srv.keepSameCode(t.Context(), w.repo)
				w.assertDid(t)
				w.assertTold(t)
				if got := w.served(t); got.GetState() != pb.SameCodeState_SAME_CODE_STATE_FOUND || got.GetIsReviewed() {
					t.Fatalf("served %v; want it left to a person, without a word about a review", got)
				}
			})
		})
	}
}

// An agent still at work on being told to stack is told not to, once.
func TestSameCode_SwitchedOffWithdrawsTheRequest_Sessions_AC568801(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newSameCodeWorld(t)
		w.sessions["b"].IsTmuxUnattended = true
		w.srv.keepSameCode(t.Context(), w.repo)
		w.assertTold(t, "b: stack-on", "a: Push once your change")
		w.repo.ShouldStackSameCode = false
		w.srv.keepSameCode(t.Context(), w.repo)
		w.srv.keepSameCode(t.Context(), w.repo)
		w.assertTold(t, "b: don't stack this session")
		w.assertDid(t)
	})
}

// A move that conflicted is left to a person too, and is tried again when they
// ask for it.
func TestSameCode_SwitchedOffAfterAConflict_Sessions_AC568801(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newSameCodeWorld(t)
		w.sessions["b"].IsTmuxUnattended = true
		w.moveErr = domain.ErrRebaseConflict
		w.results["b"] = prstack.Result{PRNumber: 2, HeadSHA: "head"}
		w.srv.keepSameCode(t.Context(), w.repo)
		w.at("b", pb.ChatStatus_CHAT_STATUS_IDLE)
		w.srv.keepSameCode(t.Context(), w.repo)
		w.assertTold(t, "b: stack-on", "a: Push once your change", "b: the two conflict")

		w.repo.ShouldStackSameCode = false
		w.srv.keepSameCode(t.Context(), w.repo)
		if got := w.served(t); got.GetState() != pb.SameCodeState_SAME_CODE_STATE_FOUND {
			t.Fatalf("served %v; want it left to a person", got)
		}
		if err := w.decide(t, false); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		w.srv.keepSameCode(t.Context(), w.repo)
		w.assertTold(t, "a: Push once your change", "b: the two conflict")
		w.assertDid(t, "move b main>a", "move b main>a")
	})
}
