package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	gitpkg "github.com/recurser/bossd/internal/adapter/git"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/prstack"
	"github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/status"
	"github.com/rs/zerolog"
)

// stackWorld is a repository with a session per open PR, and stands in for
// GitHub, git and the store. did records, in order, everything done to it.
type stackWorld struct {
	vcs.Provider
	gitpkg.WorktreeManager

	stackBranches // the split has its own test in testharness

	prs       []vcs.PRSummary
	sessions  map[string]*models.Session
	starts    map[string]string
	results   map[string]prstack.Result
	notLinear bool
	checks    []vcs.CheckResult
	moveErr   error
	moved     domain.RebaseResult
	did       []string
}

func (w *stackWorld) act(format string, args ...any) {
	w.did = append(w.did, fmt.Sprintf(format, args...))
}

func (w *stackWorld) ListOpenPRs(context.Context, string) ([]vcs.PRSummary, error) { return w.prs, nil }
func (w *stackWorld) GetPRStatus(_ context.Context, _ string, n int) (*vcs.PRStatus, error) {
	return &vcs.PRStatus{BaseBranch: w.prs[n-1].BaseBranch}, nil
}
func (w *stackWorld) GetCheckResults(context.Context, string, int) ([]vcs.CheckResult, error) {
	return w.checks, nil
}
func (w *stackWorld) SetPRBase(_ context.Context, _ string, n int, base string) error {
	w.act("base #%d %s", n, base)
	w.prs[n-1].BaseBranch = base
	return nil
}
func (w *stackWorld) JoinStack(_ context.Context, _ string, below, n int) error {
	w.act("link #%d on #%d", n, below)
	return nil
}

func (w *stackWorld) PostCommitStatus(_ context.Context, _, sha string, st vcs.CommitStatus) error {
	w.act("%s %s", st.Context, sha)
	return nil
}

func (w *stackWorld) StackStarts(context.Context, string) (map[string]string, error) {
	return w.starts, nil
}
func (w *stackWorld) ClearStackStart(_ context.Context, _, branch string) error {
	delete(w.starts, branch)
	return nil
}
func (w *stackWorld) MoveBranch(_ context.Context, _, branch, from, onto string) (*domain.RebaseResult, error) {
	w.act("move %s %s>%s", branch, from, onto)
	if w.moveErr != nil {
		return nil, w.moveErr
	}
	w.starts[branch] = "head-" + onto
	return &w.moved, nil
}
func (w *stackWorld) Status(context.Context, string) (string, error) { return "", nil }
func (w *stackWorld) IsAncestor(context.Context, string, string, string) (bool, error) {
	return !w.notLinear, nil
}

// stackStore serves the world's sessions, each read a copy as from a database.
type stackStore struct {
	db.SessionStore
	sessions map[string]*models.Session
}

func (s *stackStore) Get(_ context.Context, id string) (*models.Session, error) {
	sess := *s.sessions[id]
	return &sess, nil
}

func (s *stackStore) List(ctx context.Context, _ string) ([]*models.Session, error) {
	var out []*models.Session
	for _, id := range slices.Sorted(maps.Keys(s.sessions)) {
		sess, _ := s.Get(ctx, id)
		out = append(out, sess)
	}
	return out, nil
}

func (s *stackStore) ListActive(ctx context.Context, repoID string) ([]*models.Session, error) {
	return s.List(ctx, repoID)
}

func (s *stackStore) Update(ctx context.Context, id string, p domain.UpdateSessionParams) (*models.Session, error) {
	if p.BaseBranch != nil {
		s.sessions[id].BaseBranch = *p.BaseBranch
	}
	return s.Get(ctx, id)
}

func (w *stackWorld) Stack(id string) (prstack.Result, bool) {
	r, ok := w.results[id]
	return r, ok
}

// newStackWorld opens PR #1 "a" and #2 "b", both aimed at main, and a session
// for each, named after its branch.
func newStackWorld(t *testing.T) (*stackWorld, *Server, *models.Repo) {
	t.Helper()
	repo := &models.Repo{ID: "r", OriginURL: "https://github.com/acme/repo", LocalPath: "/repo", DefaultBaseBranch: "main"}
	w := &stackWorld{starts: map[string]string{}, sessions: map[string]*models.Session{}, results: map[string]prstack.Result{}}
	for i, branch := range []string{"a", "b"} {
		n := i + 1
		w.prs = append(w.prs, vcs.PRSummary{Number: n, HeadBranch: branch, BaseBranch: "main", HeadSHA: "head-" + branch})
		w.sessions[branch] = &models.Session{ID: branch, RepoID: "r", BranchName: branch, BaseBranch: "main", WorktreePath: "/wt/" + branch, PRNumber: &n, State: machine.AwaitingChecks}
	}
	srv := &Server{
		sessions: &stackStore{sessions: w.sessions}, repos: &archiveRepoStoreFake{repo: repo}, provider: w, worktrees: w, stackState: stackState{stackBranches: w, stacks: w},
		lifecycle: &session.Lifecycle{}, agentChats: &keepCurrentChatStore{}, chatStatus: status.NewTracker(), logger: zerolog.Nop(),
	}
	return w, srv, repo
}

// stacked puts b on a, as stackOn leaves it.
func (w *stackWorld) stacked() {
	w.starts["b"], w.sessions["b"].BaseBranch, w.prs[1].BaseBranch = "head-a", "a", "a"
}

// listed serves what the poller would read of b now, with a as its parent.
func (w *stackWorld) listed(p prstack.Parent) {
	r := prstack.Result{PRNumber: 2, BaseBranch: w.prs[1].BaseBranch, DefaultBranch: "main", HeadSHA: w.prs[1].HeadSHA}
	if p.Number != 0 {
		p.HeadBranch, p.HeadSHA, p.BaseBranch = "a", w.prs[0].HeadSHA, w.prs[0].BaseBranch
		r.StackedOn = []prstack.Parent{p}
	}
	w.results["b"] = r
}

func (w *stackWorld) assertDid(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(w.did, want) {
		t.Fatalf("did %q; want %q", w.did, want)
	}
	w.did = nil
}

func stackCall(srv *Server, id, caller string, pr int32) (*connect.Response[pb.UpdateSessionResponse], error) {
	return srv.UpdateSession(context.Background(), connect.NewRequest(&pb.UpdateSessionRequest{Id: id, StackOn: &pb.StackOnRequest{PrNumber: pr, CallerSessionId: caller}}))
}

func TestStackOnAndOffAgain_Sessions_AC559101(t *testing.T) {
	w, srv, _ := newStackWorld(t)
	res, err := stackCall(srv, "b", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	w.assertDid(t, "move b main>a", "base #2 a", "link #2 on #1")
	if got := res.Msg.GetSession().GetBaseBranch(); got != "a" {
		t.Errorf("base branch = %q; want a", got)
	}

	if _, err := stackCall(srv, "b", "", 0); err != nil {
		t.Fatal(err)
	}
	w.assertDid(t, "move b a>main", "base #2 main")
	if len(w.starts) != 0 || w.sessions["b"].BaseBranch != "main" {
		t.Errorf("still stacked: %v on %s", w.starts, w.sessions["b"].BaseBranch)
	}
}

func TestStackOnRefusals_Sessions_AC559102(t *testing.T) {
	for name, tc := range map[string]struct {
		session string
		pr      int32
		busy    bool
		moveErr error
		want    connect.Code
	}{
		"on one that needs it":     {session: "a", pr: 2, want: connect.CodeInvalidArgument},
		"on itself":                {session: "b", pr: 2, want: connect.CodeInvalidArgument},
		"on one that is not open":  {session: "b", pr: 9, want: connect.CodeFailedPrecondition},
		"while its agent works":    {session: "b", pr: 1, busy: true, want: connect.CodeFailedPrecondition},
		"with commits it must not": {session: "b", pr: 1, moveErr: domain.ErrBranchNotPushed, want: connect.CodeFailedPrecondition},
		"where its commits clash":  {session: "b", pr: 1, moveErr: domain.ErrRebaseConflict, want: connect.CodeFailedPrecondition},
	} {
		t.Run(name, func(t *testing.T) {
			w, srv, _ := newStackWorld(t)
			w.stacked()
			w.moveErr = tc.moveErr
			if tc.busy {
				srv.agentChats = &keepCurrentChatStore{chats: []*domain.AgentChat{{AgentSessionID: "chat"}}}
				srv.chatStatus.Update("chat", pb.ChatStatus_CHAT_STATUS_WORKING, time.Now())
			}
			_, err := stackCall(srv, tc.session, "", tc.pr)
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("err = %v; want %v", err, tc.want)
			}
			if slices.ContainsFunc(w.did, func(s string) bool { return strings.HasPrefix(s, "base") }) {
				t.Errorf("changed a PR after refusing: %q", w.did)
			}
			if tc.busy {
				if _, err := stackCall(srv, "b", "b", tc.pr); err != nil {
					t.Errorf("the agent itself was refused: %v", err)
				}
			}
		})
	}
}

// The part above moves once when the one below has changed and passed, goes to
// main when that one merges, and is then a pull request like any other.
func TestKeepStacks_Sessions_AC559103(t *testing.T) {
	w, srv, repo := newStackWorld(t)
	w.stacked()
	below := prstack.Parent{Number: 1, IsBaseBranch: true}
	pass := func(want ...string) {
		t.Helper()
		srv.keepStacks(context.Background(), repo)
		w.assertDid(t, want...)
	}

	w.listed(below)
	pass("link #2 on #1")
	pass()

	w.prs[0].HeadSHA, w.notLinear = "head-a2", true
	w.checks = []vcs.CheckResult{{Name: "ci", Status: vcs.CheckStatusInProgress}}
	w.listed(below)
	pass()
	passed := vcs.CheckConclusionSuccess
	w.checks = []vcs.CheckResult{{Name: "ci", Status: vcs.CheckStatusCompleted, Conclusion: &passed}}
	pass("move b a>a")

	// GitHub moved both branches when something further down merged.
	w.prs[0].HeadSHA, w.notLinear = "head-a3", false
	w.listed(below)
	pass("move b a>a", "link #2 on #1")

	w.prs[1].BaseBranch = "main"
	w.listed(prstack.Parent{})
	pass() // GitHub gets time to rewrite the branch itself.
	pass() // Still waiting.
	seen := srv.stackSeen["b"]
	seen.until = time.Time{}
	srv.stackSeen["b"] = seen
	pass("move b a>main")
	if len(w.starts) != 0 || w.sessions["b"].BaseBranch != "main" {
		t.Errorf("still stacked: %v on %s", w.starts, w.sessions["b"].BaseBranch)
	}
	pass()
}

// A PR that carries another session's commits whole is put on it. One that
// carries only some, or an abandoned attempt's, is left alone.
func TestKeepStacksAdoptsCarriedCommits_Sessions_AC559104(t *testing.T) {
	for name, tc := range map[string]struct {
		parent    prstack.Parent
		abandoned bool
		want      []string
	}{
		"all":          {parent: prstack.Parent{Number: 1, Commits: 2, IsContained: true}, want: []string{"move b main>a", "base #2 a", "link #2 on #1"}},
		"some":         {parent: prstack.Parent{Number: 1, Commits: 2, SharedCommits: 1}},
		"an abandoned": {parent: prstack.Parent{Number: 1, Commits: 2, IsContained: true}, abandoned: true},
	} {
		t.Run(name, func(t *testing.T) {
			w, srv, repo := newStackWorld(t)
			if tc.abandoned {
				delete(w.sessions, "a")
			}
			w.listed(tc.parent)
			srv.keepStacks(context.Background(), repo)
			w.assertDid(t, tc.want...)
		})
	}
}

// A PR aimed at a shared integration branch looks like a stacked one on
// GitHub, but nobody stacked it: it is neither moved nor held back.
func TestIntegrationBranchIsNoStack_Sessions_AC559105(t *testing.T) {
	w, srv, repo := newStackWorld(t)
	w.stacked()
	w.starts = map[string]string{}
	w.notLinear = true
	w.listed(prstack.Parent{Number: 1, IsBaseBranch: true})
	srv.keepStacks(context.Background(), repo)
	w.assertDid(t)
	if err := srv.stackedOnOpenPR(context.Background(), repo, w.sessions["b"], "a"); err != nil {
		t.Errorf("merge refused: %v", err)
	}

	w.starts["b"] = "a"
	err := srv.stackedOnOpenPR(context.Background(), repo, w.sessions["b"], "a")
	if below, ok := errors.AsType[*vcs.StackedBelowError](err); !ok || !slices.Equal(below.Below, []int{1}) {
		t.Errorf("err = %v; want stacked on #1", err)
	}
}

// Work collected on a branch first is stacked on that branch. When the part
// below has merged into it, it is the ground, whether or not it has an open PR.
func TestStackOnCollectedWork_Sessions_AC559109(t *testing.T) {
	w, srv, repo := newStackWorld(t)
	w.prs = append(w.prs, vcs.PRSummary{Number: 3, HeadBranch: "collect", BaseBranch: "main"})
	for i, id := range []string{"a", "b"} {
		w.prs[i].BaseBranch, w.sessions[id].BaseBranch = "collect", "collect"
	}
	stackOnA := func() {
		t.Helper()
		if _, err := stackCall(srv, "b", "", 1); err != nil {
			t.Fatal(err)
		}
		w.assertDid(t, "move b collect>a", "base #2 a", "link #2 on #1")
	}

	stackOnA()
	if _, err := stackCall(srv, "b", "", 0); err != nil {
		t.Fatal(err)
	}
	w.assertDid(t, "move b a>collect", "base #2 collect")

	stackOnA()
	w.prs[1].BaseBranch = "collect"
	w.results["b"] = prstack.Result{PRNumber: 2, BaseBranch: "collect", DefaultBranch: "main", HeadSHA: "head-b", StackedOn: []prstack.Parent{{Number: 3, HeadBranch: "collect", IsBaseBranch: true, IsContained: true, BaseBranch: "main"}}}
	srv.keepStacks(context.Background(), repo)
	seen := srv.stackSeen["b"]
	seen.until = time.Time{}
	srv.stackSeen["b"] = seen
	srv.keepStacks(context.Background(), repo)
	srv.keepStacks(context.Background(), repo)
	w.assertDid(t, "move b a>collect")
	if len(w.starts) != 0 || w.sessions["b"].BaseBranch != "collect" {
		t.Errorf("still stacked: %v on %s", w.starts, w.sessions["b"].BaseBranch)
	}
}

// A listing read before someone stacked the session must not undo it.
func TestKeepStacksIgnoresAnOldListing_Sessions_AC559106(t *testing.T) {
	w, srv, repo := newStackWorld(t)
	w.listed(prstack.Parent{})
	w.stacked()
	for range 2 {
		srv.keepStacks(context.Background(), repo)
	}
	w.assertDid(t)
	if w.sessions["b"].BaseBranch != "a" {
		t.Errorf("base = %s; want a", w.sessions["b"].BaseBranch)
	}
}

// A moved branch stays reviewed only when the review was of its last head and
// its own change is the same.
func TestStackOnKeepsTheReview_Sessions_AC559501(t *testing.T) {
	for name, tc := range map[string]struct {
		moved domain.RebaseResult
		want  bool
	}{
		"the same change":    {domain.RebaseResult{PriorHead: "old", NewHead: "new", IsSameChange: true}, true},
		"another change":     {domain.RebaseResult{PriorHead: "old", NewHead: "new"}, false},
		"not reviewed since": {domain.RebaseResult{PriorHead: "later", NewHead: "new", IsSameChange: true}, false},
	} {
		t.Run(name, func(t *testing.T) {
			w, srv, _ := newStackWorld(t)
			w.moved = tc.moved
			srv.displayTracker = status.NewDisplayTracker()
			srv.displayTracker.Set("b", vcs.DisplayInfo{HeadSHA: "old", HasBuildReceipt: true})
			if _, err := stackCall(srv, "b", "", 1); err != nil {
				t.Fatal(err)
			}
			if got := slices.Contains(w.did, vcs.BuildReceiptContext+" new"); got != tc.want {
				t.Errorf("did %q; review kept = %v, want %v", w.did, got, tc.want)
			}
		})
	}
}
