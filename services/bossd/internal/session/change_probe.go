package session

import (
	"context"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/ghusage"
	"github.com/recurser/bossd/internal/status"
)

const (
	// changeProbeInterval is the shortest time between two probes of one PR.
	changeProbeInterval = 20 * time.Second
	changeProbeTimeout  = 30 * time.Second
)

// PRChangeReader says whether a PR changed since it was last asked, at no quota
// cost when it did not. The GitHub provider implements it.
type PRChangeReader interface {
	PRChanged(ctx context.Context, repoPath string, prID int, headSHA string) (bool, error)
}

// ChangeProbe notices changes to PRs in repos whose webhooks do not reach this
// daemon, between the pollers' reads. It reads no state itself: a change runs
// what a webhook for the PR would.
type ChangeProbe struct {
	sessions     db.SessionStore
	repos        db.RepoStore
	reader       PRChangeReader
	tracker      *status.DisplayTracker
	onChange     func(ctx context.Context, repoOriginURL string, prNumber int)
	pollInterval time.Duration
	logger       zerolog.Logger
	health       WebhookHealth // optional; nil probes every repo
	rateLimitLog vcs.RateLimitLog
	probed       map[probedPR]time.Time
	done         chan struct{}
}

type probedPR struct {
	repo   string
	number int
}

// NewChangeProbe creates a probe. pollInterval is the display poller's.
func NewChangeProbe(
	sessions db.SessionStore,
	repos db.RepoStore,
	reader PRChangeReader,
	tracker *status.DisplayTracker,
	pollInterval time.Duration,
	onChange func(ctx context.Context, repoOriginURL string, prNumber int),
	logger zerolog.Logger,
) *ChangeProbe {
	return &ChangeProbe{
		sessions: sessions, repos: repos, reader: reader, tracker: tracker, onChange: onChange,
		pollInterval: pollInterval, logger: logger, probed: map[probedPR]time.Time{}, done: make(chan struct{}),
	}
}

// SetWebhookHealth wires the webhook-delivery tracker. Must be called before Run.
func (p *ChangeProbe) SetWebhookHealth(h WebhookHealth) { p.health = h }

// Done returns a channel closed when Run's goroutine exits.
func (p *ChangeProbe) Done() <-chan struct{} { return p.done }

// Run probes until ctx ends. The pollers read everything as the daemon starts,
// so the first probe waits one interval.
func (p *ChangeProbe) Run(ctx context.Context) {
	safego.Go(p.logger, func() {
		defer close(p.done)
		if p.pollInterval <= changeProbeInterval {
			return
		}
		ticker := time.NewTicker(changeProbeInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				p.probe(ctx)
			}
		}
	})
}

// interval is how often a session's PR is probed, or 0 for never. A PR with
// checks running is probed often, any other open one now and then. A parked one
// waits for a person. Both follow a longer configured poll interval.
func (p *ChangeProbe) interval(sess *models.Session, entry *status.DisplayEntry) time.Duration {
	isSettling := sess.State == machine.AwaitingChecks || sess.State == machine.FixingChecks
	switch {
	case isSettledEnd(entry), entry != nil && entry.Status == vcs.DisplayStatusNeedsHuman:
		return 0
	case entry == nil, isSettling, entry.Status == vcs.DisplayStatusChecking:
		return max(changeProbeInterval, p.pollInterval/6)
	}
	return max(changeProbeInterval, p.pollInterval/2)
}

func (p *ChangeProbe) probe(ctx context.Context) {
	ctx = ghusage.WithLabel(vcs.WithCachedReads(ctx), ghusage.LabelChangeProbe)
	repos, err := p.repos.List(ctx)
	if err != nil {
		p.logger.Error().Err(err).Msg("change probe: list repos")
		return
	}
	now := time.Now()
	open := map[probedPR]struct{}{}
	for _, repo := range repos {
		if p.health != nil && p.health.WebhookDeliveryHealthy(repo.OriginURL) {
			continue
		}
		sessions, err := p.sessions.ListActive(ctx, repo.ID)
		if err != nil {
			p.logger.Error().Err(err).Str("repo", repo.ID).Msg("change probe: list sessions")
			return
		}
		for _, sess := range sessions {
			if sess.PRNumber == nil {
				continue
			}
			pr := probedPR{repo.OriginURL, *sess.PRNumber}
			entry := p.tracker.Get(sess.ID)
			every := p.interval(sess, entry)
			if every == 0 {
				continue
			}
			open[pr] = struct{}{}
			// Half a tick of slack, or a PR due on this tick waits for the next.
			if last, ok := p.probed[pr]; ok && now.Sub(last) < every-changeProbeInterval/2 {
				continue
			}
			p.probed[pr] = now
			p.probePR(ctx, pr, entry)
			if ctx.Err() != nil {
				return
			}
		}
	}
	for pr := range p.probed {
		if _, ok := open[pr]; !ok {
			delete(p.probed, pr)
		}
	}
}

func (p *ChangeProbe) probePR(ctx context.Context, pr probedPR, entry *status.DisplayEntry) {
	head := ""
	if entry != nil && entry.Status == vcs.DisplayStatusChecking {
		head = entry.HeadSHA
	}
	readCtx, cancel := context.WithTimeout(ctx, changeProbeTimeout)
	defer cancel()
	changed, err := p.reader.PRChanged(readCtx, pr.repo, pr.number, head)
	if err != nil {
		p.logger.WithLevel(p.rateLimitLog.Level("change probe", err)).Err(err).
			Str("repo_origin_url", pr.repo).Int("pull_request", pr.number).Msg("change probe: ask GitHub")
	}
	if changed {
		p.onChange(ctx, pr.repo, pr.number)
	}
}
