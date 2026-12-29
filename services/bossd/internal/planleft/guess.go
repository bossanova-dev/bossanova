package planleft

import (
	"cmp"
	"context"
	"math"
	"slices"
	"time"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

const (
	// enoughUsed is the share of a weekly limit from which the work done says
	// how much a whole one is.
	enoughUsed = 0.1
	// buildsSince is how far back earlier builds still say something.
	buildsSince = 60 * 24 * time.Hour
	enoughAlike = 2
	enoughOfAll = 3
	maxCompared = 12
)

// planned are the tickets of every repository, as last listed.
type planned struct {
	at      time.Time
	tickets []sized
}

type sized struct {
	domain.PlanLeftTicket
	priority int
	// work is what similar tickets used before.
	work float64
}

// calibrate notes how much work a whole weekly limit is. Only this computer's
// work is counted, so a limit that other computers use too looks smaller than
// it is, and the guesses err on the careful side.
func (k *Keeper) calibrate(ctx context.Context, account *domain.AgentAccount, row *domain.PlanLeft) error {
	if account.Usage.Util7d < enoughUsed {
		return nil
	}
	work, err := k.cfg.Store.GetWork(ctx, account.ID, account.Usage.Reset7d.Add(-week))
	if err != nil || work <= 0 {
		return err
	}
	whole := work / account.Usage.Util7d
	if math.Abs(whole-row.WeeklyWork) < 0.05*whole {
		return nil
	}
	row.WeeklyWork = whole
	return k.update(ctx, account.ID, func(row *domain.PlanLeft) { row.WeeklyWork = whole })
}

// candidates returns the planned tickets that fit in left, and the first ones
// that are too big for it. None when nothing fits.
func (k *Keeper) candidates(ctx context.Context, weeklyWork, left float64) ([]domain.PlanLeftTicket, error) {
	if weeklyWork <= 0 || left <= 0 {
		return nil, nil
	}
	if k.cfg.Now().Sub(k.planned.at) >= listEvery {
		tickets, err := k.list(ctx)
		if err != nil {
			return nil, err
		}
		k.planned = planned{at: k.cfg.Now(), tickets: tickets}
	}
	var fitting, tooBig []domain.PlanLeftTicket
	chosen := k.chosen()
	for _, ticket := range k.planned.tickets {
		if chosen[ticket.ID] {
			continue
		}
		// Whole percents, as they are shown, so that the sum is right too.
		ticket.Share = math.Ceil(100*ticket.work/weeklyWork) / 100
		if ticket.Share <= left+rounding && len(fitting) < maxShown {
			left -= ticket.Share
			ticket.State = domain.PlanLeftFits
			fitting = append(fitting, ticket.PlanLeftTicket)
		} else if len(tooBig) < maxTooBig && len(fitting) < maxShown {
			ticket.State = domain.PlanLeftTooBig
			tooBig = append(tooBig, ticket.PlanLeftTicket)
		}
	}
	if len(fitting) == 0 {
		return nil, nil
	}
	return append(fitting, tooBig...), nil
}

// chosen are the tickets that some account builds already.
func (k *Keeper) chosen() map[string]bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := map[string]bool{}
	for _, offer := range k.offers {
		for _, ticket := range offer.Tickets {
			if offer.IsAccepted {
				out[ticket.ID] = true
			}
		}
	}
	return out
}

// list asks each repository's tracker for its planned tickets, the highest
// priority first.
func (k *Keeper) list(ctx context.Context) ([]sized, error) {
	repos, err := k.cfg.Repos.List(ctx)
	if err != nil {
		return nil, err
	}
	builds, err := k.cfg.Store.ListBuilds(ctx, k.cfg.Now().Add(-buildsSince))
	if err != nil {
		return nil, err
	}
	var tickets []sized
	origins, found := map[string]bool{}, map[string]int{}
	for _, repo := range repos {
		origin := cmp.Or(vcs.NormalizeRepoURL(repo.OriginURL), repo.LocalPath)
		if origins[origin] {
			continue
		}
		listed, err := k.cfg.Tickets.ListPlanned(ctx, repo)
		if err != nil {
			// Most repositories have no tracker.
			k.cfg.Logger.Debug().Err(err).Str("repo_id", repo.ID).Msg("no planned tickets read")
			continue
		}
		origins[origin] = true
		work := k.workBySize(ctx, repo, builds, listed)
		for _, ticket := range listed {
			found[ticket.ID]++
			size := work(ticket.Estimate)
			if size <= 0 {
				continue
			}
			tickets = append(tickets, sized{
				PlanLeftTicket: domain.PlanLeftTicket{ID: ticket.ID, RepoID: repo.ID, RepoName: repo.DisplayName, Title: ticket.Title, URL: ticket.URL},
				priority:       cmp.Or(ticket.Priority, 5), work: size,
			})
		}
	}
	// Two repositories that list one ticket do not say which of them it is for.
	tickets = slices.DeleteFunc(tickets, func(t sized) bool { return found[t.ID] > 1 })
	slices.SortStableFunc(tickets, func(a, b sized) int { return cmp.Compare(a.priority, b.priority) })
	return tickets, nil
}

// workBySize returns what tickets of a size used before: ones with the same
// estimate, else all of the repository's, else all of them. 0 means that too
// few were built to say.
func (k *Keeper) workBySize(ctx context.Context, repo *models.Repo, builds []domain.TicketBuild, listed []domain.PlannedTicket) func(*int) float64 {
	var here, all []float64
	alike := map[int][]float64{}
	hasEstimates := slices.ContainsFunc(listed, func(t domain.PlannedTicket) bool { return t.Estimate != nil })
	compared := 0
	for _, build := range builds {
		all = append(all, build.Work)
		if build.RepoID != repo.ID {
			continue
		}
		here = append(here, build.Work)
		if !hasEstimates || build.TicketID == "" || compared == maxCompared {
			continue
		}
		compared++
		if estimate := k.estimateOf(ctx, repo, build.TicketID); estimate != nil {
			alike[*estimate] = append(alike[*estimate], build.Work)
		}
	}
	return func(estimate *int) float64 {
		if estimate != nil && len(alike[*estimate]) >= enoughAlike {
			return median(alike[*estimate])
		}
		if len(here) >= enoughOfAll {
			return median(here)
		}
		if len(all) >= enoughOfAll {
			return median(all)
		}
		return 0
	}
}

func (k *Keeper) estimateOf(ctx context.Context, repo *models.Repo, ticketID string) *int {
	if estimate, ok := k.estimate[ticketID]; ok {
		return estimate
	}
	estimate, err := k.cfg.Tickets.GetEstimate(ctx, repo, ticketID)
	if err != nil {
		k.cfg.Logger.Debug().Err(err).Str("ticket", ticketID).Msg("read a ticket's estimate failed")
	}
	k.estimate[ticketID] = estimate
	return estimate
}

func median(values []float64) float64 {
	values = slices.Sorted(slices.Values(values))
	middle := len(values) / 2
	if len(values)%2 == 1 {
		return values[middle]
	}
	return (values[middle-1] + values[middle]) / 2
}
