package server

import (
	"context"
	"errors"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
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

type fakeTeams struct{ team domain.Team }

func (f fakeTeams) Team(context.Context, string) (domain.Team, error) { return f.team, nil }

func TestAssignHumanTask_GoesToAMemberAndBack_HumanTasks_AC544102(t *testing.T) {
	h := newHumanTaskHarness(t)
	team := domain.Team{OwnerID: "u-me", IsSharing: true, Members: []domain.TeamMember{{UserID: "u-me", Name: "Me", Email: "me@example.com"}, {UserID: "u-sam", Name: "Sam Lee", Email: "sam@example.com"}}}
	h.srv.SetTeamDirectory(fakeTeams{team: team})
	asker := asAgentChat(t.Context(), "asker", h.sessionID)
	created, err := h.srv.CreateHumanTask(asker, connect.NewRequest(&pb.CreateHumanTaskRequest{Title: "Which plan?", Assignee: "sam lee"}))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	task := created.Msg.GetHumanTask()
	sess := h.session(t)
	if task.GetAssigneeUserId() != "u-sam" || task.GetAssigneeName() != "Sam Lee" || len(sess.GetHumanTaskAsks()) != 1 || sess.GetHumanTaskAsks()[0].GetUserId() != "u-sam" {
		t.Fatalf("task = %+v, session asks = %v; want Sam", task, sess.GetHumanTaskAsks())
	}
	if sess.GetAttention().GetKind() == pb.AttentionKind_ATTENTION_KIND_QUESTION || len(sess.GetHumanTasks()) != 1 {
		t.Fatalf("attention = %+v, tasks = %d; want a listed task that does not ask the machine's owner", sess.GetAttention(), len(sess.GetHumanTasks()))
	}

	assign := func(ctx context.Context, who string) (*pb.HumanTask, error) {
		out, err := h.srv.AssignHumanTask(ctx, connect.NewRequest(&pb.AssignHumanTaskRequest{Id: task.GetId(), Assignee: who}))
		if err != nil {
			return nil, err
		}
		return out.Msg.GetHumanTask(), nil
	}
	if _, err := assign(asAgentChat(t.Context(), "other", "another-session"), "me@example.com"); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("another session's agent: err = %v, want PermissionDenied", err)
	}
	if _, err := assign(t.Context(), "nobody"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a stranger: err = %v, want InvalidArgument", err)
	}
	for _, who := range []string{"", "me@example.com"} {
		if _, err := assign(t.Context(), "sam@example.com"); err != nil {
			t.Fatalf("assign to Sam: %v", err)
		}
		back, err := assign(t.Context(), who)
		if err != nil || back.GetAssigneeUserId() != "" {
			t.Fatalf("hand back to %q = %+v, %v", who, back, err)
		}
	}
	if _, err := assign(t.Context(), "sam@example.com"); err != nil {
		t.Fatalf("assign to Sam: %v", err)
	}
	h.srv.ReturnStrandedHumanTasks(t.Context())
	if asks := h.session(t).GetHumanTaskAsks(); len(asks) != 1 {
		t.Fatalf("asks = %v; want Sam still asked", asks)
	}
	team.Members = team.Members[:1]
	h.srv.SetTeamDirectory(fakeTeams{team: team})
	h.srv.ReturnStrandedHumanTasks(t.Context())
	if a := h.session(t).GetAttention(); a.GetHumanTaskId() != task.GetId() {
		t.Fatalf("attention = %+v; want the task again", a)
	}
}

func TestHumanTask_AnAskCarriesItsWordsForTheNotification(t *testing.T) {
	h := newHumanTaskHarness(t)
	var asked []*pb.HumanTaskNotice
	h.srv.onHumanTaskAsked = func(_ context.Context, _ *pb.Session, notice *pb.HumanTaskNotice) { asked = append(asked, notice) }
	asker := asAgentChat(t.Context(), "asker", h.sessionID)
	for _, title := range []string{"Which plan?", "Which color?"} {
		if _, err := h.srv.CreateHumanTask(asker, connect.NewRequest(&pb.CreateHumanTaskRequest{Title: title, Body: "Why it matters."})); err != nil {
			t.Fatalf("create: %v", err)
		}
	}
	if len(asked) != 2 || asked[1].GetTitle() != "Which color?" || asked[1].GetBody() != "Why it matters." || asked[1].GetAgentSessionId() != "asker" || len(h.published) != 0 {
		t.Fatalf("asked = %v and published %d; want each task's words once", asked, len(h.published))
	}
	if open := h.session(t).GetOpenHumanTaskAsks(); len(open) != 2 || open[1].GetHumanTaskId() != asked[1].GetHumanTaskId() || open[1].GetUserId() != "" {
		t.Fatalf("open tasks = %v, want both, for the owner", open)
	}
	if _, err := h.srv.AnswerHumanTask(t.Context(), connect.NewRequest(&pb.AnswerHumanTaskRequest{Id: asked[0].GetHumanTaskId(), Answer: "Pro"})); err != nil {
		t.Fatalf("answer: %v", err)
	}
	if len(asked) != 2 || len(h.published) != 1 {
		t.Fatalf("asked %d times and published %d after an answer", len(asked), len(h.published))
	}
}

// A pull request that is merged asks nobody to approve it any more, whether the
// agent asked before the merge or just after it.
func TestHumanTask_EndsWithItsPullRequest_HumanTasks_AC568701(t *testing.T) {
	h := newHumanTaskHarness(t)
	asker := asAgentChat(t.Context(), "asker", h.sessionID)
	ask := func(title string) error {
		_, err := h.srv.CreateHumanTask(asker, connect.NewRequest(&pb.CreateHumanTaskRequest{Title: title}))
		return err
	}
	update := func(params db.UpdateSessionParams) {
		if _, err := h.srv.sessions.Update(t.Context(), h.sessionID, params); err != nil {
			t.Fatalf("update session: %v", err)
		}
	}
	number := 12
	numberPtr := &number
	update(db.UpdateSessionParams{PRNumber: &numberPtr})
	for _, title := range []string{"Review and approve PR #12", "Rotate the token PR #12 printed"} {
		if err := ask(title); err != nil {
			t.Fatalf("ask %q: %v", title, err)
		}
	}
	// Stopped, with its pull request still open.
	stopped := int(machine.Closed)
	update(db.UpdateSessionParams{State: &stopped})
	if err := ask("PR #12: approve it?"); err != nil || len(h.session(t).GetHumanTasks()) != 3 {
		t.Errorf("ask in a stopped session = %v; want it asked, and the others still open", err)
	}
	h.srv.displayTracker = status.NewDisplayTracker()
	h.srv.displayTracker.Set(h.sessionID, vcs.DisplayInfo{Status: vcs.DisplayStatusMerged})
	h.srv.HandleDisplayChanged(t.Context(), h.sessionID, h.srv.displayTracker.Get(h.sessionID))

	if err := ask("Approve or send back PR #12"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("ask to approve a merged PR = %v, want InvalidArgument", err)
	}
	if err := ask("PR #12 is merged without a review: file a follow-up?"); err != nil {
		t.Errorf("ask about something after the merge: %v", err)
	}
	var open []string
	for _, task := range h.session(t).GetHumanTasks() {
		open = append(open, task.GetTitle())
	}
	if want := []string{"Rotate the token PR #12 printed", "PR #12 is merged without a review: file a follow-up?"}; !slices.Equal(open, want) {
		t.Errorf("open tasks = %q, want %q", open, want)
	}
}
