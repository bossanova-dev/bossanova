package daemoncaps

import (
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestCommandTargetsComplete(t *testing.T) {
	fields := commandOneof.Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		cmd := &pb.OrchestratorCommand{}
		cmd.ProtoReflect().Set(field, cmd.ProtoReflect().NewField(field))
		if _, ok := OrchestratorCommandTargets(cmd); !ok {
			t.Errorf("%s has no target declaration", field.Name())
		}
	}
}

func TestDeviceRosterCommandTargetsEmpty(t *testing.T) {
	for _, cmd := range []*pb.OrchestratorCommand{
		{Cmd: &pb.OrchestratorCommand_DeviceRosterChanged{}},
		{Cmd: &pb.OrchestratorCommand_DeviceJoinRequested{}},
	} {
		target, ok := OrchestratorCommandTargets(cmd)
		if !ok || len(target.Fields) != 0 || target.Machine || target.Fanout {
			t.Errorf("%T targets = (%+v, %v), want empty declaration", cmd.GetCmd(), target, ok)
		}
	}
}
