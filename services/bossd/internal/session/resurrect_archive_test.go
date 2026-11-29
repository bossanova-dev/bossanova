package session

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/status"
	"github.com/rs/zerolog"
)

func (m *mockSessionStore) MarkResurrected(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok || s.ArchivedAt != nil {
		return false, nil
	}
	now := time.Now()
	s.ResurrectedAt = &now
	return true, nil
}

// SetFailedResurrectRolledBack mirrors the compensating CAS, including its guards:
// the row must still be live and still wearing expectState, or the write is
// skipped and the caller told it lost the race.
func (m *mockSessionStore) SetFailedResurrectRolledBack(_ context.Context, id string, archivedAt time.Time, restoreState, expectState int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rollbackCalls = append(m.rollbackCalls, mockRollbackCall{
		id:           id,
		archivedAt:   archivedAt,
		restoreState: restoreState,
		expectState:  expectState,
	})
	if m.rollbackErr != nil {
		return false, m.rollbackErr
	}
	s, ok := m.sessions[id]
	if !ok {
		return false, fmt.Errorf("session %s not found", id)
	}
	if s.ArchivedAt != nil || s.State != machine.State(expectState) {
		return false, nil
	}
	at := archivedAt
	s.ArchivedAt = &at
	s.ResurrectedAt = nil
	s.State = machine.State(restoreState)
	return true, nil
}

func (m *reconcileMockSessionStore) MarkArchived(_ context.Context, id string) error {
	if s, ok := m.sessions[id]; ok {
		s.ResurrectedAt = nil
	}
	return nil
}

func (m *reconcileMockSessionStore) MarkResurrected(_ context.Context, id string) (bool, error) {
	s, ok := m.sessions[id]
	if !ok || s.ArchivedAt != nil {
		return false, nil
	}
	now := time.Now()
	s.ResurrectedAt = &now
	return true, nil
}

func (m *reconcileMockSessionStore) SetResurrectedState(_ context.Context, id string, newState int) (bool, error) {
	s, ok := m.sessions[id]
	if !ok || s.ArchivedAt == nil {
		return false, nil
	}
	now := time.Now()
	s.ArchivedAt = nil
	s.ResurrectedAt = &now
	s.State = machine.State(newState)
	return true, nil
}

func (m *reconcileMockSessionStore) SetFailedResurrectRolledBack(_ context.Context, id string, archivedAt time.Time, restoreState, expectState int) (bool, error) {
	s, ok := m.sessions[id]
	if !ok || s.ArchivedAt != nil || s.State != machine.State(expectState) {
		return false, nil
	}
	at := archivedAt
	s.ArchivedAt = &at
	s.ResurrectedAt = nil
	s.State = machine.State(restoreState)
	return true, nil
}

func TestDisplayPollerReconcile_KeepsResurrectedSessionUnarchived(t *testing.T) {
	ctx := context.Background()
	sessions := newMockSessionStore()
	repos := newMockRepoStore()
	vp := newMockVCSProvider()

	repos.repos["repo-1"] = &models.Repo{
		ID:                              "repo-1",
		OriginURL:                       "owner/repo",
		ShouldArchiveSessionsAfterMerge: true,
	}
	resurrectedAt := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	sessions.sessions["sess-1"] = &models.Session{
		ID:            "sess-1",
		RepoID:        "repo-1",
		PRNumber:      intPtr(42),
		State:         machine.ImplementingPlan,
		ResurrectedAt: &resurrectedAt,
	}
	vp.nextPRStatus = &vcs.PRStatus{State: vcs.PRStateMerged, HeadSHA: "sha-merged"}

	arch := newFakeArchiver()
	var launched []string
	var dones []<-chan struct{}
	track := func(sessionID string, done <-chan struct{}) {
		launched = append(launched, sessionID)
		dones = append(dones, done)
	}
	t.Cleanup(func() {
		for _, done := range dones {
			<-done
		}
	})

	poller := NewDisplayPoller(sessions, repos, vp, status.NewDisplayTracker(), time.Minute, zerolog.Nop())
	poller.SetArchiver(arch, track)
	if err := poller.RefreshPR(ctx, "owner/repo", 42); err != nil {
		t.Fatalf("first RefreshPR returned error: %v", err)
	}
	if got := sessions.sessions["sess-1"].State; got != machine.Merged {
		t.Fatalf("state = %v, want Merged", got)
	}
	if len(launched) != 0 {
		t.Fatalf("first RefreshPR launched archive handles %v, want none", launched)
	}

	restarted := NewDisplayPoller(sessions, repos, vp, status.NewDisplayTracker(), time.Minute, zerolog.Nop())
	restarted.SetArchiver(arch, track)
	if err := restarted.RefreshPR(ctx, "owner/repo", 42); err != nil {
		t.Fatalf("post-restart RefreshPR returned error: %v", err)
	}
	if got := sessions.sessions["sess-1"].State; got != machine.Merged {
		t.Fatalf("post-restart state = %v, want Merged", got)
	}
	if len(launched) != 0 {
		t.Fatalf("post-restart RefreshPR launched archive handles %v, want none", launched)
	}
	if len(arch.calls) != 0 {
		t.Fatalf("archiver called %d times, want 0", len(arch.calls))
	}
}

func TestReconcile_SweepSkipsResurrectedMergedSession(t *testing.T) {
	sessions := newReconcileMockSessionStore()
	repos := newMockRepoStore()
	provider := newReconcileMockProvider()

	repos.repos["repo-1"] = &models.Repo{
		ID:                              "repo-1",
		OriginURL:                       "https://github.com/owner/repo",
		ShouldArchiveSessionsAfterMerge: true,
	}
	resurrectedAt := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	prMarked, prUnmarked := 41, 42
	sessions.addSession(&models.Session{
		ID:            "sess-resurrected",
		RepoID:        "repo-1",
		BranchName:    "feature-resurrected",
		State:         machine.Merged,
		PRNumber:      &prMarked,
		ResurrectedAt: &resurrectedAt,
	})
	sessions.addSession(&models.Session{
		ID:         "sess-unmarked",
		RepoID:     "repo-1",
		BranchName: "feature-unmarked",
		State:      machine.Merged,
		PRNumber:   &prUnmarked,
	})

	arch := newFakeArchiver()
	var launched []string
	var dones []<-chan struct{}
	track := func(sessionID string, done <-chan struct{}) {
		launched = append(launched, sessionID)
		dones = append(dones, done)
	}

	resolver := NewPRAssociationResolver(sessions, repos, provider, zerolog.Nop()).
		WithArchiver(arch, track)
	if _, err := resolver.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	for _, done := range dones {
		<-done
	}

	if len(launched) != 1 || launched[0] != "sess-unmarked" {
		t.Fatalf("launched archive handles = %v, want [sess-unmarked]", launched)
	}
	if len(arch.calls) != 1 {
		t.Fatalf("archiver calls = %d, want 1", len(arch.calls))
	}
	if id := <-arch.calls; id != "sess-unmarked" {
		t.Fatalf("archived %q, want sess-unmarked", id)
	}
}
