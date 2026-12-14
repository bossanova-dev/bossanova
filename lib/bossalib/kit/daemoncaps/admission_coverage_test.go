package daemoncaps

import (
	"maps"
	"slices"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// guard-id: cloud-admission-coverage

func TestAdmissionClassifiesEveryArm(t *testing.T) {
	commands, terminal := UnclassifiedArms()
	if len(commands) != 0 {
		t.Errorf("OrchestratorCommand arms without an admission class: %v", commands)
	}
	if len(terminal) != 0 {
		t.Errorf("TerminalClientMessage arms without an admission class: %v", terminal)
	}
}

func TestAdmissionCoverageReportsSeededUnclassifiedArm(t *testing.T) {
	for _, tc := range []struct {
		oneof protoreflect.OneofDescriptor
		table map[protoreflect.FieldNumber]admissionEntry
		arm   protoreflect.Name
	}{
		{commandOneof, commandAdmission, "stop"},
		{terminalOneof, terminalAdmission, "input"},
	} {
		t.Run(string(tc.arm), func(t *testing.T) {
			seeded := maps.Clone(tc.table)
			delete(seeded, tc.oneof.Fields().ByName(tc.arm).Number())
			got := unclassifiedArms(tc.oneof, seeded)
			if !slices.Equal(got, []protoreflect.Name{tc.arm}) {
				t.Fatalf("unclassifiedArms with %s removed = %v, want [%s]", tc.arm, got, tc.arm)
			}
		})
	}
}
