package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"connectrpc.com/connect"
	"github.com/charmbracelet/x/ansi"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const approvalWaitMessage = "waiting for approval from another device, code 123456"

func waitingRoster(message string) *pb.ListRosterDevicesResponse {
	return &pb.ListRosterDevicesResponse{
		MembershipStatus: "not-member",
		ApprovalWait:     &pb.DeviceApprovalWait{State: "waiting", Code: "123456", Message: message},
	}
}

func sizedApprovalWaitApp(t *testing.T, client *deviceJoinPromptFakeClient, width, height int) App {
	t.Helper()
	a := NewApp(client, nil)
	sessions := make([]*pb.Session, 0, 30)
	for i := range 30 {
		id := fmt.Sprintf("zq%02d", i)
		sessions = append(sessions, &pb.Session{Id: id, Title: id})
	}
	a.home.Sessions = sessions
	a.home.Loading = false
	model, _ := a.Update(tea.WindowSizeMsg{Width: width, Height: height})
	sized := model.(App)
	sized.home.BuildTableRows()
	return sized
}

func TestApprovalWaitNoticeFollowsTheDaemon(t *testing.T) {
	const (
		width  = 80
		height = 24
	)
	client := &deviceJoinPromptFakeClient{}
	a := sizedApprovalWaitApp(t, client, width, height)
	before := countMarkerRows(a.View().Content)

	client.roster = waitingRoster("waiting for approval\x1b[2J from another device,\u202e code 123456")
	a, next := pollDeviceJoinsOnce(t, a)
	if next == nil {
		t.Fatal("poll stopped after a roster read")
	}
	frame := a.View().Content
	if !strings.Contains(ansi.Strip(frame), approvalWaitMessage) {
		t.Fatalf("notice missing the daemon's message:\n%s", ansi.Strip(frame))
	}
	if strings.Contains(frame, "\u202e") || strings.Contains(frame, "\x1b[2J") {
		t.Fatal("daemon text reached the terminal unsanitised")
	}
	if got := lipgloss.Height(frame); got > height {
		t.Fatalf("frame with notice = %d lines, want <= %d", got, height)
	}
	reserved := a.approvalNoticeHeight()
	if reserved <= 0 {
		t.Fatalf("visible notice reported height %d", reserved)
	}
	if during := countMarkerRows(frame); during != before-reserved {
		t.Fatalf("rows with notice = %d, want %d (before %d - notice %d)", during, before-reserved, before, reserved)
	}

	client.rosterErr = errors.New("daemon restarting")
	a, _ = pollDeviceJoinsOnce(t, a)
	if !strings.Contains(ansi.Strip(a.View().Content), approvalWaitMessage) {
		t.Fatal("a failed roster read cleared the notice")
	}

	client.rosterErr = nil
	client.roster = &pb.ListRosterDevicesResponse{MembershipStatus: "member"}
	a, _ = pollDeviceJoinsOnce(t, a)
	frame = a.View().Content
	if strings.Contains(ansi.Strip(frame), approvalWaitMessage) {
		t.Fatal("notice survived approval")
	}
	if after := countMarkerRows(frame); after != before {
		t.Fatalf("rows after approval = %d, want %d", after, before)
	}
}

func TestApprovalWaitUnimplementedStopsOnlyTheRosterRead(t *testing.T) {
	client := &deviceJoinPromptFakeClient{
		rosterErr: rpcerror.WrapError(connect.NewError(connect.CodeUnimplemented, errors.New("unimplemented"))),
	}
	a := NewApp(client, nil)
	a.width = 80
	a, next := pollDeviceJoinsOnce(t, a)
	if next == nil {
		t.Fatal("an old daemon's roster stopped the device-join poll")
	}
	a, _ = pollDeviceJoinsOnce(t, a)
	client.mu.Lock()
	rosterCalls, listCalls := client.rosterCalls, client.listCalls
	client.mu.Unlock()
	if rosterCalls != 1 || listCalls != 2 {
		t.Fatalf("roster reads = %d, join reads = %d; want 1 and 2", rosterCalls, listCalls)
	}
	if a.chromeHeight() != ui.BannerHeight {
		t.Fatalf("chrome = %d lines, want the bare banner", a.chromeHeight())
	}
}

func TestApprovalWaitNoticeStaysOffFullScreenViews(t *testing.T) {
	req := makePromptJoinRequest(t, "join-1", "Safari on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
	client := &deviceJoinPromptFakeClient{
		requests: []*pb.LocalDeviceJoinRequest{req},
		roster:   waitingRoster(approvalWaitMessage),
	}
	a := NewApp(client, nil)
	a.width = 100
	a.height = 30
	a, _ = pollDeviceJoinsOnce(t, a)
	if a.activeView != ui.ViewDeviceJoinPrompt {
		t.Fatalf("activeView = %v, want the device-join prompt", a.activeView)
	}
	if strings.Contains(ansi.Strip(a.View().Content), approvalWaitMessage) {
		t.Fatal("notice rendered over the device-join prompt")
	}

	model, closeCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	a = model.(App)
	model, _ = a.Update(closeCmd())
	a = model.(App)
	if a.activeView != ui.ViewHome || !strings.Contains(ansi.Strip(a.View().Content), approvalWaitMessage) {
		t.Fatalf("notice missing after the prompt closed (view %v)", a.activeView)
	}

	a.activeView = ui.ViewAttach
	if a.chromeHeight() != ui.BannerHeight {
		t.Fatalf("chrome during attach = %d lines, want the bare banner", a.chromeHeight())
	}
}
