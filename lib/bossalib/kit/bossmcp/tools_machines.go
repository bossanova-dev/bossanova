package bossmcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/recurser/bossalib/contract/cloud/freetier"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// MachineBackend is the optional, hosted-only backend for the machines on the
// caller's account. Like TriggerBackend it needs to reach bosso as the caller,
// so it is not part of Backend and is discovered by type assertion.
type MachineBackend interface {
	GetCloudAccessStatus(ctx context.Context) (*pb.CloudAccessStatus, error)
	ListDaemons(ctx context.Context, organizationID string) ([]*pb.DaemonInfo, error)
	RemoveDaemon(ctx context.Context, daemonID string) error
}

// RemoveDaemonArgs is the typed argument struct for remove_daemon.
type RemoveDaemonArgs struct {
	Machine string `json:"machine" jsonschema:"machine name or id"`
	Confirm bool   `json:"confirm,omitempty" jsonschema:"must be true to remove"`
}

func registerMachineWriteTools(server *mcp.Server, backend MachineBackend, opts Options) {
	addTool(server, opts, &mcp.Tool{
		Name:        "remove_daemon",
		Description: "Remove a machine from your account, freeing its Free plan place. Destructive — requires confirm:true.",
		Annotations: destructiveAnnotations(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args RemoveDaemonArgs) (*mcp.CallToolResult, any, error) {
		if r := requireConfirm(args.Confirm, "remove_daemon"); r != nil {
			return r, nil, nil
		}
		removed, err := removeMachine(ctx, backend, args.Machine)
		if err != nil {
			return errorResult(err), nil, nil
		}
		r, err := jsonResult(removed)
		return r, nil, err
	})
}

// removedMachine is remove_daemon's result.
type removedMachine struct {
	ID   string `json:"removed_daemon"`
	Name string `json:"name"`
	// Warning is set when only part of the machine list could be read.
	Warning string `json:"warning,omitempty"`
}

func removeMachine(ctx context.Context, backend MachineBackend, ref string) (removedMachine, error) {
	status, statusErr := backend.GetCloudAccessStatus(ctx)
	connected, connectedErr := backend.ListDaemons(ctx, "")
	list, err := freetier.ReadMachines(status.GetDaemons(), statusErr, connected, connectedErr)
	if err != nil {
		return removedMachine{}, err
	}
	machine, err := list.Find(ref)
	if err != nil {
		return removedMachine{}, err
	}
	removed := removedMachine{ID: machine.ID, Name: machine.Name}
	if list.Unread != nil {
		removed.Warning = list.Unread.Error()
	}
	return removed, backend.RemoveDaemon(ctx, machine.ID)
}
