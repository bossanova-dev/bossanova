package cloudrpc

import (
	"testing"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

func TestViewerCommandBuilders_TerminalEncryption_AC296803(t *testing.T) {
	sealedBody := &pb.SealedBody{
		KeyRef:     &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-1", KeyVersion: 2},
		Salt:       []byte("salt-bytes"),
		Ciphertext: []byte("cipher-bytes"),
		SealedType: "bossanova.v1.ProxySendChatMessageRequest",
	}
	cronPolicy := pb.CronJobConcurrencyPolicy_CRON_JOB_CONCURRENCY_POLICY_CANCEL_IN_PROGRESS
	noteTags := &pb.NoteTagSet{Tags: []string{"alpha", "beta"}}

	cases := []struct {
		name      string
		procedure string
		req       proto.Message
		want      *pb.OrchestratorCommand
		wantOK    bool
	}{
		{
			name:      "ProxySendChatMessage with attachments and explicit submit=false",
			procedure: bossanovav1connect.OrchestratorServiceProxySendChatMessageProcedure,
			req: &pb.ProxySendChatMessageRequest{
				AgentSessionId:      "chat-1",
				Message:             "hello",
				WakeIfAsleep:        true,
				Submit:              proto.Bool(false),
				SessionId:           "sess-1",
				AttachmentUploadIds: []string{"up-1", "up-2"},
				ActingUserId:        "user-1",
				OrganizationId:      "org-1",
				SealedBody:          sealedBody,
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_SendChatMessage{SendChatMessage: &pb.SendChatMessageCommand{
				AgentSessionId:      "chat-1",
				Message:             "hello",
				WakeIfAsleep:        true,
				Submit:              false,
				AttachmentUploadIds: []string{"up-1", "up-2"},
				ActingUserId:        "user-1",
				SealedBody:          sealedBody,
			}}},
			wantOK: true,
		},
		{
			name:      "ProxySendChatMessage without attachments omits acting_user_id and defaults submit=true",
			procedure: bossanovav1connect.OrchestratorServiceProxySendChatMessageProcedure,
			req: &pb.ProxySendChatMessageRequest{
				AgentSessionId: "chat-2",
				Message:        "hi there",
				WakeIfAsleep:   false,
				ActingUserId:   "user-ignored-without-attachments",
				SealedBody:     sealedBody,
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_SendChatMessage{SendChatMessage: &pb.SendChatMessageCommand{
				AgentSessionId: "chat-2",
				Message:        "hi there",
				WakeIfAsleep:   false,
				Submit:         true,
				ActingUserId:   "",
				SealedBody:     sealedBody,
			}}},
			wantOK: true,
		},
		{
			name:      "ProxyGetChatTranscript with session_id",
			procedure: bossanovav1connect.OrchestratorServiceProxyGetChatTranscriptProcedure,
			req: &pb.ProxyGetChatTranscriptRequest{
				SessionId:             "sess-1",
				AgentSessionId:        "chat-1",
				MaxMessages:           50,
				ShouldIncludeActivity: true,
				ShouldFoldAgentTurns:  true,
				AgentTurnsId:          "t-1",
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_GetChatTranscript{GetChatTranscript: &pb.GetChatTranscriptCommand{
				SessionId:             "sess-1",
				AgentSessionId:        "chat-1",
				MaxMessages:           50,
				ShouldIncludeActivity: true,
				ShouldFoldAgentTurns:  true,
				AgentTurnsId:          "t-1",
			}}},
			wantOK: true,
		},
		{
			name:      "ProxyGetChatTranscript routing by chat leaves session_id empty",
			procedure: bossanovav1connect.OrchestratorServiceProxyGetChatTranscriptProcedure,
			req: &pb.ProxyGetChatTranscriptRequest{
				AgentSessionId:        "chat-2",
				MaxMessages:           10,
				ShouldIncludeActivity: false,
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_GetChatTranscript{GetChatTranscript: &pb.GetChatTranscriptCommand{
				SessionId:             "",
				AgentSessionId:        "chat-2",
				MaxMessages:           10,
				ShouldIncludeActivity: false,
			}}},
			wantOK: true,
		},
		{
			name:      "ProxyCreateCronJob",
			procedure: bossanovav1connect.OrchestratorServiceProxyCreateCronJobProcedure,
			req: &pb.ProxyCreateCronJobRequest{
				DaemonId:              "daemon-1",
				RepoId:                "repo-1",
				Name:                  "nightly",
				Prompt:                "run checks",
				Schedule:              "0 2 * * *",
				Timezone:              "UTC",
				IsEnabled:             true,
				AgentName:             "claude",
				Model:                 "opus",
				GateCommand:           "test -f ok",
				ShouldRunSetupCommand: proto.Bool(true),
				IsZeroOutput:          proto.Bool(false),
				ConcurrencyPolicy:     &cronPolicy,
				ManagedBy:             "boss-project:demo",
				OrganizationId:        "org-1",
				SealedBody:            sealedBody,
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_CreateCronJob{CreateCronJob: &pb.CreateCronJobCommand{
				RepoId:                "repo-1",
				Name:                  "nightly",
				Prompt:                "run checks",
				Schedule:              "0 2 * * *",
				Timezone:              "UTC",
				IsEnabled:             true,
				AgentName:             "claude",
				Model:                 "opus",
				GateCommand:           "test -f ok",
				ShouldRunSetupCommand: proto.Bool(true),
				IsZeroOutput:          proto.Bool(false),
				ConcurrencyPolicy:     &cronPolicy,
				ManagedBy:             "boss-project:demo",
				SealedBody:            sealedBody,
			}}},
			wantOK: true,
		},
		{
			name:      "ProxyUpdateCronJob",
			procedure: bossanovav1connect.OrchestratorServiceProxyUpdateCronJobProcedure,
			req: &pb.ProxyUpdateCronJobRequest{
				DaemonId:              "daemon-1",
				Id:                    "cron-1",
				Name:                  proto.String("nightly-2"),
				Prompt:                proto.String("updated prompt"),
				Schedule:              proto.String("0 3 * * *"),
				Timezone:              proto.String("America/New_York"),
				IsEnabled:             proto.Bool(false),
				AgentName:             proto.String("codex"),
				Model:                 proto.String("o3"),
				GateCommand:           proto.String("true"),
				ShouldRunSetupCommand: proto.Bool(false),
				IsZeroOutput:          proto.Bool(true),
				ConcurrencyPolicy:     &cronPolicy,
				ManagedBy:             proto.String("boss-project:demo"),
				OrganizationId:        "org-1",
				SealedBody:            sealedBody,
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_UpdateCronJob{UpdateCronJob: &pb.UpdateCronJobCommand{
				Id:                    "cron-1",
				Name:                  proto.String("nightly-2"),
				Prompt:                proto.String("updated prompt"),
				Schedule:              proto.String("0 3 * * *"),
				Timezone:              proto.String("America/New_York"),
				IsEnabled:             proto.Bool(false),
				AgentName:             proto.String("codex"),
				Model:                 proto.String("o3"),
				GateCommand:           proto.String("true"),
				ShouldRunSetupCommand: proto.Bool(false),
				IsZeroOutput:          proto.Bool(true),
				ConcurrencyPolicy:     &cronPolicy,
				ManagedBy:             proto.String("boss-project:demo"),
				SealedBody:            sealedBody,
			}}},
			wantOK: true,
		},
		{
			name:      "ProxyGetNote",
			procedure: bossanovav1connect.OrchestratorServiceProxyGetNoteProcedure,
			req: &pb.ProxyGetNoteRequest{
				RepoId: "repo-1",
				Id:     "note-1",
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_GetNote{GetNote: &pb.GetNoteCommand{
				Id: "note-1",
			}}},
			wantOK: true,
		},
		{
			name:      "ProxyListNotes with trimmed repo_id",
			procedure: bossanovav1connect.OrchestratorServiceProxyListNotesProcedure,
			req: &pb.ProxyListNotesRequest{
				RepoId:         proto.String("  repo-1  "),
				SessionId:      proto.String("sess-1"),
				ChatId:         proto.String("chat-1"),
				Tags:           []string{"tag-a", "tag-b"},
				Search:         proto.String("needle"),
				Limit:          25,
				OrganizationId: proto.String("org-1"),
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListNotes{ListNotes: &pb.ListNotesCommand{
				RepoId:    proto.String("repo-1"),
				SessionId: proto.String("sess-1"),
				ChatId:    proto.String("chat-1"),
				Tags:      []string{"tag-a", "tag-b"},
				Search:    proto.String("needle"),
				Limit:     25,
			}}},
			wantOK: true,
		},
		{
			name:      "ProxyListNotes without repo_id is the fleet read",
			procedure: bossanovav1connect.OrchestratorServiceProxyListNotesProcedure,
			req: &pb.ProxyListNotesRequest{
				Limit: 10,
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListNotes{ListNotes: &pb.ListNotesCommand{
				Limit: 10,
			}}},
			wantOK: true,
		},
		{
			name:      "ProxyListNotes with blank repo_id returns ok=false",
			procedure: bossanovav1connect.OrchestratorServiceProxyListNotesProcedure,
			req: &pb.ProxyListNotesRequest{
				RepoId: proto.String("   "),
			},
			wantOK: false,
		},
		{
			name:      "ProxyCreateNote",
			procedure: bossanovav1connect.OrchestratorServiceProxyCreateNoteProcedure,
			req: &pb.ProxyCreateNoteRequest{
				RepoId:         "repo-1",
				SessionId:      proto.String("sess-1"),
				ChatId:         proto.String("chat-1"),
				Body:           "remember this",
				Tags:           []string{"ops"},
				IdempotencyKey: proto.String("idem-1"),
				OrganizationId: "org-1",
				SealedBody:     sealedBody,
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_CreateNote{CreateNote: &pb.CreateNoteCommand{
				RepoId:         "repo-1",
				SessionId:      proto.String("sess-1"),
				ChatId:         proto.String("chat-1"),
				Body:           "remember this",
				Tags:           []string{"ops"},
				IdempotencyKey: proto.String("idem-1"),
				SealedBody:     sealedBody,
			}}},
			wantOK: true,
		},
		{
			name:      "ProxyUpdateNote",
			procedure: bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure,
			req: &pb.ProxyUpdateNoteRequest{
				RepoId:         "repo-1",
				Id:             "note-1",
				Body:           proto.String("edited body"),
				Tags:           noteTags,
				OrganizationId: "org-1",
				SealedBody:     sealedBody,
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_UpdateNote{UpdateNote: &pb.UpdateNoteCommand{
				Id:         "note-1",
				Body:       proto.String("edited body"),
				Tags:       noteTags,
				SealedBody: sealedBody,
			}}},
			wantOK: true,
		},
		{
			name:      "ProxyListGitHubCallbacks with target_chat_id",
			procedure: bossanovav1connect.OrchestratorServiceProxyListGitHubCallbacksProcedure,
			req: &pb.ProxyListGitHubCallbacksRequest{
				TargetChatId:   proto.String("chat-1"),
				RepoOwner:      proto.String("acme"),
				RepoName:       proto.String("app"),
				PrNumber:       proto.Int32(42),
				Trigger:        proto.String("ci_pass"),
				State:          proto.String("active"),
				OrganizationId: proto.String("org-1"),
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListGithubCallbacks{ListGithubCallbacks: &pb.ListGitHubCallbacksCommand{
				TargetChatId: proto.String("chat-1"),
				RepoOwner:    proto.String("acme"),
				RepoName:     proto.String("app"),
				PrNumber:     proto.Int32(42),
				Trigger:      proto.String("ci_pass"),
				State:        proto.String("active"),
			}}},
			wantOK: true,
		},
		{
			name:      "ProxyListGitHubCallbacks without target_chat_id is the fleet read",
			procedure: bossanovav1connect.OrchestratorServiceProxyListGitHubCallbacksProcedure,
			req: &pb.ProxyListGitHubCallbacksRequest{
				RepoOwner: proto.String("acme"),
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListGithubCallbacks{ListGithubCallbacks: &pb.ListGitHubCallbacksCommand{
				RepoOwner: proto.String("acme"),
			}}},
			wantOK: true,
		},
		{
			name:      "ProxyListGitHubCallbacks with empty target_chat_id is the fleet read",
			procedure: bossanovav1connect.OrchestratorServiceProxyListGitHubCallbacksProcedure,
			req: &pb.ProxyListGitHubCallbacksRequest{
				TargetChatId: proto.String(""),
			},
			want: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListGithubCallbacks{ListGithubCallbacks: &pb.ListGitHubCallbacksCommand{
				TargetChatId: proto.String(""),
			}}},
			wantOK: true,
		},
		{
			name:      "ProxyListCronJobs",
			procedure: bossanovav1connect.OrchestratorServiceProxyListCronJobsProcedure,
			req:       &pb.ProxyListCronJobsRequest{OrganizationId: proto.String("org-1")},
			want:      &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListCronJobs{ListCronJobs: &pb.ListCronJobsCommand{}}},
			wantOK:    true,
		},
		{
			name:      "ProxyGetCronJob",
			procedure: bossanovav1connect.OrchestratorServiceProxyGetCronJobProcedure,
			req:       &pb.ProxyGetCronJobRequest{Id: "cron-1", OrganizationId: proto.String("org-1")},
			want:      &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_GetCronJob{GetCronJob: &pb.GetCronJobCommand{Id: "cron-1"}}},
			wantOK:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			decision, ok := viewerCommandDecisions[tc.procedure]
			if !ok || decision.builder == nil {
				t.Fatalf("missing builder for procedure %q", tc.procedure)
			}
			got, ok := decision.builder(tc.req)
			if ok != tc.wantOK {
				t.Fatalf("builder(%s) ok = %v, want %v", tc.procedure, ok, tc.wantOK)
			}
			if !tc.wantOK {
				if got != nil {
					t.Fatalf("builder(%s) returned %v when ok == false", tc.procedure, got)
				}
				return
			}
			if !proto.Equal(got, tc.want) {
				t.Fatalf("builder(%s) mismatch:\ngot:  %v\nwant: %v", tc.procedure, got, tc.want)
			}
		})
	}
}

func TestViewerCommandBuildersReflectionDrift_TerminalEncryption_AC296803(t *testing.T) {
	bossoDerivedFields := map[string]string{
		"bossanova.v1.SendChatMessageCommand.acting_user_id": "bosso derives acting_user_id from auth only when attachment_upload_ids is non-empty",
		"bossanova.v1.SendChatMessageCommand.submit":         "bosso defaults optional ProxySendChatMessageRequest.submit to true when unset",
	}

	service := pb.File_bossanova_v1_orchestrator_proto.Services().ByName("OrchestratorService")
	requestTypes := make(map[string]protoreflect.MessageType)
	for i := range service.Methods().Len() {
		m := service.Methods().Get(i)
		proc := "/" + string(service.FullName()) + "/" + string(m.Name())
		mt, err := protoregistry.GlobalTypes.FindMessageByName(m.Input().FullName())
		if err != nil {
			t.Fatalf("resolve input type for %s: %v", proc, err)
		}
		requestTypes[proc] = mt
	}

	for proc, decision := range viewerCommandDecisions {
		if decision.builder == nil {
			continue
		}
		mt, ok := requestTypes[proc]
		if !ok {
			t.Fatalf("procedure %q in viewerCommandDecisions missing from OrchestratorService descriptor", proc)
		}
		t.Run(proc, func(t *testing.T) {
			req := mt.New().Interface()
			populateAllProtoFields(req.ProtoReflect(), 0)

			cmd, ok := decision.builder(req)
			if !ok || cmd == nil {
				t.Fatalf("builder(%s) returned (%v, %v) for fully populated request", proc, cmd, ok)
			}
			cmdReflect := cmd.ProtoReflect()
			armOneof := cmdReflect.Descriptor().Oneofs().ByName("cmd")
			armField := cmdReflect.WhichOneof(armOneof)
			if armField == nil {
				t.Fatalf("builder(%s) left OrchestratorCommand.cmd unset", proc)
			}
			armMsg := cmdReflect.Get(armField).Message()
			reqFields := req.ProtoReflect().Descriptor().Fields()
			armFields := armMsg.Descriptor().Fields()
			for i := range armFields.Len() {
				cf := armFields.Get(i)
				if reqFields.ByName(cf.Name()) == nil {
					continue
				}
				key := string(armMsg.Descriptor().FullName()) + "." + string(cf.Name())
				if _, allowed := bossoDerivedFields[key]; allowed {
					continue
				}
				if !armMsg.Has(cf) {
					t.Errorf("%s: builder left %s unset even though request has same-named field", proc, key)
				}
			}
		})
	}
}

func populateAllProtoFields(m protoreflect.Message, depth int) {
	if depth > 3 {
		return
	}
	fields := m.Descriptor().Fields()
	populatedOneofs := make(map[protoreflect.Name]bool)
	for i := range fields.Len() {
		fd := fields.Get(i)
		if oo := fd.ContainingOneof(); oo != nil && !oo.IsSynthetic() {
			if populatedOneofs[oo.Name()] {
				continue
			}
			populatedOneofs[oo.Name()] = true
		}
		switch {
		case fd.IsList():
			list := m.Mutable(fd).List()
			if fd.Kind() == protoreflect.MessageKind {
				elem := list.NewElement()
				populateAllProtoFields(elem.Message(), depth+1)
				list.Append(elem)
			} else {
				list.Append(nonZeroScalarValue(fd))
			}
		case fd.IsMap():
			mp := m.Mutable(fd).Map()
			key := nonZeroScalarValue(fd.MapKey()).MapKey()
			if fd.MapValue().Kind() == protoreflect.MessageKind {
				val := mp.NewValue()
				populateAllProtoFields(val.Message(), depth+1)
				mp.Set(key, val)
			} else {
				mp.Set(key, nonZeroScalarValue(fd.MapValue()))
			}
		case fd.Kind() == protoreflect.MessageKind:
			sub := m.Mutable(fd).Message()
			populateAllProtoFields(sub, depth+1)
		default:
			m.Set(fd, nonZeroScalarValue(fd))
		}
	}
}

func nonZeroScalarValue(fd protoreflect.FieldDescriptor) protoreflect.Value {
	switch fd.Kind() {
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(true)
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return protoreflect.ValueOfInt32(7)
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return protoreflect.ValueOfInt64(9)
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return protoreflect.ValueOfUint32(11)
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return protoreflect.ValueOfUint64(13)
	case protoreflect.FloatKind:
		return protoreflect.ValueOfFloat32(1.5)
	case protoreflect.DoubleKind:
		return protoreflect.ValueOfFloat64(2.5)
	case protoreflect.StringKind:
		return protoreflect.ValueOfString("val-" + string(fd.Name()))
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes([]byte("bytes-" + string(fd.Name())))
	case protoreflect.EnumKind:
		vals := fd.Enum().Values()
		if vals.Len() > 1 {
			return protoreflect.ValueOfEnum(vals.Get(1).Number())
		}
		return protoreflect.ValueOfEnum(0)
	default:
		return protoreflect.ValueOfString("fallback")
	}
}
