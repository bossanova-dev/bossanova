package upstream

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
)

type fakeSoftware struct{ err error }

func (f fakeSoftware) GetDaemonSoftware(context.Context, *connect.Request[pb.GetDaemonSoftwareRequest]) (*connect.Response[pb.GetDaemonSoftwareResponse], error) {
	return connect.NewResponse(&pb.GetDaemonSoftwareResponse{Software: &pb.DaemonSoftware{Version: "read"}}), f.err
}

func (f fakeSoftware) UpdateDaemonSoftware(context.Context, *connect.Request[pb.UpdateDaemonSoftwareRequest]) (*connect.Response[pb.UpdateDaemonSoftwareResponse], error) {
	return connect.NewResponse(&pb.UpdateDaemonSoftwareResponse{Software: &pb.DaemonSoftware{Version: "updated"}}), f.err
}

func (f fakeSoftware) RestartDaemon(context.Context, *connect.Request[pb.RestartDaemonRequest]) (*connect.Response[pb.RestartDaemonResponse], error) {
	return connect.NewResponse(&pb.RestartDaemonResponse{Software: &pb.DaemonSoftware{Version: "restarted"}}), f.err
}

func TestDispatch_DaemonSoftware(t *testing.T) {
	commands := map[string]*pb.OrchestratorCommand{
		"read":      {CommandId: "1", Cmd: &pb.OrchestratorCommand_GetDaemonSoftware{GetDaemonSoftware: &pb.GetDaemonSoftwareCommand{}}},
		"updated":   {CommandId: "2", Cmd: &pb.OrchestratorCommand_UpdateDaemonSoftware{UpdateDaemonSoftware: &pb.UpdateDaemonSoftwareCommand{}}},
		"restarted": {CommandId: "3", Cmd: &pb.OrchestratorCommand_RestartDaemon{RestartDaemon: &pb.RestartDaemonCommand{}}},
	}
	client := func(control config.CloudControlMode, server SoftwareServer) *StreamClient {
		c, _, _ := sealingClient()
		c.cloudControl = fixedCloudControl(control)
		c.software = func() SoftwareServer { return server }
		return c
	}
	for want, cmd := range commands {
		got := dispatchDaemonSettings(t, client(config.CloudControlFull, fakeSoftware{}), cmd)
		if !got.GetOk() || got.GetDaemonSoftware().GetVersion() != want {
			t.Errorf("%s = %v", want, got)
		}
		refused := connect.NewError(connect.CodeFailedPrecondition, errors.New("Update it there."))
		got = dispatchDaemonSettings(t, client(config.CloudControlFull, fakeSoftware{err: refused}), cmd)
		if got.GetError() != "Update it there." || got.GetErrorCode() != pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION {
			t.Errorf("%s refused = %v", want, got)
		}
		// A person who lets the cloud only look at the machine lets nobody update it from there.
		got = dispatchDaemonSettings(t, client(config.CloudControlReadOnly, fakeSoftware{}), cmd)
		if got.GetOk() != (want == "read") {
			t.Errorf("%s on a machine to look at = %v", want, got)
		}
	}
}
