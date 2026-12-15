package devicejoin

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeDeviceJoinClient struct {
	mu sync.Mutex

	code       string
	beginErr   error
	confirmErr error
	denyErr    error

	began        []*pb.BeginDeviceJoinApprovalRequest
	confirmed    []*pb.ConfirmDeviceJoinApprovalRequest
	denied       []*pb.DenyDeviceJoinRequestRequest
	lastBeginCtx context.Context
}

func (f *fakeDeviceJoinClient) ListDeviceJoinRequests(context.Context) (*pb.ListLocalDeviceJoinRequestsResponse, error) {
	return &pb.ListLocalDeviceJoinRequestsResponse{}, nil
}

func (f *fakeDeviceJoinClient) BeginDeviceJoinApproval(ctx context.Context, req *pb.BeginDeviceJoinApprovalRequest) (*pb.BeginDeviceJoinApprovalResponse, error) {
	f.mu.Lock()
	f.began = append(f.began, req)
	f.lastBeginCtx = ctx
	code, err := f.code, f.beginErr
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return &pb.BeginDeviceJoinApprovalResponse{Code: code}, nil
}

func (f *fakeDeviceJoinClient) ConfirmDeviceJoinApproval(_ context.Context, req *pb.ConfirmDeviceJoinApprovalRequest) error {
	f.mu.Lock()
	f.confirmed = append(f.confirmed, req)
	err := f.confirmErr
	f.mu.Unlock()
	return err
}

func (f *fakeDeviceJoinClient) DenyDeviceJoinRequest(_ context.Context, req *pb.DenyDeviceJoinRequestRequest) error {
	f.mu.Lock()
	f.denied = append(f.denied, req)
	err := f.denyErr
	f.mu.Unlock()
	return err
}

func testJoinPayload(t *testing.T, kind deviceroster.DeviceKind, label string) string {
	t.Helper()
	pub := make(ed25519.PublicKey, ed25519.PublicKeySize)
	for i := range pub {
		pub[i] = byte(i + 1)
	}
	encoded, err := deviceroster.EncodeJoinPayload(deviceroster.JoinPayload{
		RequestID:  "req-test",
		DeviceKind: kind,
		SigningPub: pub,
		Label:      label,
	})
	if err != nil {
		t.Fatalf("EncodeJoinPayload: %v", err)
	}
	return encoded
}

func testJoinRequest(t *testing.T, kind deviceroster.DeviceKind, label string) *pb.LocalDeviceJoinRequest {
	t.Helper()
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	return &pb.LocalDeviceJoinRequest{
		Id:                   "join-123",
		RequesterPayload:     testJoinPayload(t, kind, label),
		State:                "pending",
		ExpiresAt:            timestamppb.New(now.Add(4*time.Minute + 30*time.Second)),
		RequesterDisplayName: "Alice Smith",
		RequesterDeviceLabel: label,
		RequesterLocation: &pb.ApproximateLocation{
			City:          "Melbourne",
			Region:        "Victoria",
			CountryCode:   "AU",
			NetworkPrefix: "203.0.113.0/24",
		},
	}
}

func updateModel(t *testing.T, m Model, msg tea.Msg) (Model, tea.Cmd) {
	t.Helper()
	return m.Update(msg)
}

func pressKey(t *testing.T, m Model, key tea.KeyPressMsg) (Model, tea.Cmd) {
	t.Helper()
	return updateModel(t, m, key)
}

func startShowCode(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	m, _ = pressKey(t, m, keyLeft)
	m, _ = pressKey(t, m, keyLeft)
	m, cmd := pressKey(t, m, keyEnter)
	if cmd == nil {
		t.Fatal("Show code returned nil cmd, want begin command")
	}
	return m, cmd
}

func runShowCode(t *testing.T, m Model) (Model, tea.Cmd) {
	t.Helper()
	m, cmd := startShowCode(t, m)
	return updateModel(t, m, cmd())
}

func plainView(m Model) string {
	return ansi.Strip(m.View().Content)
}

var (
	keyEnter    = tea.KeyPressMsg{Code: tea.KeyEnter}
	keyEsc      = tea.KeyPressMsg{Code: tea.KeyEscape}
	keyLeft     = tea.KeyPressMsg{Code: tea.KeyLeft}
	keyRight    = tea.KeyPressMsg{Code: tea.KeyRight}
	keyUp       = tea.KeyPressMsg{Code: tea.KeyUp}
	keyDown     = tea.KeyPressMsg{Code: tea.KeyDown}
	keyTab      = tea.KeyPressMsg{Code: tea.KeyTab}
	keyShiftTab = tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	keyH        = tea.KeyPressMsg{Code: 'h', Text: "h"}
	keyL        = tea.KeyPressMsg{Code: 'l', Text: "l"}
	keyK        = tea.KeyPressMsg{Code: 'k', Text: "k"}
	keyJ        = tea.KeyPressMsg{Code: 'j', Text: "j"}
)

func TestDeviceJoinRender_DeviceRoster_AC296101(t *testing.T) {
	fixedNow := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	t.Run("zero-value model renders safely", func(t *testing.T) {
		var zero Model
		view := plainView(zero)
		if view == "" {
			t.Fatal("zero-value View() returned empty content")
		}
		if strings.Contains(view, "Unknown view") {
			t.Fatalf("zero-value View() rendered Unknown view: %q", view)
		}
		if zero.TextEntryActive() {
			t.Fatal("TextEntryActive() = true, want false")
		}
		if zero.Init() != nil {
			t.Fatal("zero-value Init() != nil")
		}
		closed, cmd := pressKey(t, zero, keyEsc)
		if !closed.Done() || cmd == nil {
			t.Fatalf("esc on zero-value model: done=%v cmd=%v", closed.Done(), cmd != nil)
		}
	})

	t.Run("normal request prompts before Begin, then waits and shows code", func(t *testing.T) {
		client := &fakeDeviceJoinClient{code: "482913"}
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari on macOS")
		m := NewModel(client, context.Background(), req, ui.ViewHome)
		m.now = func() time.Time { return fixedNow }
		m.SetWidth(120)

		_ = m.Init()
		if len(client.began) != 0 {
			t.Fatalf("Init() called BeginDeviceJoinApproval before user opted in: %v", client.began)
		}

		promptView := plainView(m)
		for _, want := range []string{
			"Approve a new device?",
			"Alice Smith",
			"Safari on macOS (Browser)",
			"Near Melbourne, Victoria, AU (approximate, from the network address) · 203.0.113.0/24",
			"4:30",
			"Show code",
			"Deny",
			"Later",
		} {
			if !strings.Contains(promptView, want) {
				t.Errorf("prompt view missing %q:\n%s", want, promptView)
			}
		}
		if strings.Contains(promptView, "Getting the code…") {
			t.Errorf("prompt view should not show Getting the code… before Show code:\n%s", promptView)
		}
		if strings.Contains(promptView, "...") { // ellipsis: literal-dots ok
			t.Errorf("prompt view used ASCII three-dot ellipsis instead of U+2026:\n%s", promptView)
		}
		if strings.Contains(promptView, "organization owner") {
			t.Errorf("own device view unexpectedly showed owner note:\n%s", promptView)
		}
		if strings.Contains(promptView, "[a]") || strings.Contains(promptView, "[d]") {
			t.Errorf("view unexpectedly contained inline button shortcut hints:\n%s", promptView)
		}

		m, beginCmd := startShowCode(t, m)
		waitingView := plainView(m)
		for _, want := range []string{
			"Getting the code…",
			"Approve",
			"Deny",
			"Later",
		} {
			if !strings.Contains(waitingView, want) {
				t.Errorf("waiting view missing %q:\n%s", want, waitingView)
			}
		}

		m, _ = updateModel(t, m, beginCmd())
		readyView := plainView(m)
		for _, want := range []string{
			"482 913",
			"Check that Safari on macOS shows the same code.",
			"Approve",
			"Deny",
			"Later",
		} {
			if !strings.Contains(readyView, want) {
				t.Errorf("ready view missing %q:\n%s", want, readyView)
			}
		}
		if strings.Contains(readyView, "Getting the code…") {
			t.Errorf("ready view still showed waiting text:\n%s", readyView)
		}
	})

	t.Run("location unknown fallback and blank requester fallbacks", func(t *testing.T) {
		client := &fakeDeviceJoinClient{code: "123456"}
		req := &pb.LocalDeviceJoinRequest{
			Id:               "join-unknown-loc",
			RequesterPayload: testJoinPayload(t, deviceroster.DeviceKindDaemon, "Work Laptop"),
			State:            "pending",
		}
		m := NewModel(client, context.Background(), req, ui.ViewHome)
		m.now = func() time.Time { return fixedNow }
		view := plainView(m)
		for _, want := range []string{
			"You",
			"Work Laptop (Computer)",
			"Location unknown",
		} {
			if !strings.Contains(view, want) {
				t.Errorf("view missing %q:\n%s", want, view)
			}
		}
	})

	t.Run("other user shows owner approval note", func(t *testing.T) {
		client := &fakeDeviceJoinClient{code: "654321"}
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Chrome on Linux")
		req.IsOtherUser = true
		m := NewModel(client, context.Background(), req, ui.ViewHome)
		m.now = func() time.Time { return fixedNow }
		view := plainView(m)
		if !strings.Contains(view, "You can approve this as an organization owner.") {
			t.Errorf("other-user view missing owner note:\n%s", view)
		}
	})

	t.Run("other user with empty display name falls back cleanly", func(t *testing.T) {
		client := &fakeDeviceJoinClient{code: "654321"}
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Chrome on Linux")
		req.RequesterDisplayName = ""
		req.IsOtherUser = true
		m := NewModel(client, context.Background(), req, ui.ViewHome)
		view := plainView(m)
		if !strings.Contains(view, "Organization member") {
			t.Errorf("other-user view missing fallback requester:\n%s", view)
		}
	})

	t.Run("hosted service shows Open in Security and out-of-band guidance", func(t *testing.T) {
		client := &fakeDeviceJoinClient{code: "999999"}
		req := testJoinRequest(t, deviceroster.DeviceKindHostedService, "Hosted MCP Gateway")
		m := NewModel(client, context.Background(), req, ui.ViewHome)
		m.now = func() time.Time { return fixedNow }
		view := plainView(m)
		for _, want := range []string{
			"Hosted MCP Gateway (Hosted service)",
			"Settings › Security & access",
			"Open in Security",
			"Deny",
			"Later",
		} {
			if !strings.Contains(view, want) {
				t.Errorf("hosted-service view missing %q:\n%s", want, view)
			}
		}
		if strings.Contains(view, "Getting the code…") {
			t.Errorf("hosted-service view should not show Getting the code…:\n%s", view)
		}
	})

	t.Run("narrow terminal width wraps without panicking", func(t *testing.T) {
		client := &fakeDeviceJoinClient{code: "482913"}
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari on macOS")
		m := NewModel(client, context.Background(), req, ui.ViewHome)
		m, _ = updateModel(t, m, tea.WindowSizeMsg{Width: 60, Height: 24})
		if m.Width() != 60 {
			t.Fatalf("Width() = %d, want 60", m.Width())
		}
		if view := plainView(m); !strings.Contains(view, "Approve a new device?") {
			t.Fatalf("narrow view missing title:\n%s", view)
		}
	})
}

func TestDeviceJoinActions_DeviceRoster_AC296102(t *testing.T) {
	t.Run("stray enter on open defaults to Later and sends no begin, confirm, or deny", func(t *testing.T) {
		client := &fakeDeviceJoinClient{code: "482913"}
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari on macOS")
		m := NewModel(client, context.Background(), req, ui.ViewChatPicker)
		m.now = func() time.Time { return time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC) }

		if m.PreviousView() != ui.ViewChatPicker {
			t.Fatalf("PreviousView() = %v, want %v", m.PreviousView(), ui.ViewChatPicker)
		}
		if m.RequestID() != "join-123" {
			t.Fatalf("RequestID() = %q, want %q", m.RequestID(), "join-123")
		}

		initCmd := m.Init()
		if initCmd == nil {
			t.Fatal("Init() returned nil")
		}

		m, cmd := pressKey(t, m, keyEnter)
		if !m.Done() {
			t.Fatal("Done() = false after stray enter on Later")
		}
		if len(client.began) != 0 || len(client.confirmed) != 0 || len(client.denied) != 0 {
			t.Fatalf("stray enter sent RPCs: began=%d confirmed=%d denied=%d", len(client.began), len(client.confirmed), len(client.denied))
		}
		if cmd == nil {
			t.Fatal("expected DeviceJoinClosedMsg cmd")
		}
		closed, ok := cmd().(ui.DeviceJoinClosedMsg)
		if !ok || closed.ReturnView != ui.ViewChatPicker {
			t.Fatalf("close msg = %#v, want DeviceJoinClosedMsg{ReturnView: ViewChatPicker}", closed)
		}
	})

	t.Run("pressing approve while still loading does not call Confirm", func(t *testing.T) {
		client := &fakeDeviceJoinClient{code: "482913"}
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari on macOS")
		m := NewModel(client, context.Background(), req, ui.ViewHome)

		m, _ = startShowCode(t, m)
		m, cmd := pressKey(t, m, keyEnter)
		if cmd != nil {
			t.Fatalf("expected nil cmd when pressing Approve while waiting, got non-nil")
		}
		if len(client.confirmed) != 0 {
			t.Fatalf("Approve while waiting called ConfirmDeviceJoinApproval")
		}
		if m.Done() {
			t.Fatal("Approve while waiting closed the dialog")
		}
	})

	t.Run("approve own device confirms and shows Approved.", func(t *testing.T) {
		client := &fakeDeviceJoinClient{code: "482913"}
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari on macOS")
		m := NewModel(client, context.Background(), req, ui.ViewHome)
		m, _ = runShowCode(t, m)

		if len(client.began) != 1 || client.began[0].GetId() != "join-123" {
			t.Fatalf("began = %v, want [join-123]", client.began)
		}

		m, _ = pressKey(t, m, keyH)
		m, _ = pressKey(t, m, keyShiftTab)

		var cmd tea.Cmd
		m, cmd = pressKey(t, m, keyEnter)
		if cmd == nil {
			t.Fatal("Approve returned nil cmd")
		}
		if !strings.Contains(plainView(m), "Approving…") {
			t.Fatalf("in-flight approve view missing Approving…:\n%s", plainView(m))
		}
		m, stray := pressKey(t, m, keyEnter)
		if stray != nil {
			t.Fatal("enter while approving returned a command")
		}

		m, _ = updateModel(t, m, cmd())
		if len(client.confirmed) != 1 || client.confirmed[0].GetId() != "join-123" {
			t.Fatalf("confirmed = %v, want [join-123]", client.confirmed)
		}
		if view := plainView(m); !strings.Contains(view, "Approved.") {
			t.Fatalf("approved view missing Approved.:\n%s", view)
		}

		m, closeCmd := pressKey(t, m, keyEnter)
		if !m.Done() || closeCmd == nil {
			t.Fatalf("enter on Approved result did not close: done=%v cmd=%v", m.Done(), closeCmd != nil)
		}
		if msg, ok := closeCmd().(ui.DeviceJoinClosedMsg); !ok || msg.ReturnView != ui.ViewHome {
			t.Fatalf("close msg = %#v, want DeviceJoinClosedMsg{ReturnView: ViewHome}", msg)
		}
	})

	t.Run("approve other user shows owner online message", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			displayName string
			wantText    string
		}{
			{
				name:        "with requester name",
				displayName: "Bob Jones",
				wantText:    "Approved. Bob Jones's device joins once one of their computers is online.",
			},
			{
				name:        "without requester name",
				displayName: "",
				wantText:    "Approved. Their device joins once one of their computers is online.",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				client := &fakeDeviceJoinClient{code: "482913"}
				req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Firefox")
				req.IsOtherUser = true
				req.RequesterDisplayName = tc.displayName
				m := NewModel(client, context.Background(), req, ui.ViewHome)
				m, _ = runShowCode(t, m)

				m, _ = pressKey(t, m, keyUp)
				m, _ = pressKey(t, m, keyK)
				var cmd tea.Cmd
				m, cmd = pressKey(t, m, keyEnter)
				m, _ = updateModel(t, m, cmd())

				if view := plainView(m); !strings.Contains(view, tc.wantText) {
					t.Fatalf("owner approved view missing %q:\n%s", tc.wantText, view)
				}
			})
		}
	})

	t.Run("deny works directly from prompt without calling Begin", func(t *testing.T) {
		client := &fakeDeviceJoinClient{code: "482913"}
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari on macOS")
		m := NewModel(client, context.Background(), req, ui.ViewHome)

		m, _ = pressKey(t, m, keyLeft)
		m, cmd := pressKey(t, m, keyEnter)
		if cmd == nil {
			t.Fatal("Deny from prompt returned nil cmd")
		}
		m, _ = updateModel(t, m, cmd())
		if len(client.began) != 0 {
			t.Fatalf("Deny from prompt unexpectedly called Begin: %v", client.began)
		}
		if len(client.denied) != 1 || client.denied[0].GetId() != "join-123" {
			t.Fatalf("denied = %v, want [join-123]", client.denied)
		}
		if view := plainView(m); !strings.Contains(view, "Denied.") {
			t.Fatalf("denied view missing Denied.:\n%s", view)
		}
	})

	t.Run("deny calls DenyDeviceJoinRequest and shows Denied.", func(t *testing.T) {
		client := &fakeDeviceJoinClient{code: "482913"}
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari on macOS")
		m := NewModel(client, context.Background(), req, ui.ViewHome)
		m, _ = runShowCode(t, m)

		m, _ = pressKey(t, m, keyLeft)
		var cmd tea.Cmd
		m, cmd = pressKey(t, m, keyEnter)
		if cmd == nil {
			t.Fatal("Deny returned nil cmd")
		}
		if !strings.Contains(plainView(m), "Denying…") {
			t.Fatalf("in-flight deny view missing Denying…:\n%s", plainView(m))
		}
		m, stray := pressKey(t, m, keyEnter)
		if stray != nil {
			t.Fatal("enter while denying returned a command")
		}

		m, _ = updateModel(t, m, cmd())
		if len(client.denied) != 1 || client.denied[0].GetId() != "join-123" {
			t.Fatalf("denied = %v, want [join-123]", client.denied)
		}
		if len(client.confirmed) != 0 {
			t.Fatalf("Deny unexpectedly called ConfirmDeviceJoinApproval")
		}
		if view := plainView(m); !strings.Contains(view, "Denied.") {
			t.Fatalf("denied view missing Denied.:\n%s", view)
		}

		m, closeCmd := pressKey(t, m, keyEsc)
		if !m.Done() || closeCmd == nil {
			t.Fatal("esc on Denied result did not close")
		}
		if msg, ok := closeCmd().(ui.DeviceJoinClosedMsg); !ok || msg.ReturnView != ui.ViewHome {
			t.Fatalf("close msg = %#v, want DeviceJoinClosedMsg{ReturnView: ViewHome}", msg)
		}
	})

	t.Run("deny works while waiting for code and cancels begin context", func(t *testing.T) {
		client := &fakeDeviceJoinClient{code: "482913"}
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari on macOS")
		m := NewModel(client, context.Background(), req, ui.ViewHome)

		m, beginCmd := startShowCode(t, m)
		m, _ = pressKey(t, m, keyRight)
		m, denyCmd := pressKey(t, m, keyEnter)
		if denyCmd == nil {
			t.Fatal("Deny while waiting returned nil cmd")
		}

		_ = beginCmd()
		client.mu.Lock()
		beginCtx := client.lastBeginCtx
		client.mu.Unlock()
		if beginCtx == nil || !errors.Is(beginCtx.Err(), context.Canceled) {
			t.Fatalf("begin ctx err = %v, want context.Canceled", beginCtx.Err())
		}

		m, _ = updateModel(t, m, denyCmd())
		if len(client.denied) != 1 || client.denied[0].GetId() != "join-123" {
			t.Fatalf("denied = %v, want [join-123]", client.denied)
		}
		if view := plainView(m); !strings.Contains(view, "Denied.") {
			t.Fatalf("denied-while-waiting view missing Denied.:\n%s", view)
		}
	})

	t.Run("later and esc on prompt send no RPC and emit DeviceJoinClosedMsg", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			action func(*testing.T, Model) (Model, tea.Cmd)
		}{
			{
				name: "Later button via keyboard nav",
				action: func(t *testing.T, m Model) (Model, tea.Cmd) {
					m, _ = pressKey(t, m, keyLeft)
					m, _ = pressKey(t, m, keyRight)
					m, _ = pressKey(t, m, keyL)
					m, _ = pressKey(t, m, keyTab)
					m, _ = pressKey(t, m, keyDown)
					m, _ = pressKey(t, m, keyJ)
					return pressKey(t, m, keyEnter)
				},
			},
			{
				name: "Escape key",
				action: func(t *testing.T, m Model) (Model, tea.Cmd) {
					return pressKey(t, m, keyEsc)
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				client := &fakeDeviceJoinClient{code: "482913"}
				req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari on macOS")
				m := NewModel(client, context.Background(), req, ui.ViewSettings)
				_ = m.Init()

				m, cmd := tc.action(t, m)
				if !m.Done() || cmd == nil {
					t.Fatalf("expected closed model and command: done=%v cmd=%v", m.Done(), cmd != nil)
				}
				if len(client.began) != 0 || len(client.confirmed) != 0 || len(client.denied) != 0 {
					t.Fatalf("sent unexpected RPCs: began=%d confirmed=%d denied=%d", len(client.began), len(client.confirmed), len(client.denied))
				}
				msg, ok := cmd().(ui.DeviceJoinClosedMsg)
				if !ok || msg.ReturnView != ui.ViewSettings {
					t.Fatalf("close msg = %#v, want DeviceJoinClosedMsg{ReturnView: ViewSettings}", msg)
				}
			})
		}
	})

	t.Run("claimed error from Begin or Confirm or Deny shows handled message", func(t *testing.T) {
		claimedErr := rpcerr.New(rpcerr.AlreadyExists, errors.New("join request already claimed"))

		client := &fakeDeviceJoinClient{beginErr: claimedErr}
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari")
		m := NewModel(client, context.Background(), req, ui.ViewHome)
		m, _ = runShowCode(t, m)
		if view := plainView(m); !strings.Contains(view, "Another device is handling this request.") {
			t.Fatalf("begin claimed view missing handled message:\n%s", view)
		}

		client = &fakeDeviceJoinClient{
			code:       "482913",
			confirmErr: rpcerr.New(rpcerr.FailedPrecondition, errors.New("device join request already committed")),
		}
		m = NewModel(client, context.Background(), req, ui.ViewHome)
		m, _ = runShowCode(t, m)
		m, _ = pressKey(t, m, keyLeft)
		m, _ = pressKey(t, m, keyLeft)
		var cmd tea.Cmd
		m, cmd = pressKey(t, m, keyEnter)
		m, _ = updateModel(t, m, cmd())
		if view := plainView(m); !strings.Contains(view, "Another device is handling this request.") {
			t.Fatalf("confirm claimed view missing handled message:\n%s", view)
		}

		client = &fakeDeviceJoinClient{code: "482913", denyErr: claimedErr}
		m = NewModel(client, context.Background(), req, ui.ViewHome)
		m, _ = runShowCode(t, m)
		m, _ = pressKey(t, m, keyLeft)
		m, cmd = pressKey(t, m, keyEnter)
		m, _ = updateModel(t, m, cmd())
		if view := plainView(m); !strings.Contains(view, "Another device is handling this request.") {
			t.Fatalf("deny claimed view missing handled message:\n%s", view)
		}
	})

	t.Run("deadline exceeded and generic errors show clear messages", func(t *testing.T) {
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari")

		client := &fakeDeviceJoinClient{beginErr: context.DeadlineExceeded}
		m := NewModel(client, context.Background(), req, ui.ViewHome)
		m, _ = runShowCode(t, m)
		if view := plainView(m); !strings.Contains(strings.ToLower(view), "time") {
			t.Fatalf("timeout view missing timeout explanation:\n%s", view)
		}

		client = &fakeDeviceJoinClient{beginErr: rpcerr.New(rpcerr.DeadlineExceeded, errors.New("deadline exceeded"))}
		m = NewModel(client, context.Background(), req, ui.ViewHome)
		m, _ = runShowCode(t, m)
		if view := plainView(m); !strings.Contains(strings.ToLower(view), "time") {
			t.Fatalf("rpc deadline view missing timeout explanation:\n%s", view)
		}

		client = &fakeDeviceJoinClient{beginErr: rpcerr.New(rpcerr.Internal, errors.New("daemon storage unavailable"))}
		m = NewModel(client, context.Background(), req, ui.ViewHome)
		m, _ = runShowCode(t, m)
		if view := plainView(m); !strings.Contains(view, "daemon storage unavailable") {
			t.Fatalf("generic error view missing RPC error message:\n%s", view)
		}

		client = &fakeDeviceJoinClient{code: "abc"}
		m = NewModel(client, context.Background(), req, ui.ViewHome)
		m, _ = runShowCode(t, m)
		if view := plainView(m); !strings.Contains(view, "invalid comparison code") {
			t.Fatalf("invalid code view missing error:\n%s", view)
		}
	})

	t.Run("hosted service Open in Security skips Begin and emits SwitchViewMsg", func(t *testing.T) {
		client := &fakeDeviceJoinClient{code: "482913"}
		req := testJoinRequest(t, deviceroster.DeviceKindHostedService, "Hosted MCP Gateway")
		m := NewModel(client, context.Background(), req, ui.ViewHome)

		_ = m.Init()
		if len(client.began) != 0 {
			t.Fatalf("hosted service called BeginDeviceJoinApproval: %v", client.began)
		}

		m, _ = pressKey(t, m, keyLeft)
		m, _ = pressKey(t, m, keyLeft)
		m, cmd := pressKey(t, m, keyEnter)
		if !m.Done() || cmd == nil {
			t.Fatalf("Open in Security did not finish: done=%v cmd=%v", m.Done(), cmd != nil)
		}
		if len(client.confirmed) != 0 || len(client.denied) != 0 {
			t.Fatalf("Open in Security sent unexpected RPCs: confirmed=%d denied=%d", len(client.confirmed), len(client.denied))
		}
		sw, ok := cmd().(ui.SwitchViewMsg)
		if !ok || sw.View != ui.ViewSecurityAccess || sw.JoinRequestID != "join-123" {
			t.Fatalf("switch msg = %#v, want SwitchViewMsg{View: ViewSecurityAccess, JoinRequestID: join-123}", sw)
		}
	})

	t.Run("countdown tick ignores foreign owners and stops when expired or done", func(t *testing.T) {
		fixedNow := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
		client := &fakeDeviceJoinClient{code: "482913"}
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari")
		m := NewModel(client, context.Background(), req, ui.ViewHome)
		m.now = func() time.Time { return fixedNow }

		_, cmd := updateModel(t, m, tickMsg{owner: m.id + 1})
		if cmd != nil {
			t.Fatal("foreign owner tick scheduled another tick")
		}

		_, cmd = updateModel(t, m, tickMsg{owner: m.id})
		if cmd == nil {
			t.Fatal("active unexpired tick did not reschedule")
		}

		m.now = func() time.Time { return fixedNow.Add(10 * time.Minute) }
		_, cmd = updateModel(t, m, tickMsg{owner: m.id})
		if cmd != nil {
			t.Fatal("expired tick still scheduled another tick")
		}
	})

	t.Run("IsAsyncMsg classifies devicejoin async messages and Busy tracks in-flight RPCs", func(t *testing.T) {
		for _, msg := range []tea.Msg{beginMsg{}, confirmMsg{}, denyMsg{}, tickMsg{}} {
			if !IsAsyncMsg(msg) {
				t.Errorf("IsAsyncMsg(%T) = false, want true", msg)
			}
		}
		for _, msg := range []tea.Msg{keyEnter, tea.WindowSizeMsg{}, struct{}{}} {
			if IsAsyncMsg(msg) {
				t.Errorf("IsAsyncMsg(%T) = true, want false", msg)
			}
		}

		client := &fakeDeviceJoinClient{code: "482913"}
		req := testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari")
		m := NewModel(client, context.Background(), req, ui.ViewHome)
		if m.Busy() {
			t.Fatal("Busy() = true in prompt phase, want false")
		}
		m, beginCmd := startShowCode(t, m)
		if !m.Busy() {
			t.Fatal("Busy() = false while waiting for code, want true")
		}
		m, _ = updateModel(t, m, beginCmd())
		if m.Busy() {
			t.Fatal("Busy() = true once code is ready, want false")
		}
	})

	t.Run("esc is ignored while Approve or Deny is in flight so RPC outcome is shown", func(t *testing.T) {
		cases := []struct {
			name       string
			start      func(*testing.T, *fakeDeviceJoinClient) (Model, tea.Cmd)
			wantResult string
		}{
			{
				name: "approving error still surfaces",
				start: func(t *testing.T, client *fakeDeviceJoinClient) (Model, tea.Cmd) {
					client.confirmErr = rpcerr.New(rpcerr.Internal, errors.New("confirm failed"))
					m := NewModel(client, context.Background(), testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari"), ui.ViewHome)
					m, _ = runShowCode(t, m)
					m, _ = pressKey(t, m, keyLeft)
					m, _ = pressKey(t, m, keyLeft)
					return pressKey(t, m, keyEnter)
				},
				wantResult: "confirm failed",
			},
			{
				name: "denying error still surfaces",
				start: func(t *testing.T, client *fakeDeviceJoinClient) (Model, tea.Cmd) {
					client.denyErr = rpcerr.New(rpcerr.Internal, errors.New("deny failed"))
					m := NewModel(client, context.Background(), testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari"), ui.ViewHome)
					m, _ = pressKey(t, m, keyLeft)
					return pressKey(t, m, keyEnter)
				},
				wantResult: "deny failed",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				client := &fakeDeviceJoinClient{code: "482913"}
				m, rpcCmd := tc.start(t, client)
				if rpcCmd == nil || !m.Busy() {
					t.Fatalf("expected in-flight RPC: cmd=%v busy=%v", rpcCmd != nil, m.Busy())
				}
				if strings.Contains(plainView(m), "[esc]") {
					t.Fatalf("in-flight view unexpectedly advertised esc:\n%s", plainView(m))
				}

				m, escCmd := pressKey(t, m, keyEsc)
				if m.Done() || escCmd != nil {
					t.Fatalf("esc during in-flight RPC closed pop-up: done=%v cmd=%v", m.Done(), escCmd != nil)
				}

				m, _ = updateModel(t, m, rpcCmd())
				if !strings.Contains(plainView(m), tc.wantResult) {
					t.Fatalf("result view missing %q:\n%s", tc.wantResult, plainView(m))
				}

				m, closeCmd := pressKey(t, m, keyEsc)
				if !m.Done() || closeCmd == nil {
					t.Fatalf("esc after RPC settled did not close: done=%v cmd=%v", m.Done(), closeCmd != nil)
				}
			})
		}
	})
}

func TestDeviceJoinUnknownEntryKindShowsUpgradeMessage(t *testing.T) {
	sentinelErr := rpcerr.New(rpcerr.FailedPrecondition, fmt.Errorf("%w: unknown kind %q", deviceroster.ErrUnknownEntryKind, "set_sealing"))
	legacyWireErr := rpcerr.New(rpcerr.FailedPrecondition, errors.New(`deviceroster: invalid entry: unknown kind "set_sealing"`))

	installs := []struct {
		name       string
		exePath    string
		wantRemedy string
	}{
		{name: "homebrew", exePath: "/opt/homebrew/Cellar/bossanova/1.224.0/bin/boss", wantRemedy: "brew upgrade bossanova"},
		{name: "dev_build", exePath: "/Users/alice/Code/bossanova/bin/boss", wantRemedy: "Rebuild and restart"},
	}

	for _, install := range installs {
		t.Run(install.name, func(t *testing.T) {
			restore := rpcerr.SetUpgradeInstallProbes(
				func() (string, error) { return install.exePath, nil },
				func() bool { return false },
			)
			t.Cleanup(restore)

			cases := []struct {
				name string
				run  func(*testing.T) Model
			}{
				{
					name: "begin_sentinel",
					run: func(t *testing.T) Model {
						client := &fakeDeviceJoinClient{beginErr: sentinelErr}
						m := NewModel(client, context.Background(), testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari"), ui.ViewHome)
						m.SetWidth(120)
						m, _ = runShowCode(t, m)
						return m
					},
				},
				{
					name: "confirm_legacy",
					run: func(t *testing.T) Model {
						client := &fakeDeviceJoinClient{code: "482913", confirmErr: legacyWireErr}
						m := NewModel(client, context.Background(), testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari"), ui.ViewHome)
						m.SetWidth(120)
						m, _ = runShowCode(t, m)
						m, _ = pressKey(t, m, keyLeft)
						m, _ = pressKey(t, m, keyLeft)
						m, cmd := pressKey(t, m, keyEnter)
						m, _ = updateModel(t, m, cmd())
						return m
					},
				},
				{
					name: "deny_sentinel",
					run: func(t *testing.T) Model {
						client := &fakeDeviceJoinClient{denyErr: sentinelErr}
						m := NewModel(client, context.Background(), testJoinRequest(t, deviceroster.DeviceKindBrowser, "Safari"), ui.ViewHome)
						m.SetWidth(120)
						m, _ = pressKey(t, m, keyLeft)
						m, cmd := pressKey(t, m, keyEnter)
						m, _ = updateModel(t, m, cmd())
						return m
					},
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					view := plainView(tc.run(t))
					if !strings.Contains(view, rpcerr.DeviceRosterUpgradeHeadline) {
						t.Fatalf("view missing upgrade headline %q:\n%s", rpcerr.DeviceRosterUpgradeHeadline, view)
					}
					if !strings.Contains(view, install.wantRemedy) {
						t.Fatalf("view missing remedy %q:\n%s", install.wantRemedy, view)
					}
					if strings.Contains(view, "unknown kind") {
						t.Fatalf("view leaked raw unknown kind text:\n%s", view)
					}
				})
			}
		})
	}
}
