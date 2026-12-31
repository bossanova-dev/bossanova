package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"

	"github.com/recurser/bossalib/models"
	"github.com/rs/zerolog"

	gitpkg "github.com/recurser/bossd/internal/adapter/git"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/session"
)

type autoArchiveWorld struct {
	server   *Server
	repos    db.RepoStore
	sessions db.SessionStore
	id       string
	worktree string
}

// newAutoArchiveWorld is a real server over a real database, lifecycle and git
// repository, holding one session whose branch is pushed.
func newAutoArchiveWorld(t *testing.T) autoArchiveWorld {
	t.Helper()
	return newArchiveWorld(t, agent.NoopRunner{}, nil)
}

// newArchiveWorld is newAutoArchiveWorld with the agent runner and the rest of
// the server config chosen by the test.
func newArchiveWorld(t *testing.T, runner agent.RoutingRunner, configure func(*Config)) autoArchiveWorld {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	origin, repoPath, base := filepath.Join(root, "origin.git"), filepath.Join(root, "repo"), filepath.Join(root, "worktrees")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git(root, "init", "--bare", "-b", "main", origin)
	git(root, "init", "-b", "main", repoPath)
	for _, kv := range [][2]string{{"user.email", "test@example.com"}, {"user.name", "Test"}, {"commit.gpgsign", "false"}} {
		git(repoPath, "config", kv[0], kv[1])
	}
	writeAutoArchiveFile(t, repoPath, ".gitignore", "node_modules/\n*.log\n")
	git(repoPath, "add", ".gitignore")
	git(repoPath, "commit", "-m", "init")
	git(repoPath, "remote", "add", "origin", origin)
	git(repoPath, "push", "-u", "origin", "main")

	database := dbtest.New(t)
	repos, sessions, chats := db.NewRepoStore(database), db.NewSessionStore(database), db.NewAgentChatStore(database)
	repo, err := repos.Create(ctx, db.CreateRepoParams{
		DisplayName: "demo", LocalPath: repoPath, OriginURL: origin, DefaultBaseBranch: "main", WorktreeBaseDir: base,
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	worktree := filepath.Join(gitpkg.WorktreeRepoBase(base, "demo"), "work")
	git(repoPath, "worktree", "add", "-b", "work", worktree)
	sess, err := sessions.Create(ctx, db.CreateSessionParams{
		RepoID: repo.ID, Title: "merged work", WorktreePath: worktree, BranchName: "work", BaseBranch: "main",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	worktrees := gitpkg.NewManager(zerolog.Nop())
	lifecycle := session.NewLifecycle(sessions, repos, chats, db.NewCronJobStore(database),
		worktrees, runner, nil, nil, zerolog.Nop())
	config := Config{
		Sessions: sessions, Repos: repos, AgentChats: chats, Lifecycle: lifecycle, Worktrees: worktrees,
		AutoArchiveRecords: db.NewAutoArchiveStore(database), FindUnsavedWork: gitpkg.FindUnsavedWork, Logger: zerolog.Nop(),
	}
	if configure != nil {
		configure(&config)
	}
	server := New(config)
	server.SetHumanTasks(db.NewHumanTaskStore(database))
	return autoArchiveWorld{server: server, repos: repos, sessions: sessions, id: sess.ID, worktree: worktree}
}

func writeAutoArchiveFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (w autoArchiveWorld) session(t *testing.T) *models.Session {
	t.Helper()
	sess, err := w.sessions.Get(context.Background(), w.id)
	if err != nil && sess == nil {
		t.Fatalf("get session: %v", err)
	}
	return sess
}

func (w autoArchiveWorld) expectKept(t *testing.T, hold models.AutoArchiveHold) {
	t.Helper()
	sess := w.session(t)
	if sess.ArchivedAt != nil {
		t.Fatal("session was archived")
	}
	if sess.AutoArchiveHold != hold {
		t.Fatalf("hold = %q, want %q", sess.AutoArchiveHold, hold)
	}
	if _, err := os.Stat(w.worktree); err != nil {
		t.Fatalf("worktree: %v", err)
	}
}

func (w autoArchiveWorld) expectArchived(t *testing.T) {
	t.Helper()
	sess := w.session(t)
	if sess.ArchivedAt == nil {
		t.Fatalf("session was not archived; hold = %q", sess.AutoArchiveHold)
	}
	if sess.AutoArchiveHold != models.AutoArchiveHoldNone {
		t.Fatalf("hold = %q, want none after the archive", sess.AutoArchiveHold)
	}
	if _, err := os.Stat(w.worktree); !os.IsNotExist(err) {
		t.Fatalf("worktree still there: %v", err)
	}
}

// Archive-after-merge and every other automatic archiver come in through
// RequestArchiveAutomatic.
func TestAutomaticArchiveKeepsAnUncommittedNotesFolder_Sessions_AC306324(t *testing.T) {
	w := newAutoArchiveWorld(t)
	ctx := context.Background()
	writeAutoArchiveFile(t, w.worktree, ".claude/scratch/notes.md", "days of work\n")
	var logged strings.Builder
	w.server.logger = zerolog.New(&logged).Level(zerolog.InfoLevel)
	if err := w.server.RequestArchiveAutomatic(ctx, w.id); err != nil {
		t.Fatalf("RequestArchiveAutomatic: %v", err)
	}
	w.expectKept(t, models.AutoArchiveHoldLocalFiles)
	// The log names the file, not just the new folder it is in.
	if !strings.Contains(logged.String(), ".claude/scratch/notes.md") {
		t.Fatalf("log does not name the file: %s", logged.String())
	}

	// Once the files are gone the next request archives: nothing is skipped
	// for good.
	if err := os.RemoveAll(filepath.Join(w.worktree, ".claude")); err != nil {
		t.Fatal(err)
	}
	if err := w.server.RequestArchiveAutomatic(ctx, w.id); err != nil {
		t.Fatalf("RequestArchiveAutomatic: %v", err)
	}
	w.expectArchived(t)
}

func TestAutomaticArchiveRemovesAWorktreeWithOnlyNodeModules_Sessions_AC306324(t *testing.T) {
	w := newAutoArchiveWorld(t)
	writeAutoArchiveFile(t, w.worktree, "node_modules/pkg/index.js", "x\n")
	if err := w.server.RequestArchiveAutomatic(context.Background(), w.id); err != nil {
		t.Fatalf("RequestArchiveAutomatic: %v", err)
	}
	w.expectArchived(t)
}

// The session was merged before the daemon closed such questions by itself.
func TestAutomaticArchiveClosesTheQuestionAboutAMergedPullRequest_HumanTasks_AC568702(t *testing.T) {
	w := newAutoArchiveWorld(t)
	if _, err := w.server.agentChats.Create(t.Context(), db.CreateAgentChatParams{SessionID: w.id, AgentSessionID: "asker"}); err != nil {
		t.Fatalf("create chat: %v", err)
	}
	if _, _, err := w.server.humanTasks.Create(t.Context(), domain.CreateHumanTaskParams{AgentSessionID: "asker", Title: "Review and approve PR #12"}); err != nil {
		t.Fatalf("create task: %v", err)
	}
	number, merged := 12, int(machine.Merged)
	numberPtr := &number
	if _, err := w.sessions.Update(t.Context(), w.id, db.UpdateSessionParams{PRNumber: &numberPtr, State: &merged}); err != nil {
		t.Fatalf("update session: %v", err)
	}
	if err := w.server.RequestArchiveAutomatic(t.Context(), w.id); err != nil {
		t.Fatalf("RequestArchiveAutomatic: %v", err)
	}
	w.expectArchived(t)
}

func TestAutomaticArchiveKeepsAWorktreeItCannotCheck_Sessions_AC306324(t *testing.T) {
	w := newAutoArchiveWorld(t)
	// Without its .git file git cannot answer for the directory, and the
	// manual archive would delete it outright.
	if err := os.Remove(filepath.Join(w.worktree, ".git")); err != nil {
		t.Fatal(err)
	}
	if err := w.server.RequestArchiveAutomatic(context.Background(), w.id); err != nil {
		t.Fatalf("RequestArchiveAutomatic: %v", err)
	}
	w.expectKept(t, models.AutoArchiveHoldCheckFailed)
}

// bossd writes a shell-string setup script into the worktree itself, so that
// copy must not hold the merged session it was written for.
func TestArchiveAfterMergeArchivesAWorktreeHoldingTheSetupScript_Sessions_AC306324(t *testing.T) {
	w := newAutoArchiveWorld(t)
	ctx := context.Background()
	sess := w.session(t)
	script, isOn := "echo ready", true
	repo, err := w.repos.Update(ctx, sess.RepoID, db.UpdateRepoParams{
		SetupScript: &[]*string{&script}[0], ShouldArchiveSessionsAfterMerge: &isOn,
	})
	if err != nil {
		t.Fatalf("set up repo: %v", err)
	}
	created, err := gitpkg.NewManager(zerolog.Nop()).Create(ctx, gitpkg.CreateOpts{
		RepoPath: repo.LocalPath, BaseBranch: "main", WorktreeBaseDir: repo.WorktreeBaseDir, RepoName: "demo",
		Title: "setup", BranchName: "setup", SetupScript: repo.SetupScript,
	})
	if err != nil || created.SetupErr != nil {
		t.Fatalf("create worktree: %v, %v", err, created)
	}
	w.worktree = created.WorktreePath
	if _, err := os.Stat(filepath.Join(w.worktree, ".boss", "setup.sh")); err != nil {
		t.Fatalf("the setup script was not written: %v", err)
	}
	merged, number := int(machine.Merged), &[]int{7}[0]
	if _, err := w.sessions.Update(ctx, w.id, db.UpdateSessionParams{
		WorktreePath: &created.WorktreePath, BranchName: &created.BranchName, State: &merged, PRNumber: &number,
	}); err != nil {
		t.Fatalf("merge the session: %v", err)
	}

	var archives []<-chan struct{}
	resolver := session.NewPRAssociationResolver(w.sessions, w.repos, nil, zerolog.Nop()).
		WithArchiver(session.ArchiverFunc(w.server.RequestArchiveAutomatic), func(_ string, done <-chan struct{}) {
			archives = append(archives, done)
		})
	if _, err := resolver.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if len(archives) != 1 {
		t.Fatalf("archives started = %d, want 1", len(archives))
	}
	<-archives[0]
	w.expectArchived(t)
}

// What git ignores is deleted with the worktree, hand-written or not.
func TestAutomaticArchiveDeletesIgnoredFiles_Sessions_AC306324(t *testing.T) {
	w := newAutoArchiveWorld(t)
	writeAutoArchiveFile(t, w.worktree, "agent.log", "left lying around\n")
	writeAutoArchiveFile(t, w.worktree, "node_modules/pkg/index.js", "x\n")
	if err := w.server.RequestArchiveAutomatic(context.Background(), w.id); err != nil {
		t.Fatalf("RequestArchiveAutomatic: %v", err)
	}
	w.expectArchived(t)
}

// A person can still archive a held session by hand.
func TestManualArchiveOverridesTheHold_Sessions_AC306324(t *testing.T) {
	w := newAutoArchiveWorld(t)
	ctx := context.Background()
	writeAutoArchiveFile(t, w.worktree, ".claude/scratch/notes.md", "days of work\n")
	if err := w.server.RequestArchiveAutomatic(ctx, w.id); err != nil {
		t.Fatalf("RequestArchiveAutomatic: %v", err)
	}
	w.expectKept(t, models.AutoArchiveHoldLocalFiles)
	outcome, err := w.server.RequestArchive(ctx, w.id, ArchiveRequest{DiscardFiles: true})
	if err != nil || !outcome.Archived {
		t.Fatalf("manual archive = %+v, %v", outcome, err)
	}
	w.expectArchived(t)
}

// A squash merge that deletes the branch leaves the commits on no remote ref;
// the provider's PR head is what says they are published.
func TestAutomaticArchiveTrustsAPRHeadTheRemoteDropped_Sessions_AC306324(t *testing.T) {
	w := newAutoArchiveWorld(t)
	ctx := context.Background()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", w.worktree}, args...)...).Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	writeAutoArchiveFile(t, w.worktree, "work.txt", "squashed\n")
	git("add", "work.txt")
	git("commit", "-m", "work")
	prNumber := 7
	number := &prNumber
	if _, err := w.sessions.Update(ctx, w.id, db.UpdateSessionParams{PRNumber: &number}); err != nil {
		t.Fatalf("set PR: %v", err)
	}
	provider := &headProvider{head: "0000000000000000000000000000000000000000"}
	w.server.provider = provider

	for range 2 {
		if err := w.server.RequestArchiveAutomatic(ctx, w.id); err != nil {
			t.Fatalf("RequestArchiveAutomatic: %v", err)
		}
		w.expectKept(t, models.AutoArchiveHoldUnpushedCommits)
	}
	if provider.reads != 1 {
		t.Fatalf("provider reads = %d, want 1 while the session is held", provider.reads)
	}

	provider.head = git("rev-parse", "HEAD")
	w.server.publishedHeadReads.Clear()
	if err := w.server.RequestArchiveAutomatic(ctx, w.id); err != nil {
		t.Fatalf("RequestArchiveAutomatic: %v", err)
	}
	w.expectArchived(t)
}

type headProvider struct {
	vcs.Provider
	head  string
	reads int
}

func (p *headProvider) GetPRStatus(context.Context, string, int) (*vcs.PRStatus, error) {
	p.reads++
	return &vcs.PRStatus{State: vcs.PRStateMerged, HeadSHA: p.head}, nil
}

// An unattended removal records why it kept a session. The automatic rules,
// which drop the reasons they no longer want, leave that one shown while the
// work is there.
func TestAnUnattendedRemovalsReasonStaysWhileTheWorkDoes_Sessions_AC309103(t *testing.T) {
	w := newAutoArchiveWorld(t)
	ctx := context.Background()
	records, ok := w.server.autoArchiveRecords.(*db.SQLiteAutoArchiveStore)
	if !ok {
		t.Fatalf("records = %T", w.server.autoArchiveRecords)
	}
	writeAutoArchiveFile(t, w.worktree, ".claude/scratch/notes.md", "days of work\n")
	if _, err := records.SetRemovalHold(ctx, w.id, models.AutoArchiveHoldLocalFiles); err != nil {
		t.Fatalf("SetRemovalHold: %v", err)
	}
	if !w.server.KeepsArchiveHold(ctx, w.id) {
		t.Fatal("reason dropped while the file is there")
	}
	w.expectKept(t, models.AutoArchiveHoldLocalFiles)

	if err := os.RemoveAll(filepath.Join(w.worktree, ".claude")); err != nil {
		t.Fatal(err)
	}
	if w.server.KeepsArchiveHold(ctx, w.id) {
		t.Fatal("reason kept after the file went")
	}
	// Clearing it forgets the removal, so a later rule's reason is the rule's.
	if _, err := records.SetHold(ctx, w.id, models.AutoArchiveHoldNone); err != nil {
		t.Fatalf("SetHold: %v", err)
	}
	if w.session(t).IsRemovalHeld {
		t.Fatal("session still reads as held by a removal")
	}
}
