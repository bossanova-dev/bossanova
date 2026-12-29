package planleft

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// world is one computer with one account, a tracker and a clock of its own.
type world struct {
	now      time.Time
	account  domain.AgentAccount
	usage    domain.UsageSnapshot
	settings config.PlanLeft
	row      domain.PlanLeft
	waiting  int
	planned  []domain.PlannedTicket
	builds   []domain.TicketBuild
	work     float64
	sessions map[string]Session
	started  []string
	paused   map[string]time.Time
}

func (w *world) List(context.Context) ([]*domain.AgentAccount, error) {
	account, usage := w.account, w.usage
	account.Usage = &usage
	return []*domain.AgentAccount{&account}, nil
}

type repos struct{}

func (repos) List(context.Context) ([]*models.Repo, error) {
	return []*models.Repo{{ID: "shop", DisplayName: "shop", OriginURL: "https://github.com/acme/shop"}, {ID: "docs", LocalPath: "/docs"}}, nil
}

func (w *world) ListPlanned(_ context.Context, repo *models.Repo) ([]domain.PlannedTicket, error) {
	if repo.ID != "shop" {
		return nil, errors.New("no tracker")
	}
	return w.planned, nil
}

func (w *world) GetEstimate(_ context.Context, _ *models.Repo, id string) (*int, error) {
	if id == "ACM-1" || id == "ACM-2" {
		return new(1), nil
	}
	return new(3), nil
}

func (w *world) Get(context.Context, string) (domain.PlanLeft, error) {
	row := w.row
	row.Tickets = slices.Clone(row.Tickets)
	return row, nil
}
func (w *world) Upsert(_ context.Context, row domain.PlanLeft) error { w.row = row; return nil }
func (w *world) ListBuilds(context.Context, time.Time) ([]domain.TicketBuild, error) {
	return w.builds, nil
}
func (w *world) GetWork(context.Context, string, time.Time) (float64, error) { return w.work, nil }

// newWorld has 47% of a limit used that ends in ten hours. Small tickets used
// 6% of it before and big ones 12%.
func newWorld() (*world, *Keeper) {
	now := time.Date(2026, 12, 30, 13, 0, 0, 0, time.UTC)
	reset := now.Add(10 * time.Hour)
	w := &world{
		now: now, account: domain.AgentAccount{ID: "work", Provider: "claude", Status: domain.AgentAccountStatusActive},
		usage: domain.UsageSnapshot{Util7d: 0.47, Reset7d: &reset, FetchedAt: &now},
		work:  47, sessions: map[string]Session{}, paused: map[string]time.Time{},
		builds: []domain.TicketBuild{
			{RepoID: "shop", TicketID: "ACM-1", Work: 6}, {RepoID: "shop", TicketID: "ACM-2", Work: 6},
			{RepoID: "shop", TicketID: "ACM-3", Work: 12}, {RepoID: "shop", TicketID: "ACM-4", Work: 12},
		},
		planned: []domain.PlannedTicket{
			{ID: "ACM-220", Title: "Count public holidays", Priority: 2, Estimate: new(1)},
			{ID: "ACM-214", Title: "Export orders", Priority: 3, Estimate: new(3)},
			{ID: "ACM-198", Title: "Faster search", Priority: 1, Estimate: new(3)},
			{ID: "ACM-240", Title: "New tax service", Priority: 4, Estimate: new(3)},
		},
	}
	return w, New(Config{
		Accounts: w, Repos: repos{}, Tickets: w, Store: w,
		ReadLimit:  func(context.Context, string) error { w.usage.FetchedAt = new(w.now); return nil },
		Settings:   func() config.PlanLeft { return w.settings },
		WaitingPRs: func(context.Context) (int, error) { return w.waiting, nil },
		Session:    func(_ context.Context, id string) (Session, error) { return w.sessions[id], nil },
		Start: func(_ context.Context, account *domain.AgentAccount, ticket domain.PlanLeftTicket) (string, error) {
			w.started = append(w.started, account.ID+" "+ticket.ID)
			w.sessions["s-"+ticket.ID] = Session{IsWorking: true}
			return "s-" + ticket.ID, nil
		},
		Pause:   func(_ context.Context, id string, until time.Time) error { w.paused[id] = until; return nil },
		Changed: func() {}, Now: func() time.Time { return w.now }, Logger: zerolog.Nop(),
	})
}

func states(offer Offer) map[string]domain.PlanLeftTicketState {
	out := map[string]domain.PlanLeftTicketState{}
	for _, ticket := range offer.Tickets {
		out[ticket.ID] = ticket.State
	}
	return out
}

func all(domain.PlanLeftTicket) bool { return true }

func TestOffersTheTicketsThatFit_Accounts_AC562001(t *testing.T) {
	w, k := newWorld()
	k.look(t.Context())
	offer, ok := k.Offer("work")
	if !ok || offer.IsAccepted || offer.Used != 0.47 || offer.Kept != 0.15 {
		t.Fatalf("offer = %+v, %v", offer, ok)
	}
	// 38% is left: 12, 6 and 12 fit, and another 12 does not.
	want := map[string]domain.PlanLeftTicketState{"ACM-198": "fits", "ACM-220": "fits", "ACM-214": "fits", "ACM-240": "too_big"}
	if got := states(offer); !maps.Equal(got, want) {
		t.Errorf("tickets = %v, want %v", got, want)
	}
	if offer.Tickets[0].ID != "ACM-198" || offer.Tickets[0].Share != 0.12 || offer.Tickets[1].Share != 0.06 {
		t.Errorf("first tickets = %+v", offer.Tickets[:2])
	}
	if len(w.started) != 0 {
		t.Errorf("started %v without an answer", w.started)
	}
}

func TestOffersNothing_Accounts_AC562002(t *testing.T) {
	for name, change := range map[string]func(*world){
		"long before the reset":       func(w *world) { w.usage.Reset7d = new(w.now.Add(13 * time.Hour)) },
		"with the setting off":        func(w *world) { w.settings.Offer = new(false) },
		"with many PRs waiting":       func(w *world) { w.waiting = 11 },
		"with nothing left":           func(w *world) { w.usage.Util7d = 0.86 },
		"without earlier builds":      func(w *world) { w.builds = nil },
		"for another provider's plan": func(w *world) { w.account.Provider = "grok" },
		"for a paid-by-use account":   func(w *world) { w.account.UpstreamName = "zai" },
	} {
		t.Run(name, func(t *testing.T) {
			w, k := newWorld()
			change(w)
			k.look(t.Context())
			if offer, ok := k.Offer("work"); ok {
				t.Errorf("offer = %+v, want none", offer)
			}
		})
	}
}

func TestBuildsTheChosenTickets_Accounts_AC562003(t *testing.T) {
	w, k := newWorld()
	k.look(t.Context())
	if err := k.Answer(t.Context(), "work", all); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		k.look(t.Context())
	}
	if want := []string{"work ACM-198", "work ACM-220"}; !slices.Equal(w.started, want) {
		t.Fatalf("started = %v, want %v: two at a time", w.started, want)
	}

	w.sessions["s-ACM-198"] = Session{HasPR: true}
	k.look(t.Context())
	if len(w.started) != 3 {
		t.Fatalf("started = %v, want the third after the first was built", w.started)
	}

	// The third used more than guessed: everything stops at what is kept.
	w.usage.Util7d = 0.85
	k.look(t.Context())
	offer, _ := k.Offer("work")
	want := map[string]domain.PlanLeftTicketState{"ACM-198": "built", "ACM-220": "paused", "ACM-214": "paused"}
	if got := states(offer); !maps.Equal(got, want) {
		t.Errorf("tickets = %v, want %v", got, want)
	}
	if !w.paused["s-ACM-220"].Equal(*w.usage.Reset7d) || len(w.paused) != 2 {
		t.Errorf("paused = %v, want both until the reset", w.paused)
	}

	// The new week starts with nothing on the page.
	w.now = w.now.Add(11 * time.Hour)
	w.usage.Reset7d = new(w.now.Add(week))
	k.look(t.Context())
	if _, ok := k.Offer("work"); ok {
		t.Error("the offer outlived the reset")
	}
}

func TestStopsWhenAsked_Accounts_AC562004(t *testing.T) {
	w, k := newWorld()
	k.look(t.Context())
	if err := k.Answer(t.Context(), "work", all); err != nil {
		t.Fatal(err)
	}
	k.look(t.Context())
	if err := k.Answer(t.Context(), "work", nil); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		k.look(t.Context())
	}
	if len(w.started) != 1 {
		t.Errorf("started = %v, want none after the person stopped it", w.started)
	}

	w, k = newWorld()
	k.look(t.Context())
	if err := k.Answer(t.Context(), "work", func(domain.PlanLeftTicket) bool { return false }); err != nil {
		t.Fatal(err)
	}
	w.now = w.now.Add(time.Hour)
	k.look(t.Context())
	if _, ok := k.Offer("work"); ok || len(w.started) != 0 {
		t.Errorf("not this week still offered something, started %v", w.started)
	}
}
