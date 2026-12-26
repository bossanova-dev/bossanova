package server

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// cronTargetRepo checks that a cron job may post into chatID and returns the
// repository of the chat's session. The chat must be a coordinator or operator
// chat, which automation never replaces, in a session that is not archived. The
// chat read is bound to the caller's authorization, so a cloud command reaches
// only a chat it was authorized for (BOS-2659).
func (s *Server) cronTargetRepo(ctx context.Context, chatID string) (string, error) {
	chat, err := s.agentChats.GetByAgentSessionID(ctx, chatID)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && chat == nil) {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("no chat %s on this machine", chatID))
	}
	if errors.Is(err, domain.ErrCloudTarget) {
		return "", connect.NewError(connect.CodePermissionDenied, err)
	}
	if err != nil {
		return "", connect.NewError(connect.CodeInternal, fmt.Errorf("get target chat: %w", err))
	}
	if chat.Role != domain.AgentChatRoleCoordinator && chat.Role != domain.AgentChatRoleOperator {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("chat %s cannot be woken on a schedule: only a coordinator or operator chat can", chatID))
	}
	sess, err := s.sessions.Get(ctx, chat.SessionID)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && sess == nil) {
		return "", connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the session of chat %s no longer exists", chatID))
	}
	if err != nil {
		return "", connect.NewError(connect.CodeInternal, fmt.Errorf("get target chat session: %w", err))
	}
	if sess.ArchivedAt != nil {
		return "", connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the session of chat %s is archived", chatID))
	}
	return sess.RepoID, nil
}

// cronTargetPolicy refuses cancel_in_progress on a chat job: cancelling would
// cut off a conversation a person is part of.
func cronTargetPolicy(targetChatID string, policy models.CronJobConcurrencyPolicy) error {
	if targetChatID != "" && policy == models.CronJobConcurrencyPolicyCancelInProgress {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("cancel-in-progress cannot be used with a target chat, because it would cancel a conversation; use skip or allow-concurrent"))
	}
	return nil
}

// cronCreateTarget validates a new job's target chat and returns the job's
// repository, which a chat job may leave for the chat to supply.
func (s *Server) cronCreateTarget(ctx context.Context, repoID, chatID string, policy models.CronJobConcurrencyPolicy) (string, error) {
	if chatID == "" {
		return repoID, nil
	}
	if err := cronTargetPolicy(chatID, policy); err != nil {
		return "", err
	}
	chatRepo, err := s.cronTargetRepo(ctx, chatID)
	if err != nil {
		return "", err
	}
	if repoID != "" && repoID != chatRepo {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("chat %s belongs to another repository", chatID))
	}
	return chatRepo, nil
}

// applyCronUpdateTarget applies an update's target chat and checks the job it
// leaves behind. The chat is checked again when the job is switched on, so a
// job disabled for a lost chat cannot be re-enabled onto it. Retargeting or
// re-enabling clears the reason bossd disabled the job.
func (s *Server) applyCronUpdateTarget(ctx context.Context, msg *pb.UpdateCronJobRequest, existing *domain.CronJob, params *domain.UpdateCronJobParams) error {
	target := existing.TargetChatID
	if msg.TargetChatId != nil {
		target = strings.TrimSpace(*msg.TargetChatId)
		params.TargetChatID = &target
	}
	policy := existing.ConcurrencyPolicy
	if params.ConcurrencyPolicy != nil {
		policy = *params.ConcurrencyPolicy
	}
	if err := cronTargetPolicy(target, policy); err != nil {
		return err
	}
	enabling := msg.IsEnabled != nil && *msg.IsEnabled
	if msg.TargetChatId == nil && !enabling {
		return nil
	}
	if target != "" {
		chatRepo, err := s.cronTargetRepo(ctx, target)
		if err != nil {
			return err
		}
		if chatRepo != existing.RepoID {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("chat %s belongs to another repository", target))
		}
	}
	noReason := ""
	params.DisabledReason = &noReason
	return nil
}
