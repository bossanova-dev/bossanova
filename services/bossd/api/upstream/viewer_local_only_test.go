package upstream

import (
	"context"
	"strings"
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestViewerApprovalsAreLocalOnly(t *testing.T) {
	// Inspect the runtime wire contract, not source: neither the reverse stream
	// nor settings can carry an approval operation or approval state.
	for _, message := range []protoreflect.MessageDescriptor{(&pb.OrchestratorCommand{}).ProtoReflect().Descriptor(), (&pb.UpdateSettingsRequest{}).ProtoReflect().Descriptor(), (&pb.GlobalSettings{}).ProtoReflect().Descriptor()} {
		fields := message.Fields()
		for i := 0; i < fields.Len(); i++ {
			field := fields.Get(i)
			if !strings.Contains(string(field.Name()), "viewer") {
				continue
			}
			// OrchestratorCommand.viewer_signature is envelope auth metadata
			// outside oneof cmd (BOS-2632), not a viewer approval command arm.
			if message.FullName() == "bossanova.v1.OrchestratorCommand" &&
				field.ContainingOneof() == nil &&
				field.Name() == "viewer_signature" &&
				field.Message() != nil &&
				field.Message().FullName() == "bossanova.v1.ViewerCommandSignature" {
				continue
			}
			t.Fatalf("%s exposes viewer approval arm %s", message.FullName(), field.Name())
		}
	}
	// A newer cloud cannot tunnel an approval payload through an unknown arm.
	cmd := &pb.OrchestratorCommand{CommandId: "unrecognized-viewer-command"}
	data := protowire.AppendTag(nil, 9999, protowire.BytesType)
	data = protowire.AppendBytes(data, []byte(`{"viewer_device_id":"viewer","fingerprint":"anything"}`))
	cmd.ProtoReflect().SetUnknown(data)
	result := newDispatcherClient(nil, nil, nil).dispatchCommand(context.Background(), cmd, nil).GetResult()
	if result.GetOk() || result.GetErrorCode() != pb.CommandResult_ERROR_CODE_UNIMPLEMENTED {
		t.Fatalf("unknown command accepted: %v", result)
	}
}

func TestDeviceRosterIsVerifiedBeforeUse_DeviceRoster_AC284705(t *testing.T) {
	for _, message := range []protoreflect.MessageDescriptor{(&pb.DeviceRosterChangedCommand{}).ProtoReflect().Descriptor(), (&pb.DeviceJoinRequestedCommand{}).ProtoReflect().Descriptor()} {
		fields := message.Fields()
		for i := 0; i < fields.Len(); i++ {
			field := fields.Get(i)
			if field.Message() != nil || field.IsList() || (field.Kind() == protoreflect.BytesKind && field.Name() != "head_hash") || strings.Contains(string(field.Name()), "key") || strings.Contains(string(field.Name()), "entry") || strings.Contains(string(field.Name()), "approval") {
				t.Fatalf("roster notification carries trust material: %s", field.FullName())
			}
		}
	}
	TestRosterRemoteRejectsMetadataAndForgedChain_DeviceRoster_AC284703(t)
}
