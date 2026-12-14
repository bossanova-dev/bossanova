package daemoncaps

import "google.golang.org/protobuf/reflect/protoreflect"

// UnclassifiedArms lists the OrchestratorCommand.cmd and
// TerminalClientMessage.msg arms the admission table does not classify. Both
// lists come from the generated descriptors, so a new arm appears here until
// someone gives it an admission class.
func UnclassifiedArms() (commands, terminal []protoreflect.Name) {
	return unclassifiedArms(commandOneof, commandAdmission), unclassifiedArms(terminalOneof, terminalAdmission)
}

func unclassifiedArms(oneof protoreflect.OneofDescriptor, table map[protoreflect.FieldNumber]admissionEntry) []protoreflect.Name {
	var missing []protoreflect.Name
	fields := oneof.Fields()
	for i := range fields.Len() {
		field := fields.Get(i)
		if _, ok := table[field.Number()]; !ok {
			missing = append(missing, field.Name())
		}
	}
	return missing
}
