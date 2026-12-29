// Package mergerule suggests a merge rule when the person has merged pull
// requests of one kind untouched for long enough, and changes the rules for
// them. The rules live in the repository and are read from its base branch, so
// every change is a pull request that a person merges.
package mergerule

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

const (
	// Every reading asks GitHub for a few hundred pull requests.
	readEvery  = 6 * time.Hour
	retryAfter = time.Hour
	interval   = 5 * time.Minute
	// settle keeps the first readings out of the daemon's start.
	settle = 2 * time.Minute
	// suggestEvery is how long after one suggestion the next may come.
	suggestEvery = 7 * 24 * time.Hour

	maxPaths      = 100
	maxPathLength = 200
)

var (
	ErrNotFound = errors.New("the merge rules have changed, look at them again")
	ErrChanging = errors.New("the last change to the merge rules is not merged yet")
	ErrInvalid  = errors.New("not a change to the merge rules")
)

// View is what the person sees for one repository.
type View struct {
	domain.MergeRulesReport
	// ChangeSessionID is the session whose pull request changes the rules.
	ChangeSessionID string
}

// Kind is what a Change does.
type Kind int

const (
	Accept Kind = iota + 1
	Dismiss
	Remove
	Resume
	AlwaysAsk
)

// Change is one change to a repository's rules. ID is a rule's, or the path of
// a suggestion.
type Change struct {
	Kind  Kind
	ID    string
	Paths []string
}

type Config struct {
	Repos interface {
		List(ctx context.Context) ([]*models.Repo, error)
		Get(ctx context.Context, id string) (*models.Repo, error)
	}
	Rules interface {
		Read(ctx context.Context, repo *models.Repo, dismissed []string, replies []domain.PRReply) (domain.MergeRulesReport, error)
		AddCommand(suggestion domain.MergeRuleSuggestion, day string) (string, error)
		RemoveCommand(rule domain.MergeRule) (string, error)
		ResumeCommand(rule domain.MergeRule, day string) (string, error)
		AlwaysAskCommand(paths []string) (string, error)
	}
	Store interface {
		Get(ctx context.Context, repoID string) (domain.MergeRuleAnswers, error)
		Upsert(ctx context.Context, answers domain.MergeRuleAnswers) error
		GetLastSuggestion(ctx context.Context) (time.Time, error)
		ListReplies(ctx context.Context, repoID string) ([]domain.PRReply, error)
	}
	// IsOver reports whether a session's pull request was merged or closed, or
	// the session is gone.
	IsOver func(ctx context.Context, sessionID string) (bool, error)
	Start  func(ctx context.Context, repo *models.Repo, title, prompt string) (sessionID string, err error)
	Now    func() time.Time
	Logger zerolog.Logger
}

type reading struct {
	at   time.Time
	view View
	// isKnown is false for a repository whose rules could not be read.
	isKnown bool
}

// Keeper reads the rules of every repository.
type Keeper struct {
	cfg Config

	// changing makes one change at a time.
	changing sync.Mutex

	mu       sync.Mutex
	readings map[string]reading
}

func New(cfg Config) *Keeper {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Keeper{cfg: cfg, readings: map[string]reading{}}
}

// Run reads the rules now and then.
func (k *Keeper) Run(ctx context.Context) {
	timer := time.NewTimer(settle)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			k.look(ctx)
			timer.Reset(interval)
		}
	}
}

// View returns the rules as last read.
func (k *Keeper) View(repoID string) (View, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	last := k.readings[repoID]
	return last.view, last.isKnown
}

func (k *Keeper) look(ctx context.Context) {
	repos, err := k.cfg.Repos.List(ctx)
	if err != nil {
		k.cfg.Logger.Warn().Err(err).Msg("list the repositories to read their merge rules failed")
		return
	}
	for _, repo := range repos {
		if ctx.Err() != nil {
			return
		}
		if err := k.lookAt(ctx, repo); err != nil {
			k.cfg.Logger.Debug().Err(err).Str("repo_id", repo.ID).Msg("read the merge rules failed")
		}
	}
}

func (k *Keeper) lookAt(ctx context.Context, repo *models.Repo) error {
	k.mu.Lock()
	last := k.readings[repo.ID]
	k.mu.Unlock()
	isDue := k.cfg.Now().Sub(last.at) >= readEvery
	if id := last.view.ChangeSessionID; id != "" && !isDue {
		over, err := k.cfg.IsOver(ctx, id)
		if err != nil {
			return err
		}
		isDue = over
	}
	if !isDue {
		return nil
	}
	view, err := k.read(ctx, repo)
	k.changing.Lock()
	defer k.changing.Unlock()
	if err == nil {
		view.Suggestion, view.ChangeSessionID, err = k.settleAnswers(ctx, repo.ID, view.Suggestion)
	}
	if err != nil {
		// What was read before stays until it can be read again.
		last.at = k.cfg.Now().Add(retryAfter - readEvery)
		k.set(repo.ID, last)
		return err
	}
	k.set(repo.ID, reading{at: k.cfg.Now(), view: view, isKnown: true})
	return nil
}

func (k *Keeper) read(ctx context.Context, repo *models.Repo) (View, error) {
	answers, err := k.cfg.Store.Get(ctx, repo.ID)
	if err != nil {
		return View{}, err
	}
	replies, err := k.cfg.Store.ListReplies(ctx, repo.ID)
	if err != nil {
		return View{}, err
	}
	report, err := k.cfg.Rules.Read(ctx, repo, answers.Dismissed, replies)
	return View{MergeRulesReport: report}, err
}

// settleAnswers returns the suggestion to show, if any, and the session that
// still changes the rules.
func (k *Keeper) settleAnswers(ctx context.Context, repoID string, found *domain.MergeRuleSuggestion) (*domain.MergeRuleSuggestion, string, error) {
	answers, err := k.cfg.Store.Get(ctx, repoID)
	if err != nil {
		return nil, "", err
	}
	if answers.ChangeSessionID != "" {
		over, err := k.cfg.IsOver(ctx, answers.ChangeSessionID)
		if err != nil || !over {
			return nil, answers.ChangeSessionID, err
		}
		answers.ChangeSessionID = ""
		if err := k.cfg.Store.Upsert(ctx, answers); err != nil {
			return nil, "", err
		}
	}
	if found == nil || slices.Contains(answers.Dismissed, found.Path) {
		return nil, "", nil
	}
	if answers.SuggestedPath == found.Path {
		return found, "", nil
	}
	last, err := k.cfg.Store.GetLastSuggestion(ctx)
	if err != nil || k.cfg.Now().Sub(last) < suggestEvery {
		return nil, "", err
	}
	answers.SuggestedPath, answers.SuggestedAt = found.Path, k.cfg.Now()
	return found, "", k.cfg.Store.Upsert(ctx, answers)
}

func (k *Keeper) set(repoID string, next reading) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.readings[repoID] = next
}

// Change makes one change to a repository's rules.
func (k *Keeper) Change(ctx context.Context, repoID string, change Change) error {
	k.changing.Lock()
	defer k.changing.Unlock()
	answers, err := k.cfg.Store.Get(ctx, repoID)
	if err != nil {
		return err
	}
	view, isKnown := k.View(repoID)
	switch {
	case change.Kind == Dismiss:
	case !isKnown:
		return ErrNotFound
	case view.ChangeSessionID != "":
		return ErrChanging
	}
	job, never, err := k.job(view, change)
	if err != nil {
		return err
	}
	for _, path := range never {
		if !slices.Contains(answers.Dismissed, path) {
			answers.Dismissed = append(answers.Dismissed, path)
		}
	}
	if job != nil {
		repo, err := k.cfg.Repos.Get(ctx, repoID)
		if err != nil {
			return err
		}
		if answers.ChangeSessionID, err = k.cfg.Start(ctx, repo, job.title, job.prompt()); err != nil {
			return fmt.Errorf("start the change to the merge rules: %w", err)
		}
	}
	if err := k.cfg.Store.Upsert(ctx, answers); err != nil {
		return err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	last, isRead := k.readings[repoID]
	if !isRead {
		return nil
	}
	last.view.ChangeSessionID = answers.ChangeSessionID
	if last.view.Suggestion != nil && slices.Contains(answers.Dismissed, last.view.Suggestion.Path) {
		last.view.Suggestion = nil
	}
	k.readings[repoID] = last
	return nil
}

// job returns what a session has to do for change, and the paths never to
// suggest after it. A change that needs no pull request has no job.
func (k *Keeper) job(view View, change Change) (*job, []string, error) {
	day := k.cfg.Now().Format(time.DateOnly)
	switch change.Kind {
	case Dismiss:
		// Another of the person's computers may have been the one to suggest it.
		if !validPaths([]string{change.ID}) {
			return nil, nil, fmt.Errorf("%w: a path of one line", ErrInvalid)
		}
		return nil, []string{change.ID}, nil
	case Accept:
		found := view.Suggestion
		if found == nil || found.Path != change.ID {
			return nil, nil, ErrNotFound
		}
		command, err := k.cfg.Rules.AddCommand(*found, day)
		return &job{
			title: fmt.Sprintf("Merge %s without asking", lowerFirst(found.Name)), command: command, why: reasons(*found),
		}, []string{found.Path}, err
	case Remove, Resume:
		i := slices.IndexFunc(view.Rules, func(rule domain.MergeRule) bool { return rule.ID == change.ID })
		if i < 0 {
			return nil, nil, ErrNotFound
		}
		rule := view.Rules[i]
		if change.Kind == Resume {
			command, err := k.cfg.Rules.ResumeCommand(rule, day)
			return &job{title: "Resume the merge rule for " + lowerFirst(called(rule)), command: command, why: "The rule had paused itself after a revert."}, nil, err
		}
		command, err := k.cfg.Rules.RemoveCommand(rule)
		return &job{title: "Ask again before merging " + lowerFirst(called(rule)), command: command, why: "These pull requests wait for a person again."}, rule.Paths, err
	case AlwaysAsk:
		if !validPaths(change.Paths) {
			return nil, nil, fmt.Errorf("%w: at most %d paths, each of one line", ErrInvalid, maxPaths)
		}
		command, err := k.cfg.Rules.AlwaysAskCommand(change.Paths)
		return &job{title: "Change which files always need a review", command: command, why: "A person reviews these files whatever the merge rules say."}, nil, err
	default:
		return nil, nil, ErrInvalid
	}
}

func validPaths(paths []string) bool {
	return len(paths) <= maxPaths && !slices.ContainsFunc(paths, func(path string) bool {
		return strings.TrimSpace(path) == "" || len(path) > maxPathLength || strings.ContainsAny(path, "\r\n\x00")
	})
}

// job is the pull request that makes a change.
type job struct {
	title, command, why string
}

func (j job) prompt() string {
	return fmt.Sprintf(`Change this repository's merge rules in a pull request of its own.

1. In the root of the repository, run exactly this:

%s

2. If the repository has a formatter, format .boss-skills.json with it. No other file may change.
3. Commit it and open a pull request called "%s", worded the way this repository words its titles. Say in the description: %s The rules are read from the base branch, so this counts once it is merged.
4. Mark the pull request as ready for review. Don't merge it: that is for a person to decide.

Do nothing else.`, j.command, j.title, j.why)
}

func reasons(found domain.MergeRuleSuggestion) string {
	numbers := make([]string, len(found.Merged))
	for i, pr := range found.Merged {
		numbers[i] = fmt.Sprintf("#%d", pr.Number)
	}
	return fmt.Sprintf("The last %d pull requests that only change %s were all rated high and merged as they were (%s). The rule pauses itself as soon as one is reverted.",
		len(found.Merged), found.Path, strings.Join(numbers, ", "))
}

func called(rule domain.MergeRule) string {
	switch {
	case rule.Name != "":
		return rule.Name
	case len(rule.Paths) > 0:
		return "changes in " + strings.Join(rule.Paths, ", ")
	case rule.Area != "":
		return rule.Area + " changes"
	default:
		return "everything rated " + rule.Level
	}
}

func lowerFirst(text string) string { return strings.ToLower(text[:1]) + text[1:] }
