package server

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/recurser/bossd/internal/domain"
)

func newSetupDecisionTestServer(t *testing.T, repo *domain.Repo) (*Server, string) {
	t.Helper()
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("BOSS_SETTINGS_PATH", settingsPath)

	var repos []*domain.Repo
	if repo != nil {
		repos = []*domain.Repo{repo}
	}
	srv := New(Config{
		Repos:    &setupCheckRepos{repos: repos},
		Sessions: &setupCheckSessions{},
	})
	return srv, settingsPath
}

func TestSetSetupCheckDecisionMachineScope_BossInit_AC272401(t *testing.T) {
	srv, settingsPath := newSetupDecisionTestServer(t, nil)

	resp, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
		CheckId: "gh-auth",
		Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
		Reason:  "  offline workstation  ",
	}))
	if err != nil {
		t.Fatalf("decline gh-auth: %v", err)
	}
	if resp.Msg.GetScope() != pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_MACHINE {
		t.Fatalf("scope = %v, want MACHINE", resp.Msg.GetScope())
	}
	if !resp.Msg.GetIsChanged() {
		t.Fatal("is_changed = false, want true")
	}
	if resp.Msg.GetWrittenPath() != settingsPath {
		t.Fatalf("written_path = %q, want %q", resp.Msg.GetWrittenPath(), settingsPath)
	}

	firstBytes, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("read settings.json: %v", err)
	}
	loaded, err := config.LoadFrom(settingsPath)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if reason, ok := loaded.SetupDecisions.Declined("gh-auth"); !ok || reason != "offline workstation" {
		t.Fatalf("settings declined gh-auth = (%q, %v), want (%q, true)", reason, ok, "offline workstation")
	}

	repeat, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
		CheckId: "gh-auth",
		Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
		Reason:  "offline workstation",
	}))
	if err != nil {
		t.Fatalf("repeat decline: %v", err)
	}
	if repeat.Msg.GetIsChanged() || repeat.Msg.GetWrittenPath() != "" {
		t.Fatalf("repeat = (changed=%v, path=%q), want (false, empty)", repeat.Msg.GetIsChanged(), repeat.Msg.GetWrittenPath())
	}
	if repeat.Msg.GetScope() != pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_MACHINE {
		t.Fatalf("repeat scope = %v, want MACHINE", repeat.Msg.GetScope())
	}
	afterRepeatBytes, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("read settings after repeat: %v", err)
	}
	if !bytes.Equal(firstBytes, afterRepeatBytes) {
		t.Fatal("settings.json bytes changed on idempotent repeat")
	}

	updated, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
		CheckId: "gh-auth",
		Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
		Reason:  "uses local mirror only",
	}))
	if err != nil {
		t.Fatalf("update reason: %v", err)
	}
	if !updated.Msg.GetIsChanged() || updated.Msg.GetWrittenPath() != settingsPath {
		t.Fatalf("update = (changed=%v, path=%q), want (true, %q)", updated.Msg.GetIsChanged(), updated.Msg.GetWrittenPath(), settingsPath)
	}
	loaded, err = config.LoadFrom(settingsPath)
	if err != nil {
		t.Fatalf("LoadFrom after update: %v", err)
	}
	if reason, ok := loaded.SetupDecisions.Declined("gh-auth"); !ok || reason != "uses local mirror only" {
		t.Fatalf("updated reason = (%q, %v), want (%q, true)", reason, ok, "uses local mirror only")
	}

	cleared, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
		CheckId: "gh-auth",
		Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_CLEAR,
	}))
	if err != nil {
		t.Fatalf("clear gh-auth: %v", err)
	}
	if !cleared.Msg.GetIsChanged() || cleared.Msg.GetWrittenPath() != settingsPath {
		t.Fatalf("clear = (changed=%v, path=%q), want (true, %q)", cleared.Msg.GetIsChanged(), cleared.Msg.GetWrittenPath(), settingsPath)
	}
	loaded, err = config.LoadFrom(settingsPath)
	if err != nil {
		t.Fatalf("LoadFrom after clear: %v", err)
	}
	if !loaded.SetupDecisions.IsZero() {
		t.Fatalf("expected zero SetupDecisions after clear, got %+v", loaded.SetupDecisions)
	}

	clearAgain, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
		CheckId: "gh-auth",
		Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_CLEAR,
	}))
	if err != nil {
		t.Fatalf("repeat clear: %v", err)
	}
	if clearAgain.Msg.GetIsChanged() || clearAgain.Msg.GetWrittenPath() != "" {
		t.Fatalf("repeat clear = (changed=%v, path=%q), want (false, empty)", clearAgain.Msg.GetIsChanged(), clearAgain.Msg.GetWrittenPath())
	}
}

func TestSetSetupCheckDecisionRepoScopeMinimalAndExisting_BossInit_AC272401(t *testing.T) {
	repoDir := t.TempDir()
	repo := &domain.Repo{
		ID:        "repo-1",
		LocalPath: repoDir,
		OriginURL: "git@github.com:acme/widget-app.git",
		IsTrusted: false,
	}
	srv, _ := newSetupDecisionTestServer(t, repo)
	projectPath := filepath.Join(repoDir, projectconfig.FileName)

	clearMissing, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
		CheckId:       "repo-registered",
		Action:        pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_CLEAR,
		WorkspacePath: repoDir,
	}))
	if err != nil {
		t.Fatalf("clear when file absent: %v", err)
	}
	if clearMissing.Msg.GetScope() != pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO {
		t.Fatalf("scope = %v, want REPO", clearMissing.Msg.GetScope())
	}
	if clearMissing.Msg.GetIsChanged() || clearMissing.Msg.GetWrittenPath() != "" {
		t.Fatalf("clear missing = (changed=%v, path=%q), want (false, empty)", clearMissing.Msg.GetIsChanged(), clearMissing.Msg.GetWrittenPath())
	}
	if _, statErr := os.Stat(projectPath); !os.IsNotExist(statErr) {
		t.Fatalf("clear when absent created %s", projectPath)
	}

	declineResp, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
		CheckId:       "repo-registered",
		Action:        pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
		Reason:        "  managed externally  ",
		WorkspacePath: repoDir,
	}))
	if err != nil {
		t.Fatalf("decline repo-registered: %v", err)
	}
	if declineResp.Msg.GetScope() != pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_REPO {
		t.Fatalf("scope = %v, want REPO", declineResp.Msg.GetScope())
	}
	if !declineResp.Msg.GetIsChanged() || declineResp.Msg.GetWrittenPath() != projectPath {
		t.Fatalf("decline = (changed=%v, path=%q), want (true, %q)", declineResp.Msg.GetIsChanged(), declineResp.Msg.GetWrittenPath(), projectPath)
	}

	firstBytes, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatalf("read minimal %s: %v", projectPath, err)
	}
	cfg, warnings, err := projectconfig.Decode(firstBytes)
	if err != nil || len(warnings) > 0 {
		t.Fatalf("Decode minimal file: warnings=%v err=%v", warnings, err)
	}
	if err := projectconfig.Validate(cfg); err != nil {
		t.Fatalf("Validate minimal file: %v", err)
	}
	if cfg.Project != "widget-app" || cfg.Repo.OriginURL != "https://github.com/acme/widget-app" {
		t.Fatalf("unexpected minimal header: project=%q origin=%q", cfg.Project, cfg.Repo.OriginURL)
	}
	if cfg.Daemons != nil || cfg.Crons != nil || cfg.Cloud != nil {
		t.Fatalf("minimal file must leave other sections unmanaged: %+v", cfg)
	}
	if got := cfg.Setup.DeclinedMap()["repo-registered"]; got != "managed externally" {
		t.Fatalf("declined[repo-registered] = %q, want %q", got, "managed externally")
	}

	repeatResp, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
		CheckId: "repo-registered",
		Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
		Reason:  "managed externally",
		RepoId:  "repo-1",
	}))
	if err != nil {
		t.Fatalf("repeat repo decline: %v", err)
	}
	if repeatResp.Msg.GetIsChanged() || repeatResp.Msg.GetWrittenPath() != "" {
		t.Fatalf("repeat = (changed=%v, path=%q), want (false, empty)", repeatResp.Msg.GetIsChanged(), repeatResp.Msg.GetWrittenPath())
	}
	afterRepeat, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatalf("read after repeat: %v", err)
	}
	if !bytes.Equal(firstBytes, afterRepeat) {
		t.Fatal(".boss-project.json bytes changed on idempotent repeat")
	}

	clearResp, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
		CheckId: "repo-registered",
		Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_CLEAR,
		RepoId:  "repo-1",
	}))
	if err != nil {
		t.Fatalf("clear repo-registered: %v", err)
	}
	if !clearResp.Msg.GetIsChanged() || clearResp.Msg.GetWrittenPath() != projectPath {
		t.Fatalf("clear = (changed=%v, path=%q), want (true, %q)", clearResp.Msg.GetIsChanged(), clearResp.Msg.GetWrittenPath(), projectPath)
	}
	afterClear, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatalf("read after clear: %v", err)
	}
	cfgAfterClear, warnings, err := projectconfig.Decode(afterClear)
	if err != nil || len(warnings) > 0 {
		t.Fatalf("Decode after clear: warnings=%v err=%v", warnings, err)
	}
	if cfgAfterClear.Setup != nil {
		t.Fatalf("expected nil Setup after clearing last decision, got %+v", cfgAfterClear.Setup)
	}
}

func TestSetSetupCheckDecisionPreservesUnknownIDsAndFileMode(t *testing.T) {
	repoDir := t.TempDir()
	repo := &domain.Repo{
		ID:        "repo-1",
		LocalPath: repoDir,
		OriginURL: "https://github.com/acme/widget-app.git",
	}
	srv, _ := newSetupDecisionTestServer(t, repo)
	projectPath := filepath.Join(repoDir, projectconfig.FileName)

	seed := `{
  "version": 1,
  "project": "widget-app",
  "repo": {
    "originUrl": "https://github.com/acme/widget-app"
  },
  "setup": {
    "declined": [
      {
        "id": "legacy-removed-check",
        "reason": "kept for older binaries"
      }
    ]
  }
}
`
	if err := os.WriteFile(projectPath, []byte(seed), 0o640); err != nil {
		t.Fatalf("write seed: %v", err)
	}

	if _, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
		CheckId: "repo-registered",
		Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
		Reason:  "manual registration",
		RepoId:  "repo-1",
	})); err != nil {
		t.Fatalf("decline repo-registered: %v", err)
	}

	data, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatalf("read updated project config: %v", err)
	}
	cfg, warnings, err := projectconfig.Decode(data)
	if err != nil || len(warnings) > 0 {
		t.Fatalf("Decode updated: warnings=%v err=%v", warnings, err)
	}
	declined := cfg.Setup.DeclinedMap()
	if declined["legacy-removed-check"] != "kept for older binaries" {
		t.Fatalf("unknown decision ID was not preserved: %+v", declined)
	}
	if declined["repo-registered"] != "manual registration" {
		t.Fatalf("new decision missing: %+v", declined)
	}
	info, err := os.Stat(projectPath)
	if err != nil {
		t.Fatalf("stat updated project config: %v", err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("file mode = %04o, want 0640", info.Mode().Perm())
	}
}

func TestSetSetupCheckDecisionRefusalsLeaveFilesByteIdentical_BossInit_AC272403(t *testing.T) {
	t.Run("validation errors leave files untouched", func(t *testing.T) {
		repoDir := t.TempDir()
		repo := &domain.Repo{ID: "repo-1", LocalPath: repoDir, OriginURL: "https://github.com/acme/demo.git"}
		srv, settingsPath := newSetupDecisionTestServer(t, repo)

		if err := config.SaveTo(settingsPath, config.Settings{DefaultAgent: "claude"}); err != nil {
			t.Fatalf("seed settings: %v", err)
		}
		origSettings, err := os.ReadFile(settingsPath)
		if err != nil {
			t.Fatalf("read orig settings: %v", err)
		}

		cases := []struct {
			name string
			req  *pb.SetSetupCheckDecisionRequest
		}{
			{
				name: "unknown check id",
				req: &pb.SetSetupCheckDecisionRequest{
					CheckId: "does-not-exist",
					Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
					Reason:  "nope",
				},
			},
			{
				name: "daemon-running is not declinable",
				req: &pb.SetSetupCheckDecisionRequest{
					CheckId: "daemon-running",
					Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
					Reason:  "nope",
				},
			},
			{
				name: "unspecified action",
				req: &pb.SetSetupCheckDecisionRequest{
					CheckId: "gh-auth",
					Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_UNSPECIFIED,
					Reason:  "nope",
				},
			},
			{
				name: "decline missing reason",
				req: &pb.SetSetupCheckDecisionRequest{
					CheckId: "gh-auth",
					Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
					Reason:  "   ",
				},
			},
			{
				name: "both repo_id and workspace_path set",
				req: &pb.SetSetupCheckDecisionRequest{
					CheckId:       "repo-registered",
					Action:        pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
					Reason:        "nope",
					RepoId:        "repo-1",
					WorkspacePath: repoDir,
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(tc.req))
				if connect.CodeOf(err) != connect.CodeInvalidArgument {
					t.Fatalf("code = %v (err=%v), want InvalidArgument", connect.CodeOf(err), err)
				}
			})
		}

		afterSettings, err := os.ReadFile(settingsPath)
		if err != nil {
			t.Fatalf("read settings after refusals: %v", err)
		}
		if !bytes.Equal(origSettings, afterSettings) {
			t.Fatal("settings.json changed after InvalidArgument refusals")
		}
		if _, err := os.Stat(filepath.Join(repoDir, projectconfig.FileName)); !os.IsNotExist(err) {
			t.Fatal(".boss-project.json created after InvalidArgument refusals")
		}
	})

	t.Run("repo check without registered repo returns FailedPrecondition", func(t *testing.T) {
		repoDir := t.TempDir()
		unregisteredDir := t.TempDir()
		repo := &domain.Repo{ID: "repo-1", LocalPath: repoDir, OriginURL: "https://github.com/acme/demo.git"}
		srv, _ := newSetupDecisionTestServer(t, repo)

		cases := []struct {
			name string
			req  *pb.SetSetupCheckDecisionRequest
		}{
			{
				name: "neither repo_id nor workspace_path",
				req: &pb.SetSetupCheckDecisionRequest{
					CheckId: "repo-registered",
					Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
					Reason:  "not needed",
				},
			},
			{
				name: "unknown repo_id",
				req: &pb.SetSetupCheckDecisionRequest{
					CheckId: "repo-registered",
					Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
					Reason:  "not needed",
					RepoId:  "unknown-repo",
				},
			},
			{
				name: "unregistered workspace_path",
				req: &pb.SetSetupCheckDecisionRequest{
					CheckId:       "repo-registered",
					Action:        pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
					Reason:        "not needed",
					WorkspacePath: unregisteredDir,
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(tc.req))
				if connect.CodeOf(err) != connect.CodeFailedPrecondition {
					t.Fatalf("code = %v (err=%v), want FailedPrecondition", connect.CodeOf(err), err)
				}
			})
		}

		if _, err := os.Stat(filepath.Join(unregisteredDir, projectconfig.FileName)); !os.IsNotExist(err) {
			t.Fatal("created .boss-project.json in unregistered workspace")
		}
	})

	t.Run("missing origin URL refuses minimal file creation", func(t *testing.T) {
		repoDir := t.TempDir()
		repo := &domain.Repo{ID: "repo-1", LocalPath: repoDir, OriginURL: ""}
		srv, _ := newSetupDecisionTestServer(t, repo)

		_, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
			CheckId: "repo-registered",
			Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
			Reason:  "no origin",
			RepoId:  "repo-1",
		}))
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("code = %v (err=%v), want FailedPrecondition", connect.CodeOf(err), err)
		}
		if _, statErr := os.Stat(filepath.Join(repoDir, projectconfig.FileName)); !os.IsNotExist(statErr) {
			t.Fatal("created .boss-project.json despite missing origin URL")
		}
	})

	t.Run("project file with unknown keys, corrupt JSON, or validation failure stays byte-identical", func(t *testing.T) {
		cases := []struct {
			name         string
			content      string
			wantContains string
		}{
			{
				name: "unknown key warning",
				content: `{
  "version": 1,
  "project": "demo",
  "repo": { "originUrl": "https://github.com/acme/demo" },
  "futureKey": true
}
`,
				wantContains: "futureKey",
			},
			{
				name:         "corrupt JSON",
				content:      "{ not valid json\n",
				wantContains: "parse",
			},
			{
				name: "invalid project slug fails Validate",
				content: `{
  "version": 1,
  "project": "BAD SLUG!",
  "repo": { "originUrl": "https://github.com/acme/demo" }
}
`,
				wantContains: "project",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				repoDir := t.TempDir()
				repo := &domain.Repo{ID: "repo-1", LocalPath: repoDir, OriginURL: "https://github.com/acme/demo.git"}
				srv, _ := newSetupDecisionTestServer(t, repo)
				projectPath := filepath.Join(repoDir, projectconfig.FileName)

				if err := os.WriteFile(projectPath, []byte(tc.content), 0o644); err != nil {
					t.Fatalf("write fixture: %v", err)
				}
				_, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
					CheckId: "repo-registered",
					Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
					Reason:  "should be refused",
					RepoId:  "repo-1",
				}))
				if connect.CodeOf(err) != connect.CodeFailedPrecondition {
					t.Fatalf("code = %v (err=%v), want FailedPrecondition", connect.CodeOf(err), err)
				}
				if !strings.Contains(err.Error(), tc.wantContains) {
					t.Fatalf("error %q does not mention %q", err.Error(), tc.wantContains)
				}
				after, readErr := os.ReadFile(projectPath)
				if readErr != nil {
					t.Fatalf("read after refusal: %v", readErr)
				}
				if string(after) != tc.content {
					t.Fatalf("file was modified on refusal:\ngot:  %q\nwant: %q", string(after), tc.content)
				}
			})
		}
	})
}

func TestSetSetupCheckDecisionRoundTripsThroughListSetupChecks_BossInit_AC272402_AC272405(t *testing.T) {
	repoDir := t.TempDir()
	srv, _, _ := newSetupCheckTestServer(t, repoDir)
	srv.setupProbes.GHAuth = func(context.Context) *pb.RepairDoctorCheck {
		return &pb.RepairDoctorCheck{Name: "github auth", Ok: false, Detail: "not authenticated; run gh auth login"}
	}

	before, err := srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{WorkspacePath: repoDir}))
	if err != nil {
		t.Fatalf("ListSetupChecks before: %v", err)
	}
	if got := findProtoCheck(t, before.Msg.GetChecks(), "gh-auth").GetStatus(); got != pb.SetupCheckStatus_SETUP_CHECK_STATUS_MISSING {
		t.Fatalf("before gh-auth status = %v, want MISSING", got)
	}
	settingsPath, err := config.Path()
	if err != nil {
		t.Fatalf("config.Path: %v", err)
	}
	if _, statErr := os.Stat(settingsPath); !os.IsNotExist(statErr) {
		t.Fatal("ListSetupChecks created settings.json")
	}

	if _, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
		CheckId: "gh-auth",
		Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
		Reason:  "local git only",
	})); err != nil {
		t.Fatalf("SetSetupCheckDecision: %v", err)
	}

	after, err := srv.ListSetupChecks(t.Context(), connect.NewRequest(&pb.ListSetupChecksRequest{WorkspacePath: repoDir}))
	if err != nil {
		t.Fatalf("ListSetupChecks after: %v", err)
	}
	gh := findProtoCheck(t, after.Msg.GetChecks(), "gh-auth")
	if gh.GetStatus() != pb.SetupCheckStatus_SETUP_CHECK_STATUS_DECLINED {
		t.Fatalf("after gh-auth status = %v, want DECLINED", gh.GetStatus())
	}
	if gh.GetDecline().GetReason() != "local git only" || gh.GetDecline().GetScope() != pb.SetupCheckDecisionScope_SETUP_CHECK_DECISION_SCOPE_MACHINE {
		t.Fatalf("gh-auth decline = %+v, want (local git only, MACHINE)", gh.GetDecline())
	}
	if gh.GetFix().GetCommand() != "gh auth login" {
		t.Fatalf("gh-auth fix = %+v, want gh auth login preserved", gh.GetFix())
	}
}

func TestSetSetupCheckDecisionConcurrentWritesPreserveAllDecisions(t *testing.T) {
	t.Run("machine decisions", func(t *testing.T) {
		srv, settingsPath := newSetupDecisionTestServer(t, nil)
		checks := []string{
			"agent-runner",
			"agent-cli-on-path",
			"gh-auth",
			"node-on-daemon-path",
			"tmux-on-daemon-path",
			"skills-current",
		}

		start := make(chan struct{})
		errs := make(chan error, len(checks))
		var wg sync.WaitGroup
		for _, checkID := range checks {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				<-start
				resp, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
					CheckId: id,
					Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
					Reason:  "reason-" + id,
				}))
				if err != nil {
					errs <- fmt.Errorf("%s: %w", id, err)
					return
				}
				if !resp.Msg.GetIsChanged() {
					errs <- fmt.Errorf("%s: is_changed = false, want true", id)
				}
			}(checkID)
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}

		loaded, err := config.LoadFrom(settingsPath)
		if err != nil {
			t.Fatalf("LoadFrom: %v", err)
		}
		got := loaded.SetupDecisions.DeclinedMap()
		if len(got) != len(checks) {
			t.Fatalf("persisted %d machine decisions (%v), want %d", len(got), got, len(checks))
		}
		for _, id := range checks {
			if got[id] != "reason-"+id {
				t.Fatalf("decision[%q] = %q, want %q", id, got[id], "reason-"+id)
			}
		}
	})

	t.Run("repo decisions", func(t *testing.T) {
		repoDir := t.TempDir()
		repo := &domain.Repo{
			ID:        "repo-1",
			LocalPath: repoDir,
			OriginURL: "https://github.com/acme/widget-app.git",
		}
		srv, _ := newSetupDecisionTestServer(t, repo)
		checks := []string{
			"repo-registered",
			"dependabot",
			"sentry",
			"linear",
			"ci-checks",
			"branch-protection",
		}

		start := make(chan struct{})
		errs := make(chan error, len(checks))
		var wg sync.WaitGroup
		for _, checkID := range checks {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				<-start
				resp, err := srv.setRepoSetupDecision(
					t.Context(),
					"repo-1",
					"",
					id,
					pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
					"reason-"+id,
				)
				if err != nil {
					errs <- fmt.Errorf("%s: %w", id, err)
					return
				}
				if !resp.Msg.GetIsChanged() {
					errs <- fmt.Errorf("%s: is_changed = false, want true", id)
				}
			}(checkID)
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}

		setup, err := projectconfig.ReadSetup(repoDir)
		if err != nil {
			t.Fatalf("ReadSetup: %v", err)
		}
		got := setup.DeclinedMap()
		if len(got) != len(checks) {
			t.Fatalf("persisted %d repo decisions (%v), want %d", len(got), got, len(checks))
		}
		for _, id := range checks {
			if got[id] != "reason-"+id {
				t.Fatalf("decision[%q] = %q, want %q", id, got[id], "reason-"+id)
			}
		}
	})
}

func TestSetSetupCheckDecisionRefusesSymlinkedProjectConfig(t *testing.T) {
	t.Run("symlink to external project config", func(t *testing.T) {
		externalDir := t.TempDir()
		externalPath := filepath.Join(externalDir, projectconfig.FileName)
		externalContent := `{
  "version": 1,
  "project": "other-repo",
  "repo": {
    "originUrl": "https://github.com/acme/other-repo"
  }
}
`
		if err := os.WriteFile(externalPath, []byte(externalContent), 0o644); err != nil {
			t.Fatalf("write external config: %v", err)
		}

		repoDir := t.TempDir()
		projectPath := filepath.Join(repoDir, projectconfig.FileName)
		if err := os.Symlink(externalPath, projectPath); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		repo := &domain.Repo{
			ID:        "repo-untrusted",
			LocalPath: repoDir,
			OriginURL: "https://github.com/acme/untrusted-repo.git",
			IsTrusted: false,
		}
		srv, _ := newSetupDecisionTestServer(t, repo)

		_, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
			CheckId: "repo-registered",
			Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
			Reason:  "should be refused",
			RepoId:  "repo-untrusted",
		}))
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("code = %v (err=%v), want FailedPrecondition", connect.CodeOf(err), err)
		}
		if !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("err = %q, want symlink refusal", err.Error())
		}

		info, lstatErr := os.Lstat(projectPath)
		if lstatErr != nil {
			t.Fatalf("lstat projectPath: %v", lstatErr)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("projectPath was replaced with non-symlink mode %v", info.Mode())
		}
		target, readlinkErr := os.Readlink(projectPath)
		if readlinkErr != nil || target != externalPath {
			t.Fatalf("readlink = (%q, %v), want (%q, nil)", target, readlinkErr, externalPath)
		}
		afterExternal, readErr := os.ReadFile(externalPath)
		if readErr != nil {
			t.Fatalf("read external config: %v", readErr)
		}
		if string(afterExternal) != externalContent {
			t.Fatal("external project config was modified")
		}
	})

	t.Run("dangling symlink", func(t *testing.T) {
		externalDir := t.TempDir()
		danglingTarget := filepath.Join(externalDir, "missing.json")

		repoDir := t.TempDir()
		projectPath := filepath.Join(repoDir, projectconfig.FileName)
		if err := os.Symlink(danglingTarget, projectPath); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		repo := &domain.Repo{
			ID:        "repo-untrusted",
			LocalPath: repoDir,
			OriginURL: "https://github.com/acme/untrusted-repo.git",
			IsTrusted: false,
		}
		srv, _ := newSetupDecisionTestServer(t, repo)

		_, err := srv.SetSetupCheckDecision(t.Context(), connect.NewRequest(&pb.SetSetupCheckDecisionRequest{
			CheckId: "repo-registered",
			Action:  pb.SetupCheckDecisionAction_SETUP_CHECK_DECISION_ACTION_DECLINE,
			Reason:  "should be refused",
			RepoId:  "repo-untrusted",
		}))
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("code = %v (err=%v), want FailedPrecondition", connect.CodeOf(err), err)
		}
		info, lstatErr := os.Lstat(projectPath)
		if lstatErr != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("dangling symlink was modified: info=%v err=%v", info, lstatErr)
		}
		if _, statErr := os.Stat(danglingTarget); !os.IsNotExist(statErr) {
			t.Fatalf("dangling target was created: %v", statErr)
		}
	})
}
