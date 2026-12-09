package envelope_test

import (
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
)

func TestScopeOf(t *testing.T) {
	if got := envelope.ScopeOf(nil); got != pb.SealScope_SEAL_SCOPE_ORGANIZATION {
		t.Fatalf("ScopeOf(nil) = %v, want SEAL_SCOPE_ORGANIZATION", got)
	}

	orgMessages := []protoreflect.MessageDescriptor{
		(&pb.Session{}).ProtoReflect().Descriptor(),
		(&pb.CreateSessionCommand{}).ProtoReflect().Descriptor(),
		(&pb.ChatDelta{}).ProtoReflect().Descriptor(),
	}
	for _, md := range orgMessages {
		if got := envelope.ScopeOf(md); got != pb.SealScope_SEAL_SCOPE_ORGANIZATION {
			t.Errorf("ScopeOf(%s) = %v, want SEAL_SCOPE_ORGANIZATION", md.FullName(), got)
		}
	}

	userMessages := []protoreflect.MessageDescriptor{
		(&pb.SavedView{}).ProtoReflect().Descriptor(),
		(&pb.CreateSavedViewRequest{}).ProtoReflect().Descriptor(),
		(&pb.UpdateSavedViewRequest{}).ProtoReflect().Descriptor(),
		(&pb.UserPreferences{}).ProtoReflect().Descriptor(),
		(&pb.UpdateUserPreferencesRequest{}).ProtoReflect().Descriptor(),
		(&pb.SyncedAgentAccount{}).ProtoReflect().Descriptor(),
		(&pb.SyncedAgentAccountMember{}).ProtoReflect().Descriptor(),
		(&pb.CredentialAgentAccount{}).ProtoReflect().Descriptor(),
		(&pb.ProxyAddAgentAccountRequest{}).ProtoReflect().Descriptor(),
		(&pb.ProxyUpdateAgentAccountRequest{}).ProtoReflect().Descriptor(),
		(&pb.AgentAccount{}).ProtoReflect().Descriptor(),
		(&pb.AddAgentAccountCommand{}).ProtoReflect().Descriptor(),
		(&pb.UpdateAgentAccountCommand{}).ProtoReflect().Descriptor(),
		(&pb.AgentAccountUsageReport{}).ProtoReflect().Descriptor(),
		(&pb.ApplyAgentAccountUsageCommand{}).ProtoReflect().Descriptor(),
	}
	for _, md := range userMessages {
		if got := envelope.ScopeOf(md); got != pb.SealScope_SEAL_SCOPE_USER {
			t.Errorf("ScopeOf(%s) = %v, want SEAL_SCOPE_USER", md.FullName(), got)
		}
	}

	msgWithScope := func(name string, scope *pb.SealScope) *descriptorpb.DescriptorProto {
		dp := &descriptorpb.DescriptorProto{Name: proto.String(name)}
		if scope != nil {
			opts := &descriptorpb.MessageOptions{}
			proto.SetExtension(opts, pb.E_SealScope, *scope)
			dp.Options = opts
		}
		return dp
	}
	unspec := pb.SealScope_SEAL_SCOPE_UNSPECIFIED
	org := pb.SealScope_SEAL_SCOPE_ORGANIZATION
	user := pb.SealScope_SEAL_SCOPE_USER

	fd := buildDynamicFile(t, &descriptorpb.FileDescriptorProto{
		Name:       proto.String("test/scope.proto"),
		Package:    proto.String("test.scope"),
		Syntax:     proto.String("proto3"),
		Dependency: []string{"bossanova/v1/seal.proto"},
		MessageType: []*descriptorpb.DescriptorProto{
			msgWithScope("UnsetMsg", nil),
			msgWithScope("UnspecifiedMsg", &unspec),
			msgWithScope("OrgMsg", &org),
			msgWithScope("UserMsg", &user),
		},
	})

	cases := []struct {
		name string
		want pb.SealScope
	}{
		{"UnsetMsg", pb.SealScope_SEAL_SCOPE_ORGANIZATION},
		{"UnspecifiedMsg", pb.SealScope_SEAL_SCOPE_ORGANIZATION},
		{"OrgMsg", pb.SealScope_SEAL_SCOPE_ORGANIZATION},
		{"UserMsg", pb.SealScope_SEAL_SCOPE_USER},
	}
	for _, tc := range cases {
		md := fd.Messages().ByName(protoreflect.Name(tc.name))
		if md == nil {
			t.Fatalf("missing dynamic message %q", tc.name)
		}
		if got := envelope.ScopeOf(md); got != tc.want {
			t.Errorf("ScopeOf(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestIsSealedRootAndUnmarkedFields(t *testing.T) {
	if envelope.IsSealedRoot(nil) {
		t.Fatal("IsSealedRoot(nil) = true, want false")
	}
	if !envelope.IsSealedRoot((&pb.Session{}).ProtoReflect().Descriptor()) {
		t.Fatal("IsSealedRoot(Session) = false, want true")
	}
	if envelope.IsSealedRoot((&pb.SealedBody{}).ProtoReflect().Descriptor()) {
		t.Fatal("IsSealedRoot(SealedBody) = true, want false")
	}

	roots := envelope.SealedRoots(
		pb.File_bossanova_v1_models_proto,
		pb.File_bossanova_v1_stream_proto,
		pb.File_bossanova_v1_orchestrator_proto,
		pb.File_bossanova_v1_seal_proto,
	)
	gotNames := make([]string, len(roots))
	for i, r := range roots {
		gotNames[i] = string(r.FullName())
	}
	wantNames := []string{
		"bossanova.v1.AddAgentAccountCommand", "bossanova.v1.AgentAccount", "bossanova.v1.AgentAccountUsageReport",
		"bossanova.v1.AgentChatMetadata", "bossanova.v1.AnswerChatQuestionCommand", "bossanova.v1.ApplyAgentAccountUsageCommand",
		"bossanova.v1.BroadcastCommand", "bossanova.v1.BroadcastEgress", "bossanova.v1.ChatDelta", "bossanova.v1.ChatStatusDelta",
		"bossanova.v1.CreateCronJobCommand", "bossanova.v1.CreateSavedViewRequest", "bossanova.v1.CreateSessionCommand",
		"bossanova.v1.CredentialAgentAccount", "bossanova.v1.CronJob", "bossanova.v1.GitHubCallback", "bossanova.v1.ProxyAddAgentAccountRequest",
		"bossanova.v1.ProxyAnswerChatQuestionRequest", "bossanova.v1.ProxyCreateCronJobRequest", "bossanova.v1.ProxyCreateSessionRequest",
		"bossanova.v1.ProxyGetChatTranscriptResponse", "bossanova.v1.ProxySendChatMessageRequest", "bossanova.v1.ProxyUpdateAgentAccountRequest",
		"bossanova.v1.ProxyUpdateCronJobRequest", "bossanova.v1.SavedView", "bossanova.v1.SealedCommandError",
		"bossanova.v1.SendChatMessageCommand", "bossanova.v1.Session", "bossanova.v1.SyncedAgentAccount",
		"bossanova.v1.SyncedAgentAccountMember", "bossanova.v1.TrackerIssue", "bossanova.v1.UpdateAgentAccountCommand",
		"bossanova.v1.UpdateCronJobCommand", "bossanova.v1.UpdateSavedViewRequest", "bossanova.v1.UpdateUserPreferencesRequest",
		"bossanova.v1.UserPreferences",
	}
	if !slices.Equal(gotNames, wantNames) {
		t.Fatalf("SealedRoots = %v, want %v", gotNames, wantNames)
	}
	if problems := envelope.UnmarkedFields(roots); len(problems) != 0 {
		t.Fatalf("expected 0 unmarked fields on real protos, got:\n%s", strings.Join(problems, "\n"))
	}

	files := &protoregistry.Files{}
	if err := files.RegisterFile(pb.File_bossanova_v1_seal_proto); err != nil {
		t.Fatalf("register seal.proto: %v", err)
	}
	if err := files.RegisterFile(timestamppb.File_google_protobuf_timestamp_proto); err != nil {
		t.Fatalf("register timestamp.proto: %v", err)
	}
	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:    proto.String("test/graph.proto"),
		Package: proto.String("test.graph"),
		Syntax:  proto.String("proto3"),
		Dependency: []string{
			"bossanova/v1/seal.proto",
			"google/protobuf/timestamp.proto",
		},
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: proto.String("Root"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     proto.String("sealed_body"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: proto.String(".bossanova.v1.SealedBody"),
						JsonName: proto.String("sealedBody"),
						Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
					},
					{
						Name:     proto.String("created_at"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: proto.String(".google.protobuf.Timestamp"),
						JsonName: proto.String("createdAt"),
						Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
					},
					{
						Name:     proto.String("header_child"),
						Number:   proto.Int32(3),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: proto.String(".test.graph.HeaderChild"),
						JsonName: proto.String("headerChild"),
						Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
					},
					{
						Name:     proto.String("body_child"),
						Number:   proto.Int32(4),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: proto.String(".test.graph.BodyChild"),
						JsonName: proto.String("bodyChild"),
						Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_BODY),
					},
					{
						Name:     proto.String("forgot_on_root"),
						Number:   proto.Int32(5),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: proto.String("forgotOnRoot"),
					},
				},
			},
			{
				Name: proto.String("HeaderChild"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     proto.String("back_to_root"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
						TypeName: proto.String(".test.graph.Root"),
						JsonName: proto.String("backToRoot"),
						Options:  sealedFieldOpts(pb.SealPart_SEAL_PART_HEADER),
					},
					{
						Name:     proto.String("forgot_on_child"),
						Number:   proto.Int32(2),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: proto.String("forgotOnChild"),
					},
				},
			},
			{
				Name: proto.String("BodyChild"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:     proto.String("unmarked_inside_body"),
						Number:   proto.Int32(1),
						Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:     descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						JsonName: proto.String("unmarkedInsideBody"),
					},
				},
			},
		},
	}, files)
	if err != nil {
		t.Fatalf("protodesc.NewFile(graph): %v", err)
	}

	dynRoots := envelope.SealedRoots(fd)
	if len(dynRoots) != 1 || dynRoots[0].FullName() != "test.graph.Root" {
		t.Fatalf("SealedRoots(graph) = %v, want [test.graph.Root]", dynRoots)
	}
	problems := envelope.UnmarkedFields(dynRoots)
	wantProblems := []string{
		"test.graph.HeaderChild.forgot_on_child has no (bossanova.v1.seal) mark",
		"test.graph.Root.forgot_on_root has no (bossanova.v1.seal) mark",
	}
	if !slices.Equal(problems, wantProblems) {
		t.Fatalf("UnmarkedFields(graph) = %v, want %v", problems, wantProblems)
	}
}
