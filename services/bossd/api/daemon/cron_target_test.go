package server

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

// addTargetChat creates a session in repoID holding one chat of the given role.
func addTargetChat(t *testing.T, srv *Server, ctx context.Context, repoID, chatID string, role domain.AgentChatRole) string {
	t.Helper()
	sess, err := srv.sessions.Create(ctx, db.CreateSessionParams{
		RepoID: repoID, Title: chatID, WorktreePath: "/tmp/wt/" + chatID, BranchName: "feat/" + chatID, BaseBranch: "main",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := srv.agentChats.Create(ctx, db.CreateAgentChatParams{SessionID: sess.ID, AgentSessionID: chatID, Title: chatID, Role: role}); err != nil {
		t.Fatalf("create chat: %v", err)
	}
	return sess.ID
}

func chatJobRequest(name, chatID string) *connect.Request[pb.CreateCronJobRequest] {
	return connect.NewRequest(&pb.CreateCronJobRequest{
		Name: name, Prompt: "report", Schedule: "0 8 * * 1-5", TargetChatId: chatID,
	})
}

func TestCreateCronJobWithTargetChat(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	addTargetChat(t, srv, ctx, repoID, "coordinator", domain.AgentChatRoleCoordinator)
	addTargetChat(t, srv, ctx, repoID, "operator", domain.AgentChatRoleOperator)
	addTargetChat(t, srv, ctx, repoID, "builder", domain.AgentChatRoleBuild)

	for _, chatID := range []string{"coordinator", "operator"} {
		resp, err := srv.CreateCronJob(ctx, chatJobRequest(chatID, chatID))
		if err != nil {
			t.Fatalf("create for %s: %v", chatID, err)
		}
		// The repository comes from the chat's session.
		if got := resp.Msg.GetCronJob(); got.GetRepoId() != repoID || got.GetTargetChatId() != chatID {
			t.Fatalf("job = repo %q target %q, want %q %q", got.GetRepoId(), got.GetTargetChatId(), repoID, chatID)
		}
	}

	cancel := chatJobRequest("cancel", "coordinator")
	cancel.Msg.ConcurrencyPolicy = pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_CANCEL_IN_PROGRESS.Enum()
	otherRepo := chatJobRequest("other-repo", "coordinator")
	otherRepo.Msg.RepoId = "another-repo"
	for name, req := range map[string]*connect.Request[pb.CreateCronJobRequest]{
		"build chat":         chatJobRequest("build", "builder"),
		"no such chat":       chatJobRequest("missing", "nope"),
		"cancel in progress": cancel,
		"repo mismatch":      otherRepo,
	} {
		if _, err := srv.CreateCronJob(ctx, req); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v, want InvalidArgument", name, err)
		}
	}
}

func TestCreateCronJobRefusesACloudCommandForAnotherReposChat(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	addTargetChat(t, srv, ctx, repoID, "coordinator", domain.AgentChatRoleCoordinator)
	bound := domain.WithCloudTarget(ctx, domain.CloudTarget{"repo:authorized": "authorized"})

	req := chatJobRequest("morning", "coordinator")
	req.Msg.RepoId = "authorized"
	if _, err := srv.CreateCronJob(bound, req); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want PermissionDenied", err)
	}
}

func TestUpdateCronJobTargetChat(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	sessionID := addTargetChat(t, srv, ctx, repoID, "first", domain.AgentChatRoleCoordinator)
	addTargetChat(t, srv, ctx, repoID, "second", domain.AgentChatRoleCoordinator)
	created, err := srv.CreateCronJob(ctx, chatJobRequest("morning", "first"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id := created.Msg.GetCronJob().GetId()
	update := func(msg *pb.UpdateCronJobRequest) (*pb.CronJob, error) {
		msg.Id = id
		resp, err := srv.UpdateCronJob(ctx, connect.NewRequest(msg))
		if err != nil {
			return nil, err
		}
		return resp.Msg.GetCronJob(), nil
	}

	cancel := pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_CANCEL_IN_PROGRESS
	if _, err := update(&pb.UpdateCronJobRequest{ConcurrencyPolicy: &cancel}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("cancel-in-progress err = %v, want InvalidArgument", err)
	}

	if err := srv.sessions.(*db.SQLiteSessionStore).MarkArchived(ctx, sessionID); err != nil {
		t.Fatalf("archive: %v", err)
	}
	on := true
	if _, err := update(&pb.UpdateCronJobRequest{IsEnabled: &on}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("re-enable onto an archived session: err = %v, want FailedPrecondition", err)
	}

	second := "second"
	job, err := update(&pb.UpdateCronJobRequest{TargetChatId: &second, IsEnabled: &on})
	if err != nil {
		t.Fatalf("retarget: %v", err)
	}
	if !job.GetIsEnabled() || job.GetTargetChatId() != second || job.GetDisabledReason() != "" {
		t.Fatalf("retargeted job = enabled %v target %q reason %q", job.GetIsEnabled(), job.GetTargetChatId(), job.GetDisabledReason())
	}

	none := ""
	job, err = update(&pb.UpdateCronJobRequest{TargetChatId: &none, ConcurrencyPolicy: &cancel})
	if err != nil || job.GetTargetChatId() != "" {
		t.Fatalf("drop target = (%q, %v), want a session-starting job", job.GetTargetChatId(), err)
	}
}
