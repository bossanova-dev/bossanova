package db

import (
	"errors"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

func TestSessionRowStore_ASessionIsTheSameOnTheOtherComputer(t *testing.T) {
	ctx := t.Context()
	from, to := setupTestDB(t), setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(from))
	sessions := NewSessionStore(from)
	account := func(d *SQLiteAgentAccountStore) string {
		a, err := d.Create(ctx, CreateAgentAccountParams{Provider: "claude", Label: "work"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.db.ExecContext(ctx, "UPDATE agent_accounts SET synced_agent_account_id = 'synced' WHERE id = ?", a.ID); err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	ours, theirs := account(NewAgentAccountStore(from)), account(NewAgentAccountStore(to))
	pr := 42
	sess, err := sessions.Create(ctx, CreateSessionParams{RepoID: repo.ID, Title: "Dark mode", Plan: "Do it", WorktreePath: "/a", BranchName: "dark", BaseBranch: "main", PRNumber: &pr, AccountID: &ours})
	if err != nil {
		t.Fatal(err)
	}
	chat, err := NewAgentChatStore(from).Create(ctx, CreateAgentChatParams{SessionID: sess.ID, AgentSessionID: "a1", Title: "First", Model: "opus"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewChatHandoverStore(from).Create(ctx, domain.ChatHandover{ChatID: chat.ID, FromAgentName: "codex", ToAgentName: "claude"}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []*SQLiteSessionLabelStore{NewSessionLabelStore(from), NewSessionLabelStore(to)} {
		label, err := d.Create(ctx, domain.CreateSessionLabelParams{Name: "ui", Color: "blue"})
		if err != nil {
			t.Fatal(err)
		}
		if d.db == from {
			if _, err := d.SetForSession(ctx, sess.ID, []string{label.ID}); err != nil {
				t.Fatal(err)
			}
		}
	}
	tmux := "pane"
	if err := NewAgentChatStore(from).UpdateTmuxSessionName(ctx, "a1", &tmux); err != nil {
		t.Fatal(err)
	}

	store := NewSessionRowStore(from)
	encoded, err := store.Get(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, "nothing"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("get of no session: %v", err)
	}
	other := createTestRepo(t, NewRepoStore(to))
	place := domain.SessionPlace{RepoID: other.ID, WorktreePath: "/b", SetupError: "no make"}
	if err := NewSessionRowStore(to).Create(ctx, sess.ID, encoded, place); err != nil {
		t.Fatal(err)
	}

	got, err := NewSessionStore(to).Get(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Dark mode" || got.Plan != "Do it" || got.PRNumber == nil || *got.PRNumber != 42 || !got.CreatedAt.Equal(sess.CreatedAt) ||
		got.RepoID != other.ID || got.WorktreePath != "/b" || got.SetupError != "no make" || got.AccountID == nil || *got.AccountID != theirs ||
		got.WorktreeCreatedAt == nil || time.Since(*got.WorktreeCreatedAt) > time.Minute {
		t.Errorf("session = %+v", got)
	}
	moved, err := NewAgentChatStore(to).GetByAgentSessionID(ctx, "a1")
	if err != nil || moved.Title != "First" || moved.Model != "opus" || moved.TmuxSessionName != nil || moved.SessionID != sess.ID {
		t.Errorf("chat = %+v, %v", moved, err)
	}
	if past, err := NewChatHandoverStore(to).List(ctx, chat.ID); err != nil || len(past) != 1 || past[0].FromAgentName != "codex" {
		t.Errorf("handovers = %+v, %v", past, err)
	}
	if labels, err := NewSessionLabelStore(to).ListForSession(ctx, sess.ID); err != nil || len(labels) != 1 || labels[0].Name != "ui" {
		t.Errorf("labels = %+v, %v", labels, err)
	}
	if err := NewSessionRowStore(to).Create(ctx, "another", encoded, place); err == nil {
		t.Error("the rows of one session made another")
	}
}
