package cron

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/cronutil"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/callback"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

// Skip reasons of a fire into an existing chat, alongside the SkipReason*
// constants in scheduler.go.
const (
	// SkipReasonChatBusy: the chat was working, rate limited or waiting on an
	// answer.
	SkipReasonChatBusy = "chat_busy"
	// SkipReasonChatDraft: unsent text sat in the chat's input box.
	SkipReasonChatDraft = "chat_draft_pending"
	// SkipReasonTargetGone: the chat or its session is gone; the job is now
	// disabled.
	SkipReasonTargetGone = "target_gone"
)

// ChatLookup reads the chat a job targets. db.AgentChatStore satisfies it; its
// reads never return a trashed chat.
type ChatLookup interface {
	GetByAgentSessionID(ctx context.Context, agentSessionID string) (*domain.AgentChat, error)
}

// ChatDeliverer posts message into the chat as a submitted turn, waking it if
// it is asleep. It is the callback worker's delivery: an occupied input box is
// callback.ErrComposerOccupied and nothing is typed.
type ChatDeliverer func(ctx context.Context, agentSessionID, message string) error

// ChatActivity is what a target chat is doing, as far as a fire cares.
type ChatActivity int

const (
	// ChatActivityFree: a turn posted now starts straight away. Idle, asleep,
	// waiting on background work, or not reported.
	ChatActivityFree ChatActivity = iota
	// ChatActivityWorking: mid-turn or rate limited, so a turn posted now queues.
	ChatActivityWorking
	// ChatActivityAsking: a question is pending.
	ChatActivityAsking
)

// SetChatDeliverer wires chat delivery, which needs the daemon server and so is
// built after the scheduler. Call before Start.
func (s *Scheduler) SetChatDeliverer(d ChatDeliverer) {
	s.deliver = d
}

// fireIntoChat is fireWith for a job with a target chat: the same gate, login
// and quota checks, then the prompt is posted into the chat. It creates no
// session.
func (s *Scheduler) fireIntoChat(ctx context.Context, job *domain.CronJob, scheduled bool, logger zerolog.Logger) (string, error) {
	logger = logger.With().Str("target_chat_id", job.TargetChatID).Logger()
	chat, reason := s.targetChat(ctx, job, logger)
	if chat == nil {
		return reason, nil
	}
	repo, err := s.repos.Get(ctx, job.RepoID)
	if err != nil {
		return "", s.failChatFire(ctx, job, fmt.Errorf("load repo for cron job %s: %w", job.ID, err), logger)
	}
	if scheduled && s.skipForQuota(ctx, job, repo, logger) {
		return SkipReasonQuotaReserved, nil
	}
	if reason := s.gateBlocks(ctx, job, repo, logger); reason != "" {
		return reason, nil
	}
	// The turn runs on the chat's agent and model, not the job's.
	login := *job
	login.AgentName, login.Model = chat.AgentName, chat.Model
	if err := s.checkAgentLogin(ctx, &login, scheduled, logger); err != nil {
		return "", err
	}
	if s.chatTakesNoTurn(job) {
		s.recordBlockedFire(ctx, job, domain.CronJobOutcomeChatBusy, logger)
		logger.Info().Msg("fire: target chat is busy; skipping")
		return SkipReasonChatBusy, nil
	}
	return s.postIntoChat(ctx, job, scheduled, logger)
}

// targetChat returns the job's chat. A chat or session that is gone disables
// the job with the reason: archiving and deleting a session already do that in
// the store, and this covers a chat removed on its own.
func (s *Scheduler) targetChat(ctx context.Context, job *domain.CronJob, logger zerolog.Logger) (*domain.AgentChat, string) {
	if s.chats == nil {
		logger.Warn().Msg("fire: no chat store wired; skipping")
		return nil, SkipReasonDBFetchError
	}
	chat, err := s.chats.GetByAgentSessionID(ctx, job.TargetChatID)
	if errors.Is(err, domain.ErrNotFound) {
		s.disableJob(ctx, job, domain.CronDisabledChatMissing, logger)
		return nil, SkipReasonTargetGone
	}
	if err != nil {
		logger.Warn().Err(err).Msg("fire: could not read the target chat; skipping")
		return nil, SkipReasonDBFetchError
	}
	sess, err := s.sessions.Get(ctx, chat.SessionID)
	if errors.Is(err, domain.ErrNotFound) {
		s.disableJob(ctx, job, domain.CronDisabledSessionDeleted, logger)
		return nil, SkipReasonTargetGone
	}
	if err != nil {
		logger.Warn().Err(err).Msg("fire: could not read the target chat's session; skipping")
		return nil, SkipReasonDBFetchError
	}
	if sess.ArchivedAt != nil {
		s.disableJob(ctx, job, domain.CronDisabledSessionArchived, logger)
		return nil, SkipReasonTargetGone
	}
	return chat, ""
}

func (s *Scheduler) disableJob(ctx context.Context, job *domain.CronJob, disabledReason string, logger zerolog.Logger) {
	off := false
	var noNextRun *time.Time
	if _, err := s.store.Update(ctx, job.ID, db.UpdateCronJobParams{IsEnabled: &off, DisabledReason: &disabledReason, NextRunAt: &noNextRun}); err != nil {
		logger.Warn().Err(err).Str("disabled_reason", disabledReason).Msg("fire: could not disable the job")
		return
	}
	s.RemoveJob(job.ID)
	logger.Warn().Str("disabled_reason", disabledReason).Msg("fire: target chat is gone; job disabled")
}

// chatTakesNoTurn applies the concurrency policy to what the chat is doing. A
// pending question blocks every policy: typing into the chat would dismiss it.
// allow_concurrent otherwise posts anyway and the agent queues the turn.
// cancel_in_progress is refused for chat jobs when they are written, and reads
// as skip here.
func (s *Scheduler) chatTakesNoTurn(job *domain.CronJob) bool {
	if s.chatActivity == nil {
		return false
	}
	switch s.chatActivity(job.TargetChatID) {
	case ChatActivityAsking:
		return true
	case ChatActivityWorking:
		return job.ConcurrencyPolicy != models.CronJobConcurrencyPolicyAllowConcurrent
	case ChatActivityFree:
		return false
	}
	return false
}

// postIntoChat delivers the run and records it on the job.
func (s *Scheduler) postIntoChat(ctx context.Context, job *domain.CronJob, scheduled bool, logger zerolog.Logger) (string, error) {
	if s.deliver == nil {
		return "", s.failChatFire(ctx, job, errors.New("chat delivery is not available"), logger)
	}
	firedAt := s.nowFunc()
	err := s.deliver(ctx, job.TargetChatID, chatRunMessage(job, firedAt, scheduled))
	if errors.Is(err, callback.ErrComposerOccupied) {
		s.recordBlockedFire(ctx, job, domain.CronJobOutcomeChatDraft, logger)
		logger.Info().Msg("fire: target chat has unsent text in its input box; skipping")
		return SkipReasonChatDraft, nil
	}
	if err != nil {
		return "", s.failChatFire(ctx, job, fmt.Errorf("post cron job %s into chat: %w", job.ID, err), logger)
	}
	next := s.nextRunArg(job.ID, firedAt)
	if err := s.store.UpdateLastRun(ctx, job.ID, db.UpdateCronJobLastRunParams{
		RanAt:     firedAt,
		Outcome:   domain.CronJobOutcomeChatDelivered,
		NextRunAt: &next,
		ChatID:    &job.TargetChatID,
	}); err != nil {
		logger.Warn().Err(err).Msg("fire: posted into the chat but could not record the run")
	}
	logger.Info().Str("name", job.Name).Msg("fire: cron prompt posted into chat")
	return "", nil
}

func (s *Scheduler) failChatFire(ctx context.Context, job *domain.CronJob, cause error, logger zerolog.Logger) error {
	logger.Error().Err(cause).Msg("fire: chat run failed")
	if err := s.markFireFailed(ctx, job, nil, cause, logger); err != nil {
		logger.Warn().Err(err).Msg("fire: also failed to mark outcome=fire_failed")
	}
	return cause
}

// chatRunMessage is the turn posted into the chat: a dated header so each run
// shows in the transcript, then the prompt. A prompt that starts with a command
// ("/…" or "$…") keeps it first, so the agent still runs it.
func chatRunMessage(job *domain.CronJob, at time.Time, scheduled bool) string {
	zone := ""
	if job.Timezone != nil {
		zone = *job.Timezone
	}
	if loc, err := cronutil.ResolveTimezone(zone); err == nil {
		at = at.In(loc)
	}
	kind := "Scheduled run"
	if !scheduled {
		kind = "Manual run"
	}
	header := fmt.Sprintf("%s · %s · %s", kind, at.Format("Mon 2 Jan 2006, 15:04 MST"), job.Name)
	prompt := strings.TrimSpace(job.Prompt)
	if strings.HasPrefix(prompt, "/") || strings.HasPrefix(prompt, "$") {
		return prompt + "\n\n(" + header + ")"
	}
	return header + "\n\n" + prompt
}
