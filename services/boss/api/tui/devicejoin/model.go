// Package devicejoin implements the TUI pop-up for approving or denying a
// pending device-join request without leaving the user's current screen.
package devicejoin

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

type Client interface {
	ListDeviceJoinRequests(context.Context) (*pb.ListLocalDeviceJoinRequestsResponse, error)
	BeginDeviceJoinApproval(context.Context, *pb.BeginDeviceJoinApprovalRequest) (*pb.BeginDeviceJoinApprovalResponse, error)
	ConfirmDeviceJoinApproval(context.Context, *pb.ConfirmDeviceJoinApprovalRequest) error
	DenyDeviceJoinRequest(context.Context, *pb.DenyDeviceJoinRequestRequest) error
}

type phase int

const (
	phasePrompt phase = iota
	phaseWaiting
	phaseReady
	phaseApproving
	phaseDenying
	phaseApproved
	phaseDenied
	phaseClaimed
	phaseFailed
)

type action int

const (
	actionPrimary action = iota
	actionDeny
	actionLater
	actionCount
)

const (
	beginApprovalTimeout = 2 * time.Minute
	actionRPCTimeout     = 10 * time.Second
)

type beginMsg struct {
	owner uint64
	id    string
	code  string
	err   error
}

type confirmMsg struct {
	owner uint64
	id    string
	err   error
}

type denyMsg struct {
	owner uint64
	id    string
	err   error
}

type tickMsg struct {
	owner uint64
}

// IsAsyncMsg reports whether msg is a background RPC or countdown tick
// message owned by the device-join pop-up model.
func IsAsyncMsg(msg tea.Msg) bool {
	switch msg.(type) {
	case beginMsg, confirmMsg, denyMsg, tickMsg:
		return true
	default:
		return false
	}
}

type cancelHolder struct {
	mu     sync.Mutex
	cancel context.CancelFunc
}

func (h *cancelHolder) set(cancel context.CancelFunc) {
	if h == nil {
		return
	}
	h.mu.Lock()
	prev := h.cancel
	h.cancel = cancel
	h.mu.Unlock()
	if prev != nil {
		prev()
	}
}

func (h *cancelHolder) run() {
	if h == nil {
		return
	}
	h.mu.Lock()
	cancel := h.cancel
	h.cancel = nil
	h.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

var modelIDs atomic.Uint64

type Model struct {
	client       Client
	ctx          context.Context
	id           uint64
	request      *pb.LocalDeviceJoinRequest
	previousView ui.View

	deviceLabel string
	deviceKind  deviceroster.DeviceKind
	phase       phase
	code        string
	cursor      int
	errText     string
	done        bool

	cancelHold *cancelHolder
	width      int
	now        func() time.Time
}

// NewModel builds a device-join approval pop-up for req, returning to
// previousView when dismissed. Focus starts on Later so a stray Enter on open
// never approves a device.
func NewModel(c Client, ctx context.Context, req *pb.LocalDeviceJoinRequest, previousView ui.View) Model {
	if ctx == nil {
		ctx = context.Background()
	}
	label, kind := ui.JoinDeviceInfo(req)
	initialPhase := phasePrompt
	errText := ""
	switch {
	case req == nil:
		initialPhase = phaseFailed
		errText = "Join request details are unavailable."
	case kind == deviceroster.DeviceKindHostedService:
		initialPhase = phaseReady
	case c == nil || req.GetId() == "":
		initialPhase = phaseFailed
		errText = "Local daemon is unavailable."
	}
	return Model{
		client:       c,
		ctx:          ctx,
		id:           modelIDs.Add(1),
		request:      req,
		previousView: previousView,
		deviceLabel:  label,
		deviceKind:   kind,
		phase:        initialPhase,
		cursor:       int(actionLater),
		errText:      errText,
		cancelHold:   &cancelHolder{},
		now:          time.Now,
	}
}

// Init begins the 1-second expiry countdown tick without claiming the request.
// BeginDeviceJoinApproval runs only after the user chooses Show code so an
// idle pop-up never claims a request before the user interacts with it.
func (m Model) Init() tea.Cmd {
	if m.done || m.request == nil {
		return nil
	}
	if m.shouldTick() {
		return m.tickCmd()
	}
	return nil
}

func (m Model) Update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		return m, nil
	case tickMsg:
		return m.handleTick(msg)
	case beginMsg:
		return m.handleBegin(msg), nil
	case confirmMsg:
		return m.handleConfirm(msg), nil
	case denyMsg:
		return m.handleDeny(msg), nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *Model) SetWidth(w int) { m.width = w }

func (m Model) Width() int { return m.width }

func (m Model) PreviousView() ui.View { return m.previousView }

func (m Model) RequestID() string { return m.request.GetId() }

func (m Model) TextEntryActive() bool { return false }

func (m Model) Done() bool { return m.done }

// Busy reports whether a Begin, Confirm, or Deny RPC is currently in flight.
func (m Model) Busy() bool {
	return m.phase == phaseWaiting || m.phase == phaseApproving || m.phase == phaseDenying
}

func (m Model) baseCtx() context.Context {
	if m.ctx != nil {
		return m.ctx
	}
	return context.Background()
}

func (m Model) currentTime() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m Model) isHostedService() bool {
	return m.deviceKind == deviceroster.DeviceKindHostedService
}

func (m Model) isTerminal() bool {
	switch m.phase {
	case phaseApproved, phaseDenied, phaseClaimed, phaseFailed:
		return true
	case phasePrompt, phaseWaiting, phaseReady, phaseApproving, phaseDenying:
		return false
	}
	return false
}

func (m Model) shouldTick() bool {
	if m.done || m.isTerminal() || m.request == nil || m.request.GetExpiresAt() == nil {
		return false
	}
	return m.request.GetExpiresAt().AsTime().After(m.currentTime())
}

func (m Model) beginCmd() tea.Cmd {
	reqCtx, cancel := context.WithTimeout(m.baseCtx(), beginApprovalTimeout)
	m.cancelHold.set(cancel)
	client, owner, id := m.client, m.id, m.request.GetId()
	return func() tea.Msg {
		defer cancel()
		res, err := client.BeginDeviceJoinApproval(reqCtx, &pb.BeginDeviceJoinApprovalRequest{Id: id})
		return beginMsg{owner: owner, id: id, code: res.GetCode(), err: err}
	}
}

func (m Model) confirmCmd() tea.Cmd {
	client, baseCtx, owner, id := m.client, m.baseCtx(), m.id, m.request.GetId()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(baseCtx, actionRPCTimeout)
		defer cancel()
		err := client.ConfirmDeviceJoinApproval(ctx, &pb.ConfirmDeviceJoinApprovalRequest{Id: id})
		return confirmMsg{owner: owner, id: id, err: err}
	}
}

func (m Model) denyCmd() tea.Cmd {
	client, baseCtx, owner, id := m.client, m.baseCtx(), m.id, m.request.GetId()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(baseCtx, actionRPCTimeout)
		defer cancel()
		err := client.DenyDeviceJoinRequest(ctx, &pb.DenyDeviceJoinRequestRequest{Id: id})
		return denyMsg{owner: owner, id: id, err: err}
	}
}

func (m Model) tickCmd() tea.Cmd {
	owner := m.id
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{owner: owner} })
}

func closeCmd(returnView ui.View) tea.Cmd {
	return func() tea.Msg {
		return ui.DeviceJoinClosedMsg{ReturnView: returnView}
	}
}

func openSecurityCmd(requestID string) tea.Cmd {
	return func() tea.Msg {
		return ui.SwitchViewMsg{View: ui.ViewSecurityAccess, JoinRequestID: requestID}
	}
}

func (m Model) closePopUp() (Model, tea.Cmd) {
	m.cancelHold.run()
	m.done = true
	return m, closeCmd(m.previousView)
}

func (m Model) handleTick(msg tickMsg) (Model, tea.Cmd) {
	if msg.owner != m.id || !m.shouldTick() {
		return m, nil
	}
	return m, m.tickCmd()
}

func (m Model) handleBegin(msg beginMsg) Model {
	if m.done || msg.owner != m.id || msg.id != m.request.GetId() || m.phase != phaseWaiting {
		return m
	}
	switch {
	case msg.err != nil:
		return m.applyRPCError(msg.err, "The other device did not respond in time. Try again from Settings › Security & access.")
	case !ui.ValidJoinCode(msg.code):
		m.phase = phaseFailed
		m.errText = "The daemon returned an invalid comparison code."
		return m
	default:
		m.phase = phaseReady
		m.code = msg.code
		m.cursor = int(actionLater)
		return m
	}
}

func (m Model) handleConfirm(msg confirmMsg) Model {
	if m.done || msg.owner != m.id || msg.id != m.request.GetId() || m.phase != phaseApproving {
		return m
	}
	if msg.err != nil {
		return m.applyRPCError(msg.err, "Approving timed out. Check Settings › Security & access.")
	}
	m.phase = phaseApproved
	return m
}

func (m Model) handleDeny(msg denyMsg) Model {
	if m.done || msg.owner != m.id || msg.id != m.request.GetId() || m.phase != phaseDenying {
		return m
	}
	if msg.err != nil {
		return m.applyRPCError(msg.err, "Denying timed out. Check Settings › Security & access.")
	}
	m.phase = phaseDenied
	return m
}

func (m Model) applyRPCError(err error, timeoutMessage string) Model {
	switch {
	case ui.IsJoinClaimedError(err):
		m.phase = phaseClaimed
		m.errText = ""
	case isTimeoutErr(err):
		m.phase = phaseFailed
		m.errText = timeoutMessage
	default:
		m.phase = phaseFailed
		m.errText = ui.RPCErrorMessage(err)
	}
	return m
}

func isTimeoutErr(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || rpcerr.KindOf(err) == rpcerr.DeadlineExceeded
}

func (m Model) handleKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	if m.done {
		return m, nil
	}
	key := msg.String()
	if m.request == nil || m.isTerminal() {
		if key == "enter" || key == "esc" {
			return m.closePopUp()
		}
		return m, nil
	}
	if m.phase == phaseApproving || m.phase == phaseDenying {
		return m, nil
	}
	switch key {
	case "esc":
		return m.closePopUp()
	case "left", "h", "shift+tab", "up", "k":
		m.cursor = max(0, m.cursor-1)
		return m, nil
	case "right", "l", "tab", "down", "j":
		m.cursor = min(int(actionCount)-1, m.cursor+1)
		return m, nil
	case "enter":
		return m.activateFocusedAction()
	}
	return m, nil
}

func (m Model) activateFocusedAction() (Model, tea.Cmd) {
	switch action(m.cursor) {
	case actionPrimary:
		return m.activatePrimaryAction()
	case actionDeny:
		m.cancelHold.run()
		if m.client == nil {
			m.phase = phaseFailed
			m.errText = "Local daemon is unavailable."
			return m, nil
		}
		m.phase = phaseDenying
		return m, m.denyCmd()
	case actionLater:
		return m.closePopUp()
	case actionCount:
		return m, nil
	}
	return m, nil
}

func (m Model) activatePrimaryAction() (Model, tea.Cmd) {
	if m.isHostedService() {
		m.cancelHold.run()
		m.done = true
		return m, openSecurityCmd(m.request.GetId())
	}
	switch m.phase {
	case phasePrompt:
		if m.client == nil || m.request.GetId() == "" {
			m.phase = phaseFailed
			m.errText = "Local daemon is unavailable."
			return m, nil
		}
		m.phase = phaseWaiting
		return m, m.beginCmd()
	case phaseReady:
		if m.client == nil {
			m.phase = phaseFailed
			m.errText = "Local daemon is unavailable."
			return m, nil
		}
		m.phase = phaseApproving
		return m, m.confirmCmd()
	case phaseWaiting, phaseApproving, phaseDenying, phaseApproved, phaseDenied, phaseClaimed, phaseFailed:
		return m, nil
	}
	return m, nil
}

func (m Model) approvedMessage() string {
	if !m.request.GetIsOtherUser() {
		return "Approved."
	}
	if name := ui.FormatJoinRequester(m.request); name != "" {
		return fmt.Sprintf("Approved. %s's device joins once one of their computers is online.", name)
	}
	return "Approved. Their device joins once one of their computers is online."
}

func (m Model) failedMessage() string {
	if m.errText != "" {
		return m.errText
	}
	return "Could not process this request."
}
