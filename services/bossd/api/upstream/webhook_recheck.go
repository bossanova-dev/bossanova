package upstream

import (
	"context"
	"fmt"
	"time"

	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/kit/vcs"
)

// defaultEndRecheckDelays are the waits between the re-reads of a PR a delivery
// said had ended. GitHub usually agrees on the first read, so these cover a
// read that failed, was rate limited, or raced the merge. After the last one
// the scheduled pollers own the PR.
var defaultEndRecheckDelays = []time.Duration{
	2 * time.Second, 5 * time.Second, 15 * time.Second, 45 * time.Second, 2 * time.Minute,
}

// endRecheckReadTimeout bounds one re-read.
const endRecheckReadTimeout = 30 * time.Second

// PREndAwaiter is a PRRefresher that can say, without reading GitHub, whether a
// session on the PR still waits for GitHub to report it merged or closed
// (session.DisplayPoller).
type PREndAwaiter interface {
	AwaitsPREnd(ctx context.Context, repoOriginURL string, prNumber int) bool
}

// recheckPREnd re-reads a PR a delivery said had ended until GitHub agrees or
// the delays run out. It changes nothing itself: each re-read is the same
// GitHub refresh a delivery runs. It returns at once, runs one sequence per PR
// however many deliveries repeat the claim, and reads nothing once no local
// session waits on the PR.
func (d *WebhookDispatcher) recheckPREnd(ctx context.Context, repoOriginURL string, prNumber int) {
	awaiter, ok := d.refresher.(PREndAwaiter)
	if !ok || !awaiter.AwaitsPREnd(ctx, repoOriginURL, prNumber) {
		return
	}
	key := fmt.Sprintf("%s#%d", vcs.NormalizeRepoURL(repoOriginURL), prNumber)
	d.endRecheckMu.Lock()
	defer d.endRecheckMu.Unlock()
	if d.endRechecking[key] {
		return
	}
	if d.endRechecking == nil {
		d.endRechecking = make(map[string]bool)
	}
	d.endRechecking[key] = true

	// Detached from the delivery and its stream: a reconnect must not drop the
	// re-reads of a real merge.
	detached := context.WithoutCancel(ctx)
	done := safego.Go(d.logger, func() {
		defer func() {
			d.endRecheckMu.Lock()
			defer d.endRecheckMu.Unlock()
			delete(d.endRechecking, key)
		}()
		for _, delay := range defaultEndRecheckDelays {
			d.recheckSleep(delay)
			if !d.rereadPREnd(detached, awaiter, repoOriginURL, prNumber) {
				return
			}
		}
	})
	if d.evalDoneHook != nil {
		d.evalDoneHook(done)
	}
}

// rereadPREnd refreshes the PR once if a session still waits for its end, and
// reports whether one still does.
func (d *WebhookDispatcher) rereadPREnd(ctx context.Context, awaiter PREndAwaiter, repoOriginURL string, prNumber int) bool {
	ctx, cancel := context.WithTimeout(ctx, endRecheckReadTimeout)
	defer cancel()
	if !awaiter.AwaitsPREnd(ctx, repoOriginURL, prNumber) {
		return false
	}
	if d.invalidator != nil {
		d.invalidator.InvalidatePR(repoOriginURL, prNumber)
	}
	if err := d.refresher.RefreshPR(ctx, repoOriginURL, prNumber); err != nil {
		d.logger.Warn().Err(err).
			Str("repo_origin_url", repoOriginURL).
			Int("pull_request", prNumber).
			Msg("webhook: re-read of an ended PR failed")
	}
	return awaiter.AwaitsPREnd(ctx, repoOriginURL, prNumber)
}
