package server

import (
	"context"
	"path/filepath"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

type createParamsRecorder struct {
	sessionStore
	params db.CreateSessionParams
}

func (r *createParamsRecorder) Create(ctx context.Context, params db.CreateSessionParams) (*models.Session, error) {
	r.params = params
	return r.sessionStore.Create(ctx, params)
}

// A detached factory run records its stage default as what it runs, without
// naming it on the session, where a later chat would inherit it.
func TestStreamCreateSession_DetachedStageSessionDefaultsToSonnet(t *testing.T) {
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(t.TempDir(), "settings.json"))
	h := newCreateSessionStreamHarnessWithProvider(t, &setupStreamWorktree{}, &setupStreamAgent{}, &draftPRCountingProvider{}, zerolog.Nop())
	created := &createParamsRecorder{sessionStore: h.server.sessions}
	h.server.sessions = created

	agentName := "claude"
	// The bootstrap fails without tmux, after the row exists.
	_ = h.server.StreamCreateSession(context.Background(), &pb.CreateSessionRequest{
		RepoId:    h.repo.ID,
		Title:     "verify",
		Plan:      "/boss-verify 12",
		AgentName: &agentName,
		Detach:    true,
		Force:     true,
	}, func(*pb.CreateSessionResponse) error { return nil })
	h.awaitDraftPRs(t)
	if got := created.params; got.Model != "" || got.EffectiveModel != "sonnet" {
		t.Fatalf("session model = %q, effective = %q, want unnamed and sonnet", got.Model, got.EffectiveModel)
	}
}

// A person's chat in an unattended plan session runs their own default: the
// session names no model, and its recorded effective model is the main chat's.
func TestWakeChat_PersonChatInUnattendedPlanSessionNamesNoModel(t *testing.T) {
	t.Setenv("BOSS_SETTINGS_PATH", filepath.Join(t.TempDir(), "settings.json"))
	chat := &domain.AgentChat{ID: "c1", AgentSessionID: "person-chat", SessionID: "s1", AgentName: "claude"}
	sess := &models.Session{
		ID: "s1", RepoID: "r1", WorktreePath: t.TempDir(), AgentName: "claude",
		Plan: "/boss-plan", IsTmuxUnattended: true, EffectiveModel: "sonnet",
	}
	s := newWakeTestServer(t, chat, sess, &fakeTmuxClient{available: true})
	argv := claudeArgvBuilder()
	runs := &fakeAgentRunStore{}
	s.wakeHook.argv, s.agentRuns = argv, runs

	if _, _, _, err := s.WakeChatInternal(context.Background(), chat.AgentSessionID, false); err != nil {
		t.Fatalf("WakeChatInternal: %v", err)
	}
	if len(argv.calls) != 1 || argv.calls[0].model != "" {
		t.Fatalf("launch calls = %+v, want one with no model", argv.calls)
	}
	if len(runs.started) != 1 || runs.started[0].Model != "" {
		t.Fatalf("agent run starts = %+v, want one with no model", runs.started)
	}
}
