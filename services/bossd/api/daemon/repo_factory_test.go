package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type repoFactorySpyHost struct {
	stageCronHost
	lookPathCalls   int
	skillRootCalls  int
	homeDirCalls    int
	fileExistsCalls int
}

func (h *repoFactorySpyHost) LookPath(name string) (string, bool) {
	h.lookPathCalls++
	return h.stageCronHost.LookPath(name)
}

func (h *repoFactorySpyHost) SkillRoot(agent string) (string, error) {
	h.skillRootCalls++
	return h.stageCronHost.SkillRoot(agent)
}

func (h *repoFactorySpyHost) HomeDir() string {
	h.homeDirCalls++
	return h.stageCronHost.HomeDir()
}

func (h *repoFactorySpyHost) FileExists(path string) bool {
	h.fileExistsCalls++
	return h.stageCronHost.FileExists(path)
}

func (h *repoFactorySpyHost) resetCalls() {
	h.lookPathCalls = 0
	h.skillRootCalls = 0
	h.homeDirCalls = 0
	h.fileExistsCalls = 0
}

func (h *repoFactorySpyHost) totalPreflightCalls() int {
	return h.lookPathCalls + h.fileExistsCalls
}

type repoFactoryListErrStore struct {
	cronJobStore
	err error
}

func (s *repoFactoryListErrStore) ListByRepo(_ context.Context, _ string) ([]*domain.CronJob, error) {
	return nil, s.err
}

func createFactoryTestRepo(t *testing.T, repos db.RepoStore, name string) *domain.Repo {
	t.Helper()
	repo, err := repos.Create(context.Background(), db.CreateRepoParams{
		DisplayName:       name,
		LocalPath:         t.TempDir(),
		OriginURL:         "git@github.com:acme/" + name + ".git",
		DefaultBaseBranch: "main",
		WorktreeBaseDir:   seededWorktreeBase,
		IsTrusted:         true,
	})
	if err != nil {
		t.Fatalf("repos.Create(%s): %v", name, err)
	}
	return repo
}

func stageByName(t *testing.T, resp *pb.GetRepoFactoryResponse, stage string) *pb.RepoFactoryStage {
	t.Helper()
	for _, st := range resp.GetStages() {
		if st.GetStage() == stage {
			return st
		}
	}
	t.Fatalf("stage %q not found in GetRepoFactoryResponse", stage)
	return nil
}

func TestGetRepoFactory_SeededEnabledAndMissingInPipelineOrder(t *testing.T) {
	const (
		home = "/Users/tester"
		root = "/Users/tester/.claude/skills"
	)
	spy := &repoFactorySpyHost{stageCronHost: readyStageCronHost(home, "claude", root)}
	srv, _, _ := newStageCronTestServer(t, spy, []string{"claude"}, nil)

	regResp, err := srv.RegisterRepo(context.Background(), connect.NewRequest(&pb.RegisterRepoRequest{
		LocalPath: t.TempDir(),
		IsTrusted: proto.Bool(true),
	}))
	if err != nil {
		t.Fatalf("RegisterRepo: %v", err)
	}
	spy.resetCalls()

	resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
		RepoId: regResp.Msg.GetRepo().GetId(),
	}))
	if err != nil {
		t.Fatalf("GetRepoFactory: %v", err)
	}

	wantOrder := []string{"plan", "build", "verify", "retro"}
	stages := resp.Msg.GetStages()
	if len(stages) != len(wantOrder) {
		t.Fatalf("got %d stages, want %d", len(stages), len(wantOrder))
	}
	for i, wantStage := range wantOrder {
		got := stages[i]
		if got.GetStage() != wantStage {
			t.Errorf("stages[%d].Stage = %q, want %q", i, got.GetStage(), wantStage)
		}
		wantState := pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_ENABLED
		wantJobs := 1
		if wantStage == "retro" {
			wantState = pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_MISSING
			wantJobs = 0
		}
		if got.GetState() != wantState {
			t.Errorf("stage %q State = %v, want %v", wantStage, got.GetState(), wantState)
		}
		if len(got.GetCronJobs()) != wantJobs {
			t.Errorf("stage %q CronJobs len = %d, want %d", wantStage, len(got.GetCronJobs()), wantJobs)
		}
		if len(got.GetPreflightFailures()) != 0 {
			t.Errorf("stage %q PreflightFailures = %v, want empty", wantStage, got.GetPreflightFailures())
		}
	}
	if spy.totalPreflightCalls() != 0 {
		t.Errorf("preflight called %d times for ENABLED/MISSING stages, want 0", spy.totalPreflightCalls())
	}
}

func TestGetRepoFactory_DisabledSeededPreflight(t *testing.T) {
	const (
		home = "/Users/tester"
		root = "/Users/tester/.claude/skills"
	)

	t.Run("missing gate script returns exact preflight failures", func(t *testing.T) {
		host := readyStageCronHost(home, "claude", root)
		buildStage, _ := projectconfig.DefaultFactoryStages().Lookup("build")
		delete(host.files, filepath.Join(root, filepath.FromSlash(buildStage.GatePath())))

		srv, _, _ := newStageCronTestServer(t, host, []string{"claude"}, nil)
		regResp, err := srv.RegisterRepo(context.Background(), connect.NewRequest(&pb.RegisterRepoRequest{
			LocalPath: t.TempDir(),
			IsTrusted: proto.Bool(true),
		}))
		if err != nil {
			t.Fatalf("RegisterRepo: %v", err)
		}

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: regResp.Msg.GetRepo().GetId(),
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}

		got := stageByName(t, resp.Msg, "build")
		if got.GetState() != pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_DISABLED {
			t.Fatalf("build State = %v, want DISABLED", got.GetState())
		}
		wantFailures := srv.stageGatePreflight(buildStage, "claude")
		if len(wantFailures) == 0 {
			t.Fatal("expected non-empty preflight failures for missing build gate")
		}
		if !slices.Equal(got.GetPreflightFailures(), wantFailures) {
			t.Errorf("build PreflightFailures = %v, want %v", got.GetPreflightFailures(), wantFailures)
		}
	})

	t.Run("disabled seeded stage whose preflight passes has no failures", func(t *testing.T) {
		host := readyStageCronHost(home, "claude", root)
		srv, repos, cronJobs := newStageCronTestServer(t, host, []string{"claude"}, nil)
		repo := createFactoryTestRepo(t, repos, "app")
		buildStage, _ := projectconfig.DefaultFactoryStages().Lookup("build")

		if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
			RepoID:      repo.ID,
			Name:        buildStage.JobName,
			Prompt:      buildStage.Prompt("claude"),
			Schedule:    buildStage.DefaultSchedule,
			AgentName:   "claude",
			IsEnabled:   false,
			GateCommand: buildStage.GateCommand("node", root, home),
			ManagedBy:   projectconfig.DefaultsMarker,
		}); err != nil {
			t.Fatalf("cronJobs.Create: %v", err)
		}

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		got := stageByName(t, resp.Msg, "build")
		if got.GetState() != pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_DISABLED {
			t.Fatalf("build State = %v, want DISABLED", got.GetState())
		}
		if !got.GetIsPreflightChecked() {
			t.Errorf("build IsPreflightChecked = false, want true")
		}
		if len(got.GetPreflightFailures()) != 0 {
			t.Errorf("build PreflightFailures = %v, want empty", got.GetPreflightFailures())
		}
	})

	t.Run("defaults-marked job with edited custom gate does not report preflight checked", func(t *testing.T) {
		host := readyStageCronHost(home, "claude", root)
		srv, repos, cronJobs := newStageCronTestServer(t, host, []string{"claude"}, nil)
		repo := createFactoryTestRepo(t, repos, "app")
		buildStage, _ := projectconfig.DefaultFactoryStages().Lookup("build")

		if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
			RepoID:      repo.ID,
			Name:        buildStage.JobName,
			Prompt:      buildStage.Prompt("claude"),
			Schedule:    buildStage.DefaultSchedule,
			AgentName:   "claude",
			IsEnabled:   false,
			GateCommand: `node "/tmp/missing-custom-gate.mjs"`,
			ManagedBy:   projectconfig.DefaultsMarker,
		}); err != nil {
			t.Fatalf("cronJobs.Create: %v", err)
		}

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		got := stageByName(t, resp.Msg, "build")
		if got.GetIsPreflightChecked() {
			t.Errorf("build IsPreflightChecked = true for custom gate on defaults-marked job, want false")
		}
		if len(got.GetPreflightFailures()) != 0 {
			t.Errorf("build PreflightFailures = %v, want empty", got.GetPreflightFailures())
		}
	})

	t.Run("disabled job with expanded home path runs preflight and marks checked", func(t *testing.T) {
		host := readyStageCronHost(home, "claude", root)
		srv, repos, cronJobs := newStageCronTestServer(t, host, []string{"claude"}, nil)
		repo := createFactoryTestRepo(t, repos, "app")
		buildStage, _ := projectconfig.DefaultFactoryStages().Lookup("build")

		if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
			RepoID:      repo.ID,
			Name:        buildStage.JobName,
			Prompt:      buildStage.Prompt("claude"),
			Schedule:    buildStage.DefaultSchedule,
			AgentName:   "claude",
			IsEnabled:   false,
			GateCommand: `node "` + root + "/" + buildStage.GatePath() + `"`,
			ManagedBy:   "",
		}); err != nil {
			t.Fatalf("cronJobs.Create: %v", err)
		}

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		got := stageByName(t, resp.Msg, "build")
		if !got.GetIsPreflightChecked() {
			t.Errorf("build IsPreflightChecked = false for expanded home path, want true")
		}
		if len(got.GetPreflightFailures()) != 0 {
			t.Errorf("build PreflightFailures = %v, want empty", got.GetPreflightFailures())
		}
	})

	t.Run("disabled job with mismatched agent skill root or custom absolute gate leaves preflight unchecked", func(t *testing.T) {
		const codexRoot = "/Users/tester/.codex/skills"
		buildStage, _ := projectconfig.DefaultFactoryStages().Lookup("build")
		cases := []struct {
			name        string
			agent       string
			gateCommand string
		}{
			{
				name:        "agent switched to codex while gate still points at claude root",
				agent:       "codex",
				gateCommand: buildStage.GateCommand("node", root, home),
			},
			{
				name:        "custom absolute path ending with stage gate path",
				agent:       "claude",
				gateCommand: `node "/Users/tester/other/` + buildStage.GatePath() + `"`,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				host := readyStageCronHost(home, "claude", root)
				host.skillRoots["codex"] = codexRoot
				srv, repos, cronJobs := newStageCronTestServer(t, host, []string{"claude", "codex"}, nil)
				repo := createFactoryTestRepo(t, repos, "app")

				if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
					RepoID:      repo.ID,
					Name:        buildStage.JobName,
					Prompt:      buildStage.Prompt(tc.agent),
					Schedule:    buildStage.DefaultSchedule,
					AgentName:   tc.agent,
					IsEnabled:   false,
					GateCommand: tc.gateCommand,
					ManagedBy:   "",
				}); err != nil {
					t.Fatalf("cronJobs.Create: %v", err)
				}

				resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
					RepoId: repo.ID,
				}))
				if err != nil {
					t.Fatalf("GetRepoFactory: %v", err)
				}
				got := stageByName(t, resp.Msg, "build")
				if got.GetIsPreflightChecked() {
					t.Errorf("build IsPreflightChecked = true, want false")
				}
				if len(got.GetPreflightFailures()) != 0 {
					t.Errorf("build PreflightFailures = %v, want empty", got.GetPreflightFailures())
				}
			})
		}
	})

	t.Run("disabled job with empty ManagedBy and seeded gate runs preflight", func(t *testing.T) {
		host := readyStageCronHost(home, "claude", root)
		buildStage, _ := projectconfig.DefaultFactoryStages().Lookup("build")
		delete(host.files, filepath.Join(root, filepath.FromSlash(buildStage.GatePath())))

		srv, repos, cronJobs := newStageCronTestServer(t, host, []string{"claude"}, nil)
		repo := createFactoryTestRepo(t, repos, "app")

		if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
			RepoID:      repo.ID,
			Name:        "custom-build-name",
			Prompt:      buildStage.Prompt("claude"),
			Schedule:    buildStage.DefaultSchedule,
			AgentName:   "claude",
			IsEnabled:   false,
			GateCommand: buildStage.GateCommand("node", root, home),
			ManagedBy:   "",
		}); err != nil {
			t.Fatalf("cronJobs.Create: %v", err)
		}

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		got := stageByName(t, resp.Msg, "build")
		if got.GetState() != pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_DISABLED {
			t.Fatalf("build State = %v, want DISABLED", got.GetState())
		}
		wantFailures := srv.stageGatePreflight(buildStage, "claude")
		if len(wantFailures) == 0 {
			t.Fatal("expected non-empty preflight failures")
		}
		if !slices.Equal(got.GetPreflightFailures(), wantFailures) {
			t.Errorf("build PreflightFailures = %v, want %v", got.GetPreflightFailures(), wantFailures)
		}
	})

	t.Run("disabled init and project jobs with absolute or single-quoted node path run preflight", func(t *testing.T) {
		buildStage, _ := projectconfig.DefaultFactoryStages().Lookup("build")
		cases := []struct {
			name      string
			managedBy string
			nodePath  string
		}{
			{
				name:      "init job with unquoted absolute node path",
				managedBy: "",
				nodePath:  "/opt/homebrew/bin/node",
			},
			{
				name:      "project job with single-quoted absolute node path",
				managedBy: "boss-project",
				nodePath:  "/Applications/My Node/bin/node",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				host := readyStageCronHost(home, "claude", root)
				delete(host.bins, "node")
				host.files[tc.nodePath] = true
				gateFile := filepath.Join(root, filepath.FromSlash(buildStage.GatePath()))
				delete(host.files, gateFile)

				srv, repos, cronJobs := newStageCronTestServer(t, host, []string{"claude"}, nil)
				repo := createFactoryTestRepo(t, repos, "app")

				if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
					RepoID:      repo.ID,
					Name:        buildStage.JobName,
					Prompt:      buildStage.Prompt("claude"),
					Schedule:    buildStage.DefaultSchedule,
					AgentName:   "claude",
					IsEnabled:   false,
					GateCommand: buildStage.GateCommand(projectconfig.ShellWord(tc.nodePath), root, home),
					ManagedBy:   tc.managedBy,
				}); err != nil {
					t.Fatalf("cronJobs.Create: %v", err)
				}

				resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
					RepoId: repo.ID,
				}))
				if err != nil {
					t.Fatalf("GetRepoFactory: %v", err)
				}
				got := stageByName(t, resp.Msg, "build")
				wantFailures := []string{"gate script " + gateFile + " is not installed"}
				if !slices.Equal(got.GetPreflightFailures(), wantFailures) {
					t.Fatalf("build PreflightFailures = %v, want %v", got.GetPreflightFailures(), wantFailures)
				}

				// Once the missing gate script is installed, preflight passes even without node on daemon PATH.
				host.files[gateFile] = true
				resp, err = srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
					RepoId: repo.ID,
				}))
				if err != nil {
					t.Fatalf("GetRepoFactory after install: %v", err)
				}
				if got := stageByName(t, resp.Msg, "build").GetPreflightFailures(); len(got) != 0 {
					t.Fatalf("build PreflightFailures after install = %v, want empty", got)
				}
			})
		}
	})

	t.Run("missing explicit node path fails preflight even when another node is on daemon PATH", func(t *testing.T) {
		buildStage, _ := projectconfig.DefaultFactoryStages().Lookup("build")
		const missingNode = "/Users/tester/.nvm/versions/node/v20.0.0/bin/node"
		host := readyStageCronHost(home, "claude", root)
		// Another node binary exists on daemon PATH, but the job hardcodes missingNode.
		host.bins["node"] = "/opt/homebrew/bin/node"

		srv, repos, cronJobs := newStageCronTestServer(t, host, []string{"claude"}, nil)
		repo := createFactoryTestRepo(t, repos, "app")

		if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
			RepoID:      repo.ID,
			Name:        buildStage.JobName,
			Prompt:      buildStage.Prompt("claude"),
			Schedule:    buildStage.DefaultSchedule,
			AgentName:   "claude",
			IsEnabled:   false,
			GateCommand: buildStage.GateCommand(projectconfig.ShellWord(missingNode), root, home),
			ManagedBy:   "",
		}); err != nil {
			t.Fatalf("cronJobs.Create: %v", err)
		}

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		got := stageByName(t, resp.Msg, "build")
		wantFailures := []string{"node binary " + missingNode + " is not installed"}
		if !slices.Equal(got.GetPreflightFailures(), wantFailures) {
			t.Fatalf("build PreflightFailures = %v, want %v", got.GetPreflightFailures(), wantFailures)
		}
	})

	t.Run("multiple disabled seeded jobs check every agent and deduplicate shared failures", func(t *testing.T) {
		const codexRoot = "/Users/tester/.codex/skills"
		buildStage, _ := projectconfig.DefaultFactoryStages().Lookup("build")
		host := readyStageCronHost(home, "claude", root)
		host.skillRoots["codex"] = codexRoot
		codexGate := filepath.Join(codexRoot, filepath.FromSlash(buildStage.GatePath()))
		codexModule := filepath.Join(codexRoot, filepath.FromSlash(buildStage.ModulePath()))
		// Codex module exists, Codex gate is missing; Claude passes completely.
		host.files[codexModule] = true

		srv, repos, cronJobs := newStageCronTestServer(t, host, []string{"claude", "codex"}, nil)
		repo := createFactoryTestRepo(t, repos, "app")

		// Alphabetically first job passes preflight.
		if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
			RepoID:      repo.ID,
			Name:        "a-build-claude",
			Prompt:      buildStage.Prompt("claude"),
			Schedule:    buildStage.DefaultSchedule,
			AgentName:   "claude",
			IsEnabled:   false,
			GateCommand: buildStage.GateCommand("node", root, home),
			ManagedBy:   projectconfig.DefaultsMarker,
		}); err != nil {
			t.Fatalf("create claude build job: %v", err)
		}
		// Alphabetically second job fails preflight.
		if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
			RepoID:      repo.ID,
			Name:        "z-build-codex",
			Prompt:      buildStage.Prompt("codex"),
			Schedule:    buildStage.DefaultSchedule,
			AgentName:   "codex",
			IsEnabled:   false,
			GateCommand: buildStage.GateCommand("node", codexRoot, home),
			ManagedBy:   "boss-project",
		}); err != nil {
			t.Fatalf("create codex build job: %v", err)
		}

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		got := stageByName(t, resp.Msg, "build")
		wantCodexOnly := []string{"gate script " + codexGate + " is not installed"}
		if !slices.Equal(got.GetPreflightFailures(), wantCodexOnly) {
			t.Fatalf("build PreflightFailures = %v, want %v", got.GetPreflightFailures(), wantCodexOnly)
		}

		// When both agents fail on a shared cause (missing node) plus their own missing gate,
		// the shared failure is reported once alongside both per-agent failures.
		delete(host.bins, "node")
		claudeGate := filepath.Join(root, filepath.FromSlash(buildStage.GatePath()))
		delete(host.files, claudeGate)

		resp, err = srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory (both failing): %v", err)
		}
		got = stageByName(t, resp.Msg, "build")
		wantBoth := []string{
			"node is not on the daemon's service PATH or on your PATH",
			"gate script " + claudeGate + " is not installed",
			"gate script " + codexGate + " is not installed",
		}
		if !slices.Equal(got.GetPreflightFailures(), wantBoth) {
			t.Fatalf("build PreflightFailures (both failing) = %v, want %v", got.GetPreflightFailures(), wantBoth)
		}
	})

	t.Run("nil stageCronHost leaves disabled seeded preflight failures empty", func(t *testing.T) {
		srv, repos, cronJobs := newStageCronTestServer(t, nil, []string{"claude"}, nil)
		repo := createFactoryTestRepo(t, repos, "app")
		buildStage, _ := projectconfig.DefaultFactoryStages().Lookup("build")

		if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
			RepoID:      repo.ID,
			Name:        buildStage.JobName,
			Prompt:      buildStage.Prompt("claude"),
			Schedule:    buildStage.DefaultSchedule,
			AgentName:   "claude",
			IsEnabled:   false,
			GateCommand: buildStage.GateCommand("node", root, home),
			ManagedBy:   projectconfig.DefaultsMarker,
		}); err != nil {
			t.Fatalf("cronJobs.Create: %v", err)
		}

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		got := stageByName(t, resp.Msg, "build")
		if got.GetState() != pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_DISABLED {
			t.Fatalf("build State = %v, want DISABLED", got.GetState())
		}
		if got.GetIsPreflightChecked() {
			t.Errorf("build IsPreflightChecked = true, want false with nil stageCronHost")
		}
		if len(got.GetPreflightFailures()) != 0 {
			t.Errorf("build PreflightFailures = %v, want empty with nil stageCronHost", got.GetPreflightFailures())
		}
	})
}

func TestGetRepoFactory_CustomAndRepoLocalVerifyJobs(t *testing.T) {
	const (
		home = "/Users/tester"
		root = "/Users/tester/.claude/skills"
	)

	t.Run("hand-named prompt job and repo-local gate job both appear under verify", func(t *testing.T) {
		host := readyStageCronHost(home, "claude", root)
		srv, repos, cronJobs := newStageCronTestServer(t, host, []string{"claude"}, nil)
		repo := createFactoryTestRepo(t, repos, "app")

		if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
			RepoID:    repo.ID,
			Name:      "my-verify",
			Prompt:    "/boss-verify",
			Schedule:  "*/10 * * * *",
			AgentName: "claude",
			IsEnabled: true,
		}); err != nil {
			t.Fatalf("create prompt verify job: %v", err)
		}
		if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
			RepoID:      repo.ID,
			Name:        "local-verify",
			Prompt:      "custom local verify prompt",
			Schedule:    "*/10 * * * *",
			AgentName:   "claude",
			IsEnabled:   false,
			GateCommand: "node scripts/cron-gates/boss-verify.mjs",
		}); err != nil {
			t.Fatalf("create repo-local verify job: %v", err)
		}

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		got := stageByName(t, resp.Msg, "verify")
		if got.GetState() != pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_ENABLED {
			t.Fatalf("verify State = %v, want ENABLED", got.GetState())
		}
		var names []string
		for _, j := range got.GetCronJobs() {
			names = append(names, j.GetName())
		}
		slices.Sort(names)
		wantNames := []string{"local-verify", "my-verify"}
		if !slices.Equal(names, wantNames) {
			t.Errorf("verify CronJobs names = %v, want %v", names, wantNames)
		}
	})

	t.Run("disabled repo-local verify job skips host preflight completely", func(t *testing.T) {
		base := &fakeStageCronHost{homeDir: home}
		spy := &repoFactorySpyHost{stageCronHost: base}
		srv, repos, cronJobs := newStageCronTestServer(t, spy, []string{"claude"}, nil)
		repo := createFactoryTestRepo(t, repos, "app")

		if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
			RepoID:      repo.ID,
			Name:        "local-verify",
			Prompt:      "run local verify workflow",
			Schedule:    "*/10 * * * *",
			AgentName:   "claude",
			IsEnabled:   false,
			GateCommand: "node ./toolbox/cron-gates/boss-verify.mjs",
		}); err != nil {
			t.Fatalf("create repo-local verify job: %v", err)
		}
		spy.resetCalls()

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		got := stageByName(t, resp.Msg, "verify")
		if got.GetState() != pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_DISABLED {
			t.Fatalf("verify State = %v, want DISABLED", got.GetState())
		}
		if len(got.GetPreflightFailures()) != 0 {
			t.Errorf("verify PreflightFailures = %v, want empty", got.GetPreflightFailures())
		}
		if spy.lookPathCalls != 0 || spy.fileExistsCalls != 0 || spy.skillRootCalls != 0 || spy.homeDirCalls != 0 {
			t.Errorf("host called for disabled repo-local job: lookPath=%d fileExists=%d skillRoot=%d homeDir=%d, want all 0",
				spy.lookPathCalls, spy.fileExistsCalls, spy.skillRootCalls, spy.homeDirCalls)
		}
	})
}

func TestGetRepoFactory_IsolationErrorsAndSettings(t *testing.T) {
	const (
		home = "/Users/tester"
		root = "/Users/tester/.claude/skills"
	)

	t.Run("another repo's jobs never appear", func(t *testing.T) {
		host := readyStageCronHost(home, "claude", root)
		srv, repos, cronJobs := newStageCronTestServer(t, host, []string{"claude"}, nil)
		repoA := createFactoryTestRepo(t, repos, "repo-a")
		repoB := createFactoryTestRepo(t, repos, "repo-b")

		if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
			RepoID:    repoB.ID,
			Name:      "factory-plan",
			Prompt:    "/boss-plan",
			Schedule:  "*/15 * * * *",
			AgentName: "claude",
			IsEnabled: true,
		}); err != nil {
			t.Fatalf("cronJobs.Create: %v", err)
		}

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repoA.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		for _, st := range resp.Msg.GetStages() {
			if st.GetState() != pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_MISSING {
				t.Errorf("repoA stage %q State = %v, want MISSING", st.GetStage(), st.GetState())
			}
			if len(st.GetCronJobs()) != 0 {
				t.Errorf("repoA stage %q has %d jobs, want 0", st.GetStage(), len(st.GetCronJobs()))
			}
		}
	})

	t.Run("cron store error returns Internal with nil response", func(t *testing.T) {
		srv, repos, cronJobs := newStageCronTestServer(t, nil, []string{"claude"}, nil)
		repo := createFactoryTestRepo(t, repos, "app")
		srv.cronJobs = &repoFactoryListErrStore{
			cronJobStore: cronJobs,
			err:          errors.New("sqlite busy"),
		}

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if got := connect.CodeOf(err); got != connect.CodeInternal {
			t.Fatalf("GetRepoFactory error code = %v, want Internal (err=%v)", got, err)
		}
		if resp != nil {
			t.Fatalf("GetRepoFactory response = %v, want nil on error", resp)
		}
	})

	t.Run("empty and unknown repo_id return InvalidArgument and NotFound", func(t *testing.T) {
		srv, _, _ := newStageCronTestServer(t, nil, []string{"claude"}, nil)

		if resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: "",
		})); connect.CodeOf(err) != connect.CodeInvalidArgument || resp != nil {
			t.Fatalf("empty repo_id: code=%v resp=%v, want InvalidArgument and nil resp", connect.CodeOf(err), resp)
		}

		if resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: "does-not-exist",
		})); connect.CodeOf(err) != connect.CodeNotFound || resp != nil {
			t.Fatalf("unknown repo_id: code=%v resp=%v, want NotFound and nil resp", connect.CodeOf(err), resp)
		}
	})

	t.Run("settings match GetRepoSettings and mask stored secrets", func(t *testing.T) {
		srv, repos, _ := newStageCronTestServer(t, nil, []string{"claude"}, nil)
		id := seedRepoWithSecrets(t, repos)

		settingsResp, err := srv.GetRepoSettings(context.Background(), connect.NewRequest(&pb.GetRepoSettingsRequest{Id: id}))
		if err != nil {
			t.Fatalf("GetRepoSettings: %v", err)
		}
		factoryResp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{RepoId: id}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}

		gotSettings := factoryResp.Msg.GetSettings()
		if !proto.Equal(gotSettings, settingsResp.Msg.GetSettings()) {
			t.Errorf("GetRepoFactory Settings = %v, want %v", gotSettings, settingsResp.Msg.GetSettings())
		}
		if !gotSettings.GetHasLinearKey() || !gotSettings.GetHasSentryKey() {
			t.Errorf("key presence flags = (linear=%v, sentry=%v), want (true, true)",
				gotSettings.GetHasLinearKey(), gotSettings.GetHasSentryKey())
		}

		binOut, err := proto.Marshal(factoryResp.Msg)
		if err != nil {
			t.Fatalf("proto.Marshal: %v", err)
		}
		jsonOut, err := protojson.Marshal(factoryResp.Msg)
		if err != nil {
			t.Fatalf("protojson.Marshal: %v", err)
		}
		for _, marker := range []string{"SECRET_MARKER_L", "SECRET_MARKER_S"} {
			if bytes.Contains(binOut, []byte(marker)) {
				t.Errorf("proto.Marshal output leaked secret marker %q", marker)
			}
			if bytes.Contains(jsonOut, []byte(marker)) {
				t.Errorf("protojson.Marshal output leaked secret marker %q", marker)
			}
		}
	})
}

type recordingRepoTrackerDetector struct {
	calls []domain.TrackerDetectionRequest
	det   domain.TrackerDetection
	err   error
}

func (d *recordingRepoTrackerDetector) DetectTracker(_ context.Context, req domain.TrackerDetectionRequest) (domain.TrackerDetection, error) {
	d.calls = append(d.calls, req)
	if d.err != nil {
		return domain.TrackerDetection{}, d.err
	}
	return d.det, nil
}

func newRepoFactoryTrackerTestServer(
	t *testing.T,
	detector repoTrackerDetector,
	overlay func(map[string]string, string, *domain.Repo) map[string]string,
	logBuf *bytes.Buffer,
) (*Server, db.RepoStore) {
	t.Helper()
	sqlDB := setupServerTestDB(t)
	repos := db.NewRepoStore(sqlDB)
	cronJobs := db.NewCronJobStore(sqlDB)
	logger := zerolog.Nop()
	if logBuf != nil {
		logger = zerolog.New(logBuf)
	}
	srv := New(Config{
		Repos:              repos,
		CronJobs:           cronJobs,
		EnvironmentOverlay: overlay,
		RepoTracker:        detector,
		Logger:             logger,
	})
	return srv, repos
}

func TestGetRepoFactory_TrackerDetection(t *testing.T) {
	t.Run("stored key only via overlay", func(t *testing.T) {
		const sentinel = "lin_api_STORED_KEY_SENTINEL_2745"
		detector := &recordingRepoTrackerDetector{
			det: domain.TrackerDetection{
				Tracker: "linear",
				Reason:  "linear-api-key",
			},
		}
		var overlayDir, overlayRepoID string
		overlay := func(base map[string]string, dir string, repo *domain.Repo) map[string]string {
			overlayDir = dir
			if repo != nil {
				overlayRepoID = repo.ID
			}
			return map[string]string{
				"LINEAR_API_KEY": repo.LinearAPIKey,
			}
		}
		srv, repos := newRepoFactoryTrackerTestServer(t, detector, overlay, nil)
		repo := createFactoryTestRepo(t, repos, "stored-key")
		key := sentinel
		if _, err := repos.Update(context.Background(), repo.ID, db.UpdateRepoParams{LinearAPIKey: &key}); err != nil {
			t.Fatalf("repos.Update: %v", err)
		}

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		if overlayDir != repo.LocalPath || overlayRepoID != repo.ID {
			t.Errorf("overlay called with (dir=%q, repoID=%q), want (%q, %q)", overlayDir, overlayRepoID, repo.LocalPath, repo.ID)
		}
		if len(detector.calls) != 1 {
			t.Fatalf("detector calls = %d, want 1", len(detector.calls))
		}
		wantReq := domain.TrackerDetectionRequest{
			Dir:             repo.LocalPath,
			HasLinearKey:    true,
			TrackerOverride: "",
		}
		if detector.calls[0] != wantReq {
			t.Errorf("detector req = %+v, want %+v", detector.calls[0], wantReq)
		}
		got := resp.Msg.GetTracker()
		if got == nil {
			t.Fatal("GetTracker() = nil, want populated")
		}
		if got.GetTracker() != "linear" || got.GetReason() != "linear-api-key" || got.GetGithubRepository() != "" || got.GetErrorMessage() != "" {
			t.Errorf("GetTracker() = %+v, want tracker=linear reason=linear-api-key", got)
		}
	})

	t.Run("dotenv key only via overlay", func(t *testing.T) {
		const sentinel = "lin_api_DOTENV_KEY_SENTINEL_2745"
		detector := &recordingRepoTrackerDetector{
			det: domain.TrackerDetection{
				Tracker: "linear",
				Reason:  "linear-api-key",
			},
		}
		overlay := func(_ map[string]string, _ string, _ *domain.Repo) map[string]string {
			return map[string]string{
				"LINEAR_API_KEY": sentinel,
			}
		}
		srv, repos := newRepoFactoryTrackerTestServer(t, detector, overlay, nil)
		repo := createFactoryTestRepo(t, repos, "dotenv-key")

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		if len(detector.calls) != 1 {
			t.Fatalf("detector calls = %d, want 1", len(detector.calls))
		}
		wantReq := domain.TrackerDetectionRequest{
			Dir:             repo.LocalPath,
			HasLinearKey:    true,
			TrackerOverride: "",
		}
		if detector.calls[0] != wantReq {
			t.Errorf("detector req = %+v, want %+v", detector.calls[0], wantReq)
		}
		if got := resp.Msg.GetTracker(); got == nil || got.GetTracker() != "linear" || got.GetReason() != "linear-api-key" {
			t.Errorf("GetTracker() = %+v, want linear/linear-api-key", got)
		}
	})

	t.Run("dotenv TRACKER override allows linear and github and filters arbitrary values", func(t *testing.T) {
		cases := []struct {
			name       string
			rawTracker string
			wantOverr  string
			det        domain.TrackerDetection
			wantRepo   string
		}{
			{
				name:       "github override with surrounding whitespace",
				rawTracker: " github ",
				wantOverr:  "github",
				det: domain.TrackerDetection{
					Tracker:          "github",
					Reason:           "github-origin",
					GitHubRepository: "acme/app",
				},
				wantRepo: "acme/app",
			},
			{
				name:       "linear override",
				rawTracker: "linear",
				wantOverr:  "linear",
				det: domain.TrackerDetection{
					Tracker: "linear",
					Reason:  "env-override",
				},
			},
			{
				name:       "arbitrary non-tracker env value is dropped",
				rawTracker: "jira-secret-token",
				wantOverr:  "",
				det: domain.TrackerDetection{
					Tracker: "linear",
					Reason:  "default",
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				detector := &recordingRepoTrackerDetector{det: tc.det}
				overlay := func(_ map[string]string, _ string, _ *domain.Repo) map[string]string {
					return map[string]string{
						"TRACKER": tc.rawTracker,
					}
				}
				srv, repos := newRepoFactoryTrackerTestServer(t, detector, overlay, nil)
				repo := createFactoryTestRepo(t, repos, "override")

				resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
					RepoId: repo.ID,
				}))
				if err != nil {
					t.Fatalf("GetRepoFactory: %v", err)
				}
				if len(detector.calls) != 1 {
					t.Fatalf("detector calls = %d, want 1", len(detector.calls))
				}
				if detector.calls[0].TrackerOverride != tc.wantOverr {
					t.Errorf("TrackerOverride = %q, want %q", detector.calls[0].TrackerOverride, tc.wantOverr)
				}
				if detector.calls[0].HasLinearKey {
					t.Errorf("HasLinearKey = true, want false")
				}
				got := resp.Msg.GetTracker()
				if got == nil {
					t.Fatal("GetTracker() = nil, want populated")
				}
				if got.GetTracker() != tc.det.Tracker || got.GetReason() != tc.det.Reason || got.GetGithubRepository() != tc.wantRepo || got.GetErrorMessage() != "" {
					t.Errorf("GetTracker() = %+v, want tracker=%q reason=%q repo=%q", got, tc.det.Tracker, tc.det.Reason, tc.wantRepo)
				}
			})
		}
	})

	t.Run("dotenv HOME forwards absolute and resolves relative paths against repo checkout", func(t *testing.T) {
		absHome := filepath.Join(t.TempDir(), "isolated-home")
		cases := []struct {
			name     string
			rawHome  string
			wantHome func(repoDir string) string
		}{
			{
				name:    "absolute HOME is forwarded",
				rawHome: absHome,
				wantHome: func(_ string) string {
					return absHome
				},
			},
			{
				name:    "relative HOME resolves against repo local path",
				rawHome: ".boss-home",
				wantHome: func(repoDir string) string {
					return filepath.Join(repoDir, ".boss-home")
				},
			},
			{
				name:    "whitespace-only HOME leaves Home empty",
				rawHome: "   ",
				wantHome: func(_ string) string {
					return ""
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				detector := &recordingRepoTrackerDetector{
					det: domain.TrackerDetection{
						Tracker:          "github",
						Reason:           "github-origin",
						GitHubRepository: "acme/app",
					},
				}
				overlay := func(_ map[string]string, _ string, _ *domain.Repo) map[string]string {
					return map[string]string{
						"HOME": tc.rawHome,
					}
				}
				srv, repos := newRepoFactoryTrackerTestServer(t, detector, overlay, nil)
				repo := createFactoryTestRepo(t, repos, "home-override")

				_, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
					RepoId: repo.ID,
				}))
				if err != nil {
					t.Fatalf("GetRepoFactory: %v", err)
				}
				if len(detector.calls) != 1 {
					t.Fatalf("detector calls = %d, want 1", len(detector.calls))
				}
				want := tc.wantHome(repo.LocalPath)
				if detector.calls[0].Home != want {
					t.Errorf("detector req Home = %q, want %q", detector.calls[0].Home, want)
				}
			})
		}
	})

	t.Run("no overlay seam falls back to stored LinearAPIKey", func(t *testing.T) {
		for _, withKey := range []bool{false, true} {
			name := "without stored key"
			if withKey {
				name = "with stored key"
			}
			t.Run(name, func(t *testing.T) {
				detector := &recordingRepoTrackerDetector{
					det: domain.TrackerDetection{
						Tracker: "linear",
						Reason:  "default",
					},
				}
				srv, repos := newRepoFactoryTrackerTestServer(t, detector, nil, nil)
				repo := createFactoryTestRepo(t, repos, "no-overlay")
				if withKey {
					key := "lin_api_NO_OVERLAY_SENTINEL"
					if _, err := repos.Update(context.Background(), repo.ID, db.UpdateRepoParams{LinearAPIKey: &key}); err != nil {
						t.Fatalf("repos.Update: %v", err)
					}
				}

				_, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
					RepoId: repo.ID,
				}))
				if err != nil {
					t.Fatalf("GetRepoFactory: %v", err)
				}
				if len(detector.calls) != 1 {
					t.Fatalf("detector calls = %d, want 1", len(detector.calls))
				}
				wantReq := domain.TrackerDetectionRequest{
					Dir:             repo.LocalPath,
					HasLinearKey:    withKey,
					TrackerOverride: "",
				}
				if detector.calls[0] != wantReq {
					t.Errorf("detector req = %+v, want %+v", detector.calls[0], wantReq)
				}
			})
		}
	})

	t.Run("detector error populates error_message only and still returns stages and settings", func(t *testing.T) {
		const sentinel = "lin_api_ERR_LOG_SENTINEL_2745"
		var logBuf bytes.Buffer
		detector := &recordingRepoTrackerDetector{
			err: errors.New("node binary not found"),
		}
		overlay := func(_ map[string]string, _ string, _ *domain.Repo) map[string]string {
			return map[string]string{
				"LINEAR_API_KEY": sentinel,
			}
		}
		srv, repos := newRepoFactoryTrackerTestServer(t, detector, overlay, &logBuf)
		repo := createFactoryTestRepo(t, repos, "err-case")

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory returned error %v, want fail-open response", err)
		}
		if len(resp.Msg.GetStages()) != len(projectconfig.DefaultFactoryStages()) {
			t.Errorf("stages len = %d, want %d", len(resp.Msg.GetStages()), len(projectconfig.DefaultFactoryStages()))
		}
		if resp.Msg.GetSettings() == nil {
			t.Error("GetSettings() = nil, want populated")
		}
		got := resp.Msg.GetTracker()
		if got == nil {
			t.Fatal("GetTracker() = nil, want populated error_message")
		}
		if got.GetErrorMessage() != "node binary not found" {
			t.Errorf("ErrorMessage = %q, want %q", got.GetErrorMessage(), "node binary not found")
		}
		if got.GetTracker() != "" || got.GetReason() != "" || got.GetGithubRepository() != "" {
			t.Errorf("error tracker leaked fields: %+v", got)
		}

		entries := parseJSONLogLines(t, &logBuf)
		if len(entries) != 1 {
			t.Fatalf("warn log entries = %d (%s), want 1", len(entries), logBuf.String())
		}
		if entries[0]["level"] != "warn" {
			t.Errorf("log level = %v, want warn", entries[0]["level"])
		}
		if entries[0]["repo_id"] != repo.ID {
			t.Errorf("log repo_id = %v, want %q", entries[0]["repo_id"], repo.ID)
		}
		if strings.Contains(logBuf.String(), sentinel) {
			t.Errorf("warn log leaked secret sentinel: %s", logBuf.String())
		}
	})

	t.Run("nil detector leaves tracker unset", func(t *testing.T) {
		srv, repos := newRepoFactoryTrackerTestServer(t, nil, nil, nil)
		repo := createFactoryTestRepo(t, repos, "nil-detector")

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		if resp.Msg.GetTracker() != nil {
			t.Errorf("GetTracker() = %+v, want nil", resp.Msg.GetTracker())
		}
		if len(resp.Msg.GetStages()) != len(projectconfig.DefaultFactoryStages()) {
			t.Errorf("stages len = %d, want %d", len(resp.Msg.GetStages()), len(projectconfig.DefaultFactoryStages()))
		}
		if resp.Msg.GetSettings() == nil {
			t.Error("GetSettings() = nil, want populated")
		}
	})

	t.Run("linear api key sentinel never reaches detector request or marshalled response", func(t *testing.T) {
		const (
			linearSentinel = "lin_api_SECRET_SENTINEL_NEVER_LEAK_2745"
			extraSentinel  = "sntry_SECRET_SENTINEL_NEVER_LEAK_2745"
		)
		detector := &recordingRepoTrackerDetector{
			det: domain.TrackerDetection{
				Tracker: "linear",
				Reason:  "linear-api-key",
			},
		}
		overlay := func(_ map[string]string, _ string, repo *domain.Repo) map[string]string {
			return map[string]string{
				"LINEAR_API_KEY": repo.LinearAPIKey,
				"SENTRY_API_KEY": extraSentinel,
				"TRACKER":        linearSentinel,
			}
		}
		srv, repos := newRepoFactoryTrackerTestServer(t, detector, overlay, nil)
		repo := createFactoryTestRepo(t, repos, "secret-leak")
		lin := linearSentinel
		sen := extraSentinel
		if _, err := repos.Update(context.Background(), repo.ID, db.UpdateRepoParams{
			LinearAPIKey: &lin,
			SentryAPIKey: &sen,
		}); err != nil {
			t.Fatalf("repos.Update: %v", err)
		}

		resp, err := srv.GetRepoFactory(context.Background(), connect.NewRequest(&pb.GetRepoFactoryRequest{
			RepoId: repo.ID,
		}))
		if err != nil {
			t.Fatalf("GetRepoFactory: %v", err)
		}
		if len(detector.calls) != 1 {
			t.Fatalf("detector calls = %d, want 1", len(detector.calls))
		}
		if !detector.calls[0].HasLinearKey {
			t.Errorf("HasLinearKey = false, want true")
		}
		if detector.calls[0].TrackerOverride != "" {
			t.Errorf("TrackerOverride = %q, want empty for sentinel value", detector.calls[0].TrackerOverride)
		}

		reqText := fmt.Sprintf("%+v", detector.calls[0])
		jsonOut, err := protojson.Marshal(resp.Msg)
		if err != nil {
			t.Fatalf("protojson.Marshal: %v", err)
		}
		binOut, err := proto.Marshal(resp.Msg)
		if err != nil {
			t.Fatalf("proto.Marshal: %v", err)
		}
		for _, sentinel := range []string{linearSentinel, extraSentinel} {
			if strings.Contains(reqText, sentinel) {
				t.Errorf("TrackerDetectionRequest leaked sentinel %q: %s", sentinel, reqText)
			}
			if bytes.Contains(jsonOut, []byte(sentinel)) {
				t.Errorf("protojson.Marshal output leaked sentinel %q", sentinel)
			}
			if bytes.Contains(binOut, []byte(sentinel)) {
				t.Errorf("proto.Marshal output leaked sentinel %q", sentinel)
			}
		}
	})
}
