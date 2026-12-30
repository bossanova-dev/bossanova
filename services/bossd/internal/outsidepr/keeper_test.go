package outsidepr

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
)

const origin = "https://github.com/acme/storefront"

// start is when every branch got the commit it has.
var start = time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)

// world is a repository on GitHub, the sessions for it here and what the other
// computers have.
type world struct {
	settings  models.LookAfterPRs
	prs       []vcs.PRSummary
	sessions  []*models.Session
	seen      []int
	elsewhere Elsewhere
	checks    map[string]Checks
	reviewed  []string
	now       time.Time
	// builders are the chats here that opened a pull request; working ones have
	// not finished.
	builders map[int]string
	working  map[string]bool
	shown    []string
}

func (w *world) List(context.Context) ([]*models.Repo, error) {
	return []*models.Repo{{ID: "storefront", OriginURL: origin, LookAfterPRs: w.settings}}, nil
}
func (w *world) ListOpenPRs(context.Context, string) ([]vcs.PRSummary, error) {
	return slices.Clone(w.prs), nil
}
func (w *world) MyLogin(context.Context, string) (string, error) { return "ana", nil }
func (w *world) ListNumbers(context.Context, string) ([]int, error) {
	return slices.Clone(w.seen), nil
}
func (w *world) RecordNumber(_ context.Context, _ string, number int) error {
	w.seen = append(w.seen, number)
	return nil
}

type sessionList struct{ *world }

func (w sessionList) List(context.Context, string) ([]*models.Session, error) {
	return slices.Clone(w.sessions), nil
}

func (w *world) keeper() *Keeper {
	return New(Config{
		Repos: w, Sessions: sessionList{w}, PullRequests: w, Remembered: w, Logger: zerolog.Nop(),
		Now:               func() time.Time { return w.now },
		Elsewhere:         func(context.Context) (Elsewhere, error) { return w.elsewhere, nil },
		Checks:            func(id string) (Checks, bool) { c, ok := w.checks[id]; return c, ok },
		IsWorking:         func(context.Context, string) bool { return false },
		HasReviewSchedule: func(context.Context, string) (bool, error) { return false, nil },
		FindBuilder: func(_ context.Context, _ *models.Repo, pr vcs.PRSummary, _, _ time.Time) (string, error) {
			return w.builders[pr.Number], nil
		},
		SetBuilder: func(_ context.Context, id, builder string) error {
			i := slices.IndexFunc(w.sessions, func(s *models.Session) bool { return s.ID == id })
			w.sessions[i].BuilderAgentSessionID = builder
			return nil
		},
		IsBuilding: func(_ context.Context, sess *models.Session) bool { return w.working[sess.BuilderAgentSessionID] },
		Republish:  func(_ context.Context, id string) { w.shown = append(w.shown, id) },
		Adopt: func(_ context.Context, _ *models.Repo, pr vcs.PRSummary, builder string, isReviewOnly bool) error {
			w.sessions = append(w.sessions, &models.Session{
				ID: fmt.Sprint("for-", pr.Number), RepoID: "storefront", PRNumber: &pr.Number,
				IsOpenedOutside: true, IsVerifyOnly: isReviewOnly, BuilderAgentSessionID: builder,
			})
			return nil
		},
		Review: func(_ context.Context, sess *models.Session, headSHA string) error {
			sess.ReviewedHeadSHA = headSHA
			w.reviewed = append(w.reviewed, sess.ID+"@"+headSHA)
			return nil
		},
	})
}

func (w *world) adopted() []string {
	var out []string
	for _, s := range w.sessions {
		if s.IsOpenedOutside {
			out = append(out, fmt.Sprint(*s.PRNumber, map[bool]string{true: " review only"}[s.IsVerifyOnly]))
		}
	}
	return out
}

func pr(number int, author string) vcs.PRSummary {
	return vcs.PRSummary{Number: number, Author: author, HeadBranch: fmt.Sprint("branch-", number), HeadSHA: fmt.Sprint("sha-", number), UpdatedAt: start}
}

// storefront has two pull requests of the person's own and one of each kind
// that is not theirs to have looked after.
func storefront() *world {
	draft, fork := pr(1301, "ana"), pr(1302, "ana")
	draft.IsDraft, fork.IsFromFork = true, true
	ours := 1200
	return &world{
		now:       start,
		settings:  models.ParseLookAfterPRs(""),
		prs:       []vcs.PRSummary{pr(1290, "ana"), pr(1287, "ana"), draft, fork, pr(1303, "ben"), pr(1304, "app/dependabot"), pr(ours, "ana"), pr(1305, "ana")},
		sessions:  []*models.Session{{ID: "ours", RepoID: "storefront", PRNumber: &ours}},
		elsewhere: Elsewhere{PRs: map[string][]int{vcs.NormalizeRepoURL(origin): {1305}}},
	}
}

// pass lets a minute go by and looks once, as Run does.
func (w *world) pass(t *testing.T, k *Keeper) {
	t.Helper()
	w.now = w.now.Add(interval)
	k.look(t.Context())
	k.wg.Wait()
}

func TestOffersThePullRequestsNothingLooksAfter_Sessions_AC561901(t *testing.T) {
	w := storefront()
	k := w.keeper()
	w.pass(t, k)
	var waiting []int
	for _, pr := range k.Waiting("storefront") {
		waiting = append(waiting, pr.Number)
	}
	if want := []int{1290, 1287}; !reflect.DeepEqual(waiting, want) {
		t.Errorf("offered %v, want %v", waiting, want)
	}
	if got := w.adopted(); got != nil {
		t.Errorf("picked up %v before the person said yes", got)
	}
	// The other computer goes to sleep. Its pull request stays its own.
	w.elsewhere = Elsewhere{}
	w.pass(t, k)
	if got := len(k.Waiting("storefront")); got != 2 {
		t.Errorf("%d are offered while the other computer sleeps, want 2", got)
	}
}

func TestPicksUpWhatThePersonAskedFor_Sessions_AC561902(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(w *world)
		want   []string
	}{
		"all": {func(w *world) { w.settings.Choice = models.LookAfterAll }, []string{"1290", "1287"}},
		"chosen": {func(w *world) {
			w.settings.Choice, w.settings.Chosen = models.LookAfterChosen, []int{1287}
		}, []string{"1287"}},
		"none": {func(w *world) { w.settings.Choice = models.LookAfterNone }, nil},
		"with drafts and teammates": {func(w *world) {
			w.settings.Choice, w.settings.IncludeDrafts, w.settings.ReviewTeammates = models.LookAfterAll, true, true
		}, []string{"1290", "1287", "1301", "1303 review only"}},
		"another computer does it": {func(w *world) {
			w.settings.Choice = models.LookAfterAll
			w.elsewhere.Led = map[string]bool{vcs.NormalizeRepoURL(origin): true}
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := storefront()
			tc.change(w)
			k := w.keeper()
			for range 4 {
				w.pass(t, k)
			}
			if got := w.adopted(); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("picked up %v, want %v", got, tc.want)
			}
		})
	}
}

// Two computers that are told at about the same time both picked the first one
// up: neither asked again after it had the answer.
func TestSeesTheOtherComputersAnswerFirst(t *testing.T) {
	w := storefront()
	k := w.keeper()
	w.pass(t, k)

	w.settings.Choice = models.LookAfterAll
	k.Wake()
	rest := k.rest()
	w.now = w.now.Add(rest)
	w.elsewhere.Led = map[string]bool{vcs.NormalizeRepoURL(origin): true}
	k.look(t.Context())
	k.wg.Wait()
	if got := w.adopted(); rest < 10*time.Second || got != nil {
		t.Errorf("rested %v and picked up %v, which the other computer does", rest, got)
	}
}

func TestWaitsTenMinutesAfterSomebodyPushed_Sessions_AC561903(t *testing.T) {
	w := storefront()
	w.settings.Choice = models.LookAfterChosen
	w.settings.Chosen = []int{1290}
	k := w.keeper()
	w.pass(t, k)
	repo := &models.Repo{ID: "storefront", LookAfterPRs: w.settings}
	sess := w.sessions[1]
	w.checks = map[string]Checks{sess.ID: {HeadSHA: "sha-1290", Status: vcs.DisplayStatusPassing}}
	expect := func(mayFix bool, head string, reviewed ...string) {
		t.Helper()
		if got := k.MayFix(t.Context(), repo, sess, head); got != mayFix {
			t.Errorf("MayFix(%s) = %v, want %v", head, got, mayFix)
		}
		if !reflect.DeepEqual(w.reviewed, reviewed) {
			t.Errorf("reviewed %v, want %v", w.reviewed, reviewed)
		}
	}
	expect(false, "sha-1290")
	w.now = w.now.Add(settle)
	w.pass(t, k)
	expect(true, "sha-1290", "for-1290@sha-1290")

	// Whoever opened it pushes again.
	w.prs[0].HeadSHA = "sha-new"
	w.checks[sess.ID] = Checks{HeadSHA: "sha-new", Status: vcs.DisplayStatusPassing}
	w.pass(t, k)
	w.now = w.now.Add(settle - time.Second)
	expect(false, "sha-new", "for-1290@sha-1290")
	w.pass(t, k)
	expect(true, "sha-new", "for-1290@sha-1290", "for-1290@sha-new")
	expect(false, "sha-1290", "for-1290@sha-1290", "for-1290@sha-new")

	repo.LookAfterPRs.ShouldFix = false
	expect(false, "sha-new", "for-1290@sha-1290", "for-1290@sha-new")
	if !k.MayFix(t.Context(), repo, w.sessions[0], "any") {
		t.Error("a session of Bossanova's own is held back")
	}
}

// A pull request an agent of Bossanova's opened looked like a stranger's, and
// was offered for merging while that agent still worked on it.
func TestLeavesAPullRequestToTheChatThatOpenedIt_Sessions_AC565401(t *testing.T) {
	w := storefront()
	w.settings.Choice = models.LookAfterAll
	w.settings.IncludeDrafts = false
	w.builders = map[int]string{1287: "searches"}
	w.working = map[string]bool{"searches": true}
	// Another computer picks up what no chat here opened.
	w.elsewhere.Led = map[string]bool{vcs.NormalizeRepoURL(origin): true}
	k := w.keeper()
	for range 3 {
		w.pass(t, k)
	}
	if got := w.adopted(); !reflect.DeepEqual(got, []string{"1287"}) {
		t.Fatalf("picked up %v, want the one a chat here opened", got)
	}
	sess := w.sessions[1]
	if sess.BuilderAgentSessionID != "searches" {
		t.Errorf("its builder is %q", sess.BuilderAgentSessionID)
	}

	w.now = w.now.Add(settle)
	w.checks = map[string]Checks{sess.ID: {HeadSHA: "sha-1287", Status: vcs.DisplayStatusPassing}}
	w.pass(t, k)
	repo := &models.Repo{ID: "storefront", LookAfterPRs: w.settings}
	if k.MayFix(t.Context(), repo, sess, "sha-1287") || w.reviewed != nil {
		t.Errorf("fixed or reviewed (%v) while its chat works", w.reviewed)
	}
	w.working, w.shown = nil, nil
	w.pass(t, k)
	if !k.MayFix(t.Context(), repo, sess, "sha-1287") || len(w.reviewed) != 1 || len(w.shown) != 1 {
		t.Errorf("reviewed %v and shown again %v after its chat finished, want one of each", w.reviewed, w.shown)
	}
}

func TestLeavesANewPullRequestToTheComputerThatOpenedIt(t *testing.T) {
	w := storefront()
	w.settings.Choice = models.LookAfterAll
	w.prs = w.prs[:1]
	w.prs[0].CreatedAt = start
	k := w.keeper()
	for w.now.Sub(start) < tooNewElsewhere-time.Minute {
		w.pass(t, k)
	}
	if got := w.adopted(); got != nil {
		t.Errorf("picked up %v before the other computer could", got)
	}
	w.pass(t, k)
	if got := w.adopted(); len(got) != 1 {
		t.Errorf("picked up %v, want the one nobody else has", got)
	}
}
