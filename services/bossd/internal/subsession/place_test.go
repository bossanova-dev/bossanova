package subsession

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// memory is the sessions table, oldest first.
type memory []*models.Session

func (m memory) Get(_ context.Context, id string) (*models.Session, error) {
	for _, row := range m {
		if row.ID == id {
			return row, nil
		}
	}
	return nil, errors.New("no such session")
}

func (m memory) ListByTrackerID(_ context.Context, trackerID string) ([]*models.Session, error) {
	var out []*models.Session
	for _, row := range m {
		if row.ArchivedAt == nil && row.TrackerID != nil && *row.TrackerID == trackerID {
			out = append(out, row)
		}
	}
	return out, nil
}

// ListArchivedMerged takes every archived row that names a parent as merged.
func (m memory) ListArchivedMerged(context.Context) ([]domain.ArchivedSubSessions, error) {
	var out []domain.ArchivedSubSessions
	for _, row := range m {
		if row.ArchivedAt == nil || (row.ParentSessionID == nil && row.EpicTrackerID == nil && row.ParentTrackerID == nil) {
			continue
		}
		like := &models.Session{RepoID: row.RepoID, ParentSessionID: row.ParentSessionID, EpicTrackerID: row.EpicTrackerID, ParentTrackerID: row.ParentTrackerID}
		out = append(out, domain.ArchivedSubSessions{Like: like, Count: 1})
	}
	return out, nil
}

type option func(*models.Session)

func row(id string, opts ...option) *models.Session {
	s := &models.Session{ID: id, RepoID: "repo"}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func on(ticket string) option     { return func(s *models.Session) { s.TrackerID = &ticket } }
func epic(ticket string) option   { return func(s *models.Session) { s.EpicTrackerID = &ticket } }
func sub(ticket string) option    { return func(s *models.Session) { s.ParentTrackerID = &ticket } }
func child(session string) option { return func(s *models.Session) { s.ParentSessionID = &session } }
func repo(id string) option       { return func(s *models.Session) { s.RepoID = id } }
func archived(s *models.Session)  { now := time.Now(); s.ArchivedAt = &now }

// stacked stacks each key on the sessions it maps to.
type stacked map[string][]string

func place(t *testing.T, rows memory, stack stacked, sameOrganization func(context.Context, string, string) bool, id string) Placement {
	t.Helper()
	sess, err := rows.Get(t.Context(), id)
	if err != nil {
		t.Fatalf("get %s: %v", id, err)
	}
	r := &Resolver{
		Sessions:         rows,
		Stack:            func(_ context.Context, s *models.Session) []string { return stack[s.ID] },
		SameOrganization: sameOrganization,
	}
	return r.NewPass().Place(t.Context(), sess)
}

func TestPlace_Sessions_AC306310(t *testing.T) {
	never := func(context.Context, string, string) bool { return false }
	tests := []struct {
		name             string
		rows             memory
		stack            stacked
		sameOrganization func(context.Context, string, string) bool
		id               string
		want             Placement
	}{
		{
			name: "no source is top level",
			rows: memory{row("a", on("A-1"))},
			id:   "a",
		},
		{
			name: "epic without a session for its ticket",
			rows: memory{row("a", on("A-2"), epic("A-9"))},
			id:   "a",
			want: Placement{TrackerID: "A-9"},
		},
		{
			name: "epic with a session for its ticket",
			rows: memory{row("e", on("A-1")), row("a", on("A-2"), epic("A-1"))},
			id:   "a",
			want: Placement{SessionID: "e", TrackerID: "A-1"},
		},
		{
			name: "the oldest session on the parent ticket holds the children",
			rows: memory{row("first", on("A-1")), row("second", on("A-1")), row("a", on("A-2"), sub("A-1"))},
			id:   "a",
			want: Placement{SessionID: "first", TrackerID: "A-1"},
		},
		{
			name: "orchestrator",
			rows: memory{row("o"), row("a", child("o"))},
			id:   "a",
			want: Placement{SessionID: "o"},
		},
		{
			name: "ticket parent",
			rows: memory{row("p", on("A-1")), row("a", on("A-2"), sub("A-1"))},
			id:   "a",
			want: Placement{SessionID: "p", TrackerID: "A-1"},
		},
		{
			name:  "stacked pull request",
			rows:  memory{row("base"), row("a")},
			stack: stacked{"a": {"base"}},
			id:    "a",
			want:  Placement{SessionID: "base"},
		},
		{
			name:  "epic beats orchestrator, ticket parent and stack",
			rows:  memory{row("o"), row("base"), row("a", on("A-3"), epic("A-1"), child("o"))},
			stack: stacked{"a": {"base"}},
			id:    "a",
			want:  Placement{TrackerID: "A-1"},
		},
		{
			name: "an epic run nests a session under its own ticket's parent",
			rows: memory{row("a", on("A-3"), epic("A-1"), sub("A-2"))},
			id:   "a",
			want: Placement{TrackerID: "A-2"},
		},
		{
			name:  "orchestrator beats ticket parent and stack",
			rows:  memory{row("o"), row("base"), row("a", on("A-3"), sub("A-1"), child("o"))},
			stack: stacked{"a": {"base"}},
			id:    "a",
			want:  Placement{SessionID: "o"},
		},
		{
			name:  "ticket parent beats stack",
			rows:  memory{row("base"), row("a", on("A-3"), sub("A-1"))},
			stack: stacked{"a": {"base"}},
			id:    "a",
			want:  Placement{TrackerID: "A-1"},
		},
		{
			name: "a parent that is a child passes on its own parent",
			rows: memory{row("o"), row("mid", child("o")), row("a", child("mid"))},
			id:   "a",
			want: Placement{SessionID: "o"},
		},
		{
			name: "a parent ticket whose session is a sub-issue passes on the grandparent",
			rows: memory{row("mid", on("A-2"), sub("A-1")), row("a", on("A-3"), sub("A-2"))},
			id:   "a",
			want: Placement{TrackerID: "A-1"},
		},
		{
			name: "the epic's own session stays top level",
			rows: memory{row("a", on("A-1"), epic("A-1"))},
			id:   "a",
		},
		{
			name: "two sessions naming each other are both top level",
			rows: memory{row("a", child("b")), row("b", child("a"))},
			id:   "a",
		},
		{
			name:  "a loop across sources is broken",
			rows:  memory{row("a", on("A-1"), sub("A-2")), row("b", on("A-2"))},
			stack: stacked{"b": {"a"}},
			id:    "a",
		},
		{
			name: "a loop above a session leaves it on its own parent",
			rows: memory{row("x", child("y")), row("y", child("x")), row("a", child("x"))},
			id:   "a",
			want: Placement{SessionID: "x"},
		},
		{
			name: "an archived parent session is not a parent",
			rows: memory{row("o", archived), row("a", child("o"))},
			id:   "a",
		},
		{
			name:  "an archived parent gives way to the next source",
			rows:  memory{row("o", archived), row("base"), row("a", child("o"))},
			stack: stacked{"a": {"base"}},
			id:    "a",
			want:  Placement{SessionID: "base"},
		},
		{
			name: "an archived parent ticket session leaves the ticket",
			rows: memory{row("p", on("A-1"), archived), row("a", on("A-2"), sub("A-1"))},
			id:   "a",
			want: Placement{TrackerID: "A-1"},
		},
		{
			name: "a deleted parent session is not a parent",
			rows: memory{row("a", child("gone"))},
			id:   "a",
		},
		{
			name:             "a parent in another organization is not a parent",
			rows:             memory{row("o", repo("other")), row("a", child("o"))},
			sameOrganization: never,
			id:               "a",
		},
		{
			name:             "another organization's session does not take the parent ticket",
			rows:             memory{row("p", on("A-1"), repo("other")), row("a", on("A-2"), sub("A-1"))},
			sameOrganization: never,
			id:               "a",
			want:             Placement{TrackerID: "A-1"},
		},
		{
			name: "a GitHub issue number is only its own repo's ticket",
			rows: memory{row("p", on("GH-1"), repo("other")), row("a", on("GH-2"), sub("GH-1"))},
			id:   "a",
			want: Placement{TrackerID: "GH-1"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := place(t, tc.rows, tc.stack, tc.sameOrganization, tc.id); got != tc.want {
				t.Errorf("Place(%s) = %+v, want %+v", tc.id, got, tc.want)
			}
		})
	}
}

func TestArchivedMerged_Sessions_AC306319(t *testing.T) {
	// o is a session two archived sessions were created from, p works on the
	// ticket one archived sub-issue names, and c is a live sibling of each.
	rows := memory{
		row("o"), row("by-o-1", child("o"), archived), row("by-o-2", child("o"), archived), row("c-o", child("o")),
		row("p", on("A-1")), row("sub-of-a1", sub("A-1"), archived), row("epic-of-a1", epic("A-1"), archived), row("c-a1", on("A-2"), sub("A-1")),
		row("c-a7", on("A-8"), sub("A-7")), row("sub-of-a7", sub("A-7"), archived),
		row("c-gh", sub("GH-1")), row("other-gh", sub("GH-1"), repo("other"), archived),
		row("foreign", sub("A-1"), repo("foreign"), archived),
		row("live-sub", sub("A-1")),
		row("alone"),
	}
	sameOrganization := func(_ context.Context, a, b string) bool {
		return a != "foreign" && b != "foreign"
	}
	for id, want := range map[string]int{
		"o":     2,
		"c-o":   2,
		"p":     2,
		"c-a1":  2,
		"c-a7":  1,
		"c-gh":  0,
		"alone": 0,
	} {
		t.Run(id, func(t *testing.T) {
			sess, err := rows.Get(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			pass := (&Resolver{Sessions: rows, SameOrganization: sameOrganization}).NewPass()
			if got := pass.ArchivedMerged(t.Context(), sess, pass.Place(t.Context(), sess)); got != want {
				t.Errorf("ArchivedMerged(%s) = %d, want %d", id, got, want)
			}
		})
	}
}
