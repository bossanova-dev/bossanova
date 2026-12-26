package server

import (
	"context"
	"errors"
	"maps"
	"path"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/rs/zerolog"

	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
)

// ticketReadWait bounds a wait for the background ticket read.
const ticketReadWait = 30 * time.Second

// fakeTicketParents answers once release is closed, or at once when it is nil.
type fakeTicketParents struct {
	parents map[string]string
	release chan struct{}
	err     error
}

func (f *fakeTicketParents) ParentTicket(ctx context.Context, _ *models.Repo, id string) (string, error) {
	if f.release != nil {
		select {
		case <-f.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return f.parents[id], f.err
}

type nestingHarness struct {
	*createSessionStreamHarness
	updates chan *pb.Session
}

func newNestingHarness(t *testing.T, tickets TicketParentReader, scope func(context.Context, string) (contentkey.KeyRef, error)) *nestingHarness {
	t.Helper()
	h := &nestingHarness{
		createSessionStreamHarness: newCreateSessionStreamHarness(t, &setupStreamWorktree{}, &setupStreamAgent{}),
		updates:                    make(chan *pb.Session, 32),
	}
	h.server.parents = h.sessions.(SessionParentStore)
	h.server.nesting = h.server.newNesting(Config{SessionParents: h.sessions.(SessionParentStore), TrackerIssueLeaseKeyScope: scope})
	h.server.ticketParents = tickets
	h.server.onSessionUpdated = func(ctx context.Context, p *pb.Session) {
		// The daemon hydrates an update this way before it streams it.
		h.server.HydrateAttentionForStream(ctx, p)
		select {
		case h.updates <- p:
		default:
		}
	}
	return h
}

func (h *nestingHarness) create(t *testing.T, req *pb.CreateSessionRequest) *pb.Session {
	t.Helper()
	req.RepoId = h.repo.ID
	var id string
	if err := h.server.StreamCreateSession(t.Context(), req, func(r *pb.CreateSessionResponse) error {
		if created := r.GetSessionCreated(); created != nil {
			id = created.GetSession().GetId()
		}
		return nil
	}); err != nil {
		t.Fatalf("create session: %v", err)
	}
	return h.get(t, id)
}

func (h *nestingHarness) get(t *testing.T, id string) *pb.Session {
	t.Helper()
	got, err := h.server.GetSession(t.Context(), connect.NewRequest(&pb.GetSessionRequest{Id: id}))
	if err != nil {
		t.Fatalf("get session: %v", err)
	}
	return got.Msg.GetSession()
}

// awaitParent waits for the background ticket read to announce the session
// under parent.
func (h *nestingHarness) awaitParent(t *testing.T, id, parent string) {
	t.Helper()
	h.awaitUpdate(t, id, func(p *pb.Session) bool { return p.GetParentTrackerId() == parent })
}

// awaitUpdate waits for an announcement of the session that ok accepts.
func (h *nestingHarness) awaitUpdate(t *testing.T, id string, ok func(*pb.Session) bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), ticketReadWait)
	defer cancel()
	for {
		select {
		case p := <-h.updates:
			if p.GetId() == id && ok(p) {
				return
			}
		case <-ctx.Done():
			t.Fatalf("session %s was never announced as expected", id)
		}
	}
}

// awaitStored waits for the background ticket read to record parent.
func (h *nestingHarness) awaitStored(t *testing.T, id, parent string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), ticketReadWait)
	defer cancel()
	for {
		sess, err := h.sessions.Get(t.Context(), id)
		if err != nil {
			t.Fatalf("get stored session: %v", err)
		}
		if sess.ParentTrackerID != nil && *sess.ParentTrackerID == parent {
			return
		}
		select {
		case <-h.updates:
		case <-ctx.Done():
			t.Fatalf("session %s never recorded parent %s", id, parent)
		}
	}
}

func (h *nestingHarness) orchestrator(t *testing.T, repoID string, isOrchestrator bool) string {
	t.Helper()
	sess, err := h.sessions.Create(t.Context(), db.CreateSessionParams{RepoID: repoID, Title: "creator", BranchName: "creator-" + repoID, BaseBranch: "main"})
	if err != nil {
		t.Fatalf("create creator: %v", err)
	}
	if _, err := h.sessions.Update(t.Context(), sess.ID, domain.UpdateSessionParams{IsOrchestrator: &isOrchestrator}); err != nil {
		t.Fatalf("set orchestrator: %v", err)
	}
	return sess.ID
}

// byOwner puts repos of one GitHub owner in one organization. It answers once
// release is closed, or at once when it is nil.
func byOwner(release chan struct{}) func(context.Context, string) (contentkey.KeyRef, error) {
	return func(ctx context.Context, origin string) (contentkey.KeyRef, error) {
		if release != nil {
			select {
			case <-release:
			case <-ctx.Done():
				return contentkey.KeyRef{}, ctx.Err()
			}
		}
		return contentkey.KeyRef{ScopeID: path.Dir(origin)}, nil
	}
}

func (h *nestingHarness) addRepo(t *testing.T, origin string) string {
	t.Helper()
	repo, err := h.repos.Create(t.Context(), db.CreateRepoParams{
		DisplayName: origin, LocalPath: t.TempDir(), OriginURL: origin,
		DefaultBaseBranch: "main", WorktreeBaseDir: "/tmp/worktrees",
	})
	if err != nil {
		t.Fatalf("create repo: %v", err)
	}
	return repo.ID
}

// awaitOrganizations waits until each repo's organization has been looked up.
func (h *nestingHarness) awaitOrganizations(t *testing.T, repoIDs ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), ticketReadWait)
	defer cancel()
	for _, id := range repoIDs {
		for !h.server.nesting.SameOrganization(ctx, id, id) {
			select {
			case <-h.server.nestingPokes:
			case <-ctx.Done():
				t.Fatalf("organization of %s was never looked up", id)
			}
		}
	}
}

func TestCreateSessionNestsUnderItsOrchestrator(t *testing.T) {
	h := newNestingHarness(t, nil, byOwner(nil))
	sibling := h.addRepo(t, "https://github.com/org/sibling")
	foreign := h.addRepo(t, "https://github.com/another/repo")
	orchestrator := h.orchestrator(t, h.repo.ID, true)
	neighbour := h.orchestrator(t, sibling, true)
	outsider := h.orchestrator(t, foreign, true)
	h.awaitOrganizations(t, h.repo.ID, sibling, foreign)

	for _, tc := range []struct {
		name, creator, want string
	}{
		{"an orchestrator in the same repo", orchestrator, orchestrator},
		{"an orchestrator of this organization", neighbour, neighbour},
		{"a session that is not an orchestrator", h.orchestrator(t, h.repo.ID, false), ""},
		{"a session this daemon does not have", "no-such-session", ""},
		{"an orchestrator of another organization", outsider, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := h.create(t, &pb.CreateSessionRequest{Title: tc.name, CreatorSessionId: &tc.creator})
			if got.GetParentSessionId() != tc.want {
				t.Errorf("parent_session_id = %q, want %q", got.GetParentSessionId(), tc.want)
			}
		})
	}
}

// A create that runs before the organization is known keeps the link, and the
// answer arriving announces the session under its orchestrator.
func TestCreateSessionNestsOnceTheOrganizationIsKnown(t *testing.T) {
	release := make(chan struct{})
	h := newNestingHarness(t, nil, byOwner(release))
	creator := h.orchestrator(t, h.addRepo(t, "https://github.com/org/sibling"), true)
	ctx, cancel := context.WithCancel(t.Context())
	done := safego.Go(zerolog.Nop(), func() { h.server.RunNesting(ctx) })
	t.Cleanup(func() { cancel(); <-done })

	got := h.create(t, &pb.CreateSessionRequest{Title: "child", CreatorSessionId: &creator})
	if got.GetParentSessionId() != "" {
		t.Fatalf("parent_session_id = %q before the organization is known", got.GetParentSessionId())
	}
	close(release)
	h.awaitUpdate(t, got.GetId(), func(p *pb.Session) bool { return p.GetParentSessionId() == creator })
}

// A parent that is nested, archived or deleted moves its children without their
// rows changing.
func TestAnnounceMovedSessions(t *testing.T) {
	h := newNestingHarness(t, nil, nil)
	top := h.orchestrator(t, h.repo.ID, true)
	parent := h.orchestrator(t, h.repo.ID, true)
	child := h.create(t, &pb.CreateSessionRequest{Title: "child", CreatorSessionId: &parent}).GetId()
	update := func(id string, params domain.UpdateSessionParams) {
		t.Helper()
		if _, err := h.sessions.Update(t.Context(), id, params); err != nil {
			t.Fatalf("update session: %v", err)
		}
	}
	ticket := new("ABC-1")
	update(top, domain.UpdateSessionParams{TrackerID: &ticket})

	announced := h.server.announceMoved(t.Context(), nil)
	// moved runs one pass and returns where each session it announced now sits.
	moved := func() map[string]string {
		t.Helper()
		drain(h.updates)
		announced = h.server.announceMoved(t.Context(), announced)
		got := map[string]string{}
		for _, p := range drain(h.updates) {
			got[p.GetId()] = p.GetParentSessionId()
		}
		return got
	}
	check := func(step string, want map[string]string) {
		t.Helper()
		if got := moved(); !maps.Equal(got, want) {
			t.Errorf("%s: announced %v, want %v", step, got, want)
		}
	}

	check("nothing changed", map[string]string{})

	update(parent, domain.UpdateSessionParams{EpicTrackerID: ticket})
	check("the parent got a parent", map[string]string{parent: top, child: top})

	archivedAt := new("2026-01-01T00:00:00.000Z")
	update(parent, domain.UpdateSessionParams{ArchivedAt: &archivedAt})
	check("the parent was archived", map[string]string{child: ""})

	archivedAt = nil
	update(parent, domain.UpdateSessionParams{ArchivedAt: &archivedAt})
	moved()
	if err := h.sessions.Delete(t.Context(), parent); err != nil {
		t.Fatalf("delete the parent: %v", err)
	}
	check("the parent was deleted", map[string]string{child: ""})
}

// Archiving a merged sub-session takes it off the list, so its parent and
// siblings are announced with the number they can no longer see.
func TestAnnounceMovedSessionsCountsArchivedMergedSubSessions(t *testing.T) {
	h := newNestingHarness(t, nil, nil)
	parent := h.orchestrator(t, h.repo.ID, true)
	first := h.create(t, &pb.CreateSessionRequest{Title: "first", CreatorSessionId: &parent}).GetId()
	second := h.create(t, &pb.CreateSessionRequest{Title: "second", CreatorSessionId: &parent}).GetId()
	announced := h.server.announceMoved(t.Context(), nil)
	drain(h.updates)

	merged := int(machine.Merged)
	archivedAt := new("2026-01-01T00:00:00.000Z")
	if _, err := h.sessions.Update(t.Context(), first, domain.UpdateSessionParams{State: &merged, ArchivedAt: &archivedAt}); err != nil {
		t.Fatalf("archive the merged sub-session: %v", err)
	}
	h.server.announceMoved(t.Context(), announced)

	got := map[string]uint32{}
	for _, p := range drain(h.updates) {
		got[p.GetId()] = p.GetParentArchivedMergedCount()
	}
	if want := (map[string]uint32{parent: 1, second: 1}); !maps.Equal(got, want) {
		t.Errorf("announced %v, want %v", got, want)
	}
	if count := h.get(t, second).GetParentArchivedMergedCount(); count != 1 {
		t.Errorf("GetSession count = %d, want 1", count)
	}
}

func drain(updates chan *pb.Session) []*pb.Session {
	var got []*pb.Session
	for {
		select {
		case p := <-updates:
			got = append(got, p)
		default:
			return got
		}
	}
}

func TestCreateSessionNestsUnderItsEpic(t *testing.T) {
	h := newNestingHarness(t, nil, nil)
	for _, tc := range []struct{ named, want string }{
		{"bos-1", "BOS-1"},
		{"the sealed title of a ticket", ""},
	} {
		got := h.create(t, &pb.CreateSessionRequest{Title: "child " + tc.want, EpicTrackerId: &tc.named})
		if got.GetParentTrackerId() != tc.want {
			t.Errorf("epic %q: parent_tracker_id = %q, want %q", tc.named, got.GetParentTrackerId(), tc.want)
		}
	}
}

func TestCreateSessionNeverWaitsForTheTicketParent(t *testing.T) {
	release := make(chan struct{})
	h := newNestingHarness(t, &fakeTicketParents{parents: map[string]string{"BOS-2": "BOS-1"}, release: release}, nil)
	ticket := "BOS-2"

	got := h.create(t, &pb.CreateSessionRequest{Title: "child", TrackerId: &ticket, Force: true})
	if got.GetParentTrackerId() != "" {
		t.Fatalf("parent_tracker_id = %q before the tracker answered", got.GetParentTrackerId())
	}
	close(release)
	h.awaitParent(t, got.GetId(), "BOS-1")

	listed, err := h.server.ListSessions(t.Context(), connect.NewRequest(&pb.ListSessionsRequest{}))
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	for _, row := range listed.Msg.GetSessions() {
		if row.GetId() == got.GetId() && row.GetParentTrackerId() != "BOS-1" {
			t.Errorf("listed parent_tracker_id = %q, want BOS-1", row.GetParentTrackerId())
		}
	}
}

func TestCreateSessionSurvivesAFailedTicketParentRead(t *testing.T) {
	h := newNestingHarness(t, &fakeTicketParents{err: errors.New("tracker down")}, nil)
	ticket := "BOS-2"
	got := h.create(t, &pb.CreateSessionRequest{Title: "child", TrackerId: &ticket, Force: true})
	h.server.refreshTicketParent(t.Context(), got.GetId())
	if parent := h.get(t, got.GetId()).GetParentTrackerId(); parent != "" {
		t.Errorf("parent_tracker_id = %q after a failed read", parent)
	}
}

func TestCreateSessionTakesThePickedIssuesParent(t *testing.T) {
	h := newNestingHarness(t, nil, nil)
	ticket := "BOS-2"
	got := h.create(t, &pb.CreateSessionRequest{
		Title: "child", TrackerId: &ticket, Force: true,
		TrackerIssue: &pb.TrackerIssue{ExternalId: ticket, ParentExternalId: "BOS-1"},
	})
	if got.GetParentTrackerId() != "BOS-1" {
		t.Errorf("parent_tracker_id = %q, want BOS-1", got.GetParentTrackerId())
	}
}

// A ticket linked after the create, and an epic recorded by adoption, rank the
// same as ones named at creation.
func TestUpdateSessionNestsAfterCreation(t *testing.T) {
	h := newNestingHarness(t, &fakeTicketParents{parents: map[string]string{"BOS-3": "BOS-2"}}, nil)
	creator := h.orchestrator(t, h.repo.ID, true)
	sess := h.create(t, &pb.CreateSessionRequest{Title: "child", CreatorSessionId: &creator})
	if sess.GetParentSessionId() != creator {
		t.Fatalf("parent_session_id = %q, want the orchestrator", sess.GetParentSessionId())
	}

	ticket := "BOS-3"
	if _, err := h.server.UpdateSession(t.Context(), connect.NewRequest(&pb.UpdateSessionRequest{Id: sess.GetId(), TrackerId: &ticket})); err != nil {
		t.Fatalf("link ticket: %v", err)
	}
	// The orchestrator outranks it, so the announcement carries no ticket.
	h.awaitStored(t, sess.GetId(), "BOS-2")
	if got := h.get(t, sess.GetId()); got.GetParentSessionId() != creator || got.GetParentTrackerId() != "" {
		t.Errorf("placement = (%q, %q), want the orchestrator to outrank the ticket parent", got.GetParentSessionId(), got.GetParentTrackerId())
	}

	epicID := "BOS-1"
	updated, err := h.server.UpdateSession(t.Context(), connect.NewRequest(&pb.UpdateSessionRequest{Id: sess.GetId(), EpicTrackerId: &epicID}))
	if err != nil {
		t.Fatalf("adopt into epic: %v", err)
	}
	// The ticket's own parent is where an epic run nests it.
	if got := h.get(t, updated.Msg.GetSession().GetId()); got.GetParentTrackerId() != "BOS-2" || got.GetParentSessionId() != "" {
		t.Errorf("placement = (%q, %q), want the epic to outrank the orchestrator", got.GetParentSessionId(), got.GetParentTrackerId())
	}

	junk := "not a ticket"
	_, err = h.server.UpdateSession(t.Context(), connect.NewRequest(&pb.UpdateSessionRequest{Id: sess.GetId(), EpicTrackerId: &junk}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("error = %v, want InvalidArgument", err)
	}
}
