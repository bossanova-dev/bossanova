package home

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"connectrpc.com/connect"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type setupCheckHomeClient struct {
	Client
	repos           []*pb.Repo
	reposErr        error
	listReposCalls  atomic.Int32
	listSetupCalls  atomic.Int32
	requestedRepos  []string
	responsesByRepo map[string]*pb.ListSetupChecksResponse
	listSetupErr    error
	listSetupHook   func(ctx context.Context, req *pb.ListSetupChecksRequest) (*pb.ListSetupChecksResponse, error)
}

func (c *setupCheckHomeClient) ListRepos(context.Context) ([]*pb.Repo, error) {
	c.listReposCalls.Add(1)
	if c.reposErr != nil {
		return nil, c.reposErr
	}
	return c.repos, nil
}

func (c *setupCheckHomeClient) ListSetupChecks(ctx context.Context, req *pb.ListSetupChecksRequest) (*pb.ListSetupChecksResponse, error) {
	c.listSetupCalls.Add(1)
	c.requestedRepos = append(c.requestedRepos, req.GetRepoId())
	if c.listSetupHook != nil {
		return c.listSetupHook(ctx, req)
	}
	if c.listSetupErr != nil {
		return nil, c.listSetupErr
	}
	if resp, ok := c.responsesByRepo[req.GetRepoId()]; ok {
		return resp, nil
	}
	return &pb.ListSetupChecksResponse{}, nil
}

func setupCheckHome(sessions []*pb.Session, count, width, height int) Model {
	h := NewModel(nil, context.Background(), nil)
	h.Loading = false
	h.RepoCount = 1
	h.Width = width
	h.Height = height
	h.Sessions = sessions
	h.newSetupCheckCount = count
	h.BuildTableRows()
	return h
}

func applyHomeMsg(t *testing.T, h Model, msg tea.Msg) Model {
	t.Helper()
	m, _ := h.Update(msg)
	return m.(Model)
}

func TestHomeSetupCheckCount_BossInit_AC275304(t *testing.T) {
	t.Run("machine checks counted once across two repos", func(t *testing.T) {
		var inFlight atomic.Int32
		var maxConcurrent atomic.Int32
		c := &setupCheckHomeClient{
			repos: []*pb.Repo{
				{Id: "repo-1"},
				{Id: "repo-2"},
			},
		}
		c.listSetupHook = func(_ context.Context, req *pb.ListSetupChecksRequest) (*pb.ListSetupChecksResponse, error) {
			cur := inFlight.Add(1)
			defer inFlight.Add(-1)
			if cur > maxConcurrent.Load() {
				maxConcurrent.Store(cur)
			}
			switch req.GetRepoId() {
			case "repo-1":
				return &pb.ListSetupChecksResponse{Checks: []*pb.SetupCheck{
					{Id: "gh-auth", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_MACHINE, IsNew: true},
					{Id: "agent-runner", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_MACHINE, IsNew: false},
					{Id: "repo-hooks", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_REPO, IsNew: true},
					{Id: "repo-ci", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_CI, IsNew: true},
				}}, nil
			case "repo-2":
				return &pb.ListSetupChecksResponse{Checks: []*pb.SetupCheck{
					{Id: "gh-auth", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_MACHINE, IsNew: true},
					{Id: "repo-hooks", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_REPO, IsNew: true},
					{Id: "repo-ci", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_CI, IsNew: false},
				}}, nil
			default:
				t.Fatalf("unexpected repo_id %q", req.GetRepoId())
				return nil, nil
			}
		}

		cmd := fetchSetupCheckCount(c, context.Background(), 42)
		if cmd == nil {
			t.Fatal("fetchSetupCheckCount returned nil for a SetupCheckLister client")
		}
		msg, ok := cmd().(SetupCheckCountMsg)
		if !ok {
			t.Fatalf("command returned unexpected message type")
		}
		if msg.Err != nil {
			t.Fatalf("unexpected error: %v", msg.Err)
		}
		if msg.HomeGeneration != 42 {
			t.Fatalf("HomeGeneration = %d, want 42", msg.HomeGeneration)
		}
		if msg.Count != 4 {
			t.Fatalf("count = %d, want 4", msg.Count)
		}
		if want := []string{"repo-1", "repo-2"}; !reflect.DeepEqual(c.requestedRepos, want) {
			t.Fatalf("requested repos = %v, want %v", c.requestedRepos, want)
		}
		if maxConcurrent.Load() != 1 {
			t.Fatalf("max concurrent ListSetupChecks = %d, want 1 (sequential)", maxConcurrent.Load())
		}
	})

	t.Run("no registered repos counts only machine new checks", func(t *testing.T) {
		c := &setupCheckHomeClient{
			repos: nil,
			responsesByRepo: map[string]*pb.ListSetupChecksResponse{
				"": {Checks: []*pb.SetupCheck{
					{Id: "gh-auth", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_MACHINE, IsNew: true},
					{Id: "agent-runner", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_MACHINE, IsNew: false},
					{Id: "repo-registered", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_REPO, Status: pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED, IsNew: true},
					{Id: "repo-ci", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_CI, Status: pb.SetupCheckStatus_SETUP_CHECK_STATUS_BLOCKED, IsNew: true},
				}},
			},
		}

		cmd := fetchSetupCheckCount(c, context.Background(), 9)
		if cmd == nil {
			t.Fatal("fetchSetupCheckCount returned nil")
		}
		msg := cmd().(SetupCheckCountMsg)
		if msg.Err != nil {
			t.Fatalf("unexpected error: %v", msg.Err)
		}
		if msg.Count != 1 {
			t.Fatalf("count = %d, want 1 (machine new only)", msg.Count)
		}
		if want := []string{""}; !reflect.DeepEqual(c.requestedRepos, want) {
			t.Fatalf("requested repos = %v, want %v", c.requestedRepos, want)
		}
	})

	t.Run("client without SetupCheckLister issues no command", func(t *testing.T) {
		c := &stubClient{}
		h := NewModel(c, context.Background(), nil)
		if h.setupChecksFetching {
			t.Fatal("NewModel set setupChecksFetching for a client without SetupCheckLister")
		}
		if cmd := fetchSetupCheckCount(c, context.Background(), h.Generation); cmd != nil {
			t.Fatal("fetchSetupCheckCount returned a command for a client without SetupCheckLister")
		}
		if cmd := fetchSetupCheckCount(nil, context.Background(), h.Generation); cmd != nil {
			t.Fatal("fetchSetupCheckCount returned a command for nil client")
		}
		clock := h.StartedAt.Add(30 * time.Minute)
		h.Now = func() time.Time { return clock }
		if cmd := h.tickSetupCheckCount(); cmd != nil {
			t.Fatal("tickSetupCheckCount issued a command for a client without SetupCheckLister")
		}
		if h.setupChecksFetching {
			t.Fatal("tickSetupCheckCount left setupChecksFetching true for an unsupported client")
		}
	})

	t.Run("first tick after NewModel issues no fetch", func(t *testing.T) {
		c := &setupCheckHomeClient{
			repos: []*pb.Repo{{Id: "repo-1"}},
		}
		h := NewModel(c, context.Background(), nil)
		if !h.setupChecksFetching {
			t.Fatal("NewModel did not mark Init's setup-check fetch as in flight")
		}
		if cmd := h.tickSetupCheckCount(); cmd != nil {
			t.Fatal("first tick after NewModel started a duplicate setup-check fetch")
		}
		clock := h.StartedAt.Add(20 * time.Minute)
		h.Now = func() time.Time { return clock }
		if cmd := h.tickSetupCheckCount(); cmd != nil {
			t.Fatal("tick while Init's fetch is still in flight started a second fetch")
		}
		if c.listReposCalls.Load() != 0 || c.listSetupCalls.Load() != 0 {
			t.Fatalf("client calls = (%d repos, %d setup), want (0, 0)", c.listReposCalls.Load(), c.listSetupCalls.Load())
		}
	})

	t.Run("poll tick refetches after 15 minutes", func(t *testing.T) {
		c := &setupCheckHomeClient{
			repos: []*pb.Repo{{Id: "repo-1"}},
			responsesByRepo: map[string]*pb.ListSetupChecksResponse{
				"repo-1": {Checks: []*pb.SetupCheck{
					{Id: "gh-auth", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_MACHINE, IsNew: true},
				}},
			},
		}
		t0 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
		clock := t0
		h := NewModel(c, context.Background(), nil)
		h.Now = func() time.Time { return clock }
		h.setupChecksFetchedAt = t0

		initCmd := fetchSetupCheckCount(h.Client, h.Ctx, h.Generation)
		h = applyHomeMsg(t, h, initCmd())
		if h.newSetupCheckCount != 1 {
			t.Fatalf("count after Init = %d, want 1", h.newSetupCheckCount)
		}
		if c.listSetupCalls.Load() != 1 {
			t.Fatalf("setup calls after Init = %d, want 1", c.listSetupCalls.Load())
		}

		clock = t0.Add(15*time.Minute - time.Second)
		if cmd := h.tickSetupCheckCount(); cmd != nil {
			t.Fatal("tick before 15 minutes triggered a refetch")
		}

		clock = t0.Add(15 * time.Minute)
		c.responsesByRepo["repo-1"] = &pb.ListSetupChecksResponse{Checks: []*pb.SetupCheck{
			{Id: "gh-auth", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_MACHINE, IsNew: true},
			{Id: "repo-hooks", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_REPO, IsNew: true},
		}}
		refetchCmd := h.tickSetupCheckCount()
		if refetchCmd == nil {
			t.Fatal("tick at 15 minutes did not refetch")
		}
		clock = t0.Add(35 * time.Minute)
		if cmd := h.tickSetupCheckCount(); cmd != nil {
			t.Fatal("tick while refetch is in flight started another fetch")
		}
		h = applyHomeMsg(t, h, refetchCmd())
		if h.newSetupCheckCount != 2 {
			t.Fatalf("count after 15m refetch = %d, want 2", h.newSetupCheckCount)
		}
		if c.listSetupCalls.Load() != 2 {
			t.Fatalf("setup calls after 15m refetch = %d, want 2", c.listSetupCalls.Load())
		}
	})

	t.Run("transient error keeps previous count", func(t *testing.T) {
		c := &setupCheckHomeClient{
			repos:        []*pb.Repo{{Id: "repo-1"}},
			listSetupErr: errors.New("daemon busy"),
		}
		t0 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
		clock := t0
		h := NewModel(c, context.Background(), nil)
		h.Now = func() time.Time { return clock }
		h.setupChecksFetchedAt = t0
		h = applyHomeMsg(t, h, SetupCheckCountMsg{HomeGeneration: h.Generation, Count: 3})

		clock = t0.Add(15 * time.Minute)
		cmd := h.tickSetupCheckCount()
		if cmd == nil {
			t.Fatal("expected refetch command")
		}
		h = applyHomeMsg(t, h, cmd())
		if h.newSetupCheckCount != 3 {
			t.Fatalf("count after transient error = %d, want 3 preserved", h.newSetupCheckCount)
		}
		if h.setupChecksUnsupported {
			t.Fatal("transient error marked client unsupported")
		}
		if h.setupChecksFetching {
			t.Fatal("transient error left setupChecksFetching true")
		}
	})

	t.Run("unimplemented hides line and stops refetching", func(t *testing.T) {
		c := &setupCheckHomeClient{
			repos:        []*pb.Repo{{Id: "repo-1"}},
			listSetupErr: rpcerror.WrapError(connect.NewError(connect.CodeUnimplemented, errors.New("setup checks are host-local"))),
		}
		t0 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
		clock := t0
		h := NewModel(c, context.Background(), nil)
		h.Loading = false
		h.Width = 100
		h.Height = 24
		h.Sessions = manySessions(50)
		h.Now = func() time.Time { return clock }
		h.setupChecksFetchedAt = t0
		h = applyHomeMsg(t, h, SetupCheckCountMsg{HomeGeneration: h.Generation, Count: 2})
		h.BuildTableRows()
		heightWithLine := h.Table.Height()

		clock = t0.Add(15 * time.Minute)
		cmd := h.tickSetupCheckCount()
		if cmd == nil {
			t.Fatal("expected refetch command")
		}
		h = applyHomeMsg(t, h, cmd())
		if h.newSetupCheckCount != 0 || h.setupCheckLine() != "" {
			t.Fatalf("Unimplemented did not hide line: count=%d line=%q", h.newSetupCheckCount, h.setupCheckLine())
		}
		if !h.setupChecksUnsupported {
			t.Fatal("Unimplemented did not mark setupChecksUnsupported")
		}
		if h.Table.Height() <= heightWithLine {
			t.Fatalf("table height = %d after hiding line, want > %d", h.Table.Height(), heightWithLine)
		}

		clock = t0.Add(60 * time.Minute)
		if cmd := h.tickSetupCheckCount(); cmd != nil {
			t.Fatal("tick refetched after Unimplemented")
		}
		if cmd := h.startSetupCheckCountFetch(); cmd != nil {
			t.Fatal("startSetupCheckCountFetch refetched after Unimplemented")
		}
	})

	t.Run("stale generation is dropped", func(t *testing.T) {
		c := &setupCheckHomeClient{}
		h := NewModel(c, context.Background(), nil)
		h.newSetupCheckCount = 2
		h.setupChecksFetching = true

		h = applyHomeMsg(t, h, SetupCheckCountMsg{HomeGeneration: h.Generation + 1, Count: 9})
		if h.newSetupCheckCount != 2 || !h.setupChecksFetching {
			t.Fatalf("stale success was applied: count=%d fetching=%v", h.newSetupCheckCount, h.setupChecksFetching)
		}

		h = applyHomeMsg(t, h, SetupCheckCountMsg{
			HomeGeneration: h.Generation - 1,
			Err:            rpcerror.WrapError(connect.NewError(connect.CodeUnimplemented, errors.New("old"))),
		})
		if h.newSetupCheckCount != 2 || h.setupChecksUnsupported || !h.setupChecksFetching {
			t.Fatalf("stale Unimplemented was applied: count=%d unsupported=%v fetching=%v",
				h.newSetupCheckCount, h.setupChecksUnsupported, h.setupChecksFetching)
		}
	})

	t.Run("View makes no client calls", func(t *testing.T) {
		c := &setupCheckHomeClient{
			repos: []*pb.Repo{{Id: "repo-1"}},
		}
		for name, sessions := range map[string][]*pb.Session{
			"empty state":   nil,
			"session table": {{Id: "sess-1", Title: "Active work"}},
		} {
			t.Run(name, func(t *testing.T) {
				h := NewModel(c, context.Background(), nil)
				h.Loading = false
				h.RepoCount = 1
				h.Width = 120
				h.Height = 40
				h.Sessions = sessions
				h.newSetupCheckCount = 2
				h.BuildTableRows()

				_ = h.View()
				_ = h.View()
				if c.listReposCalls.Load() != 0 || c.listSetupCalls.Load() != 0 {
					t.Fatalf("View() called client: repos=%d setup=%d", c.listReposCalls.Load(), c.listSetupCalls.Load())
				}
			})
		}
	})

	t.Run("footer reserves exact line height at widths 40, 72, and 200", func(t *testing.T) {
		for _, width := range []int{40, 72, 200} {
			h := setupCheckHome([]*pb.Session{{Id: "sess-1", Title: "Active work"}}, 0, width, 40)
			quiet := h.SessionTableFooterLineCount()
			if line := h.setupCheckLine(); line != "" {
				t.Fatalf("width %d: zero count rendered %q", width, line)
			}

			h.newSetupCheckCount = 3
			line := h.setupCheckLine()
			if line == "" {
				t.Fatalf("width %d: non-zero count rendered empty line", width)
			}
			if got, want := h.SessionTableFooterLineCount(), quiet+1+lipgloss.Height(line); got != want {
				t.Fatalf("width %d: footer line count = %d, want %d (quiet %d + separator + %d-row line)",
					width, got, want, quiet, lipgloss.Height(line))
			}
		}
	})

	t.Run("full table stays inside a 24-row terminal", func(t *testing.T) {
		for _, width := range []int{40, 72, 200} {
			h := setupCheckHome(manySessions(100), 3, width, 24)
			if h.setupCheckLine() == "" {
				t.Fatalf("width %d: setup check line empty", width)
			}
			if got := ui.BannerOverhead + lipgloss.Height(h.View().Content); got > h.Height {
				t.Fatalf("width %d: frame height = %d, exceeds terminal height %d", width, got, h.Height)
			}
		}

		h := setupCheckHome(manySessions(100), 0, 100, 24)
		before := h.Table.Height()
		h = applyHomeMsg(t, h, SetupCheckCountMsg{HomeGeneration: h.Generation, Count: 2})
		if h.Table.Height() >= before {
			t.Fatalf("table height = %d after setup check line appeared, want below %d", h.Table.Height(), before)
		}
		if got := ui.BannerOverhead + lipgloss.Height(h.View().Content); got > h.Height {
			t.Fatalf("frame height = %d after count message, exceeds terminal height %d", got, h.Height)
		}
	})

	t.Run("renders on both session table and empty state for singular and plural", func(t *testing.T) {
		cases := []struct {
			name  string
			count int
			want  string
		}{
			{name: "singular", count: 1, want: "1 new setup recommendation · boss init check"},
			{name: "plural", count: 3, want: "3 new setup recommendations · boss init check"},
		}
		for _, tc := range cases {
			for screen, sessions := range map[string][]*pb.Session{
				"session table": {{Id: "sess-1", Title: "Active work"}},
				"empty state":   nil,
			} {
				t.Run(tc.name+"/"+screen, func(t *testing.T) {
					h := setupCheckHome(sessions, tc.count, 120, 40)
					line := h.setupCheckLine()
					if !strings.Contains(line, tc.want) {
						t.Fatalf("setupCheckLine() = %q, want substring %q", line, tc.want)
					}
					if content := h.View().Content; !strings.Contains(content, line) {
						t.Fatalf("View() does not contain setup check line:\n%s", content)
					}
				})
			}
		}

		for screen, sessions := range map[string][]*pb.Session{
			"session table": {{Id: "sess-1", Title: "Active work"}},
			"empty state":   nil,
		} {
			h := setupCheckHome(sessions, 0, 120, 40)
			if strings.Contains(h.View().Content, "boss init check") {
				t.Fatalf("%s with count 0 unexpectedly rendered setup check line", screen)
			}
		}

		h := setupCheckHome(nil, 2, 120, 40)
		line := h.setupCheckLine()
		h.Confirm = ui.NewConfirmPrompt("Log out?", func() tea.Msg { return nil })
		if strings.Contains(h.View().Content, line) {
			t.Fatal("setup check line rendered alongside an active confirm prompt on empty state")
		}
	})
}
