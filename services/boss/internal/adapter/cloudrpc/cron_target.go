package cloudrpc

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"

	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// errCronTargetDropped reports a server that answered a cron write without the
// chat it named.
var errCronTargetDropped = connect.NewError(connect.CodeUnimplemented, errors.New("the server does not support a cron job that wakes a chat yet; the target chat was not set"))

// createdWithTarget returns the created job. An older server drops the chat, so
// the job would start a new session on every fire: take it back.
func (c *RemoteClient) createdWithTarget(ctx context.Context, daemonID string, job *pb.CronJob, target string) (*pb.CronJob, error) {
	if job.GetTargetChatId() == target {
		return job, nil
	}
	if err := c.DeleteCronJobOn(ctx, daemonID, job.GetId()); err != nil {
		return nil, rpcerror.WrapError(fmt.Errorf("%w; remove cron job %s by hand: %w", errCronTargetDropped, job.GetId(), err))
	}
	return nil, rpcerror.WrapError(errCronTargetDropped)
}

// updatedWithTarget returns the updated job, unless the request named a chat
// that the server did not keep.
func updatedWithTarget(job *pb.CronJob, target *string) (*pb.CronJob, error) {
	if target != nil && job.GetTargetChatId() != *target {
		return nil, rpcerror.WrapError(errCronTargetDropped)
	}
	return job, nil
}
