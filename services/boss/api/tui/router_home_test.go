package tui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/chatpicker"
	"github.com/recurser/boss/api/tui/home"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpc"
	"github.com/recurser/bossalib/kit/config"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type fakeHomeCloudAccessClient struct {
	status           *pb.CloudAccessStatus
	statusErr        error
	checkoutURL      string
	checkoutErr      error
	portalURL        string
	portalErr        error
	refresh          *pb.CloudAccessStatus
	refreshErr       error
	returnURLs       []string
	cancelURLs       []string
	portalReturnURLs []string
	statusCalls      int
	checkouts        int
	portals          int
	refreshes        int
}

func TestDeferredArchive_RowRendersFromArchivePendingAndStopsWhenCleared(t *testing.T) {
	a := NewApp(nil, nil)
	a.home.Sessions = []*pb.Session{archivePendingSession("s1", true)}
	a.home.MarkArchiving("s1")
	a.home.BuildTableRows()

	model, _ := a.Update(chatpicker.ArchiveResultMsg{SessionID: "s1", Deferred: true})
	got := model.(App)
	if got.home.IsArchiving("s1") || got.home.ArchiveInFlight("s1") {
		t.Fatal("a deferred archive must drop the local archiving override")
	}
	if !strings.Contains(got.home.Table.Rows()[0][4], "archiving") {
		t.Fatalf("row status = %q, want archiving from archive_pending", got.home.Table.Rows()[0][4])
	}

	model, _ = got.Update(sessionListMsg{Sessions: []*pb.Session{archivePendingSession("s1", false)}})
	got = model.(App)
	if row := got.home.Table.Rows()[0][4]; strings.Contains(row, "archiving") {
		t.Fatalf("row status = %q after archive_pending cleared, want the normal status", row)
	}
	if !strings.Contains(got.home.Table.Rows()[0][4], "working") {
		t.Fatalf("row status = %q, want working", got.home.Table.Rows()[0][4])
	}
}

func TestHomeHiddenEndpointRowsFromSnapshot(t *testing.T) {
	previous := NewHomeModel(nil, context.Background(), nil)
	previous.Settings.DisplayOpenPorts = true
	previous.Sessions = []*pb.Session{endpointSession("first", 3000, 5173), endpointSession("second", 8080)}
	app := App{ctx: context.Background(), home: previous, userSettings: config.Settings{DisplayOpenPorts: false}}
	h := app.newHomeModel()
	h.Loading = false
	h.RepoCount = 1
	h.BuildTableRows()
	if got := len(h.Table.Rows()); got != 2 {
		t.Fatalf("rows = %d, want one per session", got)
	}
	for i, sess := range h.Sessions {
		if got := h.SubRowCount(sess); got != 0 {
			t.Fatalf("subrows = %d, want 0", got)
		}
		if got := h.TableCursorForSessionIndex(i); got != i {
			t.Fatalf("session %d maps to row %d", i, got)
		}
	}
	if strings.Contains(h.View().Content, ":3000") {
		t.Fatal("stale endpoint snapshot rendered while hidden")
	}
}

func TestHomeRebuildRetainsCredentialDeviceWarning(t *testing.T) {
	previous := NewHomeModel(nil, context.Background(), nil)
	previous.CredentialDeviceReadiness = &pb.CredentialDeviceReadiness{State: "enrollment_expired"}
	app := App{ctx: context.Background(), home: previous}
	rebuilt := app.newHomeModel()
	if got := rebuilt.CredentialDeviceLine(); !strings.Contains(got, "enrollment expired") {
		t.Fatalf("rebuilt Home lost credential warning: %q", got)
	}
}

type setupCheckRouterClient struct {
	*stubClient
	checks         []*pb.SetupCheck
	listSetupCalls atomic.Int32
}

func (c *setupCheckRouterClient) ListSessionsWithReadFailures(context.Context, *pb.ListSessionsRequest, rpc.SessionReadOptions) ([]*pb.Session, []*pb.OrganizationSessionReadFailure, error) {
	return nil, nil, nil
}

func (c *setupCheckRouterClient) GetAgentCredentialDeviceStatus(context.Context) (*pb.GetAgentCredentialDeviceStatusResponse, error) {
	return &pb.GetAgentCredentialDeviceStatusResponse{}, nil
}

func (c *setupCheckRouterClient) GetEncryptionStatus(context.Context) (*pb.GetEncryptionStatusResponse, error) {
	return &pb.GetEncryptionStatusResponse{}, nil
}

func (c *setupCheckRouterClient) ListSetupChecks(context.Context, *pb.ListSetupChecksRequest) (*pb.ListSetupChecksResponse, error) {
	c.listSetupCalls.Add(1)
	return &pb.ListSetupChecksResponse{Checks: c.checks}, nil
}

func TestAppRoutesSetupCheckCountToHomeWhileBugReportIsOpen(t *testing.T) {
	client := &setupCheckRouterClient{
		stubClient: &stubClient{repos: []*pb.Repo{{Id: "repo-1"}}},
		checks: []*pb.SetupCheck{
			{Id: "gh-auth", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_MACHINE, IsNew: true},
			{Id: "repo-hooks", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_REPO, IsNew: true},
			{Id: "repo-ci", Area: pb.SetupCheckArea_SETUP_CHECK_AREA_CI, IsNew: true},
		},
	}
	a := NewApp(client, nil)
	a.home.Loading = false
	a.home.RepoCount = 1
	a.home.Width = 120
	a.home.Height = 40
	clock := a.home.StartedAt
	a.home.Now = func() time.Time { return clock }

	// Open the bug-report modal while Home's initial setup-check fetch is in flight.
	model, _ := a.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	a = model.(App)
	if a.activeView != ui.ViewBugReport {
		t.Fatalf("activeView = %v, want ViewBugReport", a.activeView)
	}

	// Deliver the setup-check count result while the modal is open.
	model, _ = a.Update(setupCheckCountMsg{HomeGeneration: a.home.Generation, Count: 2})
	a = model.(App)
	if a.activeView != ui.ViewBugReport {
		t.Fatalf("activeView = %v, want ViewBugReport", a.activeView)
	}

	// Close the modal and confirm the retained Home shows the delivered count.
	model, _ = a.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	a = model.(App)
	if a.activeView != ui.ViewHome {
		t.Fatalf("activeView = %v, want ViewHome", a.activeView)
	}
	if !strings.Contains(a.home.View().Content, "2 new setup recommendations · boss init check") {
		t.Fatalf("Home view missing setup-check count delivered while modal was open:\n%s", a.home.View().Content)
	}

	// Advance past the 15-minute refresh interval and tick Home; because the
	// in-flight flag cleared while the modal was open, polling must continue.
	clock = a.home.StartedAt.Add(15 * time.Minute)
	model, cmd := a.Update(tickMsg{})
	a = model.(App)
	if cmd == nil {
		t.Fatal("tickMsg returned nil cmd")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatalf("tickMsg cmd returned %T, want tea.BatchMsg", cmd())
	}

	var refreshed *setupCheckCountMsg
	for _, sub := range batch[1:] {
		if sub == nil {
			continue
		}
		if msg, ok := sub().(setupCheckCountMsg); ok {
			refreshed = &msg
		}
	}
	if refreshed == nil {
		t.Fatal("15m tick after closing bug-report modal did not trigger a new setup-check fetch")
	}
	if client.listSetupCalls.Load() != 1 {
		t.Fatalf("ListSetupChecks calls = %d, want 1", client.listSetupCalls.Load())
	}

	model, _ = a.Update(*refreshed)
	a = model.(App)
	if !strings.Contains(a.home.View().Content, "3 new setup recommendations · boss init check") {
		t.Fatalf("Home view did not update after subsequent setup-check poll:\n%s", a.home.View().Content)
	}
}

func captureSignOffBatchTicks(t *testing.T) *[]signOffBatchTickMsg {
	t.Helper()
	var ticks []signOffBatchTickMsg
	prev := home.SignOffBatchTick
	home.SignOffBatchTick = func(_ time.Duration, fn func(time.Time) tea.Msg) tea.Cmd {
		msg := fn(time.Time{}).(signOffBatchTickMsg)
		ticks = append(ticks, msg)
		return func() tea.Msg { return msg }
	}
	t.Cleanup(func() { home.SignOffBatchTick = prev })
	return &ticks
}

func captureHomeNotifications(t *testing.T) *[]notifyRequest {
	t.Helper()
	var got []notifyRequest
	prev := home.RunNotify
	home.RunNotify = func(req notifyRequest) error {
		got = append(got, req)
		return nil
	}
	t.Cleanup(func() { home.RunNotify = prev })
	return &got
}

func routerSignOffSession(id string, pr int32, kind pb.AttentionKind, sentence string) *pb.Session {
	p := pr
	att := &pb.SessionAttention{Kind: kind, Sentence: sentence}
	if kind == pb.AttentionKind_ATTENTION_KIND_REVIEW {
		att.ParkCodes = []string{"human-review:ui"}
	}
	return &pb.Session{
		Id:        id,
		Title:     "PR " + id,
		PrNumber:  &p,
		Attention: att,
	}
}

func TestAppRoutesSignOffBatchTickWhileAnotherViewIsActive(t *testing.T) {
	ticks := captureSignOffBatchTicks(t)
	notified := captureHomeNotifications(t)

	a := NewApp(&stubClient{repos: []*pb.Repo{{Id: "repo-1"}}}, nil)
	s1Work := routerSignOffSession("s1", 4479, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, "")
	s2Work := routerSignOffSession("s2", 4482, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, "")
	s1Rev := routerSignOffSession("s1", 4479, pb.AttentionKind_ATTENTION_KIND_REVIEW, "Watch evidence")
	s2Rev := routerSignOffSession("s2", 4482, pb.AttentionKind_ATTENTION_KIND_REVIEW, "Check UI")

	model, _ := a.Update(sessionListMsg{HomeGeneration: a.home.Generation, Sessions: []*pb.Session{s1Work, s2Work}})
	a = model.(App)
	model, _ = a.Update(sessionListMsg{HomeGeneration: a.home.Generation, Sessions: []*pb.Session{s1Rev, s2Work}})
	a = model.(App)
	if len(*ticks) != 1 {
		t.Fatalf("armed ticks = %d, want 1", len(*ticks))
	}

	// Open the bug-report modal, blur the terminal, and fire the sign-off batch
	// tick while off Home. Refocusing in ViewBugReport and closing it must keep
	// a.home.Focused true and leave no stale PendingAttentionSessionID.
	model, _ = a.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	a = model.(App)
	if a.activeView != ui.ViewBugReport {
		t.Fatalf("activeView = %v, want ViewBugReport", a.activeView)
	}
	model, _ = a.Update(tea.BlurMsg{})
	a = model.(App)
	model, cmd := a.Update((*ticks)[0])
	a = model.(App)
	if a.activeView != ui.ViewBugReport {
		t.Fatalf("activeView = %v after tick, want ViewBugReport", a.activeView)
	}
	if cmd == nil {
		t.Fatal("signOffBatchTickMsg while in ViewBugReport returned nil cmd")
	}
	cmd()
	if len(*notified) != 1 || (*notified)[0].Body != "#4479 needs you · Watch evidence" {
		t.Fatalf("notifications = %#v, want #4479", *notified)
	}
	model, _ = a.Update(tea.FocusMsg{})
	a = model.(App)

	// Closing ViewBugReport restores Home without rebuilding it; Home must
	// remain focused, have no stale focus jump, and still arm a fresh tick.
	model, _ = a.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	a = model.(App)
	if a.activeView != ui.ViewHome {
		t.Fatalf("activeView = %v, want ViewHome", a.activeView)
	}
	if !a.home.Focused {
		t.Fatal("a.home.Focused = false after closing ViewBugReport, want true")
	}
	if a.home.PendingAttentionSessionID != "" {
		t.Fatalf("PendingAttentionSessionID = %q after off-Home tick, want empty", a.home.PendingAttentionSessionID)
	}
	model, _ = a.Update(sessionListMsg{HomeGeneration: a.home.Generation, Sessions: []*pb.Session{s1Rev, s2Rev}})
	a = model.(App)
	if len(*ticks) != 2 {
		t.Fatalf("armed ticks after returning from ViewBugReport = %d, want 2", len(*ticks))
	}

	// Blur while on another view (ViewChatPicker) and fire the second tick; the
	// notification must deliver without recording a stale PendingAttentionSessionID
	// that would hijack a later unrelated Home blur/refocus.
	a.activeView = ui.ViewChatPicker
	model, _ = a.Update(tea.BlurMsg{})
	a = model.(App)
	model, cmd = a.Update((*ticks)[1])
	a = model.(App)
	if cmd == nil {
		t.Fatal("signOffBatchTickMsg while in ViewChatPicker returned nil cmd")
	}
	cmd()
	if len(*notified) != 2 || (*notified)[1].Body != "#4482 needs you · Check UI" {
		t.Fatalf("notifications = %#v, want #4482 second", *notified)
	}
	if a.home.PendingAttentionSessionID != "" {
		t.Fatalf("PendingAttentionSessionID = %q after ViewChatPicker tick, want empty", a.home.PendingAttentionSessionID)
	}
	model, _ = a.Update(tea.FocusMsg{})
	a = model.(App)
	a.switchToHome()
	model, _ = a.Update(tea.BlurMsg{})
	a = model.(App)
	model, _ = a.Update(tea.FocusMsg{})
	a = model.(App)
	if a.activeView != ui.ViewHome {
		t.Fatalf("activeView = %v after unrelated Home blur/focus, want ViewHome", a.activeView)
	}
}

func TestHomeRebuildRetainsPendingSignOffBatch(t *testing.T) {
	ticks := captureSignOffBatchTicks(t)
	notified := captureHomeNotifications(t)

	a := NewApp(&stubClient{repos: []*pb.Repo{{Id: "repo-1"}}}, nil)
	s1Work := routerSignOffSession("s1", 4479, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, "")
	s2Work := routerSignOffSession("s2", 4482, pb.AttentionKind_ATTENTION_KIND_IN_PROGRESS, "")
	s1Rev := routerSignOffSession("s1", 4479, pb.AttentionKind_ATTENTION_KIND_REVIEW, "Watch evidence")
	s2Rev := routerSignOffSession("s2", 4482, pb.AttentionKind_ATTENTION_KIND_REVIEW, "Check UI")

	model, _ := a.Update(sessionListMsg{HomeGeneration: a.home.Generation, Sessions: []*pb.Session{s1Work, s2Work}})
	a = model.(App)
	model, _ = a.Update(sessionListMsg{HomeGeneration: a.home.Generation, Sessions: []*pb.Session{s1Rev, s2Work}})
	a = model.(App)
	if len(*ticks) != 1 {
		t.Fatalf("armed ticks = %d, want 1", len(*ticks))
	}

	// Navigating away and returning rebuilds a.home via newHomeModel; the queued
	// sign-off and its armed tick sequence must survive the rebuild.
	a.activeView = ui.ViewChatPicker
	a.switchToHome()
	if len(a.home.PendingSignOffs) != 1 {
		t.Fatalf("PendingSignOffs after rebuild = %d, want 1", len(a.home.PendingSignOffs))
	}

	// A second sign-off on the rebuilt Home joins the same armed batch.
	model, _ = a.Update(sessionListMsg{HomeGeneration: a.home.Generation, Sessions: []*pb.Session{s1Rev, s2Rev}})
	a = model.(App)
	if len(*ticks) != 1 {
		t.Fatalf("armed ticks after second sign-off = %d, want 1", len(*ticks))
	}

	// The original tick fires on the rebuilt Home and delivers both PRs.
	model, cmd := a.Update((*ticks)[0])
	a = model.(App)
	if cmd == nil {
		t.Fatal("original signOffBatchTickMsg dropped after Home rebuild")
	}
	cmd()
	if len(*notified) != 1 || (*notified)[0].Body != "2 PRs wait for your sign-off: #4479, #4482" {
		t.Fatalf("notifications = %#v, want batched #4479 and #4482", *notified)
	}
}
