package taskorchestrator

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/session"
	"github.com/rs/zerolog"
)

// A cron's factory stage session records the stage default as what it runs
// without naming it; a build session and a cron's own model are left alone.
func TestCreateSession_StageDefaultModel(t *testing.T) {
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(t.TempDir(), "settings.json"))
	for _, tc := range []struct{ prompt, model, want string }{
		{"/boss-plan", "", "sonnet"},
		{"/boss-plan", "opus", "opus"},
		{"/boss-build", "", ""},
	} {
		var got db.CreateSessionParams
		store := &mockSessionStore{
			createFn: func(_ context.Context, params db.CreateSessionParams) (*models.Session, error) {
				got = params
				return &models.Session{ID: "sess-stage", RepoID: params.RepoID}, nil
			},
			getFn: func(_ context.Context, id string) (*models.Session, error) {
				return &models.Session{ID: id, RepoID: "repo-1"}, nil
			},
		}
		starter := &mockSessionStarter{startSessionFn: func(_ context.Context, _ string, _ session.StartSessionOpts) error { return nil }}
		creator := NewSessionCreatorWithAgentAccountResolver(store, starter, func() string { return "claude" }, nil, nil,
			fakeAccountResolver{}, zerolog.Nop())

		opts := CreateSessionOpts{RepoID: "repo-1", Title: "t", BaseBranch: "main", CronJobID: "cron-1", Plan: tc.prompt, Model: tc.model}
		if _, err := creator.CreateSession(context.Background(), opts); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		if got.Model != tc.model || got.EffectiveModel != tc.want {
			t.Errorf("%s model %q: session model = %q, effective = %q, want %q and %q", tc.prompt, tc.model, got.Model, got.EffectiveModel, tc.model, tc.want)
		}
	}
}
