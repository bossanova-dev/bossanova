package settings

import (
	"context"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

// securityState is the one screen the Security & access model shows.
type securityState int

const (
	securityOverview securityState = iota
	securityPickMachine
	securityRepos
	securityPickRepo
	securityFix
	securityConfirmFull
	securityConfirmPublic
	securityApprove
	securityPickEncryption
)

type securityRowKind int

const (
	securityRowMachine securityRowKind = iota
	securityRowEncryption
	securityRowRepo
	securityRowDevice
)

// securityRow is one selectable overview row; repo indexes m.repos and
// device indexes m.deviceRows.
type securityRow struct {
	kind   securityRowKind
	repo   int
	device int
}

// securityEdit is the change a picker or confirmation is about to write.
// A nil repos edits this computer's level.
type securityEdit struct {
	repos []int
	mode  string
	back  securityState
}

// SecurityModel is Settings › Security & access: what the cloud can do on
// this computer and on each registered repo. Its parent is always the
// Settings hub, so it carries no returnView slot.
type SecurityModel struct {
	client  RepoCloudClient
	devices DevicesClient
	ctx     context.Context
	id      uint64

	settings config.Settings
	repos    []*pb.RepoCloudControl
	// marked holds the registered repositories by checkout path, for their marks.
	marked map[string]*pb.Repo
	rows   []securityRow

	state      securityState
	cursor     int
	repoCursor int
	fixCursor  int
	fixRepo    int
	// encryptionCursor is the focused option in the encryption required picker.
	encryptionCursor int
	picker           ui.CloudAccessPicker
	edit             securityEdit

	devicesStatus devicesStatus
	devicesErr    error
	roster        []*pb.RosterDevice
	ownDeviceID   string
	// resetNotice says the account's roster was reset past this daemon's pin
	// and how to trust it; empty when nothing is pending.
	resetNotice         string
	joins               []*pb.LocalDeviceJoinRequest
	dismissed           map[string]bool
	deviceRows          []deviceRow
	pendingJoinSelectID string
	approval            joinApproval
	ticking             bool
	notice              string

	cancel bool
	err    error
	width  int
}

// NewSecurityModel reads the local settings and, through a non-nil client,
// the registered repos' identities. A client that is also a DevicesClient
// fills the Devices section once Init's load returns.
func NewSecurityModel(c RepoCloudClient, ctx context.Context) SecurityModel {
	s, err := config.Load()
	m := SecurityModel{client: c, ctx: ctx, settings: s, err: err, id: securityModelIDs.Add(1)}
	if devices, ok := c.(DevicesClient); ok {
		m.devices, m.devicesStatus = devices, devicesLoading
	}
	m.loadRepos()
	m.rebuildRows()
	return m
}

func (m SecurityModel) Init() tea.Cmd {
	return m.RefreshDevices()
}

// RefreshDevices reloads the device roster and pending join requests from the
// daemon without clearing the current overview rows while the load runs.
func (m SecurityModel) RefreshDevices() tea.Cmd {
	if m.devices == nil {
		return nil
	}
	return m.loadDevices()
}

// Cancelled reports whether the user left Security & access.
func (m SecurityModel) Cancelled() bool { return m.cancel }

// InSubScreen reports whether Security & access is currently inside a picker,
// confirmation, approval, or sub-list rather than its overview screen.
func (m SecurityModel) InSubScreen() bool { return m.state != securityOverview }

// DevicesLoading reports whether the initial or refresh Devices load is still
// in flight.
func (m SecurityModel) DevicesLoading() bool { return m.devicesStatus == devicesLoading }

// SelectJoinRequest focuses the pending join request with the given ID once
// the device list has loaded (or immediately if it is already loaded).
func (m *SecurityModel) SelectJoinRequest(id string) {
	m.pendingJoinSelectID = id
	m.applyPendingJoinSelection()
}

func (m *SecurityModel) applyPendingJoinSelection() {
	if m.pendingJoinSelectID == "" {
		return
	}
	for i, row := range m.rows {
		if row.kind == securityRowDevice && m.deviceRows[row.device].id == m.pendingJoinSelectID {
			m.cursor = i
			m.pendingJoinSelectID = ""
			return
		}
	}
}

// securityRowKey identifies an overview row across rebuilds: a fixed row by
// kind, a repo by its index, a device by its roster or join id.
type securityRowKey struct {
	kind securityRowKind
	id   string
}

func (m SecurityModel) rowKey(row securityRow) securityRowKey {
	switch row.kind {
	case securityRowRepo:
		return securityRowKey{kind: row.kind, id: strconv.Itoa(row.repo)}
	case securityRowDevice:
		return securityRowKey{kind: row.kind, id: m.deviceRows[row.device].id}
	default:
		return securityRowKey{kind: row.kind}
	}
}

// rebuildRows lists the rows again and keeps the cursor on the row it was on,
// so a join request expiring above it does not move the focus.
func (m *SecurityModel) rebuildRows() {
	var focused securityRowKey
	hadFocus := m.cursor >= 0 && m.cursor < len(m.rows)
	if hadFocus {
		focused = m.rowKey(m.rows[m.cursor])
	}
	m.rows = []securityRow{{kind: securityRowMachine}, {kind: securityRowEncryption}}
	for i := range m.repos {
		if m.hasOwnAccess(i) {
			m.rows = append(m.rows, securityRow{kind: securityRowRepo, repo: i})
		}
	}
	m.deviceRows = m.buildDeviceRows(time.Now())
	for i := range m.deviceRows {
		m.rows = append(m.rows, securityRow{kind: securityRowDevice, device: i})
	}
	m.cursor = min(m.cursor, len(m.rows)-1)
	for i, row := range m.rows {
		if hadFocus && m.rowKey(row) == focused {
			m.cursor = i
		}
	}
}

func (m SecurityModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if next, cmd, handled := m.updateDevicesMsg(msg); handled {
		return next, cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
	case tea.KeyMsg:
		m.notice = ""
		switch m.state {
		case securityOverview:
			return m.updateOverview(msg)
		case securityApprove:
			return m.updateApprove(msg)
		case securityPickEncryption:
			m = m.updatePickEncryption(msg)
		case securityPickMachine, securityPickRepo:
			m = m.updatePicker(msg)
		case securityRepos:
			m = m.updateRepos(msg)
		case securityFix:
			m = m.updateFix(msg)
		case securityConfirmFull:
			m = m.updateConfirmFull(msg)
		case securityConfirmPublic:
			m = m.updateConfirmPublic(msg)
		}
	}
	return m, nil
}

func (m SecurityModel) updateOverview(msg tea.KeyMsg) (SecurityModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.cancel = true
	case "up", "k":
		m.cursor = max(0, m.cursor-1)
	case "down", "j":
		m.cursor = min(len(m.rows)-1, m.cursor+1)
	case "r":
		m.state = securityRepos
	case "d":
		if first := m.firstDeviceRow(); first >= 0 {
			m.cursor = first
		}
	case "enter":
		if m.cursor < 0 || m.cursor >= len(m.rows) {
			return m, nil
		}
		return m.activateRow(m.rows[m.cursor])
	}
	return m, nil
}

func (m SecurityModel) activateRow(row securityRow) (SecurityModel, tea.Cmd) {
	switch row.kind {
	case securityRowMachine:
		m.picker = ui.NewCloudAccessPicker("What can the cloud do on this computer?", string(config.MachineCloudControl(m.settings)), "")
		m.picker.Note = m.machinePickerNote()
		m.edit = securityEdit{back: securityOverview}
		m.state = securityPickMachine
	case securityRowEncryption:
		return m.openEncryptionPicker(), nil
	case securityRowRepo:
		if config.HasUnverifiedRepoGrant(m.settings, repoCloudIdentity(m.repos[row.repo])) {
			return m.openFix(row.repo), nil
		}
		return m.openRepoPicker([]int{row.repo}, securityOverview), nil
	case securityRowDevice:
		if device := m.deviceRows[row.device]; device.join != nil {
			return m.openApproval(device)
		}
	}
	return m, nil
}

func (m SecurityModel) updatePicker(msg tea.KeyMsg) SecurityModel {
	picker, mode, chosen := m.picker.Update(msg)
	m.picker = picker
	switch {
	case chosen:
		m.edit.mode = mode
		m = m.saveOrConfirm(m.edit)
	case !picker.Open:
		m.state = m.edit.back
	}
	return m
}

// saveOrConfirm saves the edit's mode, asking first when the result is Full
// access, whether chosen outright or inherited from this computer.
func (m SecurityModel) saveOrConfirm(edit securityEdit) SecurityModel {
	if ui.CloudAccessGrantsFull(edit.mode, config.MachineCloudControl(m.settings)) {
		m.edit, m.state = edit, securityConfirmFull
		return m
	}
	return m.save(edit, edit.mode)
}

func (m SecurityModel) updateConfirmFull(msg tea.KeyMsg) SecurityModel {
	switch msg.String() {
	case "y", "Y", "enter":
		m = m.save(m.edit, m.edit.mode)
	case "n", "N", "esc":
		m.state = m.edit.back
	}
	return m
}

// save writes mode to the edit's target, rolling back the in-memory settings
// when any repo refuses it or the file cannot be written, then returns to the
// screen the edit started from.
func (m SecurityModel) save(edit securityEdit, mode string) SecurityModel {
	return m.persist(edit.back, func(s *config.Settings) error { return m.applyEdit(s, edit, mode) })
}

// persist reloads the settings file, applies change to that copy and writes
// it back, then shows back. A file that cannot be read is never overwritten,
// and a change made elsewhere since this screen opened survives the save. The
// shown settings change only when the write succeeds.
func (m SecurityModel) persist(back securityState, change func(*config.Settings) error) SecurityModel {
	m.state = back
	fresh, err := config.Load()
	if err == nil {
		err = change(&fresh)
	}
	if err == nil {
		err = config.Save(fresh)
	}
	if err != nil {
		m.err = err
		return m
	}
	m.settings, m.err = fresh, nil
	m.rebuildRows()
	return m
}

func (m SecurityModel) applyEdit(s *config.Settings, edit securityEdit, mode string) error {
	if edit.repos == nil {
		s.CloudControl = mode
		return nil
	}
	for _, index := range edit.repos {
		if err := m.setRepoMode(s, index, mode); err != nil {
			return err
		}
	}
	return nil
}
