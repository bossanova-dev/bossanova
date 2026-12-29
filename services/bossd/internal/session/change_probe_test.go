package session

import (
	"context"
	"fmt"
	"maps"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/status"
)

type countingReader map[int]int

func (r countingReader) PRChanged(_ context.Context, _ string, pr int, _ string) (bool, error) {
	r[pr]++
	return r[pr] == 2, nil
}

type healthyRepo string

func (h healthyRepo) WebhookDeliveryHealthy(repo string) bool { return repo == string(h) }

func TestChangeProbe_GithubUsage_AC558302(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sessions, repos, tracker := newMockSessionStore(), newMockRepoStore(), status.NewDisplayTracker()
		repos.repos["polled"] = &models.Repo{ID: "polled", OriginURL: "o/polled"}
		repos.repos["webhooks"] = &models.Repo{ID: "webhooks", OriginURL: "o/webhooks"}
		add := func(repo string, pr int, st vcs.DisplayStatus) {
			id := fmt.Sprint(repo, pr)
			sessions.sessions[id] = &models.Session{ID: id, RepoID: repo, PRNumber: &pr}
			tracker.Set(id, vcs.DisplayInfo{Status: st, HeadSHA: "head"})
		}
		add("polled", 1, vcs.DisplayStatusChecking)
		add("polled", 2, vcs.DisplayStatusPassing)
		add("polled", 3, vcs.DisplayStatusNeedsHuman)
		add("polled", 4, vcs.DisplayStatusMerged)
		add("webhooks", 5, vcs.DisplayStatusChecking)

		reader, changes := countingReader{}, map[int]int{}
		probe := NewChangeProbe(sessions, repos, reader, tracker, 2*time.Minute,
			func(_ context.Context, _ string, pr int) { changes[pr]++ }, zerolog.Nop())
		probe.SetWebhookHealth(healthyRepo("o/webhooks"))
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute+time.Second)
		defer cancel()
		probe.Run(ctx)
		<-probe.Done()

		if want := (countingReader{1: 6, 2: 2}); !maps.Equal(reader, want) {
			t.Errorf("probes in two minutes = %v, want %v", reader, want)
		}
		if want := map[int]int{1: 1, 2: 1}; !maps.Equal(changes, want) {
			t.Errorf("changes read = %v, want %v", changes, want)
		}
	})
}
