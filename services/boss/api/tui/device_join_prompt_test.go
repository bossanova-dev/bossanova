package tui

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"connectrpc.com/connect"
	"github.com/charmbracelet/x/ansi"
	"github.com/recurser/boss/api/tui/accounts"
	"github.com/recurser/boss/api/tui/chatpicker"
	"github.com/recurser/boss/api/tui/chattrash"
	"github.com/recurser/boss/api/tui/cron"
	"github.com/recurser/boss/api/tui/devicejoin"
	"github.com/recurser/boss/api/tui/repos"
	"github.com/recurser/boss/api/tui/reviewqueue"
	"github.com/recurser/boss/api/tui/settings"
	"github.com/recurser/boss/api/tui/trash"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type deviceJoinPromptFakeClient struct {
	routerClientFixture

	mu              sync.Mutex
	requests        []*pb.LocalDeviceJoinRequest
	roster          *pb.ListRosterDevicesResponse
	rosterErr       error
	reviewQueueRows []*pb.ReviewQueueRow
	listErr         error
	beginCode       string
	beginErr        error

	listCalls    int
	rosterCalls  int
	beginCalls   []string
	confirmCalls []string
	denyCalls    []string
}

var (
	_ devicejoin.Client        = (*deviceJoinPromptFakeClient)(nil)
	_ settings.RepoCloudClient = (*deviceJoinPromptFakeClient)(nil)
	_ settings.DevicesClient   = (*deviceJoinPromptFakeClient)(nil)
)

func (c *deviceJoinPromptFakeClient) ListRepoCloudControls(context.Context) ([]*pb.RepoCloudControl, error) {
	return nil, nil
}

func (c *deviceJoinPromptFakeClient) ListReviewQueueRepos(context.Context) ([]*pb.Repo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.reviewQueueRows) == 0 {
		return nil, nil
	}
	return []*pb.Repo{{Id: "repo-rq", DisplayName: "acme/app", OriginUrl: "https://github.com/acme/app.git"}}, nil
}

func (c *deviceJoinPromptFakeClient) ListReviewQueue(context.Context, *pb.Repo, pb.ReviewQueueSort) (*pb.ListReviewQueueResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return &pb.ListReviewQueueResponse{Rows: c.reviewQueueRows}, nil
}

func (c *deviceJoinPromptFakeClient) GetFactoryHealth(context.Context, string) (*pb.GetFactoryHealthResponse, error) {
	return nil, nil
}

func (c *deviceJoinPromptFakeClient) ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rosterCalls++
	if c.rosterErr != nil {
		return nil, c.rosterErr
	}
	if c.roster != nil {
		return c.roster, nil
	}
	return &pb.ListRosterDevicesResponse{
		OwnDeviceId: "own",
		Devices:     []*pb.RosterDevice{{DeviceId: "own", Label: "this-mac", IsActive: true}},
	}, nil
}

func (c *deviceJoinPromptFakeClient) ListDeviceJoinRequests(context.Context) (*pb.ListLocalDeviceJoinRequestsResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.listCalls++
	if c.listErr != nil {
		return nil, c.listErr
	}
	return &pb.ListLocalDeviceJoinRequestsResponse{JoinRequests: c.requests}, nil
}

func (c *deviceJoinPromptFakeClient) BeginDeviceJoinApproval(_ context.Context, req *pb.BeginDeviceJoinApprovalRequest) (*pb.BeginDeviceJoinApprovalResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.beginCalls = append(c.beginCalls, req.GetId())
	if c.beginErr != nil {
		return nil, c.beginErr
	}
	code := c.beginCode
	if code == "" {
		code = "482913"
	}
	return &pb.BeginDeviceJoinApprovalResponse{Code: code}, nil
}

func (c *deviceJoinPromptFakeClient) ConfirmDeviceJoinApproval(_ context.Context, req *pb.ConfirmDeviceJoinApprovalRequest) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.confirmCalls = append(c.confirmCalls, req.GetId())
	return nil
}

func (c *deviceJoinPromptFakeClient) DenyDeviceJoinRequest(_ context.Context, req *pb.DenyDeviceJoinRequestRequest) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.denyCalls = append(c.denyCalls, req.GetId())
	return nil
}

func (c *deviceJoinPromptFakeClient) listCallCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.listCalls
}

func makePromptJoinRequest(t *testing.T, id, label string, kind deviceroster.DeviceKind, expiresIn time.Duration) *pb.LocalDeviceJoinRequest {
	t.Helper()
	return makePromptJoinRequestFrom(t, id, label, kind, expiresIn, promptRequesterKey(id))
}

// promptRequesterKey gives each test device its own signing key.
func promptRequesterKey(device string) ed25519.PublicKey {
	sum := sha256.Sum256([]byte(device))
	return ed25519.PublicKey(sum[:])
}

func makePromptJoinRequestFrom(t *testing.T, id, label string, kind deviceroster.DeviceKind, expiresIn time.Duration, signingPub ed25519.PublicKey) *pb.LocalDeviceJoinRequest {
	t.Helper()
	payload, err := deviceroster.EncodeJoinPayload(deviceroster.JoinPayload{
		RequestID:  id,
		DeviceKind: kind,
		SigningPub: signingPub,
		Label:      label,
	})
	if err != nil {
		t.Fatalf("EncodeJoinPayload: %v", err)
	}
	return &pb.LocalDeviceJoinRequest{
		Id:                   id,
		State:                "pending",
		RequesterPayload:     payload,
		RequesterDeviceLabel: label,
		RequesterDisplayName: "Ada Lovelace (ada@example.com)",
		RequesterLocation: &pb.ApproximateLocation{
			City:          "Sydney",
			Region:        "NSW",
			CountryCode:   "AU",
			NetworkPrefix: "203.0.113.0/24",
		},
		ExpiresAt: timestamppb.New(time.Now().Add(expiresIn)),
	}
}

func pollDeviceJoinsOnce(t *testing.T, a App) (App, tea.Cmd) {
	t.Helper()
	model, cmd := a.Update(deviceJoinPollTickMsg{})
	a = model.(App)
	if cmd == nil {
		t.Fatal("deviceJoinPollTickMsg returned nil cmd")
	}
	msg := cmd()
	result, ok := msg.(deviceJoinPollResultMsg)
	if !ok {
		t.Fatalf("poll tick cmd produced %T, want deviceJoinPollResultMsg", msg)
	}
	model, nextCmd := a.Update(result)
	return model.(App), nextCmd
}

func TestDeviceJoinPrompt_DeviceRoster_AC296103(t *testing.T) {
	t.Run("opens from Home and returns to Home on Later and Esc", func(t *testing.T) {
		for _, closeName := range []string{"later", "esc"} {
			t.Run(closeName, func(t *testing.T) {
				req := makePromptJoinRequest(t, "join-1", "Safari on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
				client := &deviceJoinPromptFakeClient{requests: []*pb.LocalDeviceJoinRequest{req}}
				a := NewApp(client, nil)
				a.width = 100
				a.height = 30
				a.home.Sessions = []*pb.Session{{Id: "sess-1", Title: "Keep me"}}
				a.home.Loading = false

				a, openCmd := pollDeviceJoinsOnce(t, a)
				if a.activeView != ui.ViewDeviceJoinPrompt {
					t.Fatalf("activeView = %v, want ViewDeviceJoinPrompt", a.activeView)
				}
				if a.deviceJoin.RequestID() != "join-1" {
					t.Fatalf("deviceJoin.RequestID() = %q, want join-1", a.deviceJoin.RequestID())
				}
				if openCmd == nil {
					t.Fatal("opening pop-up returned nil cmd")
				}

				rendered := ansi.Strip(a.View().Content)
				for _, want := range []string{
					"Approve a new device",
					"Approve a new device?",
					"Ada Lovelace (ada@example.com)",
					"Safari on macOS (Browser)",
					"Near Sydney, NSW, AU (approximate, from the network address)",
					"203.0.113.0/24",
					"Show code",
				} {
					if !strings.Contains(rendered, want) {
						t.Fatalf("pop-up view missing %q:\n%s", want, rendered)
					}
				}
				if len(client.beginCalls) != 0 {
					t.Fatalf("opening pop-up called BeginDeviceJoinApproval before user action: %v", client.beginCalls)
				}

				key := tea.KeyPressMsg{Code: tea.KeyEnter}
				if closeName == "esc" {
					key = tea.KeyPressMsg{Code: tea.KeyEsc}
				}
				model, closeCmd := a.Update(key)
				a = model.(App)
				if closeCmd == nil {
					t.Fatalf("%s did not emit DeviceJoinClosedMsg cmd", closeName)
				}
				closedMsg, ok := closeCmd().(ui.DeviceJoinClosedMsg)
				if !ok {
					t.Fatalf("%s cmd produced %T, want ui.DeviceJoinClosedMsg", closeName, closeCmd())
				}
				model, resumeCmd := a.Update(closedMsg)
				a = model.(App)
				if a.activeView != ui.ViewHome {
					t.Fatalf("activeView after close = %v, want ViewHome", a.activeView)
				}
				if len(a.home.Sessions) != 1 || a.home.Sessions[0].Id != "sess-1" {
					t.Fatalf("Home state lost across pop-up: %+v", a.home.Sessions)
				}
				if resumeCmd == nil {
					t.Fatal("closing back to Home did not restart Home's tick chain")
				}
				if len(client.beginCalls) != 0 || len(client.confirmCalls) != 0 || len(client.denyCalls) != 0 {
					t.Fatalf("closing via %s called begin=%v confirm=%v deny=%v, want none", closeName, client.beginCalls, client.confirmCalls, client.denyCalls)
				}
			})
		}
	})

	t.Run("does not open during ViewAttach and opens after returning to Home", func(t *testing.T) {
		req := makePromptJoinRequest(t, "join-attach", "Chrome on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
		client := &deviceJoinPromptFakeClient{requests: []*pb.LocalDeviceJoinRequest{req}}
		a := NewApp(client, nil)
		a.activeView = ui.ViewAttach

		model, tickCmd := a.Update(deviceJoinPollTickMsg{})
		a = model.(App)
		if tickCmd == nil {
			t.Fatal("poll tick during ViewAttach did not re-arm timer")
		}
		if client.listCallCount() != 0 {
			t.Fatalf("listCalls during ViewAttach = %d, want 0", client.listCallCount())
		}
		if a.activeView != ui.ViewAttach {
			t.Fatalf("activeView = %v, want ViewAttach", a.activeView)
		}

		model, nextTick := a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		a = model.(App)
		if nextTick == nil || a.activeView != ui.ViewAttach {
			t.Fatalf("in-flight poll during ViewAttach: view=%v nextTick=%v", a.activeView, nextTick != nil)
		}
		if a.shownDeviceJoins["join-attach"] {
			t.Fatal("request marked shown while blocked by ViewAttach")
		}

		a.activeView = ui.ViewHome
		a, _ = pollDeviceJoinsOnce(t, a)
		if a.activeView != ui.ViewDeviceJoinPrompt || a.deviceJoin.RequestID() != "join-attach" {
			t.Fatalf("after leaving ViewAttach: view=%v req=%q, want ViewDeviceJoinPrompt/join-attach", a.activeView, a.deviceJoin.RequestID())
		}
	})

	t.Run("waits during text entry and other modals without marking shown", func(t *testing.T) {
		req := makePromptJoinRequest(t, "join-wait", "Firefox", deviceroster.DeviceKindBrowser, 5*time.Minute)
		client := &deviceJoinPromptFakeClient{requests: []*pb.LocalDeviceJoinRequest{req}}

		a := NewApp(client, nil)
		a.activeView = ui.ViewHome
		a.home.Filter.Activate()
		if !a.home.TextEntryActive() {
			t.Fatal("precondition: Home filter must report TextEntryActive")
		}
		model, nextTick := a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		a = model.(App)
		if a.activeView != ui.ViewHome || nextTick == nil {
			t.Fatalf("poll while Home filter active: view=%v nextTick=%v", a.activeView, nextTick != nil)
		}
		if a.shownDeviceJoins["join-wait"] {
			t.Fatal("request marked shown while blocked by text entry")
		}

		a.home.Filter.Reset()
		model, _ = a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		a = model.(App)
		if a.activeView != ui.ViewDeviceJoinPrompt {
			t.Fatalf("after leaving filter: view=%v, want ViewDeviceJoinPrompt", a.activeView)
		}

		b := NewApp(client, nil)
		b.activeView = ui.ViewBugReport
		model, nextTick = b.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		b = model.(App)
		if b.activeView != ui.ViewBugReport || nextTick == nil {
			t.Fatalf("poll while ViewBugReport active: view=%v nextTick=%v", b.activeView, nextTick != nil)
		}
		if b.shownDeviceJoins["join-wait"] {
			t.Fatal("request marked shown while blocked by ViewBugReport")
		}

		b.activeView = ui.ViewHome
		model, _ = b.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		b = model.(App)
		if b.activeView != ui.ViewDeviceJoinPrompt {
			t.Fatalf("after closing modal: view=%v, want ViewDeviceJoinPrompt", b.activeView)
		}

		s := NewApp(client, nil)
		s.activeView = ui.ViewSecurityAccess
		s.securityAccess = settings.NewSecurityModel(client, s.ctx)
		if !s.securityAccess.DevicesLoading() {
			t.Fatal("precondition: SecurityModel should start with DevicesLoading() == true")
		}
		model, _ = s.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		s = model.(App)
		if s.activeView != ui.ViewSecurityAccess || s.shownDeviceJoins["join-wait"] {
			t.Fatalf("poll while Security devices loading: view=%v shown=%v", s.activeView, s.shownDeviceJoins["join-wait"])
		}
		model, _ = s.Update(s.securityAccess.Init()())
		s = model.(App)
		model, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		s = model.(App)
		if !s.securityAccess.InSubScreen() {
			t.Fatal("precondition: SecurityModel should be in picker sub-screen")
		}
		model, _ = s.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		s = model.(App)
		if s.activeView != ui.ViewSecurityAccess || s.shownDeviceJoins["join-wait"] {
			t.Fatalf("poll while Security in sub-screen: view=%v shown=%v", s.activeView, s.shownDeviceJoins["join-wait"])
		}
		model, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		s = model.(App)
		model, _ = s.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		s = model.(App)
		if s.activeView != ui.ViewDeviceJoinPrompt {
			t.Fatalf("after returning to Security overview: view=%v, want ViewDeviceJoinPrompt", s.activeView)
		}
	})

	t.Run("shows each request at most once and oldest first one at a time", func(t *testing.T) {
		expired := makePromptJoinRequest(t, "join-expired", "Expired", deviceroster.DeviceKindBrowser, -time.Minute)
		approved := makePromptJoinRequest(t, "join-approved", "Approved", deviceroster.DeviceKindBrowser, 3*time.Minute)
		approved.State = "approved"
		newer := makePromptJoinRequest(t, "join-newer", "Newer", deviceroster.DeviceKindBrowser, 8*time.Minute)
		older := makePromptJoinRequest(t, "join-older", "Older", deviceroster.DeviceKindBrowser, 2*time.Minute)

		client := &deviceJoinPromptFakeClient{
			requests: []*pb.LocalDeviceJoinRequest{expired, approved, newer, older},
		}
		a := NewApp(client, nil)

		a, _ = pollDeviceJoinsOnce(t, a)
		if a.activeView != ui.ViewDeviceJoinPrompt || a.deviceJoin.RequestID() != "join-older" {
			t.Fatalf("first poll opened view=%v req=%q, want ViewDeviceJoinPrompt/join-older", a.activeView, a.deviceJoin.RequestID())
		}

		callsBefore := client.listCallCount()
		model, tickCmd := a.Update(deviceJoinPollTickMsg{})
		a = model.(App)
		if tickCmd == nil || client.listCallCount() != callsBefore || a.deviceJoin.RequestID() != "join-older" {
			t.Fatalf("tick while pop-up open: tickCmd=%v calls=%d/%d req=%q", tickCmd != nil, client.listCallCount(), callsBefore, a.deviceJoin.RequestID())
		}

		model, closeCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		a = model.(App)
		model, _ = a.Update(closeCmd())
		a = model.(App)
		if a.activeView != ui.ViewHome {
			t.Fatalf("after closing join-older: activeView=%v, want ViewHome", a.activeView)
		}

		a, _ = pollDeviceJoinsOnce(t, a)
		if a.activeView != ui.ViewDeviceJoinPrompt || a.deviceJoin.RequestID() != "join-newer" {
			t.Fatalf("second poll opened view=%v req=%q, want ViewDeviceJoinPrompt/join-newer", a.activeView, a.deviceJoin.RequestID())
		}

		model, closeCmd = a.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		a = model.(App)
		model, _ = a.Update(closeCmd())
		a = model.(App)

		a, _ = pollDeviceJoinsOnce(t, a)
		if a.activeView != ui.ViewHome {
			t.Fatalf("third poll opened view=%v req=%q, want ViewHome", a.activeView, a.deviceJoin.RequestID())
		}
	})

	t.Run("Unimplemented stops polling for the rest of the run", func(t *testing.T) {
		client := &deviceJoinPromptFakeClient{
			listErr: rpcerror.WrapError(connect.NewError(connect.CodeUnimplemented, errors.New("unimplemented"))),
		}
		a := NewApp(client, nil)

		a, nextCmd := pollDeviceJoinsOnce(t, a)
		if !a.deviceJoinPollStopped {
			t.Fatal("Unimplemented did not set deviceJoinPollStopped")
		}
		if nextCmd != nil {
			t.Fatal("Unimplemented still re-armed poll tick")
		}

		callsBefore := client.listCallCount()
		model, tickCmd := a.Update(deviceJoinPollTickMsg{})
		a = model.(App)
		if tickCmd != nil || client.listCallCount() != callsBefore {
			t.Fatalf("stopped poll still ran: tickCmd=%v calls=%d/%d", tickCmd != nil, client.listCallCount(), callsBefore)
		}
	})

	t.Run("client without devicejoin.Client starts no poll", func(t *testing.T) {
		a := NewApp(&stubClient{}, nil)
		if cmd := a.startDeviceJoinPoll(); cmd != nil {
			t.Fatal("startDeviceJoinPoll returned non-nil cmd for non-devicejoin client")
		}
		_, cmd := a.Update(deviceJoinPollTickMsg{})
		if cmd != nil {
			t.Fatal("deviceJoinPollTickMsg returned non-nil cmd for non-devicejoin client")
		}
	})

	t.Run("hosted-service Open in Security switches to ViewSecurityAccess with request selected", func(t *testing.T) {
		withTempConfigHome(t)
		browserReq := makePromptJoinRequest(t, "join-browser", "Safari on macOS", deviceroster.DeviceKindBrowser, 8*time.Minute)
		hostedReq := makePromptJoinRequest(t, "join-hosted", "Bossanova hosted MCP gateway", deviceroster.DeviceKindHostedService, 2*time.Minute)
		client := &deviceJoinPromptFakeClient{
			requests: []*pb.LocalDeviceJoinRequest{browserReq, hostedReq},
		}
		a := NewApp(client, nil)
		a.width = 120
		a.height = 35

		a, _ = pollDeviceJoinsOnce(t, a)
		if a.activeView != ui.ViewDeviceJoinPrompt || a.deviceJoin.RequestID() != "join-hosted" {
			t.Fatalf("activeView=%v req=%q, want ViewDeviceJoinPrompt/join-hosted", a.activeView, a.deviceJoin.RequestID())
		}

		model, _ := a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, _ = a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, switchCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		a = model.(App)
		if switchCmd == nil {
			t.Fatal("Open in Security did not emit SwitchViewMsg cmd")
		}
		switchMsg, ok := switchCmd().(ui.SwitchViewMsg)
		if !ok {
			t.Fatalf("Open in Security produced %T, want ui.SwitchViewMsg", switchCmd())
		}
		if switchMsg.View != ui.ViewSecurityAccess || switchMsg.JoinRequestID != "join-hosted" {
			t.Fatalf("SwitchViewMsg = %+v, want ViewSecurityAccess with JoinRequestID=join-hosted", switchMsg)
		}

		model, initCmd := a.Update(switchMsg)
		a = model.(App)
		if a.activeView != ui.ViewSecurityAccess {
			t.Fatalf("activeView = %v, want ViewSecurityAccess", a.activeView)
		}
		if initCmd == nil {
			t.Fatal("ViewSecurityAccess Init returned nil cmd")
		}
		model, _ = a.Update(initCmd())
		a = model.(App)

		rendered := ansi.Strip(a.securityAccess.View().Content)
		focusedHosted := false
		for _, line := range strings.Split(rendered, "\n") {
			if strings.Contains(line, "┃") && strings.Contains(line, "Bossanova hosted MCP gateway") {
				focusedHosted = true
				break
			}
		}
		if !focusedHosted {
			t.Fatalf("expected hosted-service join request row to be selected in Security:\n%s", rendered)
		}
	})
}

type deviceJoinPromptMCPTokens struct {
	token string
}

func (m deviceJoinPromptMCPTokens) LoadMCPToken() (string, error) { return m.token, nil }
func (m deviceJoinPromptMCPTokens) RotateMCPToken() (settings.MCPTokenRotation, error) {
	return settings.MCPTokenRotation{Token: m.token, Restarted: true}, nil
}

// A device that asks again keeps its signing key and watches only its newest
// request, so the pop-up skips the earlier one instead of raising a request
// nobody will compare a code with.
func TestDeviceJoinPrompt_DeviceRoster_AC304103(t *testing.T) {
	phone := promptRequesterKey("phone")
	abandoned := makePromptJoinRequestFrom(t, "join-abandoned", "Safari on iPhone", deviceroster.DeviceKindBrowser, 2*time.Minute, phone)
	retried := makePromptJoinRequestFrom(t, "join-retried", "Safari on iPhone", deviceroster.DeviceKindBrowser, 9*time.Minute, phone)
	laptop := makePromptJoinRequest(t, "join-laptop", "Firefox on Linux", deviceroster.DeviceKindBrowser, 5*time.Minute)

	client := &deviceJoinPromptFakeClient{
		requests: []*pb.LocalDeviceJoinRequest{abandoned, retried, laptop},
	}
	a := NewApp(client, nil)

	a, _ = pollDeviceJoinsOnce(t, a)
	if a.deviceJoin.RequestID() != "join-laptop" {
		t.Fatalf("first poll opened %q, want join-laptop (oldest live request)", a.deviceJoin.RequestID())
	}
	model, closeCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	a = model.(App)
	model, _ = a.Update(closeCmd())
	a = model.(App)

	a, _ = pollDeviceJoinsOnce(t, a)
	if a.activeView != ui.ViewDeviceJoinPrompt || a.deviceJoin.RequestID() != "join-retried" {
		t.Fatalf("second poll opened view=%v req=%q, want the phone's newer request join-retried", a.activeView, a.deviceJoin.RequestID())
	}
}

func TestDeviceJoinPrompt_ForwardsUnderlyingBackgroundMessages(t *testing.T) {
	t.Run("SecurityAccess finishes device load and keeps countdown ticks alive", func(t *testing.T) {
		withTempConfigHome(t)
		req := makePromptJoinRequest(t, "join-sec-bg", "Safari on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
		client := &deviceJoinPromptFakeClient{requests: []*pb.LocalDeviceJoinRequest{req}}
		a := NewApp(client, nil)
		a.width = 120
		a.height = 35
		a.activeView = ui.ViewSecurityAccess
		a.securityAccess = settings.NewSecurityModel(client, a.ctx)
		loadCmd := a.securityAccess.Init()
		if loadCmd == nil {
			t.Fatal("SecurityModel.Init() returned nil")
		}

		// Simulate the pop-up already open over ViewSecurityAccess when an
		// in-flight devicesLoadedMsg returns (defense-in-depth alongside the
		// DevicesLoading() gate in canOpenDeviceJoinPrompt).
		a.deviceJoin = devicejoin.NewModel(client, a.ctx, req, ui.ViewSecurityAccess)
		a.activeView = ui.ViewDeviceJoinPrompt

		// Deliver devicesLoadedMsg while the pop-up is active.
		model, tickCmd := a.Update(loadCmd())
		a = model.(App)
		if a.activeView != ui.ViewDeviceJoinPrompt {
			t.Fatalf("activeView changed to %v while delivering devicesLoadedMsg", a.activeView)
		}
		if tickCmd == nil {
			t.Fatal("devicesLoadedMsg while pop-up open did not schedule countdown tick")
		}

		// Close the pop-up and verify SecurityAccess finished loading.
		model, closeCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		a = model.(App)
		model, _ = a.Update(closeCmd())
		a = model.(App)
		if a.activeView != ui.ViewSecurityAccess {
			t.Fatalf("activeView after close = %v, want ViewSecurityAccess", a.activeView)
		}
		rendered := ansi.Strip(a.securityAccess.View().Content)
		if strings.Contains(rendered, "Loading devices") {
			t.Fatalf("SecurityAccess stuck in Loading devices after pop-up:\n%s", rendered)
		}
		if !strings.Contains(rendered, "Safari on macOS") {
			t.Fatalf("SecurityAccess missing loaded device row:\n%s", rendered)
		}
	})

	t.Run("CronList receives loaded jobs and tick while pop-up is open", func(t *testing.T) {
		req := makePromptJoinRequest(t, "join-cron-bg", "Safari on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
		client := &deviceJoinPromptFakeClient{requests: []*pb.LocalDeviceJoinRequest{req}}
		a := NewApp(client, nil)
		a.width = 120
		a.height = 35
		a.activeView = ui.ViewCron
		a.cronList = cron.NewListModel(client, a.ctx)

		model, _ := a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		a = model.(App)
		if a.activeView != ui.ViewDeviceJoinPrompt {
			t.Fatalf("activeView = %v, want ViewDeviceJoinPrompt", a.activeView)
		}

		model, _ = a.Update(cron.JobsLoadedMsg{
			Jobs: []*pb.CronJob{{Id: "job-1", Name: "Nightly build", Schedule: "0 0 * * *"}},
		})
		a = model.(App)
		model, tickNext := a.Update(cron.TickMsg{})
		a = model.(App)
		if tickNext == nil {
			t.Fatal("cron.TickMsg while pop-up open did not reschedule cron poll")
		}

		model, closeCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		a = model.(App)
		model, _ = a.Update(closeCmd())
		a = model.(App)
		rendered := ansi.Strip(a.cronList.View().Content)
		if !strings.Contains(rendered, "Nightly build") {
			t.Fatalf("CronList dropped JobsLoadedMsg while pop-up was open:\n%s", rendered)
		}
	})

	t.Run("GeneralSettings receives MCP token load while pop-up is open", func(t *testing.T) {
		withTempConfigHome(t)
		req := makePromptJoinRequest(t, "join-gen-bg", "Safari on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
		client := &deviceJoinPromptFakeClient{requests: []*pb.LocalDeviceJoinRequest{req}}
		a := NewApp(client, nil)
		a.width = 120
		a.height = 35
		a.activeView = ui.ViewGeneralSettings
		a.generalSettings = settings.NewGeneralSettingsModel(nil, a.ctx, deviceJoinPromptMCPTokens{token: "tok-secret-123"})
		loadCmd := a.generalSettings.Init()
		if loadCmd == nil {
			t.Fatal("GeneralSettingsModel.Init() returned nil")
		}

		model, _ := a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		a = model.(App)
		if a.activeView != ui.ViewDeviceJoinPrompt {
			t.Fatalf("activeView = %v, want ViewDeviceJoinPrompt", a.activeView)
		}

		model, _ = a.Update(loadCmd())
		a = model.(App)

		model, closeCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		a = model.(App)
		model, _ = a.Update(closeCmd())
		a = model.(App)
		if a.activeView != ui.ViewGeneralSettings {
			t.Fatalf("activeView = %v, want ViewGeneralSettings", a.activeView)
		}
		rendered := ansi.Strip(a.generalSettings.View().Content)
		if !strings.Contains(rendered, "configured") && !strings.Contains(rendered, "MCP") {
			t.Fatalf("GeneralSettings did not receive MCP token message:\n%s", rendered)
		}
	})

	t.Run("RepoList and ChatTrash finish loading while pop-up is open", func(t *testing.T) {
		req := makePromptJoinRequest(t, "join-list-bg", "Safari on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
		client := &deviceJoinPromptFakeClient{requests: []*pb.LocalDeviceJoinRequest{req}}

		a := NewApp(client, nil)
		a.width = 120
		a.height = 35
		a.activeView = ui.ViewRepoList
		a.repoList = repos.NewRepoListModel(client, a.ctx)
		model, _ := a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		a = model.(App)
		model, _ = a.Update(repos.RepoListLoadedMsg{
			Repos: []*pb.Repo{{Id: "repo-1", DisplayName: "acme/app", LocalPath: "/tmp/acme"}},
		})
		a = model.(App)
		rendered := ansi.Strip(a.repoList.View().Content)
		if strings.Contains(rendered, "Loading repositories") || !strings.Contains(rendered, "acme/app") {
			t.Fatalf("RepoList dropped RepoListLoadedMsg while pop-up was open:\n%s", rendered)
		}

		b := NewApp(client, nil)
		b.width = 120
		b.height = 35
		b.activeView = ui.ViewChatTrash
		b.chatTrash = chattrash.NewModel(client, b.ctx, "sess-1")
		model, _ = b.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		b = model.(App)
		model, _ = b.Update(chattrash.ListMsg{
			SessionID: "sess-1",
			Chats:     []*pb.AgentChat{{AgentSessionId: "chat-1", Title: "Deleted chat"}},
		})
		b = model.(App)
		rendered = ansi.Strip(b.chatTrash.View().Content)
		if !strings.Contains(rendered, "Deleted chat") {
			t.Fatalf("ChatTrash dropped ListMsg while pop-up was open:\n%s", rendered)
		}
	})

	t.Run("Home updates sessions without duplicating ticks and keys stay in pop-up", func(t *testing.T) {
		req := makePromptJoinRequest(t, "join-home-bg", "Safari on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
		client := &deviceJoinPromptFakeClient{requests: []*pb.LocalDeviceJoinRequest{req}}
		a := NewApp(client, nil)
		a.width = 120
		a.height = 35
		a.activeView = ui.ViewHome
		a.home.Loading = false

		model, _ := a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		a = model.(App)

		model, _ = a.Update(sessionListMsg{
			Sessions: []*pb.Session{{Id: "sess-bg", Title: "Updated behind pop-up"}},
		})
		a = model.(App)
		if len(a.home.Sessions) != 1 || a.home.Sessions[0].Id != "sess-bg" {
			t.Fatalf("Home dropped sessionListMsg behind pop-up: %+v", a.home.Sessions)
		}

		model, tickCmd := a.Update(tickMsg{})
		a = model.(App)
		if tickCmd != nil {
			t.Fatal("Home tickMsg while pop-up open should not schedule a duplicate tick chain")
		}

		// Pressing 'q' while the pop-up is open must not quit Home.
		model, quitCmd := a.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
		a = model.(App)
		if quitCmd != nil || a.activeView != ui.ViewDeviceJoinPrompt {
			t.Fatalf("key press leaked out of pop-up: view=%v cmd=%v", a.activeView, quitCmd != nil)
		}
	})
}

func TestDeviceJoinPrompt_WaitsForHomeModalsAndInFlightOperations(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*App)
		clear func(*App)
	}{
		{
			name:  "Home Upgrading",
			setup: func(a *App) { a.home.Upgrading = true },
			clear: func(a *App) { a.home.Upgrading = false },
		},
		{
			name:  "Home Restarting",
			setup: func(a *App) { a.home.Restarting = true },
			clear: func(a *App) { a.home.Restarting = false },
		},
		{
			name:  "Home RestartPrompt",
			setup: func(a *App) { a.home.RestartPrompt = true },
			clear: func(a *App) { a.home.RestartPrompt = false },
		},
		{
			name:  "Home Confirm active",
			setup: func(a *App) { a.home.Confirm = ui.NewConfirmPrompt("Sign out?", nil) },
			clear: func(a *App) { a.home.Confirm = ui.ConfirmPrompt{} },
		},
		{
			name: "Home AttentionAction confirm active",
			setup: func(a *App) {
				a.home.AttentionAction = ui.AttentionActionState{
					Confirm: ui.NewConfirmPrompt("Approve PR?", nil),
				}
			},
			clear: func(a *App) { a.home.AttentionAction = ui.AttentionActionState{} },
		},
		{
			name: "Home AttentionAction busy",
			setup: func(a *App) {
				a.home.AttentionAction = ui.AttentionActionState{
					Busy:      true,
					SessionID: "sess-1",
				}
			},
			clear: func(a *App) { a.home.AttentionAction = ui.AttentionActionState{} },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := makePromptJoinRequest(t, "join-home-modal", "Safari on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
			client := &deviceJoinPromptFakeClient{requests: []*pb.LocalDeviceJoinRequest{req}}
			a := NewApp(client, nil)
			a.activeView = ui.ViewHome
			tc.setup(&a)

			model, nextTick := a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
			a = model.(App)
			if a.activeView != ui.ViewHome || nextTick == nil {
				t.Fatalf("poll during %s: view=%v nextTick=%v, want ViewHome with nextTick", tc.name, a.activeView, nextTick != nil)
			}
			if a.shownDeviceJoins["join-home-modal"] {
				t.Fatalf("request marked shown while blocked by %s", tc.name)
			}

			tc.clear(&a)
			model, _ = a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
			a = model.(App)
			if a.activeView != ui.ViewDeviceJoinPrompt {
				t.Fatalf("after clearing %s: view=%v, want ViewDeviceJoinPrompt", tc.name, a.activeView)
			}
		})
	}
}

func TestDeviceJoinPrompt_GuardsBugReportWhileBusyAndForwardsAsyncMsgs(t *testing.T) {
	shortcuts := []tea.KeyPressMsg{
		{Code: 'g', Mod: tea.ModCtrl},
		{Code: 'b', Mod: tea.ModCtrl},
	}

	openPopUp := func(t *testing.T) App {
		t.Helper()
		req := makePromptJoinRequest(t, "join-busy-guard", "Safari on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
		client := &deviceJoinPromptFakeClient{requests: []*pb.LocalDeviceJoinRequest{req}}
		a := NewApp(client, nil)
		a.width = 120
		a.height = 35
		a, _ = pollDeviceJoinsOnce(t, a)
		if a.activeView != ui.ViewDeviceJoinPrompt {
			t.Fatalf("activeView = %v, want ViewDeviceJoinPrompt", a.activeView)
		}
		return a
	}

	t.Run("suppresses ctrl+g and ctrl+b while waiting for code", func(t *testing.T) {
		a := openPopUp(t)
		model, _ := a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, _ = a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, beginCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		a = model.(App)
		if beginCmd == nil || !a.deviceJoin.Busy() {
			t.Fatalf("expected busy Show code command: cmd=%v busy=%v", beginCmd != nil, a.deviceJoin.Busy())
		}

		for _, key := range shortcuts {
			model, _ = a.Update(key)
			a = model.(App)
			if a.activeView != ui.ViewDeviceJoinPrompt {
				t.Fatalf("%s during Begin switched activeView to %v, want ViewDeviceJoinPrompt", key.String(), a.activeView)
			}
		}

		model, _ = a.Update(beginCmd())
		a = model.(App)
		if !strings.Contains(ansi.Strip(a.View().Content), "482 913") {
			t.Fatalf("code did not arrive after guarded shortcut:\n%s", ansi.Strip(a.View().Content))
		}
	})

	t.Run("suppresses ctrl+g and ctrl+b while approving", func(t *testing.T) {
		a := openPopUp(t)
		model, _ := a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, _ = a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, beginCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		a = model.(App)
		model, _ = a.Update(beginCmd())
		a = model.(App)

		model, _ = a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, _ = a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, confirmCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		a = model.(App)
		if confirmCmd == nil || !a.deviceJoin.Busy() {
			t.Fatalf("expected busy Approve command: cmd=%v busy=%v", confirmCmd != nil, a.deviceJoin.Busy())
		}

		for _, key := range shortcuts {
			model, _ = a.Update(key)
			a = model.(App)
			if a.activeView != ui.ViewDeviceJoinPrompt {
				t.Fatalf("%s during Confirm switched activeView to %v, want ViewDeviceJoinPrompt", key.String(), a.activeView)
			}
		}

		model, _ = a.Update(confirmCmd())
		a = model.(App)
		if !strings.Contains(ansi.Strip(a.View().Content), "Approved.") {
			t.Fatalf("Approved. missing after guarded shortcut:\n%s", ansi.Strip(a.View().Content))
		}
	})

	t.Run("suppresses ctrl+g and ctrl+b while denying", func(t *testing.T) {
		a := openPopUp(t)
		model, _ := a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, denyCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		a = model.(App)
		if denyCmd == nil || !a.deviceJoin.Busy() {
			t.Fatalf("expected busy Deny command: cmd=%v busy=%v", denyCmd != nil, a.deviceJoin.Busy())
		}

		for _, key := range shortcuts {
			model, _ = a.Update(key)
			a = model.(App)
			if a.activeView != ui.ViewDeviceJoinPrompt {
				t.Fatalf("%s during Deny switched activeView to %v, want ViewDeviceJoinPrompt", key.String(), a.activeView)
			}
		}

		model, _ = a.Update(denyCmd())
		a = model.(App)
		if !strings.Contains(ansi.Strip(a.View().Content), "Denied.") {
			t.Fatalf("Denied. missing after guarded shortcut:\n%s", ansi.Strip(a.View().Content))
		}
	})

	t.Run("updateBugReport forwards devicejoin async messages while bug report is over pop-up", func(t *testing.T) {
		a := openPopUp(t)
		model, _ := a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, _ = a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, beginCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		a = model.(App)

		// Place ViewBugReport over ViewDeviceJoinPrompt and deliver the async
		// result to verify updateBugReport forwards it instead of dropping it.
		a.bugReport = NewBugReportModel(a.client, a.ctx, a.auth, ui.ViewDeviceJoinPrompt, nil, nil)
		a.activeView = ui.ViewBugReport

		model, _ = a.Update(beginCmd())
		a = model.(App)
		if a.activeView != ui.ViewBugReport {
			t.Fatalf("activeView = %v, want ViewBugReport", a.activeView)
		}
		if !strings.Contains(ansi.Strip(a.deviceJoin.View().Content), "482 913") {
			t.Fatalf("updateBugReport dropped devicejoin async msg:\n%s", ansi.Strip(a.deviceJoin.View().Content))
		}
	})
}

func TestDeviceJoinPrompt_RefreshesSecurityAccessOnReturn(t *testing.T) {
	t.Run("approve refreshes roster and clears Asking to join", func(t *testing.T) {
		withTempConfigHome(t)
		req := makePromptJoinRequest(t, "join-approve-sec", "Safari on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
		client := &deviceJoinPromptFakeClient{
			requests: []*pb.LocalDeviceJoinRequest{req},
			roster: &pb.ListRosterDevicesResponse{
				OwnDeviceId: "own",
				Devices:     []*pb.RosterDevice{{DeviceId: "own", Label: "this-mac", IsActive: true}},
			},
		}
		a := NewApp(client, nil)
		a.width = 120
		a.height = 35
		a.activeView = ui.ViewSecurityAccess
		a.securityAccess = settings.NewSecurityModel(client, a.ctx)
		model, _ := a.Update(a.securityAccess.Init()())
		a = model.(App)
		if !strings.Contains(ansi.Strip(a.securityAccess.View().Content), "Asking to join") {
			t.Fatalf("precondition: SecurityAccess should show Asking to join:\n%s", ansi.Strip(a.securityAccess.View().Content))
		}

		// Open pop-up over SecurityAccess, Show code, Approve, and close.
		model, _ = a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		a = model.(App)
		if a.activeView != ui.ViewDeviceJoinPrompt {
			t.Fatalf("activeView = %v, want ViewDeviceJoinPrompt", a.activeView)
		}
		model, _ = a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, _ = a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, beginCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		a = model.(App)
		model, _ = a.Update(beginCmd())
		a = model.(App)
		model, _ = a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, _ = a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, confirmCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		a = model.(App)
		model, _ = a.Update(confirmCmd())
		a = model.(App)

		// Daemon state after approval: device is in roster and join is completed.
		client.mu.Lock()
		client.requests = nil
		client.roster = &pb.ListRosterDevicesResponse{
			OwnDeviceId: "own",
			Devices: []*pb.RosterDevice{
				{DeviceId: "own", Label: "this-mac", IsActive: true},
				{DeviceId: "dev-safari", Kind: string(deviceroster.DeviceKindBrowser), Label: "Safari on macOS", IsActive: true},
			},
		}
		client.mu.Unlock()

		model, closeCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		a = model.(App)
		model, refreshCmd := a.Update(closeCmd())
		a = model.(App)
		if a.activeView != ui.ViewSecurityAccess {
			t.Fatalf("activeView = %v, want ViewSecurityAccess", a.activeView)
		}
		if refreshCmd == nil {
			t.Fatal("closing pop-up back to ViewSecurityAccess did not return a device refresh command")
		}
		model, _ = a.Update(refreshCmd())
		a = model.(App)

		rendered := ansi.Strip(a.securityAccess.View().Content)
		if strings.Contains(rendered, "Asking to join") {
			t.Fatalf("SecurityAccess still showed stale Asking to join after approval:\n%s", rendered)
		}
		if !strings.Contains(rendered, "Safari on macOS") || !strings.Contains(rendered, "Approved") {
			t.Fatalf("SecurityAccess missing newly approved device:\n%s", rendered)
		}
	})

	t.Run("deny refreshes and removes stale Asking to join row", func(t *testing.T) {
		withTempConfigHome(t)
		req := makePromptJoinRequest(t, "join-deny-sec", "Chrome on Linux", deviceroster.DeviceKindBrowser, 5*time.Minute)
		client := &deviceJoinPromptFakeClient{
			requests: []*pb.LocalDeviceJoinRequest{req},
		}
		a := NewApp(client, nil)
		a.width = 120
		a.height = 35
		a.activeView = ui.ViewSecurityAccess
		a.securityAccess = settings.NewSecurityModel(client, a.ctx)
		model, _ := a.Update(a.securityAccess.Init()())
		a = model.(App)

		model, _ = a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		a = model.(App)
		model, _ = a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		a = model.(App)
		model, denyCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		a = model.(App)
		model, _ = a.Update(denyCmd())
		a = model.(App)

		// Daemon state after denial: join request is denied.
		client.mu.Lock()
		req.State = "denied"
		client.mu.Unlock()

		model, closeCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		a = model.(App)
		model, refreshCmd := a.Update(closeCmd())
		a = model.(App)
		if refreshCmd == nil {
			t.Fatal("closing pop-up back to ViewSecurityAccess after deny did not return a refresh command")
		}
		model, _ = a.Update(refreshCmd())
		a = model.(App)

		rendered := ansi.Strip(a.securityAccess.View().Content)
		if strings.Contains(rendered, "Chrome on Linux") || strings.Contains(rendered, "Asking to join") {
			t.Fatalf("SecurityAccess still showed denied join request:\n%s", rendered)
		}
	})
}

func TestDeviceJoinPrompt_WaitsForNonHomeModalsAndInFlightOperations(t *testing.T) {
	cases := []struct {
		name  string
		view  ui.View
		setup func(*testing.T, *App, *deviceJoinPromptFakeClient)
		clear func(*testing.T, *App)
	}{
		{
			name: "ChatPicker archive confirm",
			view: ui.ViewChatPicker,
			setup: func(t *testing.T, a *App, c *deviceJoinPromptFakeClient) {
				a.chatPicker = chatpicker.NewModel(c, a.ctx, "sess-1", "", chatpicker.ExternalActions{})
				m, _ := a.chatPicker.Update(chatpicker.SessionMsg{Session: &pb.Session{Id: "sess-1", Title: "Demo"}})
				a.chatPicker = m.(chatpicker.Model)
				m, _ = a.chatPicker.Update(chatpicker.ChatsListedMsg{Chats: []*pb.AgentChat{{AgentSessionId: "c1", Title: "Chat 1"}}})
				a.chatPicker = m.(chatpicker.Model)
				m, _ = a.chatPicker.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
				a.chatPicker = m.(chatpicker.Model)
			},
			clear: func(t *testing.T, a *App) {
				m, _ := a.chatPicker.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
				a.chatPicker = m.(chatpicker.Model)
			},
		},
		{
			name: "ChatPicker archiving in flight",
			view: ui.ViewChatPicker,
			setup: func(t *testing.T, a *App, c *deviceJoinPromptFakeClient) {
				a.chatPicker = chatpicker.NewModel(c, a.ctx, "sess-1", "", chatpicker.ExternalActions{})
				a.chatPicker.SetArchiving(true)
			},
			clear: func(t *testing.T, a *App) {
				a.chatPicker.SetArchiving(false)
			},
		},
		{
			name: "ChatPicker attention action confirm",
			view: ui.ViewChatPicker,
			setup: func(t *testing.T, a *App, c *deviceJoinPromptFakeClient) {
				a.chatPicker = chatpicker.NewModel(c, a.ctx, "sess-1", "", chatpicker.ExternalActions{})
				a.chatPicker.SetAttentionAction(ui.AttentionActionState{Confirm: ui.NewConfirmPrompt("Merge PR?", nil)})
			},
			clear: func(t *testing.T, a *App) {
				a.chatPicker.SetAttentionAction(ui.AttentionActionState{})
			},
		},
		{
			name: "ReviewQueue accept blocker flow",
			view: ui.ViewReviewQueue,
			setup: func(t *testing.T, a *App, c *deviceJoinPromptFakeClient) {
				prNum := int32(12)
				c.reviewQueueRows = []*pb.ReviewQueueRow{{
					Session:         &pb.Session{Id: "sess-rq", PrNumber: &prNum},
					ConfidenceLevel: pb.ConfidenceLevel_CONFIDENCE_LEVEL_BLOCKED,
				}}
				a.reviewQueue = reviewqueue.NewModel(c, a.ctx, nil)
				a.reviewQueue.SetSize(120, 35)
				batch := a.reviewQueue.Init()().(tea.BatchMsg)
				a.reviewQueue, _ = a.reviewQueue.Update(batch[0]())
				a.reviewQueue, _ = a.reviewQueue.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
				if !a.reviewQueue.ModalOrBusy() {
					t.Fatal("precondition: ReviewQueue accept blocker flow should set ModalOrBusy")
				}
			},
			clear: func(t *testing.T, a *App) {
				a.reviewQueue, _ = a.reviewQueue.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
			},
		},
		{
			name: "Trash delete confirm",
			view: ui.ViewTrash,
			setup: func(t *testing.T, a *App, c *deviceJoinPromptFakeClient) {
				a.trash = trash.NewModel(c, a.ctx)
				a.trash.SetSize(120, 35)
				m, _ := a.trash.Update(trash.ListMsg{Sessions: []*pb.Session{{Id: "s-trash", Title: "Old"}}})
				a.trash = m.(trash.Model)
				m, _ = a.trash.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
				a.trash = m.(trash.Model)
			},
			clear: func(t *testing.T, a *App) {
				m, _ := a.trash.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
				a.trash = m.(trash.Model)
			},
		},
		{
			name: "Trash restore in flight",
			view: ui.ViewTrash,
			setup: func(t *testing.T, a *App, c *deviceJoinPromptFakeClient) {
				a.trash = trash.NewModel(c, a.ctx)
				a.trash.SetSize(120, 35)
				m, _ := a.trash.Update(trash.ListMsg{Sessions: []*pb.Session{{Id: "s-trash", Title: "Old"}}})
				a.trash = m.(trash.Model)
				m, _ = a.trash.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
				a.trash = m.(trash.Model)
				if !a.trash.ModalOrBusy() {
					t.Fatal("precondition: Trash restore should set ModalOrBusy")
				}
			},
			clear: func(t *testing.T, a *App) {
				m, _ := a.trash.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
				a.trash = m.(trash.Model)
			},
		},
		{
			name: "RepoList remove confirm",
			view: ui.ViewRepoList,
			setup: func(t *testing.T, a *App, c *deviceJoinPromptFakeClient) {
				a.repoList = repos.NewRepoListModel(c, a.ctx)
				a.repoList.SetSize(120, 35)
				m, _ := a.repoList.Update(repos.RepoListLoadedMsg{Repos: []*pb.Repo{{Id: "r1", DisplayName: "acme/app"}}})
				a.repoList = m.(repos.RepoListModel)
				m, _ = a.repoList.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
				a.repoList = m.(repos.RepoListModel)
			},
			clear: func(t *testing.T, a *App) {
				m, _ := a.repoList.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
				a.repoList = m.(repos.RepoListModel)
			},
		},
		{
			name: "RepoSettings trust confirm overlay",
			view: ui.ViewRepoSettings,
			setup: func(t *testing.T, a *App, c *deviceJoinPromptFakeClient) {
				a.repoSettings = repos.NewRepoSettingsModel(c, a.ctx, "r1")
				a.repoSettings.SetWidth(120)
				m, _ := a.repoSettings.Update(repos.RepoSettingsLoadedMsg{
					Repo: &pb.Repo{Id: "r1", DisplayName: "acme/app", IsTrusted: false},
				})
				a.repoSettings = m.(repos.RepoSettingsModel)
				// Move to IsTrusted row (Name, Setup, Serve, MergeStrategy, IsTrusted) and press space.
				for range 4 {
					m, _ = a.repoSettings.Update(tea.KeyPressMsg{Code: tea.KeyDown})
					a.repoSettings = m.(repos.RepoSettingsModel)
				}
				m, _ = a.repoSettings.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
				a.repoSettings = m.(repos.RepoSettingsModel)
				if !a.repoSettings.ModalOrBusy() {
					t.Fatal("precondition: RepoSettings trustConfirm should set ModalOrBusy")
				}
			},
			clear: func(t *testing.T, a *App) {
				m, _ := a.repoSettings.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
				a.repoSettings = m.(repos.RepoSettingsModel)
			},
		},
		{
			name: "ChatTrash restore in flight",
			view: ui.ViewChatTrash,
			setup: func(t *testing.T, a *App, c *deviceJoinPromptFakeClient) {
				a.chatTrash = chattrash.NewModel(c, a.ctx, "sess-1")
				a.chatTrash.SetSize(120, 35)
				m, _ := a.chatTrash.Update(chattrash.ListMsg{
					SessionID: "sess-1",
					Chats:     []*pb.AgentChat{{AgentSessionId: "c-del", Title: "Deleted"}},
				})
				a.chatTrash = m.(chattrash.Model)
				m, _ = a.chatTrash.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
				a.chatTrash = m.(chattrash.Model)
				if !a.chatTrash.ModalOrBusy() {
					t.Fatal("precondition: ChatTrash restore should set ModalOrBusy")
				}
			},
			clear: func(t *testing.T, a *App) {
				m, _ := a.chatTrash.Update(chattrash.ChatRestoredMsg{SessionID: "sess-1", AgentSessionID: "c-del", Err: errors.New("boom")})
				a.chatTrash = m.(chattrash.Model)
			},
		},
		{
			name: "Cron delete confirm",
			view: ui.ViewCron,
			setup: func(t *testing.T, a *App, c *deviceJoinPromptFakeClient) {
				a.cronList = cron.NewListModel(c, a.ctx)
				a.cronList.SetSize(120, 35)
				m, _ := a.cronList.Update(cron.JobsLoadedMsg{Jobs: []*pb.CronJob{{Id: "j1", Name: "Nightly", Schedule: "0 0 * * *"}}})
				a.cronList = m.(cron.ListModel)
				m, _ = a.cronList.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
				a.cronList = m.(cron.ListModel)
				if !a.cronList.ConfirmActive() {
					t.Fatal("precondition: Cron delete confirm should set ConfirmActive")
				}
			},
			clear: func(t *testing.T, a *App) {
				m, _ := a.cronList.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
				a.cronList = m.(cron.ListModel)
			},
		},
		{
			name: "AgentAccounts delete confirm",
			view: ui.ViewAgentAccounts,
			setup: func(t *testing.T, a *App, c *deviceJoinPromptFakeClient) {
				a.accountsList = accounts.NewAgentAccountsListModel(c, a.ctx)
				a.accountsList.SetSize(120, 35)
				m, _ := a.accountsList.Update(accounts.AgentAccountsLoadedMsg{
					Accounts: []*pb.AgentAccount{{Id: "acc-1", Label: "Work", Provider: "claude"}},
				})
				a.accountsList = m.(accounts.AgentAccountsListModel)
				m, _ = a.accountsList.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
				a.accountsList = m.(accounts.AgentAccountsListModel)
				if !a.accountsList.ConfirmActive() {
					t.Fatal("precondition: AgentAccounts delete confirm should set ConfirmActive")
				}
			},
			clear: func(t *testing.T, a *App) {
				m, _ := a.accountsList.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
				a.accountsList = m.(accounts.AgentAccountsListModel)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := makePromptJoinRequest(t, "join-view-modal", "Safari on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
			client := &deviceJoinPromptFakeClient{requests: []*pb.LocalDeviceJoinRequest{req}}
			a := NewApp(client, nil)
			a.width = 120
			a.height = 35
			a.activeView = tc.view
			tc.setup(t, &a, client)

			model, nextTick := a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
			a = model.(App)
			if a.activeView != tc.view || nextTick == nil {
				t.Fatalf("poll during %s: view=%v nextTick=%v, want %v with nextTick", tc.name, a.activeView, nextTick != nil, tc.view)
			}
			if a.shownDeviceJoins["join-view-modal"] {
				t.Fatalf("request marked shown while blocked by %s", tc.name)
			}

			tc.clear(t, &a)
			model, _ = a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
			a = model.(App)
			if a.activeView != ui.ViewDeviceJoinPrompt {
				t.Fatalf("after clearing %s: view=%v, want ViewDeviceJoinPrompt", tc.name, a.activeView)
			}
		})
	}
}

func TestDeviceJoinPrompt_AppliesBackgroundCompletionTransitionsOnClose(t *testing.T) {
	t.Run("archived ChatPicker transitions to Home on pop-up close", func(t *testing.T) {
		req := makePromptJoinRequest(t, "join-cp-archived", "Safari on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
		client := &deviceJoinPromptFakeClient{requests: []*pb.LocalDeviceJoinRequest{req}}
		a := NewApp(client, nil)
		a.width = 120
		a.height = 35
		a.activeView = ui.ViewChatPicker
		a.chatPicker = chatpicker.NewModel(client, a.ctx, "sess-1", "", chatpicker.ExternalActions{})
		m, _ := a.chatPicker.Update(chatpicker.SessionMsg{Session: &pb.Session{Id: "sess-1", Title: "Demo"}})
		a.chatPicker = m.(chatpicker.Model)

		// Open pop-up over idle ChatPicker.
		model, _ := a.Update(deviceJoinPollResultMsg{requests: []*pb.LocalDeviceJoinRequest{req}})
		a = model.(App)
		if a.activeView != ui.ViewDeviceJoinPrompt {
			t.Fatalf("activeView = %v, want ViewDeviceJoinPrompt", a.activeView)
		}

		// Session is archived externally while pop-up is open.
		model, _ = a.Update(chatpicker.RefreshMsg{
			Session: &pb.Session{Id: "sess-1", Title: "Demo", ArchivedAt: timestamppb.Now()},
		})
		a = model.(App)
		if a.activeView != ui.ViewDeviceJoinPrompt {
			t.Fatalf("background archive should not close active pop-up, got view=%v", a.activeView)
		}

		// Closing pop-up transitions straight to ViewHome instead of leaving user on archived ChatPicker.
		model, closeCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		a = model.(App)
		model, initCmd := a.Update(closeCmd())
		a = model.(App)
		if a.activeView != ui.ViewHome {
			t.Fatalf("activeView after close = %v, want ViewHome", a.activeView)
		}
		if initCmd == nil {
			t.Fatal("transition to ViewHome returned nil initCmd")
		}
	})

	t.Run("restored ChatTrash transitions to ChatPicker on pop-up close", func(t *testing.T) {
		req := makePromptJoinRequest(t, "join-ct-restored", "Safari on macOS", deviceroster.DeviceKindBrowser, 5*time.Minute)
		client := &deviceJoinPromptFakeClient{requests: []*pb.LocalDeviceJoinRequest{req}}
		a := NewApp(client, nil)
		a.width = 120
		a.height = 35
		a.chatTrash = chattrash.NewModel(client, a.ctx, "sess-1")
		a.deviceJoin = devicejoin.NewModel(client, a.ctx, req, ui.ViewChatTrash)
		a.activeView = ui.ViewDeviceJoinPrompt

		model, _ := a.Update(chattrash.ChatRestoredMsg{SessionID: "sess-1", AgentSessionID: "chat-restored"})
		a = model.(App)
		model, closeCmd := a.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		a = model.(App)
		model, initCmd := a.Update(closeCmd())
		a = model.(App)
		if a.activeView != ui.ViewChatPicker {
			t.Fatalf("activeView after close = %v, want ViewChatPicker", a.activeView)
		}
		if a.chatPicker.HighlightID() != "chat-restored" || initCmd == nil {
			t.Fatalf("highlight=%q initCmd=%v, want chat-restored and non-nil cmd", a.chatPicker.HighlightID(), initCmd != nil)
		}
	})
}
