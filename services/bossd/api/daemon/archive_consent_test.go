package server

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/archiverefusal"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"

	"github.com/recurser/bossd/internal/adapter/setupscript"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/status"
)

func (w autoArchiveWorld) git(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = w.worktree
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// requestArchive is the daemon's ArchiveSession RPC, what every person and
// agent reaches.
func (w autoArchiveWorld) requestArchive(shouldDiscardFiles, shouldForce bool) (*pb.ArchiveSessionResponse, error) {
	resp, err := w.server.ArchiveSession(context.Background(), connect.NewRequest(&pb.ArchiveSessionRequest{
		Id: w.id, ShouldDiscardFiles: shouldDiscardFiles, ShouldForce: shouldForce,
	}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func expectRefusal(t *testing.T, err error, hold pb.AutoArchiveHold, sentence string) {
	t.Helper()
	if err == nil {
		t.Fatal("archive ran, want a refusal")
	}
	if code := connect.CodeOf(err); code != connect.CodeFailedPrecondition {
		t.Fatalf("code = %v, want failed precondition: %v", code, err)
	}
	gotHold, gotSentence, ok := archiverefusal.From(err)
	if !ok {
		t.Fatalf("error carries no refusal detail: %v", err)
	}
	if gotHold != hold || gotSentence != sentence {
		t.Fatalf("refusal = %v %q, want %v %q", gotHold, gotSentence, hold, sentence)
	}
}

func TestRequestedArchiveAsksBeforeDeletingFiles_Sessions_AC309001(t *testing.T) {
	cases := []struct {
		name     string
		prepare  func(t *testing.T, w autoArchiveWorld)
		hold     pb.AutoArchiveHold
		sentence string
	}{
		{
			name: "untracked file",
			prepare: func(t *testing.T, w autoArchiveWorld) {
				writeAutoArchiveFile(t, w.worktree, "notes.txt", "days of work\n")
			},
			hold:     pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES,
			sentence: "Archiving would permanently delete files that are not in git, including notes.txt.",
		},
		{
			name: "ignored hand-written file",
			prepare: func(t *testing.T, w autoArchiveWorld) {
				writeAutoArchiveFile(t, w.worktree, ".claude/scratch/notes.md", "days of work\n")
			},
			hold:     pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES,
			sentence: "Archiving would permanently delete files that are not in git, including .claude/scratch/notes.md.",
		},
		{
			name: "tracked change",
			prepare: func(t *testing.T, w autoArchiveWorld) {
				writeAutoArchiveFile(t, w.worktree, ".gitignore", "changed\n")
			},
			hold:     pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_UNCOMMITTED_CHANGES,
			sentence: "Archiving would permanently delete uncommitted changes, including .gitignore.",
		},
		{
			name: "commit on a detached HEAD",
			prepare: func(t *testing.T, w autoArchiveWorld) {
				w.git(t, "checkout", "--detach")
				w.git(t, "commit", "--allow-empty", "-m", "only HEAD has this")
			},
			hold:     pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_UNPUSHED_COMMITS,
			sentence: "Archiving would permanently delete commits that are not on any branch.",
		},
		{
			name: "worktree git cannot read",
			prepare: func(t *testing.T, w autoArchiveWorld) {
				if err := os.Remove(filepath.Join(w.worktree, ".git")); err != nil {
					t.Fatal(err)
				}
			},
			hold:     pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_CHECK_FAILED,
			sentence: "Could not check which files archiving would permanently delete.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newAutoArchiveWorld(t)
			tc.prepare(t, w)

			_, err := w.requestArchive(false, false)
			expectRefusal(t, err, tc.hold, tc.sentence)
			// Refusing changes nothing: no archive, no recorded hold.
			w.expectKept(t, models.AutoArchiveHoldNone)

			resp, err := w.requestArchive(true, false)
			if err != nil || resp.GetIsDeferred() {
				t.Fatalf("consented archive = %+v, %v", resp, err)
			}
			w.expectArchived(t)
		})
	}
}

func TestRequestedArchiveOfAWorktreeWithNothingToLoseDoesNotAsk_Sessions_AC309002(t *testing.T) {
	cases := map[string]func(t *testing.T, w autoArchiveWorld){
		"clean": func(*testing.T, autoArchiveWorld) {},
		"commit only the session branch holds": func(t *testing.T, w autoArchiveWorld) {
			writeAutoArchiveFile(t, w.worktree, "work.txt", "unpushed\n")
			w.git(t, "add", "work.txt")
			w.git(t, "commit", "-m", "unpushed")
		},
		"build output": func(t *testing.T, w autoArchiveWorld) {
			writeAutoArchiveFile(t, w.worktree, "node_modules/pkg/index.js", "x\n")
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			w := newAutoArchiveWorld(t)
			prepare(t, w)
			resp, err := w.requestArchive(false, false)
			if err != nil || resp.GetIsDeferred() {
				t.Fatalf("archive = %+v, %v", resp, err)
			}
			w.expectArchived(t)
		})
	}
}

// A requested archive reads the repository's settings as an automatic one does,
// so bossd's own scripts and the project's deletable paths do not ask.
func TestRequestedArchiveSkipsBossdScriptsAndDeletablePaths_Sessions_AC309002(t *testing.T) {
	w := newAutoArchiveWorld(t)
	ctx := context.Background()
	setup, serve := "echo ready", "echo serve"
	setupSetting, serveSetting := &setup, &serve
	repo, err := w.repos.Update(ctx, w.session(t).RepoID, db.UpdateRepoParams{SetupScript: &setupSetting, ServeScript: &serveSetting})
	if err != nil {
		t.Fatalf("store the scripts: %v", err)
	}
	// The default branch says archiving may delete generated/.
	writeAutoArchiveFile(t, repo.LocalPath, ".boss-project.json", `{"version":1,"project":"demo",`+
		`"repo":{"originUrl":"https://github.com/acme/demo"},"archive":{"deletablePaths":["generated"]}}`)
	for _, args := range [][]string{{"add", ".boss-project.json"}, {"commit", "-m", "project config"}, {"push", "origin", "main"}} {
		autoArchiveWorld{worktree: repo.LocalPath}.git(t, args...)
	}
	writeAutoArchiveFile(t, repo.LocalPath, ".git/info/exclude", "generated/\n*.local.md\n")
	// No record of the writes, so only the stored settings mark these as bossd's.
	writeAutoArchiveFile(t, w.worktree, ".boss/setup.sh", setupscript.LegacyScriptBody(setup))
	writeAutoArchiveFile(t, w.worktree, ".boss/serve.sh", setupscript.LegacyScriptBody(serve))
	writeAutoArchiveFile(t, w.worktree, "generated/client.json", "{}\n")

	writeAutoArchiveFile(t, w.worktree, "notes.local.md", "days of work\n")
	_, err = w.requestArchive(false, false)
	expectRefusal(t, err, pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES,
		"Archiving would permanently delete files that are not in git, including notes.local.md.")
	w.expectKept(t, models.AutoArchiveHoldNone)

	if err := os.Remove(filepath.Join(w.worktree, "notes.local.md")); err != nil {
		t.Fatal(err)
	}
	resp, err := w.requestArchive(false, false)
	if err != nil || resp.GetIsDeferred() {
		t.Fatalf("archive = %+v, %v", resp, err)
	}
	w.expectArchived(t)
}

// stopRecorder is an agent runner with one running agent, recording its stops.
type stopRecorder struct {
	agent.NoopRunner
	stops []string
}

func (r *stopRecorder) IsRunningByAgent(string, string) bool { return true }

func (r *stopRecorder) StopByAgent(_ context.Context, _, id string) error {
	r.stops = append(r.stops, id)
	return nil
}

func TestRefusedArchiveStopsNothing_Sessions_AC309003(t *testing.T) {
	runner := &stopRecorder{}
	w := newArchiveWorld(t, runner, nil)
	chat := "chat-running"
	running := &chat
	if _, err := w.sessions.Update(context.Background(), w.id, db.UpdateSessionParams{AgentSessionID: &running}); err != nil {
		t.Fatalf("set agent session: %v", err)
	}
	writeAutoArchiveFile(t, w.worktree, "notes.txt", "days of work\n")

	// --force means "do not wait for a busy chat", not "delete the files".
	for _, shouldForce := range []bool{false, true} {
		if _, err := w.requestArchive(false, shouldForce); err == nil {
			t.Fatalf("force=%v: archive ran", shouldForce)
		}
	}
	if len(runner.stops) != 0 {
		t.Fatalf("stopped %v for a refused archive", runner.stops)
	}
	w.expectKept(t, models.AutoArchiveHoldNone)

	if _, err := w.requestArchive(true, true); err != nil {
		t.Fatalf("consented archive: %v", err)
	}
	if len(runner.stops) != 1 {
		t.Fatalf("stops = %v, want the running agent", runner.stops)
	}
	w.expectArchived(t)
}

// busyArchiveWorld is an archive world whose one chat is mid-turn.
func busyArchiveWorld(t *testing.T) (autoArchiveWorld, *status.Tracker, *status.DisplayTracker) {
	t.Helper()
	tracker, display := status.NewTracker(), status.NewDisplayTracker()
	w := newArchiveWorld(t, agent.NoopRunner{}, func(config *Config) {
		config.ChatStatus, config.DisplayTracker = tracker, display
	})
	if _, err := w.server.agentChats.(db.AgentChatStore).Create(context.Background(),
		db.CreateAgentChatParams{SessionID: w.id, AgentSessionID: "chat-busy", Title: "chat"}); err != nil {
		t.Fatalf("create chat: %v", err)
	}
	tracker.Update("chat-busy", pb.ChatStatus_CHAT_STATUS_WORKING, time.Now())
	return w, tracker, display
}

// A request that would be refused is refused while the chat is still busy,
// rather than accepted and dropped later.
func TestBusySessionWithFilesIsRefusedAtOnce_Sessions_AC309001(t *testing.T) {
	w, _, display := busyArchiveWorld(t)
	writeAutoArchiveFile(t, w.worktree, "notes.txt", "days of work\n")

	_, err := w.requestArchive(false, false)
	expectRefusal(t, err, pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES,
		"Archiving would permanently delete files that are not in git, including notes.txt.")
	if w.server.archiveDeferrer.has(w.id) {
		t.Fatal("a refused archive was left pending")
	}
	if entry := display.Get(w.id); entry != nil && entry.Archiving {
		t.Fatal("a refused archive shows as archiving")
	}
}

// An agent's detached self-archive has nobody reading its error, so the refusal
// also shows on the session.
func TestRefusedSelfArchiveShowsWhy_Sessions_AC309004(t *testing.T) {
	w, _, _ := busyArchiveWorld(t)
	writeAutoArchiveFile(t, w.worktree, "notes.txt", "days of work\n")
	_, err := w.server.RequestArchive(context.Background(), w.id, ArchiveRequest{RequesterAgentSessionID: "chat-busy"})
	expectRefusal(t, err, pb.AutoArchiveHold_AUTO_ARCHIVE_HOLD_LOCAL_FILES,
		"Archiving would permanently delete files that are not in git, including notes.txt.")
	w.expectKept(t, models.AutoArchiveHoldLocalFiles)
}

func TestDeferredArchiveThatGainsAFileIsHeld_Sessions_AC309004(t *testing.T) {
	ctx := context.Background()
	for _, requester := range []string{"", "chat-busy"} {
		t.Run("requester="+requester, func(t *testing.T) {
			w, tracker, display := busyArchiveWorld(t)
			// Accepted long enough ago that an idle reading taken now settles
			// the requester too.
			accepted := time.Now().Add(-requesterSettle - time.Second)
			w.server.archiveDeferrer.now = func() time.Time { return accepted }
			out, err := w.server.RequestArchive(ctx, w.id, ArchiveRequest{RequesterAgentSessionID: requester})
			if err != nil || !out.Pending {
				t.Fatalf("request = %+v, %v, want pending", out, err)
			}
			writeAutoArchiveFile(t, w.worktree, "notes.txt", "written while waiting\n")

			tracker.Update("chat-busy", pb.ChatStatus_CHAT_STATUS_IDLE, time.Now())
			w.server.archiveDeferrer.now = time.Now
			fired := make(chan (<-chan struct{}), 1)
			w.server.archiveDeferrer.sweep(ctx, func(_ string, done <-chan struct{}) { fired <- done })
			select {
			case done := <-fired:
				<-done
			default:
				t.Fatal("the pending archive did not run")
			}

			w.expectKept(t, models.AutoArchiveHoldLocalFiles)
			if entry := display.Get(w.id); entry != nil && entry.Archiving {
				t.Fatal("a held archive shows as archiving")
			}
			// The automatic rules leave the reason up while it is still true.
			if !w.server.KeepsArchiveHold(ctx, w.id) {
				t.Fatal("the hold would be cleared with the file still there")
			}
			if err := os.Remove(filepath.Join(w.worktree, "notes.txt")); err != nil {
				t.Fatal(err)
			}
			if w.server.KeepsArchiveHold(ctx, w.id) {
				t.Fatal("the hold outlives the file")
			}
		})
	}
}

func TestDeferredArchiveWithConsentDeletes_Sessions_AC309004(t *testing.T) {
	ctx := context.Background()
	w, tracker, _ := busyArchiveWorld(t)
	writeAutoArchiveFile(t, w.worktree, "notes.txt", "days of work\n")
	out, err := w.server.RequestArchive(ctx, w.id, ArchiveRequest{DiscardFiles: true})
	if err != nil || !out.Pending {
		t.Fatalf("request = %+v, %v, want pending", out, err)
	}
	// A second request without consent neither refuses nor withdraws it.
	if out, err := w.server.RequestArchive(ctx, w.id, ArchiveRequest{}); err != nil || !out.Pending {
		t.Fatalf("second request = %+v, %v, want pending", out, err)
	}
	tracker.Update("chat-busy", pb.ChatStatus_CHAT_STATUS_IDLE, time.Now())
	fired := make(chan (<-chan struct{}), 1)
	w.server.archiveDeferrer.sweep(ctx, func(_ string, done <-chan struct{}) { fired <- done })
	<-<-fired
	w.expectArchived(t)
}

func TestArchiveRefusalNamesNoFileItCannotPrint_Sessions_AC309008(t *testing.T) {
	w := newAutoArchiveWorld(t)
	writeAutoArchiveFile(t, w.worktree, "a\nb.txt", "x\n")
	_, err := w.requestArchive(false, false)
	var refused *connect.Error
	if !errors.As(err, &refused) || strings.Contains(refused.Message(), "\n") {
		t.Fatalf("refusal = %v", err)
	}
}
