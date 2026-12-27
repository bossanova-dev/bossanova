package server

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/cron"
	"github.com/recurser/bossd/internal/db"
	"github.com/rs/zerolog"
)

func TestCronJobAPIsPreserveAgentName(t *testing.T) {
	sqlDB := setupServerTestDB(t)
	repos := db.NewRepoStore(sqlDB)
	sessions := db.NewSessionStore(sqlDB)
	cronJobs := db.NewCronJobStore(sqlDB)
	scheduler := cron.New(cron.Config{
		Store:    cronJobs,
		Sessions: sessions,
		Repos:    repos,
		Logger:   zerolog.Nop(),
	})
	srv := &Server{
		cronJobs:      cronJobs,
		sessions:      sessions,
		cronScheduler: scheduler,
		agentClients: agent.NewClients(map[string]agent.RunnerClient{
			"codex":    nil,
			"opencode": nil,
		}),
		logger: zerolog.Nop(),
	}
	ctx := context.Background()

	repo, err := repos.Create(ctx, db.CreateRepoParams{
		DisplayName:       "repo",
		LocalPath:         "/tmp/repo",
		OriginURL:         "https://github.com/test/repo.git",
		DefaultBaseBranch: "main",
		WorktreeBaseDir:   "/tmp/wt/repo",
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:    repo.ID,
		Name:      "Daily",
		Prompt:    "Run daily checks",
		Schedule:  "@daily",
		AgentName: "codex",
		IsEnabled: false,
	}))
	if err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}
	jobID := created.Msg.CronJob.Id
	if created.Msg.CronJob.AgentName != "codex" {
		t.Fatalf("create agent_name = %q, want codex", created.Msg.CronJob.AgentName)
	}

	listed, err := srv.ListCronJobs(ctx, connect.NewRequest(&pb.ListCronJobsRequest{}))
	if err != nil {
		t.Fatalf("ListCronJobs: %v", err)
	}
	if len(listed.Msg.CronJobs) != 1 || listed.Msg.CronJobs[0].AgentName != "codex" {
		t.Fatalf("list cron_jobs = %+v, want one codex cron job", listed.Msg.CronJobs)
	}

	got, err := srv.GetCronJob(ctx, connect.NewRequest(&pb.GetCronJobRequest{Id: jobID}))
	if err != nil {
		t.Fatalf("GetCronJob: %v", err)
	}
	if got.Msg.CronJob.AgentName != "codex" {
		t.Fatalf("get agent_name = %q, want codex", got.Msg.CronJob.AgentName)
	}

	agentName := "opencode"
	updated, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:        jobID,
		AgentName: &agentName,
	}))
	if err != nil {
		t.Fatalf("UpdateCronJob: %v", err)
	}
	if updated.Msg.CronJob.AgentName != "opencode" {
		t.Fatalf("update agent_name = %q, want opencode", updated.Msg.CronJob.AgentName)
	}
}

// newCronTestServer builds a Server wired to a real SQLite DB and scheduler
// plus one repo, mirroring the setup the agent-name tests use. It returns the
// server, the repo ID, and a context for the request handlers.
func newCronTestServer(t *testing.T) (*Server, string, context.Context) {
	t.Helper()
	sqlDB := setupServerTestDB(t)
	repos := db.NewRepoStore(sqlDB)
	sessions := db.NewSessionStore(sqlDB)
	cronJobs := db.NewCronJobStore(sqlDB)
	scheduler := cron.New(cron.Config{
		Store:    cronJobs,
		Sessions: sessions,
		Repos:    repos,
		Logger:   zerolog.Nop(),
	})
	srv := &Server{
		cronJobs:      cronJobs,
		sessions:      sessions,
		agentChats:    db.NewAgentChatStore(sqlDB),
		cronScheduler: scheduler,
		agentClients: agent.NewClients(map[string]agent.RunnerClient{
			"codex": nil,
		}),
		logger: zerolog.Nop(),
	}
	ctx := context.Background()
	repo, err := repos.Create(ctx, db.CreateRepoParams{
		DisplayName:       "repo",
		LocalPath:         "/tmp/repo",
		OriginURL:         "https://github.com/test/repo.git",
		DefaultBaseBranch: "main",
		WorktreeBaseDir:   "/tmp/wt/repo",
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	return srv, repo.ID, ctx
}

// mustCreateDisabledCronJob creates a valid, disabled cron job and returns its
// ID. Disabled keeps the scheduler out of the picture so update/delete tests
// don't depend on schedule parsing.
func mustCreateDisabledCronJob(t *testing.T, srv *Server, ctx context.Context, repoID string) string {
	t.Helper()
	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:    repoID,
		Name:      "Job",
		Prompt:    "do it",
		Schedule:  "@daily",
		AgentName: "codex",
		IsEnabled: false,
	}))
	if err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}
	return created.Msg.CronJob.Id
}

// TestCreateCronJobRejectsUnschedulableExpression covers the enabled-job branch
// where AddJob rejects an unparseable schedule (cron.go:60). The handler must
// surface InvalidArgument and roll back the just-created row so a restart
// doesn't choke on a schedule the scheduler refuses to load.
func TestCreateCronJobRejectsUnschedulableExpression(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)

	_, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:    repoID,
		Name:      "Bad",
		Prompt:    "do it",
		Schedule:  "this is not a cron expression",
		AgentName: "codex",
		IsEnabled: true,
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("err code = %v, want InvalidArgument (err=%v)", connect.CodeOf(err), err)
	}

	// The failed AddJob must roll the row back, leaving no jobs behind.
	listed, lerr := srv.ListCronJobs(ctx, connect.NewRequest(&pb.ListCronJobsRequest{}))
	if lerr != nil {
		t.Fatalf("ListCronJobs: %v", lerr)
	}
	if len(listed.Msg.CronJobs) != 0 {
		t.Fatalf("want rollback to leave 0 jobs, got %d", len(listed.Msg.CronJobs))
	}
}

// TestUpdateCronJobRejectsBlankNameAndSchedule covers the empty-after-trim
// guards in UpdateCronJob (cron.go:133 and cron.go:143): a name or schedule
// that is set but trims to empty must be rejected rather than persisted blank.
func TestUpdateCronJobRejectsBlankNameAndSchedule(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	id := mustCreateDisabledCronJob(t, srv, ctx, repoID)

	blank := "   "
	if _, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:   id,
		Name: &blank,
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("blank name code = %v, want InvalidArgument", connect.CodeOf(err))
	}

	if _, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:       id,
		Schedule: &blank,
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("blank schedule code = %v, want InvalidArgument", connect.CodeOf(err))
	}
}

func TestUpdateCronJobRejectsBlankPrompt_ScheduledJobs_AC293704(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	id := mustCreateDisabledCronJob(t, srv, ctx, repoID)

	for _, prompt := range []string{"", "  \n"} {
		_, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, Prompt: &prompt}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "prompt cannot be empty") {
			t.Fatalf("blank prompt %q err = %v, want InvalidArgument prompt cannot be empty", prompt, err)
		}
	}
	got, err := srv.GetCronJob(ctx, connect.NewRequest(&pb.GetCronJobRequest{Id: id}))
	if err != nil {
		t.Fatalf("GetCronJob: %v", err)
	}
	if got.Msg.GetCronJob().GetPrompt() != "do it" {
		t.Fatalf("stored prompt = %q, want it unchanged", got.Msg.GetCronJob().GetPrompt())
	}
}

// TestUpdateCronJobSetsTimezone covers the non-empty timezone branch
// (cron.go:152): a non-blank timezone is persisted and echoed back, where the
// blank case would clear it to daemon-local.
func TestUpdateCronJobSetsTimezone(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	id := mustCreateDisabledCronJob(t, srv, ctx, repoID)

	tz := "America/New_York"
	updated, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:       id,
		Timezone: &tz,
	}))
	if err != nil {
		t.Fatalf("UpdateCronJob: %v", err)
	}
	if got := updated.Msg.CronJob.Timezone; got != tz {
		t.Fatalf("timezone = %q, want %q", got, tz)
	}
}

// TestUpdateCronJobRejectsEnableWithUnschedulableExpression covers the
// AddJob-failure branch in UpdateCronJob (cron.go:188): enabling a job with an
// unparseable schedule must surface InvalidArgument.
func TestUpdateCronJobRejectsEnableWithUnschedulableExpression(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	id := mustCreateDisabledCronJob(t, srv, ctx, repoID)

	enable := true
	badSchedule := "not a real schedule"
	if _, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:        id,
		Schedule:  &badSchedule,
		IsEnabled: &enable,
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("err code = %v, want InvalidArgument (err=%v)", connect.CodeOf(err), err)
	}
}

// TestDeleteCronJob covers the empty-id guard (cron.go:198), the
// ErrNoRows→NotFound mapping for an unknown id (cron.go:202), and a successful
// delete that removes the row.
func TestDeleteCronJob(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	id := mustCreateDisabledCronJob(t, srv, ctx, repoID)

	if _, err := srv.DeleteCronJob(ctx, connect.NewRequest(&pb.DeleteCronJobRequest{
		Id: "  ",
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("blank id code = %v, want InvalidArgument", connect.CodeOf(err))
	}

	if _, err := srv.DeleteCronJob(ctx, connect.NewRequest(&pb.DeleteCronJobRequest{
		Id: "does-not-exist",
	})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("unknown id code = %v, want NotFound", connect.CodeOf(err))
	}

	if _, err := srv.DeleteCronJob(ctx, connect.NewRequest(&pb.DeleteCronJobRequest{
		Id: id,
	})); err != nil {
		t.Fatalf("DeleteCronJob: %v", err)
	}
	if _, err := srv.GetCronJob(ctx, connect.NewRequest(&pb.GetCronJobRequest{
		Id: id,
	})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("after delete, Get code = %v, want NotFound", connect.CodeOf(err))
	}
}

// TestRunCronJobNowUnknownJob covers the empty-id guard (cron.go:214) and the
// no-session path (cron.go:218 and cron.go:222): an unknown job is reported via
// SkippedReason with no error and no attached session, rather than erroring.
func TestRunCronJobNowUnknownJob(t *testing.T) {
	srv, _, ctx := newCronTestServer(t)

	if _, err := srv.RunCronJobNow(ctx, connect.NewRequest(&pb.RunCronJobNowRequest{
		Id: " ",
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("blank id code = %v, want InvalidArgument", connect.CodeOf(err))
	}

	resp, err := srv.RunCronJobNow(ctx, connect.NewRequest(&pb.RunCronJobNowRequest{
		Id: "missing",
	}))
	if err != nil {
		t.Fatalf("RunCronJobNow: %v", err)
	}
	if resp.Msg.Session != nil {
		t.Fatalf("want no session for an unknown job, got %+v", resp.Msg.Session)
	}
	if resp.Msg.SkippedReason == "" {
		t.Fatalf("want a skipped reason for an unknown job")
	}
}

func TestCronJobAPIsRejectUnknownAgentName(t *testing.T) {
	sqlDB := setupServerTestDB(t)
	repos := db.NewRepoStore(sqlDB)
	sessions := db.NewSessionStore(sqlDB)
	cronJobs := db.NewCronJobStore(sqlDB)
	scheduler := cron.New(cron.Config{
		Store:    cronJobs,
		Sessions: sessions,
		Repos:    repos,
		Logger:   zerolog.Nop(),
	})
	srv := &Server{
		cronJobs:      cronJobs,
		sessions:      sessions,
		cronScheduler: scheduler,
		agentClients: agent.NewClients(map[string]agent.RunnerClient{
			"codex": nil,
		}),
		logger: zerolog.Nop(),
	}
	ctx := context.Background()

	repo, err := repos.Create(ctx, db.CreateRepoParams{
		DisplayName:       "repo",
		LocalPath:         "/tmp/repo",
		OriginURL:         "https://github.com/test/repo.git",
		DefaultBaseBranch: "main",
		WorktreeBaseDir:   "/tmp/wt/repo",
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}

	_, err = srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:    repo.ID,
		Name:      "Daily",
		Prompt:    "Run daily checks",
		Schedule:  "@daily",
		AgentName: "missing",
		IsEnabled: false,
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("CreateCronJob error code = %v, want %v (err=%v)", connect.CodeOf(err), connect.CodeInvalidArgument, err)
	}

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:    repo.ID,
		Name:      "Valid",
		Prompt:    "Run daily checks",
		Schedule:  "@daily",
		AgentName: "codex",
		IsEnabled: false,
	}))
	if err != nil {
		t.Fatalf("CreateCronJob valid: %v", err)
	}

	missing := "missing"
	_, err = srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:        created.Msg.CronJob.Id,
		AgentName: &missing,
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("UpdateCronJob error code = %v, want %v (err=%v)", connect.CodeOf(err), connect.CodeInvalidArgument, err)
	}

	stale, err := cronJobs.Create(ctx, db.CreateCronJobParams{
		RepoID:    repo.ID,
		Name:      "Stale",
		Prompt:    "Run daily checks",
		Schedule:  "@daily",
		AgentName: "missing",
		IsEnabled: false,
	})
	if err != nil {
		t.Fatalf("create stale cron job: %v", err)
	}

	enable := true
	_, err = srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:        stale.ID,
		IsEnabled: &enable,
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("UpdateCronJob re-enable error code = %v, want %v (err=%v)", connect.CodeOf(err), connect.CodeInvalidArgument, err)
	}
}

// TestCreateCronJobRunSetupCommandDefault verifies that omitting ShouldRunSetupCommand
// (nil) defaults to true: setup should run by default.
func TestCreateCronJobRunSetupCommandDefault(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:    repoID,
		Name:      "Default setup",
		Prompt:    "do it",
		Schedule:  "@daily",
		AgentName: "codex",
		IsEnabled: false,
		// ShouldRunSetupCommand intentionally omitted (nil).
	}))
	if err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}
	if !created.Msg.CronJob.ShouldRunSetupCommand {
		t.Fatalf("ShouldRunSetupCommand = false, want true (default)")
	}
}

// TestCreateCronJobRunSetupCommandExplicitFalse verifies that passing
// ShouldRunSetupCommand=false is honoured (opt-out of setup).
func TestCreateCronJobRunSetupCommandExplicitFalse(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	falseVal := false

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:                repoID,
		Name:                  "No setup",
		Prompt:                "do it",
		Schedule:              "@daily",
		AgentName:             "codex",
		IsEnabled:             false,
		ShouldRunSetupCommand: &falseVal,
	}))
	if err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}
	if created.Msg.CronJob.ShouldRunSetupCommand {
		t.Fatalf("ShouldRunSetupCommand = true, want false (explicit opt-out)")
	}
}

// TestCreateCronJobGateCommand verifies that a GateCommand set on creation is
// reflected in the returned proto.
func TestCreateCronJobGateCommand(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:      repoID,
		Name:        "Gated job",
		Prompt:      "do it",
		Schedule:    "@daily",
		AgentName:   "codex",
		IsEnabled:   false,
		GateCommand: "make gate-check",
	}))
	if err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}
	if got := created.Msg.CronJob.GateCommand; got != "make gate-check" {
		t.Fatalf("GateCommand = %q, want %q", got, "make gate-check")
	}
}

// TestUpdateCronJobGateCommandAndRunSetupCommand verifies that UpdateCronJob
// correctly maps and persists GateCommand and ShouldRunSetupCommand changes.
func TestUpdateCronJobGateCommandAndRunSetupCommand(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)

	// Create without a gate command; run_setup defaults to true.
	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:    repoID,
		Name:      "Update target",
		Prompt:    "do it",
		Schedule:  "@daily",
		AgentName: "codex",
		IsEnabled: false,
	}))
	if err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}
	jobID := created.Msg.CronJob.Id

	gateCmd := "make ci-gate"
	falseVal := false
	updated, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:                    jobID,
		GateCommand:           &gateCmd,
		ShouldRunSetupCommand: &falseVal,
	}))
	if err != nil {
		t.Fatalf("UpdateCronJob: %v", err)
	}
	if got := updated.Msg.CronJob.GateCommand; got != "make ci-gate" {
		t.Fatalf("GateCommand = %q, want %q", got, "make ci-gate")
	}
	if updated.Msg.CronJob.ShouldRunSetupCommand {
		t.Fatalf("ShouldRunSetupCommand = true, want false after update")
	}
}

// TestCreateCronJobZeroOutputDefaultsFalse verifies that omitting is_zero_output
// (nil) persists false. Unlike should_run_setup_command — which is pre-seeded to
// true because it defaults on — is_zero_output defaults OFF, so a pre-seed here
// would silently make every cron job zero-output. This is that guard.
func TestCreateCronJobZeroOutputDefaultsFalse(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:    repoID,
		Name:      "Default zero output",
		Prompt:    "do it",
		Schedule:  "@daily",
		AgentName: "codex",
		IsEnabled: false,
		// IsZeroOutput intentionally omitted (nil).
	}))
	if err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}
	if created.Msg.CronJob.IsZeroOutput {
		t.Fatalf("IsZeroOutput = true, want false (default off)")
	}

	// Re-read from the store so this proves persistence, not just the response.
	got, err := srv.GetCronJob(ctx, connect.NewRequest(&pb.GetCronJobRequest{Id: created.Msg.CronJob.Id}))
	if err != nil {
		t.Fatalf("GetCronJob: %v", err)
	}
	if got.Msg.CronJob.IsZeroOutput {
		t.Fatalf("persisted IsZeroOutput = true, want false (default off)")
	}
}

// TestCreateCronJobZeroOutputExplicitTrue verifies an explicit true is honoured
// and persisted.
func TestCreateCronJobZeroOutputExplicitTrue(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	trueVal := true

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:       repoID,
		Name:         "Zero output job",
		Prompt:       "do it",
		Schedule:     "@daily",
		AgentName:    "codex",
		IsEnabled:    false,
		IsZeroOutput: &trueVal,
	}))
	if err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}
	if !created.Msg.CronJob.IsZeroOutput {
		t.Fatalf("IsZeroOutput = false, want true (explicit opt-in)")
	}

	got, err := srv.GetCronJob(ctx, connect.NewRequest(&pb.GetCronJobRequest{Id: created.Msg.CronJob.Id}))
	if err != nil {
		t.Fatalf("GetCronJob: %v", err)
	}
	if !got.Msg.CronJob.IsZeroOutput {
		t.Fatalf("persisted IsZeroOutput = false, want true (explicit opt-in)")
	}
}

// TestCreateCronJobZeroOutputExplicitFalse verifies an explicit false persists
// false (and is not confused with "omitted").
func TestCreateCronJobZeroOutputExplicitFalse(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	falseVal := false

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:       repoID,
		Name:         "Explicitly not zero output",
		Prompt:       "do it",
		Schedule:     "@daily",
		AgentName:    "codex",
		IsEnabled:    false,
		IsZeroOutput: &falseVal,
	}))
	if err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}
	if created.Msg.CronJob.IsZeroOutput {
		t.Fatalf("IsZeroOutput = true, want false (explicit false)")
	}
}

// TestUpdateCronJobZeroOutputOmittedPreservesTrue verifies that an UpdateCronJob
// which omits is_zero_output leaves a previously-true value alone (nil = don't
// touch), rather than clearing it to the zero value.
func TestUpdateCronJobZeroOutputOmittedPreservesTrue(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	trueVal := true

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:       repoID,
		Name:         "Zero output update target",
		Prompt:       "do it",
		Schedule:     "@daily",
		AgentName:    "codex",
		IsEnabled:    false,
		IsZeroOutput: &trueVal,
	}))
	if err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}

	newPrompt := "do it again"
	updated, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:     created.Msg.CronJob.Id,
		Prompt: &newPrompt,
		// IsZeroOutput intentionally omitted (nil) — must not clear it.
	}))
	if err != nil {
		t.Fatalf("UpdateCronJob: %v", err)
	}
	if !updated.Msg.CronJob.IsZeroOutput {
		t.Fatalf("IsZeroOutput = false after unrelated update, want true (nil = don't touch)")
	}
}

// TestUpdateCronJobZeroOutputExplicitFalseClears verifies that an explicit false
// on UpdateCronJob really does clear a previously-true value — i.e. the update
// path is not a write-only-when-true no-op.
func TestUpdateCronJobZeroOutputExplicitFalseClears(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	trueVal := true

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:       repoID,
		Name:         "Zero output clear target",
		Prompt:       "do it",
		Schedule:     "@daily",
		AgentName:    "codex",
		IsEnabled:    false,
		IsZeroOutput: &trueVal,
	}))
	if err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}

	falseVal := false
	updated, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:           created.Msg.CronJob.Id,
		IsZeroOutput: &falseVal,
	}))
	if err != nil {
		t.Fatalf("UpdateCronJob: %v", err)
	}
	if updated.Msg.CronJob.IsZeroOutput {
		t.Fatalf("IsZeroOutput = true, want false after explicit-false update")
	}

	got, err := srv.GetCronJob(ctx, connect.NewRequest(&pb.GetCronJobRequest{Id: created.Msg.CronJob.Id}))
	if err != nil {
		t.Fatalf("GetCronJob: %v", err)
	}
	if got.Msg.CronJob.IsZeroOutput {
		t.Fatalf("persisted IsZeroOutput = true, want false after explicit-false update")
	}
}

func concurrencyPolicyPtr(v pb.CronJobConcurrencyPolicy) *pb.CronJobConcurrencyPolicy { return &v }

// TestCreateCronJobConcurrencyPolicyDefaultsSkip verifies that omitting
// concurrency_policy — or sending UNSPECIFIED — stores skip, today's overlap
// suppression. Mapping the zero value straight through would violate the column
// CHECK; this is that guard.
func TestCreateCronJobConcurrencyPolicyDefaultsSkip(t *testing.T) {
	for _, tt := range []struct {
		name string
		in   *pb.CronJobConcurrencyPolicy
	}{
		{"omitted", nil},
		{"unspecified", concurrencyPolicyPtr(pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_UNSPECIFIED)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, repoID, ctx := newCronTestServer(t)

			created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
				RepoId:            repoID,
				Name:              "Default concurrency",
				Prompt:            "do it",
				Schedule:          "@daily",
				AgentName:         "codex",
				ConcurrencyPolicy: tt.in,
			}))
			if err != nil {
				t.Fatalf("CreateCronJob: %v", err)
			}
			want := pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_SKIP
			if got := created.Msg.CronJob.ConcurrencyPolicy; got != want {
				t.Fatalf("ConcurrencyPolicy = %v, want %v", got, want)
			}

			stored, err := srv.cronJobs.Get(ctx, created.Msg.CronJob.Id)
			if err != nil {
				t.Fatalf("store Get: %v", err)
			}
			if stored.ConcurrencyPolicy != models.CronJobConcurrencyPolicySkip {
				t.Fatalf("stored ConcurrencyPolicy = %q, want skip", stored.ConcurrencyPolicy)
			}
		})
	}
}

// TestCreateCronJobConcurrencyPolicyKnownValues verifies each known enum value is
// stored as its matching domain value and echoed back.
func TestCreateCronJobConcurrencyPolicyKnownValues(t *testing.T) {
	for _, tt := range []struct {
		in   pb.CronJobConcurrencyPolicy
		want models.CronJobConcurrencyPolicy
	}{
		{pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_SKIP, models.CronJobConcurrencyPolicySkip},
		{pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_CANCEL_IN_PROGRESS, models.CronJobConcurrencyPolicyCancelInProgress},
		{pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_ALLOW_CONCURRENT, models.CronJobConcurrencyPolicyAllowConcurrent},
	} {
		t.Run(string(tt.want), func(t *testing.T) {
			srv, repoID, ctx := newCronTestServer(t)

			created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
				RepoId:            repoID,
				Name:              "Concurrency " + string(tt.want),
				Prompt:            "do it",
				Schedule:          "@daily",
				AgentName:         "codex",
				ConcurrencyPolicy: concurrencyPolicyPtr(tt.in),
			}))
			if err != nil {
				t.Fatalf("CreateCronJob: %v", err)
			}
			if got := created.Msg.CronJob.ConcurrencyPolicy; got != tt.in {
				t.Fatalf("response ConcurrencyPolicy = %v, want %v", got, tt.in)
			}
			stored, err := srv.cronJobs.Get(ctx, created.Msg.CronJob.Id)
			if err != nil {
				t.Fatalf("store Get: %v", err)
			}
			if stored.ConcurrencyPolicy != tt.want {
				t.Fatalf("stored ConcurrencyPolicy = %q, want %q", stored.ConcurrencyPolicy, tt.want)
			}
		})
	}
}

// TestCreateCronJobConcurrencyPolicyUnknownRejected verifies an enum number
// outside the known set is InvalidArgument and creates no row.
func TestCreateCronJobConcurrencyPolicyUnknownRejected(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)

	_, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:            repoID,
		Name:              "Unknown concurrency",
		Prompt:            "do it",
		Schedule:          "@daily",
		AgentName:         "codex",
		ConcurrencyPolicy: concurrencyPolicyPtr(pb.CronJobConcurrencyPolicy(99)),
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("CreateCronJob err = %v (code %v), want InvalidArgument", err, connect.CodeOf(err))
	}
	jobs, err := srv.cronJobs.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(jobs) != 0 {
		t.Fatalf("rejected create left %d rows, want 0", len(jobs))
	}
}

// TestUpdateCronJobConcurrencyPolicy verifies the update contract: omitted or
// UNSPECIFIED leaves the stored policy unchanged, a known value replaces it, and
// an unknown number is InvalidArgument without touching the row.
func TestUpdateCronJobConcurrencyPolicy(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:            repoID,
		Name:              "Concurrency update target",
		Prompt:            "do it",
		Schedule:          "@daily",
		AgentName:         "codex",
		ConcurrencyPolicy: concurrencyPolicyPtr(pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_ALLOW_CONCURRENT),
	}))
	if err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}
	id := created.Msg.CronJob.Id
	allow := pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_ALLOW_CONCURRENT

	newPrompt := "do it again"
	omitted, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, Prompt: &newPrompt}))
	if err != nil {
		t.Fatalf("UpdateCronJob(omitted): %v", err)
	}
	if got := omitted.Msg.CronJob.ConcurrencyPolicy; got != allow {
		t.Fatalf("after omitted update: ConcurrencyPolicy = %v, want %v (unchanged)", got, allow)
	}

	unspecified, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:                id,
		ConcurrencyPolicy: concurrencyPolicyPtr(pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_UNSPECIFIED),
	}))
	if err != nil {
		t.Fatalf("UpdateCronJob(unspecified): %v", err)
	}
	if got := unspecified.Msg.CronJob.ConcurrencyPolicy; got != allow {
		t.Fatalf("after UNSPECIFIED update: ConcurrencyPolicy = %v, want %v (unchanged)", got, allow)
	}

	_, err = srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:                id,
		ConcurrencyPolicy: concurrencyPolicyPtr(pb.CronJobConcurrencyPolicy(42)),
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("UpdateCronJob(unknown) err = %v (code %v), want InvalidArgument", err, connect.CodeOf(err))
	}
	stored, err := srv.cronJobs.Get(ctx, id)
	if err != nil {
		t.Fatalf("store Get: %v", err)
	}
	if stored.ConcurrencyPolicy != models.CronJobConcurrencyPolicyAllowConcurrent {
		t.Fatalf("after rejected update: stored = %q, want allow_concurrent (unchanged)", stored.ConcurrencyPolicy)
	}

	cancel := pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_CANCEL_IN_PROGRESS
	updated, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:                id,
		ConcurrencyPolicy: &cancel,
	}))
	if err != nil {
		t.Fatalf("UpdateCronJob(cancel): %v", err)
	}
	if got := updated.Msg.CronJob.ConcurrencyPolicy; got != cancel {
		t.Fatalf("after explicit update: ConcurrencyPolicy = %v, want %v", got, cancel)
	}
	stored, err = srv.cronJobs.Get(ctx, id)
	if err != nil {
		t.Fatalf("store Get: %v", err)
	}
	if stored.ConcurrencyPolicy != models.CronJobConcurrencyPolicyCancelInProgress {
		t.Fatalf("stored ConcurrencyPolicy = %q, want cancel_in_progress", stored.ConcurrencyPolicy)
	}
}

// TestCronJobManagedBy pins the config-ownership marker contract: create
// persists and echoes it, list echoes it, update sets it when present, leaves
// it when absent and clears it on "", and a malformed marker is
// InvalidArgument on both create and update without writing anything.
func TestCronJobManagedBy(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)

	listManagedBy := func(t *testing.T, id string) string {
		t.Helper()
		resp, err := srv.ListCronJobs(ctx, connect.NewRequest(&pb.ListCronJobsRequest{}))
		if err != nil {
			t.Fatalf("ListCronJobs: %v", err)
		}
		for _, j := range resp.Msg.CronJobs {
			if j.Id == id {
				return j.ManagedBy
			}
		}
		t.Fatalf("ListCronJobs: job %s missing", id)
		return ""
	}

	const marker = "boss-project:bossanova"
	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:    repoID,
		Name:      "Managed",
		Prompt:    "do it",
		Schedule:  "@daily",
		AgentName: "codex",
		ManagedBy: marker,
	}))
	if err != nil {
		t.Fatalf("CreateCronJob(marker): %v", err)
	}
	id := created.Msg.CronJob.Id
	if got := created.Msg.CronJob.ManagedBy; got != marker {
		t.Fatalf("create response ManagedBy = %q, want %q", got, marker)
	}
	if got := listManagedBy(t, id); got != marker {
		t.Fatalf("list ManagedBy after create = %q, want %q", got, marker)
	}

	other := "boss-project:other"
	updated, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, ManagedBy: &other}))
	if err != nil {
		t.Fatalf("UpdateCronJob(other): %v", err)
	}
	if got := updated.Msg.CronJob.ManagedBy; got != other {
		t.Fatalf("update response ManagedBy = %q, want %q", got, other)
	}
	if got := listManagedBy(t, id); got != other {
		t.Fatalf("list ManagedBy after update = %q, want %q", got, other)
	}

	newPrompt := "do it again"
	omitted, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, Prompt: &newPrompt}))
	if err != nil {
		t.Fatalf("UpdateCronJob(omitted): %v", err)
	}
	if got := omitted.Msg.CronJob.ManagedBy; got != other {
		t.Fatalf("omitted update ManagedBy = %q, want %q (unchanged)", got, other)
	}

	for _, bad := range []string{
		"boss-project:Bad_Slug",
		"other:x",
		"boss-project:",
		"boss-project:" + strings.Repeat("a", 70),
	} {
		_, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
			RepoId:    repoID,
			Name:      "Bad " + bad,
			Prompt:    "do it",
			Schedule:  "@daily",
			AgentName: "codex",
			ManagedBy: bad,
		}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("CreateCronJob(%q) err = %v (code %v), want InvalidArgument", bad, err, connect.CodeOf(err))
		}
		_, err = srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, ManagedBy: &bad}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("UpdateCronJob(%q) err = %v (code %v), want InvalidArgument", bad, err, connect.CodeOf(err))
		}
	}
	jobs, err := srv.cronJobs.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(jobs) != 1 {
		t.Fatalf("rejected creates left %d rows, want 1", len(jobs))
	}
	if jobs[0].ManagedBy != other {
		t.Fatalf("after rejected updates: stored ManagedBy = %q, want %q (unchanged)", jobs[0].ManagedBy, other)
	}

	empty := ""
	cleared, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, ManagedBy: &empty}))
	if err != nil {
		t.Fatalf("UpdateCronJob(clear): %v", err)
	}
	if got := cleared.Msg.CronJob.ManagedBy; got != "" {
		t.Fatalf("clear update ManagedBy = %q, want empty", got)
	}
	if got := listManagedBy(t, id); got != "" {
		t.Fatalf("list ManagedBy after clear = %q, want empty", got)
	}

	unmarked, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:    repoID,
		Name:      "Unmarked",
		Prompt:    "do it",
		Schedule:  "@daily",
		AgentName: "codex",
	}))
	if err != nil {
		t.Fatalf("CreateCronJob(unmarked): %v", err)
	}
	if got := unmarked.Msg.CronJob.ManagedBy; got != "" {
		t.Fatalf("unmarked create ManagedBy = %q, want empty", got)
	}
}

// TestValidCronManagedBy pins the managed_by marker boundaries: empty, the
// reserved "boss-defaults" marker, or "boss-project:" plus a lowercase slug of
// 1-63 chars that starts alphanumeric.
func TestValidCronManagedBy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		ok   bool
	}{
		{"empty", "", true},
		{"defaults marker", projectconfig.DefaultsMarker, true},
		{"defaults marker with suffix", projectconfig.DefaultsMarker + ":x", false},
		{"defaults marker uppercase", "Boss-Defaults", false},
		{"short slug", "boss-project:a", true},
		{"63-char slug", "boss-project:" + strings.Repeat("a", 63), true},
		{"64-char slug", "boss-project:" + strings.Repeat("a", 64), false},
		{"leading hyphen", "boss-project:-a", false},
		{"uppercase", "boss-project:Abc", false},
		{"missing prefix", "abc", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := validCronManagedBy(tc.in)
			if (err == nil) != tc.ok {
				t.Errorf("validCronManagedBy(%q) err = %v, want ok=%v", tc.in, err, tc.ok)
			}
		})
	}
}

func TestCreateCronJobDefaultsMarkerAndDisable_ScheduledJobs_AC270501(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:    repoID,
		Name:      "factory-verify",
		Prompt:    "$boss-verify",
		Schedule:  "*/10 * * * *",
		AgentName: "codex",
		IsEnabled: true,
		ManagedBy: projectconfig.DefaultsMarker,
	}))
	if err != nil {
		t.Fatalf("CreateCronJob(boss-defaults): %v", err)
	}
	id := created.Msg.CronJob.Id
	if got := created.Msg.CronJob.ManagedBy; got != projectconfig.DefaultsMarker {
		t.Fatalf("create ManagedBy = %q, want %q", got, projectconfig.DefaultsMarker)
	}
	if !created.Msg.CronJob.IsEnabled {
		t.Fatal("create IsEnabled = false, want true")
	}

	disabled := false
	updated, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:        id,
		IsEnabled: &disabled,
	}))
	if err != nil {
		t.Fatalf("UpdateCronJob(disable): %v", err)
	}
	if updated.Msg.CronJob.IsEnabled {
		t.Fatal("update IsEnabled = true, want false")
	}
	if got := updated.Msg.CronJob.ManagedBy; got != projectconfig.DefaultsMarker {
		t.Fatalf("update ManagedBy = %q, want %q", got, projectconfig.DefaultsMarker)
	}

	got, err := srv.GetCronJob(ctx, connect.NewRequest(&pb.GetCronJobRequest{Id: id}))
	if err != nil {
		t.Fatalf("GetCronJob: %v", err)
	}
	if got.Msg.CronJob.IsEnabled {
		t.Fatal("persisted IsEnabled = true, want false")
	}
	if got.Msg.CronJob.ManagedBy != projectconfig.DefaultsMarker {
		t.Fatalf("persisted ManagedBy = %q, want %q", got.Msg.CronJob.ManagedBy, projectconfig.DefaultsMarker)
	}
}
