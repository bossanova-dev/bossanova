package db

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/recurser/bossd/internal/domain"
)

type heldReplyFixture struct {
	db       *sql.DB
	store    *SQLiteHeldReplyStore
	chats    *SQLiteAgentChatStore
	sessions *SQLiteSessionStore
	session  string
}

func newHeldReplyFixture(t *testing.T) heldReplyFixture {
	t.Helper()
	database := setupTestDB(t)
	repo := createTestRepo(t, NewRepoStore(database))
	sessions := NewSessionStore(database)
	sess := createTestSession(t, sessions, repo.ID)
	f := heldReplyFixture{db: database, store: NewHeldReplyStore(database), chats: NewAgentChatStore(database), sessions: sessions, session: sess.ID}
	for _, id := range []string{"chat-a", "chat-b"} {
		if _, err := f.chats.Create(t.Context(), CreateAgentChatParams{SessionID: sess.ID, AgentSessionID: id}); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	return f
}

func (f heldReplyFixture) hold(t *testing.T, chat, message string) string {
	t.Helper()
	id, err := f.store.Create(t.Context(), domain.HeldReply{AgentSessionID: chat, Message: message, Reason: "menu"})
	if err != nil {
		t.Fatalf("hold %q: %v", message, err)
	}
	return id
}

func (f heldReplyFixture) messages(t *testing.T, chat string) []string {
	t.Helper()
	held, err := f.store.ListByAgentSessionID(context.Background(), chat)
	if err != nil {
		t.Fatalf("list %s: %v", chat, err)
	}
	var out []string
	for _, r := range held {
		out = append(out, string(r.State)+":"+r.Message)
	}
	return out
}

func TestHeldReplyStore_KeepsEverythingNeededToDeliverLater(t *testing.T) {
	f := newHeldReplyFixture(t)
	want := domain.HeldReply{
		AgentSessionID: "chat-a", Message: "line one\n  line two ", Reason: "menu", UploaderID: "user-1",
		Attachments:        []domain.HeldAttachment{{UploadID: "up-1", Name: "shot.png", Path: "/tmp/x"}},
		ShouldWakeIfAsleep: true, IsFromCloud: true,
	}
	id, err := f.store.Create(t.Context(), want)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	held, err := f.store.ListByAgentSessionID(t.Context(), "chat-a")
	if err != nil || len(held) != 1 {
		t.Fatalf("held = %+v, %v; want one reply", held, err)
	}
	got := held[0]
	if got.CreatedAt.IsZero() || got.ID != id || got.State != domain.HeldReplyWaiting || !slices.Equal(got.Attachments, want.Attachments) {
		t.Fatalf("held = %+v; want a waiting reply %s created now with its attachment", got, id)
	}
	if got.Message != want.Message || got.Reason != want.Reason || got.UploaderID != want.UploaderID || !got.ShouldWakeIfAsleep || !got.IsFromCloud || got.AgentSessionID != "chat-a" {
		t.Fatalf("held = %+v; want the fields of %+v", got, want)
	}
}

func TestHeldReplyStore_ListsInTheOrderHeldPerChat(t *testing.T) {
	f := newHeldReplyFixture(t)
	f.hold(t, "chat-a", "first")
	f.hold(t, "chat-b", "other")
	f.hold(t, "chat-a", "second")
	if got := f.messages(t, "chat-a"); !slices.Equal(got, []string{"waiting:first", "waiting:second"}) {
		t.Fatalf("chat-a = %v", got)
	}
	if got := f.messages(t, "chat-b"); !slices.Equal(got, []string{"waiting:other"}) {
		t.Fatalf("chat-b = %v", got)
	}
}

func TestHeldReplyStore_TurnsAreTheWaitingRepliesInOrder(t *testing.T) {
	f := newHeldReplyFixture(t)
	failed, typing := f.hold(t, "chat-a", "failed"), f.hold(t, "chat-a", "typing")
	first := f.hold(t, "chat-a", "first")
	second, err := f.store.Create(t.Context(), domain.HeldReply{AgentSessionID: "chat-a", Message: "second", ShouldWakeIfAsleep: true, IsFromCloud: true})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := f.store.MarkUndelivered(t.Context(), failed, domain.HeldReplyFailed, "no"); err != nil {
		t.Fatalf("MarkUndelivered: %v", err)
	}
	if _, err := f.store.MarkDelivering(t.Context(), typing); err != nil {
		t.Fatalf("claim: %v", err)
	}
	want := []domain.HeldReplyTurn{{ID: first}, {ID: second, ShouldWakeIfAsleep: true, IsFromCloud: true}}
	if turns, err := f.store.ListTurns(t.Context(), "chat-a"); err != nil || !slices.Equal(turns, want) {
		t.Fatalf("turns = %+v, %v; want %+v", turns, err, want)
	}
	if n, err := f.store.CountUnsettled(t.Context(), "chat-a"); err != nil || n != 3 {
		t.Fatalf("unsettled = %d, %v; want the waiting two and the one being typed", n, err)
	}
	if chats, err := f.store.ListWaitingChats(t.Context()); err != nil || !slices.Equal(chats, []string{"chat-a"}) {
		t.Fatalf("waiting chats = %v, %v; want only chat-a, once", chats, err)
	}
}

func TestHeldReplyStore_AStoppedChatsRepliesMayNotWakeIt_Chat_AC534612(t *testing.T) {
	f := newHeldReplyFixture(t)
	for _, chat := range []string{"chat-a", "chat-b"} {
		if _, err := f.store.Create(t.Context(), domain.HeldReply{AgentSessionID: chat, Message: "wake up", ShouldWakeIfAsleep: true}); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}
	if err := f.store.MarkAsleep(t.Context(), "chat-a"); err != nil {
		t.Fatalf("MarkAsleep: %v", err)
	}
	for chat, mayWake := range map[string]bool{"chat-a": false, "chat-b": true} {
		held, err := f.store.ListByAgentSessionID(t.Context(), chat)
		if err != nil || len(held) != 1 || held[0].State != domain.HeldReplyWaiting || held[0].ShouldWakeIfAsleep != mayWake {
			t.Fatalf("%s = %+v, %v; want one waiting reply that may wake its chat: %v", chat, held, err, mayWake)
		}
	}
}

func TestHeldReplyStore_RepliesMoveToAReplacementInOrder_Chat_AC534613(t *testing.T) {
	f := newHeldReplyFixture(t)
	f.hold(t, "chat-a", "first")
	f.hold(t, "chat-a", "second")
	if err := f.store.UpdateChat(t.Context(), "chat-a", "chat-b"); err != nil {
		t.Fatalf("UpdateChat: %v", err)
	}
	f.hold(t, "chat-b", "third")
	if got := f.messages(t, "chat-b"); !slices.Equal(got, []string{"waiting:first", "waiting:second", "waiting:third"}) {
		t.Fatalf("replacement has %v", got)
	}
	if got := f.messages(t, "chat-a"); len(got) != 0 {
		t.Fatalf("the replaced chat still has %v", got)
	}
	if err := f.store.UpdateChat(t.Context(), "chat-b", "no-such-chat"); err == nil {
		t.Fatal("moving replies to a chat that does not exist succeeded")
	}
	if got := f.messages(t, "chat-b"); len(got) != 3 {
		t.Fatalf("a refused move left %v", got)
	}
}

func TestHeldReplyStore_RepliesMoveInTheWriteThatReplacesTheirChat_Chat_AC534613(t *testing.T) {
	f := newHeldReplyFixture(t)
	first := f.hold(t, "chat-a", "first")
	f.hold(t, "chat-a", "second")
	replace := func(id string) error {
		_, err := f.chats.Create(t.Context(), CreateAgentChatParams{SessionID: f.session, AgentSessionID: id, ReplacesAgentSessionID: "chat-a"})
		return err
	}
	if err := replace("chat-b"); err == nil {
		t.Fatal("a chat that exists was created again")
	}
	if got := f.messages(t, "chat-a"); len(got) != 2 {
		t.Fatalf("a refused replacement left %v", got)
	}
	if err := replace("chat-c"); err != nil {
		t.Fatalf("replace chat-a: %v", err)
	}
	if got := f.messages(t, "chat-c"); !slices.Equal(got, []string{"waiting:first", "waiting:second"}) {
		t.Fatalf("replacement has %v", got)
	}
	if got, err := f.store.DeleteWithdrawn(t.Context(), f.session, first); err != nil || got.Message != "first" {
		t.Fatalf("withdraw a reply that moved = %+v, %v; want it back", got, err)
	}
}

func TestHeldReplyStore_FilesOfUndeliveredRepliesExpire_Chat_AC534615(t *testing.T) {
	f := newHeldReplyFixture(t)
	ids := map[string]string{}
	for _, message := range []string{"waiting", "failed", "unconfirmed"} {
		id, err := f.store.Create(t.Context(), domain.HeldReply{AgentSessionID: "chat-a", Message: message, Attachments: []domain.HeldAttachment{{UploadID: message, Name: "a.png", Path: "/tmp/" + message}}})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		ids[message] = id
	}
	for _, state := range []domain.HeldReplyState{domain.HeldReplyFailed, domain.HeldReplyUnconfirmed} {
		if err := f.store.MarkUndelivered(t.Context(), ids[string(state)], state, "Not sent"); err != nil {
			t.Fatalf("MarkUndelivered: %v", err)
		}
	}
	expire := func(settledBefore time.Time, want ...string) {
		t.Helper()
		if err := f.store.MarkFilesExpired(t.Context(), settledBefore, ". Files gone"); err != nil {
			t.Fatalf("MarkFilesExpired: %v", err)
		}
		paths, err := f.store.ListFilePaths(t.Context())
		slices.Sort(paths)
		if err != nil || !slices.Equal(paths, want) {
			t.Fatalf("files = %v, %v; want %v", paths, err, want)
		}
	}
	expire(time.Now().Add(-time.Hour), "/tmp/failed", "/tmp/unconfirmed", "/tmp/waiting")
	expire(time.Now().Add(time.Hour), "/tmp/waiting")
	expire(time.Now().Add(time.Hour), "/tmp/waiting")
	for _, message := range []string{"failed", "unconfirmed"} {
		if r, err := f.store.Get(t.Context(), ids[message]); err != nil || r.Message != message || r.Reason != "Not sent. Files gone" {
			t.Fatalf("%s reply = %+v, %v; want its text, and once that the files are gone", message, r, err)
		}
	}
}

func TestHeldReplyStore_WithdrawalAndClaimExcludeEachOther_Chat_AC534605(t *testing.T) {
	f := newHeldReplyFixture(t)
	claimed, withdrawn := f.hold(t, "chat-a", "claimed"), f.hold(t, "chat-a", "withdrawn")

	if ok, err := f.store.MarkDelivering(t.Context(), claimed); err != nil || !ok {
		t.Fatalf("claim = %v, %v; want it taken", ok, err)
	}
	if _, err := f.store.DeleteWithdrawn(t.Context(), f.session, claimed); !errors.Is(err, domain.ErrHeldReplyDelivering) {
		t.Fatalf("withdraw while delivering = %v; want ErrHeldReplyDelivering", err)
	}
	if ok, err := f.store.MarkDelivering(t.Context(), claimed); err != nil || ok {
		t.Fatalf("second claim = %v, %v; want refused", ok, err)
	}

	if _, err := f.store.DeleteWithdrawn(t.Context(), "another-session", withdrawn); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("withdraw through another session = %v; want ErrNotFound", err)
	}
	got, err := f.store.DeleteWithdrawn(t.Context(), f.session, withdrawn)
	if err != nil || got.Message != "withdrawn" {
		t.Fatalf("withdraw = %+v, %v; want the reply back", got, err)
	}
	if ok, err := f.store.MarkDelivering(t.Context(), withdrawn); err != nil || ok {
		t.Fatalf("claim after withdrawal = %v, %v; want refused", ok, err)
	}
	if _, err := f.store.DeleteWithdrawn(t.Context(), f.session, withdrawn); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second withdrawal = %v; want ErrNotFound", err)
	}
}

func TestHeldReplyStore_InterruptedDeliveriesAreUnconfirmed_Chat_AC534604(t *testing.T) {
	f := newHeldReplyFixture(t)
	typing := f.hold(t, "chat-a", "typing")
	f.hold(t, "chat-a", "queued")
	if _, err := f.store.MarkDelivering(t.Context(), typing); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := f.store.MarkInterrupted(t.Context(), "restarted"); err != nil {
		t.Fatalf("MarkInterrupted: %v", err)
	}
	if got := f.messages(t, "chat-a"); !slices.Equal(got, []string{"unconfirmed:typing", "waiting:queued"}) {
		t.Fatalf("after a restart = %v", got)
	}
}

func TestHeldReplyStore_RepliesGoWithTheirChat_Chat_AC534609(t *testing.T) {
	tests := []struct {
		name   string
		remove func(f heldReplyFixture) error
		wantB  []string
	}{
		{name: "trashed chat", remove: func(f heldReplyFixture) error { return f.chats.MarkTrashed(context.Background(), "chat-a") }, wantB: []string{"waiting:other"}},
		{name: "deleted chat", remove: func(f heldReplyFixture) error { return f.chats.DeleteByAgentSessionID(context.Background(), "chat-a") }, wantB: []string{"waiting:other"}},
		{name: "archived session", remove: func(f heldReplyFixture) error { return f.sessions.MarkArchived(context.Background(), f.session) }},
		{name: "deleted session", remove: func(f heldReplyFixture) error { return f.sessions.Delete(context.Background(), f.session) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newHeldReplyFixture(t)
			f.hold(t, "chat-a", "gone")
			f.hold(t, "chat-b", "other")
			if err := tc.remove(f); err != nil {
				t.Fatalf("remove: %v", err)
			}
			if left := f.messages(t, "chat-a"); len(left) != 0 {
				t.Fatalf("chat-a still has %v", left)
			}
			if left := f.messages(t, "chat-b"); !slices.Equal(left, tc.wantB) {
				t.Fatalf("chat-b has %v, want %v", left, tc.wantB)
			}
			if _, err := f.store.Create(t.Context(), domain.HeldReply{AgentSessionID: "chat-a", Message: "late"}); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("holding for a chat that is gone = %v; want ErrNotFound", err)
			}
		})
	}
}
