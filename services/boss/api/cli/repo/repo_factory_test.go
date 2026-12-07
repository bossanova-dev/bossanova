package repo

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/cloudrpc"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/projectconfig"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type repoFactoryClient struct {
	Client
	gotRepoID string
	resp      *pb.GetRepoFactoryResponse
	err       error
}

func (c *repoFactoryClient) GetRepoFactory(_ context.Context, repoID string) (*pb.GetRepoFactoryResponse, error) {
	c.gotRepoID = repoID
	return c.resp, c.err
}

func executeRepoCommand(t *testing.T, client Client, args ...string) (string, error) {
	t.Helper()
	g := New(func(*cobra.Command) (Client, error) { return client, nil }, Options{})
	cmd := g.RepoCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestRepoFactoryCommand_Repos_AC270901(t *testing.T) {
	t.Parallel()

	t.Run("renders stages in pipeline order, multi-job stage, defaults and change commands", func(t *testing.T) {
		t.Parallel()
		client := &repoFactoryClient{
			resp: &pb.GetRepoFactoryResponse{
				Stages: []*pb.RepoFactoryStage{
					{
						Stage:   "plan",
						JobName: "factory-plan",
						State:   pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_ENABLED,
						CronJobs: []*pb.CronJob{
							{
								Id:        "cron-plan-1",
								Name:      "factory-plan",
								Schedule:  "*/15 * * * *",
								AgentName: "claude",
								ManagedBy: projectconfig.DefaultsMarker,
								IsEnabled: true,
							},
						},
					},
					{
						Stage:   "build",
						JobName: "factory-build",
						State:   pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_DISABLED,
						CronJobs: []*pb.CronJob{
							{
								Id:        "cron-build-1",
								Name:      "factory-build",
								Schedule:  "*/15 * * * *",
								AgentName: "claude",
								ManagedBy: projectconfig.DefaultsMarker,
								IsEnabled: false,
							},
						},
						PreflightFailures: []string{"gate script missing", "claude not on PATH"},
					},
					{
						Stage:   "verify",
						JobName: "factory-verify",
						State:   pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_ENABLED,
						CronJobs: []*pb.CronJob{
							{
								Id:        "cron-verify-1",
								Name:      "factory-verify",
								Schedule:  "*/10 * * * *",
								AgentName: "claude",
								ManagedBy: projectconfig.DefaultsMarker,
								IsEnabled: true,
							},
							{
								Id:        "cron-verify-2",
								Name:      "local-verify",
								Schedule:  "*/30 * * * *",
								AgentName: "codex",
								IsEnabled: true,
							},
						},
					},
					{
						Stage:   "retro",
						JobName: "factory-retro",
						State:   pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_MISSING,
					},
				},
				Settings: &pb.RepoSettings{
					Id:                     "repo-1",
					MergeStrategy:          pb.MergeStrategy_MERGE_STRATEGY_SQUASH,
					CanAutoMerge:           false,
					CanAutoMergeDependabot: false,
					CanAutoRepair:          true,
					IsTrusted:              false,
				},
			},
		}

		out, err := executeRepoCommand(t, client, "factory", "repo-1")
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if client.gotRepoID != "repo-1" {
			t.Fatalf("repoID = %q, want repo-1", client.gotRepoID)
		}

		planIdx := strings.Index(out, "plan")
		buildIdx := strings.Index(out, "build")
		verifyIdx := strings.Index(out, "verify")
		retroIdx := strings.Index(out, "retro")
		if planIdx < 0 || buildIdx <= planIdx || verifyIdx <= buildIdx || retroIdx <= verifyIdx {
			t.Fatalf("stages not in pipeline order:\n%s", out)
		}

		for _, want := range []string{
			"Stages",
			"factory-plan", "cron-plan-1", "*/15 * * * *", "claude", projectconfig.DefaultsMarker,
			"factory-build", "cron-build-1", "gate preflight: gate script missing; claude not on PATH",
			"factory-verify", "cron-verify-1", "*/10 * * * *",
			"local-verify", "cron-verify-2", "*/30 * * * *", "codex",
			"retro", "not set up",
			"Defaults",
			"Strategy:               squash",
			"Mark ready on green:    false",
			"Auto-merge Dependabot:  false",
			"Automatic repair:       true",
			"Trusted:                false",
			"boss cron enable <cron-id>",
			"boss cron disable <cron-id>",
			"boss repo update repo-1",
			"boss init --cron <stage>",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("missing %q in output:\n%s", want, out)
			}
		}

		var verifyLines int
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "cron-verify-1") || strings.Contains(line, "cron-verify-2") {
				verifyLines++
			}
		}
		if verifyLines != 2 {
			t.Errorf("expected 2 separate lines for verify jobs, got %d:\n%s", verifyLines, out)
		}
	})

	t.Run("off checked stage with passing preflight says preflight passes now", func(t *testing.T) {
		t.Parallel()
		client := &repoFactoryClient{
			resp: &pb.GetRepoFactoryResponse{
				Stages: []*pb.RepoFactoryStage{
					{
						Stage:              "build",
						JobName:            "factory-build",
						State:              pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_DISABLED,
						IsPreflightChecked: true,
						CronJobs: []*pb.CronJob{
							{
								Id:        "cron-build-seeded",
								Name:      "factory-build",
								Schedule:  "*/15 * * * *",
								AgentName: "claude",
								ManagedBy: projectconfig.DefaultsMarker,
								IsEnabled: false,
							},
						},
					},
				},
				Settings: &pb.RepoSettings{Id: "repo-2"},
			},
		}

		out, err := executeRepoCommand(t, client, "factory", "repo-2")
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if !strings.Contains(out, "off (turned off; its gate preflight passes now)") {
			t.Fatalf("expected seeded passing-preflight message:\n%s", out)
		}
	})

	t.Run("off unchecked stage says turned off by hand even when job looks seeded", func(t *testing.T) {
		t.Parallel()
		buildStage, _ := projectconfig.DefaultFactoryStages().Lookup("build")
		cases := []struct {
			name        string
			managedBy   string
			gateCommand string
		}{
			{
				name:        "custom gate on defaults-marked job",
				managedBy:   projectconfig.DefaultsMarker,
				gateCommand: `node "/tmp/custom-missing.mjs"`,
			},
			{
				name:        "mismatched agent gate path without daemon preflight check",
				managedBy:   "",
				gateCommand: buildStage.GateCommand("node", "/Users/tester/.claude/skills", "/Users/tester"),
			},
			{
				name:        "custom relative gate",
				managedBy:   "",
				gateCommand: "node ./toolbox/cron-gates/boss-build.mjs",
			},
			{
				name:        "empty gate",
				managedBy:   "",
				gateCommand: "",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				client := &repoFactoryClient{
					resp: &pb.GetRepoFactoryResponse{
						Stages: []*pb.RepoFactoryStage{
							{
								Stage:              "build",
								JobName:            "factory-build",
								State:              pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_DISABLED,
								IsPreflightChecked: false,
								CronJobs: []*pb.CronJob{
									{
										Id:          "cron-build-1",
										Name:        "factory-build",
										Schedule:    "*/15 * * * *",
										AgentName:   "claude",
										ManagedBy:   tc.managedBy,
										GateCommand: tc.gateCommand,
										IsEnabled:   false,
									},
								},
							},
						},
						Settings: &pb.RepoSettings{Id: "repo-3"},
					},
				}

				out, err := executeRepoCommand(t, client, "factory", "repo-3")
				if err != nil {
					t.Fatalf("Execute() error = %v", err)
				}
				if !strings.Contains(out, "off (turned off by hand)") {
					t.Fatalf("expected turned-off-by-hand message:\n%s", out)
				}
			})
		}
	})

	t.Run("omits Trusted line for remote client", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		printRepoFactory(&buf, cloudrpc.NewRemote("https://bosso.invalid", "token", nil), "repo-4", &pb.GetRepoFactoryResponse{
			Settings: &pb.RepoSettings{Id: "repo-4", IsTrusted: true},
		})
		if strings.Contains(buf.String(), "Trusted:") {
			t.Fatalf("remote output should omit Trusted line:\n%s", buf.String())
		}
	})
}

func TestRepoFactoryJSONAndRemote_Repos_AC270902(t *testing.T) {
	t.Parallel()

	t.Run("json output round-trips via protojson and contains no secret values", func(t *testing.T) {
		t.Parallel()
		want := &pb.GetRepoFactoryResponse{
			Stages: []*pb.RepoFactoryStage{
				{
					Stage:   "plan",
					JobName: "factory-plan",
					State:   pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_ENABLED,
					CronJobs: []*pb.CronJob{
						{
							Id:        "cron-plan-1",
							RepoId:    "repo-1",
							Name:      "factory-plan",
							Schedule:  "*/15 * * * *",
							AgentName: "claude",
							ManagedBy: projectconfig.DefaultsMarker,
							IsEnabled: true,
						},
					},
				},
				{
					Stage:   "retro",
					JobName: "factory-retro",
					State:   pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_MISSING,
				},
			},
			Settings: &pb.RepoSettings{
				Id:                     "repo-1",
				DisplayName:            "demo",
				MergeStrategy:          pb.MergeStrategy_MERGE_STRATEGY_SQUASH,
				CanAutoMerge:           true,
				CanAutoMergeDependabot: false,
				CanAutoRepair:          true,
				HasLinearKey:           true,
				HasSentryKey:           true,
				IsTrusted:              true,
			},
		}
		client := &repoFactoryClient{resp: want}

		out, err := executeRepoCommand(t, client, "factory", "repo-1", "--json")
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}

		var got pb.GetRepoFactoryResponse
		if err := protojson.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("protojson.Unmarshal() error = %v\noutput:\n%s", err, out)
		}
		if !proto.Equal(&got, want) {
			t.Fatalf("round-tripped response mismatch:\ngot:  %v\nwant: %v", &got, want)
		}

		// Verify snake_case proto names and explicit false defaults match MCP get_repo_factory.
		var raw struct {
			Stages   []map[string]any `json:"stages"`
			Settings map[string]any   `json:"settings"`
		}
		if err := json.Unmarshal([]byte(out), &raw); err != nil {
			t.Fatalf("json.Unmarshal() error = %v\noutput:\n%s", err, out)
		}
		if len(raw.Stages) != 2 || raw.Stages[0]["job_name"] != "factory-plan" {
			t.Errorf("expected snake_case stage keys, got %#v", raw.Stages)
		}
		if v, exists := raw.Settings["can_auto_merge_dependabot"]; !exists || v != false {
			t.Errorf("settings[can_auto_merge_dependabot] = (%#v, exists=%v), want false", v, exists)
		}
		if raw.Settings["merge_strategy"] != "MERGE_STRATEGY_SQUASH" {
			t.Errorf("settings[merge_strategy] = %#v, want MERGE_STRATEGY_SQUASH", raw.Settings["merge_strategy"])
		}
		for _, forbidden := range []string{"linearApiKey", "sentryApiKey", "linear_api_key", "sentry_api_key"} {
			if strings.Contains(out, forbidden) {
				t.Errorf("JSON output unexpectedly contains secret key field %q:\n%s", forbidden, out)
			}
		}
	})

	t.Run("remote client exits non-zero and reports local-only restriction", func(t *testing.T) {
		t.Parallel()
		remote := cloudrpc.NewRemote("https://bosso.invalid", "token", nil)
		_, err := executeRepoCommand(t, remote, "factory", "repo-1")
		if err == nil {
			t.Fatal("expected error for remote client, got nil")
		}
		if connect.CodeOf(err) != connect.CodeUnimplemented {
			t.Fatalf("connect code = %v, want Unimplemented (err=%v)", connect.CodeOf(err), err)
		}
		if !strings.Contains(err.Error(), "only available on a local daemon") {
			t.Fatalf("error = %q, want local-only message", err.Error())
		}
	})
}

func TestMergeStrategyWord(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   pb.MergeStrategy
		want string
	}{
		{pb.MergeStrategy_MERGE_STRATEGY_MERGE, "merge"},
		{pb.MergeStrategy_MERGE_STRATEGY_REBASE, "rebase"},
		{pb.MergeStrategy_MERGE_STRATEGY_SQUASH, "squash"},
		{pb.MergeStrategy_MERGE_STRATEGY_UNSPECIFIED, "unset"},
	}
	for _, tc := range cases {
		if got := mergeStrategyWord(tc.in); got != tc.want {
			t.Errorf("mergeStrategyWord(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTrackerReasonText(t *testing.T) {
	t.Parallel()
	cases := []struct {
		reason     string
		githubRepo string
		want       string
	}{
		{"explicit", "", "set by adapters.tracker in .boss-skills.json"},
		{"declared-block", "", "the only trackerConfig block in .boss-skills.json"},
		{"multiple-blocks-default", "", "several trackerConfig blocks, so the default linear"},
		{"env-override", "", "the TRACKER environment value"},
		{"linear-api-key", "", "a Linear API key is configured for this repository"},
		{"linear-mcp", "", "a Linear MCP server is configured"},
		{"github-origin", "owner/name", "the origin is on GitHub: owner/name"},
		{"github-origin", "", "the origin is on GitHub"},
		{"default", "", "nothing else matched, so the default linear"},
		{"custom-future-reason", "", "custom-future-reason"},
	}
	for _, tc := range cases {
		if got := trackerReasonText(tc.reason, tc.githubRepo); got != tc.want {
			t.Errorf("trackerReasonText(%q, %q) = %q, want %q", tc.reason, tc.githubRepo, got, tc.want)
		}
	}
}

func TestRepoFactoryTracker_Repos_AC274501(t *testing.T) {
	t.Parallel()

	const wantChangeLine = "  Change: set adapters.tracker in .boss-skills.json, or run boss init --tracker linear|github in the checkout"

	t.Run("renders detected tracker between Stages and Defaults with reason phrase and change hint", func(t *testing.T) {
		t.Parallel()
		client := &repoFactoryClient{
			resp: &pb.GetRepoFactoryResponse{
				Stages: []*pb.RepoFactoryStage{
					{
						Stage:   "plan",
						JobName: "factory-plan",
						State:   pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_ENABLED,
					},
				},
				Settings: &pb.RepoSettings{Id: "repo-1"},
				Tracker: &pb.RepoFactoryTracker{
					Tracker:          "github",
					Reason:           "github-origin",
					GithubRepository: "acme/widgets",
				},
			},
		}

		out, err := executeRepoCommand(t, client, "factory", "repo-1")
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}

		stagesIdx := strings.Index(out, "Stages\n")
		trackerIdx := strings.Index(out, "Tracker\n")
		defaultsIdx := strings.Index(out, "Defaults\n")
		if stagesIdx < 0 || trackerIdx <= stagesIdx || defaultsIdx <= trackerIdx {
			t.Fatalf("expected Stages < Tracker < Defaults order, got:\n%s", out)
		}

		wantBlock := "Tracker\n  github  (the origin is on GitHub: acme/widgets)\n" + wantChangeLine + "\n"
		if !strings.Contains(out, wantBlock) {
			t.Errorf("missing expected Tracker block:\nwant:\n%s\ngot:\n%s", wantBlock, out)
		}
	})

	t.Run("renders tracker error_message with change hint and no tracker name", func(t *testing.T) {
		t.Parallel()
		client := &repoFactoryClient{
			resp: &pb.GetRepoFactoryResponse{
				Stages: []*pb.RepoFactoryStage{
					{
						Stage:   "plan",
						JobName: "factory-plan",
						State:   pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_MISSING,
					},
				},
				Settings: &pb.RepoSettings{Id: "repo-2"},
				Tracker: &pb.RepoFactoryTracker{
					ErrorMessage: "node not found on PATH",
				},
			},
		}

		out, err := executeRepoCommand(t, client, "factory", "repo-2")
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}

		wantBlock := "Tracker\n  unknown: node not found on PATH\n" + wantChangeLine + "\n"
		if !strings.Contains(out, wantBlock) {
			t.Errorf("missing expected Tracker error block:\nwant:\n%s\ngot:\n%s", wantBlock, out)
		}
		if !strings.Contains(out, "Stages\n") || !strings.Contains(out, "Defaults\n") {
			t.Errorf("expected Stages and Defaults alongside tracker error:\n%s", out)
		}
	})

	t.Run("renders unset tracker as not reported by this daemon", func(t *testing.T) {
		t.Parallel()
		client := &repoFactoryClient{
			resp: &pb.GetRepoFactoryResponse{
				Stages: []*pb.RepoFactoryStage{
					{
						Stage:   "plan",
						JobName: "factory-plan",
						State:   pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_MISSING,
					},
				},
				Settings: &pb.RepoSettings{Id: "repo-3"},
				Tracker:  nil,
			},
		}

		out, err := executeRepoCommand(t, client, "factory", "repo-3")
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}

		wantBlock := "Tracker\n  not reported by this daemon\n"
		if !strings.Contains(out, wantBlock) {
			t.Errorf("missing expected nil Tracker block:\nwant:\n%s\ngot:\n%s", wantBlock, out)
		}
		if strings.Contains(out, wantChangeLine) {
			t.Errorf("nil tracker should not print change line:\n%s", out)
		}
	})

	t.Run("json output carries tracker fields for detected and error states without any Linear key value", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name    string
			tracker *pb.RepoFactoryTracker
		}{
			{
				name: "detected github-origin",
				tracker: &pb.RepoFactoryTracker{
					Tracker:          "github",
					Reason:           "github-origin",
					GithubRepository: "acme/widgets",
				},
			},
			{
				name: "detection error",
				tracker: &pb.RepoFactoryTracker{
					ErrorMessage: "malformed .boss-skills.json",
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				want := &pb.GetRepoFactoryResponse{
					Settings: &pb.RepoSettings{
						Id:           "repo-json",
						HasLinearKey: true,
					},
					Tracker: tc.tracker,
				}
				client := &repoFactoryClient{resp: want}

				out, err := executeRepoCommand(t, client, "factory", "repo-json", "--json")
				if err != nil {
					t.Fatalf("Execute() error = %v", err)
				}

				var got pb.GetRepoFactoryResponse
				if err := protojson.Unmarshal([]byte(out), &got); err != nil {
					t.Fatalf("protojson.Unmarshal() error = %v\noutput:\n%s", err, out)
				}
				if !proto.Equal(&got, want) {
					t.Fatalf("round-tripped response mismatch:\ngot:  %v\nwant: %v", &got, want)
				}

				var raw struct {
					Tracker map[string]any `json:"tracker"`
				}
				if err := json.Unmarshal([]byte(out), &raw); err != nil {
					t.Fatalf("json.Unmarshal() error = %v\noutput:\n%s", err, out)
				}
				for _, key := range []string{"tracker", "reason", "github_repository", "error_message"} {
					if _, exists := raw.Tracker[key]; !exists {
						t.Errorf("tracker JSON missing key %q:\n%s", key, out)
					}
				}
				if raw.Tracker["tracker"] != tc.tracker.GetTracker() ||
					raw.Tracker["reason"] != tc.tracker.GetReason() ||
					raw.Tracker["github_repository"] != tc.tracker.GetGithubRepository() ||
					raw.Tracker["error_message"] != tc.tracker.GetErrorMessage() {
					t.Errorf("unexpected tracker JSON %#v, want %+v", raw.Tracker, tc.tracker)
				}
				for _, forbidden := range []string{"linearApiKey", "linear_api_key", "lin_api_"} {
					if strings.Contains(out, forbidden) {
						t.Errorf("JSON output unexpectedly contains %q:\n%s", forbidden, out)
					}
				}
			})
		}
	})
}
