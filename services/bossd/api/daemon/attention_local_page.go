package server

import (
	"context"
	"errors"
	"strings"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// localHeadPage returns the proof page this daemon published for the
// session's current head, from its own proof_page_links row, when the
// comment-derived record names no page for that head; otherwise it is empty.
// The row is in SQLite, so a restarted daemon serves the page before any
// comment read. The comments are the shared record, so a page they name for
// head wins, and a row for any other head is never read. The URL keeps its
// #k= key fragment: the local socket serves it whole, and the cloud redaction
// strips it before bosso.
func (s *Server) localHeadPage(ctx context.Context, row *models.Session, head string) string {
	if s.proofPageLinks == nil || row == nil || row.PRNumber == nil || head == "" {
		return ""
	}
	if s.evidence != nil {
		if proof, ok := s.evidence.Proof(row.ID, head); ok && proof.Page != "" && strings.EqualFold(proof.Head, head) {
			return ""
		}
	}
	link, err := s.proofPageLinks.GetByHead(ctx, row.RepoID, *row.PRNumber, head)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			s.logger.Warn().Err(err).Str("session_id", row.ID).Int("pr_number", *row.PRNumber).Msg("read this daemon's proof page link failed")
		}
		return ""
	}
	return link.PageURL
}
