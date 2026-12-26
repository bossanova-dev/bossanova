package server

import (
	"context"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/daemon/trackerref"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/subsession"
)

// ticketParentTimeout bounds the lookup of a ticket's parent, which runs after
// the call that set the ticket has been answered.
const ticketParentTimeout = 20 * time.Second

// SessionParentStore is what nesting reads and records
// (*db.SQLiteSessionStore).
type SessionParentStore interface {
	subsession.Sessions
	SetParentTracker(ctx context.Context, id, expectedTrackerID, parentTrackerID string) (bool, error)
}

// TicketParentReader reads the parent of a ticket in a repo's tracker.
type TicketParentReader interface {
	ParentTicket(ctx context.Context, repo *models.Repo, id string) (string, error)
}

// newNesting builds the resolver, or nil when no store is wired.
func (s *Server) newNesting(cfg Config) *subsession.Resolver {
	if cfg.SessionParents == nil {
		return nil
	}
	r := &subsession.Resolver{Sessions: cfg.SessionParents, Stack: s.stackedOnSessions}
	if keyScope := cfg.TrackerIssueLeaseKeyScope; keyScope != nil {
		scopes := &subsession.OrganizationScopes{Changed: s.PokeNesting, Logger: s.logger, Lookup: func(ctx context.Context, repoID string) (string, error) {
			repo, err := s.repos.Get(ctx, repoID)
			if err != nil {
				return "", err
			}
			ref, err := keyScope(ctx, repo.OriginURL)
			if err != nil {
				return "", err
			}
			return string(ref.ScopeKind) + ":" + ref.ScopeID, nil
		}}
		r.SameOrganization = scopes.SameOrganization
	}
	return r
}

// stackedOnSessions returns the sessions whose PR sess's PR is stacked on,
// nearest first.
func (s *Server) stackedOnSessions(ctx context.Context, sess *models.Session) []string {
	if s.stacks == nil || sess.PRNumber == nil {
		return nil
	}
	stack, ok := s.stacks.Stack(sess.ID)
	if !ok {
		return nil
	}
	var ids []string
	for _, parent := range stack.StackedOn {
		rows, err := s.sessions.ListByRepoAndPR(ctx, sess.RepoID, parent.Number)
		if err != nil {
			s.logger.Debug().Err(err).Str("session", sess.ID).Msg("nesting: list stacked-on sessions")
			continue
		}
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
	}
	return ids
}

// hydrateSubSession sets where the session nests, and how many merged sessions
// of its group are archived. pass may be nil.
func (s *Server) hydrateSubSession(ctx context.Context, p *pb.Session, row *models.Session, pass *subsession.Pass) {
	p.ParentSessionId, p.ParentTrackerId, p.ParentArchivedMergedCount = nil, nil, 0
	if s.nesting == nil || row == nil {
		return
	}
	if pass == nil {
		pass = s.nesting.NewPass(row)
	}
	at := pass.Place(ctx, row)
	p.ParentSessionId, p.ParentTrackerId = optionalString(at.SessionID), optionalString(at.TrackerID)
	if row.ArchivedAt == nil {
		p.ParentArchivedMergedCount = uint32(pass.ArchivedMerged(ctx, row, at)) // #nosec G115 -- a count of this daemon's rows
	}
}

func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// epicTicket returns the epic ticket a caller named, or nil when it is not a
// ticket id. Only an id is stored: it travels in plaintext.
func epicTicket(named string) *string {
	id, ok := trackerref.ParseID(strings.TrimSpace(named))
	if !ok {
		return nil
	}
	return &id
}

// orchestratorParent returns the session a new session nests under because it
// was created from it: a live orchestrator session of this daemon. Anything
// else is ignored, never refused, since the id comes from the caller's
// environment. Whether the two share an organization is decided on every read,
// so a create neither waits for the answer nor loses the link to not having it.
func (s *Server) orchestratorParent(ctx context.Context, creatorID string) *string {
	if s.nesting == nil || creatorID == "" {
		return nil
	}
	creator, err := s.sessions.Get(ctx, creatorID)
	if err != nil || creator == nil || !creator.IsOrchestrator || creator.ArchivedAt != nil {
		return nil
	}
	return &creator.ID
}

// RefreshTicketParent reads the parent of the session's ticket and records it,
// in the background: it must never delay or fail the write that set the ticket.
// A lookup that fails leaves what is stored. The tracker is read when a ticket
// is set and not again, so a later re-parenting there is not followed.
func (s *Server) RefreshTicketParent(sessionID string) {
	if s.parents == nil || s.ticketParents == nil {
		return
	}
	safego.Go(s.logger, func() {
		ctx, cancel := context.WithTimeout(context.Background(), ticketParentTimeout)
		defer cancel()
		s.refreshTicketParent(ctx, sessionID)
	})
}

func (s *Server) refreshTicketParent(ctx context.Context, sessionID string) {
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil || sess == nil || sess.TrackerID == nil || *sess.TrackerID == "" {
		return
	}
	repo, err := s.repos.Get(ctx, sess.RepoID)
	if err != nil {
		return
	}
	parent, err := s.ticketParents.ParentTicket(ctx, repo, *sess.TrackerID)
	if err != nil {
		s.logger.Debug().Err(err).Str("session", sessionID).Msg("nesting: read ticket parent")
		return
	}
	s.recordTicketParent(ctx, sess, parent)
}

// noteTicketParent records a new session's ticket parent. It comes with a
// picked issue; otherwise it is read in the background, so a slow tracker never
// delays or fails the create.
func (s *Server) noteTicketParent(ctx context.Context, sess *models.Session, msg *pb.CreateSessionRequest) {
	if picked := msg.GetTrackerIssue(); picked.GetParentExternalId() != "" && picked.GetExternalId() == msg.GetTrackerId() {
		if parent := epicTicket(picked.GetParentExternalId()); parent != nil {
			s.recordTicketParent(ctx, sess, *parent)
		}
	} else if msg.GetTrackerId() != "" {
		s.RefreshTicketParent(sess.ID)
	}
}

// recordTicketParent stores the ticket's parent and announces the session when
// that changed it.
func (s *Server) recordTicketParent(ctx context.Context, sess *models.Session, parent string) {
	if s.parents == nil || sess.TrackerID == nil {
		return
	}
	if (sess.ParentTrackerID == nil && parent == "") || (sess.ParentTrackerID != nil && *sess.ParentTrackerID == parent) {
		return
	}
	written, err := s.parents.SetParentTracker(ctx, sess.ID, *sess.TrackerID, parent)
	if err != nil {
		s.logger.Warn().Err(err).Str("session", sess.ID).Msg("nesting: record ticket parent")
		return
	}
	if !written || s.onSessionUpdated == nil {
		return
	}
	updated, err := s.sessions.Get(ctx, sess.ID)
	if err != nil {
		return
	}
	s.onSessionUpdated(ctx, s.sessionProtoWithRepo(ctx, updated))
}
