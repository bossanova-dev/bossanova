package bossmcp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type repoFactoryFakeBackend struct {
	*fakeBackend
	getRepoFactory func(ctx context.Context, repoID string) (*pb.GetRepoFactoryResponse, error)
}

func (r *repoFactoryFakeBackend) GetRepoFactory(ctx context.Context, repoID string) (*pb.GetRepoFactoryResponse, error) {
	return r.getRepoFactory(ctx, repoID)
}

func TestGetRepoFactoryTool_McpServer_AC270901(t *testing.T) {
	t.Parallel()

	t.Run("registered read-only with ReadOnlyHint and present in ReadOnlyToolNames", func(t *testing.T) {
		if !slices.Contains(ReadOnlyToolNames(), "get_repo_factory") {
			t.Fatal("get_repo_factory missing from ReadOnlyToolNames()")
		}
		cs := newConnectedClient(t, &fakeBackend{}, Options{ReadOnly: true})
		res, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
		if err != nil {
			t.Fatalf("ListTools: %v", err)
		}
		var found *mcp.Tool
		for _, tool := range res.Tools {
			if tool.Name == "get_repo_factory" {
				found = tool
				break
			}
		}
		if found == nil {
			t.Fatal("get_repo_factory not registered under Options{ReadOnly: true}")
		}
		if found.Annotations == nil || !found.Annotations.ReadOnlyHint {
			t.Fatalf("get_repo_factory annotations = %+v, want ReadOnlyHint=true", found.Annotations)
		}
		for _, want := range []string{"update_cron_job", "update_repo"} {
			if !strings.Contains(found.Description, want) {
				t.Errorf("get_repo_factory description %q should name %q", found.Description, want)
			}
		}
	})

	t.Run("forwards repo_id, returns stages and secret-masked defaults with no raw secret", func(t *testing.T) {
		var gotRepoID string
		backend := &repoFactoryFakeBackend{
			fakeBackend: &fakeBackend{},
			getRepoFactory: func(_ context.Context, repoID string) (*pb.GetRepoFactoryResponse, error) {
				gotRepoID = repoID
				return &pb.GetRepoFactoryResponse{
					Stages: []*pb.RepoFactoryStage{
						{
							Stage:   "plan",
							JobName: "factory-plan",
							State:   pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_ENABLED,
							CronJobs: []*pb.CronJob{
								{Id: "cron-plan-1", Name: "factory-plan", IsEnabled: true},
							},
						},
						{
							Stage:             "build",
							JobName:           "factory-build",
							State:             pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_DISABLED,
							CronJobs:          []*pb.CronJob{{Id: "cron-build-1", Name: "factory-build"}},
							PreflightFailures: []string{"missing gate script"},
						},
						{
							Stage:   "verify",
							JobName: "factory-verify",
							State:   pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_ENABLED,
						},
						{
							Stage:   "retro",
							JobName: "factory-retro",
							State:   pb.RepoFactoryStageState_REPO_FACTORY_STAGE_STATE_MISSING,
						},
					},
					Settings: &pb.RepoSettings{
						Id:            repoID,
						DisplayName:   "acme/widgets",
						MergeStrategy: pb.MergeStrategy_MERGE_STRATEGY_SQUASH,
						CanAutoMerge:  true,
						CanAutoRepair: true,
						HasLinearKey:  true,
						HasSentryKey:  true,
						SentryOrg:     "acme",
					},
				}, nil
			},
		}

		cs := newConnectedClient(t, backend, Options{ReadOnly: true})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "get_repo_factory",
			Arguments: map[string]any{"repo_id": "repo-42"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected tool error: %s", textOf(t, res))
		}
		if gotRepoID != "repo-42" {
			t.Fatalf("repo_id forwarded = %q, want %q", gotRepoID, "repo-42")
		}

		gotText := textOf(t, res)
		for _, forbidden := range []string{"linear_api_key", "sentry_api_key", "lin_api_", "sntrys_"} {
			if strings.Contains(gotText, forbidden) {
				t.Errorf("serialized output must not contain secret field or value %q:\n%s", forbidden, gotText)
			}
		}

		var payload struct {
			Stages []struct {
				Stage             string   `json:"stage"`
				JobName           string   `json:"job_name"`
				State             string   `json:"state"`
				PreflightFailures []string `json:"preflight_failures"`
			} `json:"stages"`
			Settings struct {
				ID                     string `json:"id"`
				DisplayName            string `json:"display_name"`
				MergeStrategy          string `json:"merge_strategy"`
				CanAutoMerge           bool   `json:"can_auto_merge"`
				CanAutoMergeDependabot bool   `json:"can_auto_merge_dependabot"`
				CanAutoRepair          bool   `json:"can_auto_repair"`
				HasLinearKey           bool   `json:"has_linear_key"`
				HasSentryKey           bool   `json:"has_sentry_key"`
				SentryOrg              string `json:"sentry_org"`
				IsTrusted              bool   `json:"is_trusted"`
			} `json:"settings"`
		}
		if err := json.Unmarshal([]byte(gotText), &payload); err != nil {
			t.Fatalf("decode result: %v\n%s", err, gotText)
		}
		if len(payload.Stages) != 4 {
			t.Fatalf("stages len = %d, want 4", len(payload.Stages))
		}
		if payload.Stages[0].Stage != "plan" || payload.Stages[1].Stage != "build" ||
			payload.Stages[2].Stage != "verify" || payload.Stages[3].Stage != "retro" {
			t.Fatalf("unexpected stage order: %+v", payload.Stages)
		}
		wantStates := []string{
			"REPO_FACTORY_STAGE_STATE_ENABLED",
			"REPO_FACTORY_STAGE_STATE_DISABLED",
			"REPO_FACTORY_STAGE_STATE_ENABLED",
			"REPO_FACTORY_STAGE_STATE_MISSING",
		}
		for i, wantState := range wantStates {
			if payload.Stages[i].State != wantState {
				t.Errorf("stages[%d].state = %q, want %q", i, payload.Stages[i].State, wantState)
			}
		}
		if !slices.Equal(payload.Stages[1].PreflightFailures, []string{"missing gate script"}) {
			t.Fatalf("build preflight_failures = %v, want [missing gate script]", payload.Stages[1].PreflightFailures)
		}
		if payload.Settings.MergeStrategy != "MERGE_STRATEGY_SQUASH" {
			t.Fatalf("settings.merge_strategy = %q, want %q", payload.Settings.MergeStrategy, "MERGE_STRATEGY_SQUASH")
		}
		if payload.Settings.ID != "repo-42" || !payload.Settings.CanAutoMerge || !payload.Settings.CanAutoRepair ||
			!payload.Settings.HasLinearKey || !payload.Settings.HasSentryKey || payload.Settings.SentryOrg != "acme" {
			t.Fatalf("unexpected settings: %+v", payload.Settings)
		}

		// Verify false default booleans are explicitly emitted rather than omitted.
		var raw struct {
			Settings map[string]any `json:"settings"`
		}
		if err := json.Unmarshal([]byte(gotText), &raw); err != nil {
			t.Fatalf("decode raw settings: %v", err)
		}
		for _, falseKey := range []string{"can_auto_merge_dependabot", "is_trusted"} {
			v, exists := raw.Settings[falseKey]
			if !exists {
				t.Errorf("settings missing false boolean key %q:\n%s", falseKey, gotText)
			} else if b, ok := v.(bool); !ok || b {
				t.Errorf("settings[%q] = %#v, want false", falseKey, v)
			}
		}
	})

	t.Run("backend error returns IsError", func(t *testing.T) {
		backend := &repoFactoryFakeBackend{
			fakeBackend: &fakeBackend{},
			getRepoFactory: func(_ context.Context, _ string) (*pb.GetRepoFactoryResponse, error) {
				return nil, errors.New("repo not found")
			},
		}
		cs := newConnectedClient(t, backend, Options{ReadOnly: true})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "get_repo_factory",
			Arguments: map[string]any{"repo_id": "missing"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !res.IsError || !strings.Contains(textOf(t, res), "repo not found") {
			t.Fatalf("result = (isError=%v, text=%q), want error naming repo not found", res.IsError, textOf(t, res))
		}
	})

	t.Run("unsupported backend returns IsError", func(t *testing.T) {
		cs := newConnectedClient(t, &fakeBackend{}, Options{ReadOnly: true})
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      "get_repo_factory",
			Arguments: map[string]any{"repo_id": "repo-1"},
		})
		if err != nil {
			t.Fatalf("CallTool: %v", err)
		}
		if !res.IsError || !strings.Contains(textOf(t, res), errRepoFactoryUnsupported.Error()) {
			t.Fatalf("result = (isError=%v, text=%q), want unsupported error", res.IsError, textOf(t, res))
		}
	})
}

func TestGetRepoFactoryTracker_McpServer_AC274501(t *testing.T) {
	t.Parallel()

	t.Run("tool description documents tracker detection and how to change it", func(t *testing.T) {
		cs := newConnectedClient(t, &fakeBackend{}, Options{ReadOnly: true})
		res, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
		if err != nil {
			t.Fatalf("ListTools: %v", err)
		}
		var found *mcp.Tool
		for _, tool := range res.Tools {
			if tool.Name == "get_repo_factory" {
				found = tool
				break
			}
		}
		if found == nil {
			t.Fatal("get_repo_factory not registered")
		}
		for _, want := range []string{"tracker", "reason", "adapters.tracker", ".boss-skills.json", "boss init --tracker"} {
			if !strings.Contains(found.Description, want) {
				t.Errorf("get_repo_factory description %q should mention %q", found.Description, want)
			}
		}
	})

	t.Run("returns backend tracker fields for detected and error states", func(t *testing.T) {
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
					ErrorMessage: "node missing",
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				backend := &repoFactoryFakeBackend{
					fakeBackend: &fakeBackend{},
					getRepoFactory: func(_ context.Context, repoID string) (*pb.GetRepoFactoryResponse, error) {
						return &pb.GetRepoFactoryResponse{
							Settings: &pb.RepoSettings{Id: repoID, HasLinearKey: true},
							Tracker:  tc.tracker,
						}, nil
					},
				}

				cs := newConnectedClient(t, backend, Options{ReadOnly: true})
				res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
					Name:      "get_repo_factory",
					Arguments: map[string]any{"repo_id": "repo-99"},
				})
				if err != nil {
					t.Fatalf("CallTool: %v", err)
				}
				if res.IsError {
					t.Fatalf("unexpected tool error: %s", textOf(t, res))
				}

				gotText := textOf(t, res)
				var raw struct {
					Tracker map[string]any `json:"tracker"`
				}
				if err := json.Unmarshal([]byte(gotText), &raw); err != nil {
					t.Fatalf("decode result: %v\n%s", err, gotText)
				}
				for _, key := range []string{"tracker", "reason", "github_repository", "error_message"} {
					if _, exists := raw.Tracker[key]; !exists {
						t.Errorf("tracker JSON missing key %q:\n%s", key, gotText)
					}
				}
				if raw.Tracker["tracker"] != tc.tracker.GetTracker() ||
					raw.Tracker["reason"] != tc.tracker.GetReason() ||
					raw.Tracker["github_repository"] != tc.tracker.GetGithubRepository() ||
					raw.Tracker["error_message"] != tc.tracker.GetErrorMessage() {
					t.Errorf("tracker JSON = %#v, want %+v", raw.Tracker, tc.tracker)
				}
			})
		}
	})
}
