package freetier

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// Machine is one machine the caller can remove with RemoveDaemon.
type Machine struct {
	ID   string
	Name string
}

// Label names the machine to a person.
func (m Machine) Label() string {
	return cmp.Or(m.Name, m.ID)
}

// MachineList is the caller's machines as far as they could be read.
type MachineList struct {
	Machines []Machine
	// Unread says which of the two reads failed; nil when both answered.
	Unread error
}

// ReadMachines merges the two reads that name the caller's machines. One that
// failed leaves the other's machines removable, so only both failing is an
// error.
func ReadMachines(
	registered []*pb.OrganizationDaemon, registeredErr error,
	connected []*pb.DaemonInfo, connectedErr error,
) (MachineList, error) {
	if registeredErr != nil && connectedErr != nil {
		return MachineList{}, fmt.Errorf("list your machines: %w; %w", registeredErr, connectedErr)
	}
	list := MachineList{Machines: Machines(registered, connected)}
	switch {
	case registeredErr != nil:
		list.Unread = fmt.Errorf("part of your machine list could not be read (offline machines): %w", registeredErr)
	case connectedErr != nil:
		list.Unread = fmt.Errorf("part of your machine list could not be read (connected machines): %w", connectedErr)
	}
	return list, nil
}

// Find is FindMachine over the list. A machine it cannot settle on may be in
// the part that was not read, so the error says so.
func (l MachineList) Find(ref string) (Machine, error) {
	machine, err := FindMachine(l.Machines, ref)
	switch {
	case err == nil || l.Unread == nil:
		return machine, err
	case len(l.Machines) == 0:
		return Machine{}, fmt.Errorf("cannot find %q: %w", ref, l.Unread)
	default:
		return Machine{}, fmt.Errorf("%w; %w", err, l.Unread)
	}
}

// Machines merges the caller's machines registered to the organization, which
// include the offline ones, with the ones connected now.
func Machines(registered []*pb.OrganizationDaemon, connected []*pb.DaemonInfo) []Machine {
	var machines []Machine
	seen := map[string]bool{}
	add := func(id, name string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		machines = append(machines, Machine{ID: id, Name: name})
	}
	for _, d := range registered {
		add(d.GetDaemonId(), d.GetHostname())
	}
	for _, d := range connected {
		add(d.GetDaemonId(), d.GetHostname())
	}
	slices.SortFunc(machines, func(a, b Machine) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return machines
}

// FindMachine resolves ref, a machine id or name, to exactly one machine. It
// never guesses: a name two machines share must be given as an id.
func FindMachine(machines []Machine, ref string) (Machine, error) {
	var named []Machine
	for _, m := range machines {
		if m.ID == ref {
			return m, nil
		}
		if strings.EqualFold(m.Name, ref) {
			named = append(named, m)
		}
	}
	switch {
	case len(named) == 1:
		return named[0], nil
	case len(named) > 1:
		return Machine{}, fmt.Errorf("%d machines are named %q; use an id: %s", len(named), ref, describe(named))
	case len(machines) == 0:
		return Machine{}, errors.New("your account has no machines to remove")
	default:
		return Machine{}, fmt.Errorf("no machine %q; your machines are: %s", ref, describe(machines))
	}
}

func describe(machines []Machine) string {
	out := make([]string, len(machines))
	for i, m := range machines {
		out[i] = fmt.Sprintf("%s (%s)", m.Label(), m.ID)
	}
	return strings.Join(out, ", ")
}
