package taskorchestrator

import (
	"context"
	"testing"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/session"
)

// createWithBinder runs one task-created session through a creator built with
// opts and returns the params the session row was inserted with.
func createWithBinder(t *testing.T, resolver DefaultAgentAccountResolver, opts ...SessionCreatorOption) db.CreateSessionParams {
	t.Helper()
	var captured db.CreateSessionParams
	store := &mockSessionStore{
		createFn: func(_ context.Context, params db.CreateSessionParams) (*models.Session, error) {
			captured = params
			return &models.Session{ID: "sess-pool", RepoID: params.RepoID}, nil
		},
		getFn: func(_ context.Context, id string) (*models.Session, error) {
			return &models.Session{ID: id, RepoID: "repo-1"}, nil
		},
	}
	starter := &mockSessionStarter{startSessionFn: func(_ context.Context, _ string, _ session.StartSessionOpts) error { return nil }}
	creator := NewSessionCreatorWithAgentAccountResolver(store, starter, func() string { return "claude" }, nil, nil, resolver, zerolog.Nop(), opts...)
	if _, err := creator.CreateSession(context.Background(), CreateSessionOpts{RepoID: "repo-1", Title: "t", BaseBranch: "main", Model: "m-1"}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return captured
}

// TestCreateSession_InheritsRepoDefaultSubagentPool: a task-created session
// carries the binding the repo's default resolves to, asked for with the repo,
// agent, resolved main account and model; a binder with nothing to bind, or no
// binder at all, leaves the session on the main agent's pool.
func TestCreateSession_InheritsRepoDefaultSubagentPool(t *testing.T) {
	want := models.SubagentBinding{Pool: "zai", AccountID: "acct-zai", Model: "glm-5.1"}

	t.Run("binder returns a binding", func(t *testing.T) {
		var gotRepo, gotAgent, gotAccount, gotModel string
		binder := RepoSubagentBinderFunc(func(_ context.Context, repoID, agentName, mainAccountID, model string) models.SubagentBinding {
			gotRepo, gotAgent, gotAccount, gotModel = repoID, agentName, mainAccountID, model
			return want
		})
		params := createWithBinder(t, fakeAccountResolver{id: "acct-main"}, WithRepoSubagentBinder(binder))
		if params.Subagent != want {
			t.Errorf("Subagent = %+v, want %+v", params.Subagent, want)
		}
		if gotRepo != "repo-1" || gotAgent != "claude" || gotAccount != "acct-main" || gotModel != "m-1" {
			t.Errorf("binder asked for repo=%q agent=%q account=%q model=%q; want repo-1/claude/acct-main/m-1", gotRepo, gotAgent, gotAccount, gotModel)
		}
	})
	t.Run("binder returns the zero binding", func(t *testing.T) {
		binder := RepoSubagentBinderFunc(func(context.Context, string, string, string, string) models.SubagentBinding {
			return models.SubagentBinding{}
		})
		if params := createWithBinder(t, nil, WithRepoSubagentBinder(binder)); params.Subagent.IsSet() {
			t.Errorf("Subagent = %+v, want unbound", params.Subagent)
		}
	})
	t.Run("an unbound main account is passed as empty", func(t *testing.T) {
		var gotAccount = "unset"
		binder := RepoSubagentBinderFunc(func(_ context.Context, _, _, mainAccountID, _ string) models.SubagentBinding {
			gotAccount = mainAccountID
			return models.SubagentBinding{}
		})
		createWithBinder(t, nil, WithRepoSubagentBinder(binder))
		if gotAccount != "" {
			t.Errorf("main account = %q, want empty", gotAccount)
		}
	})
	t.Run("no binder", func(t *testing.T) {
		if params := createWithBinder(t, nil); params.Subagent.IsSet() {
			t.Errorf("Subagent = %+v, want unbound", params.Subagent)
		}
	})
	t.Run("a nil binder option", func(t *testing.T) {
		if params := createWithBinder(t, nil, WithRepoSubagentBinder(nil)); params.Subagent.IsSet() {
			t.Errorf("Subagent = %+v, want unbound", params.Subagent)
		}
	})
}
