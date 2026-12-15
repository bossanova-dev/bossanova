package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/recoveryprompt"
	"github.com/recurser/boss/api/tui/ui"
	"github.com/recurser/boss/internal/recoveryflow"
)

// recoveryPromptRetryInterval is how long a needed prompt waits before trying
// again to open over a screen that was busy (typing, attached, another modal).
const recoveryPromptRetryInterval = 5 * time.Second

type recoveryCheckResultMsg struct{ needed bool }

type recoveryPromptRetryMsg struct{}

// checkRecoveryPhraseCmd asks the daemon once whether this person still needs a
// recovery phrase. It runs at startup and after a login, and stops for the run
// once the prompt has been shown: skipping it means "not now", and the next
// start of the TUI asks again.
func (a App) checkRecoveryPhraseCmd() tea.Cmd {
	if a.recoveryPromptShown {
		return nil
	}
	client, ok := a.client.(recoveryprompt.Client)
	if !ok || client == nil {
		return nil
	}
	base := a.ctx
	if base == nil {
		base = context.Background()
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(base, recoveryflow.ListTimeout)
		defer cancel()
		roster, err := client.ListRosterDevices(ctx)
		return recoveryCheckResultMsg{needed: err == nil && recoveryflow.Needed(roster)}
	}
}

func (a App) handleRecoveryCheckResult(msg recoveryCheckResultMsg) (App, tea.Cmd) {
	if !msg.needed || a.recoveryPromptShown {
		return a, nil
	}
	return a.openRecoveryPrompt()
}

func (a App) openRecoveryPrompt() (App, tea.Cmd) {
	client, ok := a.client.(recoveryprompt.Client)
	if a.recoveryPromptShown || !ok || client == nil {
		return a, nil
	}
	if !a.canOpenDeviceJoinPrompt() {
		return a, tea.Tick(recoveryPromptRetryInterval, func(time.Time) tea.Msg { return recoveryPromptRetryMsg{} })
	}
	a.recoveryPromptShown = true
	a.recoveryPrompt = recoveryprompt.NewModel(client, a.ctx, a.activeView)
	a.recoveryPrompt.SetWidth(a.width)
	a.activeView = ui.ViewRecoveryPrompt
	return a, a.recoveryPrompt.Init()
}

func (a App) handleRecoveryPromptClosed(msg ui.RecoveryPromptClosedMsg) (App, tea.Cmd) {
	if a.activeView != ui.ViewRecoveryPrompt {
		return a, nil
	}
	return a.returnFromPopUp(msg.ReturnView)
}

func (a App) updateRecoveryPrompt(msg tea.Msg) (App, tea.Cmd) {
	if recoveryprompt.IsAsyncMsg(msg) || isPopUpForegroundMsg(msg) {
		var cmd tea.Cmd
		a.recoveryPrompt, cmd = a.recoveryPrompt.Update(msg)
		return a, cmd
	}
	return a.updatePopUpBackground(a.recoveryPrompt.PreviousView(), msg)
}
