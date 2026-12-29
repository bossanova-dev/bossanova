package planleft

import (
	"context"
	"slices"

	"github.com/recurser/bossd/internal/domain"
)

// build brings the chosen tickets forward: it notes how far their sessions
// are, stops them all at the share kept for the person, and starts the next.
func (k *Keeper) build(ctx context.Context, account *domain.AgentAccount, offer Offer, tickets []domain.PlanLeftTicket) ([]domain.PlanLeftTicket, error) {
	before := slices.Clone(tickets)
	reserved, working := k.note(ctx, tickets)
	left := offer.left()
	if left <= 0 {
		k.pause(ctx, offer, tickets, working)
	}
	if !slices.Equal(before, tickets) {
		if err := k.save(ctx, account.ID, tickets); err != nil {
			return tickets, err
		}
	}
	if left <= 0 || len(working) >= atOnce || offer.ResetsAt.Sub(k.cfg.Now()) < lastStart {
		return tickets, nil
	}
	next := slices.IndexFunc(tickets, func(t domain.PlanLeftTicket) bool {
		return t.State == domain.PlanLeftWaiting && t.Share <= left-reserved+rounding
	})
	if next < 0 {
		return tickets, nil
	}
	if tooMany, err := k.tooManyWaiting(ctx, k.cfg.Settings()); err != nil || tooMany {
		return tickets, err
	}
	// Noted first, so that a daemon that stops during the start does not start
	// it again.
	ticket := &tickets[next]
	ticket.State = domain.PlanLeftBuilding
	if err := k.save(ctx, account.ID, tickets); err != nil {
		return tickets, err
	}
	if row, err := k.cfg.Store.Get(ctx, account.ID); err != nil || !slices.Contains(row.Tickets, *ticket) {
		return row.Tickets, err // they took it off just now
	}
	offer.Tickets = slices.Clone(tickets)
	k.show(account.ID, offer)
	sessionID, err := k.cfg.Start(ctx, account, *ticket)
	if err != nil {
		k.cfg.Logger.Warn().Err(err).Str("ticket", ticket.ID).Msg("a chosen ticket could not start")
		ticket.State = domain.PlanLeftFailed
	}
	ticket.SessionID = sessionID
	return tickets, k.save(ctx, account.ID, tickets)
}

// note updates the tickets that are being built, and returns the ones an agent
// works on and the share those may still use.
func (k *Keeper) note(ctx context.Context, tickets []domain.PlanLeftTicket) (reserved float64, working []int) {
	for i := range tickets {
		ticket := &tickets[i]
		if ticket.State != domain.PlanLeftBuilding {
			continue
		}
		if ticket.SessionID == "" {
			ticket.State = domain.PlanLeftFailed
			continue
		}
		session, err := k.cfg.Session(ctx, ticket.SessionID)
		switch {
		case err != nil:
			k.cfg.Logger.Warn().Err(err).Str("session_id", ticket.SessionID).Msg("see how far a chosen ticket is failed")
			fallthrough
		case session.IsWorking:
			reserved += ticket.Share
			working = append(working, i)
		case session.HasPR:
			ticket.State = domain.PlanLeftBuilt
		case session.IsGone:
			ticket.State = domain.PlanLeftFailed
		}
	}
	return reserved, working
}

func (k *Keeper) pause(ctx context.Context, offer Offer, tickets []domain.PlanLeftTicket, working []int) {
	for _, i := range working {
		if err := k.cfg.Pause(ctx, tickets[i].SessionID, offer.ResetsAt); err != nil {
			k.cfg.Logger.Warn().Err(err).Str("session_id", tickets[i].SessionID).Msg("a build could not be paused at the share kept for the person")
			continue
		}
		tickets[i].State = domain.PlanLeftPaused
	}
}

// save stores the tickets, without those the person took off meanwhile.
func (k *Keeper) save(ctx context.Context, accountID string, tickets []domain.PlanLeftTicket) error {
	return k.update(ctx, accountID, func(row *domain.PlanLeft) {
		for i := range row.Tickets {
			if at := slices.IndexFunc(tickets, func(t domain.PlanLeftTicket) bool {
				return t.ID == row.Tickets[i].ID && t.RepoID == row.Tickets[i].RepoID
			}); at >= 0 {
				row.Tickets[i] = tickets[at]
			}
		}
	})
}
