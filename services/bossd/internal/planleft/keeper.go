// Package planleft offers planned tickets for the part of a weekly limit that
// would expire at its reset, and builds the ones the person chose. It never
// starts anything without their answer: the plans' terms assume that a person
// uses them.
package planleft

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

const (
	interval = time.Minute
	// listEvery is how often the tracker is asked for the planned tickets.
	listEvery = 30 * time.Minute
	// readEvery is how old the reading of a limit may get while it matters, and
	// tooOld is when it is no longer acted on.
	readEvery = 10 * time.Minute
	tooOld    = time.Hour
	// lastStart is how long before the reset the last ticket starts.
	lastStart = 30 * time.Minute
	// countEvery is how often the waiting pull requests are counted.
	countEvery = 5 * time.Minute
	atOnce     = 2
	// sameReset is how far two readings of one reset may lie apart.
	sameReset = time.Hour
	maxShown  = 10
	maxTooBig = 2
	week      = 7 * 24 * time.Hour
	// rounding is what adding shares up may be off by.
	rounding = 1e-6
)

// ErrNoOffer means that the offer ended before the answer came.
var ErrNoOffer = errors.New("this offer has ended")

// Session is how far a ticket's session is.
type Session struct {
	IsWorking bool
	HasPR     bool
	// IsGone is one that was archived or removed.
	IsGone bool
}

// Offer is what the person sees for one account.
type Offer struct {
	ResetsAt   time.Time
	Used, Kept float64
	Tickets    []domain.PlanLeftTicket
	// IsAccepted means that the tickets are the ones they chose.
	IsAccepted bool
}

// left is what the tickets may still use.
func (o Offer) left() float64 { return max(0, 1-o.Used-o.Kept-rounding) }

type Config struct {
	Accounts interface {
		List(ctx context.Context) ([]*domain.AgentAccount, error)
	}
	// ReadLimit reads an account's limits from its provider and stores them.
	ReadLimit func(ctx context.Context, accountID string) error
	Repos     interface {
		List(ctx context.Context) ([]*models.Repo, error)
	}
	Tickets interface {
		ListPlanned(ctx context.Context, repo *models.Repo) ([]domain.PlannedTicket, error)
		GetEstimate(ctx context.Context, repo *models.Repo, ticketID string) (*int, error)
	}
	Store interface {
		Get(ctx context.Context, accountID string) (domain.PlanLeft, error)
		Upsert(ctx context.Context, left domain.PlanLeft) error
		ListBuilds(ctx context.Context, since time.Time) ([]domain.TicketBuild, error)
		GetWork(ctx context.Context, accountID string, since time.Time) (float64, error)
	}
	Settings func() config.PlanLeft
	// WaitingPRs counts the pull requests that wait for the person.
	WaitingPRs func(ctx context.Context) (int, error)
	Session    func(ctx context.Context, sessionID string) (Session, error)
	Start      func(ctx context.Context, account *domain.AgentAccount, ticket domain.PlanLeftTicket) (sessionID string, err error)
	// Pause stops a session's agents, which go on by themselves at until.
	Pause func(ctx context.Context, sessionID string, until time.Time) error
	// Changed is called when what Offer returns has changed.
	Changed func()
	Now     func() time.Time
	Logger  zerolog.Logger
}

// Keeper watches every account's weekly limit.
type Keeper struct {
	cfg  Config
	wake chan struct{}

	// Only Run uses these.
	planned  planned
	waiting  waiting
	estimate map[string]*int

	// rows makes a read and write of a stored row one step.
	rows sync.Mutex

	mu     sync.Mutex
	offers map[string]Offer
}

func New(cfg Config) *Keeper {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Keeper{cfg: cfg, wake: make(chan struct{}, 1), estimate: map[string]*int{}, offers: map[string]Offer{}}
}

// Run looks at the accounts once a minute, and right after an answer.
func (k *Keeper) Run(ctx context.Context) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		k.look(ctx)
		select {
		case <-ctx.Done():
			return
		case <-k.wake:
		case <-ticker.C:
		}
	}
}

// Offer is what to show for an account, if anything.
func (k *Keeper) Offer(accountID string) (Offer, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	offer, ok := k.offers[accountID]
	offer.Tickets = slices.Clone(offer.Tickets)
	return offer, ok
}

// Answer builds the chosen tickets. None means not this week, or that no more
// of the ones chosen before start.
func (k *Keeper) Answer(ctx context.Context, accountID string, chosen func(domain.PlanLeftTicket) bool) error {
	offer, ok := k.Offer(accountID)
	if !ok {
		return ErrNoOffer
	}
	offer.Tickets = slices.DeleteFunc(offer.Tickets, func(t domain.PlanLeftTicket) bool {
		if offer.IsAccepted {
			return t.State == domain.PlanLeftWaiting
		}
		return t.State != domain.PlanLeftFits || !chosen(t)
	})
	if !offer.IsAccepted {
		for i := range offer.Tickets {
			offer.Tickets[i].State = domain.PlanLeftWaiting
		}
	}
	offer.IsAccepted = true
	err := k.update(ctx, accountID, func(row *domain.PlanLeft) {
		row.AnsweredResetAt, row.Tickets = offer.ResetsAt, offer.Tickets
	})
	if err != nil {
		return err
	}
	k.show(accountID, offer)
	select {
	case k.wake <- struct{}{}:
	default:
	}
	return nil
}

func (k *Keeper) look(ctx context.Context) {
	accounts, err := k.cfg.Accounts.List(ctx)
	if err != nil {
		k.cfg.Logger.Warn().Err(err).Msg("list the accounts to see what is left of their plans failed")
		return
	}
	seen := make(map[string]bool, len(accounts))
	for _, account := range accounts {
		seen[account.ID] = true
		offer, err := k.lookAt(ctx, account)
		if err != nil {
			k.cfg.Logger.Warn().Err(err).Str("account_id", account.ID).Msg("see what is left of a plan failed")
			continue
		}
		k.show(account.ID, offer)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	for id := range k.offers {
		if !seen[id] {
			delete(k.offers, id)
		}
	}
}

// show keeps offer for the person; one without tickets shows nothing.
func (k *Keeper) show(accountID string, offer Offer) {
	k.mu.Lock()
	before, had := k.offers[accountID]
	has := len(offer.Tickets) > 0
	if has {
		k.offers[accountID] = offer
	} else {
		delete(k.offers, accountID)
	}
	k.mu.Unlock()
	if had != has || has && (before.IsAccepted != offer.IsAccepted || before.Used != offer.Used || !slices.Equal(before.Tickets, offer.Tickets)) {
		k.cfg.Changed()
	}
}

func (k *Keeper) lookAt(ctx context.Context, account *domain.AgentAccount) (Offer, error) {
	settings, now := k.cfg.Settings(), k.cfg.Now()
	if !hasPlan(account) || !account.Usage.Reset7d.After(now) {
		return Offer{}, nil
	}
	row, err := k.cfg.Store.Get(ctx, account.ID)
	if err != nil {
		return Offer{}, err
	}
	isAnswered := row.AnsweredResetAt.Sub(*account.Usage.Reset7d).Abs() < sameReset
	isNear := account.Usage.Reset7d.Sub(now) <= time.Duration(settings.Hours())*time.Hour
	if isAnswered && len(row.Tickets) == 0 || !isAnswered && (!isNear || !settings.ShouldOffer()) {
		return Offer{}, k.calibrate(ctx, account, &row)
	}
	if account, err = k.freshen(ctx, account); err != nil || account == nil {
		return Offer{}, err
	}
	if err := k.calibrate(ctx, account, &row); err != nil {
		return Offer{}, err
	}
	offer := Offer{ResetsAt: *account.Usage.Reset7d, Used: account.Usage.Util7d, Kept: float64(settings.Keep()) / 100, IsAccepted: isAnswered}
	if isAnswered {
		offer.Tickets, err = k.build(ctx, account, offer, row.Tickets)
		return offer, err
	}
	if tooMany, err := k.tooManyWaiting(ctx, settings); err != nil || tooMany {
		return Offer{}, err
	}
	offer.Tickets, err = k.candidates(ctx, row.WeeklyWork, offer.left())
	return offer, err
}

// waiting is how many pull requests waited for the person at at.
type waiting struct {
	count int
	at    time.Time
}

// tooManyWaiting reports whether the person has enough to look at already.
func (k *Keeper) tooManyWaiting(ctx context.Context, settings config.PlanLeft) (bool, error) {
	if now := k.cfg.Now(); now.Sub(k.waiting.at) >= countEvery {
		count, err := k.cfg.WaitingPRs(ctx)
		if err != nil {
			return false, err
		}
		k.waiting = waiting{count: count, at: now}
	}
	return k.waiting.count > settings.WaitingPRs(), nil
}

// hasPlan reports an account with a weekly limit whose terms were read: the
// providers' other plans may say something else about work like this.
func hasPlan(account *domain.AgentAccount) bool {
	return (account.Provider == "claude" || account.Provider == "codex") && account.UpstreamName == "" &&
		!account.IsOutOfService() && !account.IsAuthInvalid() &&
		account.Usage != nil && account.Usage.Reset7d != nil && account.Usage.FetchedAt != nil
}

// freshen returns the account with a recent reading of its limit, or nil when
// there is none.
func (k *Keeper) freshen(ctx context.Context, account *domain.AgentAccount) (*domain.AgentAccount, error) {
	if k.cfg.Now().Sub(*account.Usage.FetchedAt) > readEvery {
		if err := k.cfg.ReadLimit(ctx, account.ID); err != nil {
			k.cfg.Logger.Debug().Err(err).Str("account_id", account.ID).Msg("read a weekly limit failed")
		}
		accounts, err := k.cfg.Accounts.List(ctx)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(accounts, func(a *domain.AgentAccount) bool { return a.ID == account.ID })
		if i < 0 || !hasPlan(accounts[i]) {
			return nil, nil
		}
		account = accounts[i]
	}
	now := k.cfg.Now()
	if now.Sub(*account.Usage.FetchedAt) > tooOld || !account.Usage.Reset7d.After(now) {
		return nil, nil
	}
	return account, nil
}

// update changes an account's stored row.
func (k *Keeper) update(ctx context.Context, accountID string, change func(*domain.PlanLeft)) error {
	k.rows.Lock()
	defer k.rows.Unlock()
	row, err := k.cfg.Store.Get(ctx, accountID)
	if err != nil {
		return err
	}
	change(&row)
	return k.cfg.Store.Upsert(ctx, row)
}
