package upstream

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// ListCronJobs implements SessionCommandHandler.ListCronJobs by delegating to the
// daemon's ListCronJobs connect handler and unwrapping the response message.
func (a *CommandHandlerAdapter) ListCronJobs(ctx context.Context) (*pb.ListCronJobsResponse, error) {
	if a.Commands == nil {
		return nil, errors.New("list_cron_jobs: command server not wired")
	}
	resp, err := a.Commands.ListCronJobs(ctx, connect.NewRequest(&pb.ListCronJobsRequest{}))
	if err != nil {
		return nil, fmt.Errorf("list cron jobs: %w", err)
	}
	return resp.Msg, nil
}

// CreateCronJob implements SessionCommandHandler.CreateCronJob, translating the
// stream command into the daemon's CreateCronJobRequest field-for-field. The
// optional bools and concurrency_policy enum are copied as pointers so their
// unset/set state reaches the daemon unchanged.
func (a *CommandHandlerAdapter) CreateCronJob(ctx context.Context, cmd *pb.CreateCronJobCommand) (*pb.CreateCronJobResponse, error) {
	if a.Commands == nil {
		return nil, errors.New("create_cron_job: command server not wired")
	}
	resp, err := a.Commands.CreateCronJob(ctx, connect.NewRequest(&pb.CreateCronJobRequest{
		RepoId:                  cmd.GetRepoId(),
		Name:                    cmd.GetName(),
		Prompt:                  cmd.GetPrompt(),
		Schedule:                cmd.GetSchedule(),
		Timezone:                cmd.GetTimezone(),
		IsEnabled:               cmd.GetIsEnabled(),
		AgentName:               cmd.GetAgentName(),
		Model:                   cmd.GetModel(),
		Effort:                  cmd.GetEffort(),
		GateCommand:             cmd.GetGateCommand(),
		ShouldRunSetupCommand:   cmd.ShouldRunSetupCommand,
		IsZeroOutput:            cmd.IsZeroOutput,
		ConcurrencyPolicy:       cmd.ConcurrencyPolicy,
		ManagedBy:               cmd.GetManagedBy(),
		TargetChatId:            cmd.GetTargetChatId(),
		MaxConcurrentRunCount:   cmd.GetMaxConcurrentRunCount(),
		ShouldRespectSystemLoad: cmd.GetShouldRespectSystemLoad(),
	}))
	if err != nil {
		return nil, fmt.Errorf("create cron job: %w", err)
	}
	return resp.Msg, nil
}

// UpdateCronJob implements SessionCommandHandler.UpdateCronJob. Every mutable
// field is an optional pointer copied through, so the daemon applies only the
// fields the caller set.
func (a *CommandHandlerAdapter) UpdateCronJob(ctx context.Context, cmd *pb.UpdateCronJobCommand) (*pb.UpdateCronJobResponse, error) {
	if a.Commands == nil {
		return nil, errors.New("update_cron_job: command server not wired")
	}
	resp, err := a.Commands.UpdateCronJob(ctx, connect.NewRequest(&pb.UpdateCronJobRequest{
		Id:                      cmd.GetId(),
		Name:                    cmd.Name,
		Prompt:                  cmd.Prompt,
		Schedule:                cmd.Schedule,
		Timezone:                cmd.Timezone,
		IsEnabled:               cmd.IsEnabled,
		AgentName:               cmd.AgentName,
		Model:                   cmd.Model,
		Effort:                  cmd.Effort,
		GateCommand:             cmd.GateCommand,
		ShouldRunSetupCommand:   cmd.ShouldRunSetupCommand,
		IsZeroOutput:            cmd.IsZeroOutput,
		ConcurrencyPolicy:       cmd.ConcurrencyPolicy,
		ManagedBy:               cmd.ManagedBy,
		TargetChatId:            cmd.TargetChatId,
		MaxConcurrentRunCount:   cmd.MaxConcurrentRunCount,
		ShouldRespectSystemLoad: cmd.ShouldRespectSystemLoad,
	}))
	if err != nil {
		return nil, fmt.Errorf("update cron job: %w", err)
	}
	return resp.Msg, nil
}

// DeleteCronJob implements SessionCommandHandler.DeleteCronJob. The daemon's
// DeleteCronJobResponse carries no payload, so the response is discarded.
func (a *CommandHandlerAdapter) DeleteCronJob(ctx context.Context, id string) error {
	if a.Commands == nil {
		return errors.New("delete_cron_job: command server not wired")
	}
	if _, err := a.Commands.DeleteCronJob(ctx, connect.NewRequest(&pb.DeleteCronJobRequest{Id: id})); err != nil {
		return fmt.Errorf("delete cron job: %w", err)
	}
	return nil
}
