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
		(&pb.OrganizationNote{}).ProtoReflect().Descriptor(),
		(&pb.CreateOrganizationNoteRequest{}).ProtoReflect().Descriptor(),
		(&pb.UpdateOrganizationNoteRequest{}).ProtoReflect().Descriptor(),
		(&pb.NoteSyncItem{}).ProtoReflect().Descriptor(),
		(&pb.Trigger{}).ProtoReflect().Descriptor(),
		(&pb.CreateTriggerRequest{}).ProtoReflect().Descriptor(),
		(&pb.UpdateTriggerRequest{}).ProtoReflect().Descriptor(),
		(&pb.LaunchTriggerSessionCommand{}).ProtoReflect().Descriptor(),
		(&pb.RunTriggerGateCommand{}).ProtoReflect().Descriptor(),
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
		"bossanova.v1.AgentChat", "bossanova.v1.AgentChatMetadata", "bossanova.v1.AgentSignIn", "bossanova.v1.AnswerChatQuestionCommand", "bossanova.v1.AnswerHumanTaskCommand", "bossanova.v1.ApplyAgentAccountUsageCommand",
		"bossanova.v1.BroadcastCommand", "bossanova.v1.BroadcastEgress", "bossanova.v1.ChatDelta", "bossanova.v1.ChatStatusDelta",
		"bossanova.v1.CreateCronJobCommand", "bossanova.v1.CreateNoteCommand", "bossanova.v1.CreateOrganizationNoteRequest", "bossanova.v1.CreateSavedViewRequest",
		"bossanova.v1.CreateSessionCommand", "bossanova.v1.CreateTriggerRequest", "bossanova.v1.CredentialAgentAccount", "bossanova.v1.CronJob",
		"bossanova.v1.GitHubCallback", "bossanova.v1.HumanTaskNotice", "bossanova.v1.LaunchTriggerSessionCommand", "bossanova.v1.NoteSyncItem", "bossanova.v1.OrganizationNote",
		"bossanova.v1.PRSummary", "bossanova.v1.ProxyAddAgentAccountRequest",
		"bossanova.v1.ProxyAnswerChatQuestionRequest", "bossanova.v1.ProxyAnswerHumanTaskRequest", "bossanova.v1.ProxyCreateCronJobRequest", "bossanova.v1.ProxyCreateNoteRequest", "bossanova.v1.ProxyCreateSessionRequest",
		"bossanova.v1.ProxyGetChatTranscriptResponse", "bossanova.v1.ProxySaveAgentRequest", "bossanova.v1.ProxySendChatMessageRequest", "bossanova.v1.ProxyUpdateAgentAccountRequest",
		"bossanova.v1.ProxyUpdateCronJobRequest", "bossanova.v1.ProxyUpdateNoteRequest", "bossanova.v1.Repo", "bossanova.v1.RepoSettings",
		"bossanova.v1.RepoSetupField", "bossanova.v1.RunTriggerGateCommand", "bossanova.v1.SaveAgentCommand", "bossanova.v1.SavedView", "bossanova.v1.SealedCommandError",
		"bossanova.v1.SendChatMessageCommand", "bossanova.v1.Session", "bossanova.v1.SyncedAgentAccount",
		"bossanova.v1.SyncedAgentAccountMember", "bossanova.v1.TrackerIssue", "bossanova.v1.Trigger", "bossanova.v1.UpdateAgentAccountCommand",
		"bossanova.v1.UpdateCronJobCommand", "bossanova.v1.UpdateNoteCommand", "bossanova.v1.UpdateOrganizationNoteRequest", "bossanova.v1.UpdateSavedViewRequest",
		"bossanova.v1.UpdateTriggerRequest", "bossanova.v1.UpdateUserPreferencesRequest", "bossanova.v1.UserPreferences",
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

func TestTriggerSealOpenRoundTrip(t *testing.T) {
	created := timestamppb.New(timestamppb.Now().AsTime().UTC().Truncate(1))
	orig := &pb.Trigger{
		Id:             "trg-1",
		OrganizationId: "org-1",
		CreatorUserId:  "user-1",
		Name:           "Secret Triage Trigger",
		IsEnabled:      true,
		TriggerType:    "github",
		ConfigVersion:  1,
		TypeConfig: &pb.Trigger_Github{
			Github: &pb.GitHubTriggerConfig{
				EventTypes: []string{"pull_request.opened"},
			},
		},
		RepoOriginUrl: "https://github.com/acme/widgets",
		Launch: &pb.TriggerLaunchSettings{
			PromptTemplate:        "Triage {{payload.body.title}} with secret runbook",
			SkillName:             "secret-triage",
			AgentName:             "claude",
			Model:                 proto.String("opus"),
			Effort:                proto.String("high"),
			BaseBranch:            "main",
			ShouldRunSetupCommand: proto.Bool(true),
			IsZeroOutput:          proto.Bool(false),
		},
		Placement: &pb.TriggerPlacement{
			Mode:     pb.TriggerPlacementMode_TRIGGER_PLACEMENT_MODE_SPECIFIC_DAEMON,
			DaemonId: "daemon-1",
		},
		ConcurrencyPolicy: pb.TriggerConcurrencyPolicy_TRIGGER_CONCURRENCY_POLICY_SKIP_IF_RUNNING,
		CooldownSeconds:   60,
		Filters: []*pb.TriggerFilter{
			{
				Field:    "body.action",
				Operator: pb.TriggerFilterOperator_TRIGGER_FILTER_OPERATOR_EQUALS,
				Values:   []string{"opened"},
			},
		},
		PayloadFields: []string{"body.title"},
		EndpointPath:  "",
		LastInvocation: &pb.TriggerInvocationSummary{
			Status:         pb.TriggerInvocationStatus_TRIGGER_INVOCATION_STATUS_LAUNCHED,
			DecisionReason: "",
			ReceivedAt:     created,
			SessionId:      "sess-1",
		},
		CreatedAt: created,
		UpdatedAt: created,
		Gate: &pb.TriggerGate{
			ScriptPath:     "scripts/secret-gate.sh",
			TimeoutSeconds: 0,
		},
		ManagedBy: "boss-project:widgets",
	}

	ref := &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
		ScopeId:    orig.OrganizationId,
		KeyVersion: 1,
	}
	idFields := []string{"id", "organization_id"}
	crypto := fakeCrypto{salt: []byte("0123456789abcdef0123456789abcdef")}

	sealed, err := envelope.Seal(orig, ref, idFields, crypto)
	if err != nil {
		t.Fatalf("Seal(Trigger): %v", err)
	}
	if sealed.SealedBody == nil || sealed.SealedBody.SealedType != "bossanova.v1.Trigger" {
		t.Fatalf("sealed_body = %+v, want bossanova.v1.Trigger", sealed.SealedBody)
	}
	if sealed.Name != "" ||
		sealed.GetLaunch().GetPromptTemplate() != "" ||
		sealed.GetLaunch().GetSkillName() != "" ||
		sealed.GetGate().GetScriptPath() != "" {
		t.Fatalf("body fields leaked into sealed Trigger header: %+v", sealed)
	}
	if sealed.Gate == nil {
		t.Fatal("expected sealed Trigger to preserve non-nil TriggerGate{} header presence")
	}
	if sealed.Id != orig.Id ||
		sealed.OrganizationId != orig.OrganizationId ||
		sealed.RepoOriginUrl != orig.RepoOriginUrl ||
		sealed.GetLaunch().GetAgentName() != orig.GetLaunch().GetAgentName() ||
		sealed.GetLaunch().GetModel() != orig.GetLaunch().GetModel() ||
		!slices.Equal(sealed.PayloadFields, orig.PayloadFields) ||
		len(sealed.Filters) != 1 ||
		sealed.ManagedBy != orig.ManagedBy {
		t.Fatalf("header fields altered by Seal(Trigger): %+v", sealed)
	}

	opened, err := envelope.Open(sealed, idFields, crypto)
	if err != nil {
		t.Fatalf("Open(Trigger): %v", err)
	}
	if opened.SealedBody != nil {
		t.Fatalf("expected sealed_body cleared after Open, got %+v", opened.SealedBody)
	}
	if !proto.Equal(orig, opened) {
		t.Fatalf("Trigger Seal/Open round-trip mismatch:\nwant: %v\ngot:  %v", orig, opened)
	}
}
