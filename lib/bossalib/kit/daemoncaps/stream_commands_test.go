package daemoncaps

import (
	"slices"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

func TestStreamCommandSetDrops(t *testing.T) {
	triggerGate := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_RunTriggerGate{RunTriggerGate: &pb.RunTriggerGateCommand{}}}
	dismiss := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_DismissSessionAlert{DismissSessionAlert: &pb.DismissSessionAlertCommand{}}}
	resume := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ResumeSessionRun{ResumeSessionRun: &pb.ResumeSessionRunCommand{}}}
	merge := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_OperatorMergeSession{OperatorMergeSession: &pb.OperatorMergeSessionCommand{}}}
	stop := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{}}}

	tests := []struct {
		name string
		set  StreamCommandSet
		cmd  *pb.OrchestratorCommand
		want bool
	}{
		{"legacy daemon runs stop", NewStreamCommandSet(nil), stop, false},
		{"legacy daemon runs run_trigger_gate", NewStreamCommandSet(nil), triggerGate, false},
		{"legacy daemon drops dismiss", NewStreamCommandSet(nil), dismiss, true},
		{"legacy daemon drops resume run", NewStreamCommandSet(nil), resume, true},
		{"legacy daemon drops operator merge", NewStreamCommandSet(nil), merge, true},
		{"zero value is a legacy daemon", StreamCommandSet{}, merge, true},
		{"current daemon runs operator merge", NewStreamCommandSet(StreamCommands()), merge, false},
		{"advertised set is exact", NewStreamCommandSet([]int32{2}), triggerGate, true},
		{"no command arm is not judged", NewStreamCommandSet([]int32{2}), &pb.OrchestratorCommand{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.set.Drops(tt.cmd); got != tt.want {
				t.Fatalf("Drops = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStreamCommandsAdvertisesOnlyImplementedArms(t *testing.T) {
	got := StreamCommands()
	fields := commandOneof.Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		want := field.Name() != "remove_synced_agent_account"
		if present := slices.Contains(got, int32(field.Number())); present != want {
			t.Fatalf("command %s advertised=%v want %v", field.Name(), present, want)
		}
	}
	head := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_OrganizationRosterHead{OrganizationRosterHead: &pb.OrganizationRosterHeadCommand{}}}
	if NewStreamCommandSet(got).Drops(head) {
		t.Fatal("organization roster verifier is implemented but not advertised")
	}
	remove := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_RemoveSyncedAgentAccount{RemoveSyncedAgentAccount: &pb.RemoveSyncedAgentAccountCommand{}}}
	if !NewStreamCommandSet(got).Drops(remove) {
		t.Fatal("this build must not advertise remove_synced_agent_account before part 3 implements the daemon handler")
	}
	future := append(slices.Clone(got), int32(fields.ByName("remove_synced_agent_account").Number()))
	if NewStreamCommandSet(future).Drops(remove) {
		t.Fatal("explicit future remove_synced_agent_account capability was refused")
	}
}

func TestUnsupportedCommandText(t *testing.T) {
	if got, want := UnsupportedCommandText("mac-mini"), "boss on mac-mini is too old to do this from here"; got != want {
		t.Fatalf("UnsupportedCommandText(mac-mini) = %q, want %q", got, want)
	}
	if got, want := UnsupportedCommandText(""), "this machine's boss is too old to do this from here"; got != want {
		t.Fatalf("UnsupportedCommandText(\"\") = %q, want %q", got, want)
	}
}
