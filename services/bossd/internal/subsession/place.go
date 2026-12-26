// Package subsession works out a session's one level of nesting.
//
// Each source of a parent is stored, or observed, on its own, and precedence is
// applied here on every read: the epic the session was launched or adopted
// into, then the orchestrator it was created from, then its ticket's parent,
// then the PR it is stacked on. So a ticket or an epic that arrives after the
// session was made ranks the same as one known at creation.
package subsession

import (
	"context"
	"strings"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// Sessions reads the rows a placement depends on.
type Sessions interface {
	Get(ctx context.Context, id string) (*models.Session, error)
	// ListByTrackerID returns the unarchived sessions linked to trackerID,
	// oldest first.
	ListByTrackerID(ctx context.Context, trackerID string) ([]*models.Session, error)
	// ListArchivedMerged returns the merged, archived sessions that name a
	// parent.
	ListArchivedMerged(ctx context.Context) ([]domain.ArchivedSubSessions, error)
}

// Placement is where a session nests. The zero value is a top-level session.
type Placement struct {
	// SessionID is the parent session, empty when the parent is a ticket no
	// session works on.
	SessionID string
	// TrackerID is the parent ticket, set when the parent comes from an epic or
	// a sub-issue.
	TrackerID string
}

// Resolver places sessions. Stack and SameOrganization are optional: without them no
// session is stacked and every repo shares one organization.
type Resolver struct {
	Sessions Sessions
	// Stack returns the ids of the sessions sess is stacked on, nearest first.
	Stack func(ctx context.Context, sess *models.Session) []string
	// SameOrganization reports whether two repos belong to one organization.
	SameOrganization func(ctx context.Context, repoID, otherRepoID string) bool
}

// Pass places many sessions, reading each row and ticket once.
type Pass struct {
	r         *Resolver
	byID      map[string]*models.Session
	byTracker map[string][]*models.Session
	archived  []domain.ArchivedSubSessions
	// hasArchived is set once archived was read, even when it came back empty.
	hasArchived bool
}

// NewPass starts a pass that already holds rows, so placing them reads nothing
// twice.
func (r *Resolver) NewPass(rows ...*models.Session) *Pass {
	p := &Pass{r: r, byID: make(map[string]*models.Session, len(rows)), byTracker: map[string][]*models.Session{}}
	for _, row := range rows {
		if row != nil {
			p.byID[row.ID] = row
		}
	}
	return p
}

// Place returns sess's parent. A parent that is itself nested passes sess on to
// its own parent, so nesting is one level deep. A session on a loop of parents
// is top-level.
func (p *Pass) Place(ctx context.Context, sess *models.Session) Placement {
	if sess == nil {
		return Placement{}
	}
	direct := p.direct(ctx, sess)
	top := direct
	seen := map[string]bool{sess.ID: true}
	for top.SessionID != "" {
		if top.SessionID == sess.ID {
			return Placement{}
		}
		if seen[top.SessionID] {
			// A loop above sess that sess is not part of: its own parent is
			// top-level.
			return direct
		}
		seen[top.SessionID] = true
		next := p.direct(ctx, p.get(ctx, top.SessionID))
		if next == (Placement{}) {
			break
		}
		top = next
	}
	return top
}

// ArchivedMerged counts the merged, archived sessions nested under sess's
// parent, or under sess when it has none; at is Place's answer for sess. Those
// sessions are listed nowhere, so a parent's rollup needs their number. One
// whose own parent is itself nested is not followed up to the grandparent.
func (p *Pass) ArchivedMerged(ctx context.Context, sess *models.Session, at Placement) int {
	ticket, parent := at.TrackerID, at.SessionID
	if at == (Placement{}) {
		ticket, parent = deref(sess.TrackerID), sess.ID
	}
	total := 0
	for _, archived := range p.archivedMerged(ctx) {
		like := archived.Like
		named := (parent != "" && deref(like.ParentSessionID) == parent) ||
			(ticket != "" && (deref(like.EpicTrackerID) == ticket || deref(like.ParentTrackerID) == ticket))
		if !named {
			continue
		}
		got := p.Place(ctx, like)
		var counts bool
		switch {
		case at == (Placement{}):
			counts = got.SessionID == sess.ID
		case at.TrackerID != "":
			// The ticket may have no session, so the organization is checked
			// against sess, a sibling.
			counts = got.TrackerID == at.TrackerID && p.sameTicket(ctx, at.TrackerID, sess, like)
		default:
			counts = got == at
		}
		if counts {
			total += archived.Count
		}
	}
	return total
}

func (p *Pass) archivedMerged(ctx context.Context) []domain.ArchivedSubSessions {
	if !p.hasArchived {
		rows, err := p.r.Sessions.ListArchivedMerged(ctx)
		if err != nil {
			rows = nil
		}
		p.archived, p.hasArchived = rows, true
	}
	return p.archived
}

// direct is the parent the highest-ranked source names, before the one-level
// rule.
func (p *Pass) direct(ctx context.Context, sess *models.Session) Placement {
	if sess == nil {
		return Placement{}
	}
	// An epic run's session nests under its own ticket's parent when the
	// tracker named one, which is exact when one run drives several epics, and
	// under the epic the run named otherwise.
	if deref(sess.EpicTrackerID) != "" {
		ref := sess.ParentTrackerID
		if deref(ref) == "" {
			ref = sess.EpicTrackerID
		}
		if at, ok := p.ticket(ctx, sess, ref); ok {
			return at
		}
	}
	if id := deref(sess.ParentSessionID); id != "" && p.eligible(ctx, p.get(ctx, id), sess) {
		return Placement{SessionID: id}
	}
	if at, ok := p.ticket(ctx, sess, sess.ParentTrackerID); ok {
		return at
	}
	if p.r.Stack != nil {
		for _, id := range p.r.Stack(ctx, sess) {
			if p.eligible(ctx, p.get(ctx, id), sess) {
				return Placement{SessionID: id}
			}
		}
	}
	return Placement{}
}

// ticket places sess under the parent ticket ref, on its oldest eligible
// session when one works on it.
func (p *Pass) ticket(ctx context.Context, sess *models.Session, ref *string) (Placement, bool) {
	id := deref(ref)
	if id == "" || id == deref(sess.TrackerID) {
		return Placement{}, false
	}
	at := Placement{TrackerID: id}
	for _, candidate := range p.tracked(ctx, id) {
		if p.sameTicket(ctx, id, candidate, sess) && p.eligible(ctx, candidate, sess) {
			at.SessionID = candidate.ID
			break
		}
	}
	return at, true
}

// sameTicket reports whether id names one ticket for both sessions: a tracker's
// keys are per organization, and a GitHub issue number names a ticket only
// within its own repo.
func (p *Pass) sameTicket(ctx context.Context, id string, a, b *models.Session) bool {
	if a.RepoID == b.RepoID {
		return true
	}
	if strings.HasPrefix(id, "GH-") {
		return false
	}
	return p.r.SameOrganization == nil || p.r.SameOrganization(ctx, a.RepoID, b.RepoID)
}

// eligible reports whether parent may hold child: another, unarchived session
// of the same organization.
func (p *Pass) eligible(ctx context.Context, parent, child *models.Session) bool {
	if parent == nil || parent.ID == child.ID || parent.ArchivedAt != nil {
		return false
	}
	return parent.RepoID == child.RepoID || p.r.SameOrganization == nil || p.r.SameOrganization(ctx, parent.RepoID, child.RepoID)
}

// get returns the row, or nil when it is gone or unreadable.
func (p *Pass) get(ctx context.Context, id string) *models.Session {
	if row, ok := p.byID[id]; ok {
		return row
	}
	row, err := p.r.Sessions.Get(ctx, id)
	if err != nil {
		row = nil
	}
	p.byID[id] = row
	return row
}

func (p *Pass) tracked(ctx context.Context, trackerID string) []*models.Session {
	if rows, ok := p.byTracker[trackerID]; ok {
		return rows
	}
	rows, err := p.r.Sessions.ListByTrackerID(ctx, trackerID)
	if err != nil {
		rows = nil
	}
	p.byTracker[trackerID] = rows
	return rows
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
