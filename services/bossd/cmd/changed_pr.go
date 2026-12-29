package main

import (
	"context"
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/recurser/bossalib/kit/vcs"
)

// readChangedPR reads a PR the change probe found changed, everywhere a webhook
// for it would. The readers share one cached read of it.
func (w *daemonWiring) readChangedPR(ctx context.Context, repoOriginURL string, prNumber int) {
	w.ghProvider.InvalidatePR(repoOriginURL, prNumber)
	w.prWaits.NotifyPR(repoOriginURL, prNumber)
	w.poller.PollPR(ctx, repoOriginURL, prNumber)
	logger := log.With().Str("repo_origin_url", repoOriginURL).Int("pull_request", prNumber).Logger()
	if owner, name, ok := strings.Cut(vcs.GitHubNWO(repoOriginURL), "/"); ok {
		if err := w.callbackEvaluator.EvaluatePR(ctx, owner, name, prNumber); err != nil {
			logger.Warn().Err(err).Msg("change probe: evaluate callbacks")
		}
	}
	if err := w.displayPoller.RefreshPRWithoutWebhookCredit(ctx, repoOriginURL, prNumber); err != nil {
		logger.Warn().Err(err).Msg("change probe: refresh PR")
	}
}
