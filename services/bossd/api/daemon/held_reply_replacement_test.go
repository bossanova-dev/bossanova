package server

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/session"
)

// replacementStartWait is how long an account switch waits for its new agent.
// It is shorter than a send waits for the pane.
const replacementStartWait = 5 * time.Second

func (c *heldPaneClient) TranscriptExists(context.Context, *pb.TranscriptExistsRequest) (*pb.TranscriptExistsResponse, error) {
	return &pb.TranscriptExistsResponse{}, nil
}

func (c *heldPaneClient) BuildInteractiveCommand(context.Context, *pb.BuildInteractiveCommandRequest) (*pb.BuildInteractiveCommandResponse, error) {
	if c.beforeStart != nil {
		c.beforeStart()
	}
	return &pb.BuildInteractiveCommandResponse{Argv: []string{"claude"}}, nil
}

// switchAccount moves agent-1 to another account. Its conversation cannot be
// resumed there, so a new chat takes its place.
func (w *heldWorld) switchAccount() error {
	_, err := w.srv.lifecycle.SwitchAgentAccount(w.ctx, session.SwitchAgentAccountParams{SessionID: w.sessionID, AgentSessionID: "agent-1", RespawnSameAccount: true})
	return err
}

// paneOf names the pane of a chat.
func (w *heldWorld) paneOf(agentSessionID string) string {
	return domain.ChatSessionName(w.repoID, agentSessionID)
}

// replacement is the id of the chat that a switch started.
func (w *heldWorld) replacement() string {
	w.t.Helper()
	chats, err := db.NewAgentChatStore(w.database).ListBySession(w.ctx, w.sessionID)
	if err != nil || len(chats) != 2 {
		w.t.Fatalf("chats = %v, %v; want agent-1 and its replacement", chats, err)
	}
	for _, chat := range chats {
		if chat.AgentSessionID != "agent-1" {
			return chat.AgentSessionID
		}
	}
	return ""
}

func (w *heldWorld) heldFor(agentSessionID string) []string {
	w.t.Helper()
	held, err := w.replies.ListByAgentSessionID(w.ctx, agentSessionID)
	if err != nil {
		w.t.Fatalf("list the held replies of %s: %v", agentSessionID, err)
	}
	var texts []string
	for _, reply := range held {
		texts = append(texts, reply.Message)
	}
	return texts
}

func (w *heldWorld) expectTypedInto(want ...string) {
	w.t.Helper()
	w.pane.mu.Lock()
	defer w.pane.mu.Unlock()
	if !slices.Equal(w.pane.typedInto, want) {
		w.t.Fatalf("typed into %q, want %q", w.pane.typedInto, want)
	}
}

// sendMeanwhile sends in the background and returns once the send waits.
func (w *heldWorld) sendMeanwhile(edit func(*pb.SendChatMessageRequest)) (answered <-chan error) {
	done := make(chan error, 1)
	go func() {
		_, err := w.sendRequest(w.ctx, edit)
		done <- err
	}()
	synctest.Wait()
	return done
}

func TestSendChatMessage_IsGivenBackWhenItsChatIsReplaced_Chat_AC534613(t *testing.T) {
	for name, shouldHold := range map[string]bool{"to be sent now": false, "to be held if blocked": true} {
		t.Run(name, func(t *testing.T) {
			inHeldWorld(t, func(w *heldWorld) {
				files := &fakeChatAttachments{chatID: "agent-1", uploader: "user-alice", paths: map[string]string{"up-1": attachmentPath1}}
				w.srv.chatAttachments = files
				w.run()
				var answered <-chan error
				w.client.beforeStart = func() {
					answered = w.sendMeanwhile(func(req *pb.SendChatMessageRequest) {
						req.Message, req.WakeIfAsleep, req.ShouldHoldIfBlocked = "carry on", true, shouldHold
						req.ActingUserId, req.AttachmentUploadIds = "user-alice", []string{"up-1"}
					})
				}
				if err := w.switchAccount(); err != nil {
					t.Fatalf("switch: %v", err)
				}
				if err := <-answered; connect.CodeOf(err) != connect.CodeFailedPrecondition || !errors.Is(err, session.ErrChatReplaced) {
					t.Fatalf("send = %v, want it refused because the chat moved", err)
				}
				w.settle()
				w.pane.expectTyped(t)
				w.expectAsleep(0)
				if held := append(w.heldFor("agent-1"), w.heldFor(w.replacement())...); len(held) != 0 {
					t.Fatalf("the daemon kept %q as well as giving it back", held)
				}
				if len(files.paths) != 1 {
					t.Fatal("the refused message lost its file")
				}
			})
		})
	}
}

// movingStore has the chat replaced just after its queue was counted.
type movingStore struct {
	heldReplyStore
	afterCount func()
}

func (s *movingStore) CountUnsettled(ctx context.Context, agentSessionID string) (int, error) {
	n, err := s.heldReplyStore.CountUnsettled(ctx, agentSessionID)
	s.afterCount()
	return n, err
}

func TestSendChatMessage_IsNotHeldForAChatThatJustMoved_Chat_AC534613(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(panePermission)
		w.hold("first", mayWake)
		w.pane.show(paneFree)
		w.keep(&movingStore{w.replies, sync.OnceFunc(func() {
			if err := w.switchAccount(); err != nil {
				t.Errorf("switch: %v", err)
			}
		})})
		if _, err := w.sendRequest(w.ctx, func(req *pb.SendChatMessageRequest) { req.Message, req.WakeIfAsleep = "second", true }); !errors.Is(err, session.ErrChatReplaced) {
			t.Fatalf("send = %v, want it refused because the chat moved", err)
		}
		w.run()
		w.settle()
		w.pane.expectTyped(t, "first")
		w.expectTypedInto(w.paneOf(w.replacement()))
		w.expectAsleep(0)
	})
}

func TestAnswerChatQuestion_IsRefusedWhenItsChatIsReplaced_Chat_AC534613(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(paneQuestion)
		w.srv.agentClients = agent.NewClients(map[string]agent.RunnerClient{"claude": &fakePlanner{RunnerClient: w.client, plans: []*pb.PlanQuestionAnswerResponse{pendingPlan(answerKeyTwo...)}}})
		endSend, err := w.srv.lifecycle.ChatPanes().Turn("agent-1").Acquire(w.ctx, time.Second)
		if err != nil {
			t.Fatalf("take the pane as a send does: %v", err)
		}
		switched, answered := make(chan error, 1), make(chan error, 1)
		go func() { switched <- w.switchAccount() }()
		synctest.Wait()
		go func() {
			_, err := w.srv.AnswerChatQuestion(w.ctx, optionAnswer(1))
			answered <- err
		}()
		synctest.Wait()
		endSend()
		if err := <-switched; err != nil {
			t.Fatalf("switch: %v", err)
		}
		if err := <-answered; connect.CodeOf(err) != connect.CodeFailedPrecondition || !errors.Is(err, session.ErrChatReplaced) {
			t.Fatalf("answer = %v, want it refused because the chat moved", err)
		}
		if len(w.pane.keys) != 0 {
			t.Fatalf("pressed %q for a chat that has moved", w.pane.keys)
		}
	})
}

func TestSendChatMessage_AfterAReplacementReachesTheChatItNames_Chat_AC534613(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		if err := w.switchAccount(); err != nil {
			t.Fatalf("switch: %v", err)
		}
		if _, err := w.sendRequest(w.ctx, func(req *pb.SendChatMessageRequest) { req.Message, req.WakeIfAsleep = "wake up", true }); err != nil {
			t.Fatalf("send: %v", err)
		}
		w.expectTypedInto(w.paneOf("agent-1"))
		w.expectAsleep(1)
	})
}

func TestHeldReplies_FollowTheirChatToItsReplacement_Chat_AC534613(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.run()
		w.pane.show(panePermission)
		w.hold("first", mayWake)
		w.client.beforeStart = func() {
			w.hold("second", mayWake)
			w.pane.show(paneFree)
			w.settle()
		}
		if err := w.switchAccount(); err != nil {
			t.Fatalf("switch: %v", err)
		}
		w.settle()
		w.pane.expectTyped(t, "first", "second")
		pane := w.paneOf(w.replacement())
		w.expectTypedInto(pane, pane)
		w.expectAsleep(0)
	})
}

func TestHeldReplies_StayWithAChatWhoseReplacementFails_Chat_AC534613(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.run()
		w.pane.show(panePermission)
		w.hold("first", mayWake)
		w.hold("second", mayWake)
		w.pane.cannotSwitch.Store(true)
		w.client.beforeStart = func() { w.pane.show(paneFree) }
		var meanwhile <-chan error
		time.AfterFunc(replacementStartWait/2, func() {
			if moved := w.heldFor(w.replacement()); len(moved) != 2 {
				t.Errorf("the starting chat has %q, want both replies", moved)
			}
			meanwhile = w.sendMeanwhile(func(req *pb.SendChatMessageRequest) { req.Message, req.WakeIfAsleep = "third", true })
		})
		if err := w.switchAccount(); err == nil {
			t.Fatal("the switch did not fail")
		}
		if err := <-meanwhile; err != nil {
			t.Fatalf("send while the replacement was starting: %v", err)
		}
		w.settle()
		w.pane.expectTyped(t, "first", "second", "third")
		pane := w.paneOf("agent-1")
		w.expectTypedInto(pane, pane, pane)
		w.expectAsleep(1)
	})
}

func TestHeldReplies_ReachTheReplacementAfterACrash_Chat_AC534613(t *testing.T) {
	for name, isRunning := range map[string]bool{"with its agent running": true, "with its agent gone": false} {
		t.Run(name, func(t *testing.T) {
			inHeldWorld(t, func(w *heldWorld) {
				w.pane.show(panePermission)
				w.hold("first", mayWake)
				w.hold("second", mayWake)
				if err := w.srv.lifecycle.KillChatTmuxSession(w.ctx, w.sessionID, "agent-1"); err != nil {
					t.Fatalf("end the old chat: %v", err)
				}
				pane := w.paneOf("agent-2")
				if isRunning {
					w.pane.startedIn(pane)
				}
				// The daemon dies with the new row written and nothing after it.
				if _, err := db.NewAgentChatStore(w.database).Create(w.ctx, db.CreateAgentChatParams{SessionID: w.sessionID, AgentSessionID: "agent-2", AgentName: "claude", ReplacesAgentSessionID: "agent-1"}); err != nil {
					t.Fatalf("write the new chat's row: %v", err)
				}
				w.pane.show(paneFree)
				w.boot()
				w.run()
				w.settle()
				w.pane.expectTyped(t, "first", "second")
				w.expectTypedInto(pane, pane)
				if held := w.heldFor("agent-1"); len(held) != 0 {
					t.Fatalf("the old chat still has %q", held)
				}
			})
		})
	}
}

func TestWithdrawHeldReply_FindsAReplyThatMoved_Chat_AC534613(t *testing.T) {
	inHeldWorld(t, func(w *heldWorld) {
		w.pane.show(panePermission)
		during, after := w.hold("during"), w.hold("after")
		w.pane.cannotSwitch.Store(true)
		withdraw := func(id, text string) {
			if got, err := w.withdraw(id); err != nil || !got.GetIsWithdrawn() || got.GetReply().GetText() != text {
				t.Errorf("withdraw %q = %v, %v; want it back", text, got, err)
			}
		}
		time.AfterFunc(replacementStartWait/2, func() { withdraw(during, "during") })
		if err := w.switchAccount(); err == nil {
			t.Fatal("the switch did not fail")
		}
		w.pane.cannotSwitch.Store(false)
		if err := w.switchAccount(); err != nil {
			t.Fatalf("switch: %v", err)
		}
		withdraw(after, "after")
		w.pane.show(paneFree)
		w.run()
		w.settle()
		w.pane.expectTyped(t)
	})
}
