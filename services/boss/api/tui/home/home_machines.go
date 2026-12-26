// Names for the machines the home board groups by. Sessions carry only a
// daemon id, and only a cloud connection lists daemons.

package home

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/recurser/boss/api/tui/ui"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

// machineNamesInterval throttles rereading the fleet for a machine that has no
// name yet.
const machineNamesInterval = time.Minute

// fleetLister is the optional capability of a client that can name machines.
type fleetLister interface {
	ListFleet(ctx context.Context, organizationID string) ([]*pb.DaemonInfo, []*pb.DaemonRef, error)
}

type machineNamesMsg struct {
	generation uint64
	names      map[string]string
}

// fetchMachineNames reads the fleet when the board is grouped by machine and a
// session's machine has no name.
func (h *Model) fetchMachineNames() tea.Cmd {
	lister, ok := h.Client.(fleetLister)
	if !ok || h.Settings.HomeGrouping() != config.GroupByMachine || h.currentTime().Sub(h.machinesFetchedAt) < machineNamesInterval {
		return nil
	}
	unnamed := false
	for _, sess := range h.Sessions {
		unnamed = unnamed || sess.GetDaemonId() != "" && h.MachineNames[sess.GetDaemonId()] == ""
	}
	if !unnamed {
		return nil
	}
	h.machinesFetchedAt = h.currentTime()
	ctx, generation := h.Ctx, h.Generation
	return func() tea.Msg {
		own, peers, err := lister.ListFleet(ctx, "")
		if err != nil {
			return machineNamesMsg{generation: generation}
		}
		names := make(map[string]string, len(own)+len(peers))
		for _, ref := range peers {
			names[ref.GetDaemonId()] = ref.GetHostname()
		}
		for _, daemon := range own {
			names[daemon.GetDaemonId()] = daemon.GetHostname()
		}
		return machineNamesMsg{generation: generation, names: names}
	}
}

func (h Model) handleMachineNames(msg machineNamesMsg) Model {
	if msg.generation != h.Generation || len(msg.names) == 0 {
		return h
	}
	selected := h.selection()
	h.MachineNames = msg.names
	h.BuildTableRows()
	h.restoreSelection(selected)
	return h
}

// machineLabel names a machine group. A session read from this machine's own
// daemon carries no daemon id.
func (h Model) machineLabel(daemonID string) string {
	if name := h.MachineNames[daemonID]; name != "" {
		return name
	}
	if daemonID == "" {
		return "This machine"
	}
	return "Machine " + daemonID[:min(len(daemonID), ui.ShortIDLen)]
}
