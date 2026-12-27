package server

import (
	"context"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
	"github.com/recurser/bossd/internal/subsession"
)

// attentionBatch carries the per-session reads a list answers with one query
// each rather than one per session. A nil map means that read was not
// prefetched (or the batch failed), and hydrateAttention falls back to its
// per-session read.
type attentionBatch struct {
	snapshots map[string]domain.CheckSnapshot
	pageLinks map[domain.ProofPageLinkKey]domain.ProofPageLink
	nesting   *subsession.Pass
	// humanTasks holds every session's open tasks once hasHumanTasks is set.
	humanTasks    map[string][]domain.HumanTask
	hasHumanTasks bool
}

// prefetchAttention loads, for every listed session with a display entry, the
// latest check snapshot and the proof page link of its head.
func (s *Server) prefetchAttention(ctx context.Context, sessions []*pb.Session, rows map[string]*models.Session, entries map[string]*status.DisplayEntry) *attentionBatch {
	b := &attentionBatch{}
	if s.nesting != nil {
		listed := make([]*models.Session, 0, len(rows))
		for _, row := range rows {
			listed = append(listed, row)
		}
		b.nesting = s.nesting.NewPass(listed...)
	}
	if s.humanTasks != nil {
		tasks, err := s.humanTasks.List(ctx, "", false)
		if err != nil {
			s.logger.Warn().Err(err).Msg("ListSessions: batch open human tasks failed; reading per session")
		} else {
			b.humanTasks, b.hasHumanTasks = make(map[string][]domain.HumanTask), true
			for _, task := range tasks {
				b.humanTasks[task.SessionID] = append(b.humanTasks[task.SessionID], task)
			}
		}
	}
	var snapshotIDs []string
	var linkKeys []domain.ProofPageLinkKey
	for _, p := range sessions {
		e := entries[p.GetId()]
		if e == nil {
			continue
		}
		snapshotIDs = append(snapshotIDs, p.GetId())
		if key, ok := localHeadPageKey(rows[p.GetId()], e.HeadSHA); ok {
			linkKeys = append(linkKeys, key)
		}
	}
	if s.checkSnapshots != nil && len(snapshotIDs) > 0 {
		snaps, err := s.checkSnapshots.ListLatestBySessions(ctx, snapshotIDs)
		if err != nil {
			s.logger.Warn().Err(err).Msg("ListSessions: batch latest check snapshots failed; reading per session")
		} else {
			b.snapshots = snaps
		}
	}
	if s.proofPageLinks != nil && len(linkKeys) > 0 {
		links, err := s.proofPageLinks.ListByHeads(ctx, linkKeys)
		if err != nil {
			s.logger.Warn().Err(err).Msg("ListSessions: batch proof page links failed; reading per session")
		} else {
			b.pageLinks = links
		}
	}
	return b
}

// sessionHumanTasks reads a session's open tasks, from the prefetched batch when
// there is one.
func (s *Server) sessionHumanTasks(ctx context.Context, sessionID string, b *attentionBatch) []domain.HumanTask {
	if b != nil && b.hasHumanTasks {
		return b.humanTasks[sessionID]
	}
	return s.openHumanTasks(ctx, sessionID)
}

// localHeadPageKey is the proof_page_links key localHeadPage reads for a
// session's head, or false when it reads none.
func localHeadPageKey(row *models.Session, head string) (domain.ProofPageLinkKey, bool) {
	if row == nil || row.PRNumber == nil || head == "" {
		return domain.ProofPageLinkKey{}, false
	}
	return domain.ProofPageLinkKey{RepoID: row.RepoID, PRNumber: *row.PRNumber, HeadSHA: head}, true
}

// latestSnapshotChecks returns the checks of the session's newest snapshot when
// it is for head, else nil.
func (s *Server) latestSnapshotChecks(ctx context.Context, sessionID, head string, b *attentionBatch) []vcs.CheckResult {
	if s.checkSnapshots == nil {
		return nil
	}
	if b != nil && b.snapshots != nil {
		if snap, ok := b.snapshots[sessionID]; ok && snap.HeadSHA == head {
			return snapshotChecks(snap)
		}
		return nil
	}
	if snaps, err := s.checkSnapshots.ListBySession(ctx, sessionID, 1); err == nil && len(snaps) > 0 && snaps[0].HeadSHA == head {
		return snapshotChecks(snaps[0])
	}
	return nil
}

// proofPageLink reads the link this daemon published for the head, from the
// prefetched batch when it covers the key.
func (s *Server) proofPageLink(ctx context.Context, row *models.Session, head string, b *attentionBatch) (domain.ProofPageLink, error) {
	if b != nil && b.pageLinks != nil {
		if link, ok := b.pageLinks[domain.ProofPageLinkKey{RepoID: row.RepoID, PRNumber: *row.PRNumber, HeadSHA: head}]; ok {
			return link, nil
		}
		return domain.ProofPageLink{}, domain.ErrNotFound
	}
	return s.proofPageLinks.GetByHead(ctx, row.RepoID, *row.PRNumber, head)
}
