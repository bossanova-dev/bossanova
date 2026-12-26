package daemonrpc

import (
	"context"

	"github.com/recurser/boss/internal/adapter/rpcerror"
	"github.com/recurser/bossalib/kit/daemoncaps"
)

// requireCronTargetChat probes the daemon before a cron write that names a
// chat, so an older daemon cannot drop the field and schedule a job that starts
// a new session on every fire. A write naming no chat needs no probe.
func (c *LocalClient) requireCronTargetChat(ctx context.Context, targetChatID string) error {
	if targetChatID == "" {
		return nil
	}
	if err := daemoncaps.Require(ctx, c.rpc, daemoncaps.CronTargetChat); err != nil {
		return rpcerror.WrapError(err)
	}
	return nil
}
