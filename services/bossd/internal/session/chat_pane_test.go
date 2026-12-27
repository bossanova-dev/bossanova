package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

// recordingReplyQueue notes what a lifecycle asked of the queue, and whether
// the chat's pane was held against a delivery at that moment.
type recordingReplyQueue struct {
	lc    *Lifecycle
	calls []string
}

func (q *recordingReplyQueue) note(call, agentSessionID string) {
	if release, err := q.lc.chatPanes.Turn(agentSessionID).Acquire(context.Background(), time.Second); err == nil {
		release()
		call += " with the pane free"
	}
	q.calls = append(q.calls, call)
}

func (q *recordingReplyQueue) MarkAsleep(_ context.Context, id string) error {
	q.note("asleep "+id, id)
	return nil
}

func (q *recordingReplyQueue) UpdateChat(_ context.Context, oldID, newID string) error {
	q.note("move "+oldID+" to "+newID, oldID)
	return nil
}

func (q *recordingReplyQueue) expect(t *testing.T, want ...string) {
	t.Helper()
	slices.Sort(q.calls)
	if !slices.Equal(q.calls, want) {
		t.Fatalf("queue calls = %q, want %q", q.calls, want)
	}
}

func recordReplies(lc *Lifecycle) *recordingReplyQueue {
	queue := &recordingReplyQueue{lc: lc}
	lc.SetHeldReplies(queue)
	return queue
}

func TestSwitchAccount_ReplacesOnlyAChatItCannotResume_Chat_AC534613(t *testing.T) {
	for name, canResume := range map[string]bool{"resumed": true, "started fresh": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newSwitchHarness(t)
				h.lc.accountSwitchTranscripts = stubTranscriptProbe{exists: canResume}
				queue := recordReplies(h.lc)
				if _, err := h.lc.SwitchAgentAccount(t.Context(), SwitchAgentAccountParams{SessionID: "sess-1", AgentSessionID: "agent-1", TargetAccountID: "acct-2"}); err != nil {
					t.Fatalf("SwitchAgentAccount: %v", err)
				}
				queue.expect(t)
				var replaced []string
				for _, created := range h.chats.createCalls {
					replaced = append(replaced, created.ReplacesAgentSessionID)
				}
				if want := map[bool][]string{false: {"agent-1"}}[canResume]; !slices.Equal(replaced, want) {
					t.Fatalf("the switch started chats in the place of %q, want %q", replaced, want)
				}
			})
		})
	}
}

func TestSwitchAccount_LeavesAChatThatIsBeingTypedInto_Chat_AC534613(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newSwitchHarness(t)
		release, err := h.lc.ChatPanes().Turn("agent-1").Acquire(t.Context(), time.Second)
		if err != nil {
			t.Fatalf("take the pane as a send does: %v", err)
		}
		defer release()
		_, err = h.lc.SwitchAgentAccount(t.Context(), SwitchAgentAccountParams{SessionID: "sess-1", AgentSessionID: "agent-1", TargetAccountID: "acct-2"})
		if !errors.Is(err, ErrChatBusy) {
			t.Fatalf("SwitchAgentAccount = %v, want ErrChatBusy", err)
		}
		if h.findCall("kill-session") != nil {
			t.Fatal("the switch ended a pane that a message was being typed into")
		}
	})
}

func TestResumedRun_TakesThePlaceOfTheDroppedOne_Chat_AC534613(t *testing.T) {
	for name, canCommit := range map[string]bool{"once it is the session's run": true, "unless it cannot be": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newRotationFixture(t)
				f.lc.sessions = &runResumeSnapshotStore{mockSessionStore: f.sessions}
				if !canCommit {
					f.lc.sessions = struct{ db.SessionStore }{f.sessions}
				}
				chats := &mockAgentChatStore{chatsBySession: map[string][]*domain.AgentChat{f.sessionID: {{ID: "original", SessionID: f.sessionID, AgentSessionID: "agent-old"}}}}
				f.lc.agentChats = chats
				f.lc.SetRunResumeStore(&runResumeLedger{})
				queue := recordReplies(f.lc)
				turn := f.lc.ChatPanes().Turn("agent-old")
				if _, err := f.lc.ResumeSessionRun(t.Context(), f.sessionID); (err == nil) != canCommit {
					t.Fatalf("ResumeSessionRun = %v, want it to work: %v", err, canCommit)
				}
				if len(chats.createCalls) != 1 || chats.createCalls[0].ReplacesAgentSessionID != "agent-old" {
					t.Fatalf("created %+v, want one chat in the place of agent-old", chats.createCalls)
				}
				release, err := turn.Acquire(t.Context(), time.Second)
				if canCommit {
					queue.expect(t)
					if !errors.Is(err, ErrChatReplaced) {
						t.Fatalf("a send that waited = %v, want ErrChatReplaced", err)
					}
					return
				}
				queue.expect(t, fmt.Sprintf("move %s to agent-old", chats.createCalls[0].AgentSessionID))
				if err != nil {
					t.Fatalf("a send that waited for a chat that was not replaced: %v", err)
				}
				release()
			})
		})
	}
}

// replaceMeanwhile runs act, which waits for the pane of oldID, and gives newID
// the place of oldID before act gets it.
func replaceMeanwhile(t *testing.T, h *startTmuxChatHarness, oldID, newID string, act func() error) error {
	t.Helper()
	release, err := h.lc.ChatPanes().Turn(oldID).Acquire(t.Context(), time.Second)
	if err != nil {
		t.Fatalf("take the pane as a switch does: %v", err)
	}
	acted := make(chan error, 1)
	go func() { acted <- act() }()
	synctest.Wait()
	err = h.lc.replaceChat(t.Context(), oldID, newID, func() error {
		h.chats.seedChat("sess-1", &domain.AgentChat{SessionID: "sess-1", AgentSessionID: newID})
		return h.lc.createChatRow(t.Context(), db.CreateAgentChatParams{SessionID: "sess-1", AgentSessionID: newID, ReplacesAgentSessionID: oldID})
	})
	if err != nil {
		t.Fatalf("replace %s: %v", oldID, err)
	}
	release()
	return <-acted
}

func TestWaitingForAChatThatIsReplaced_Chat_AC534613(t *testing.T) {
	paneName := tmux.ChatSessionName("repo-abcdef12", "agent-1")
	for name, tc := range map[string]struct {
		act       func(h *startTmuxChatHarness, ctx context.Context) error
		want      error
		wantCalls []string
	}{
		"a repair types nothing": {want: ErrChatReplaced, act: func(h *startTmuxChatHarness, ctx context.Context) error {
			_, err := h.lc.StartTmuxChat(ctx, "sess-1", ChatInput{Command: "boss-repair", ResumeAgentSessionID: "agent-1", Delivery: DeliverySubmit}, "Repair", HookOpts{})
			return err
		}},
		"a second switch starts no second chat": {want: ErrChatReplaced, act: func(h *startTmuxChatHarness, ctx context.Context) error {
			_, err := h.lc.SwitchAgentAccount(ctx, SwitchAgentAccountParams{SessionID: "sess-1", AgentSessionID: "agent-1", TargetAccountID: "acct-2"})
			return err
		}},
		"a stop of that chat stops nothing": {want: ErrChatReplaced, act: func(h *startTmuxChatHarness, ctx context.Context) error {
			return h.lc.StopChat(ctx, "sess-1", "agent-1")
		}},
		"a stop of the session finds the new chat": {wantCalls: []string{"asleep agent-2"}, act: func(h *startTmuxChatHarness, ctx context.Context) error {
			return h.lc.StopSession(ctx, "sess-1")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newSwitchHarness(t)
				h.agentFake.ConsumesInitialInput = true
				h.chats.chatsBySession["sess-1"][0].TmuxSessionName = &paneName
				queue := recordReplies(h.lc)
				if err := replaceMeanwhile(t, h, "agent-1", "agent-2", func() error { return tc.act(h, t.Context()) }); !errors.Is(err, tc.want) {
					t.Fatalf("err = %v, want %v", err, tc.want)
				}
				queue.expect(t, tc.wantCalls...)
				if len(h.chats.createCalls) != 1 || h.tmuxFake.hasSubcommand("send-keys") {
					t.Fatalf("created %+v; want agent-2 only, and nothing typed", h.chats.createCalls)
				}
				if tc.want != nil && h.findCall("kill-session") != nil {
					t.Fatal("a pane was ended for a chat that had moved")
				}
			})
		})
	}
}

func TestStoppingPutsHeldRepliesToSleep_Chat_AC534612(t *testing.T) {
	harness := func(t *testing.T) (*startTmuxChatHarness, *recordingReplyQueue) {
		name, other := "boss-aaaaaaaa-dddddddd", "boss-aaaaaaaa-eeeeeeee"
		h := reapIdleChatHarness(t, &name)
		h.chats.chatsBySession["sess-1"] = append(h.chats.chatsBySession["sess-1"], &domain.AgentChat{SessionID: "sess-1", AgentSessionID: "agent-other", TmuxSessionName: &other})
		return h, recordReplies(h.lc)
	}
	t.Run("one chat", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h, queue := harness(t)
			if err := h.lc.StopChat(t.Context(), "sess-1", "agent-idle"); err != nil {
				t.Fatalf("StopChat: %v", err)
			}
			queue.expect(t, "asleep agent-idle")
		})
	})
	t.Run("a whole session", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h, queue := harness(t)
			if err := h.lc.StopSession(t.Context(), "sess-1"); err != nil {
				t.Fatalf("StopSession: %v", err)
			}
			queue.expect(t, "asleep agent-idle", "asleep agent-other")
		})
	})
}

func TestStopChat_StopsAChatThatStaysBusy_Chat_AC534612(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		name := "boss-aaaaaaaa-dddddddd"
		h := reapIdleChatHarness(t, &name)
		release, err := h.lc.ChatPanes().Turn("agent-idle").Acquire(t.Context(), time.Second)
		if err != nil {
			t.Fatalf("take the pane as a send does: %v", err)
		}
		defer release()
		if err := h.lc.StopChat(t.Context(), "sess-1", "agent-idle"); err != nil {
			t.Fatalf("StopChat: %v", err)
		}
		if h.findCall("kill-session") == nil {
			t.Fatal("a chat that stays busy cannot be stopped")
		}
	})
}

func TestResumeIntoALivePane_WaitsItsTurn_Chat_AC534614(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newStartTmuxChatHarness(t)
		h.agentFake.ConsumesInitialInput = true
		paneName := tmux.ChatSessionName("repo-abcdef12", "agent-1")
		h.chats.chatsBySession = map[string][]*domain.AgentChat{"sess-1": {{ID: "chat-1", SessionID: "sess-1", AgentSessionID: "agent-1", TmuxSessionName: &paneName}}}
		endSend, err := h.lc.ChatPanes().Turn("agent-1").Acquire(t.Context(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		repair := ChatInput{Command: "boss-repair", ResumeAgentSessionID: "agent-1", Delivery: DeliverySubmit}
		if _, err := h.lc.StartTmuxChat(t.Context(), "sess-1", repair, "Repair", HookOpts{}); !errors.Is(err, ErrChatBusy) {
			t.Fatalf("StartTmuxChat = %v, want ErrChatBusy while a message is being typed", err)
		}
		if h.tmuxFake.hasSubcommand("send-keys") {
			t.Fatal("typed into a pane that was taking another message")
		}
		endSend()
		if _, err := h.lc.StartTmuxChat(t.Context(), "sess-1", repair, "Repair", HookOpts{}); err != nil {
			t.Fatalf("StartTmuxChat once the pane is free: %v", err)
		}
		if release, err := h.lc.ChatPanes().Turn("agent-1").Acquire(t.Context(), time.Second); err != nil {
			t.Fatalf("the pane was not given back: %v", err)
		} else {
			release()
		}
	})
}
