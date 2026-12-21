package main

import (
	"context"
	"strings"
	"testing"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

// fakeSessionStore satisfies db.SessionStore narrowly — only Get is wired.
// Returning domain.ErrNotFound when the requested ID is not the seeded session
// mirrors the production sqlite store's behavior on miss.
type fakeSessionStore struct {
	db.SessionStore
	byID map[string]*models.Session
}

func (f *fakeSessionStore) Get(_ context.Context, id string) (*models.Session, error) {
	if sess, ok := f.byID[id]; ok {
		return sess, nil
	}
	return nil, domain.ErrNotFound
}

// fakeDispatcherChatStore backs dispatcher lookup and stream hydration tests.
// Agent-session misses return ErrNotFound; session lists come from the same
// seeded reverse index.
type fakeDispatcherChatStore struct {
	db.AgentChatStore
	byAgentSessionID map[string]*domain.AgentChat
}

func (f *fakeDispatcherChatStore) GetByAgentSessionID(_ context.Context, id string) (*domain.AgentChat, error) {
	if chat, ok := f.byAgentSessionID[id]; ok {
		return chat, nil
	}
	return nil, domain.ErrNotFound
}

func (f *fakeDispatcherChatStore) ListBySession(_ context.Context, sessionID string) ([]*domain.AgentChat, error) {
	var out []*domain.AgentChat
	for _, chat := range f.byAgentSessionID {
		if chat.SessionID == sessionID {
			out = append(out, chat)
		}
	}
	return out, nil
}

func TestNewDispatcherLookup_PrefersSessionByBossID(t *testing.T) {
	sessions := &fakeSessionStore{byID: map[string]*models.Session{
		"sess-1": {ID: "sess-1", AgentName: "codex"},
	}}
	chats := &fakeDispatcherChatStore{}

	lookup := newDispatcherLookup(sessions, chats)
	got, err := lookup("sess-1")
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if got != "codex" {
		t.Errorf("lookup(sess-1) = %q, want %q", got, "codex")
	}
}

func TestNewDispatcherLookup_FallsBackToChatsByAgentSessionID(t *testing.T) {
	// Session miss → falls through to chats reverse index. This is the
	// regression guard for the I1 routing bug: liveness checker and the
	// interactive attach adapter pass agent-session-IDs (not bossd IDs)
	// to dispatcher.IsRunning/Subscribe/History.
	sessions := &fakeSessionStore{byID: map[string]*models.Session{}}
	chats := &fakeDispatcherChatStore{byAgentSessionID: map[string]*domain.AgentChat{
		"agent-uuid-codex-7": {AgentSessionID: "agent-uuid-codex-7", AgentName: "codex"},
	}}

	lookup := newDispatcherLookup(sessions, chats)
	got, err := lookup("agent-uuid-codex-7")
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if got != "codex" {
		t.Errorf("lookup(agent-uuid-codex-7) = %q, want %q", got, "codex")
	}
}

func TestNewDispatcherLookup_BothMissReturnsError(t *testing.T) {
	lookup := newDispatcherLookup(&fakeSessionStore{}, &fakeDispatcherChatStore{})
	_, err := lookup("ghost-id")
	if err == nil {
		t.Fatalf("expected error for unknown id")
	}
	// Sanity-check the message references the input id so dispatcher
	// logs are debuggable.
	if !strings.Contains(err.Error(), "ghost-id") {
		t.Errorf("error %q should mention the missing id", err)
	}
}

func TestNewDispatcherLookup_NilChatsStoreSurvives(t *testing.T) {
	// Defensive: nil chat store must not panic — falls through to error.
	lookup := newDispatcherLookup(&fakeSessionStore{}, nil)
	if _, err := lookup("anything"); err == nil {
		t.Fatalf("expected error when both stores miss / nil")
	}
}

func (f *fakeDispatcherChatStore) SetSubagentBinding(context.Context, string, *models.SubagentBinding) error {
	return nil
}

func (f *fakeDispatcherChatStore) SetSubagentAgentAccountID(context.Context, string, string, string) (bool, error) {
	return false, nil
}
