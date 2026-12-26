package session

import (
	"context"

	"github.com/recurser/bossd/internal/domain"
)

// retargetCronJobs moves cron jobs that wake oldChatID onto newChatID, after a
// chat was brought back under a new id. Best effort: a job left behind posts
// into the old chat, and the failure is logged.
func (l *Lifecycle) retargetCronJobs(ctx context.Context, oldChatID, newChatID string) {
	if l.cronJobs == nil || newChatID == "" || newChatID == oldChatID {
		return
	}
	jobs, err := l.cronJobs.List(ctx)
	if err != nil {
		l.logger.Warn().Err(err).Str("agent_session_id", oldChatID).Msg("could not list cron jobs to retarget")
		return
	}
	for _, job := range jobs {
		if job.TargetChatID != oldChatID {
			continue
		}
		if _, err := l.cronJobs.Update(ctx, job.ID, domain.UpdateCronJobParams{TargetChatID: &newChatID}); err != nil {
			l.logger.Warn().Err(err).Str("cron_job_id", job.ID).Str("agent_session_id", newChatID).Msg("could not retarget cron job")
		}
	}
}
