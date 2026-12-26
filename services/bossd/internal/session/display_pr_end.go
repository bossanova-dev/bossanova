package session

import (
	"context"
	"errors"
	"slices"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// How the display poller learns a PR ended: it is the first reader of GitHub
// after a delivery, so the webhook dispatcher asks it who still waits.

// SetBaseAdvanceNotifier wires the Dispatcher's post-merge base-advance hook
// onto the terminal reconcile. This read is often the first to see a merge, and
// once it lands Merged the state poller stops looking at the session, so
// without the hook here the keep-current sweep (BOS-521) would be skipped.
// nil-safe.
func (p *DisplayPoller) SetBaseAdvanceNotifier(n BaseAdvanceNotifier) {
	p.baseAdvance = n
}

// AwaitsPREnd reports whether a session on the PR still waits for GitHub to
// report it merged or closed. It reads only the store and the tracker. A store
// error counts as waiting.
func (p *DisplayPoller) AwaitsPREnd(ctx context.Context, repoOriginURL string, prNumber int) bool {
	repo, err := p.repos.GetByOriginURL(ctx, repoOriginURL)
	if err != nil {
		return !errors.Is(err, domain.ErrNotFound)
	}
	sessions, err := p.sessions.ListActive(ctx, repo.ID)
	if err != nil {
		return true
	}
	return slices.ContainsFunc(sessions, func(sess *models.Session) bool {
		if sess.PRNumber == nil || *sess.PRNumber != prNumber {
			return false
		}
		entry := p.tracker.Get(sess.ID)
		return entry == nil || !isTerminalDisplayStatus(entry.Status)
	})
}
