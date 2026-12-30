package home

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/recurser/boss/api/tui/ui"

	"github.com/recurser/bossalib/contract/cloud/freetier"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// machineLimitRecheck is how often Home asks again while this machine is
// refused, so the line clears by itself once a place is free or Cloud starts.
const machineLimitRecheck = 30 * time.Second

// authStateClient is the local daemon's account of its Cloud connection. A
// client that cannot answer has no machine to report on.
type authStateClient interface {
	GetAuthState(context.Context) (*pb.GetAuthStateResponse, error)
}

type machineLimitMsg struct {
	// maxDaemonCount is zero when this machine is not being refused.
	maxDaemonCount int32
	// holder names the machine that has the place, when the cloud said.
	holder string
}

// placeTaker lets this machine take the free plan's place.
type placeTaker interface {
	TakeFreePlace(context.Context) error
}

type placeTakenMsg struct{ err error }

// fetchMachineLimit reads whether the cloud is refusing this machine because the
// free plan's places are taken. An unreadable answer reports nothing.
func fetchMachineLimit(c Client, ctx context.Context) tea.Cmd {
	local, ok := c.(authStateClient)
	if !ok {
		return nil
	}
	return func() tea.Msg {
		state, err := local.GetAuthState(ctx)
		if err != nil || !state.GetIsOverDaemonLimit() {
			return machineLimitMsg{}
		}
		return machineLimitMsg{maxDaemonCount: max(state.GetMaxDaemonCount(), 1), holder: state.GetPlaceHolderHostname()}
	}
}

func (h Model) handleMachineLimit(msg machineLimitMsg) (Model, tea.Cmd) {
	h.refusal = msg
	h.Table.SetHeight(h.TableHeight())
	if msg.maxDaemonCount == 0 {
		return h, nil
	}
	return h, h.recheckMachineLimit()
}

func (h Model) recheckMachineLimit() tea.Cmd {
	recheck := fetchMachineLimit(h.Client, h.Ctx)
	if recheck == nil {
		return nil
	}
	return tea.Tick(machineLimitRecheck, func(time.Time) tea.Msg { return recheck() })
}

// refusedLine says why this machine is not connected, with the keys that work.
func (h Model) refusedLine() string {
	line := freetier.RefusedReason(h.refusal.maxDaemonCount, h.refusal.holder)
	_, canTake := h.Client.(placeTaker)
	// The upgrade banner has u while it is up.
	canStart := h.canOpenCloudSubscription() && !h.upgradeAvailable
	switch {
	case canTake && canStart:
		return line + " Type i to use this one instead, or u to start Cloud (" + freetier.CloudPrice + ")."
	case canTake:
		return line + " Type i to use this one instead."
	case canStart:
		return line + " Type u to start Cloud (" + freetier.CloudPrice + ")."
	default:
		return line
	}
}

// startTakingPlace connects this machine in place of the one that holds the
// free plan's place. The holder's agents keep running.
func (h Model) startTakingPlace() (Model, tea.Cmd) {
	taker, ok := h.Client.(placeTaker)
	if !ok || h.isTakingPlace {
		return h, nil
	}
	h.isTakingPlace = true
	ctx := h.Ctx
	return h, func() tea.Msg { return placeTakenMsg{err: taker.TakeFreePlace(ctx)} }
}

func (h Model) handlePlaceTaken(msg placeTakenMsg) (Model, tea.Cmd) {
	h.isTakingPlace = false
	if msg.err != nil {
		cmd := h.setStatus(ui.RPCStatusMessage("Could not use this computer instead", msg.err), statusFailure)
		h.Table.SetHeight(h.TableHeight())
		return h, cmd
	}
	h.refusal = machineLimitMsg{}
	cmd := h.setStatus("Your browser and phone show this computer now", statusOutcome)
	h.Table.SetHeight(h.TableHeight())
	return h, tea.Batch(cmd, h.recheckMachineLimit())
}
