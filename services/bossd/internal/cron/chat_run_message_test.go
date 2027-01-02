package cron

import (
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/plugin/userturn"
	"github.com/recurser/bossd/internal/domain"
)

func TestARunIsKnownByItsSchedule_Chat_AC573101(t *testing.T) {
	for _, prompt := range []string{"Look at the queue.", "$boss-verify 12"} {
		job := &domain.CronJob{Name: "Nightly · check", Prompt: prompt}
		for _, isScheduled := range []bool{true, false} {
			got := userturn.Classify(chatRunMessage(job, time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC), isScheduled))
			if got.Sender == nil || got.Sender.Name != job.Name {
				t.Errorf("%q, scheduled %v: sender = %+v", prompt, isScheduled, got.Sender)
			}
		}
	}
}
