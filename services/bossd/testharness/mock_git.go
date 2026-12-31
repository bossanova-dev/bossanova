package testharness

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	gitpkg "github.com/recurser/bossd/internal/adapter/git"
)

var _ gitpkg.WorktreeManager = (*MockWorktreeManager)(nil)

// MockWorktreeManager is a mock WorktreeManager that records calls and
// returns configurable results without touching the filesystem.
type MockWorktreeManager struct {
	mu sync.Mutex

	CreateCalls                   []gitpkg.CreateOpts
	CreateFromExistingBranchCalls []gitpkg.CreateFromExistingBranchOpts
	CloneCalls                    []cloneCall
	ArchiveCalls                  []string
	ResurrectCalls                []gitpkg.ResurrectOpts
	PushCalls                     []pushCall
	VerifyPushedBranchCalls       []verifyPushedBranchCall
	ReapLocalBranchesCalls        []reapLocalBranchesCall
	PurgeWorktreeCalls            []purgeWorktreeCall
	DeleteLocalBranchCalls        []string
	RemoteBranchExistsCalls       []remoteBranchProbeCall
	RemoteBranches                map[string]bool
	RemoteBranchExistsErr         error

	// DeleteLocalBranchErr is returned by DeleteLocalBranch when non-nil.
	DeleteLocalBranchErr error
	// PurgeWorktreeErr is returned by PurgeWorktree when non-nil, standing in
	// for the one case the real manager reports: a purge that never ran because
	// the shared clone was busy. Callers must then skip the branch reap.
	PurgeWorktreeErr error
	// BranchSafeToDeleteResult is returned by BranchSafeToDelete when
	// BranchSafeToDeleteFn is nil (default false).
	BranchSafeToDeleteResult bool
	// BranchSafeToDeleteFn overrides BranchSafeToDelete when set.
	BranchSafeToDeleteFn func(ctx context.Context, repoPath, branchTip, baseBranch string) (bool, error)

	// ResurrectFunc overrides the default Resurrect behavior when set. It is
	// the seam the BOS-984 resurrect-streaming tests drive: a setup script that
	// outlives the client deadline, and a setup script that fails.
	ResurrectFunc func(ctx context.Context, opts gitpkg.ResurrectOpts) (*gitpkg.ResurrectResult, error)

	// CreateFunc overrides the default Create behavior when set.
	CreateFunc func(ctx context.Context, opts gitpkg.CreateOpts) (*gitpkg.CreateResult, error)

	// CreateFromExistingBranchFunc overrides the default CreateFromExistingBranch behavior when set.
	CreateFromExistingBranchFunc func(ctx context.Context, opts gitpkg.CreateFromExistingBranchOpts) (*gitpkg.CreateResult, error)

	// CloneFunc overrides the default Clone behavior when set.
	CloneFunc func(ctx context.Context, cloneURL, localPath string) error

	// PushFunc overrides the default Push behavior when set.
	PushFunc func(ctx context.Context, worktreePath, branch string) error

	// PushWithLeaseFunc overrides the default PushWithLease behavior when set.
	PushWithLeaseFunc func(ctx context.Context, worktreePath, branch, expectedRemoteSHA string) (string, error)

	// InjectPRNumbersCalls records every InjectPRNumbers invocation so cron
	// finalize tests can assert the tag-injection step ran with the right PR.
	InjectPRNumbersCalls []injectPRNumbersCall
	// InjectPRNumbersFunc overrides the default InjectPRNumbers behavior when set.
	InjectPRNumbersFunc func(ctx context.Context, worktreePath, branch string, prNumber int, baseRef string) error

	// VerifyPushedBranchAheadOfBaseFunc overrides the default verification behavior when set.
	VerifyPushedBranchAheadOfBaseFunc func(ctx context.Context, worktreePath, branch, baseBranch string, opts gitpkg.VerifyPushedBranchAheadOfBaseOpts) (*gitpkg.BranchVerification, error)

	// StatusFunc overrides the default Status behavior when set.
	StatusFunc func(ctx context.Context, worktreePath string) (string, error)

	// LatestCommitSubjectFunc overrides the default LatestCommitSubject behavior when set.
	LatestCommitSubjectFunc func(ctx context.Context, worktreePath string) (string, error)

	// CommitSubjectsFunc overrides the default CommitSubjects behavior when set.
	CommitSubjectsFunc func(ctx context.Context, worktreePath, baseRef string) ([]string, error)

	// HasDiffAgainstBaseFunc overrides HasDiffAgainstBase when set. The
	// default is (true, nil) — "the branch has a diff" — so finalize's
	// BOS-591 mark-ready backstop stays transparent to every existing test.
	HasDiffAgainstBaseFunc func(ctx context.Context, worktreePath, baseRef string) (bool, error)

	// DetectOriginURLResult is returned by DetectOriginURL.
	DetectOriginURLResult string

	// MergeLocalBranchCalls records every invocation so tests can verify the
	// local-only merge path of MergeSession.
	MergeLocalBranchCalls []mergeLocalCall
	// MergeLocalBranchErr is returned by MergeLocalBranch when non-nil.
	MergeLocalBranchErr error

	// IsAncestorFn overrides the default IsAncestor behavior (always true)
	// so tests can simulate verification failures (merge commit not on
	// origin/<base>, the madverts-core regression case).
	IsAncestorFn func(ctx context.Context, localPath, ref, target string) (bool, error)

	// FetchBaseErr is returned by FetchBase when non-nil. Used to simulate
	// network failures during post-merge verification.
	FetchBaseErr error

	// SyncBaseBranchErr is returned by SyncBaseBranch when non-nil. Used to
	// assert the merge paths tolerate a deferred (or failed) local sync.
	SyncBaseBranchErr error
	// RetryDeferredBaseSyncsCalls counts RetryDeferredBaseSyncs invocations.
	RetryDeferredBaseSyncsCalls int

	// CountBehindBaseCalls records every CountBehindBase invocation so
	// keep-current sweep tests can assert which branches were even considered.
	CountBehindBaseCalls []behindBaseCall
	// CountBehindBaseErr is returned by CountBehindBase when non-nil.
	CountBehindBaseErr error
	// behindByBranch maps branch name to the behind count CountBehindBase
	// reports; unset branches report 0 (up to date). Set via SetBehindBase.
	behindByBranch map[string]int

	// RebaseOntoBaseAndPushCalls records every RebaseOntoBaseAndPush invocation.
	RebaseOntoBaseAndPushCalls []rebaseOntoBaseAndPushCall
	// RebaseOntoBaseAndPushErr is returned by RebaseOntoBaseAndPush when non-nil — set it to
	// gitpkg.ErrRebaseConflict to exercise the sweep's conflict-skip branch.
	RebaseOntoBaseAndPushErr error

	// createErrorOnCall maps 1-indexed Create call numbers to errors.
	// When the call counter matches, the next Create returns this error
	// and the entry is consumed.
	createErrorOnCall map[int]error
	// pushError is returned by the next Push call when set, then cleared.
	pushError error
}

// mergeLocalCall records a single invocation of MergeLocalBranch. Tracked
// under mu so server and orchestrator goroutines can't race.
type mergeLocalCall struct {
	LocalPath string
	Base      string
	Head      string
	Strategy  string
}

// behindBaseCall records a single CountBehindBase invocation.
type behindBaseCall struct {
	WorktreePath string
	Branch       string
	Base         string
}

// rebaseOntoBaseAndPushCall records a single RebaseOntoBaseAndPush invocation.
type rebaseOntoBaseAndPushCall struct {
	WorktreePath string
	Branch       string
	Base         string
}

type cloneCall struct {
	CloneURL  string
	LocalPath string
}

type pushCall struct {
	WorktreePath      string
	Branch            string
	ExpectedRemoteSHA string
}

type injectPRNumbersCall struct {
	WorktreePath string
	Branch       string
	PRNumber     int
	BaseRef      string
}

type verifyPushedBranchCall struct {
	WorktreePath string
	Branch       string
	BaseBranch   string
	SkipFetch    bool
}

type reapLocalBranchesCall struct {
	RepoPath string
	Branches []string
}

type purgeWorktreeCall struct {
	RepoPath        string
	RepoName        string
	WorktreeBaseDir string
	Branch          string
}

// NewMockWorktreeManager creates a mock worktree manager with sensible defaults.
func NewMockWorktreeManager() *MockWorktreeManager {
	return &MockWorktreeManager{
		DetectOriginURLResult: "https://github.com/test/repo.git",
		RemoteBranches:        map[string]bool{"main": true, "dev": true},
	}
}

func (m *MockWorktreeManager) Create(ctx context.Context, opts gitpkg.CreateOpts) (*gitpkg.CreateResult, error) {
	m.mu.Lock()
	m.CreateCalls = append(m.CreateCalls, opts)
	callNum := len(m.CreateCalls)
	injectedErr, hasInjected := m.createErrorOnCall[callNum]
	if hasInjected {
		delete(m.createErrorOnCall, callNum)
	}
	m.mu.Unlock()

	if hasInjected {
		return nil, injectedErr
	}

	// Real `git worktree add ... origin/<base>` fails with an unhelpful
	// "invalid reference" error when BaseBranch is empty. Reject here so
	// tests catch any caller that forgets to populate it (e.g. the original
	// cron-scheduler bug where `Repos.Get(...).DefaultBaseBranch` was
	// never consulted).
	if opts.BaseBranch == "" {
		return nil, fmt.Errorf("MockWorktreeManager.Create: BaseBranch is empty (the real git command would fail with 'invalid reference: origin/')")
	}

	if m.CreateFunc != nil {
		return m.CreateFunc(ctx, opts)
	}

	// Match the real worktree manager: an explicit branch name wins, otherwise
	// derive one from the title.
	branch := opts.BranchName
	if branch == "" {
		branch = sanitize(opts.Title)
	}
	path := fmt.Sprintf("/tmp/worktrees/%s/%s", sanitize(opts.RepoName), branch)
	// Materialise on disk so callers that stat the path (spawnChatTmux) work.
	_ = os.MkdirAll(path, 0o750)
	return &gitpkg.CreateResult{
		WorktreePath: path,
		BranchName:   branch,
	}, nil
}

// SetCreateError causes the next Create call to return err. After firing
// once it is cleared, so subsequent Create calls fall through to the
// default behavior (or CreateFunc if set).
func (m *MockWorktreeManager) SetCreateError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.createErrorOnCall == nil {
		m.createErrorOnCall = make(map[int]error)
	}
	m.createErrorOnCall[len(m.CreateCalls)+1] = err
}

// SetCreateErrorOnCall causes the Nth Create call (1-indexed, counted across
// the lifetime of the mock) to return err. Use 1 to fail the very next call.
func (m *MockWorktreeManager) SetCreateErrorOnCall(n int, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.createErrorOnCall == nil {
		m.createErrorOnCall = make(map[int]error)
	}
	m.createErrorOnCall[n] = err
}

func (m *MockWorktreeManager) Clone(ctx context.Context, cloneURL, localPath string) error {
	m.mu.Lock()
	m.CloneCalls = append(m.CloneCalls, cloneCall{CloneURL: cloneURL, LocalPath: localPath})
	m.mu.Unlock()

	if m.CloneFunc != nil {
		return m.CloneFunc(ctx, cloneURL, localPath)
	}
	return nil
}

func (m *MockWorktreeManager) Archive(ctx context.Context, repoName, worktreeBaseDir, worktreePath string) error {
	m.mu.Lock()
	m.ArchiveCalls = append(m.ArchiveCalls, worktreePath)
	m.mu.Unlock()
	return nil
}

func (m *MockWorktreeManager) Resurrect(ctx context.Context, opts gitpkg.ResurrectOpts) (*gitpkg.ResurrectResult, error) {
	m.mu.Lock()
	m.ResurrectCalls = append(m.ResurrectCalls, opts)
	fn := m.ResurrectFunc
	m.mu.Unlock()
	if fn != nil {
		return fn(ctx, opts)
	}
	return &gitpkg.ResurrectResult{}, nil
}

func (m *MockWorktreeManager) ReapLocalBranches(ctx context.Context, repoPath string, branches []string) error {
	m.mu.Lock()
	m.ReapLocalBranchesCalls = append(m.ReapLocalBranchesCalls, reapLocalBranchesCall{RepoPath: repoPath, Branches: branches})
	m.mu.Unlock()
	return nil
}

// DeleteLocalBranchCalls records each branch passed to DeleteLocalBranch so
// archive-gating tests can assert the local-only delete ran.
func (m *MockWorktreeManager) DeleteLocalBranch(_ context.Context, _, branch string) error {
	m.mu.Lock()
	m.DeleteLocalBranchCalls = append(m.DeleteLocalBranchCalls, branch)
	err := m.DeleteLocalBranchErr
	m.mu.Unlock()
	return err
}

// BranchHoldsUnsharedCommits reports that no branch holds a commit of its own.
func (m *MockWorktreeManager) BranchHoldsUnsharedCommits(context.Context, string, string, []string) (bool, error) {
	return false, nil
}

// BranchSafeToDelete returns BranchSafeToDeleteResult (default false) unless
// BranchSafeToDeleteFn is set.
func (m *MockWorktreeManager) BranchSafeToDelete(ctx context.Context, repoPath, branchTip, baseBranch string) (bool, error) {
	m.mu.Lock()
	fn := m.BranchSafeToDeleteFn
	result := m.BranchSafeToDeleteResult
	m.mu.Unlock()
	if fn != nil {
		return fn(ctx, repoPath, branchTip, baseBranch)
	}
	return result, nil
}

func (m *MockWorktreeManager) PurgeWorktree(_ context.Context, repoPath, repoName, worktreeBaseDir, branch string) error {
	m.mu.Lock()
	m.PurgeWorktreeCalls = append(m.PurgeWorktreeCalls, purgeWorktreeCall{
		RepoPath:        repoPath,
		RepoName:        repoName,
		WorktreeBaseDir: worktreeBaseDir,
		Branch:          branch,
	})
	err := m.PurgeWorktreeErr
	m.mu.Unlock()
	return err
}

func (m *MockWorktreeManager) EmptyCommit(_ context.Context, _, _ string) error {
	return nil
}

func (m *MockWorktreeManager) VerifyCurrentBranch(_ context.Context, _, _ string) error {
	return nil
}

func (m *MockWorktreeManager) Push(ctx context.Context, worktreePath, branch string) error {
	m.mu.Lock()
	m.PushCalls = append(m.PushCalls, pushCall{WorktreePath: worktreePath, Branch: branch})
	injectedErr := m.pushError
	m.pushError = nil
	m.mu.Unlock()

	if injectedErr != nil {
		return injectedErr
	}
	if m.PushFunc != nil {
		return m.PushFunc(ctx, worktreePath, branch)
	}
	return nil
}

func (m *MockWorktreeManager) PushWithLease(ctx context.Context, worktreePath, branch, expectedRemoteSHA string) (string, error) {
	if expectedRemoteSHA == "" {
		return "", fmt.Errorf("expected remote SHA is required")
	}

	m.mu.Lock()
	m.PushCalls = append(m.PushCalls, pushCall{
		WorktreePath:      worktreePath,
		Branch:            branch,
		ExpectedRemoteSHA: expectedRemoteSHA,
	})
	injectedErr := m.pushError
	m.pushError = nil
	override := m.PushWithLeaseFunc
	m.mu.Unlock()

	if injectedErr != nil {
		return "", injectedErr
	}
	if override != nil {
		return override(ctx, worktreePath, branch, expectedRemoteSHA)
	}
	return "pushed-head-sha", nil
}

func (m *MockWorktreeManager) InjectPRNumbers(ctx context.Context, worktreePath, branch string, prNumber int, baseRef string) error {
	m.mu.Lock()
	m.InjectPRNumbersCalls = append(m.InjectPRNumbersCalls, injectPRNumbersCall{
		WorktreePath: worktreePath,
		Branch:       branch,
		PRNumber:     prNumber,
		BaseRef:      baseRef,
	})
	override := m.InjectPRNumbersFunc
	m.mu.Unlock()

	if override != nil {
		return override(ctx, worktreePath, branch, prNumber, baseRef)
	}
	return nil
}

func (m *MockWorktreeManager) VerifyPushedBranchAheadOfBase(ctx context.Context, worktreePath, branch, baseBranch string, opts gitpkg.VerifyPushedBranchAheadOfBaseOpts) (*gitpkg.BranchVerification, error) {
	m.mu.Lock()
	m.VerifyPushedBranchCalls = append(m.VerifyPushedBranchCalls, verifyPushedBranchCall{
		WorktreePath: worktreePath,
		Branch:       branch,
		BaseBranch:   baseBranch,
		SkipFetch:    opts.SkipFetch,
	})
	override := m.VerifyPushedBranchAheadOfBaseFunc
	m.mu.Unlock()

	if override != nil {
		return override(ctx, worktreePath, branch, baseBranch, opts)
	}
	return &gitpkg.BranchVerification{
		HeadSHA:       "head-sha",
		BaseSHA:       "base-sha",
		RemoteHeadSHA: "head-sha",
		AheadCount:    1,
	}, nil
}

// SetPushError causes the next Push call to return err. After firing
// once it is cleared.
func (m *MockWorktreeManager) SetPushError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pushError = err
}

func (m *MockWorktreeManager) Status(ctx context.Context, worktreePath string) (string, error) {
	if m.StatusFunc != nil {
		return m.StatusFunc(ctx, worktreePath)
	}
	return "", nil
}

func (m *MockWorktreeManager) LatestCommitSubject(ctx context.Context, worktreePath string) (string, error) {
	if m.LatestCommitSubjectFunc != nil {
		return m.LatestCommitSubjectFunc(ctx, worktreePath)
	}
	return "", nil
}

func (m *MockWorktreeManager) CommitSubjects(ctx context.Context, worktreePath, baseRef string) ([]string, error) {
	if m.CommitSubjectsFunc != nil {
		return m.CommitSubjectsFunc(ctx, worktreePath, baseRef)
	}
	return nil, nil
}

func (m *MockWorktreeManager) HasDiffAgainstBase(ctx context.Context, worktreePath, _, baseRef string) (bool, error) {
	if m.HasDiffAgainstBaseFunc != nil {
		return m.HasDiffAgainstBaseFunc(ctx, worktreePath, baseRef)
	}
	return true, nil
}

func (m *MockWorktreeManager) BranchDebugSnapshot(_ context.Context, _, _, _ string) (*gitpkg.BranchDebugSnapshot, error) {
	return &gitpkg.BranchDebugSnapshot{}, nil
}

func (m *MockWorktreeManager) DetectOriginURL(ctx context.Context, repoPath string) (string, error) {
	return m.DetectOriginURLResult, nil
}

func (m *MockWorktreeManager) IsGitRepo(ctx context.Context, path string) bool {
	return true
}

func (m *MockWorktreeManager) DetectDefaultBranch(ctx context.Context, repoPath string) (string, error) {
	return "main", nil
}

func (m *MockWorktreeManager) SyncBaseBranch(_ context.Context, _, _ string) error {
	return m.SyncBaseBranchErr
}

func (m *MockWorktreeManager) RetryDeferredBaseSyncs(_ context.Context) {
	m.RetryDeferredBaseSyncsCalls++
}

func (m *MockWorktreeManager) IsAncestor(ctx context.Context, localPath, ref, target string) (bool, error) {
	m.mu.Lock()
	fn := m.IsAncestorFn
	m.mu.Unlock()
	if fn != nil {
		return fn(ctx, localPath, ref, target)
	}
	return true, nil
}

func (m *MockWorktreeManager) MergeLocalBranch(_ context.Context, localPath, base, head, strategy string) error {
	m.mu.Lock()
	m.MergeLocalBranchCalls = append(m.MergeLocalBranchCalls, mergeLocalCall{
		LocalPath: localPath, Base: base, Head: head, Strategy: strategy,
	})
	err := m.MergeLocalBranchErr
	m.mu.Unlock()
	return err
}

func (m *MockWorktreeManager) FetchBase(_ context.Context, _, _ string) error {
	m.mu.Lock()
	err := m.FetchBaseErr
	m.mu.Unlock()
	return err
}

func (m *MockWorktreeManager) CountMergeCommits(_ context.Context, _, _, _ string) (int, error) {
	return 0, nil
}

// CountBehindBase reports the per-branch behind count configured via
// SetBehindBase, defaulting to zero (up to date) for branches with no entry —
// so a test only has to name the branches it wants the keep-current sweep to
// consider behind.
func (m *MockWorktreeManager) CountBehindBase(_ context.Context, worktreePath, branch, base string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CountBehindBaseCalls = append(m.CountBehindBaseCalls, behindBaseCall{
		WorktreePath: worktreePath, Branch: branch, Base: base,
	})
	if m.CountBehindBaseErr != nil {
		return 0, m.CountBehindBaseErr
	}
	return m.behindByBranch[branch], nil
}

// SetBehindBase configures how many commits CountBehindBase reports branch as
// being behind its base.
func (m *MockWorktreeManager) SetBehindBase(branch string, behind int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.behindByBranch == nil {
		m.behindByBranch = make(map[string]int)
	}
	m.behindByBranch[branch] = behind
}

// RebaseOntoBaseAndPush records the call and returns synthetic pre/post tips, or
// RebaseOntoBaseAndPushErr when set (e.g. gitpkg.ErrRebaseConflict).
func (m *MockWorktreeManager) RebaseOntoBaseAndPush(_ context.Context, worktreePath, branch, base string) (*gitpkg.RebaseResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.RebaseOntoBaseAndPushCalls = append(m.RebaseOntoBaseAndPushCalls, rebaseOntoBaseAndPushCall{
		WorktreePath: worktreePath, Branch: branch, Base: base,
	})
	if m.RebaseOntoBaseAndPushErr != nil {
		return nil, m.RebaseOntoBaseAndPushErr
	}
	return &gitpkg.RebaseResult{
		PriorHead: "prior-head-sha-" + branch,
		NewHead:   "rebased-head-sha-" + branch,
	}, nil
}

// BehindBaseCallCount returns how many times CountBehindBase was invoked.
func (m *MockWorktreeManager) BehindBaseCallCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.CountBehindBaseCalls)
}

// RebasedBranches returns the branches passed to RebaseOntoBaseAndPush, in order.
func (m *MockWorktreeManager) RebasedBranches() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.RebaseOntoBaseAndPushCalls))
	for _, c := range m.RebaseOntoBaseAndPushCalls {
		out = append(out, c.Branch)
	}
	return out
}

func (m *MockWorktreeManager) CreateFromExistingBranch(ctx context.Context, opts gitpkg.CreateFromExistingBranchOpts) (*gitpkg.CreateResult, error) {
	m.mu.Lock()
	m.CreateFromExistingBranchCalls = append(m.CreateFromExistingBranchCalls, opts)
	fn := m.CreateFromExistingBranchFunc
	m.mu.Unlock()
	if fn != nil {
		return fn(ctx, opts)
	}
	path := fmt.Sprintf("/tmp/worktrees/%s", opts.BranchName)
	_ = os.MkdirAll(path, 0o750)
	return &gitpkg.CreateResult{
		WorktreePath: path,
		BranchName:   opts.BranchName,
	}, nil
}

// sanitize converts a title to a simple branch-safe string.
func sanitize(s string) string {
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, " ", "-")
	return s
}
