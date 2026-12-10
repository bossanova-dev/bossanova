package notesearch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossalib/notetag"
)

func testKey(fill byte) []byte {
	return bytes.Repeat([]byte{fill}, contentkey.KeySize)
}

func distinctTags(n int) []string {
	tags := make([]string, n)
	for i := range tags {
		tags[i] = fmt.Sprintf("tag-%02d", i)
	}
	return tags
}

func strPtr(s string) *string {
	return &s
}

func noteIDs(notes []*pb.OrganizationNote) []string {
	ids := make([]string, len(notes))
	for i, n := range notes {
		ids[i] = n.GetId()
	}
	return ids
}

func TestTagHashes(t *testing.T) {
	key := testKey(0x69)
	input := []string{"", "CRON", "   ", "Tech-Debt", "  ÉCLAIR  ", "cron"}

	got, err := TagHashes(key, input)
	if err != nil {
		t.Fatalf("TagHashes: %v", err)
	}
	want, err := notetag.HashFilter(key, input)
	if err != nil {
		t.Fatalf("notetag.HashFilter: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("TagHashes = %v, want %v", got, want)
	}

	empty, err := TagHashes(key, []string{"", "  "})
	if err != nil || len(empty) != 0 {
		t.Fatalf("TagHashes(blanks) = %v, %v; want empty, nil", empty, err)
	}

	if _, err := TagHashes(key, []string{strings.Repeat("x", models.NoteMaxTagLength+1)}); !errors.Is(err, notetag.ErrInvalidTag) {
		t.Fatalf("TagHashes(oversize) err = %v, want ErrInvalidTag", err)
	}
	if _, err := TagHashes([]byte("short"), []string{"cron"}); err == nil {
		t.Fatal("TagHashes(short key) succeeded, want error")
	}
}

func TestMatchesBody(t *testing.T) {
	cases := []struct {
		name   string
		note   *pb.OrganizationNote
		search string
		want   bool
	}{
		{name: "blank search matches empty body", note: &pb.OrganizationNote{Body: ""}, search: "", want: true},
		{name: "whitespace search matches any body", note: &pb.OrganizationNote{Body: "anything"}, search: " \t\n ", want: true},
		{name: "case insensitive ascii", note: &pb.OrganizationNote{Body: "Hello World"}, search: "hElLo wOr", want: true},
		{name: "case insensitive unicode", note: &pb.OrganizationNote{Body: "Café ÉCLAIR recipe"}, search: "  éclair  ", want: true},
		{name: "trimmed search", note: &pb.OrganizationNote{Body: "find needle here"}, search: "  needle  ", want: true},
		{name: "non matching substring", note: &pb.OrganizationNote{Body: "alpha beta"}, search: "gamma", want: false},
		{name: "percent literal matches", note: &pb.OrganizationNote{Body: "save 50% today"}, search: "50%", want: true},
		{name: "percent is not sql wildcard", note: &pb.OrganizationNote{Body: "save 500 today"}, search: "50%", want: false},
		{name: "underscore literal matches", note: &pb.OrganizationNote{Body: "key a_b value"}, search: "a_b", want: true},
		{name: "underscore is not sql wildcard", note: &pb.OrganizationNote{Body: "key axb value"}, search: "a_b", want: false},
		{name: "backslash literal matches", note: &pb.OrganizationNote{Body: `path\to\file`}, search: `path\to`, want: true},
		{name: "backslash does not escape wildcard", note: &pb.OrganizationNote{Body: "save 50% today"}, search: `50\%`, want: false},
		{name: "backslash plus percent literal matches", note: &pb.OrganizationNote{Body: `save 50\% today`}, search: `50\%`, want: true},
		{name: "nil note returns false", note: nil, search: "", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Matches(tc.note, tc.search, nil)
			if err != nil {
				t.Fatalf("Matches(%q) error = %v", tc.search, err)
			}
			if got != tc.want {
				t.Errorf("Matches(body=%q, search=%q) = %v, want %v", tc.note.GetBody(), tc.search, got, tc.want)
			}
		})
	}
}

func TestMatchesTags(t *testing.T) {
	note := &pb.OrganizationNote{
		Id:   "n1",
		Body: "Database migration plan",
		Tags: []string{"  Tech-Debt  ", "ÉCLAIR"},
	}

	cases := []struct {
		name   string
		note   *pb.OrganizationNote
		search string
		tags   []string
		want   bool
	}{
		{name: "nil tags no restriction", note: note, tags: nil, want: true},
		{name: "blank tags no restriction", note: note, tags: []string{"", "  ", "\t"}, want: true},
		{name: "normalized single tag", note: note, tags: []string{" tech-debt "}, want: true},
		{name: "normalized unicode tag", note: note, tags: []string{"éclair"}, want: true},
		{name: "any tag matches (OR)", note: note, tags: []string{"missing", "TECH-DEBT", "other"}, want: true},
		{name: "duplicate and blank tags ignored", note: note, tags: []string{"", "tech-debt", "TECH-DEBT", "  "}, want: true},
		{name: "no tag matches", note: note, tags: []string{"alpha", "beta"}, want: false},
		{name: "note without tags does not match tag filter", note: &pb.OrganizationNote{Body: "x"}, tags: []string{"alpha"}, want: false},
		{name: "body and tag both match", note: note, search: "migration", tags: []string{"other", "tech-debt"}, want: true},
		{name: "body matches but tag fails", note: note, search: "migration", tags: []string{"other"}, want: false},
		{name: "tag matches but body fails", note: note, search: "unrelated", tags: []string{"tech-debt"}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Matches(tc.note, tc.search, tc.tags)
			if err != nil {
				t.Fatalf("Matches error = %v", err)
			}
			if got != tc.want {
				t.Errorf("Matches = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("invalid oversize tag", func(t *testing.T) {
		if _, err := Matches(note, "", []string{strings.Repeat("t", models.NoteMaxTagLength+1)}); !errors.Is(err, notetag.ErrInvalidTag) {
			t.Fatalf("Matches(oversize) err = %v, want ErrInvalidTag", err)
		}
	})
	t.Run("invalid too many tags", func(t *testing.T) {
		if _, err := Matches(note, "", distinctTags(models.NoteMaxTags+1)); !errors.Is(err, notetag.ErrInvalidTag) {
			t.Fatalf("Matches(too many) err = %v, want ErrInvalidTag", err)
		}
	})
}

func TestFilter(t *testing.T) {
	notes := []*pb.OrganizationNote{
		{Id: "1", Body: "Save 50% on builds", Tags: []string{"ci", "perf"}},
		{Id: "2", Body: "Save 500ms on tests", Tags: []string{"ci"}},
		{Id: "3", Body: "Another 50% win", Tags: []string{"ops"}},
		{Id: "4", Body: "50% in PERF", Tags: []string{"PERF"}},
	}

	got, err := Filter(notes, "50%", []string{"  perf ", "ci"})
	if err != nil {
		t.Fatalf("Filter: %v", err)
	}
	if want := []string{"1", "4"}; !slices.Equal(noteIDs(got), want) {
		t.Errorf("Filter IDs = %v, want %v", noteIDs(got), want)
	}

	empty, err := Filter(notes, "does-not-exist", nil)
	if err != nil {
		t.Fatalf("Filter(no match): %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Errorf("Filter(no match) = %#v, want non-nil empty slice", empty)
	}

	emptyNilInput, err := Filter(nil, "", nil)
	if err != nil {
		t.Fatalf("Filter(nil): %v", err)
	}
	if emptyNilInput == nil || len(emptyNilInput) != 0 {
		t.Errorf("Filter(nil) = %#v, want non-nil empty slice", emptyNilInput)
	}

	if _, err := Filter(nil, "", []string{strings.Repeat("x", models.NoteMaxTagLength+1)}); !errors.Is(err, notetag.ErrInvalidTag) {
		t.Fatalf("Filter(invalid tag) err = %v, want ErrInvalidTag", err)
	}
}

func TestListBlankSearchPreservesSinglePageAndToken(t *testing.T) {
	callerReq := &pb.ListOrganizationNotesRequest{
		OrganizationId: "org-1",
		AuthorUserId:   strPtr("user-1"),
		RepoOriginUrl:  strPtr("https://github.com/acme/repo"),
		SessionId:      strPtr("sess-1"),
		Tags:           []string{"hash-a", "hash-b"},
		Search:         strPtr("must-be-cleared"), //nolint:staticcheck // Verify deprecated server-side Search is stripped before fetch.
		PageSize:       25,
		PageToken:      "tok-0",
	}

	var calls []*pb.ListOrganizationNotesRequest
	fetch := func(_ context.Context, req *pb.ListOrganizationNotesRequest) (*pb.ListOrganizationNotesResponse, error) {
		calls = append(calls, req)
		return &pb.ListOrganizationNotesResponse{
			Notes: []*pb.OrganizationNote{
				{Id: "n1", Body: "first", Tags: []string{"alpha"}},
				{Id: "n2", Body: "second", Tags: []string{"beta"}},
			},
			NextPageToken: "tok-1",
		}, nil
	}

	resp, err := List(context.Background(), callerReq, "   \t ", nil, fetch)
	if err != nil {
		t.Fatalf("List(blank search): %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("fetch calls = %d, want 1", len(calls))
	}
	if calls[0].Search != nil { //nolint:staticcheck // Verify deprecated Search field is never sent.
		t.Errorf("fetched req.Search = %v, want nil", calls[0].Search) //nolint:staticcheck // Verify deprecated Search field is never sent.
	}
	if calls[0].GetPageSize() != 25 || calls[0].GetPageToken() != "tok-0" {
		t.Errorf("fetched pageSize=%d pageToken=%q, want 25, tok-0", calls[0].GetPageSize(), calls[0].GetPageToken())
	}
	if !slices.Equal(calls[0].GetTags(), []string{"hash-a", "hash-b"}) {
		t.Errorf("fetched tags = %v, want [hash-a hash-b]", calls[0].GetTags())
	}
	if callerReq.Search == nil || *callerReq.Search != "must-be-cleared" { //nolint:staticcheck // Verify caller request was not mutated.
		t.Errorf("callerReq.Search was mutated to %v", callerReq.Search) //nolint:staticcheck // Verify caller request was not mutated.
	}
	if resp.GetNextPageToken() != "tok-1" {
		t.Errorf("NextPageToken = %q, want tok-1", resp.GetNextPageToken())
	}
	if want := []string{"n1", "n2"}; !slices.Equal(noteIDs(resp.GetNotes()), want) {
		t.Errorf("note IDs = %v, want %v", noteIDs(resp.GetNotes()), want)
	}

	calls = nil
	respFiltered, err := List(context.Background(), callerReq, "", []string{" BETA "}, fetch)
	if err != nil {
		t.Fatalf("List(blank search + tags): %v", err)
	}
	if len(calls) != 1 {
		t.Fatalf("fetch calls = %d, want 1", len(calls))
	}
	if respFiltered.GetNextPageToken() != "tok-1" {
		t.Errorf("NextPageToken = %q, want tok-1", respFiltered.GetNextPageToken())
	}
	if want := []string{"n2"}; !slices.Equal(noteIDs(respFiltered.GetNotes()), want) {
		t.Errorf("filtered note IDs = %v, want %v", noteIDs(respFiltered.GetNotes()), want)
	}
}

func TestListSearchWalksEveryPage(t *testing.T) {
	pages := map[string]*pb.ListOrganizationNotesResponse{
		"start": {
			Notes: []*pb.OrganizationNote{
				{Id: "p1-match", Body: "CPU 50% spike", Tags: []string{"ops"}},
				{Id: "p1-wrong-body", Body: "CPU 500ms spike", Tags: []string{"ops"}},
				{Id: "p1-wrong-tag", Body: "CPU 50% spike", Tags: []string{"other"}},
			},
			NextPageToken: "page-2",
		},
		"page-2": {
			Notes: []*pb.OrganizationNote{
				{Id: "p2-none", Body: "nothing here", Tags: []string{"ops"}},
			},
			NextPageToken: "page-3",
		},
		"page-3": {
			Notes: []*pb.OrganizationNote{
				{Id: "p3-match", Body: "another 50% alert", Tags: []string{"  INCIDENT  "}},
			},
			NextPageToken: "",
		},
	}

	callerReq := &pb.ListOrganizationNotesRequest{
		OrganizationId: "org-1",
		Tags:           []string{"hash-ops", "hash-incident"},
		Search:         strPtr("legacy-search"), //nolint:staticcheck // Verify deprecated server-side Search is stripped before fetch.
		PageSize:       10,
		PageToken:      "start",
	}

	var calls []*pb.ListOrganizationNotesRequest
	fetch := func(_ context.Context, req *pb.ListOrganizationNotesRequest) (*pb.ListOrganizationNotesResponse, error) {
		calls = append(calls, req)
		page, ok := pages[req.GetPageToken()]
		if !ok {
			return nil, fmt.Errorf("unexpected page token %q", req.GetPageToken())
		}
		return page, nil
	}

	resp, err := List(context.Background(), callerReq, "  50% ", []string{"OPS", "incident"}, fetch)
	if err != nil {
		t.Fatalf("List(search): %v", err)
	}

	if len(calls) != 3 {
		t.Fatalf("fetch calls = %d, want 3", len(calls))
	}
	wantTokens := []string{"start", "page-2", "page-3"}
	for i, req := range calls {
		if req.Search != nil { //nolint:staticcheck // Verify deprecated Search field is never sent.
			t.Errorf("call %d: req.Search = %v, want nil", i, req.Search) //nolint:staticcheck // Verify deprecated Search field is never sent.
		}
		if req.GetPageSize() != MaxPageSize {
			t.Errorf("call %d: req.PageSize = %d, want %d", i, req.GetPageSize(), MaxPageSize)
		}
		if req.GetPageToken() != wantTokens[i] {
			t.Errorf("call %d: req.PageToken = %q, want %q", i, req.GetPageToken(), wantTokens[i])
		}
		if req.GetOrganizationId() != "org-1" {
			t.Errorf("call %d: req.OrganizationId = %q, want org-1", i, req.GetOrganizationId())
		}
		if !slices.Equal(req.GetTags(), []string{"hash-ops", "hash-incident"}) {
			t.Errorf("call %d: req.Tags = %v, want [hash-ops hash-incident]", i, req.GetTags())
		}
	}

	if callerReq.GetPageSize() != 10 || callerReq.GetPageToken() != "start" || callerReq.Search == nil { //nolint:staticcheck // Verify caller request was not mutated.
		t.Errorf("callerReq was mutated: size=%d token=%q search=%v", callerReq.GetPageSize(), callerReq.GetPageToken(), callerReq.Search) //nolint:staticcheck // Verify caller request was not mutated.
	}

	if resp.GetNextPageToken() != "" {
		t.Errorf("NextPageToken = %q, want empty", resp.GetNextPageToken())
	}
	if want := []string{"p1-match", "p3-match"}; !slices.Equal(noteIDs(resp.GetNotes()), want) {
		t.Errorf("matched IDs = %v, want %v", noteIDs(resp.GetNotes()), want)
	}
}

func TestListSearchNoMatchesReturnsNonNilEmptySlice(t *testing.T) {
	fetch := func(_ context.Context, _ *pb.ListOrganizationNotesRequest) (*pb.ListOrganizationNotesResponse, error) {
		return &pb.ListOrganizationNotesResponse{
			Notes:         []*pb.OrganizationNote{{Id: "1", Body: "hello"}},
			NextPageToken: "",
		}, nil
	}

	resp, err := List(context.Background(), &pb.ListOrganizationNotesRequest{OrganizationId: "org-1"}, "missing", nil, fetch)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if resp.GetNotes() == nil || len(resp.GetNotes()) != 0 {
		t.Errorf("Notes = %#v, want non-nil empty slice", resp.GetNotes())
	}
	if resp.GetNextPageToken() != "" {
		t.Errorf("NextPageToken = %q, want empty", resp.GetNextPageToken())
	}
}

func TestListSearchErrors(t *testing.T) {
	t.Run("repeated page token cycles", func(t *testing.T) {
		calls := 0
		fetch := func(_ context.Context, req *pb.ListOrganizationNotesRequest) (*pb.ListOrganizationNotesResponse, error) {
			calls++
			switch req.GetPageToken() {
			case "":
				return &pb.ListOrganizationNotesResponse{NextPageToken: "tok-a"}, nil
			case "tok-a":
				return &pb.ListOrganizationNotesResponse{NextPageToken: "tok-b"}, nil
			case "tok-b":
				return &pb.ListOrganizationNotesResponse{NextPageToken: "tok-a"}, nil
			default:
				return nil, fmt.Errorf("unexpected token %q", req.GetPageToken())
			}
		}

		_, err := List(context.Background(), &pb.ListOrganizationNotesRequest{OrganizationId: "org-1"}, "needle", nil, fetch)
		if !errors.Is(err, ErrRepeatedPageToken) {
			t.Fatalf("List(cycle) err = %v, want ErrRepeatedPageToken", err)
		}
		if calls != 3 {
			t.Errorf("fetch calls = %d, want 3", calls)
		}
	})

	t.Run("repeats initial non-empty token immediately", func(t *testing.T) {
		calls := 0
		fetch := func(_ context.Context, _ *pb.ListOrganizationNotesRequest) (*pb.ListOrganizationNotesResponse, error) {
			calls++
			return &pb.ListOrganizationNotesResponse{NextPageToken: "stuck"}, nil
		}

		_, err := List(context.Background(), &pb.ListOrganizationNotesRequest{PageToken: "stuck"}, "needle", nil, fetch)
		if !errors.Is(err, ErrRepeatedPageToken) {
			t.Fatalf("List(stuck) err = %v, want ErrRepeatedPageToken", err)
		}
		if calls != 1 {
			t.Errorf("fetch calls = %d, want 1", calls)
		}
	})

	t.Run("invalid tags fail before fetch", func(t *testing.T) {
		called := false
		fetch := func(_ context.Context, _ *pb.ListOrganizationNotesRequest) (*pb.ListOrganizationNotesResponse, error) {
			called = true
			return &pb.ListOrganizationNotesResponse{}, nil
		}
		_, err := List(context.Background(), &pb.ListOrganizationNotesRequest{}, "needle", []string{strings.Repeat("z", models.NoteMaxTagLength+1)}, fetch)
		if !errors.Is(err, notetag.ErrInvalidTag) {
			t.Fatalf("List(invalid tag) err = %v, want ErrInvalidTag", err)
		}
		if called {
			t.Error("fetch was called despite invalid tags")
		}
	})

	t.Run("fetch error propagates", func(t *testing.T) {
		wantErr := errors.New("backend unavailable")
		fetch := func(_ context.Context, req *pb.ListOrganizationNotesRequest) (*pb.ListOrganizationNotesResponse, error) {
			if req.GetPageToken() == "" {
				return &pb.ListOrganizationNotesResponse{NextPageToken: "page-2"}, nil
			}
			return nil, wantErr
		}
		_, err := List(context.Background(), &pb.ListOrganizationNotesRequest{}, "needle", nil, fetch)
		if !errors.Is(err, wantErr) {
			t.Fatalf("List(fetch err) = %v, want %v", err, wantErr)
		}
	})

	t.Run("nil fetcher returns error", func(t *testing.T) {
		if _, err := List(context.Background(), &pb.ListOrganizationNotesRequest{}, "", nil, nil); err == nil {
			t.Fatal("List(nil fetcher) succeeded, want error")
		}
	})

	t.Run("cancelled context stops walk", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		fetch := func(_ context.Context, _ *pb.ListOrganizationNotesRequest) (*pb.ListOrganizationNotesResponse, error) {
			calls++
			cancel()
			return &pb.ListOrganizationNotesResponse{NextPageToken: "next"}, nil
		}
		_, err := List(ctx, &pb.ListOrganizationNotesRequest{}, "needle", nil, fetch)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("List(canceled) err = %v, want context.Canceled", err)
		}
		if calls != 1 {
			t.Errorf("fetch calls = %d, want 1", calls)
		}
	})
}
