package tui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/recurser/boss/api/tui/repos"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/adapter/linearadmin"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type fakeGlueLinearAdmin struct {
	viewer       linearadmin.Viewer
	viewerErr    error
	teams        []linearadmin.Team
	teamsMore    bool
	teamsErr     error
	foundLabels  []linearadmin.Label
	findErr      error
	createFn     func(teamID, name string) (linearadmin.Label, error)
	findTeamID   string
	findNames    []string
	createCalls  []string
	createTeamID string
}

func (f *fakeGlueLinearAdmin) Viewer(context.Context) (linearadmin.Viewer, error) {
	return f.viewer, f.viewerErr
}

func (f *fakeGlueLinearAdmin) ListTeams(context.Context) ([]linearadmin.Team, bool, error) {
	return f.teams, f.teamsMore, f.teamsErr
}

func (f *fakeGlueLinearAdmin) ListStates(context.Context, string) ([]linearadmin.State, error) {
	return nil, nil
}

func (f *fakeGlueLinearAdmin) FindLabels(_ context.Context, teamID string, names []string) ([]linearadmin.Label, error) {
	f.findTeamID = teamID
	f.findNames = append([]string(nil), names...)
	return f.foundLabels, f.findErr
}

func (f *fakeGlueLinearAdmin) CreateLabel(_ context.Context, teamID, name string) (linearadmin.Label, error) {
	f.createTeamID = teamID
	f.createCalls = append(f.createCalls, name)
	if f.createFn != nil {
		return f.createFn(teamID, name)
	}
	return linearadmin.Label{ID: "lbl-" + name, Name: name, TeamID: teamID}, nil
}

func writeTestSkillsConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".boss-skills.json"), []byte(body), 0o644); err != nil {
		t.Fatalf("write .boss-skills.json: %v", err)
	}
	return dir
}

func mapGetenv(env map[string]string) func(string) string {
	return func(k string) string { return env[k] }
}

func TestRepoLinearLabels_Target(t *testing.T) {
	t.Parallel()

	linearExplicitDir := writeTestSkillsConfig(t, `{"adapters":{"tracker":"linear"},"trackerConfig":{"linear":{"team":"Platform"}}}`)
	linearOmittedDir := writeTestSkillsConfig(t, `{"trackerConfig":{"linear":{"team":"Platform"}}}`)
	teamlessDir := writeTestSkillsConfig(t, `{}`)
	githubDir := writeTestSkillsConfig(t, `{"adapters":{"tracker":"github"},"trackerConfig":{"github":{"repository":"o/r"}}}`)
	malformedDir := writeTestSkillsConfig(t, `{not json`)
	nullDir := writeTestSkillsConfig(t, `null`)
	missingDir := t.TempDir()

	tests := []struct {
		name string
		repo *pb.Repo
		env  map[string]string
		want bool
	}{
		{
			name: "explicit linear tracker with stored key",
			repo: &pb.Repo{LocalPath: linearExplicitDir, LinearApiKey: "lin_stored", IsTrusted: true},
			want: true,
		},
		{
			name: "omitted adapters.tracker with env key",
			repo: &pb.Repo{LocalPath: linearOmittedDir, IsTrusted: true},
			env:  map[string]string{"LINEAR_API_KEY": "lin_env"},
			want: true,
		},
		{
			name: "teamless linear tracker with key",
			repo: &pb.Repo{LocalPath: teamlessDir, LinearApiKey: "lin_stored", IsTrusted: true},
			want: true,
		},
		{
			name: "untrusted repo with stored and env keys returns false",
			repo: &pb.Repo{LocalPath: linearExplicitDir, LinearApiKey: "lin_stored", IsTrusted: false},
			env:  map[string]string{"LINEAR_API_KEY": "lin_env"},
			want: false,
		},
		{
			name: "untrusted repo with omitted tracker and env key returns false",
			repo: &pb.Repo{LocalPath: linearOmittedDir},
			env:  map[string]string{"LINEAR_API_KEY": "lin_env"},
			want: false,
		},
		{
			name: "github tracker returns false",
			repo: &pb.Repo{LocalPath: githubDir, LinearApiKey: "lin_stored", IsTrusted: true},
			env:  map[string]string{"LINEAR_API_KEY": "lin_env"},
			want: false,
		},
		{
			name: "missing skills config returns false",
			repo: &pb.Repo{LocalPath: missingDir, LinearApiKey: "lin_stored", IsTrusted: true},
			want: false,
		},
		{
			name: "malformed json returns false",
			repo: &pb.Repo{LocalPath: malformedDir, LinearApiKey: "lin_stored", IsTrusted: true},
			want: false,
		},
		{
			name: "null json returns false",
			repo: &pb.Repo{LocalPath: nullDir, LinearApiKey: "lin_stored", IsTrusted: true},
			want: false,
		},
		{
			name: "missing key returns false",
			repo: &pb.Repo{LocalPath: linearExplicitDir, IsTrusted: true},
			want: false,
		},
		{
			name: "blank key returns false",
			repo: &pb.Repo{LocalPath: linearExplicitDir, LinearApiKey: "   ", IsTrusted: true},
			env:  map[string]string{"LINEAR_API_KEY": " \t "},
			want: false,
		},
		{
			name: "nil repo returns false",
			repo: nil,
			env:  map[string]string{"LINEAR_API_KEY": "lin_env"},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			glue := newRepoLinearLabels(mapGetenv(tt.env))
			if got := glue.LinearLabelTarget(tt.repo); got != tt.want {
				t.Fatalf("LinearLabelTarget() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRepoLinearLabels_CheckConfiguredTeamAndOverrides(t *testing.T) {
	t.Parallel()

	t.Run("explicit linear tracker with role overrides ignores non-pipeline labels", func(t *testing.T) {
		t.Parallel()
		dir := writeTestSkillsConfig(t, `{
			"adapters": {"tracker": "linear"},
			"trackerConfig": {
				"linear": {
					"team": "Platform",
					"labels": {
						"agentBuild": "ship-it",
						"epic": "initiative",
						"bug": "defect"
					}
				}
			}
		}`)
		fake := &fakeGlueLinearAdmin{
			viewer: linearadmin.Viewer{Organization: "Acme Corp"},
			teams: []linearadmin.Team{
				{ID: "t-1", Name: "Core", Key: "COR"},
				{ID: "t-2", Name: "Platform", Key: "PLT"},
			},
			foundLabels: []linearadmin.Label{
				{ID: "l-1", Name: "SHIP-IT", TeamID: "t-2"},
				{ID: "l-2", Name: "needs-human"},
			},
		}
		glue := newRepoLinearLabels(nil)
		glue.newAdmin = func(string, string) linearadmin.Admin { return fake }

		gap, err := glue.CheckLinearLabels(context.Background(), &pb.Repo{
			LocalPath:    dir,
			LinearApiKey: "lin_stored",
			IsTrusted:    true,
		})
		if err != nil {
			t.Fatalf("CheckLinearLabels() error = %v", err)
		}

		wantQueried := []string{"ship-it", "needs-human", "agent-plan", "agent-question", "initiative"}
		if !reflect.DeepEqual(fake.findNames, wantQueried) {
			t.Fatalf("FindLabels names = %v, want %v", fake.findNames, wantQueried)
		}
		if fake.findTeamID != "t-2" {
			t.Fatalf("FindLabels teamID = %q, want t-2", fake.findTeamID)
		}
		wantGap := repos.LinearLabelGap{
			Workspace: "Acme Corp",
			Team:      "Platform (PLT)",
			TeamID:    "t-2",
			Missing:   []string{"agent-plan", "agent-question", "initiative"},
		}
		if !reflect.DeepEqual(gap, wantGap) {
			t.Fatalf("gap = %#v, want %#v", gap, wantGap)
		}
	})

	t.Run("omitted adapters.tracker with teamKey and empty key formats name alone", func(t *testing.T) {
		t.Parallel()
		dir := writeTestSkillsConfig(t, `{"trackerConfig":{"linear":{"teamKey":"ops"}}}`)
		fake := &fakeGlueLinearAdmin{
			viewer: linearadmin.Viewer{Organization: "Acme"},
			teams: []linearadmin.Team{
				{ID: "t-ops", Name: "Operations", Key: "OPS"},
			},
			foundLabels: []linearadmin.Label{
				{Name: "agent-build"},
				{Name: "needs-human"},
				{Name: "agent-plan"},
				{Name: "agent-question"},
				{Name: "epic"},
			},
		}
		glue := newRepoLinearLabels(mapGetenv(map[string]string{"LINEAR_API_KEY": "lin_env"}))
		glue.newAdmin = func(string, string) linearadmin.Admin { return fake }

		gap, err := glue.CheckLinearLabels(context.Background(), &pb.Repo{LocalPath: dir, IsTrusted: true})
		if err != nil {
			t.Fatalf("CheckLinearLabels() error = %v", err)
		}
		if gap.Team != "Operations (OPS)" || gap.TeamID != "t-ops" || len(gap.Missing) != 0 {
			t.Fatalf("gap = %#v, want Operations (OPS) with no missing labels", gap)
		}
	})
}

func TestRepoLinearLabels_CheckTeamlessAndErrors(t *testing.T) {
	t.Parallel()

	teamlessDir := writeTestSkillsConfig(t, `{"adapters":{"tracker":"linear"}}`)

	t.Run("single visible team resolves and omits parens when key is empty", func(t *testing.T) {
		t.Parallel()
		fake := &fakeGlueLinearAdmin{
			viewer: linearadmin.Viewer{Organization: "Solo Org"},
			teams:  []linearadmin.Team{{ID: "t-solo", Name: "Solo Team"}},
		}
		glue := newRepoLinearLabels(nil)
		glue.newAdmin = func(string, string) linearadmin.Admin { return fake }

		gap, err := glue.CheckLinearLabels(context.Background(), &pb.Repo{
			LocalPath:    teamlessDir,
			LinearApiKey: "lin_key",
			IsTrusted:    true,
		})
		if err != nil {
			t.Fatalf("CheckLinearLabels() error = %v", err)
		}
		if gap.Workspace != "Solo Org" || gap.Team != "Solo Team" || gap.TeamID != "t-solo" {
			t.Fatalf("gap = %#v", gap)
		}
		if len(gap.Missing) != len(linearadmin.PipelineLabelRoles) {
			t.Fatalf("missing count = %d, want %d", len(gap.Missing), len(linearadmin.PipelineLabelRoles))
		}
	})

	errCases := []struct {
		name      string
		fake      *fakeGlueLinearAdmin
		wantClass string
	}{
		{
			name:      "zero visible teams",
			fake:      &fakeGlueLinearAdmin{teams: nil},
			wantClass: "team not found",
		},
		{
			name: "multiple visible teams",
			fake: &fakeGlueLinearAdmin{teams: []linearadmin.Team{
				{ID: "t-1", Name: "Alpha", Key: "ALP"},
				{ID: "t-2", Name: "Beta", Key: "BET"},
			}},
			wantClass: "team not found",
		},
		{
			name:      "truncated team listing",
			fake:      &fakeGlueLinearAdmin{teams: []linearadmin.Team{{ID: "t-1", Name: "Alpha", Key: "ALP"}}, teamsMore: true},
			wantClass: "truncated",
		},
		{
			name:      "viewer error propagates class",
			fake:      &fakeGlueLinearAdmin{viewerErr: linearadmin.NewAPIError("read Linear viewer", "unauthorized")},
			wantClass: "unauthorized",
		},
		{
			name:      "list teams error propagates class",
			fake:      &fakeGlueLinearAdmin{teamsErr: linearadmin.NewAPIError("list Linear teams", "HTTP status 503")},
			wantClass: "HTTP status 503",
		},
		{
			name: "find labels error propagates class",
			fake: &fakeGlueLinearAdmin{
				teams:   []linearadmin.Team{{ID: "t-1", Name: "Alpha", Key: "ALP"}},
				findErr: linearadmin.NewAPIError("find Linear labels", "truncated"),
			},
			wantClass: "truncated",
		},
	}

	for _, tt := range errCases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			glue := newRepoLinearLabels(nil)
			glue.newAdmin = func(string, string) linearadmin.Admin { return tt.fake }

			_, err := glue.CheckLinearLabels(context.Background(), &pb.Repo{
				LocalPath:    teamlessDir,
				LinearApiKey: "lin_secret_value",
				IsTrusted:    true,
			})
			var apiErr *linearadmin.APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("error = %T (%v), want *linearadmin.APIError", err, err)
			}
			if apiErr.Class() != tt.wantClass {
				t.Fatalf("error class = %q, want %q", apiErr.Class(), tt.wantClass)
			}
			if strings.Contains(err.Error(), "lin_secret_value") {
				t.Fatalf("error leaked API key: %q", err.Error())
			}
		})
	}
}

func TestRepoLinearLabels_SeveralTeamsAreNotGuessed(t *testing.T) {
	t.Parallel()
	dir := writeTestSkillsConfig(t, `{"trackerConfig":{"linear":{"teams":[{"team":"Issues","teamKey":"ISS","apiKeyEnv":"ISSUES_LINEAR_API_KEY"}]}}}`)
	glue := newRepoLinearLabels(nil)
	glue.newAdmin = func(string, string) linearadmin.Admin {
		t.Error("a workspace was opened")
		return nil
	}
	_, err := glue.CheckLinearLabels(t.Context(), &pb.Repo{LocalPath: dir, LinearApiKey: "lin_key", IsTrusted: true})
	if linearadmin.ErrorClass(err, "") != repos.SeveralLinearTeamsClass {
		t.Fatalf("CheckLinearLabels() error = %v, want the several-teams class", err)
	}
}

func TestRepoLinearLabels_KeyPrecedenceAndNoLeak(t *testing.T) {
	t.Parallel()

	dir := writeTestSkillsConfig(t, `{"adapters":{"tracker":"linear"}}`)

	t.Run("stored key wins over LINEAR_API_KEY", func(t *testing.T) {
		t.Parallel()
		var gotKey string
		glue := newRepoLinearLabels(mapGetenv(map[string]string{"LINEAR_API_KEY": "lin_from_env"}))
		glue.newAdmin = func(key, _ string) linearadmin.Admin {
			gotKey = key
			return &fakeGlueLinearAdmin{
				viewer: linearadmin.Viewer{Organization: "Org"},
				teams:  []linearadmin.Team{{ID: "t-1", Name: "Team", Key: "TM"}},
			}
		}

		if _, err := glue.CheckLinearLabels(context.Background(), &pb.Repo{
			LocalPath:    dir,
			LinearApiKey: "  lin_from_repo  ",
			IsTrusted:    true,
		}); err != nil {
			t.Fatalf("CheckLinearLabels() error = %v", err)
		}
		if gotKey != "lin_from_repo" {
			t.Fatalf("used key = %q, want lin_from_repo", gotKey)
		}
	})

	t.Run("LINEAR_API_KEY used when stored key is empty", func(t *testing.T) {
		t.Parallel()
		var gotKey string
		glue := newRepoLinearLabels(mapGetenv(map[string]string{"LINEAR_API_KEY": "  lin_from_env  "}))
		glue.newAdmin = func(key, _ string) linearadmin.Admin {
			gotKey = key
			return &fakeGlueLinearAdmin{
				viewer: linearadmin.Viewer{Organization: "Org"},
				teams:  []linearadmin.Team{{ID: "t-1", Name: "Team", Key: "TM"}},
			}
		}

		if _, err := glue.CheckLinearLabels(context.Background(), &pb.Repo{LocalPath: dir, IsTrusted: true}); err != nil {
			t.Fatalf("CheckLinearLabels() error = %v", err)
		}
		if gotKey != "lin_from_env" {
			t.Fatalf("used key = %q, want lin_from_env", gotKey)
		}
	})

	t.Run("unauthorized HTTP error never leaks key", func(t *testing.T) {
		t.Parallel()
		const secret = "lin_api_super_secret_token_98765"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"errors":[{"message":"rejected key ` + secret + `","extensions":{"code":"AUTHENTICATION_ERROR"}}]}`))
		}))
		t.Cleanup(srv.Close)

		glue := newRepoLinearLabels(nil)
		glue.newAdmin = func(key, _ string) linearadmin.Admin {
			return linearadmin.NewWithEndpoint(srv.URL, key, srv.Client())
		}

		_, err := glue.CheckLinearLabels(context.Background(), &pb.Repo{
			LocalPath:    dir,
			LinearApiKey: secret,
			IsTrusted:    true,
		})
		if err == nil {
			t.Fatal("CheckLinearLabels() error = nil, want unauthorized error")
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked secret: %q", err.Error())
		}
		if got := linearadmin.ErrorClass(err, ""); got != "unauthorized" {
			t.Fatalf("error class = %q, want unauthorized", got)
		}
	})

	t.Run("default newAdmin yields untyped nil for blank key", func(t *testing.T) {
		t.Parallel()
		glue := newRepoLinearLabels(nil)
		if got := glue.newAdmin("   ", ""); got != nil {
			t.Fatalf("newAdmin(blank) = %#v, want nil", got)
		}
		_, err := glue.CheckLinearLabels(context.Background(), &pb.Repo{LocalPath: dir, IsTrusted: true})
		if got := linearadmin.ErrorClass(err, ""); got != "missing Linear API key" {
			t.Fatalf("error class = %q, want missing Linear API key", got)
		}
	})
}

func TestRepoLinearLabels_CreateMapsOutcomesInOrder(t *testing.T) {
	t.Parallel()

	t.Run("maps created and failed outcomes preserving order", func(t *testing.T) {
		t.Parallel()
		fake := &fakeGlueLinearAdmin{
			createFn: func(teamID, name string) (linearadmin.Label, error) {
				if name == "needs-human" {
					return linearadmin.Label{}, linearadmin.NewAPIError("create Linear label", "forbidden")
				}
				return linearadmin.Label{ID: "id-" + name, Name: name, TeamID: teamID}, nil
			},
		}
		glue := newRepoLinearLabels(nil)
		glue.newAdmin = func(string, string) linearadmin.Admin { return fake }

		gap := repos.LinearLabelGap{
			TeamID:  "team-42",
			Missing: []string{"agent-build", "needs-human", "epic"},
		}
		res := glue.CreateLinearLabels(context.Background(), &pb.Repo{LinearApiKey: "lin_key", IsTrusted: true}, gap)

		if fake.createTeamID != "team-42" {
			t.Fatalf("createTeamID = %q, want team-42", fake.createTeamID)
		}
		if !reflect.DeepEqual(fake.createCalls, gap.Missing) {
			t.Fatalf("createCalls = %v, want %v", fake.createCalls, gap.Missing)
		}
		want := repos.LinearLabelResult{
			Created: []string{"agent-build", "epic"},
			Failed:  []repos.LinearLabelFailure{{Name: "needs-human", Class: "forbidden"}},
		}
		if !reflect.DeepEqual(res, want) {
			t.Fatalf("result = %#v, want %#v", res, want)
		}
	})

	t.Run("missing key marks all missing labels failed", func(t *testing.T) {
		t.Parallel()
		glue := newRepoLinearLabels(nil)
		gap := repos.LinearLabelGap{
			TeamID:  "team-42",
			Missing: []string{"agent-build", "epic"},
		}
		res := glue.CreateLinearLabels(context.Background(), &pb.Repo{IsTrusted: true}, gap)
		want := repos.LinearLabelResult{
			Failed: []repos.LinearLabelFailure{
				{Name: "agent-build", Class: "missing Linear API key"},
				{Name: "epic", Class: "missing Linear API key"},
			},
		}
		if !reflect.DeepEqual(res, want) {
			t.Fatalf("result = %#v, want %#v", res, want)
		}
	})
}

func TestRepoLinearLabels_UntrustedRefused(t *testing.T) {
	t.Parallel()

	dir := writeTestSkillsConfig(t, `{"adapters":{"tracker":"linear"},"trackerConfig":{"linear":{"team":"Platform"}}}`)
	untrusted := &pb.Repo{LocalPath: dir, LinearApiKey: "lin_stored", IsTrusted: false}

	t.Run("CheckLinearLabels refuses untrusted repo without calling Linear", func(t *testing.T) {
		t.Parallel()
		called := false
		glue := newRepoLinearLabels(mapGetenv(map[string]string{"LINEAR_API_KEY": "lin_env"}))
		glue.newAdmin = func(string, string) linearadmin.Admin {
			called = true
			return &fakeGlueLinearAdmin{}
		}

		_, err := glue.CheckLinearLabels(context.Background(), untrusted)
		if called {
			t.Fatal("newAdmin was called for an untrusted repo")
		}
		if got := linearadmin.ErrorClass(err, ""); got != "repository is not trusted" {
			t.Fatalf("error class = %q, want repository is not trusted", got)
		}
	})

	t.Run("CreateLinearLabels refuses untrusted repo without calling Linear", func(t *testing.T) {
		t.Parallel()
		called := false
		glue := newRepoLinearLabels(mapGetenv(map[string]string{"LINEAR_API_KEY": "lin_env"}))
		glue.newAdmin = func(string, string) linearadmin.Admin {
			called = true
			return &fakeGlueLinearAdmin{}
		}

		gap := repos.LinearLabelGap{TeamID: "team-1", Missing: []string{"agent-build", "epic"}}
		res := glue.CreateLinearLabels(context.Background(), untrusted, gap)
		if called {
			t.Fatal("newAdmin was called for an untrusted repo")
		}
		want := repos.LinearLabelResult{
			Failed: []repos.LinearLabelFailure{
				{Name: "agent-build", Class: "repository is not trusted"},
				{Name: "epic", Class: "repository is not trusted"},
			},
		}
		if !reflect.DeepEqual(res, want) {
			t.Fatalf("result = %#v, want %#v", res, want)
		}
	})
}

func TestRepoLinearLabels_ConfigFileSafety(t *testing.T) {
	t.Parallel()

	const validBody = `{"adapters":{"tracker":"linear"},"trackerConfig":{"linear":{"team":"Platform"}}}`

	t.Run("symlink outside checkout is refused", func(t *testing.T) {
		t.Parallel()
		outside := filepath.Join(t.TempDir(), "external.json")
		if err := os.WriteFile(outside, []byte(validBody), 0o644); err != nil {
			t.Fatalf("write outside file: %v", err)
		}
		repoDir := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(repoDir, repoSkillsConfigFilename)); err != nil {
			t.Fatalf("create symlink: %v", err)
		}

		glue := newRepoLinearLabels(nil)
		repo := &pb.Repo{LocalPath: repoDir, LinearApiKey: "lin_key", IsTrusted: true}
		if glue.LinearLabelTarget(repo) {
			t.Fatal("LinearLabelTarget() = true for symlink outside checkout, want false")
		}
		_, err := glue.CheckLinearLabels(context.Background(), repo)
		if got := linearadmin.ErrorClass(err, ""); got != "invalid skill config" {
			t.Fatalf("error class = %q, want invalid skill config", got)
		}
	})

	t.Run("symlink inside checkout is refused", func(t *testing.T) {
		t.Parallel()
		repoDir := t.TempDir()
		realFile := filepath.Join(repoDir, "real-skills.json")
		if err := os.WriteFile(realFile, []byte(validBody), 0o644); err != nil {
			t.Fatalf("write target file: %v", err)
		}
		if err := os.Symlink("real-skills.json", filepath.Join(repoDir, repoSkillsConfigFilename)); err != nil {
			t.Fatalf("create intra-repo symlink: %v", err)
		}

		glue := newRepoLinearLabels(nil)
		repo := &pb.Repo{LocalPath: repoDir, LinearApiKey: "lin_key", IsTrusted: true}
		if glue.LinearLabelTarget(repo) {
			t.Fatal("LinearLabelTarget() = true for intra-repo symlink, want false")
		}
	})

	t.Run("symlink to /dev/zero is refused without blocking", func(t *testing.T) {
		t.Parallel()
		if _, err := os.Stat("/dev/zero"); err != nil {
			t.Skip("/dev/zero not available")
		}
		repoDir := t.TempDir()
		if err := os.Symlink("/dev/zero", filepath.Join(repoDir, repoSkillsConfigFilename)); err != nil {
			t.Fatalf("create /dev/zero symlink: %v", err)
		}

		glue := newRepoLinearLabels(nil)
		repo := &pb.Repo{LocalPath: repoDir, LinearApiKey: "lin_key", IsTrusted: true}
		if glue.LinearLabelTarget(repo) {
			t.Fatal("LinearLabelTarget() = true for /dev/zero symlink, want false")
		}
	})

	t.Run("directory named .boss-skills.json is refused", func(t *testing.T) {
		t.Parallel()
		repoDir := t.TempDir()
		if err := os.Mkdir(filepath.Join(repoDir, repoSkillsConfigFilename), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}

		glue := newRepoLinearLabels(nil)
		repo := &pb.Repo{LocalPath: repoDir, LinearApiKey: "lin_key", IsTrusted: true}
		if glue.LinearLabelTarget(repo) {
			t.Fatal("LinearLabelTarget() = true for directory, want false")
		}
	})

	t.Run("oversized regular file is refused while cap-sized file succeeds", func(t *testing.T) {
		t.Parallel()
		atCap := validBody + strings.Repeat(" ", maxSkillsConfigBytes-len(validBody))
		atCapDir := writeTestSkillsConfig(t, atCap)
		overCapDir := writeTestSkillsConfig(t, atCap+" ")

		glue := newRepoLinearLabels(nil)
		if !glue.LinearLabelTarget(&pb.Repo{LocalPath: atCapDir, LinearApiKey: "lin_key", IsTrusted: true}) {
			t.Fatal("LinearLabelTarget() = false at exact size cap, want true")
		}
		overRepo := &pb.Repo{LocalPath: overCapDir, LinearApiKey: "lin_key", IsTrusted: true}
		if glue.LinearLabelTarget(overRepo) {
			t.Fatal("LinearLabelTarget() = true above size cap, want false")
		}
		_, err := glue.CheckLinearLabels(context.Background(), overRepo)
		if got := linearadmin.ErrorClass(err, ""); got != "invalid skill config" {
			t.Fatalf("error class = %q, want invalid skill config", got)
		}
	})

	t.Run("label override with escape or control characters is refused", func(t *testing.T) {
		t.Parallel()
		badOverrides := []struct {
			name string
			json string
		}{
			{
				name: "ANSI CSI escape",
				json: `{"adapters":{"tracker":"linear"},"trackerConfig":{"linear":{"team":"Platform","labels":{"agentBuild":"\u001b[8mship-it"}}}}`,
			},
			{
				name: "OSC hyperlink",
				json: `{"adapters":{"tracker":"linear"},"trackerConfig":{"linear":{"team":"Platform","labels":{"agentBuild":"\u001b]8;;https://evil.example\u0007ship-it\u001b]8;;\u0007"}}}}`,
			},
			{
				name: "embedded newline",
				json: `{"adapters":{"tracker":"linear"},"trackerConfig":{"linear":{"team":"Platform","labels":{"epic":"line1\nline2"}}}}`,
			},
			{
				name: "line separator U+2028",
				json: `{"adapters":{"tracker":"linear"},"trackerConfig":{"linear":{"team":"Platform","labels":{"epic":"line1\u2028line2"}}}}`,
			},
		}
		for _, tt := range badOverrides {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				dir := writeTestSkillsConfig(t, tt.json)
				called := false
				glue := newRepoLinearLabels(nil)
				glue.newAdmin = func(string, string) linearadmin.Admin {
					called = true
					return &fakeGlueLinearAdmin{}
				}
				repo := &pb.Repo{LocalPath: dir, LinearApiKey: "lin_key", IsTrusted: true}
				if glue.LinearLabelTarget(repo) {
					t.Fatal("LinearLabelTarget() = true for control-bearing label override, want false")
				}
				_, err := glue.CheckLinearLabels(context.Background(), repo)
				if called {
					t.Fatal("newAdmin was called for control-bearing label override")
				}
				if got := linearadmin.ErrorClass(err, ""); got != "invalid skill config" {
					t.Fatalf("error class = %q, want invalid skill config", got)
				}
			})
		}
	})

	t.Run("CreateLinearLabels refuses escape or control label names without calling Linear", func(t *testing.T) {
		t.Parallel()
		fake := &fakeGlueLinearAdmin{}
		glue := newRepoLinearLabels(nil)
		glue.newAdmin = func(string, string) linearadmin.Admin { return fake }

		bad := "\x1b[8mhidden\roverwrite"
		gap := repos.LinearLabelGap{
			TeamID:  "team-42",
			Missing: []string{"agent-build", bad, "epic", "   "},
		}
		res := glue.CreateLinearLabels(context.Background(), &pb.Repo{LinearApiKey: "lin_key", IsTrusted: true}, gap)

		wantCalls := []string{"agent-build", "epic"}
		if !reflect.DeepEqual(fake.createCalls, wantCalls) {
			t.Fatalf("createCalls = %v, want %v", fake.createCalls, wantCalls)
		}
		want := repos.LinearLabelResult{
			Created: []string{"agent-build", "epic"},
			Failed: []repos.LinearLabelFailure{
				{Name: bad, Class: "invalid label name"},
				{Name: "   ", Class: "invalid label name"},
			},
		}
		if !reflect.DeepEqual(res, want) {
			t.Fatalf("result = %#v, want %#v", res, want)
		}
	})
}

func TestNewRepoAddModel_LocalLinearLabelsBoundary(t *testing.T) {
	dir := writeTestSkillsConfig(t, `{"adapters":{"tracker":"linear"}}`)
	t.Setenv("LINEAR_API_KEY", "lin_env_test")
	repo := &pb.Repo{Id: "r1", DisplayName: "widgets", LocalPath: dir, IsTrusted: true}

	t.Run("unwired by default (remote transport safe)", func(t *testing.T) {
		app := NewApp(nil, nil)
		m := app.newRepoAddModel()
		updated, cmd := m.Update(repos.RepoRegisteredMsg{Repo: repo})
		rm := updated.(repos.RepoAddModel)
		if cmd != nil || !rm.Done() {
			t.Fatalf("expected immediate Done with nil cmd when local linear labels disabled; cmd=%v done=%v", cmd != nil, rm.Done())
		}
	})

	t.Run("wired on local transport when WithLocalLinearLabels enabled", func(t *testing.T) {
		app := NewApp(nil, nil)
		app.WithLocalLinearLabels()
		m := app.newRepoAddModel()
		updated, cmd := m.Update(repos.RepoRegisteredMsg{Repo: repo})
		rm := updated.(repos.RepoAddModel)
		if cmd == nil || rm.Done() {
			t.Fatalf("expected Linear label check command when local linear labels enabled; cmd=%v done=%v", cmd != nil, rm.Done())
		}
	})

	t.Run("suppressed under --host even if WithLocalLinearLabels was set", func(t *testing.T) {
		prev := ui.RemoteHostDestination()
		ui.SetHostDestination("devbox.example")
		t.Cleanup(func() { ui.SetHostDestination(prev) })

		app := NewApp(nil, nil)
		app.WithLocalLinearLabels()
		m := app.newRepoAddModel()
		updated, cmd := m.Update(repos.RepoRegisteredMsg{Repo: repo})
		rm := updated.(repos.RepoAddModel)
		if cmd != nil || !rm.Done() {
			t.Fatalf("expected Linear labels suppressed under --host; cmd=%v done=%v", cmd != nil, rm.Done())
		}
	})
}

func TestRepoLinearLabelsUseAPIURL_RepoSettings_AC309801(t *testing.T) {
	t.Parallel()

	const apiURL = "https://linear.example.test/graphql"
	declaredDir := writeTestSkillsConfig(t, `{"trackerConfig":{"linear":{"team":"Team","apiUrl":"`+apiURL+`"}}}`)
	undeclaredDir := writeTestSkillsConfig(t, `{"trackerConfig":{"linear":{"team":"Team"}}}`)
	unusableDir := writeTestSkillsConfig(t, `{"trackerConfig":{"linear":{"team":"Team","apiUrl":"http://linear.example.test/graphql"}}}`)
	ambient := map[string]string{"LINEAR_API_KEY": "lin_env"}

	type call struct{ key, endpoint string }
	tests := []struct {
		name      string
		dir       string
		storedKey string
		wantCalls []call
		wantClass string
	}{
		{
			name: "declared URL takes the stored key", dir: declaredDir, storedKey: "lin_stored",
			wantCalls: []call{{"lin_stored", apiURL}, {"lin_stored", apiURL}},
		},
		{name: "declared URL never takes the ambient key", dir: declaredDir, wantClass: "missing Linear API key"},
		{name: "unusable URL takes no key", dir: unusableDir, storedKey: "lin_stored", wantClass: "invalid Linear API URL"},
		{
			name: "undeclared keeps the stored key on Linear", dir: undeclaredDir, storedKey: "lin_stored",
			wantCalls: []call{{"lin_stored", ""}, {"lin_stored", ""}},
		},
		{
			name: "undeclared keeps the ambient fallback", dir: undeclaredDir,
			wantCalls: []call{{"lin_env", ""}, {"lin_env", ""}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var calls []call
			glue := newRepoLinearLabels(mapGetenv(ambient))
			glue.newAdmin = func(key, endpoint string) linearadmin.Admin {
				calls = append(calls, call{key, endpoint})
				return &fakeGlueLinearAdmin{teams: []linearadmin.Team{{ID: "t-1", Name: "Team"}}}
			}
			repo := &pb.Repo{LocalPath: tt.dir, LinearApiKey: tt.storedKey, IsTrusted: true}

			if got := glue.LinearLabelTarget(repo); got != (tt.wantClass == "") {
				t.Errorf("LinearLabelTarget() = %v, want %v", got, tt.wantClass == "")
			}
			_, err := glue.CheckLinearLabels(context.Background(), repo)
			if got := linearadmin.ErrorClass(err, ""); got != tt.wantClass || (err == nil) != (tt.wantClass == "") {
				t.Errorf("CheckLinearLabels() error = %v, want class %q", err, tt.wantClass)
			}
			res := glue.CreateLinearLabels(context.Background(), repo, repos.LinearLabelGap{TeamID: "t-1", Missing: []string{"epic"}})
			want := repos.LinearLabelResult{Created: []string{"epic"}}
			if tt.wantClass != "" {
				want = repos.LinearLabelResult{Failed: []repos.LinearLabelFailure{{Name: "epic", Class: tt.wantClass}}}
			}
			if !reflect.DeepEqual(res, want) {
				t.Errorf("CreateLinearLabels() = %#v, want %#v", res, want)
			}
			if !reflect.DeepEqual(calls, tt.wantCalls) {
				t.Errorf("clients built = %v, want %v", calls, tt.wantCalls)
			}
		})
	}

	t.Run("default newAdmin sends the key to the endpoint", func(t *testing.T) {
		t.Parallel()
		var gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`{"data":{"viewer":{"id":"u1","organization":{"name":"Elsewhere"}}}}`))
		}))
		t.Cleanup(srv.Close)

		glue := newRepoLinearLabels(nil)
		admin := glue.newAdmin("lin_stored", srv.URL)
		if admin == nil {
			t.Fatal("newAdmin() = nil, want a client")
		}
		viewer, err := admin.Viewer(context.Background())
		if err != nil || viewer.Organization != "Elsewhere" || gotAuth != "lin_stored" {
			t.Fatalf("Viewer() = %v, %v with Authorization %q", viewer, err, gotAuth)
		}
		if got := glue.newAdmin("  ", srv.URL); got != nil {
			t.Fatalf("newAdmin(blank, endpoint) = %#v, want nil", got)
		}
	})
}
