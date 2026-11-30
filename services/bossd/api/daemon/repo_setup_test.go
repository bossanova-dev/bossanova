package server

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type stubRepoSetupResolver struct {
	fields   []domain.RepoSetupField
	lastReqs []domain.RepoSetupRequest
}

func (r *stubRepoSetupResolver) ResolveRepoSetup(_ context.Context, req domain.RepoSetupRequest) []domain.RepoSetupField {
	r.lastReqs = append(r.lastReqs, req)
	return slices.Clone(r.fields)
}

type errRepoSetupStore struct {
	repoStore
	getErr error
}

func (s *errRepoSetupStore) Get(_ context.Context, _ string) (*domain.Repo, error) {
	return nil, s.getErr
}

func setupFieldMap(t *testing.T, resp *pb.GetRepoSetupResponse) map[string]*pb.RepoSetupField {
	t.Helper()
	fields := resp.GetFields()
	if len(fields) != len(domain.RepoSetupFieldKeys) {
		t.Fatalf("got %d fields, want %d", len(fields), len(domain.RepoSetupFieldKeys))
	}
	out := make(map[string]*pb.RepoSetupField, len(fields))
	for i, wantKey := range domain.RepoSetupFieldKeys {
		if fields[i].GetKey() != wantKey {
			t.Fatalf("fields[%d].Key = %q, want %q", i, fields[i].GetKey(), wantKey)
		}
		out[wantKey] = fields[i]
	}
	return out
}

func stubSkillConfigFields() []domain.RepoSetupField {
	return []domain.RepoSetupField{
		{Key: domain.RepoSetupKeyTracker, Value: "linear", Source: domain.RepoSetupSourceSkillsConfig},
		{Key: domain.RepoSetupKeyTrackerTeam, Value: "Bossanova", Source: domain.RepoSetupSourceSkillsConfig},
		{Key: domain.RepoSetupKeyCommandBuild, Value: "go build ./...", Source: domain.RepoSetupSourceDetected},
		{Key: domain.RepoSetupKeyCommandTest, Value: "make test", Source: domain.RepoSetupSourceSkillsConfig},
		{Key: domain.RepoSetupKeyCommandLint, Value: "", Source: domain.RepoSetupSourceDefault},
		{Key: domain.RepoSetupKeyProofPublisher, Value: "proof", Source: domain.RepoSetupSourceDefault},
	}
}

func TestGetRepoSetup_Errors(t *testing.T) {
	sqlDB := setupServerTestDB(t)
	repos := db.NewRepoStore(sqlDB)
	cronJobs := db.NewCronJobStore(sqlDB)
	srv := New(Config{
		Repos:     repos,
		CronJobs:  cronJobs,
		RepoSetup: &stubRepoSetupResolver{fields: stubSkillConfigFields()},
	})

	t.Run("empty repo_id returns InvalidArgument", func(t *testing.T) {
		for _, id := range []string{"", "   "} {
			resp, err := srv.GetRepoSetup(context.Background(), connect.NewRequest(&pb.GetRepoSetupRequest{RepoId: id}))
			if got := connect.CodeOf(err); got != connect.CodeInvalidArgument || resp != nil {
				t.Fatalf("GetRepoSetup(%q): code=%v resp=%v, want InvalidArgument and nil", id, got, resp)
			}
		}
	})

	t.Run("unknown repo_id returns NotFound", func(t *testing.T) {
		resp, err := srv.GetRepoSetup(context.Background(), connect.NewRequest(&pb.GetRepoSetupRequest{RepoId: "missing-repo"}))
		if got := connect.CodeOf(err); got != connect.CodeNotFound || resp != nil {
			t.Fatalf("GetRepoSetup(missing): code=%v resp=%v, want NotFound and nil", got, resp)
		}
	})

	t.Run("repo store error returns Internal", func(t *testing.T) {
		errSrv := New(Config{
			Repos:    &errRepoSetupStore{repoStore: repos, getErr: errors.New("sqlite locked")},
			CronJobs: cronJobs,
		})
		resp, err := errSrv.GetRepoSetup(context.Background(), connect.NewRequest(&pb.GetRepoSetupRequest{RepoId: "any"}))
		if got := connect.CodeOf(err); got != connect.CodeInternal || resp != nil {
			t.Fatalf("GetRepoSetup(repo err): code=%v resp=%v, want Internal and nil", got, resp)
		}
	})

	t.Run("cron store error returns Internal", func(t *testing.T) {
		repo := createFactoryTestRepo(t, repos, "cron-err-repo")
		errSrv := New(Config{
			Repos:    repos,
			CronJobs: &repoFactoryListErrStore{cronJobStore: cronJobs, err: errors.New("sqlite busy")},
		})
		resp, err := errSrv.GetRepoSetup(context.Background(), connect.NewRequest(&pb.GetRepoSetupRequest{RepoId: repo.ID}))
		if got := connect.CodeOf(err); got != connect.CodeInternal || resp != nil {
			t.Fatalf("GetRepoSetup(cron err): code=%v resp=%v, want Internal and nil", got, resp)
		}
	})
}

func TestGetRepoSetup_Repos_AC267901(t *testing.T) {
	sqlDB := setupServerTestDB(t)
	repos := db.NewRepoStore(sqlDB)
	cronJobs := db.NewCronJobStore(sqlDB)
	resolver := &stubRepoSetupResolver{fields: stubSkillConfigFields()}
	srv := New(Config{
		Repos:              repos,
		CronJobs:           cronJobs,
		RepoSetup:          resolver,
		ValidateRepoScript: func(string) error { return nil },
	})

	repoA, err := repos.Create(context.Background(), db.CreateRepoParams{
		DisplayName:       "alpha",
		LocalPath:         t.TempDir(),
		OriginURL:         "https://github.com/acme/alpha.git",
		DefaultBaseBranch: "main",
		WorktreeBaseDir:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("create repoA: %v", err)
	}
	repoB := createFactoryTestRepo(t, repos, "beta")

	const (
		linearSecret = "lin_SECRET_SETUP_KEY_L"
		sentrySecret = "sntry_SECRET_SETUP_KEY_S"
	)

	setupCmd := "pnpm install"
	serveCmd := "pnpm dev"
	mergeStrategy := string(models.MergeStrategyRebase)
	if _, err := srv.UpdateRepo(context.Background(), connect.NewRequest(&pb.UpdateRepoRequest{
		Id:                     repoA.ID,
		SetupScript:            &setupCmd,
		ServeScript:            &serveCmd,
		MergeStrategy:          &mergeStrategy,
		CanAutoMerge:           proto.Bool(true),
		CanAutoMergeDependabot: proto.Bool(true),
		CanAutoRepair:          proto.Bool(true),
		IsTrusted:              proto.Bool(true),
		LinearKey:              &pb.SecretUpdate{Action: pb.SecretAction_SECRET_ACTION_SET, Value: proto.String(linearSecret)},
		SentryKey:              &pb.SecretUpdate{Action: pb.SecretAction_SECRET_ACTION_SET, Value: proto.String(sentrySecret)},
	})); err != nil {
		t.Fatalf("UpdateRepo: %v", err)
	}

	cronSeeds := []domain.CreateCronJobParams{
		{RepoID: repoA.ID, Name: "factory-verify", Prompt: "/boss-verify", Schedule: "*/10 * * * *", AgentName: "claude", IsEnabled: true},
		{RepoID: repoA.ID, Name: "factory-plan", Prompt: "/boss-plan", Schedule: "*/15 * * * *", AgentName: "claude", IsEnabled: true},
		{RepoID: repoA.ID, Name: "factory-plan-codex", Prompt: "$boss-plan", Schedule: "*/15 * * * *", AgentName: "codex", IsEnabled: true},
		{RepoID: repoA.ID, Name: "factory-build-off", Prompt: "/boss-build", Schedule: "*/15 * * * *", AgentName: "claude", IsEnabled: false},
		{RepoID: repoA.ID, Name: "custom-job", Prompt: "check dependencies", Schedule: "0 9 * * *", AgentName: "claude", IsEnabled: true},
		{RepoID: repoA.ID, Name: "retro-with-args", Prompt: "/boss-retro --dry-run", Schedule: "0 9 * * 1", AgentName: "claude", IsEnabled: true},
		{RepoID: repoB.ID, Name: "factory-build", Prompt: "/boss-build", Schedule: "*/15 * * * *", AgentName: "claude", IsEnabled: true},
		{RepoID: repoB.ID, Name: "factory-retro", Prompt: "/boss-retro", Schedule: "23 9 * * 1", AgentName: "claude", IsEnabled: true},
	}
	for _, seed := range cronSeeds {
		if _, err := cronJobs.Create(context.Background(), seed); err != nil {
			t.Fatalf("cronJobs.Create(%s): %v", seed.Name, err)
		}
	}

	resp, err := srv.GetRepoSetup(context.Background(), connect.NewRequest(&pb.GetRepoSetupRequest{RepoId: repoA.ID}))
	if err != nil {
		t.Fatalf("GetRepoSetup: %v", err)
	}

	wantReq := domain.RepoSetupRequest{Dir: repoA.LocalPath, HasLinearKey: true}
	if !slices.Equal(resolver.lastReqs, []domain.RepoSetupRequest{wantReq}) {
		t.Errorf("resolver reqs = %+v, want [%+v]", resolver.lastReqs, wantReq)
	}

	got := setupFieldMap(t, resp.Msg)

	wantFields := []struct {
		key    string
		value  string
		source pb.RepoSetupSource
	}{
		{domain.RepoSetupKeyTracker, "linear", pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG},
		{domain.RepoSetupKeyTrackerTeam, "Bossanova", pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG},
		{domain.RepoSetupKeyCommandBuild, "go build ./...", pb.RepoSetupSource_REPO_SETUP_SOURCE_DETECTED},
		{domain.RepoSetupKeyCommandTest, "make test", pb.RepoSetupSource_REPO_SETUP_SOURCE_SKILLS_CONFIG},
		{domain.RepoSetupKeyCommandLint, "", pb.RepoSetupSource_REPO_SETUP_SOURCE_DEFAULT},
		{domain.RepoSetupKeyProofPublisher, "proof", pb.RepoSetupSource_REPO_SETUP_SOURCE_DEFAULT},
		{domain.RepoSetupKeySetupScript, setupCmd, pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
		{domain.RepoSetupKeyServeScript, serveCmd, pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
		{domain.RepoSetupKeyStages, "plan,verify", pb.RepoSetupSource_REPO_SETUP_SOURCE_CRON_JOBS},
		{domain.RepoSetupKeyMergeStrategy, "rebase", pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
		{domain.RepoSetupKeyCanAutoMerge, "true", pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
		{domain.RepoSetupKeyCanAutoMergeDependabot, "true", pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
		{domain.RepoSetupKeyCanAutoRepair, "true", pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
		{domain.RepoSetupKeyIsTrusted, "true", pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS},
	}

	for _, wf := range wantFields {
		f := got[wf.key]
		if f.GetValue() != wf.value || f.GetSource() != wf.source || f.GetErrorMessage() != "" {
			t.Errorf("field %q = (value=%q, source=%v, err=%q), want (%q, %v, %q)",
				wf.key, f.GetValue(), f.GetSource(), f.GetErrorMessage(), wf.value, wf.source, "")
		}
	}

	binOut, err := proto.Marshal(resp.Msg)
	if err != nil {
		t.Fatalf("proto.Marshal: %v", err)
	}
	jsonOut, err := protojson.Marshal(resp.Msg)
	if err != nil {
		t.Fatalf("protojson.Marshal: %v", err)
	}
	for _, secret := range []string{linearSecret, sentrySecret} {
		for _, f := range resp.Msg.GetFields() {
			if strings.Contains(f.GetKey(), secret) || strings.Contains(f.GetValue(), secret) || strings.Contains(f.GetErrorMessage(), secret) {
				t.Errorf("field %q leaked secret %q", f.GetKey(), secret)
			}
		}
		if bytes.Contains(binOut, []byte(secret)) {
			t.Errorf("proto.Marshal leaked secret %q", secret)
		}
		if bytes.Contains(jsonOut, []byte(secret)) {
			t.Errorf("protojson.Marshal leaked secret %q", secret)
		}
	}
}

func TestGetRepoSetup_FailOpenWhenResolverNilOrErrors(t *testing.T) {
	sqlDB := setupServerTestDB(t)
	repos := db.NewRepoStore(sqlDB)
	cronJobs := db.NewCronJobStore(sqlDB)
	setupCmd := "make deps"
	repo, err := repos.Create(context.Background(), db.CreateRepoParams{
		DisplayName:       "failopen",
		LocalPath:         t.TempDir(),
		OriginURL:         "https://github.com/acme/failopen.git",
		DefaultBaseBranch: "main",
		WorktreeBaseDir:   t.TempDir(),
		SetupScript:       &setupCmd,
		IsTrusted:         true,
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	if _, err := cronJobs.Create(context.Background(), domain.CreateCronJobParams{
		RepoID:    repo.ID,
		Name:      "factory-build",
		Prompt:    "/boss-build",
		Schedule:  "*/15 * * * *",
		AgentName: "claude",
		IsEnabled: true,
	}); err != nil {
		t.Fatalf("create cron: %v", err)
	}

	cases := []struct {
		name     string
		resolver RepoSetupResolver
		wantErr  string
	}{
		{
			name:     "nil resolver does not panic",
			resolver: nil,
			wantErr:  "not configured",
		},
		{
			name:     "resolver error fields propagate per skill-config field",
			resolver: &stubRepoSetupResolver{fields: domain.SkillConfigSetupErrorFields("node runtime not found")},
			wantErr:  "node runtime not found",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := New(Config{
				Repos:     repos,
				CronJobs:  cronJobs,
				RepoSetup: tc.resolver,
			})
			resp, err := srv.GetRepoSetup(context.Background(), connect.NewRequest(&pb.GetRepoSetupRequest{RepoId: repo.ID}))
			if err != nil {
				t.Fatalf("GetRepoSetup: %v", err)
			}
			got := setupFieldMap(t, resp.Msg)

			for _, key := range domain.SkillConfigSetupFieldKeys {
				f := got[key]
				if f.GetValue() != "" {
					t.Errorf("skill field %q Value = %q, want empty on error", key, f.GetValue())
				}
				if f.GetSource() != pb.RepoSetupSource_REPO_SETUP_SOURCE_UNSPECIFIED {
					t.Errorf("skill field %q Source = %v, want UNSPECIFIED on error", key, f.GetSource())
				}
				if !strings.Contains(f.GetErrorMessage(), tc.wantErr) {
					t.Errorf("skill field %q ErrorMessage = %q, want substring %q", key, f.GetErrorMessage(), tc.wantErr)
				}
			}

			if got[domain.RepoSetupKeySetupScript].GetValue() != setupCmd ||
				got[domain.RepoSetupKeySetupScript].GetSource() != pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS {
				t.Errorf("setup_script = %+v", got[domain.RepoSetupKeySetupScript])
			}
			if got[domain.RepoSetupKeyStages].GetValue() != "build" ||
				got[domain.RepoSetupKeyStages].GetSource() != pb.RepoSetupSource_REPO_SETUP_SOURCE_CRON_JOBS {
				t.Errorf("stages = %+v", got[domain.RepoSetupKeyStages])
			}
			if got[domain.RepoSetupKeyIsTrusted].GetValue() != "true" {
				t.Errorf("is_trusted = %+v", got[domain.RepoSetupKeyIsTrusted])
			}
		})
	}
}

func TestGetRepoSetup_AppliesEnvironmentOverlay(t *testing.T) {
	sqlDB := setupServerTestDB(t)
	repos := db.NewRepoStore(sqlDB)
	cronJobs := db.NewCronJobStore(sqlDB)

	repo, err := repos.Create(context.Background(), db.CreateRepoParams{
		DisplayName:       "overlay-repo",
		LocalPath:         t.TempDir(),
		OriginURL:         "https://github.com/acme/overlay.git",
		DefaultBaseBranch: "main",
		WorktreeBaseDir:   t.TempDir(),
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}

	resolver := &stubRepoSetupResolver{fields: stubSkillConfigFields()}
	var overlayDir, overlayRepoID string
	srv := New(Config{
		Repos:     repos,
		CronJobs:  cronJobs,
		RepoSetup: resolver,
		EnvironmentOverlay: func(_ map[string]string, dir string, r *domain.Repo) map[string]string {
			overlayDir = dir
			if r != nil {
				overlayRepoID = r.ID
			}
			return map[string]string{
				"LINEAR_API_KEY": "lin_overlay_secret",
				"TRACKER":        "github",
				"HOME":           "custom-home",
			}
		},
	})

	if _, err := srv.GetRepoSetup(context.Background(), connect.NewRequest(&pb.GetRepoSetupRequest{RepoId: repo.ID})); err != nil {
		t.Fatalf("GetRepoSetup: %v", err)
	}
	if overlayDir != repo.LocalPath || overlayRepoID != repo.ID {
		t.Fatalf("overlay called with (dir=%q, repo=%q), want (%q, %q)", overlayDir, overlayRepoID, repo.LocalPath, repo.ID)
	}
	wantReq := domain.RepoSetupRequest{
		Dir:             repo.LocalPath,
		HasLinearKey:    true,
		TrackerOverride: "github",
		Home:            filepath.Join(repo.LocalPath, "custom-home"),
	}
	if !slices.Equal(resolver.lastReqs, []domain.RepoSetupRequest{wantReq}) {
		t.Fatalf("resolver reqs = %+v, want [%+v]", resolver.lastReqs, wantReq)
	}
}
