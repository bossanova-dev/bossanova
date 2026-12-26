package home

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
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
}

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
		return machineLimitMsg{maxDaemonCount: max(state.GetMaxDaemonCount(), 1)}
	}
}

func (h Model) handleMachineLimit(msg machineLimitMsg) (Model, tea.Cmd) {
	h.refusedMaxDaemonCount = msg.maxDaemonCount
	h.Table.SetHeight(h.TableHeight())
	if msg.maxDaemonCount == 0 {
		return h, nil
	}
	recheck := fetchMachineLimit(h.Client, h.Ctx)
	return h, tea.Tick(machineLimitRecheck, func(time.Time) tea.Msg { return recheck() })
}
