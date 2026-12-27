package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/callback"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/resume"
	"github.com/recurser/bossd/internal/session"
)

func heldReplyWorld(t *testing.T) (*sql.DB, upstreamTargets) {
	t.Helper()
	database := dbtest.New(t)
	targets := upstreamTargets{repos: db.NewRepoStore(database), sessions: db.NewSessionStore(database), chats: db.NewAgentChatStore(database)}
	repo, err := targets.repos.Create(t.Context(), db.CreateRepoParams{DisplayName: "demo", LocalPath: t.TempDir(), OriginURL: "https://github.com/test/repo.git", DefaultBaseBranch: "main", WorktreeBaseDir: t.TempDir()})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	sess, err := targets.sessions.Create(t.Context(), db.CreateSessionParams{RepoID: repo.ID, Title: "work", WorktreePath: t.TempDir(), BranchName: "work", BaseBranch: "main"})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, err := targets.chats.Create(t.Context(), db.CreateAgentChatParams{SessionID: sess.ID, AgentSessionID: "agent-1", AgentName: "claude"}); err != nil {
		t.Fatalf("create chat: %v", err)
	}
	return database, targets
}

func TestCloudContext_RefusesForGoodOnlyWhatIsDecided_Chat_AC534610(t *testing.T) {
	database, targets := heldReplyWorld(t)
	path := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("BOSS_SETTINGS_PATH", path)
	use := func(mode string) {
		t.Helper()
		if err := config.SaveTo(path, config.Settings{CloudControl: mode}); err != nil {
			t.Fatal(err)
		}
	}
	cloudContext := broadcastCloudContext(targets, upstream.NewCloudControlPolicy(zerolog.Nop()))

	use("full")
	ctx, err := cloudContext(t.Context(), "agent-1")
	if err != nil || !domain.IsCloudCommand(ctx) {
		t.Fatalf("cloud control on: %v, want a cloud command", err)
	}
	use("read-only")
	if _, err := cloudContext(t.Context(), "agent-1"); !errors.Is(err, domain.ErrCloudTarget) {
		t.Fatalf("cloud control off: %v, want ErrCloudTarget", err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cloudContext(t.Context(), "agent-1"); err == nil || errors.Is(err, domain.ErrCloudTarget) {
		t.Fatalf("unreadable settings: %v, want an undecided error", err)
	}
	use("full")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := cloudContext(cancelled, "agent-1"); err == nil || errors.Is(err, domain.ErrCloudTarget) {
		t.Fatalf("cancelled: %v, want an undecided error", err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := cloudContext(t.Context(), "agent-1"); err == nil || errors.Is(err, domain.ErrCloudTarget) {
		t.Fatalf("unreadable database: %v, want an undecided error", err)
	}
}

func TestHeldReplyFiles_LetsGoOfAnUndeliveredReplysFiles_Chat_AC534615(t *testing.T) {
	database, _ := heldReplyWorld(t)
	w := &daemonWiring{heldReplies: db.NewHeldReplyStore(database)}
	hold := func(name string) string {
		id, err := w.heldReplies.Create(t.Context(), domain.HeldReply{AgentSessionID: "agent-1", Message: name, Attachments: []domain.HeldAttachment{{UploadID: name, Name: name, Path: "/tmp/" + name}}})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		return id
	}
	settle := func(id string, ago time.Duration) {
		if err := w.heldReplies.MarkUndelivered(t.Context(), id, domain.HeldReplyFailed, "Not sent"); err != nil {
			t.Fatalf("MarkUndelivered: %v", err)
		}
		settledAt := time.Now().Add(-ago).UTC().Format("2006-01-02T15:04:05.000Z")
		if _, err := database.ExecContext(t.Context(), `UPDATE held_replies SET updated_at = ? WHERE id = ?`, settledAt, id); err != nil {
			t.Fatalf("backdate: %v", err)
		}
	}
	old, recent := hold("old"), hold("recent")
	hold("waiting")
	settle(old, 8*24*time.Hour)
	settle(recent, 6*24*time.Hour)

	paths, err := w.heldReplyFiles()
	slices.Sort(paths)
	if err != nil || !slices.Equal(paths, []string{"/tmp/recent", "/tmp/waiting"}) {
		t.Fatalf("files to keep = %v, %v; want those of the recent and the waiting reply", paths, err)
	}
	if reply, err := w.heldReplies.Get(t.Context(), old); err != nil || reply.Message != "old" || reply.Reason == "Not sent" {
		t.Fatalf("old reply = %+v, %v; want its text, and a reason that says its files are gone", reply, err)
	}
}

func TestDeliverCallbackMessageMarksABusyChat_Chat_AC534614(t *testing.T) {
	busy := connect.NewError(connect.CodeFailedPrecondition, session.ErrChatBusy)
	if err := deliverCallbackMessage(t.Context(), sendChatMessageStub{err: busy}, "chat-1", "message"); !errors.Is(err, callback.ErrChatBusy) {
		t.Fatalf("deliverCallbackMessage() error = %v, want it marked callback.ErrChatBusy", err)
	}
}

func TestDeliverResumeMessageMarksABusyChat_Chat_AC534614(t *testing.T) {
	busy := connect.NewError(connect.CodeFailedPrecondition, session.ErrChatBusy)
	if err := deliverResumeMessage(t.Context(), sendChatMessageStub{err: busy}, "chat-1", "message"); !errors.Is(err, resume.ErrChatBusy) {
		t.Fatalf("deliverResumeMessage() error = %v, want it marked resume.ErrChatBusy", err)
	}
	if err := deliverResumeMessage(t.Context(), sendChatMessageStub{err: errors.New("unavailable")}, "chat-1", "message"); err == nil || errors.Is(err, resume.ErrChatBusy) {
		t.Fatalf("deliverResumeMessage() error = %v, want an unmarked failure", err)
	}
}
