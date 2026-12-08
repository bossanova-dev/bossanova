package settings

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// DevicesClient is the local daemon's device roster: the devices that can
// open encrypted sessions and the join requests waiting for approval.
type DevicesClient interface {
	ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error)
	ListDeviceJoinRequests(context.Context) (*pb.ListLocalDeviceJoinRequestsResponse, error)
	BeginDeviceJoinApproval(context.Context, *pb.BeginDeviceJoinApprovalRequest) (*pb.BeginDeviceJoinApprovalResponse, error)
	ConfirmDeviceJoinApproval(context.Context, *pb.ConfirmDeviceJoinApprovalRequest) error
}

// devicesStatus is where the Devices section's load stands.
type devicesStatus int

const (
	devicesHidden devicesStatus = iota // no client can list devices
	devicesLoading
	devicesReady
	devicesNeedCloud // the daemon has no roster without Bossanova Cloud
	devicesFailed
)

// approvalPhase is where an approval of one join request stands.
type approvalPhase int

const (
	approvalWaiting    approvalPhase = iota // BeginDeviceJoinApproval is waiting for the browser
	approvalCompare                         // the daemon returned the comparison code
	approvalConfirming                      // ConfirmDeviceJoinApproval is in flight
	approvalFailed
)

// approveOption is one choice under the comparison code.
type approveOption int

const (
	approveCodesMatch approveOption = iota
	approveDeny
	approveDecideLater
	approveOptionCount
)

const (
	joinStatePending  = "pending"
	joinFallbackName  = "A browser"
	ownDeviceName     = "This computer"
	devicesRPCTimeout = 5 * time.Second
	// joinApprovalTimeout outlasts the daemon's 90-second wait for the browser.
	joinApprovalTimeout = 2 * time.Minute
)

// deviceRow is one Devices row: an approved roster device, or a join request
// when join is non-nil. id is the roster device id or the join request id.
type deviceRow struct {
	id   string
	name string
	join *pb.LocalDeviceJoinRequest
}

// joinApproval is the approval screen's subject and progress.
type joinApproval struct {
	join   *pb.LocalDeviceJoinRequest
	name   string
	phase  approvalPhase
	code   string
	cursor int
	err    error
	cancel context.CancelFunc
}

type devicesLoadedMsg struct {
	roster *pb.ListRosterDevicesResponse
	joins  *pb.ListLocalDeviceJoinRequestsResponse
	err    error
}

type joinBeganMsg struct {
	id   string
	code string
	err  error
}

type joinConfirmedMsg struct {
	id  string
	err error
}

// devicesTickMsg redraws join countdowns. owner keeps a tick chain from an
// earlier Security & access model from driving this one.
type devicesTickMsg struct{ owner uint64 }

var securityModelIDs atomic.Uint64

func (m SecurityModel) loadDevices() tea.Cmd {
	client, ctx := m.devices, m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, devicesRPCTimeout)
		defer cancel()
		roster, err := client.ListRosterDevices(ctx)
		if err != nil {
			return devicesLoadedMsg{err: err}
		}
		joins, err := client.ListDeviceJoinRequests(ctx)
		return devicesLoadedMsg{roster: roster, joins: joins, err: err}
	}
}

func (m SecurityModel) tick() tea.Cmd {
	owner := m.id
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return devicesTickMsg{owner: owner} })
}

// updateDevicesMsg handles the Devices section's async results. handled is
// false for messages it does not own.
func (m SecurityModel) updateDevicesMsg(msg tea.Msg) (SecurityModel, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case devicesLoadedMsg:
		m = m.applyDevices(msg)
		cmd := m.startTicking()
		return m, cmd, true
	case devicesTickMsg:
		if msg.owner != m.id {
			return m, nil, true
		}
		m.ticking = false
		m.rebuildRows()
		cmd := m.startTicking()
		return m, cmd, true
	case joinBeganMsg:
		return m.applyJoinBegan(msg), nil, true
	case joinConfirmedMsg:
		m, cmd := m.applyJoinConfirmed(msg)
		return m, cmd, true
	}
	return m, nil, false
}

func (m SecurityModel) applyDevices(msg devicesLoadedMsg) SecurityModel {
	m.devicesErr = nil
	switch {
	case rpcerr.KindOf(msg.err) == rpcerr.Unavailable:
		m.devicesStatus, m.roster, m.joins = devicesNeedCloud, nil, nil
	case msg.err != nil:
		m.devicesStatus, m.devicesErr = devicesFailed, msg.err
	default:
		m.devicesStatus = devicesReady
		m.roster = msg.roster.GetDevices()
		m.ownDeviceID = msg.roster.GetOwnDeviceId()
		m.joins = msg.joins.GetJoinRequests()
	}
	m.rebuildRows()
	return m
}

// startTicking schedules the next countdown redraw while a countdown is on
// screen and no tick is already pending.
func (m *SecurityModel) startTicking() tea.Cmd {
	if m.ticking || !m.countdownShown() {
		return nil
	}
	m.ticking = true
	return m.tick()
}

func (m SecurityModel) countdownShown() bool {
	if m.state == securityApprove {
		return true
	}
	for _, row := range m.deviceRows {
		if row.join != nil {
			return true
		}
	}
	return false
}

// buildDeviceRows lists active roster devices, then join requests still
// waiting and not yet expired or dismissed.
func (m SecurityModel) buildDeviceRows(now time.Time) []deviceRow {
	var rows []deviceRow
	for _, device := range m.roster {
		if device.GetIsActive() {
			rows = append(rows, deviceRow{id: device.GetDeviceId(), name: m.deviceName(device)})
		}
	}
	for _, join := range m.joins {
		if join.GetState() == joinStatePending && join.GetExpiresAt().AsTime().After(now) && !m.dismissed[join.GetId()] {
			rows = append(rows, deviceRow{id: join.GetId(), name: joinRequesterName(join), join: join})
		}
	}
	return rows
}

func (m SecurityModel) deviceName(device *pb.RosterDevice) string {
	switch {
	case device.GetDeviceId() != "" && device.GetDeviceId() == m.ownDeviceID:
		return ownDeviceName
	case deviceroster.DisplayText(device.GetLabel()) != "":
		return deviceroster.DisplayText(device.GetLabel())
	case deviceroster.DisplayText(device.GetKind()) != "":
		return deviceroster.DisplayText(device.GetKind())
	}
	id := device.GetDeviceId()
	return id[:min(len(id), ui.ShortIDLen)]
}

// joinRequesterName is the label the requesting browser put in its signed
// join payload, made safe for the screen.
func joinRequesterName(join *pb.LocalDeviceJoinRequest) string {
	payload, err := deviceroster.DecodeJoinPayload(join.GetRequesterPayload())
	if err != nil {
		return joinFallbackName
	}
	if label := deviceroster.DisplayText(payload.Label); label != "" {
		return label
	}
	return joinFallbackName
}

// countdown is the time left on a join request as M:SS.
func countdown(join *pb.LocalDeviceJoinRequest, now time.Time) string {
	left := max(0, int(join.GetExpiresAt().AsTime().Sub(now).Seconds()))
	return fmt.Sprintf("%d:%02d", left/60, left%60)
}

// openApproval starts approving a join request: the daemon waits for the
// browser and then returns the code both screens must show. The cursor starts
// on Decide later, so approving takes a deliberate move after comparing.
func (m SecurityModel) openApproval(row deviceRow) (SecurityModel, tea.Cmd) {
	ctx, cancel := context.WithTimeout(m.ctx, joinApprovalTimeout)
	m.approval = joinApproval{join: row.join, name: row.name, phase: approvalWaiting, cursor: int(approveDecideLater), cancel: cancel}
	m.state = securityApprove
	client, id := m.devices, row.join.GetId()
	begin := func() tea.Msg {
		defer cancel()
		res, err := client.BeginDeviceJoinApproval(ctx, &pb.BeginDeviceJoinApprovalRequest{Id: id})
		return joinBeganMsg{id: id, code: res.GetCode(), err: err}
	}
	tick := m.startTicking()
	return m, tea.Batch(begin, tick)
}

func (m SecurityModel) approvalFor(id string, phase approvalPhase) bool {
	return m.state == securityApprove && m.approval.join.GetId() == id && m.approval.phase == phase
}

func (m SecurityModel) applyJoinBegan(msg joinBeganMsg) SecurityModel {
	if !m.approvalFor(msg.id, approvalWaiting) {
		return m
	}
	switch {
	case errors.Is(msg.err, context.DeadlineExceeded) || rpcerr.KindOf(msg.err) == rpcerr.DeadlineExceeded:
		m.approval.phase, m.approval.err = approvalFailed, errors.New("the browser did not respond in time; keep its Approve this browser page open and try again")
	case msg.err != nil:
		m.approval.phase, m.approval.err = approvalFailed, msg.err
	case !validJoinCode(msg.code):
		m.approval.phase, m.approval.err = approvalFailed, errors.New("the daemon returned an invalid comparison code")
	default:
		m.approval.phase, m.approval.code, m.approval.cursor = approvalCompare, msg.code, int(approveDecideLater)
	}
	return m
}

func validJoinCode(code string) bool {
	if len(code) != 6 {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (m SecurityModel) applyJoinConfirmed(msg joinConfirmedMsg) (SecurityModel, tea.Cmd) {
	if !m.approvalFor(msg.id, approvalConfirming) {
		return m, nil
	}
	if msg.err != nil {
		m.approval.phase, m.approval.err = approvalFailed, msg.err
		return m, nil
	}
	m.notice = "Approved " + m.approval.name + "."
	m.state = securityOverview
	return m, m.loadDevices()
}

func (m SecurityModel) updateApprove(msg tea.KeyMsg) (SecurityModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		return m.leaveApproval(), nil
	case "up", "k":
		m.approval.cursor = max(0, m.approval.cursor-1)
	case "down", "j":
		m.approval.cursor = min(int(approveOptionCount)-1, m.approval.cursor+1)
	case "enter":
		if m.approval.phase != approvalCompare {
			return m, nil
		}
		return m.chooseApproveOption(approveOption(m.approval.cursor))
	}
	return m, nil
}

func (m SecurityModel) chooseApproveOption(option approveOption) (SecurityModel, tea.Cmd) {
	switch option {
	case approveCodesMatch:
		m.approval.phase = approvalConfirming
		client, ctx, id := m.devices, m.ctx, m.approval.join.GetId()
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(ctx, devicesRPCTimeout)
			defer cancel()
			return joinConfirmedMsg{id: id, err: client.ConfirmDeviceJoinApproval(ctx, &pb.ConfirmDeviceJoinApprovalRequest{Id: id, ScannedPayload: ""})}
		}
	case approveDeny:
		// The daemon has no deny RPC; the request stays pending there until it
		// expires, so Deny only hides it here.
		if m.dismissed == nil {
			m.dismissed = map[string]bool{}
		}
		m.dismissed[m.approval.join.GetId()] = true
	default: // approveDecideLater leaves the request waiting.
	}
	return m.leaveApproval(), nil
}

// leaveApproval returns to the overview and stops a pending wait for the
// browser.
func (m SecurityModel) leaveApproval() SecurityModel {
	if m.approval.cancel != nil {
		m.approval.cancel()
	}
	m.approval = joinApproval{}
	m.state = securityOverview
	m.rebuildRows()
	return m
}

// firstDeviceRow is the overview index of the first Devices row, or -1.
func (m SecurityModel) firstDeviceRow() int {
	for i, row := range m.rows {
		if row.kind == securityRowDevice {
			return i
		}
	}
	return -1
}
