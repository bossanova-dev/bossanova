package server

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
	"github.com/rs/zerolog"
)

// listReadProbe counts the per-session and batch reads ListSessions issues
// against the rotation, snapshot and proof page link ports. With failBatch set
// every batch read errors, which forces the per-session fallback.
type listReadProbe struct {
	failBatch bool

	snapshotsPerSession, snapshotsBatch int
	rotationPerSession, rotationBatch   int
	linksPerHead, linksBatch            int
}

var errProbeBatch = errors.New("probe: batch read refused")

type probeSnapshots struct {
	checkSnapshotReader
	p *listReadProbe
}

func (s probeSnapshots) snap(id string) domain.CheckSnapshot {
	return domain.CheckSnapshot{SessionID: id, HeadSHA: timelineHead, RawJSON: `[{"name":"build","state":"success"}]`, PolledAt: time.Unix(1_700_000_000, 0)}
}

func (s probeSnapshots) ListBySession(_ context.Context, id string, _ int) ([]domain.CheckSnapshot, error) {
	s.p.snapshotsPerSession++
	return []domain.CheckSnapshot{s.snap(id)}, nil
}

func (s probeSnapshots) ListLatestBySessions(_ context.Context, ids []string) (map[string]domain.CheckSnapshot, error) {
	s.p.snapshotsBatch++
	if s.p.failBatch {
		return nil, errProbeBatch
	}
	out := map[string]domain.CheckSnapshot{}
	for _, id := range ids {
		out[id] = s.snap(id)
	}
	return out, nil
}

type probeRotation struct {
	rotationEventReader
	p *listReadProbe
}

func (r probeRotation) events(id string) []domain.RotationEvent {
	return []domain.RotationEvent{{ID: "ev-" + id, SessionID: id, Provider: "claude", Outcome: "ROTATION_OUTCOME_ROTATED", CreatedAt: time.Unix(1_700_000_000, 0)}}
}

func (r probeRotation) ListBySession(_ context.Context, id string, _ int) ([]domain.RotationEvent, error) {
	r.p.rotationPerSession++
	return r.events(id), nil
}

func (r probeRotation) ListBySessions(_ context.Context, ids []string, _ int) (map[string][]domain.RotationEvent, error) {
	r.p.rotationBatch++
	if r.p.failBatch {
		return nil, errProbeBatch
	}
	out := map[string][]domain.RotationEvent{}
	for _, id := range ids {
		out[id] = r.events(id)
	}
	return out, nil
}

type probeLinks struct {
	ProofPageLinks
	p *listReadProbe
}

func (l probeLinks) link(k domain.ProofPageLinkKey) domain.ProofPageLink {
	return domain.ProofPageLink{RepoID: k.RepoID, PRNumber: k.PRNumber, HeadSHA: k.HeadSHA, PageURL: "https://review.example/p/" + strconv.Itoa(k.PRNumber) + "#k=key"}
}

func (l probeLinks) GetByHead(_ context.Context, repoID string, pr int, head string) (domain.ProofPageLink, error) {
	l.p.linksPerHead++
	return l.link(domain.ProofPageLinkKey{RepoID: repoID, PRNumber: pr, HeadSHA: head}), nil
}

func (l probeLinks) ListByHeads(_ context.Context, keys []domain.ProofPageLinkKey) (map[domain.ProofPageLinkKey]domain.ProofPageLink, error) {
	l.p.linksBatch++
	if l.p.failBatch {
		return nil, errProbeBatch
	}
	out := map[domain.ProofPageLinkKey]domain.ProofPageLink{}
	for _, k := range keys {
		out[k] = l.link(k)
	}
	return out, nil
}

func listWithProbe(t *testing.T, sessionCount int, probe *listReadProbe) []*pb.Session {
	t.Helper()
	tracker := status.NewDisplayTracker()
	rows := make([]*models.Session, sessionCount)
	for i := range rows {
		pr := 100 + i
		rows[i] = &models.Session{ID: fmt.Sprintf("s%02d", i), RepoID: "r", State: machine.ReadyForReview, PRNumber: &pr, UpdatedAt: time.Unix(1_700_000_000, 0)}
		tracker.Set(rows[i].ID, vcs.DisplayInfo{Status: vcs.DisplayStatusPassing, HeadSHA: timelineHead})
	}
	s := newListSessionsDisplayStatusTestServer(rows, nil, tracker, nil)
	s.logger = zerolog.Nop()
	s.checkSnapshots = probeSnapshots{p: probe}
	s.rotationEvents = probeRotation{p: probe}
	s.proofPageLinks = probeLinks{p: probe}
	resp, err := s.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return resp.Msg.Sessions
}

// ListSessions answers its rotation, snapshot and proof page link lookups with
// one read each however many sessions it lists.
func TestListSessions_BatchesPerSessionReads(t *testing.T) {
	for _, n := range []int{1, 4, 25} {
		t.Run(fmt.Sprintf("%d sessions", n), func(t *testing.T) {
			probe := &listReadProbe{}
			if got := listWithProbe(t, n, probe); len(got) != n {
				t.Fatalf("listed %d sessions, want %d", len(got), n)
			}
			if probe.snapshotsPerSession+probe.rotationPerSession+probe.linksPerHead != 0 {
				t.Fatalf("per-session reads: snapshots %d, rotation %d, links %d; want none", probe.snapshotsPerSession, probe.rotationPerSession, probe.linksPerHead)
			}
			if probe.snapshotsBatch != 1 || probe.rotationBatch != 1 || probe.linksBatch != 1 {
				t.Fatalf("batch reads: snapshots %d, rotation %d, links %d; want 1 each", probe.snapshotsBatch, probe.rotationBatch, probe.linksBatch)
			}
		})
	}
}

// The batched lists answer exactly what the per-session fallback answers.
func TestListSessions_BatchMatchesPerSessionFallback(t *testing.T) {
	batched := listWithProbe(t, 6, &listReadProbe{})
	fallbackProbe := &listReadProbe{failBatch: true}
	fallback := listWithProbe(t, 6, fallbackProbe)
	if fallbackProbe.snapshotsPerSession == 0 || fallbackProbe.rotationPerSession == 0 || fallbackProbe.linksPerHead == 0 {
		t.Fatalf("fallback did not read per session: %+v", fallbackProbe)
	}
	if len(batched) != len(fallback) {
		t.Fatalf("batched listed %d sessions, fallback %d", len(batched), len(fallback))
	}
	proofs := 0
	for i := range batched {
		if !proto.Equal(batched[i], fallback[i]) {
			t.Fatalf("session %d differs:\nbatched  %v\nfallback %v", i, batched[i], fallback[i])
		}
		if len(batched[i].RotationEvents) == 1 && batched[i].PrProofUrl != "" {
			proofs++
		}
	}
	if proofs != len(batched) {
		t.Fatalf("only %d of %d sessions carried rotation events and a proof page", proofs, len(batched))
	}
}
