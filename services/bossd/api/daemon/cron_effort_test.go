package server

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/agent"
)

func TestCronJobEffortRoundTripsAndIsCheckedAgainstTheAgent(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	srv.agentClients.Set("claude", &modelListingAgent{models: []*pb.AgentModel{
		{Id: "opus", SupportedEfforts: []string{"low", "high"}},
		{Id: "sonnet", SupportedEfforts: []string{"medium"}},
	}})

	_, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId: repoID, Name: "typo", Prompt: "p", Schedule: "@daily", AgentName: "claude", Effort: "turbo",
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("create with unlisted effort: code = %v, want InvalidArgument (err=%v)", connect.CodeOf(err), err)
	}

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId: repoID, Name: "routine", Prompt: "p", Schedule: "@daily", AgentName: "claude", Effort: " medium ",
	}))
	if err != nil {
		t.Fatalf("create with an effort another model lists: %v", err)
	}
	id := created.Msg.CronJob.GetId()
	if got := created.Msg.CronJob.GetEffort(); got != "medium" {
		t.Fatalf("created effort = %q, want medium", got)
	}

	bad := "max"
	if _, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, Effort: &bad})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("update to unlisted effort: code = %v, want InvalidArgument (err=%v)", connect.CodeOf(err), err)
	}
	name := "renamed"
	if _, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, Name: &name})); err != nil {
		t.Fatalf("update without effort: %v", err)
	}
	if got := mustGetCronJob(t, srv, id).GetEffort(); got != "medium" {
		t.Fatalf("effort after an update that omits it = %q, want medium kept", got)
	}
	low := "low"
	if _, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, Effort: &low})); err != nil {
		t.Fatalf("update to low: %v", err)
	}
	if got := mustGetCronJob(t, srv, id).GetEffort(); got != "low" {
		t.Fatalf("effort after update = %q, want low", got)
	}
	cleared := ""
	if _, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, Effort: &cleared})); err != nil {
		t.Fatalf("clear effort: %v", err)
	}
	if got := mustGetCronJob(t, srv, id).GetEffort(); got != "" {
		t.Fatalf("effort after clear = %q, want empty", got)
	}
}

func TestCronJobEffortIsOpaqueForAnAgentThatListsNone(t *testing.T) {
	srv, repoID, ctx := newCronTestServer(t)
	srv.agentClients.Set("antigravity", &struct{ agent.RunnerClient }{})

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId: repoID, Name: "opaque", Prompt: "p", Schedule: "@daily", AgentName: "antigravity", Effort: "whatever",
	}))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := created.Msg.CronJob.GetEffort(); got != "whatever" {
		t.Fatalf("effort = %q, want whatever", got)
	}
}

func TestCronJobAgentChangeRechecksTheStoredEffort(t *testing.T) {
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("BOSS_SETTINGS_PATH", settingsPath)
	if err := config.SaveTo(settingsPath, config.Settings{}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	srv, repoID, ctx := newCronTestServer(t)
	srv.agentClients.Set("claude", &modelListingAgent{models: []*pb.AgentModel{{Id: "opus", SupportedEfforts: []string{"low", "high", "max"}}}})
	srv.agentClients.Set("codex", &modelListingAgent{models: []*pb.AgentModel{{Id: "gpt", SupportedEfforts: []string{"low", "medium"}}}})

	created, err := srv.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId: repoID, Name: "max", Prompt: "p", Schedule: "@daily", AgentName: "claude", Effort: "max",
	}))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id := created.Msg.CronJob.GetId()

	codex := "codex"
	if _, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, AgentName: &codex})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("switch to codex keeping max: code = %v, want InvalidArgument (err=%v)", connect.CodeOf(err), err)
	}
	if job := mustGetCronJob(t, srv, id); job.GetAgentName() != "claude" || job.GetEffort() != "max" {
		t.Fatalf("after refused switch: agent=%q effort=%q, want claude/max unchanged", job.GetAgentName(), job.GetEffort())
	}

	medium := "medium"
	if _, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, AgentName: &codex, Effort: &medium})); err != nil {
		t.Fatalf("switch to codex with medium: %v", err)
	}

	blank, turbo := "", "turbo"
	if _, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, AgentName: &blank, Effort: &turbo})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("blank agent with turbo: code = %v, want InvalidArgument against the default agent (err=%v)", connect.CodeOf(err), err)
	}
	high := "high"
	if _, err := srv.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{Id: id, AgentName: &blank, Effort: &high})); err != nil {
		t.Fatalf("blank agent with high: %v", err)
	}
	if job := mustGetCronJob(t, srv, id); job.GetAgentName() != "claude" || job.GetEffort() != "high" {
		t.Fatalf("after blank-agent update: agent=%q effort=%q, want the default agent claude at high", job.GetAgentName(), job.GetEffort())
	}
}

type countingModelLister struct {
	agent.RunnerClient
	efforts []string
	err     error
	calls   int
}

func (c *countingModelLister) ListModels(context.Context, *pb.ListModelsRequest) (*pb.ListModelsResponse, error) {
	c.calls++
	if c.err != nil {
		return nil, c.err
	}
	return &pb.ListModelsResponse{Models: []*pb.AgentModel{{Id: "m", SupportedEfforts: c.efforts}}}, nil
}

func TestAgentEffortsReuseOneListingPerAgentUntilItExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		codex := &countingModelLister{efforts: []string{"low", "medium"}}
		srv := &Server{agentClients: agent.NewClients(map[string]agent.RunnerClient{"codex": codex}), logger: zerolog.Nop()}
		ctx := t.Context()

		for range 3 {
			if err := srv.validateEffort(ctx, "codex", "low"); err != nil {
				t.Fatalf("validateEffort low: %v", err)
			}
		}
		if err := srv.validateEffort(ctx, "codex", "max"); err == nil {
			t.Fatal("validateEffort max: want a refusal from the cached list")
		}
		if codex.calls != 1 {
			t.Fatalf("ListModels calls = %d within the TTL, want 1", codex.calls)
		}

		time.Sleep(agentEffortsTTL)
		codex.efforts = []string{"low", "medium", "max"}
		if err := srv.validateEffort(ctx, "codex", "max"); err != nil {
			t.Fatalf("validateEffort max after expiry: %v", err)
		}
		if codex.calls != 2 {
			t.Fatalf("ListModels calls = %d after the TTL, want 2", codex.calls)
		}
	})
}

func TestAgentEffortsTreatAnUnimplementedListerAsListingNone(t *testing.T) {
	var logs bytes.Buffer
	lister := &countingModelLister{err: status.Error(codes.Unimplemented, "no models")}
	srv := &Server{agentClients: agent.NewClients(map[string]agent.RunnerClient{"opencode": lister}), logger: zerolog.New(&logs)}

	if err := srv.validateEffort(t.Context(), "opencode", "anything"); err != nil {
		t.Fatalf("validateEffort: %v", err)
	}
	if err := srv.validateEffort(t.Context(), "opencode", "else"); err != nil {
		t.Fatalf("validateEffort second call: %v", err)
	}
	if logs.Len() != 0 {
		t.Fatalf("logged %q, want no warning for an agent that cannot list models", logs.String())
	}
	if lister.calls != 1 {
		t.Fatalf("ListModels calls = %d, want the Unimplemented answer reused", lister.calls)
	}
}

func TestAgentEffortsReuseAFailedListingBriefly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		codex := &countingModelLister{err: errors.New("app-server timed out")}
		srv := &Server{agentClients: agent.NewClients(map[string]agent.RunnerClient{"codex": codex}), logger: zerolog.Nop()}
		ctx := t.Context()

		for range 3 {
			if err := srv.validateEffort(ctx, "codex", "turbo"); err != nil {
				t.Fatalf("validateEffort while codex cannot list models: %v, want the effort left unchecked", err)
			}
		}
		if codex.calls != 1 {
			t.Fatalf("ListModels calls = %d after one failure, want the failure reused", codex.calls)
		}

		time.Sleep(agentEffortsFailureTTL)
		codex.err, codex.efforts = nil, []string{"low"}
		if err := srv.validateEffort(ctx, "codex", "turbo"); err == nil {
			t.Fatal("validateEffort turbo once the failure expired: want a refusal from the fresh list")
		}
		if codex.calls != 2 {
			t.Fatalf("ListModels calls = %d after the failure expired, want 2", codex.calls)
		}
	})
}

type hungModelLister struct {
	agent.RunnerClient
	entered chan struct{}
	release chan struct{}
}

func (h *hungModelLister) ListModels(context.Context, *pb.ListModelsRequest) (*pb.ListModelsResponse, error) {
	close(h.entered)
	<-h.release
	return &pb.ListModelsResponse{}, nil
}

func TestAgentEffortsDoNotWaitOnAHungListing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		codex := &hungModelLister{entered: make(chan struct{}), release: make(chan struct{})}
		claude := &countingModelLister{efforts: []string{"high"}}
		srv := &Server{agentClients: agent.NewClients(map[string]agent.RunnerClient{"codex": codex, "claude": claude}), logger: zerolog.Nop()}

		first := make(chan error, 1)
		go func() { first <- srv.validateEffort(t.Context(), "codex", "low") }()
		<-codex.entered

		if err := srv.validateEffort(t.Context(), "claude", "max"); err == nil {
			t.Fatal("claude validateEffort max during a hung codex listing: want a refusal from claude's own list")
		}

		giveUp, cancel := context.WithCancel(t.Context())
		waiter := make(chan error, 1)
		go func() { waiter <- srv.validateEffort(giveUp, "codex", "low") }()
		synctest.Wait()
		cancel()
		if err := <-waiter; err != nil {
			t.Fatalf("codex caller that gave up: %v, want the effort left unchecked", err)
		}

		close(codex.release)
		if err := <-first; err != nil {
			t.Fatalf("codex caller that waited for the listing: %v", err)
		}
	})
}

func mustGetCronJob(t *testing.T, srv *Server, id string) *pb.CronJob {
	t.Helper()
	resp, err := srv.GetCronJob(t.Context(), connect.NewRequest(&pb.GetCronJobRequest{Id: id}))
	if err != nil {
		t.Fatalf("GetCronJob: %v", err)
	}
	return resp.Msg.CronJob
}
