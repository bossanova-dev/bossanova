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

func TestRemoveSyncedAgentAccountTargets(t *testing.T) {
	cmd := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_RemoveSyncedAgentAccount{}}
	target, ok := OrchestratorCommandTargets(cmd)
	if !ok || !target.Machine || target.Fanout || len(target.Fields) != 2 {
		t.Fatalf("remove_synced_agent_account targets = (%+v, %v), want 2 account fields with Machine=true", target, ok)
	}
	if target.Fields[0].Field != "local_agent_account_id" || target.Fields[0].Kind != "account" ||
		target.Fields[1].Field != "synced_agent_account_id" || target.Fields[1].Kind != "account" {
		t.Fatalf("remove_synced_agent_account fields = %+v", target.Fields)
	}
}
