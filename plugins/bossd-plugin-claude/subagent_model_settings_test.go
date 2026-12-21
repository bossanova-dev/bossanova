package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

const testSubagentModel = "glm-5.1"

func readLaunchSettings(t *testing.T, argv []string) (claudePolicySettings, string) {
	t.Helper()
	path := flagValue(argv, "--settings")
	if path == "" {
		t.Fatalf("missing --settings in argv %v", argv)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	var doc claudePolicySettings
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal settings %q: %v", data, err)
	}
	return doc, string(data)
}

func countFlag(argv []string, flag string) int {
	n := 0
	for _, a := range argv {
		if a == flag {
			n++
		}
	}
	return n
}

// TestSubagentModelSettings_Accounts_AC301506 pins that the subagent pool's
// model id reaches Claude as env.CLAUDE_CODE_SUBAGENT_MODEL inside the single
// --settings file (a repo's project settings env beats process env, and several
// --settings files do not merge env), never as the *_FORCE variant and never
// beside a credential.
func TestSubagentModelSettings_Accounts_AC301506(t *testing.T) {
	policy := func(worktree string) *bossanovav1.UnattendedPermissionPolicy {
		return &bossanovav1.UnattendedPermissionPolicy{
			WorktreePath:           worktree,
			AllowedCommandPrefixes: []string{"git"},
			IsNetworkAllowed:       true,
		}
	}
	build := func(t *testing.T, bypass bool, req *bossanovav1.BuildInteractiveCommandRequest) []string {
		t.Helper()
		opts := []RunnerOption{WithCommandFactory(fakeClaude(t, "true"))}
		if bypass {
			opts = append(opts, WithDangerouslySkipPermissions(true))
		}
		srv := newServer(nil, zerolog.Nop(), opts...)
		req.SessionId = "sid-subagent"
		req.LogPath = filepath.Join(t.TempDir(), "claude.log")
		req.ProjectTrust = bossanovav1.ProjectTrustDecision_PROJECT_TRUST_DECISION_GRANT
		resp, err := srv.BuildInteractiveCommand(context.Background(), req)
		if err != nil {
			t.Fatalf("BuildInteractiveCommand: %v", err)
		}
		return resp.GetArgv()
	}

	t.Run("model_only_writes_env_without_permission_mode", func(t *testing.T) {
		wt := t.TempDir()
		argv := build(t, false, &bossanovav1.BuildInteractiveCommandRequest{WorktreePath: wt, SubagentModel: testSubagentModel})
		doc, raw := readLaunchSettings(t, argv)
		if got := doc.Env[subagentModelEnvVar]; got != testSubagentModel {
			t.Fatalf("env = %v, want %s=%s", doc.Env, subagentModelEnvVar, testSubagentModel)
		}
		if len(doc.Permissions.Allow) != 0 || strings.Contains(raw, "permissions") {
			t.Fatalf("model-only settings must carry no permission rules: %s", raw)
		}
		if slices.Contains(argv, "--permission-mode") {
			t.Fatalf("--permission-mode must accompany permission rules only: %v", argv)
		}
		if strings.Contains(raw, "FORCE") || strings.Contains(strings.ToLower(raw), "api_key") {
			t.Fatalf("settings must hold neither the FORCE variable nor a key: %s", raw)
		}
	})

	t.Run("policy_and_model_share_one_settings_file", func(t *testing.T) {
		wt := t.TempDir()
		argv := build(t, false, &bossanovav1.BuildInteractiveCommandRequest{
			WorktreePath: wt, SubagentModel: testSubagentModel, UnattendedPermissionPolicy: policy(wt),
		})
		if n := countFlag(argv, "--settings"); n != 1 {
			t.Fatalf("--settings count = %d, want 1 (env does not merge across files): %v", n, argv)
		}
		doc, _ := readLaunchSettings(t, argv)
		if doc.Env[subagentModelEnvVar] != testSubagentModel || !slices.Contains(doc.Permissions.Allow, "Bash(git:*)") {
			t.Fatalf("merged settings = %+v", doc)
		}
		if flagValue(argv, "--permission-mode") != "acceptEdits" {
			t.Fatalf("permission mode missing: %v", argv)
		}
	})

	t.Run("bypass_still_gets_model_but_no_rules", func(t *testing.T) {
		wt := t.TempDir()
		argv := build(t, true, &bossanovav1.BuildInteractiveCommandRequest{
			WorktreePath: wt, SubagentModel: testSubagentModel, UnattendedPermissionPolicy: policy(wt),
		})
		if !slices.Contains(argv, "--dangerously-skip-permissions") {
			t.Fatalf("bypass flag missing: %v", argv)
		}
		doc, _ := readLaunchSettings(t, argv)
		if doc.Env[subagentModelEnvVar] != testSubagentModel || len(doc.Permissions.Allow) != 0 {
			t.Fatalf("bypass settings = %+v", doc)
		}
		if slices.Contains(argv, "--permission-mode") {
			t.Fatalf("bypass launch must not set a permission mode: %v", argv)
		}
	})

	t.Run("no_model_no_policy_writes_nothing", func(t *testing.T) {
		argv := build(t, false, &bossanovav1.BuildInteractiveCommandRequest{WorktreePath: t.TempDir()})
		if slices.Contains(argv, "--settings") {
			t.Fatalf("a launch without subagent pool or policy must not pass --settings: %v", argv)
		}
	})

	t.Run("headless_writes_env_and_cleans_up_on_exit", func(t *testing.T) {
		worktree := t.TempDir()
		logPath := filepath.Join(t.TempDir(), "claude.log")
		var launchArgs []string
		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe: %v", err)
		}
		t.Cleanup(func() { _ = pw.Close(); _ = pr.Close() })
		factory := func(ctx context.Context, _ string, args ...string) *exec.Cmd {
			if slices.Contains(args, "--help") {
				return exec.CommandContext(ctx, "/bin/sh", "-c", "printf '%s' '--strict-mcp-config --setting-sources'")
			}
			launchArgs = slices.Clone(args)
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "cat >/dev/null; exec cat <&3")
			cmd.ExtraFiles = []*os.File{pr}
			return cmd
		}
		srv := newServer(nil, zerolog.Nop(), WithCommandFactory(factory))
		resp, err := srv.StartAgentRun(context.Background(), &bossanovav1.StartAgentRunRequest{
			WorkDir: worktree, Plan: "plan", SessionId: "sid-headless-sub", LogPath: logPath,
			ShouldTrustProjectConfig: true, SubagentModel: testSubagentModel,
		})
		if err != nil {
			t.Fatalf("StartAgentRun: %v", err)
		}
		ch, err := srv.runner.Subscribe(context.Background(), resp.GetSessionId())
		if err != nil {
			t.Fatalf("Subscribe: %v", err)
		}
		t.Cleanup(func() { _ = srv.runner.Stop(resp.GetSessionId()) })
		doc, _ := readLaunchSettings(t, launchArgs)
		if doc.Env[subagentModelEnvVar] != testSubagentModel {
			t.Fatalf("headless env = %v", doc.Env)
		}
		path := flagValue(launchArgs, "--settings")
		_ = pw.Close()
		for range ch {
		}
		if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("headless settings %q survived exit: %v", path, statErr)
		}
	})
}
