package tui

import (
	"context"
	"maps"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/devicejoin"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const (
	deviceJoinPollInterval = 5 * time.Second
	deviceJoinPollTimeout  = 5 * time.Second
	deviceJoinStatePending = "pending"
)

type deviceJoinPollTickMsg struct{}

type deviceJoinPollResultMsg struct {
	requests []*pb.LocalDeviceJoinRequest
	err      error
	// approval is nil when this tick did not read the roster.
	approval *approvalWaitResult
}

func (a App) startDeviceJoinPoll() tea.Cmd {
	if a.deviceJoinPollStopped {
		return nil
	}
	if _, ok := a.client.(devicejoin.Client); !ok {
		return nil
	}
	return a.deviceJoinTickCmd()
}

func (a App) deviceJoinTickCmd() tea.Cmd {
	return tea.Tick(deviceJoinPollInterval, func(time.Time) tea.Msg {
		return deviceJoinPollTickMsg{}
	})
}

func fetchDeviceJoinRequestsCmd(baseCtx context.Context, client devicejoin.Client, roster approvalWaitClient) tea.Cmd {
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(baseCtx, deviceJoinPollTimeout)
		defer cancel()
		res, err := client.ListDeviceJoinRequests(ctx)
		return deviceJoinPollResultMsg{
			requests: res.GetJoinRequests(),
			err:      err,
			approval: fetchApprovalWait(baseCtx, roster),
		}
	}
}

func (a App) handleDeviceJoinPollTick() (App, tea.Cmd) {
	if a.deviceJoinPollStopped {
		return a, nil
	}
	client, ok := a.client.(devicejoin.Client)
	if !ok || client == nil {
		return a, nil
	}
	if a.activeView == ui.ViewAttach || a.activeView == ui.ViewDeviceJoinPrompt || a.activeView == ui.ViewRecoveryPrompt {
		return a, a.deviceJoinTickCmd()
	}
	var roster approvalWaitClient
	if rc, ok := a.client.(approvalWaitClient); ok && !a.approvalWaitPollStopped {
		roster = rc
	}
	return a, fetchDeviceJoinRequestsCmd(a.ctx, client, roster)
}

func (a App) handleDeviceJoinPollResult(msg deviceJoinPollResultMsg) (App, tea.Cmd) {
	a = a.applyApprovalWait(msg.approval)
	if rpcerr.KindOf(msg.err) == rpcerr.Unimplemented {
		a.deviceJoinPollStopped = true
		return a, nil
	}
	nextTick := a.deviceJoinTickCmd()
	if msg.err != nil {
		return a, nextTick
	}
	client, ok := a.client.(devicejoin.Client)
	if !ok || client == nil || !a.canOpenDeviceJoinPrompt() {
		return a, nextTick
	}
	req := pickNextDeviceJoinRequest(msg.requests, a.shownDeviceJoins, time.Now())
	if req == nil {
		return a, nextTick
	}
	shown := make(map[string]bool, len(a.shownDeviceJoins)+1)
	maps.Copy(shown, a.shownDeviceJoins)
	shown[req.GetId()] = true
	a.shownDeviceJoins = shown

	a.deviceJoin = devicejoin.NewModel(client, a.ctx, req, a.activeView)
	a.deviceJoin.SetWidth(a.width)
	a.activeView = ui.ViewDeviceJoinPrompt
	return a, tea.Batch(a.deviceJoin.Init(), nextTick)
}

func (a App) handleDeviceJoinClosed(msg ui.DeviceJoinClosedMsg) (App, tea.Cmd) {
	if a.activeView != ui.ViewDeviceJoinPrompt {
		return a, nil
	}
	returnView := msg.ReturnView
	if returnView == 0 && a.deviceJoin.PreviousView() != 0 {
		returnView = a.deviceJoin.PreviousView()
	}
	return a.returnFromPopUp(returnView)
}

// returnFromPopUp restores the screen a pop-up (device join or recovery
// phrase) opened over, finishing any chat-picker or trash hand-off that
// completed while it was open.
func (a App) returnFromPopUp(returnView ui.View) (App, tea.Cmd) {
	if returnView == ui.ViewChatPicker && (a.chatPicker.Cancelled() || a.chatPicker.Archived()) {
		return a.finishChatPicker()
	}
	if returnView == ui.ViewTrash {
		if sessionID := a.trash.RestoredSessionID(); sessionID != "" {
			a.chatPicker = a.newChatPickerModel(sessionID, "")
			a.activeView = ui.ViewChatPicker
			return a, a.chatPicker.Init()
		}
	}
	if returnView == ui.ViewChatTrash {
		if chatID := a.chatTrash.RestoredChatID(); chatID != "" {
			a.chatPicker = a.newChatPickerModel(a.chatTrash.SessionID(), chatID)
			a.activeView = ui.ViewChatPicker
			return a, a.chatPicker.Init()
		}
	}
	a.activeView = returnView
	if a.activeView == ui.ViewSecurityAccess {
		return a, a.securityAccess.RefreshDevices()
	}
	return a, resumeTickCmd(a.activeView)
}

func (a App) updateDeviceJoin(msg tea.Msg) (App, tea.Cmd) {
	if devicejoin.IsAsyncMsg(msg) || isPopUpForegroundMsg(msg) {
		var cmd tea.Cmd
		a.deviceJoin, cmd = a.deviceJoin.Update(msg)
		return a, cmd
	}
	return a.updatePopUpBackground(a.deviceJoin.PreviousView(), msg)
}

// isPopUpForegroundMsg reports whether msg is input or sizing that belongs to
// the open pop-up rather than the screen behind it.
func isPopUpForegroundMsg(msg tea.Msg) bool {
	switch msg.(type) {
	case tea.KeyMsg, tea.MouseMsg, tea.PasteMsg, tea.WindowSizeMsg, tea.FocusMsg, tea.BlurMsg:
		return true
	}
	return false
}

// updatePopUpBackground keeps the screen behind a pop-up current while the
// pop-up has focus.
func (a App) updatePopUpBackground(previous ui.View, msg tea.Msg) (App, tea.Cmd) {
	switch previous {
	case ui.ViewHome:
		if _, isHomeTick := msg.(tickMsg); isHomeTick {
			return a, nil
		}
		cmd := updateSub(&a.home, msg)
		a.userSettings = a.home.Settings
		return a, cmd
	case ui.ViewChatPicker:
		return a, updateSub(&a.chatPicker, msg)
	case ui.ViewReviewQueue:
		var cmd tea.Cmd
		a.reviewQueue, cmd = a.reviewQueue.Update(msg)
		return a, cmd
	case ui.ViewTrash:
		return a, updateSub(&a.trash, msg)
	case ui.ViewChatTrash:
		return a, updateSub(&a.chatTrash, msg)
	case ui.ViewRepoList:
		return a, updateSub(&a.repoList, msg)
	case ui.ViewRepoSettings:
		return a, updateSub(&a.repoSettings, msg)
	case ui.ViewSessionSettings:
		return a, updateSub(&a.sessionSettings, msg)
	case ui.ViewSettings:
		return a, updateSub(&a.settings, msg)
	case ui.ViewGeneralSettings:
		return a, updateSub(&a.generalSettings, msg)
	case ui.ViewSecurityAccess:
		return a, updateSub(&a.securityAccess, msg)
	case ui.ViewAddAgent:
		return a, updateSub(&a.addAgent, msg)
	case ui.ViewCron:
		return a, updateSub(&a.cronList, msg)
	case ui.ViewAgentAccounts:
		return a, updateSub(&a.accountsList, msg)
	case ui.ViewAttach,
		ui.ViewDeviceJoinPrompt,
		ui.ViewRecoveryPrompt,
		ui.ViewBugReport,
		ui.ViewOnboarding,
		ui.ViewLogin,
		ui.ViewNewSession,
		ui.ViewRepoAdd,
		ui.ViewRepoSetup,
		ui.ViewCronForm,
		ui.ViewAgentAccountEdit,
		ui.ViewAgentAccountRegister:
		return a, nil
	}
	return a, nil
}

func (a *App) canOpenDeviceJoinPrompt() bool {
	switch a.activeView {
	case ui.ViewAttach,
		ui.ViewDeviceJoinPrompt,
		ui.ViewRecoveryPrompt,
		ui.ViewBugReport,
		ui.ViewOnboarding,
		ui.ViewLogin,
		ui.ViewNewSession,
		ui.ViewRepoAdd,
		ui.ViewRepoSetup,
		ui.ViewCronForm,
		ui.ViewAddAgent,
		ui.ViewAgentAccountEdit,
		ui.ViewAgentAccountRegister:
		return false
	case ui.ViewHome:
		return !a.home.TextEntryActive() &&
			!a.home.Upgrading &&
			!a.home.Restarting &&
			!a.home.RestartPrompt &&
			!a.home.Confirm.Active &&
			!a.home.AttentionAction.Active()
	case ui.ViewChatPicker:
		return !a.chatPicker.TextEntryActive() && !a.chatPicker.ModalOrBusy()
	case ui.ViewReviewQueue:
		return !a.reviewQueue.TextEntryActive() && !a.reviewQueue.ModalOrBusy()
	case ui.ViewTrash:
		return !a.trash.TextEntryActive() && !a.trash.ModalOrBusy()
	case ui.ViewRepoSettings:
		return !a.repoSettings.TextEntryActive() && !a.repoSettings.ModalOrBusy()
	case ui.ViewSessionSettings:
		return !a.sessionSettings.TextEntryActive()
	case ui.ViewGeneralSettings:
		return !a.generalSettings.TextEntryActive() && !a.generalSettings.ModalOrBusy()
	case ui.ViewSecurityAccess:
		return !a.securityAccess.InSubScreen() && !a.securityAccess.DevicesLoading()
	case ui.ViewRepoList:
		return !a.repoList.ModalOrBusy()
	case ui.ViewChatTrash:
		return !a.chatTrash.ModalOrBusy()
	case ui.ViewCron:
		return !a.cronList.ConfirmActive()
	case ui.ViewAgentAccounts:
		return !a.accountsList.ConfirmActive()
	case ui.ViewSettings:
		return true
	}
	return false
}

func pickNextDeviceJoinRequest(requests []*pb.LocalDeviceJoinRequest, shown map[string]bool, now time.Time) *pb.LocalDeviceJoinRequest {
	live := liveDeviceJoinRequests(requests, now)
	var best *pb.LocalDeviceJoinRequest
	for _, req := range live {
		if shown[req.GetId()] || superseded(req, live) {
			continue
		}
		if best == nil || req.GetExpiresAt().AsTime().Before(best.GetExpiresAt().AsTime()) {
			best = req
		}
	}
	return best
}

func liveDeviceJoinRequests(requests []*pb.LocalDeviceJoinRequest, now time.Time) []*pb.LocalDeviceJoinRequest {
	live := make([]*pb.LocalDeviceJoinRequest, 0, len(requests))
	for _, req := range requests {
		if req.GetId() == "" || req.GetState() != deviceJoinStatePending || req.GetExpiresAt() == nil {
			continue
		}
		if req.GetExpiresAt().AsTime().After(now) {
			live = append(live, req)
		}
	}
	return live
}

// superseded reports whether the same device asked again after req. A device
// that asks again (a retried or reloaded page) keeps its signing key and
// watches only its newest request, so an earlier one has nobody to compare
// a code with.
func superseded(req *pb.LocalDeviceJoinRequest, live []*pb.LocalDeviceJoinRequest) bool {
	key := joinRequesterKey(req)
	if key == "" {
		return false
	}
	for _, other := range live {
		if other.GetId() != req.GetId() && joinRequesterKey(other) == key &&
			other.GetExpiresAt().AsTime().After(req.GetExpiresAt().AsTime()) {
			return true
		}
	}
	return false
}

func joinRequesterKey(req *pb.LocalDeviceJoinRequest) string {
	payload, err := deviceroster.DecodeJoinPayload(req.GetRequesterPayload())
	if err != nil {
		return ""
	}
	return string(payload.SigningPub)
}
