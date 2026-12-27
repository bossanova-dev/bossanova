package server

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
)

type humanTaskHarness struct {
	srv       *Server
	published []*pb.Session
	sessionID string
}

func newHumanTaskHarness(t *testing.T) *humanTaskHarness {
	t.Helper()
	database := dbtest.New(t)
	repos, sessions, chats := db.NewRepoStore(database), db.NewSessionStore(database), db.NewAgentChatStore(database)
	repo, err := repos.Create(t.Context(), db.CreateRepoParams{
		DisplayName: "test-repo", LocalPath: "/tmp/test-repo", OriginURL: "https://github.com/test/repo.git", DefaultBaseBranch: "main", WorktreeBaseDir: "/tmp/worktrees",
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	sess, err := sessions.Create(t.Context(), db.CreateSessionParams{RepoID: repo.ID, Title: "s", WorktreePath: "/tmp/wt/s", BranchName: "feat/s", BaseBranch: "main"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := chats.Create(t.Context(), db.CreateAgentChatParams{SessionID: sess.ID, AgentSessionID: "asker"}); err != nil {
		t.Fatalf("create chat: %v", err)
	}
	h := &humanTaskHarness{sessionID: sess.ID}
	h.srv = New(Config{
		Repos: repos, Sessions: sessions, AgentChats: chats, Logger: zerolog.Nop(),
		OnSessionUpdated: func(_ context.Context, p *pb.Session) { h.published = append(h.published, p) },
	})
	h.srv.SetHumanTasks(db.NewHumanTaskStore(database))
	return h
}

func (h *humanTaskHarness) session(t *testing.T) *pb.Session {
	t.Helper()
	listed, err := h.srv.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
	if err != nil || len(listed.Msg.GetSessions()) != 1 {
		t.Fatalf("list sessions = %+v, %v", listed, err)
	}
	return listed.Msg.GetSessions()[0]
}

func asAgentChat(ctx context.Context, chat, session string) context.Context {
	return context.WithValue(ctx, callerPrincipalKey{}, domain.CallerPrincipal{Kind: domain.CallerAgentChat, AgentSessionID: chat, SessionID: session})
}

func TestHumanTask_CancelLeavesTheList_HumanTasks_AC542703(t *testing.T) {
	h := newHumanTaskHarness(t)
	asker := asAgentChat(t.Context(), "asker", h.sessionID)
	created, err := h.srv.CreateHumanTask(asker, connect.NewRequest(&pb.CreateHumanTaskRequest{Title: "Which plan?"}))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	canceled, err := h.srv.CancelHumanTask(t.Context(), connect.NewRequest(&pb.CancelHumanTaskRequest{Id: created.Msg.GetHumanTask().GetId()}))
	if err != nil || canceled.Msg.GetHumanTask().GetState() != pb.HumanTaskState_HUMAN_TASK_STATE_CANCELED || canceled.Msg.GetHumanTask().GetAnswer() != "" {
		t.Fatalf("cancel = %+v, %v", canceled, err)
	}
	open, err := h.srv.ListHumanTasks(t.Context(), connect.NewRequest(&pb.ListHumanTasksRequest{}))
	if err != nil || len(open.Msg.GetHumanTasks()) != 0 || len(h.session(t).GetHumanTasks()) != 0 {
		t.Fatalf("list = %+v, %v; want nothing open", open, err)
	}
}

func TestHumanTask_AsksAnswersAndRepublishes_HumanTasks_AC542702(t *testing.T) {
	h := newHumanTaskHarness(t)
	asker := asAgentChat(t.Context(), "asker", h.sessionID)
	// The id an agent sends is not read: it asks as itself.
	created, err := h.srv.CreateHumanTask(asker, connect.NewRequest(&pb.CreateHumanTaskRequest{AgentSessionId: "someone-else", Title: "Which plan?", Options: []string{"Pro", "Free"}}))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	task := created.Msg.GetHumanTask()
	if task.GetAgentSessionId() != "asker" || task.GetSessionId() != h.sessionID || task.GetState() != pb.HumanTaskState_HUMAN_TASK_STATE_OPEN {
		t.Fatalf("task = %+v", task)
	}
	if len(h.published) != 1 {
		t.Fatalf("published %d times, want the session once", len(h.published))
	}
	sess := h.session(t)
	if len(sess.GetHumanTasks()) != 1 || sess.GetHumanTasks()[0].GetId() != task.GetId() {
		t.Fatalf("session tasks = %+v", sess.GetHumanTasks())
	}
	if a := sess.GetAttention(); a.GetKind() != pb.AttentionKind_ATTENTION_KIND_QUESTION || a.GetSentence() != "Which plan?" || a.GetTargetChatId() != "asker" {
		t.Fatalf("attention = %+v; want the task", a)
	}
	if err := h.srv.archiveUnlessAtRiskRecording(t.Context(), h.sessionID, nil); !errors.Is(err, errArchiveHeld) {
		t.Fatalf("automatic archive: err = %v, want it held for the task", err)
	}

	if _, err := h.srv.AnswerHumanTask(asker, connect.NewRequest(&pb.AnswerHumanTaskRequest{Id: task.GetId(), Answer: "Pro", ConfidenceReason: "sure"})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("own answer: err = %v, want PermissionDenied", err)
	}
	answered, err := h.srv.AnswerHumanTask(t.Context(), connect.NewRequest(&pb.AnswerHumanTaskRequest{Id: task.GetId(), Answer: "Pro"}))
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if got := answered.Msg.GetHumanTask(); got.GetState() != pb.HumanTaskState_HUMAN_TASK_STATE_ANSWERED || got.GetAnsweredAt() == nil || got.GetDeliveryState() != pb.HumanTaskDeliveryState_HUMAN_TASK_DELIVERY_STATE_WAITING {
		t.Fatalf("answered = %+v", got)
	}
	if tasks := h.session(t).GetHumanTasks(); len(h.published) != 2 || len(tasks) != 0 {
		t.Fatalf("published %d times, tasks %v; want the session again without its task", len(h.published), tasks)
	}
	if _, err := h.srv.AnswerHumanTask(t.Context(), connect.NewRequest(&pb.AnswerHumanTaskRequest{Id: task.GetId(), Answer: "Free"})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("second answer: err = %v, want FailedPrecondition", err)
	}
	if _, err := h.srv.CancelHumanTask(t.Context(), connect.NewRequest(&pb.CancelHumanTaskRequest{Id: task.GetId()})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("cancel after the answer: err = %v, want FailedPrecondition", err)
	}
	closed, err := h.srv.ListHumanTasks(t.Context(), connect.NewRequest(&pb.ListHumanTasksRequest{ShouldIncludeClosed: true}))
	if err != nil || len(closed.Msg.GetHumanTasks()) != 1 {
		t.Fatalf("list = %+v, %v; want the closed task", closed, err)
	}
}
