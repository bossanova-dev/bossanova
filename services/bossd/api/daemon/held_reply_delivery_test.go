package server

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/domain"
)

// deskStore is the real queue with a fault or an event put in its way.
type deskStore struct {
	heldReplyStore
	afterCreate func(id string)
	failRecords atomic.Int32
	textsRead   atomic.Int32
}

func (s *deskStore) Create(ctx context.Context, r domain.HeldReply) (string, error) {
	id, err := s.heldReplyStore.Create(ctx, r)
	if err == nil && s.afterCreate != nil {
		s.afterCreate(id)
	}
	return id, err
}

func (s *deskStore) Get(ctx context.Context, id string) (domain.HeldReply, error) {
	s.textsRead.Add(1)
	return s.heldReplyStore.Get(ctx, id)
}

func (s *deskStore) Delete(ctx context.Context, id string) error {
	if s.failRecords.Add(-1) >= 0 {
		return errors.New("database is locked")
	}
	return s.heldReplyStore.Delete(ctx, id)
}

func (s *deskStore) MarkUndelivered(ctx context.Context, id string, state domain.HeldReplyState, reason string) error {
	if s.failRecords.Add(-1) >= 0 {
		return errors.New("database is locked")
	}
	return s.heldReplyStore.MarkUndelivered(ctx, id, state, reason)
}

func mayWake(req *pb.SendChatMessageRequest) { req.WakeIfAsleep = true }

// fallAsleep ends the chat's agent, as the idle reaper or a reboot does.
func (w *heldWorld) fallAsleep() {
	_ = w.pane.KillSession(w.ctx, "chat")
	w.pane.show(paneFree)
}

func (w *heldWorld) stopChat() {
	w.t.Helper()
	if err := w.srv.StopChat(w.ctx, &pb.StopChatCommand{SessionId: w.sessionID, AgentSessionId: "agent-1"}); err != nil {
		w.t.Fatalf("StopChat: %v", err)
	}
	w.pane.show(paneFree)
}

func (w *heldWorld) expectAsleep(wantStarts int) {
	w.t.Helper()
	if starts := w.pane.startCount(); starts != wantStarts {
		w.t.Fatalf("the chat was started %d times, want %d", starts, wantStarts)
	}
}

func TestHeldReply_WaitsWhileCloudControlIsUndecided_Chat_AC534610(t *testing.T) {
	fromWeb := func(w *heldWorld) {
		w.pane.show(panePermission)
		if _, err := w.sendRequest(w.cloud(w.ctx, true), func(req *pb.SendChatMessageRequest) { req.Message = "from the web" }); err != nil {
			t.Fatalf("send: %v", err)
		}
		w.pane.show(paneFree)
	}
	t.Run("until it can be checked", func(t *testing.T) {
		inHeldWorld(t, func(w *heldWorld) {
			var isOnline atomic.Bool
			w.srv.SetHeldReplies(w.replies, func(ctx context.Context, _ string) (context.Context, error) {
				if !isOnline.Load() {
					return ctx, errors.New("dial tcp: no route to host")
				}
				return w.cloud(ctx, true), nil
			})
			fromWeb(w)
			w.run()
			w.settle()
			w.pane.expectTyped(t)
			if held := w.expectHeld(stateWaiting); held[0].GetReason() != heldForCloudCheck {
				t.Fatalf("reason = %q, want %q", held[0].GetReason(), heldForCloudCheck)
			}
			isOnline.Store(true)
			w.settle()
			w.pane.expectTyped(t, "from the web")
			w.expectHeld()
		})
	})
	t.Run("when the last check before typing refuses", func(t *testing.T) {
		inHeldWorld(t, func(w *heldWorld) {
			var isAllowed atomic.Bool
			w.srv.SetHeldReplies(w.replies, func(ctx context.Context, _ string) (context.Context, error) {
				return w.cloud(ctx, isAllowed.Load()), nil
			})
			fromWeb(w)
			w.run()
			w.settle()
			w.pane.expectTyped(t)
			w.expectHeld(stateWaiting)
			isAllowed.Store(true)
			w.settle()
			w.pane.expectTyped(t, "from the web")
		})
	})
	t.Run("when the daemon stops during the check", func(t *testing.T) {
		inHeldWorld(t, func(w *heldWorld) {
			w.srv.SetHeldReplies(w.replies, func(ctx context.Context, _ string) (context.Context, error) {
				<-ctx.Done()
				return ctx, domain.ErrCloudTarget
			})
			fromWeb(w)
			w.run()
			synctest.Wait()
			w.stop()
			w.pane.expectTyped(t)
			w.expectHeld(stateWaiting)
		})
	})
}

func TestHeldReply_WaitsForAScreenWithNoComposer_Chat_AC534611(t *testing.T) {
	const unreadable = "a screen this daemon cannot read"
	for name, isAsleep := range map[string]bool{"in a running chat": false, "in one it has just woken": true} {
		t.Run(name, func(t *testing.T) {
			inHeldWorld(t, func(w *heldWorld) {
				w.pane.show(panePermission)
				w.hold("carry on", mayWake)
				if isAsleep {
					w.fallAsleep()
				}
				w.pane.show(unreadable)
				w.run()
				w.settle()
				w.pane.expectTyped(t)
				if held := w.expectHeld(stateWaiting); held[0].GetReason() != heldUntilReady {
					t.Fatalf("reason = %q, want %q", held[0].GetReason(), heldUntilReady)
				}
				w.pane.show(paneFree)
				w.settle()
				w.pane.expectTyped(t, "carry on")
			})
		})
	}
}

func TestHeldReplies_AStoppedChatStaysAsleep_Chat_AC534612(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.run()
		w.pane.show(panePermission)
		w.hold("first", mayWake)
		w.hold("second", mayWake)
		w.stopChat()
		w.settle()
		w.pane.expectTyped(t)
		w.expectAsleep(0)
		for _, reply := range w.expectHeld(stateWaiting, stateWaiting) {
			if reply.GetReason() != domain.HeldReplyAsleep {
				t.Fatalf("reason = %q, want %q", reply.GetReason(), domain.HeldReplyAsleep)
			}
		}

		w.hold("third", mayWake)
		w.settle()
		w.pane.expectTyped(t, "first", "second", "third")
		w.expectAsleep(1)
		w.expectHeld()
	})
}

func TestHeldReplies_AnyOfThemMayWakeTheChat_Chat_AC534609(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(panePermission)
		w.hold("may not wake it")
		w.hold("may wake it", mayWake)
		w.fallAsleep()
		w.run()
		w.settle()
		w.pane.expectTyped(t, "may not wake it", "may wake it")
		w.expectAsleep(1)
	})
}

func TestHeldReply_TriesAFailedStartAgain_Chat_AC534609(t *testing.T) {
	t.Run("and is typed once one works", func(t *testing.T) {
		inHeldWorld(t, func(w *heldWorld) {
			w.pane.failStarts = maxHeldReplyWakes - 1
			w.pane.show(panePermission)
			w.hold("carry on", mayWake)
			w.fallAsleep()
			w.run()
			synctest.Wait()
			if held := w.expectHeld(stateWaiting); held[0].GetReason() != heldForStart {
				t.Fatalf("reason = %q, want %q", held[0].GetReason(), heldForStart)
			}
			w.settle()
			w.pane.expectTyped(t, "carry on")
			w.expectHeld()
		})
	})
	t.Run("but not for ever", func(t *testing.T) {
		inHeldWorld(t, func(w *heldWorld) {
			w.pane.failStarts = 100
			w.pane.show(panePermission)
			w.hold("may not wake it")
			w.hold("carry on", mayWake)
			w.fallAsleep()
			w.run()
			w.settle()
			w.settle()
			w.expectAsleep(maxHeldReplyWakes)
			held := w.expectHeld(stateWaiting, stateFailed)
			if held[0].GetReason() != domain.HeldReplyAsleep || held[1].GetReason() != failedWake {
				t.Fatalf("held = %v, want the first asleep and the second failed", held)
			}
		})
	})
}

func TestHeldReply_LeavesAChatAloneWhileItsPaneIsReplaced_Chat_AC534613(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(panePermission)
		w.hold("carry on", mayWake)
		release, err := w.srv.lifecycle.ChatPanes().Turn("agent-1").Acquire(w.ctx, time.Second)
		if err != nil {
			t.Fatalf("take the pane as a switch does: %v", err)
		}
		w.fallAsleep()
		w.run()
		w.settle()
		w.settle()
		w.expectAsleep(0)
		w.pane.expectTyped(t)
		release()
		w.settle()
		w.settle()
		w.pane.expectTyped(t, "carry on")
	})
}

func TestSendChatMessage_WhileItsChatIsBusy_Chat_AC534614(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		release, err := w.srv.lifecycle.ChatPanes().Turn("agent-1").Acquire(w.ctx, time.Second)
		if err != nil {
			t.Fatalf("take the pane: %v", err)
		}
		send := func(ctx context.Context, text string, shouldHold bool) (*pb.SendChatMessageResponse, error) {
			started := time.Now()
			resp, err := w.sendRequest(ctx, func(req *pb.SendChatMessageRequest) { req.Message, req.ShouldHoldIfBlocked = text, shouldHold })
			// bosso gives up on the daemon after 30 seconds.
			if waited := time.Since(started); waited >= 30*time.Second {
				t.Errorf("send %q was answered after %s", text, waited)
			}
			return resp, err
		}
		if resp, err := send(w.ctx, "refused", false); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("send = %v, %v; want FailedPrecondition", resp, err)
		}
		started := time.Now()
		const shortWait = time.Second
		if resp, err := send(WithChatPaneWait(w.ctx, shortWait), "refused at once", false); err == nil || time.Since(started) != shortWait {
			t.Fatalf("send that waits a second = %v, %v after %s", resp, err, time.Since(started))
		}
		gone, cancel := context.WithTimeout(w.ctx, time.Second)
		defer cancel()
		for _, shouldHold := range []bool{false, true} {
			if resp, err := send(gone, "abandoned", shouldHold); err == nil {
				t.Fatalf("send for a caller that has gone = %v, want an error", resp)
			}
		}
		if resp, err := send(w.ctx, "held", true); err != nil || resp.GetDelivered() || resp.GetHeldReplyId() == "" {
			t.Fatalf("send = %v, %v; want it held", resp, err)
		}
		if held := w.expectHeld(stateWaiting); held[0].GetReason() != heldForTurn {
			t.Fatalf("reason = %q, want %q", held[0].GetReason(), heldForTurn)
		}
		release()
		w.run()
		w.settle()
		w.pane.expectTyped(t, "held")
	})
}

func TestWithdrawHeldReply_OvertakingTheSendKeepsItsFiles_Chat_AC534606(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.srv.chatAttachments = &fakeChatAttachments{chatID: "agent-1", uploader: "user-alice", paths: map[string]string{"up-1": attachmentPath1}}
		withFile := func(req *pb.SendChatMessageRequest) {
			req.ActingUserId, req.AttachmentUploadIds = "user-alice", []string{"up-1"}
		}
		store := &deskStore{heldReplyStore: w.replies}
		store.afterCreate = func(id string) {
			store.afterCreate = nil
			if got, err := w.withdraw(id); err != nil || len(got.GetReply().GetAttachments()) != 1 {
				t.Errorf("withdraw = %v, %v; want the file back", got, err)
			}
		}
		w.keep(store)
		w.pane.show(panePermission)
		w.hold("what is this?", withFile)
		w.expectHeld()
		w.hold("what is this, again?", withFile)
	})
}

func TestSendChatMessage_AChatKeepsALimitedNumberOfReplies_Chat_AC534615(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(panePermission)
		var ids []string
		for range maxHeldReplies {
			ids = append(ids, w.hold("again"))
		}
		one := func(req *pb.SendChatMessageRequest) { req.Message = "one more" }
		if resp, err := w.sendRequest(w.ctx, one); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("send = %v, %v; want FailedPrecondition", resp, err)
		}
		if _, err := w.withdraw(ids[0]); err != nil {
			t.Fatalf("withdraw: %v", err)
		}
		if resp, err := w.sendRequest(w.ctx, one); err != nil || resp.GetHeldReplyId() == "" {
			t.Fatalf("send after taking one back = %v, %v; want it held", resp, err)
		}
		if n := len(w.transcript()); n != maxHeldReplies {
			t.Fatalf("%d replies are held, want %d", n, maxHeldReplies)
		}
	})
}

func TestHeldReply_ABlockedTerminalCostsNoReads_Chat_AC534615(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		if _, err := w.database.ExecContext(w.ctx, `UPDATE agent_chats SET agent_name = 'codex'`); err != nil {
			t.Fatalf("make it a Codex chat: %v", err)
		}
		w.srv.agentClients = agent.NewClients(map[string]agent.RunnerClient{"codex": w.client})
		store := &deskStore{heldReplyStore: w.replies}
		w.keep(store)
		w.pane.show(panePermission)
		w.hold("carry on")
		reads := w.client.transcriptReads.Load()
		w.run()
		w.settle()
		if got := w.client.transcriptReads.Load() - reads; got != 0 || store.textsRead.Load() != 0 {
			t.Fatalf("waiting read the rollout %d times and the text %d times, want neither", got, store.textsRead.Load())
		}
	})
}

func TestHeldReply_RecordsWhatWasTypedUntilItIsStored_Chat_AC534604(t *testing.T) {
	for name, tc := range map[string]struct {
		outcome domain.SubmitOutcome
		want    []pb.HeldReplyState
	}{
		"delivered":   {domain.OutcomeUnclassified, nil},
		"unconfirmed": {domain.OutcomeUnconfirmed, []pb.HeldReplyState{stateUnconfirmed}},
	} {
		t.Run(name, func(t *testing.T) {
			inHeldWorld(t, func(w *heldWorld) {
				store := &deskStore{heldReplyStore: w.replies}
				store.failRecords.Store(2)
				w.keep(store)
				w.pane.outcome = tc.outcome
				w.pane.show(paneDraft)
				w.hold("first")
				w.pane.show(paneFree)
				w.run()
				synctest.Wait()
				w.expectHeld(stateDelivering)
				w.settle()
				w.pane.expectTyped(t, "first")
				w.expectHeld(tc.want...)
			})
		})
	}
}

func TestRunHeldReplies_StoppingRecordsATypedReplyOnceMore_Chat_AC534604(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		store := &deskStore{heldReplyStore: w.replies}
		store.failRecords.Store(1)
		w.keep(store)
		w.pane.show(paneDraft)
		w.hold("carry on")
		w.pane.show(paneFree)
		w.run()
		synctest.Wait()
		w.stop()
		w.pane.expectTyped(t, "carry on")
		w.expectHeld()
	})
}
