package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"

	"github.com/recurser/bossd/api/upstream"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func TestResolveUpstreamConfigRefusesUnknownOrchestratorWithoutUserJWT(t *testing.T) {
	t.Setenv("BOSSD_ORCHESTRATOR_URL", "https://untrusted.example/path?secret=abc")
	t.Setenv("BOSSD_USER_JWT", "")

	var logBuf bytes.Buffer
	origLogger := log.Logger
	log.Logger = zerolog.New(&logBuf)
	t.Cleanup(func() { log.Logger = origLogger })

	if cfg := resolveUpstreamConfig(); cfg != nil {
		t.Fatalf("resolveUpstreamConfig() = %+v, want nil (local-only)", cfg)
	}

	logged := logBuf.String()
	for _, want := range []string{"https://untrusted.example", "BOSSD_USER_JWT", "local-only"} {
		if !strings.Contains(logged, want) {
			t.Fatalf("error log missing %q:\n%s", want, logged)
		}
	}
	if strings.Contains(logged, "secret=abc") || strings.Contains(logged, "/path") {
		t.Fatalf("error log leaked path or query string:\n%s", logged)
	}

	t.Setenv("BOSSD_USER_JWT", "explicit-jwt")
	cfg := resolveUpstreamConfig()
	if cfg == nil {
		t.Fatal("resolveUpstreamConfig() with BOSSD_USER_JWT = nil, want non-nil config")
	}
	if cfg.UserJWT != "explicit-jwt" {
		t.Fatalf("cfg.UserJWT = %q, want explicit-jwt", cfg.UserJWT)
	}
}

func TestWireUpstreamTokensExplicitJWTBypassesKeychainOnCloud(t *testing.T) {
	const explicitJWT = "explicit-cloud-jwt"
	for _, origin := range []string{
		"https://orchestrator.bossanova.dev",
		"https://orchestrator-staging.bossanova.dev",
	} {
		t.Run(origin, func(t *testing.T) {
			cfg := &upstream.Config{
				OrchestratorURL: origin,
				UserJWT:         explicitJWT,
			}
			tokens, authToken := wireUpstreamTokens(cfg)
			if authToken != explicitJWT {
				t.Fatalf("authToken = %q, want %q", authToken, explicitJWT)
			}
			if tokens.provider != nil {
				t.Fatalf("tokens.provider = %T, want nil so streams do not consult keychain", tokens.provider)
			}
			if tokens.reloader != nil {
				t.Fatalf("tokens.reloader = %T, want nil", tokens.reloader)
			}
			if got := tokens.userToken(); got != explicitJWT {
				t.Fatalf("tokens.userToken() = %q, want %q", got, explicitJWT)
			}
			if got := upstream.RegisterJWT(tokens.provider, cfg); got != explicitJWT {
				t.Fatalf("RegisterJWT() = %q, want %q", got, explicitJWT)
			}
		})
	}
}

func TestCloudPauseResumePublishesAutomationState(t *testing.T) {
	database := dbtest.New(t)
	sessions := db.NewSessionStore(database)
	repos := db.NewRepoStore(database)
	ctx := t.Context()
	repo, err := repos.Create(ctx, db.CreateRepoParams{DisplayName: "repo", LocalPath: t.TempDir(), DefaultBaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	row, err := sessions.Create(ctx, db.CreateSessionParams{RepoID: repo.ID, Title: "session", BranchName: "branch", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	var updates []*pb.Session
	srv := server.New(server.Config{Sessions: sessions, Repos: repos, Logger: zerolog.Nop(), OnSessionUpdated: func(_ context.Context, p *pb.Session) { updates = append(updates, p) }})
	adapter := &upstream.CommandHandlerAdapter{Automation: automationToggleAdapter{server: srv}, Sessions: sessionGetterAdapter{sessions: sessions}}
	if _, err := adapter.Pause(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if len(updates) != 1 || updates[0].GetIsAutomationEnabled() {
		t.Fatalf("pause updates = %v", updates)
	}
	if _, err := adapter.Resume(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if len(updates) != 2 || !updates[1].GetIsAutomationEnabled() {
		t.Fatalf("resume updates = %v", updates)
	}
	for _, p := range updates {
		if p.GetId() != row.ID || p.GetRepoDisplayName() != repo.DisplayName {
			t.Fatalf("incomplete published session: %v", p)
		}
	}
}

type fakeStartupTokenRefresher struct {
	expiresAt           time.Time
	needsStartupRefresh bool
	refreshCalls        int
}

func (f *fakeStartupTokenRefresher) ExpiresAt() time.Time      { return f.expiresAt }
func (f *fakeStartupTokenRefresher) NeedsStartupRefresh() bool { return f.needsStartupRefresh }
func (f *fakeStartupTokenRefresher) Refresh(context.Context) (string, error) {
	f.refreshCalls++
	return "recovered-jwt", nil
}

func TestRefreshTokenAtStartupTriggersOnNeedsStartupRefresh(t *testing.T) {
	t.Run("persisted refresh_outcome_unknown triggers startup refresh even with zero expiry", func(t *testing.T) {
		fp := &fakeStartupTokenRefresher{needsStartupRefresh: true}
		refreshTokenAtStartup(fp)
		if fp.refreshCalls != 1 {
			t.Fatalf("Refresh calls = %d, want 1", fp.refreshCalls)
		}
	})

	t.Run("zero expiry without startup refresh flag does not call Refresh", func(t *testing.T) {
		fp := &fakeStartupTokenRefresher{}
		refreshTokenAtStartup(fp)
		if fp.refreshCalls != 0 {
			t.Fatalf("Refresh calls = %d, want 0", fp.refreshCalls)
		}
	})

	t.Run("expiring token still triggers startup refresh", func(t *testing.T) {
		fp := &fakeStartupTokenRefresher{expiresAt: time.Now().Add(30 * time.Second)}
		refreshTokenAtStartup(fp)
		if fp.refreshCalls != 1 {
			t.Fatalf("Refresh calls = %d, want 1", fp.refreshCalls)
		}
	})
}
