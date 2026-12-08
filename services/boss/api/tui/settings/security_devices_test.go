package settings

import (
	"context"
	"crypto/ed25519"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/rpcerror"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// fakeDevicesClient is a local daemon client with a device roster. It records
// every approval call.
type fakeDevicesClient struct {
	securityRepoClient
	roster   *pb.ListRosterDevicesResponse
	joins    *pb.ListLocalDeviceJoinRequestsResponse
	listErr  error
	code     string
	beginErr error

	began     []string
	confirmed []*pb.ConfirmDeviceJoinApprovalRequest
	listCalls int
}

func (c *fakeDevicesClient) ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error) {
	c.listCalls++
	return c.roster, c.listErr
}

func (c *fakeDevicesClient) ListDeviceJoinRequests(context.Context) (*pb.ListLocalDeviceJoinRequestsResponse, error) {
	return c.joins, c.listErr
}

func (c *fakeDevicesClient) BeginDeviceJoinApproval(_ context.Context, r *pb.BeginDeviceJoinApprovalRequest) (*pb.BeginDeviceJoinApprovalResponse, error) {
	c.began = append(c.began, r.GetId())
	if c.beginErr != nil {
		return nil, c.beginErr
	}
	return &pb.BeginDeviceJoinApprovalResponse{Code: c.code}, nil
}

func (c *fakeDevicesClient) ConfirmDeviceJoinApproval(_ context.Context, r *pb.ConfirmDeviceJoinApprovalRequest) error {
	c.confirmed = append(c.confirmed, r)
	return nil
}

func joinPayload(t *testing.T, label string) string {
	t.Helper()
	encoded, err := deviceroster.EncodeJoinPayload(deviceroster.JoinPayload{
		RequestID: "req", DeviceKind: deviceroster.DeviceKindBrowser, SigningPub: make(ed25519.PublicKey, ed25519.PublicKeySize), Label: label,
	})
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func pendingJoin(t *testing.T, id, label string, expiresIn time.Duration) *pb.LocalDeviceJoinRequest {
	t.Helper()
	return &pb.LocalDeviceJoinRequest{Id: id, RequesterPayload: joinPayload(t, label), State: joinStatePending, ExpiresAt: timestamppb.New(time.Now().Add(expiresIn))}
}

func rosterWith(devices ...*pb.RosterDevice) *pb.ListRosterDevicesResponse {
	return &pb.ListRosterDevicesResponse{OwnDeviceId: "own", Devices: devices}
}

// openDevicesModel opens Security & access over client and delivers the
// device load Init starts, returning the command the load result produced.
func openDevicesModel(t *testing.T, client *fakeDevicesClient) (SecurityModel, tea.Cmd) {
	t.Helper()
	withTempConfigHome(t)
	if err := config.Save(config.Settings{DaemonName: "my-machine"}); err != nil {
		t.Fatal(err)
	}
	m := NewSecurityModel(client, context.Background())
	if m.devicesStatus != devicesLoading {
		t.Fatalf("devices status before the load = %d, want loading", m.devicesStatus)
	}
	return deliver(t, m, m.Init())
}

// deliver runs cmd and hands its message to the model.
func deliver(t *testing.T, m SecurityModel, cmd tea.Cmd) (SecurityModel, tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command")
	}
	updated, next := m.Update(cmd())
	return updated.(SecurityModel), next
}

func deviceRowsOf(m SecurityModel) []deviceRow {
	var rows []deviceRow
	for _, row := range m.rows {
		if row.kind == securityRowDevice {
			rows = append(rows, m.deviceRows[row.device])
		}
	}
	return rows
}

// focusJoin moves the overview cursor to approvalClient's join request.
func focusJoin(t *testing.T, m SecurityModel) SecurityModel {
	t.Helper()
	m = press(m, tea.KeyPressMsg{Code: 'd', Text: "d"})
	for m.rows[m.cursor].kind != securityRowDevice || m.deviceRows[m.rows[m.cursor].device].join.GetId() != "join-1" {
		if m.cursor == len(m.rows)-1 {
			t.Fatal("no row for join request join-1")
		}
		m = press(m, keyDown)
	}
	return m
}

// beginApproval presses enter on the focused join request and delivers the
// daemon's answer.
func beginApproval(t *testing.T, m SecurityModel) SecurityModel {
	t.Helper()
	updated, cmd := m.Update(keyEnter)
	m = updated.(SecurityModel)
	if m.state != securityApprove || m.approval.phase != approvalWaiting {
		t.Fatalf("enter on a join request opened state %d phase %d, want approval waiting for the browser", m.state, m.approval.phase)
	}
	m, _ = deliver(t, m, cmd)
	return m
}

// chooseOption moves the approval cursor to option and presses enter.
func chooseOption(m SecurityModel, option approveOption) (SecurityModel, tea.Cmd) {
	for range approveOptionCount {
		m = press(m, keyUp)
	}
	for range option {
		m = press(m, keyDown)
	}
	updated, cmd := m.Update(keyEnter)
	return updated.(SecurityModel), cmd
}

func approvalClient(t *testing.T) *fakeDevicesClient {
	t.Helper()
	return &fakeDevicesClient{
		roster: rosterWith(&pb.RosterDevice{DeviceId: "own", IsActive: true}),
		joins:  &pb.ListLocalDeviceJoinRequestsResponse{JoinRequests: []*pb.LocalDeviceJoinRequest{pendingJoin(t, "join-1", "Safari on macOS", 5*time.Minute)}},
		code:   "482913",
	}
}

func Test_Settings_AC291901_DevicesListActiveDevicesAndLiveJoinRequests(t *testing.T) {
	client := &fakeDevicesClient{
		roster: rosterWith(
			&pb.RosterDevice{DeviceId: "own", Label: "my-laptop", IsActive: true},
			&pb.RosterDevice{DeviceId: "chrome", Label: "Chrome on macOS", IsActive: true},
			&pb.RosterDevice{DeviceId: "kindonly", Kind: "browser", IsActive: true},
			&pb.RosterDevice{DeviceId: "0123456789abcdef", IsActive: true},
			&pb.RosterDevice{DeviceId: "revoked", Label: "Old phone", IsActive: false},
		),
		joins: &pb.ListLocalDeviceJoinRequestsResponse{JoinRequests: []*pb.LocalDeviceJoinRequest{
			pendingJoin(t, "live", "Safari on macOS", 5*time.Minute),
			pendingJoin(t, "expired", "Firefox", -time.Second),
			{Id: "approved", RequesterPayload: joinPayload(t, "Edge"), State: "approved", ExpiresAt: timestamppb.New(time.Now().Add(time.Minute))},
			{Id: "garbled", RequesterPayload: "not a payload", State: joinStatePending, ExpiresAt: timestamppb.New(time.Now().Add(time.Minute))},
		}},
	}
	m, tick := openDevicesModel(t, client)
	if m.devicesStatus != devicesReady {
		t.Fatalf("devices status = %d, want ready", m.devicesStatus)
	}
	var names, joins []string
	for _, row := range deviceRowsOf(m) {
		names = append(names, row.name)
		if row.join != nil {
			joins = append(joins, row.join.GetId())
		}
	}
	wantNames := []string{ownDeviceName, "Chrome on macOS", "browser", "0123456", "Safari on macOS", joinFallbackName}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("device rows = %v, want %v", names, wantNames)
	}
	if !reflect.DeepEqual(joins, []string{"live", "garbled"}) {
		t.Fatalf("join rows = %v, want only the pending, unexpired requests", joins)
	}
	if tick == nil {
		t.Fatal("a shown join request started no countdown tick")
	}
	if first := m.firstDeviceRow(); press(m, tea.KeyPressMsg{Code: 'd', Text: "d"}).cursor != first || first < 0 {
		t.Fatalf("d did not move the cursor to the first device row %d", first)
	}
}

func Test_Settings_AC291901_CountdownTicksOnlyWhileARequestIsShown(t *testing.T) {
	client := &fakeDevicesClient{roster: rosterWith(&pb.RosterDevice{DeviceId: "own", IsActive: true}), joins: &pb.ListLocalDeviceJoinRequestsResponse{}}
	_, tick := openDevicesModel(t, client)
	if tick != nil {
		t.Fatal("no join request is shown but a countdown tick started")
	}

	client.joins.JoinRequests = []*pb.LocalDeviceJoinRequest{pendingJoin(t, "soon", "Safari", time.Minute)}
	m, tick := openDevicesModel(t, client)
	if tick == nil {
		t.Fatal("a shown join request started no countdown tick")
	}
	client.joins.JoinRequests[0].ExpiresAt = timestamppb.New(time.Now().Add(-time.Second))
	updated, next := m.Update(devicesTickMsg{owner: m.id})
	m = updated.(SecurityModel)
	if len(deviceRowsOf(m)) != 1 || next != nil {
		t.Fatalf("after the request expired: %d device rows, next tick %v; want the request gone and ticking stopped", len(deviceRowsOf(m)), next != nil)
	}
	if _, stray := m.Update(devicesTickMsg{owner: m.id + 1}); stray != nil {
		t.Fatal("a tick from another model restarted the countdown")
	}
}

func Test_Settings_AC291902_ApproveConfirmsWithTheDaemonCode(t *testing.T) {
	client := approvalClient(t)
	m, _ := openDevicesModel(t, client)
	m = beginApproval(t, focusJoin(t, m))
	if !reflect.DeepEqual(client.began, []string{"join-1"}) {
		t.Fatalf("BeginDeviceJoinApproval calls = %v, want join-1 once", client.began)
	}
	if m.approval.phase != approvalCompare || m.approval.code != "482913" {
		t.Fatalf("approval phase %d code %q, want the daemon's code to compare", m.approval.phase, m.approval.code)
	}
	if len(client.confirmed) != 0 {
		t.Fatal("approval confirmed before the operator chose")
	}

	m, cmd := chooseOption(m, approveCodesMatch)
	m, reload := deliver(t, m, cmd)
	if len(client.confirmed) != 1 || client.confirmed[0].GetId() != "join-1" || client.confirmed[0].GetScannedPayload() != "" {
		t.Fatalf("ConfirmDeviceJoinApproval calls = %v, want join-1 with no scanned payload", client.confirmed)
	}
	if m.state != securityOverview || m.notice == "" {
		t.Fatalf("after approving: state %d notice %q, want the overview with a notice", m.state, m.notice)
	}
	before := client.listCalls
	if _, _ = deliver(t, m, reload); client.listCalls != before+1 {
		t.Fatal("approving did not reload the devices")
	}
}

func Test_Settings_AC291902_DenyAndDecideLaterCallNoRPC(t *testing.T) {
	for _, tc := range []struct {
		name     string
		leave    func(SecurityModel) SecurityModel
		keepsRow bool
	}{
		{"deny", func(m SecurityModel) SecurityModel { m, _ = chooseOption(m, approveDeny); return m }, false},
		{"decide later", func(m SecurityModel) SecurityModel { m, _ = chooseOption(m, approveDecideLater); return m }, true},
		{"esc", func(m SecurityModel) SecurityModel { return press(m, keyEsc) }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := approvalClient(t)
			m, _ := openDevicesModel(t, client)
			m = tc.leave(beginApproval(t, focusJoin(t, m)))
			if m.state != securityOverview {
				t.Fatalf("left approval to state %d, want the overview", m.state)
			}
			if len(client.confirmed) != 0 || len(client.began) != 1 {
				t.Fatalf("confirm calls %d begin calls %d, want no RPC beyond the one Begin", len(client.confirmed), len(client.began))
			}
			kept := false
			for _, row := range deviceRowsOf(m) {
				kept = kept || row.join.GetId() == "join-1"
			}
			if kept != tc.keepsRow {
				t.Fatalf("join row kept = %v, want %v", kept, tc.keepsRow)
			}
		})
	}
}

func Test_Settings_AC291902_LeavingWhileWaitingIgnoresTheLateCode(t *testing.T) {
	client := approvalClient(t)
	m, _ := openDevicesModel(t, client)
	updated, begin := focusJoin(t, m).Update(keyEnter)
	m = press(updated.(SecurityModel), keyEsc)
	m, _ = deliver(t, m, begin)
	if m.state != securityOverview || m.approval.code != "" {
		t.Fatalf("a code arriving after esc reopened approval: state %d code %q", m.state, m.approval.code)
	}
}

func Test_Settings_AC291902_BeginErrorShowsAndEscReturns(t *testing.T) {
	client := approvalClient(t)
	client.beginErr = errors.New("browser went away")
	m, _ := openDevicesModel(t, client)
	m = beginApproval(t, focusJoin(t, m))
	if m.approval.phase != approvalFailed || m.approval.err == nil {
		t.Fatalf("Begin failure left phase %d err %v, want the failure shown", m.approval.phase, m.approval.err)
	}
	m, _ = chooseOption(m, approveCodesMatch)
	if len(client.confirmed) != 0 {
		t.Fatal("a failed approval could still be confirmed")
	}
	if m = press(m, keyEsc); m.state != securityOverview {
		t.Fatalf("esc after a failure left state %d", m.state)
	}
}

func Test_Settings_AC291901_UnavailableMeansNeedsCloudNotAnError(t *testing.T) {
	client := &fakeDevicesClient{listErr: rpcerror.WrapError(connect.NewError(connect.CodeUnavailable, errors.New("device roster unavailable; connect to Bossanova Cloud")))}
	m, _ := openDevicesModel(t, client)
	if m.devicesStatus != devicesNeedCloud || m.devicesErr != nil || m.err != nil {
		t.Fatalf("Unavailable gave status %d devicesErr %v err %v, want needs-cloud without an error", m.devicesStatus, m.devicesErr, m.err)
	}
	if m.firstDeviceRow() >= 0 {
		t.Fatal("needs-cloud state lists device rows")
	}

	client.listErr = rpcerror.WrapError(connect.NewError(connect.CodeInternal, errors.New("boom")))
	m, _ = openDevicesModel(t, client)
	if m.devicesStatus != devicesFailed || m.devicesErr == nil || m.err != nil {
		t.Fatalf("Internal gave status %d devicesErr %v err %v, want a devices error that leaves settings usable", m.devicesStatus, m.devicesErr, m.err)
	}
}

func TestSecurityDevices_ClientWithoutRosterHidesTheSection(t *testing.T) {
	m := newSecurityModel(t, config.Settings{})
	if m.devicesStatus != devicesHidden || m.Init() != nil {
		t.Fatalf("a repo-only client gave devices status %d and a load command", m.devicesStatus)
	}
}

func Test_Settings_AC291902_EnterWithTheDefaultChoiceApprovesNothing(t *testing.T) {
	client := approvalClient(t)
	m, _ := openDevicesModel(t, client)
	m = beginApproval(t, focusJoin(t, m))
	updated, cmd := m.Update(keyEnter)
	next := updated.(SecurityModel)
	if cmd != nil || len(client.confirmed) != 0 {
		t.Fatalf("enter without comparing confirmed %v", client.confirmed)
	}
	if next.state != securityOverview || next.dismissed["join-1"] {
		t.Fatalf("enter without comparing left state %d dismissed=%v, want the overview with the request still waiting", next.state, next.dismissed["join-1"])
	}
	rows := deviceRowsOf(next)
	if len(rows) != 2 || rows[1].join.GetId() != "join-1" {
		t.Fatalf("device rows after enter = %+v, want the request still listed", rows)
	}
}

func TestSecurityDevices_CursorStaysOnItsRowWhenARequestAboveExpires(t *testing.T) {
	client := approvalClient(t)
	client.joins.JoinRequests = append([]*pb.LocalDeviceJoinRequest{pendingJoin(t, "join-0", "Firefox", 2*time.Second)}, client.joins.JoinRequests...)
	client.joins.JoinRequests = append(client.joins.JoinRequests, pendingJoin(t, "join-2", "Edge", 5*time.Minute))
	m, _ := openDevicesModel(t, client)
	m = focusJoin(t, m)
	client.joins.JoinRequests[0].ExpiresAt = timestamppb.New(time.Now().Add(-time.Second))
	updated, _ := m.Update(devicesTickMsg{owner: m.id})
	m = updated.(SecurityModel)
	row := m.rows[m.cursor]
	if row.kind != securityRowDevice || m.deviceRows[row.device].join.GetId() != "join-1" {
		t.Fatalf("cursor on %+v after join-0 expired, want join-1", row)
	}
}

func TestSecurityDevices_HostileLabelsCannotRestyleTheScreen(t *testing.T) {
	hostile := "\x1b[31mSafari\x1b[0m\r\non macOS\u202e"
	client := &fakeDevicesClient{
		roster: rosterWith(&pb.RosterDevice{DeviceId: "own", IsActive: true}, &pb.RosterDevice{DeviceId: "other", Label: hostile, IsActive: true}),
		joins:  &pb.ListLocalDeviceJoinRequestsResponse{JoinRequests: []*pb.LocalDeviceJoinRequest{pendingJoin(t, "join-1", hostile, 5*time.Minute)}},
	}
	m, _ := openDevicesModel(t, client)
	rows := deviceRowsOf(m)
	if len(rows) != 3 {
		t.Fatalf("device rows = %+v, want this computer, the labelled device and the request", rows)
	}
	for _, row := range rows[1:] {
		if strings.ContainsAny(row.name, "\x1b\r\n\u202e") || !strings.Contains(row.name, "Safari") {
			t.Fatalf("device row name %q kept the label's control characters or lost its text", row.name)
		}
	}
	view := m.View().Content
	if strings.Contains(view, "\x1b[31m") {
		t.Fatal("the overview rendered the label's escape sequence")
	}
}
