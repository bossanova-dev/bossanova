// Package outsidepr looks after pull requests that were opened without
// Bossanova: it finds the person's own ones, gives each a session once they
// said yes, and has each reviewed when it has settled. The ordinary automatic
// repair then keeps them green, held back while somebody else is pushing.
package outsidepr

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
)

const (
	interval = time.Minute
	// settle is how long a branch must be left alone, by whoever pushed to it,
	// before an agent works on it.
	settle = 10 * time.Minute
	// maxReviews bounds the reviews that run at once, over all repositories.
	maxReviews = 2
	retryAfter = 30 * time.Minute
	// listTimeout bounds one repository's reads.
	listTimeout = 2 * time.Minute
	// tooNew is how long a pull request may be open before its own session,
	// which can be on another computer, is known to have it.
	tooNew = 2 * time.Minute
	// tooNewElsewhere is the same for one that no chat here opened. The computer
	// whose chat did picks it up first.
	tooNewElsewhere = 5 * time.Minute
	// builderWindow is how soon after a pull request was opened the chat that
	// opened it names it.
	builderWindow = 15 * time.Minute
	// askAgain is how often the other computers are asked about the same ones.
	askAgain = 10 * time.Minute
	// afterChange is how long new settings rest before they are acted on. The
	// person's other computers get them at about the same time, and each has to
	// see the others' to know which one picks the pull requests up.
	afterChange = 15 * time.Second
)

// Elsewhere is what the person's other computers have.
type Elsewhere struct {
	// PRs are the pull requests with a session there, by NormalizeRepoURL.
	PRs map[string][]int
	// Led are the repositories another computer picks pull requests up for, so
	// that two do not give one pull request two sessions.
	Led map[string]bool
}

// Checks is what is known of a session's pull request.
type Checks struct {
	HeadSHA string
	Status  vcs.DisplayStatus
}

type Repos interface {
	List(ctx context.Context) ([]*models.Repo, error)
}

// Sessions lists a repository's sessions, archived ones included.
type Sessions interface {
	List(ctx context.Context, repoID string) ([]*models.Session, error)
}

type PullRequests interface {
	ListOpenPRs(ctx context.Context, repoPath string) ([]vcs.PRSummary, error)
	// MyLogin is the login the person's own gh is signed in with.
	MyLogin(ctx context.Context, repoPath string) (string, error)
}

// Remembered are the pull requests once seen with a session on another
// computer, which says nothing any more while it is asleep.
type Remembered interface {
	ListNumbers(ctx context.Context, repoID string) ([]int, error)
	RecordNumber(ctx context.Context, repoID string, prNumber int) error
}

type Config struct {
	Repos        Repos
	Sessions     Sessions
	PullRequests PullRequests
	Remembered   Remembered
	// Elsewhere asks the cloud. An error means nothing is picked up for now.
	Elsewhere func(ctx context.Context) (Elsewhere, error)
	Checks    func(sessionID string) (Checks, bool)
	// IsWorking reports whether an agent works in the session.
	IsWorking func(ctx context.Context, sessionID string) bool
	// HasReviewSchedule reports whether the repository reviews by itself.
	HasReviewSchedule func(ctx context.Context, repoID string) (bool, error)
	// FindBuilder looks for the chat on this computer that first named the pull
	// request between from and until; empty when none did.
	FindBuilder func(ctx context.Context, repo *models.Repo, pr vcs.PRSummary, from, until time.Time) (string, error)
	SetBuilder  func(ctx context.Context, sessionID, builder string) error
	// IsBuilding reports whether the chat that opened the session's pull request
	// has not finished with it.
	IsBuilding func(ctx context.Context, sess *models.Session) bool
	// Republish has the session shown again after IsBuilding changed.
	Republish func(ctx context.Context, sessionID string)
	// Adopt gives the pull request a session. With isReviewOnly it is never
	// pushed to.
	Adopt func(ctx context.Context, repo *models.Repo, pr vcs.PRSummary, builder string, isReviewOnly bool) error
	// Review starts a review of the session's pull request at headSHA.
	Review func(ctx context.Context, sess *models.Session, headSHA string) error
	Logger zerolog.Logger
	Now    func() time.Time
}

type prKey struct {
	repoID string
	number int
}

// push is the newest commit seen on a pull request, and when it got there.
type push struct {
	headSHA string
	at      time.Time
}

// answer is what the other computers said about the pull requests in about.
type answer struct {
	about string
	at    time.Time
	isLed bool
}

// builder is the chat that opened a pull request, or none so far.
type builder struct {
	id      string
	isFinal bool
}

type Keeper struct {
	cfg  Config
	wake chan struct{}
	wg   sync.WaitGroup
	// These are only for Run. answers is by repository, building by session.
	answers  map[string]answer
	builders map[prKey]builder
	building map[string]bool

	mu         sync.Mutex
	pushes     map[prKey]push
	waiting    map[string][]vcs.PRSummary
	retryAt    map[prKey]time.Time
	isAdopting bool
	// changedAt is when the settings last changed.
	changedAt time.Time
}

func New(cfg Config) *Keeper {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Keeper{
		cfg: cfg, wake: make(chan struct{}, 1),
		pushes: map[prKey]push{}, waiting: map[string][]vcs.PRSummary{}, answers: map[string]answer{}, retryAt: map[prKey]time.Time{},
		builders: map[prKey]builder{}, building: map[string]bool{},
	}
}

// Run looks at every repository once a minute, and soon after Wake.
func (k *Keeper) Run(ctx context.Context) {
	defer k.wg.Wait()
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-k.wake:
		case <-timer.C:
		}
		if rest := k.rest(); rest > 0 {
			timer.Reset(rest)
			continue
		}
		k.look(ctx)
		timer.Reset(interval)
	}
}

// Wake has changed settings acted on.
func (k *Keeper) Wake() {
	k.mu.Lock()
	k.changedAt = k.cfg.Now()
	k.mu.Unlock()
	k.lookNow()
}

// rest is how long the settings still have to rest after a change.
func (k *Keeper) rest() time.Duration {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.changedAt.Add(afterChange).Sub(k.cfg.Now())
}

func (k *Keeper) lookNow() {
	select {
	case k.wake <- struct{}{}:
	default:
	}
}

// Waiting are the person's own open pull requests that nothing looks after.
func (k *Keeper) Waiting(repoID string) []vcs.PRSummary {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.waiting[repoID])
}

// MayFix reports whether automatic repair may push to the session's branch now.
// headSHA is the commit the caller wants to repair.
func (k *Keeper) MayFix(ctx context.Context, repo *models.Repo, sess *models.Session, headSHA string) bool {
	if !sess.IsOpenedOutside {
		return true
	}
	settings := repo.LookAfterPRs
	if settings.Choice == models.LookAfterNone || !settings.ShouldFix || sess.PRNumber == nil {
		return false
	}
	return k.isSettled(prKey{repo.ID, *sess.PRNumber}, headSHA) && !k.cfg.IsBuilding(ctx, sess)
}

func (k *Keeper) isSettled(key prKey, headSHA string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	last, ok := k.pushes[key]
	return ok && headSHA != "" && last.headSHA == headSHA && k.cfg.Now().Sub(last.at) >= settle
}

func (k *Keeper) look(ctx context.Context) {
	repos, err := k.cfg.Repos.List(ctx)
	if err != nil {
		k.cfg.Logger.Warn().Err(err).Msg("list repositories failed")
		return
	}
	var elsewhere Elsewhere
	var elsewhereErr error
	ask := sync.OnceFunc(func() { elsewhere, elsewhereErr = k.cfg.Elsewhere(ctx) })
	budget := maxReviews
	for _, repo := range repos {
		if ctx.Err() != nil {
			return
		}
		if vcs.GitHubNWO(repo.OriginURL) == "" {
			continue
		}
		if err := k.lookAt(ctx, repo, &budget, func() (Elsewhere, error) { ask(); return elsewhere, elsewhereErr }); err != nil && ctx.Err() == nil {
			k.cfg.Logger.Debug().Err(err).Str("repo", repo.DisplayName).Msg("look at open pull requests failed; trying again in a minute")
		}
	}
}

func (k *Keeper) lookAt(ctx context.Context, repo *models.Repo, budget *int, elsewhere func() (Elsewhere, error)) error {
	settings := repo.LookAfterPRs
	if settings.Choice == models.LookAfterNone {
		k.setWaiting(repo.ID, nil)
		return nil
	}
	listCtx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	sessions, err := k.cfg.Sessions.List(listCtx, repo.ID)
	if err != nil {
		return fmt.Errorf("list sessions: %w", err)
	}
	prs, err := k.cfg.PullRequests.ListOpenPRs(vcs.WithCachedReads(listCtx), repo.OriginURL)
	if err != nil {
		return fmt.Errorf("list open pull requests: %w", err)
	}
	k.notePushes(repo.ID, prs)
	k.noteBuilders(listCtx, repo, sessions, prs)
	k.review(ctx, repo, sessions, prs, budget)

	free := slices.DeleteFunc(unowned(prs, sessions), func(pr vcs.PRSummary) bool {
		return k.cfg.Now().Sub(pr.CreatedAt) < tooNew
	})
	if len(free) == 0 {
		k.setWaiting(repo.ID, nil)
		return nil
	}
	login, err := k.cfg.PullRequests.MyLogin(listCtx, repo.OriginURL)
	if err != nil {
		return fmt.Errorf("find out who is signed in to GitHub: %w", err)
	}
	mine, theirs := sortOut(free, settings, login)
	mine = slices.DeleteFunc(mine, func(pr vcs.PRSummary) bool {
		return k.builder(listCtx, repo, pr) == "" && k.cfg.Now().Sub(pr.CreatedAt) < tooNewElsewhere
	})
	mine, theirs, isLed, err := k.withoutElsewhere(listCtx, repo, mine, theirs, elsewhere)
	if err != nil {
		return err
	}
	k.setWaiting(repo.ID, mine)
	k.adoptNext(ctx, repo, mine, theirs, isLed)
	return nil
}

// withoutElsewhere leaves out what another computer has a session for, or had.
// isLed says that another computer picks this repository's up.
func (k *Keeper) withoutElsewhere(
	ctx context.Context, repo *models.Repo, mine, theirs []vcs.PRSummary, elsewhere func() (Elsewhere, error),
) (_, _ []vcs.PRSummary, isLed bool, _ error) {
	taken, err := k.cfg.Remembered.ListNumbers(ctx, repo.ID)
	if err != nil {
		return nil, nil, false, fmt.Errorf("list pull requests seen on other computers: %w", err)
	}
	about := func() string {
		isTaken := func(pr vcs.PRSummary) bool { return slices.Contains(taken, pr.Number) }
		mine, theirs = slices.DeleteFunc(mine, isTaken), slices.DeleteFunc(theirs, isTaken)
		numbers := make([]int, 0, len(mine)+len(theirs))
		for _, pr := range slices.Concat(mine, theirs) {
			numbers = append(numbers, pr.Number)
		}
		return fmt.Sprint(numbers)
	}
	now := about()
	if len(mine)+len(theirs) == 0 {
		return nil, nil, false, nil
	}
	k.mu.Lock()
	changedAt := k.changedAt
	k.mu.Unlock()
	if last := k.answers[repo.ID]; last.about == now && last.at.After(changedAt) && k.cfg.Now().Sub(last.at) < askAgain {
		return mine, theirs, last.isLed, nil
	}
	others, err := elsewhere()
	if err != nil {
		return nil, nil, false, fmt.Errorf("ask which sessions the other computers have: %w", err)
	}
	origin := vcs.NormalizeRepoURL(repo.OriginURL)
	for _, pr := range slices.Concat(mine, theirs) {
		if !slices.Contains(others.PRs[origin], pr.Number) {
			continue
		}
		if err := k.cfg.Remembered.RecordNumber(ctx, repo.ID, pr.Number); err != nil {
			return nil, nil, false, fmt.Errorf("remember a pull request on another computer: %w", err)
		}
		taken = append(taken, pr.Number)
	}
	k.answers[repo.ID] = answer{about: about(), at: k.cfg.Now(), isLed: others.Led[origin]}
	return mine, theirs, others.Led[origin], nil
}

// notePushes records when each branch got the commit it has. The first time,
// that is no later than the pull request's last change.
func (k *Keeper) notePushes(repoID string, prs []vcs.PRSummary) {
	k.mu.Lock()
	defer k.mu.Unlock()
	open := make(map[int]bool, len(prs))
	for _, pr := range prs {
		open[pr.Number] = true
		key := prKey{repoID, pr.Number}
		last, known := k.pushes[key]
		switch {
		case !known && !pr.UpdatedAt.IsZero():
			k.pushes[key] = push{pr.HeadSHA, pr.UpdatedAt}
		case !known || last.headSHA != pr.HeadSHA:
			k.pushes[key] = push{pr.HeadSHA, k.cfg.Now()}
		}
	}
	for key := range k.pushes {
		if key.repoID == repoID && !open[key.number] {
			delete(k.pushes, key)
			delete(k.retryAt, key)
			delete(k.builders, key)
		}
	}
}

// unowned leaves out what any session, archived ones included, ever had: the
// person closed those here on purpose.
func unowned(prs []vcs.PRSummary, sessions []*models.Session) []vcs.PRSummary {
	return slices.DeleteFunc(slices.Clone(prs), func(pr vcs.PRSummary) bool {
		return slices.ContainsFunc(sessions, func(s *models.Session) bool {
			return s.PRNumber != nil && *s.PRNumber == pr.Number || s.BranchName != "" && s.BranchName == pr.HeadBranch
		})
	})
}

// sortOut picks what the settings speak of: the person's own pull requests, and
// those of other people that are to be reviewed. One from a fork is neither:
// its branch is not in this repository, and its author may be anyone.
func sortOut(prs []vcs.PRSummary, settings models.LookAfterPRs, login string) (mine, theirs []vcs.PRSummary) {
	for _, pr := range prs {
		isBot := strings.HasPrefix(pr.Author, "app/") || strings.HasSuffix(pr.Author, "[bot]")
		isMine := strings.EqualFold(pr.Author, login)
		isChosen := settings.Choice == models.LookAfterChosen && slices.Contains(settings.Chosen, pr.Number)
		switch {
		case pr.IsFromFork || isBot || pr.Author == "" || login == "":
		case isMine && (!pr.IsDraft || settings.IncludeDrafts || isChosen):
			mine = append(mine, pr)
		case !isMine && !pr.IsDraft && settings.ReviewTeammates && settings.ShouldReview && settings.Choice == models.LookAfterAll:
			theirs = append(theirs, pr)
		}
	}
	return mine, theirs
}

func (k *Keeper) setWaiting(repoID string, prs []vcs.PRSummary) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.waiting[repoID] = prs
}

// builder is the chat here that opened the pull request. It is looked for until
// it is found or could no longer turn up.
func (k *Keeper) builder(ctx context.Context, repo *models.Repo, pr vcs.PRSummary) string {
	key := prKey{repo.ID, pr.Number}
	last := k.builders[key]
	if last.id != "" || last.isFinal {
		return last.id
	}
	isFinal := k.cfg.Now().Sub(pr.CreatedAt) > builderWindow
	id, err := k.cfg.FindBuilder(ctx, repo, pr, pr.CreatedAt.Add(-time.Minute), pr.CreatedAt.Add(builderWindow))
	if err != nil {
		k.cfg.Logger.Debug().Err(err).Str("repo", repo.DisplayName).Int("pr", pr.Number).Msg("look for the chat that opened a pull request failed")
		return ""
	}
	k.builders[key] = builder{id, isFinal}
	return id
}

// noteBuilders records which chat opened each looked after pull request, and has
// the session shown again when that chat starts or finishes.
func (k *Keeper) noteBuilders(ctx context.Context, repo *models.Repo, sessions []*models.Session, prs []vcs.PRSummary) {
	for _, sess := range sessions {
		if !sess.IsOpenedOutside || sess.ArchivedAt != nil || sess.PRNumber == nil {
			continue
		}
		if i := slices.IndexFunc(prs, func(pr vcs.PRSummary) bool { return pr.Number == *sess.PRNumber }); i >= 0 && sess.BuilderAgentSessionID == "" {
			if id := k.builder(ctx, repo, prs[i]); id != "" {
				if err := k.cfg.SetBuilder(ctx, sess.ID, id); err != nil {
					k.cfg.Logger.Warn().Err(err).Str("session", sess.ID).Msg("could not note which chat opened a pull request")
					continue
				}
				sess.BuilderAgentSessionID = id
			}
		}
		if sess.BuilderAgentSessionID == "" {
			continue
		}
		isBuilding := k.cfg.IsBuilding(ctx, sess)
		if was, known := k.building[sess.ID]; !known || was != isBuilding {
			k.building[sess.ID] = isBuilding
			k.cfg.Republish(ctx, sess.ID)
		}
	}
}

// adoptNext gives the next pull request a session, one at a time: each sets up
// a clone of its own, which can take minutes. Another computer that leads leaves
// this one only what a chat here opened.
func (k *Keeper) adoptNext(ctx context.Context, repo *models.Repo, mine, theirs []vcs.PRSummary, isLed bool) {
	settings := repo.LookAfterPRs
	var next *vcs.PRSummary
	isReviewOnly := false
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.isAdopting || settings.Choice != models.LookAfterChosen && settings.Choice != models.LookAfterAll {
		return
	}
	isDue := func(pr vcs.PRSummary) bool {
		return !k.cfg.Now().Before(k.retryAt[prKey{repo.ID, pr.Number}]) &&
			(settings.Choice != models.LookAfterChosen || slices.Contains(settings.Chosen, pr.Number)) &&
			(settings.Choice != models.LookAfterAll || !isLed || k.builders[prKey{repo.ID, pr.Number}].id != "")
	}
	if i := slices.IndexFunc(mine, isDue); i >= 0 {
		next = &mine[i]
	} else if i := slices.IndexFunc(theirs, isDue); i >= 0 {
		next, isReviewOnly = &theirs[i], true
	}
	if next == nil {
		return
	}
	k.isAdopting = true
	pr, builder := *next, k.builders[prKey{repo.ID, next.Number}].id
	k.wg.Go(func() {
		err := k.cfg.Adopt(ctx, repo, pr, builder, isReviewOnly)
		k.mu.Lock()
		k.isAdopting = false
		if err != nil {
			k.retryAt[prKey{repo.ID, pr.Number}] = k.cfg.Now().Add(retryAfter)
		}
		k.mu.Unlock()
		if err != nil && !errors.Is(err, context.Canceled) {
			k.cfg.Logger.Warn().Err(err).Str("repo", repo.DisplayName).Int("pr", pr.Number).
				Msg("could not start looking after a pull request; trying again in half an hour")
		}
		k.lookNow()
	})
}

// review starts a review of each settled pull request whose newest commit has
// none yet.
func (k *Keeper) review(ctx context.Context, repo *models.Repo, sessions []*models.Session, prs []vcs.PRSummary, budget *int) {
	if !repo.LookAfterPRs.ShouldReview {
		return
	}
	var due []*models.Session
	for _, sess := range sessions {
		if !sess.IsOpenedOutside || sess.ArchivedAt != nil || sess.PRNumber == nil {
			continue
		}
		if k.cfg.IsWorking(ctx, sess.ID) {
			*budget--
			continue
		}
		if k.isReviewDue(repo.ID, sess, prs) && !k.cfg.IsBuilding(ctx, sess) {
			due = append(due, sess)
		}
	}
	if len(due) == 0 || *budget <= 0 {
		return
	}
	if has, err := k.cfg.HasReviewSchedule(ctx, repo.ID); err != nil || has {
		if err != nil {
			k.cfg.Logger.Warn().Err(err).Str("repo", repo.DisplayName).Msg("read the repository's schedules failed")
		}
		return
	}
	for _, sess := range due[:min(len(due), *budget)] {
		*budget--
		checks, _ := k.cfg.Checks(sess.ID)
		if err := k.cfg.Review(ctx, sess, checks.HeadSHA); err != nil {
			k.mu.Lock()
			k.retryAt[prKey{repo.ID, *sess.PRNumber}] = k.cfg.Now().Add(retryAfter)
			k.mu.Unlock()
			k.cfg.Logger.Warn().Err(err).Str("session", sess.ID).Msg("could not start a review; trying again in half an hour")
		}
	}
}

func (k *Keeper) isReviewDue(repoID string, sess *models.Session, prs []vcs.PRSummary) bool {
	i := slices.IndexFunc(prs, func(pr vcs.PRSummary) bool { return pr.Number == *sess.PRNumber })
	checks, ok := k.cfg.Checks(sess.ID)
	if i < 0 || !ok || prs[i].IsDraft || checks.HeadSHA == sess.ReviewedHeadSHA || !isGreen(checks.Status) {
		return false
	}
	key := prKey{repoID, *sess.PRNumber}
	k.mu.Lock()
	isHeld := k.cfg.Now().Before(k.retryAt[key])
	k.mu.Unlock()
	return !isHeld && k.isSettled(key, checks.HeadSHA)
}

func isGreen(status vcs.DisplayStatus) bool {
	switch status {
	case vcs.DisplayStatusPassing, vcs.DisplayStatusApproved, vcs.DisplayStatusReview:
		return true
	default:
		return false
	}
}
