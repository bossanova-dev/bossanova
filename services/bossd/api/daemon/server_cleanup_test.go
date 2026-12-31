package server

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	gitpkg "github.com/recurser/bossd/internal/adapter/git"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

func TestCleanupFailedCreateSessionDoesNotTrashBranchWithoutWorktree(t *testing.T) {
	ctx := context.Background()
	sessions := &cleanupSessionStore{
		sessions: map[string]*models.Session{
			"sess-1": {
				ID:         "sess-1",
				RepoID:     "repo-1",
				BranchName: "user-branch",
			},
		},
	}
	worktrees := &cleanupWorktreeManager{}
	s := &Server{
		repos: &cleanupRepoStore{
			repos: map[string]*models.Repo{
				"repo-1": {ID: "repo-1", LocalPath: "/repo"},
			},
		},
		sessions:  sessions,
		worktrees: worktrees,
	}

	s.cleanupFailedCreateSession(ctx, "sess-1", nil)

	if worktrees.reapLocalBranchesCalls != 0 {
		t.Fatalf("ReapLocalBranches calls = %d, want 0", worktrees.reapLocalBranchesCalls)
	}
	if worktrees.purgeCalls != 0 {
		t.Fatalf("PurgeWorktree calls = %d, want 0 without directory ownership", worktrees.purgeCalls)
	}
	if !sessions.deleted["sess-1"] {
		t.Fatal("session was not deleted")
	}
}

func TestCleanupFailedCreateSessionTrashesBranchWithWorktree(t *testing.T) {
	ctx := context.Background()
	created := time.Now().UTC()
	sessions := &cleanupSessionStore{
		sessions: map[string]*models.Session{
			"sess-1": {
				ID:                "sess-1",
				RepoID:            "repo-1",
				BranchName:        "owned-branch",
				WorktreePath:      "/worktrees/repo/owned-branch",
				WorktreeCreatedAt: &created,
				IsBranchCreated:   true,
			},
		},
	}
	worktrees := &cleanupWorktreeManager{}
	s := &Server{
		repos: &cleanupRepoStore{
			repos: map[string]*models.Repo{
				"repo-1": {ID: "repo-1", LocalPath: "/repo"},
			},
		},
		sessions:  sessions,
		worktrees: worktrees,
	}

	s.cleanupFailedCreateSession(ctx, "sess-1", nil)

	if worktrees.reapLocalBranchesCalls != 1 {
		t.Fatalf("ReapLocalBranches calls = %d, want 1", worktrees.reapLocalBranchesCalls)
	}
	if got, want := worktrees.repoPath, "/repo"; got != want {
		t.Fatalf("ReapLocalBranches repo path = %q, want %q", got, want)
	}
	if got, want := worktrees.branches[0], "owned-branch"; got != want {
		t.Fatalf("ReapLocalBranches branch = %q, want %q", got, want)
	}
	// The directory is also purged on the worktree-created path.
	if worktrees.purgeCalls != 1 {
		t.Fatalf("PurgeWorktree calls = %d, want 1", worktrees.purgeCalls)
	}
	if !sessions.deleted["sess-1"] {
		t.Fatal("session was not deleted")
	}
}

func TestEmptyTrashDispatchesReapLocalBranchesOncePerRepo(t *testing.T) {
	ctx := context.Background()
	sessions := &cleanupSessionStore{sessions: map[string]*models.Session{
		"one": {ID: "one", RepoID: "repo-1", BranchName: "shared", ArchivedAt: cleanupPtr(time.Now())},
		"two": {ID: "two", RepoID: "repo-1", BranchName: "shared", ArchivedAt: cleanupPtr(time.Now())},
	}}
	worktrees := &cleanupWorktreeManager{}
	s := &Server{
		repos: &cleanupRepoStore{repos: map[string]*models.Repo{
			"repo-1": {ID: "repo-1", LocalPath: "/repo"},
		}},
		sessions:  sessions,
		worktrees: worktrees,
	}

	resp, err := s.EmptyTrash(ctx, connect.NewRequest(&pb.EmptyTrashRequest{}))
	if err != nil {
		t.Fatalf("EmptyTrash: %v", err)
	}
	if got, want := resp.Msg.DeletedCount, int32(2); got != want {
		t.Fatalf("DeletedCount = %d, want %d", got, want)
	}
	if got, want := worktrees.reapLocalBranchesCalls, 1; got != want {
		t.Fatalf("ReapLocalBranches calls = %d, want %d", got, want)
	}
	if got, want := worktrees.branches, []string{"shared"}; !sameStrings(got, want) {
		t.Fatalf("ReapLocalBranches branches = %q, want %q", got, want)
	}
}

func TestRemoveSessionDispatchesReapLocalBranches(t *testing.T) {
	ctx := context.Background()
	sessions := &cleanupSessionStore{sessions: map[string]*models.Session{
		"sess-1": {ID: "sess-1", RepoID: "repo-1", BranchName: "session-branch"},
	}}
	worktrees := &cleanupWorktreeManager{}
	s := &Server{
		repos: &cleanupRepoStore{repos: map[string]*models.Repo{
			"repo-1": {ID: "repo-1", LocalPath: "/repo"},
		}},
		sessions:  sessions,
		worktrees: worktrees,
	}

	if _, err := s.RemoveSession(ctx, connect.NewRequest(&pb.RemoveSessionRequest{Id: "sess-1"})); err != nil {
		t.Fatalf("RemoveSession: %v", err)
	}
	if got, want := worktrees.reapLocalBranchesCalls, 1; got != want {
		t.Fatalf("ReapLocalBranches calls = %d, want %d", got, want)
	}
	if got, want := worktrees.branches, []string{"session-branch"}; !sameStrings(got, want) {
		t.Fatalf("ReapLocalBranches branches = %q, want %q", got, want)
	}
}

// TestRemovingASessionKeepsABranchAnotherSessionNames pins the guard behind
// the #3178 follow-up: two session rows can name one branch (a PR linked across
// sessions before link-pr refused it), and removing either must not delete the
// local ref the other still has, unpushed commits included. Archived rows count:
// they can be restored onto the branch.
func TestRemovingASessionKeepsABranchAnotherSessionNames(t *testing.T) {
	ctx := context.Background()
	newServer := func(sessions map[string]*models.Session) (*Server, *cleanupSessionStore, *cleanupWorktreeManager) {
		store := &cleanupSessionStore{sessions: sessions}
		worktrees := &cleanupWorktreeManager{}
		return &Server{
			repos:     &cleanupRepoStore{repos: map[string]*models.Repo{"repo-1": {ID: "repo-1", LocalPath: "/repo"}}},
			sessions:  store,
			worktrees: worktrees,
		}, store, worktrees
	}

	t.Run("remove session", func(t *testing.T) {
		s, store, worktrees := newServer(map[string]*models.Session{
			"sess-1": {ID: "sess-1", RepoID: "repo-1", BranchName: "shared"},
			"sess-2": {ID: "sess-2", RepoID: "repo-1", BranchName: "shared", ArchivedAt: cleanupPtr(time.Now())},
		})
		if _, err := s.RemoveSession(ctx, connect.NewRequest(&pb.RemoveSessionRequest{Id: "sess-1"})); err != nil {
			t.Fatalf("RemoveSession: %v", err)
		}
		if worktrees.reapLocalBranchesCalls != 0 {
			t.Fatalf("reaped %q, want the shared branch kept", worktrees.branches)
		}
		if !store.deleted["sess-1"] {
			t.Fatal("session row was not deleted")
		}
	})

	t.Run("empty trash", func(t *testing.T) {
		s, store, worktrees := newServer(map[string]*models.Session{
			"trashed": {ID: "trashed", RepoID: "repo-1", BranchName: "shared", ArchivedAt: cleanupPtr(time.Now())},
			"alone":   {ID: "alone", RepoID: "repo-1", BranchName: "only-mine", ArchivedAt: cleanupPtr(time.Now())},
			"live":    {ID: "live", RepoID: "repo-1", BranchName: "shared"},
		})
		if _, err := s.EmptyTrash(ctx, connect.NewRequest(&pb.EmptyTrashRequest{})); err != nil {
			t.Fatalf("EmptyTrash: %v", err)
		}
		if got, want := worktrees.branches, []string{"only-mine"}; !sameStrings(got, want) {
			t.Fatalf("reaped %q, want %q", got, want)
		}
		if !store.deleted["trashed"] || !store.deleted["alone"] || store.deleted["live"] {
			t.Fatalf("deleted rows = %v, want trashed and alone only", store.deleted)
		}
	})
}

// TestRemovingASessionKeepsEveryBranchWhenTheOwnerCheckFails pins the
// fail-safe in unsharedBranches: when the store cannot say which sessions still
// name a branch, no branch is deleted, because a skipped delete only leaves a
// branch behind while a wrong one takes another session's unpushed commits.
func TestRemovingASessionKeepsEveryBranchWhenTheOwnerCheckFails(t *testing.T) {
	ctx := context.Background()
	newServer := func(sessions map[string]*models.Session) (*Server, *cleanupSessionStore, *cleanupWorktreeManager) {
		store := &cleanupSessionStore{sessions: sessions, listErr: errors.New("database is locked")}
		worktrees := &cleanupWorktreeManager{}
		return &Server{
			repos:     &cleanupRepoStore{repos: map[string]*models.Repo{"repo-1": {ID: "repo-1", LocalPath: "/repo"}}},
			sessions:  store,
			worktrees: worktrees,
		}, store, worktrees
	}

	t.Run("remove session", func(t *testing.T) {
		s, store, worktrees := newServer(map[string]*models.Session{
			"sess-1": {ID: "sess-1", RepoID: "repo-1", BranchName: "mine"},
		})
		if _, err := s.RemoveSession(ctx, connect.NewRequest(&pb.RemoveSessionRequest{Id: "sess-1"})); err != nil {
			t.Fatalf("RemoveSession: %v", err)
		}
		if worktrees.reapLocalBranchesCalls != 0 {
			t.Fatalf("reaped %q, want every branch kept when the owner check fails", worktrees.branches)
		}
		if !store.deleted["sess-1"] {
			t.Fatal("session row was not deleted")
		}
	})

	t.Run("empty trash", func(t *testing.T) {
		s, store, worktrees := newServer(map[string]*models.Session{
			"a": {ID: "a", RepoID: "repo-1", BranchName: "branch-a", ArchivedAt: cleanupPtr(time.Now())},
			"b": {ID: "b", RepoID: "repo-1", BranchName: "branch-b", ArchivedAt: cleanupPtr(time.Now())},
		})
		if _, err := s.EmptyTrash(ctx, connect.NewRequest(&pb.EmptyTrashRequest{})); err != nil {
			t.Fatalf("EmptyTrash: %v", err)
		}
		if worktrees.reapLocalBranchesCalls != 0 {
			t.Fatalf("reaped %q, want every branch kept when the owner check fails", worktrees.branches)
		}
		if !store.deleted["a"] || !store.deleted["b"] {
			t.Fatalf("deleted rows = %v, want both trashed rows", store.deleted)
		}
	})
}

func cleanupPtr[T any](value T) *T { return &value }

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

type cleanupRepoStore struct {
	repos   map[string]*models.Repo
	deleted []string
}

func (s *cleanupRepoStore) Create(context.Context, db.CreateRepoParams) (*models.Repo, error) {
	panic("not used")
}
func (s *cleanupRepoStore) Get(_ context.Context, id string) (*models.Repo, error) {
	return s.repos[id], nil
}
func (s *cleanupRepoStore) GetByLocalPath(context.Context, string) (*models.Repo, error) {
	panic("not used")
}
func (s *cleanupRepoStore) GetByOriginURL(context.Context, string) (*models.Repo, error) {
	panic("not used")
}
func (s *cleanupRepoStore) List(context.Context) ([]*models.Repo, error) {
	var repos []*models.Repo
	for _, repo := range s.repos {
		repos = append(repos, repo)
	}
	slices.SortFunc(repos, func(a, b *models.Repo) int { return cmp.Compare(a.ID, b.ID) })
	return repos, nil
}
func (s *cleanupRepoStore) Update(context.Context, string, db.UpdateRepoParams) (*models.Repo, error) {
	panic("not used")
}
func (s *cleanupRepoStore) Delete(_ context.Context, id string) error {
	s.deleted = append(s.deleted, id)
	return nil
}

type cleanupSessionStore struct {
	sessions    map[string]*models.Session
	deleted     map[string]bool
	deleteCalls int
	listErr     error
	// archiveDeletes makes MarkArchived drop the row instead, standing in for
	// an archive that hard-deletes the session itself (zero-output finalize).
	archiveDeletes bool
}

func (s *cleanupSessionStore) Create(context.Context, db.CreateSessionParams) (*models.Session, error) {
	panic("not used")
}
func (s *cleanupSessionStore) Get(_ context.Context, id string) (*models.Session, error) {
	sess, ok := s.sessions[id]
	if !ok || s.deleted[id] {
		return nil, domain.ErrNotFound
	}
	return sess, nil
}
func (s *cleanupSessionStore) List(_ context.Context, repoID string) ([]*models.Session, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	var rows []*models.Session
	for _, sess := range s.sessions {
		if sess.RepoID == repoID && !s.deleted[sess.ID] {
			rows = append(rows, sess)
		}
	}
	return rows, nil
}
func (s *cleanupSessionStore) ListByState(context.Context, int) ([]*models.Session, error) {
	panic("not used")
}
func (s *cleanupSessionStore) ListByStates(context.Context, []int) ([]*models.Session, error) {
	panic("not used")
}
func (s *cleanupSessionStore) UpdateStateConditionalFrom(context.Context, string, int, []int) (bool, error) {
	panic("not used")
}
func (s *cleanupSessionStore) ListActive(context.Context, string) ([]*models.Session, error) {
	panic("not used")
}
func (s *cleanupSessionStore) ListActiveWithRepo(context.Context, string) ([]*db.SessionWithRepo, error) {
	panic("not used")
}
func (s *cleanupSessionStore) ListWithRepo(context.Context, string) ([]*db.SessionWithRepo, error) {
	panic("not used")
}
func (s *cleanupSessionStore) ListByRepoAndPR(context.Context, string, int) ([]*db.SessionWithRepo, error) {
	panic("not used")
}
func (s *cleanupSessionStore) ListArchived(context.Context, string) ([]*models.Session, error) {
	archived := make([]*models.Session, 0, len(s.sessions))
	for _, sess := range s.sessions {
		if sess.ArchivedAt != nil {
			archived = append(archived, sess)
		}
	}
	return archived, nil
}

// ListTmuxNames satisfies db.SessionStore (BOS-846). No test in this
// package drives the orphaned-tmux reaper, so an empty whitelist is correct.
func (s *cleanupSessionStore) ListTmuxNames(_ context.Context) ([]string, error) {
	return nil, nil
}

// SetListRanks satisfies db.SessionStore (BOS-1230). No test in this file
// exercises the manual list rank, so the stub is inert.
func (s *cleanupSessionStore) SetListRanks(_ context.Context, _ map[string]*int64) (int, error) {
	return 0, nil
}
func (s *cleanupSessionStore) Update(context.Context, string, db.UpdateSessionParams) (*models.Session, error) {
	panic("not used")
}
func (s *cleanupSessionStore) UpdateStateConditional(context.Context, string, int, int) (bool, error) {
	panic("not used")
}
func (s *cleanupSessionStore) SetTrackerIfUnlinked(context.Context, string, string, string, string) (bool, error) {
	panic("not used")
}
func (s *cleanupSessionStore) MarkArchived(_ context.Context, id string) error {
	sess, ok := s.sessions[id]
	if !ok || s.deleted[id] || sess.ArchivedAt != nil {
		return domain.ErrNotFound
	}
	if s.archiveDeletes {
		return s.Delete(context.Background(), id)
	}
	sess.ArchivedAt = cleanupPtr(time.Now())
	sess.ResurrectedAt = nil
	return nil
}
func (s *cleanupSessionStore) MarkResurrected(context.Context, string) (bool, error) {
	panic("not used")
}
func (s *cleanupSessionStore) SetResurrectedState(context.Context, string, int) (bool, error) {
	panic("not used")
}
func (s *cleanupSessionStore) SetFailedResurrectRolledBack(context.Context, string, time.Time, int, int) (bool, error) {
	panic("not used")
}
func (s *cleanupSessionStore) Delete(_ context.Context, id string) error {
	s.deleteCalls++
	if s.deleted == nil {
		s.deleted = map[string]bool{}
	}
	s.deleted[id] = true
	return nil
}
func (s *cleanupSessionStore) MarkOrphansArchived(context.Context) (int64, error) {
	panic("not used")
}
func (s *cleanupSessionStore) UpdateRepairDiagnostics(context.Context, db.UpdateRepairDiagnosticsParams) error {
	panic("not used")
}

func (s *cleanupSessionStore) UpdateRepairBlocked(context.Context, string, time.Time, string) error {
	panic("not used")
}

func (s *cleanupSessionStore) SetRepairAlertCleared(context.Context, string) error {
	return nil
}

type cleanupWorktreeManager struct {
	reapLocalBranchesCalls int
	repoPath               string
	branches               []string

	purgeCalls   int
	purgeBranch  string
	purgeRepoDir string
	// purgeErr stands in for a purge that never ran (a contended clone), the one
	// case the real manager reports back.
	purgeErr error

	archived []string
	// archiveErr fails Archive for the worktree path it is keyed by.
	archiveErr map[string]error
}

func (m *cleanupWorktreeManager) Create(context.Context, gitpkg.CreateOpts) (*gitpkg.CreateResult, error) {
	panic("not used")
}
func (m *cleanupWorktreeManager) CreateFromExistingBranch(context.Context, gitpkg.CreateFromExistingBranchOpts) (*gitpkg.CreateResult, error) {
	panic("not used")
}
func (m *cleanupWorktreeManager) Archive(_ context.Context, _, _, worktreePath string) error {
	if err := m.archiveErr[worktreePath]; err != nil {
		return err
	}
	m.archived = append(m.archived, worktreePath)
	return nil
}
func (m *cleanupWorktreeManager) Resurrect(context.Context, gitpkg.ResurrectOpts) (*gitpkg.ResurrectResult, error) {
	panic("not used")
}
func (m *cleanupWorktreeManager) ReapLocalBranches(_ context.Context, repoPath string, branches []string) error {
	m.reapLocalBranchesCalls++
	m.repoPath = repoPath
	m.branches = append([]string(nil), branches...)
	return nil
}
func (m *cleanupWorktreeManager) BranchHoldsUnsharedCommits(context.Context, string, string, []string) (bool, error) {
	return false, nil
}
func (m *cleanupWorktreeManager) PurgeWorktree(_ context.Context, repoPath, _, _, branch string) error {
	m.purgeCalls++
	m.purgeRepoDir = repoPath
	m.purgeBranch = branch
	return m.purgeErr
}
func (m *cleanupWorktreeManager) EmptyCommit(context.Context, string, string) error {
	panic("not used")
}
func (m *cleanupWorktreeManager) VerifyCurrentBranch(context.Context, string, string) error {
	panic("not used")
}
func (m *cleanupWorktreeManager) Push(context.Context, string, string) error {
	panic("not used")
}
func (m *cleanupWorktreeManager) PushWithLease(context.Context, string, string, string) (string, error) {
	panic("not used")
}
func (m *cleanupWorktreeManager) InjectPRNumbers(context.Context, string, string, int, string) error {
	panic("not used")
}
func (m *cleanupWorktreeManager) VerifyPushedBranchAheadOfBase(context.Context, string, string, string, gitpkg.VerifyPushedBranchAheadOfBaseOpts) (*gitpkg.BranchVerification, error) {
	panic("not used")
}
func (m *cleanupWorktreeManager) Status(context.Context, string) (string, error) {
	panic("not used")
}
func (m *cleanupWorktreeManager) CommitSubjects(context.Context, string, string) ([]string, error) {
	return nil, nil
}

func (m *cleanupWorktreeManager) HasDiffAgainstBase(context.Context, string, string, string) (bool, error) {
	return true, nil
}

func (m *cleanupWorktreeManager) LatestCommitSubject(context.Context, string) (string, error) {
	panic("not used")
}
func (m *cleanupWorktreeManager) BranchDebugSnapshot(context.Context, string, string, string) (*gitpkg.BranchDebugSnapshot, error) {
	panic("not used")
}
func (m *cleanupWorktreeManager) Clone(context.Context, string, string) error {
	panic("not used")
}
func (m *cleanupWorktreeManager) DetectOriginURL(context.Context, string) (string, error) {
	panic("not used")
}
func (m *cleanupWorktreeManager) IsGitRepo(context.Context, string) bool {
	panic("not used")
}
func (m *cleanupWorktreeManager) DetectDefaultBranch(context.Context, string) (string, error) {
	panic("not used")
}
func (m *cleanupWorktreeManager) SyncBaseBranch(context.Context, string, string) error {
	panic("not used")
}
func (m *cleanupWorktreeManager) RetryDeferredBaseSyncs(context.Context) {
	panic("not used")
}
func (m *cleanupWorktreeManager) IsAncestor(context.Context, string, string, string) (bool, error) {
	panic("not used")
}
func (m *cleanupWorktreeManager) CountMergeCommits(context.Context, string, string, string) (int, error) {
	panic("not used")
}
func (m *cleanupWorktreeManager) DeleteLocalBranch(context.Context, string, string) error {
	panic("not used")
}
func (m *cleanupWorktreeManager) BranchSafeToDelete(context.Context, string, string, string) (bool, error) {
	panic("not used")
}
func (m *cleanupWorktreeManager) FetchBase(context.Context, string, string) error {
	panic("not used")
}
func (m *cleanupWorktreeManager) MergeLocalBranch(context.Context, string, string, string, string) error {
	panic("not used")
}

func (m *cleanupWorktreeManager) CountBehindBase(context.Context, string, string, string) (int, error) {
	panic("not used")
}

func (m *cleanupWorktreeManager) RebaseOntoBaseAndPush(context.Context, string, string, string) (*gitpkg.RebaseResult, error) {
	panic("not used")
}

func (*cleanupSessionStore) SetDismissedAlert(context.Context, string, string, time.Time) error {
	return nil
}

func (s *cleanupSessionStore) SetTrackerRank(context.Context, string, string, *string, models.TrackerRank) (bool, error) {
	return false, nil
}
