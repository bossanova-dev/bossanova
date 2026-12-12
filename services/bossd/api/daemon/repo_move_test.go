package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/rs/zerolog"

	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/session/checkpolicy"
)

func moveFixtureGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	base := []string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main", "-c", "worktree.useRelativePaths=false"}
	cmd := exec.Command("git", append(base, args...)...)
	cmd.WaitDelay = time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
}

func newMoveFixtureCheckout(t *testing.T, path, origin string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o750); err != nil {
		t.Fatal(err)
	}
	moveFixtureGit(t, path, "init", "-q")
	if origin != "" {
		moveFixtureGit(t, path, "remote", "add", "origin", origin)
	}
	moveFixtureGit(t, path, "commit", "-q", "--allow-empty", "-m", "fixture")
}

type moveFixture struct {
	server   *Server
	repos    *db.SQLiteRepoStore
	sessions *db.SQLiteSessionStore
	base     string
	repoID   string
	oldPath  string
	worktree string
	inPlace  string
	linked   string
}

const moveFixtureOrigin = "https://github.com/acme/widget.git"

// newMoveFixture registers <base>/old with a linked worktree session and an
// in-place session, then moves the checkout to <base>/new and leaves <base>/old
// as a symlink to it, the state a user is in after mv plus ln -s.
func newMoveFixture(t *testing.T) *moveFixture {
	t.Helper()
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &moveFixture{base: base, oldPath: filepath.Join(base, "old"), worktree: filepath.Join(base, "wt")}
	newMoveFixtureCheckout(t, f.oldPath, "git@github.com:acme/widget.git")
	moveFixtureGit(t, f.oldPath, "worktree", "add", "-q", "-b", "feature", f.worktree)

	sqlDB := setupServerTestDB(t)
	f.repos = db.NewRepoStore(sqlDB)
	f.sessions = db.NewSessionStore(sqlDB)
	repo, err := f.repos.Create(ctx, db.CreateRepoParams{
		DisplayName: "widget", LocalPath: f.oldPath, OriginURL: moveFixtureOrigin,
		DefaultBaseBranch: "main", WorktreeBaseDir: base,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.repoID = repo.ID
	for _, wt := range []string{f.worktree, f.oldPath} {
		sess, err := f.sessions.Create(ctx, db.CreateSessionParams{RepoID: repo.ID, Title: "s", WorktreePath: wt, BranchName: "feature", BaseBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		if wt == f.oldPath {
			f.inPlace = sess.ID
		} else {
			f.linked = sess.ID
		}
	}
	if err := os.Rename(f.oldPath, filepath.Join(base, "new")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "new"), f.oldPath); err != nil {
		t.Fatal(err)
	}
	f.server = New(Config{Repos: f.repos, Sessions: f.sessions})
	return f
}

func (f *moveFixture) move(path string) (*pb.MoveRepoResponse, error) {
	resp, err := f.server.MoveRepo(context.Background(), connect.NewRequest(&pb.MoveRepoRequest{Id: f.repoID, LocalPath: path}))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func (f *moveFixture) archive(t *testing.T, sessionID string) {
	t.Helper()
	archivedAt := time.Now().UTC().Format(time.RFC3339)
	archived := &archivedAt
	if _, err := f.sessions.Update(context.Background(), sessionID, db.UpdateSessionParams{ArchivedAt: &archived}); err != nil {
		t.Fatal(err)
	}
}

func (f *moveFixture) storedPath(t *testing.T) string {
	t.Helper()
	repo, err := f.repos.Get(context.Background(), f.repoID)
	if err != nil {
		t.Fatal(err)
	}
	return repo.LocalPath
}

func TestMoveRepo_Repos_AC298401(t *testing.T) {
	t.Run("re-points the repo and repairs its worktree", func(t *testing.T) {
		f := newMoveFixture(t)
		newPath := filepath.Join(f.base, "new")

		resp, err := f.move(newPath + "/")
		if err != nil {
			t.Fatalf("MoveRepo: %v", err)
		}
		if resp.GetPreviousLocalPath() != f.oldPath || resp.GetRepo().GetLocalPath() != newPath {
			t.Fatalf("response previous=%q path=%q, want %q and %q", resp.GetPreviousLocalPath(), resp.GetRepo().GetLocalPath(), f.oldPath, newPath)
		}
		if got := f.storedPath(t); got != newPath {
			t.Fatalf("stored local_path = %q, want %q", got, newPath)
		}
		if strings.Join(resp.GetRepairedWorktreePaths(), ",") != f.worktree || len(resp.GetFailedWorktreeRepairs()) != 0 {
			t.Fatalf("repaired = %v failed = %v, want only %s repaired", resp.GetRepairedWorktreePaths(), resp.GetFailedWorktreeRepairs(), f.worktree)
		}
		if strings.Join(resp.GetRepointedSessionIds(), ",") != f.inPlace {
			t.Fatalf("repointed sessions = %v, want only the in-place session %s", resp.GetRepointedSessionIds(), f.inPlace)
		}
		sess, err := f.sessions.Get(context.Background(), f.inPlace)
		if err != nil || sess.WorktreePath != newPath {
			t.Fatalf("in-place session worktree = %v (err %v), want %s", sess, err, newPath)
		}

		if err := os.Remove(f.oldPath); err != nil {
			t.Fatal(err)
		}
		moveFixtureGit(t, f.worktree, "status", "--short")

		again, err := f.move(newPath)
		if err != nil {
			t.Fatalf("re-run MoveRepo: %v", err)
		}
		if again.GetPreviousLocalPath() != newPath || len(again.GetRepairedWorktreePaths())+len(again.GetRepointedSessionIds()) != 0 {
			t.Fatalf("re-run = %+v, want an unchanged path and nothing to repair", again)
		}
	})

	t.Run("rejects a path it cannot move to", func(t *testing.T) {
		f := newMoveFixture(t)
		newPath := filepath.Join(f.base, "new")
		otherOrigin := filepath.Join(f.base, "other-origin")
		newMoveFixtureCheckout(t, otherOrigin, "git@github.com:acme/other.git")
		owned := filepath.Join(f.base, "owned")
		newMoveFixtureCheckout(t, owned, "git@github.com:acme/widget.git")
		if _, err := f.repos.Create(context.Background(), db.CreateRepoParams{
			DisplayName: "clone", LocalPath: owned, OriginURL: "https://gitlab.com/acme/widget.git", DefaultBaseBranch: "main", WorktreeBaseDir: f.base,
		}); err != nil {
			t.Fatal(err)
		}
		clone := filepath.Join(f.base, "clone")
		newMoveFixtureCheckout(t, clone, "git@github.com:acme/widget.git")
		plain := filepath.Join(f.base, "plain")
		if err := os.Mkdir(plain, 0o750); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(f.base, "file")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(newPath, "sub"), 0o750); err != nil {
			t.Fatal(err)
		}

		for _, tc := range []struct {
			name string
			id   string
			path string
			want connect.Code
		}{
			{"relative path", f.repoID, "new", connect.CodeInvalidArgument},
			{"empty path", f.repoID, "", connect.CodeInvalidArgument},
			{"unknown repo", "nope", newPath, connect.CodeNotFound},
			{"missing directory", f.repoID, filepath.Join(f.base, "missing"), connect.CodeFailedPrecondition},
			{"a file", f.repoID, file, connect.CodeFailedPrecondition},
			{"not a git checkout", f.repoID, plain, connect.CodeFailedPrecondition},
			{"subdirectory of the checkout", f.repoID, filepath.Join(newPath, "sub"), connect.CodeFailedPrecondition},
			{"linked worktree", f.repoID, f.worktree, connect.CodeFailedPrecondition},
			{"different origin", f.repoID, otherOrigin, connect.CodeFailedPrecondition},
			{"path another repo owns", f.repoID, owned, connect.CodeAlreadyExists},
			{"another clone without the sessions' worktrees", f.repoID, clone, connect.CodeFailedPrecondition},
		} {
			resp, err := f.server.MoveRepo(context.Background(), connect.NewRequest(&pb.MoveRepoRequest{Id: tc.id, LocalPath: tc.path}))
			if connect.CodeOf(err) != tc.want {
				t.Errorf("%s: MoveRepo = %v, %v; want code %v", tc.name, resp, err, tc.want)
			}
		}
		if got := f.storedPath(t); got != f.oldPath {
			t.Fatalf("stored local_path = %q after rejected moves, want %q", got, f.oldPath)
		}
		sess, err := f.sessions.Get(context.Background(), f.inPlace)
		if err != nil || sess.WorktreePath != f.oldPath {
			t.Fatalf("in-place session worktree = %v (err %v), want it untouched", sess, err)
		}
	})

	t.Run("refuses another clone while the original checkout has live worktrees", func(t *testing.T) {
		f := newMoveFixture(t)
		f.archive(t, f.linked)
		moveFixtureGit(t, f.oldPath, "worktree", "remove", f.worktree)
		moveFixtureGit(t, f.oldPath, "worktree", "add", "-q", "-b", "agent", filepath.Join(f.base, "agent"))
		clone := filepath.Join(f.base, "clone")
		newMoveFixtureCheckout(t, clone, "git@github.com:acme/widget.git")

		if _, err := f.move(clone); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("MoveRepo = %v, want code %v", err, connect.CodeFailedPrecondition)
		}
		if got := f.storedPath(t); got != f.oldPath {
			t.Fatalf("stored local_path = %q after a refused move, want %q", got, f.oldPath)
		}
	})

	t.Run("moves to another clone once the original checkout has no live worktrees", func(t *testing.T) {
		f := newMoveFixture(t)
		f.archive(t, f.linked)
		moveFixtureGit(t, f.oldPath, "worktree", "add", "-q", "-b", "agent", filepath.Join(f.base, "agent"))
		for _, wt := range []string{f.worktree, filepath.Join(f.base, "agent")} {
			if err := os.RemoveAll(wt); err != nil {
				t.Fatal(err)
			}
		}
		clone := filepath.Join(f.base, "clone")
		newMoveFixtureCheckout(t, clone, "git@github.com:acme/widget.git")

		if _, err := f.move(clone); err != nil {
			t.Fatalf("MoveRepo: %v", err)
		}
		if got := f.storedPath(t); got != clone {
			t.Fatalf("stored local_path = %q, want %q", got, clone)
		}
	})

	t.Run("required checks resolve at the new path without waiting for the cache", func(t *testing.T) {
		f := newMoveFixture(t)
		newPath := filepath.Join(f.base, "new")
		if err := os.WriteFile(filepath.Join(newPath, ".boss-skills.json"), []byte(`{"ci":{"required":{"checks":["go-test"]}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		policy := checkpolicy.New(f.repos, zerolog.Nop())
		f.server.SetRequiredChecks(policy)
		ctx := context.Background()
		if got := policy.RequiredChecks(ctx, "acme/widget").Names; !slices.Equal(got, []string{"go-test"}) {
			t.Fatalf("before the move: required checks = %v, want [go-test]", got)
		}

		if _, err := f.move(newPath); err != nil {
			t.Fatalf("MoveRepo: %v", err)
		}
		if err := os.Remove(f.oldPath); err != nil {
			t.Fatal(err)
		}
		if got := policy.RequiredChecks(ctx, "acme/widget").Names; !slices.Equal(got, []string{"go-test"}) {
			t.Fatalf("after the move: required checks = %v, want [go-test]", got)
		}
	})
}
