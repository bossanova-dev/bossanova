package upstream

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/contentkeys"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type encryptionPolicy struct {
	CloudControlPolicy
	required bool
}

func (p encryptionPolicy) EncryptionRequired() bool { return p.required }

func switchOffPolicy(p CloudControlPolicy) CloudControlPolicy {
	return encryptionPolicy{CloudControlPolicy: p, required: false}
}

func switchOnPolicy(p CloudControlPolicy) CloudControlPolicy {
	return encryptionPolicy{CloudControlPolicy: p, required: true}
}

func TestCloudRedactionSnapshotsAndDeltas_ChatPicker_AC238101(t *testing.T) {
	for _, tc := range []struct {
		name       string
		policy     CloudControlPolicy
		private    bool
		failClosed bool
		mode       pb.CloudControl
	}{
		{"private", switchOffPolicy(fixedCloudControl("private")), true, false, pb.CloudControl_CLOUD_CONTROL_PRIVATE},
		{"read-only", switchOffPolicy(fixedCloudControl("read-only")), false, false, pb.CloudControl_CLOUD_CONTROL_READ_ONLY},
		{"full", switchOffPolicy(fixedCloudControl("full")), false, false, pb.CloudControl_CLOUD_CONTROL_FULL},
		{"nil", nil, false, true, pb.CloudControl_CLOUD_CONTROL_READ_ONLY},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := &pb.Session{Id: "session", RepoId: "repo", Title: "session title", Plan: "operator prompt", ServeError: "/private/serve/services.json: invalid service secret", ServiceLinks: []*pb.ServiceLink{{Name: "api", Url: "https://api.example.test"}}, BranchName: "branch", PrNumber: proto.Int32(42), BlockedReason: proto.String("blocked")}
			chat := &pb.AgentChatMetadata{Id: "chat", SessionId: "session", Title: "chat title", LastMessagePreview: "agent output"}
			originalSession := proto.Clone(session).(*pb.Session)
			originalChat := proto.Clone(chat).(*pb.AgentChatMetadata)
			wantSession := proto.Clone(session).(*pb.Session)
			wantChat := proto.Clone(chat).(*pb.AgentChatMetadata)
			wantSession.CloudControl = tc.mode
			if tc.private {
				wantSession.Plan = ""
				wantSession.ServiceLinks = nil
				wantSession.ServeError = ""
				wantChat.LastMessagePreview = ""
			}
			if tc.failClosed {
				wantSession = envelope.Header(wantSession)
				wantChat = envelope.Header(wantChat)
			}
			client := newTestClient(StreamStores{
				Sessions: &fakeSessionReader{sessions: []*pb.Session{session}},
				Chats:    &fakeChatReader{chats: []*pb.AgentChatMetadata{chat}},
			})
			client.cloudControl = tc.policy
			client.targetObjects = &targetFixture{objects: map[targetKey]CommandTargetObject{{"session", "session"}: {RepoID: "repo"}, {"repo", "repo"}: {RepoID: "repo"}}}
			snapshot, err := client.buildSnapshot(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(snapshot.Sessions) != 1 || !proto.Equal(snapshot.Sessions[0], wantSession) {
				t.Fatalf("snapshot sessions = %v, want %v", snapshot.Sessions, wantSession)
			}
			if len(snapshot.Chats) != 1 || !proto.Equal(snapshot.Chats[0], wantChat) {
				t.Fatalf("snapshot chats = %v, want %v", snapshot.Chats, wantChat)
			}
			out := make(chan *pb.DaemonEvent, 1)
			client.forwardEvent(context.Background(), StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_UPDATED, Session: session}}, out, nil)
			if delta := (<-out).GetSession(); delta.Kind != pb.SessionDelta_KIND_UPDATED || !proto.Equal(delta.Session, wantSession) {
				t.Fatalf("session delta = %v, want %v", delta, wantSession)
			}
			client.forwardEvent(context.Background(), StreamEvent{Chat: &ChatEvent{Kind: pb.ChatDelta_KIND_UPDATED, Chat: chat}}, out, nil)
			if delta := (<-out).GetChat(); delta.Kind != pb.ChatDelta_KIND_UPDATED || !proto.Equal(delta.Chat, wantChat) {
				t.Fatalf("chat delta = %v, want %v", delta, wantChat)
			}
			deletedSession := &pb.Session{Id: "deleted-session"}
			client.forwardEvent(context.Background(), StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_DELETED, Session: deletedSession}}, out, nil)
			if delta := (<-out).GetSession(); delta.Kind != pb.SessionDelta_KIND_DELETED || !proto.Equal(delta.Session, deletedSession) {
				t.Fatalf("deleted session delta = %v", delta)
			}
			deletedChat := &pb.AgentChatMetadata{Id: "deleted-chat"}
			client.forwardEvent(context.Background(), StreamEvent{Chat: &ChatEvent{Kind: pb.ChatDelta_KIND_DELETED, Chat: deletedChat}}, out, nil)
			if delta := (<-out).GetChat(); delta.Kind != pb.ChatDelta_KIND_DELETED || !proto.Equal(delta.Chat, deletedChat) {
				t.Fatalf("deleted chat delta = %v", delta)
			}
			if !proto.Equal(session, originalSession) || !proto.Equal(chat, originalChat) {
				t.Fatal("snapshot or delta mutated store-owned input")
			}
		})
	}
}

func TestCloudRedactionMixedRepos_Sessions_AC238101(t *testing.T) {
	c, _, targets := targetClient()
	c.cloudControl = switchOffPolicy(targetPolicy{machine: config.CloudControlFull, repos: map[string]config.CloudControlMode{"a": config.CloudControlPrivate, "b": config.CloudControlFull}})
	c.targetObjects = targets
	c.stores = StreamStores{Sessions: &fakeSessionReader{sessions: []*pb.Session{{Id: "sa", RepoId: "a", Plan: "secret"}, {Id: "sb", RepoId: "b", Plan: "public"}}}, Chats: &fakeChatReader{chats: []*pb.AgentChatMetadata{{Id: "ca", SessionId: "sa", LastMessagePreview: "secret"}, {Id: "cb", SessionId: "sb", LastMessagePreview: "public"}}}}
	snap, err := c.buildSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Sessions[0].Plan != "" || snap.Sessions[1].Plan != "public" || snap.Chats[0].LastMessagePreview != "" || snap.Chats[1].LastMessagePreview != "public" {
		t.Fatalf("mixed snapshot leaked or over-redacted: %v", snap)
	}
	out := make(chan *pb.DaemonEvent, 1)
	c.forwardEvent(context.Background(), StreamEvent{Session: &SessionEvent{Session: &pb.Session{Id: "sa", RepoId: "a", Plan: "secret"}}}, out, nil)
	if (<-out).GetSession().Session.Plan != "" {
		t.Fatal("private delta leaked")
	}
	c.forwardEvent(context.Background(), StreamEvent{Chat: &ChatEvent{Chat: &pb.AgentChatMetadata{Id: "cb", SessionId: "sb", LastMessagePreview: "public"}}}, out, nil)
	if (<-out).GetChat().Chat.LastMessagePreview != "public" {
		t.Fatal("full delta redacted")
	}
}

func TestCloudRedactionMixedCommandResults(t *testing.T) {
	c, _, _ := targetClient()
	c.cloudControl = switchOffPolicy(targetPolicy{machine: config.CloudControlFull, repos: map[string]config.CloudControlMode{"a": config.CloudControlPrivate, "b": config.CloudControlFull}})
	result := &pb.DaemonEvent{Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{Payload: &pb.CommandResult_ListNotes{ListNotes: &pb.ListNotesResponse{Notes: []*pb.Note{{Id: "na", RepoId: "a", Body: "secret"}, {Id: "nb", RepoId: "b", Body: "public"}, {Id: "unknown", Body: "unresolved"}}}}}}}
	cloned := proto.CloneOf(result)
	c.newCloudRedactor().redactForCloud(context.Background(), cloned)
	redacted := cloned.GetResult().GetListNotes()
	if redacted.Notes[0].Body != "" || redacted.Notes[1].Body != "public" || redacted.Notes[2].Body != "" {
		t.Fatalf("mixed result leaked or over-redacted: %v", redacted)
	}
	if result.GetResult().GetListNotes().Notes[0].Body != "secret" {
		t.Fatal("mutated result")
	}
}

func TestCloudRedactionBroadcastOrigin(t *testing.T) {
	c, _, _ := targetClient()
	c.cloudControl = switchOffPolicy(targetPolicy{machine: config.CloudControlFull, repos: map[string]config.CloudControlMode{"a": config.CloudControlPrivate, "b": config.CloudControlFull}})
	for _, tc := range []struct{ chat, body string }{{"ca", ""}, {"cb", "body"}, {"unknown", ""}, {"", "body"}} {
		got := &pb.BroadcastEgress{OriginChatId: tc.chat, Message: "body"}
		c.newCloudRedactor().redactForCloud(context.Background(), got)
		if got.Message != tc.body {
			t.Fatalf("origin=%q body=%q want=%q", tc.chat, got.Message, tc.body)
		}
	}
}

func TestCloudRedactionQueuedDeltaAfterRepoRemoval(t *testing.T) {
	c, _, targets := targetClient()
	c.cloudControl = switchOffPolicy(fixedCloudControl("full"))
	delete(targets.objects, targetKey{"repo", "a"})
	out := make(chan *pb.DaemonEvent, 1)
	c.forwardEvent(context.Background(), StreamEvent{Session: &SessionEvent{Session: &pb.Session{Id: "sa", RepoId: "a", Plan: "secret"}}}, out, nil)
	if (<-out).GetSession().GetSession().GetPlan() != "" {
		t.Fatal("queued delta leaked content after its repo registration disappeared")
	}
}

func TestCloudRedactionStripsProofPageKey_Sessions_AC278601(t *testing.T) {
	const page = "https://review.example.test/review/owner/repo/42?head=abc"
	session := &pb.Session{
		Id: "session", RepoId: "repo", PrNumber: proto.Int32(42),
		PrProofUrl: page + "#k=secret-page-key",
		Attention:  &pb.SessionAttention{ProofUrl: page + "#k=secret-page-key"},
		VerifyPark: &pb.SessionAttention{ProofUrl: page + "#k=secret-page-key"},
	}
	original := proto.Clone(session).(*pb.Session)
	client := newTestClient(StreamStores{Sessions: &fakeSessionReader{sessions: []*pb.Session{session}}})
	client.targetObjects = &targetFixture{objects: map[targetKey]CommandTargetObject{{"session", "session"}: {RepoID: "repo"}, {"repo", "repo"}: {RepoID: "repo"}}}
	assertNoKey := func(name string, got *pb.Session) {
		t.Helper()
		for _, u := range []string{got.GetPrProofUrl(), got.GetAttention().GetProofUrl(), got.GetVerifyPark().GetProofUrl()} {
			if u != page {
				t.Fatalf("%s proof URL = %q, want %q", name, u, page)
			}
		}
	}
	snapshot, err := client.buildSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Sessions) != 1 {
		t.Fatalf("snapshot sessions = %v", snapshot.Sessions)
	}
	assertNoKey("snapshot", snapshot.Sessions[0])
	out := make(chan *pb.DaemonEvent, 1)
	client.forwardEvent(context.Background(), StreamEvent{Session: &SessionEvent{Kind: pb.SessionDelta_KIND_UPDATED, Session: session}}, out, nil)
	assertNoKey("delta", (<-out).GetSession().GetSession())
	result := &pb.ListSessionsResponse{Sessions: []*pb.Session{proto.Clone(session).(*pb.Session)}}
	client.newCloudRedactor().redactForCloud(context.Background(), result)
	assertNoKey("result", result.GetSessions()[0])
	if !proto.Equal(session, original) {
		t.Fatal("redaction mutated the store-owned session, which local surfaces still open with the key")
	}
}

type egressCoverageEntry struct {
	name   string
	marker string
	build  func() proto.Message
	extra  func(proto.Message) []string
}

func newSwitchTestClient(policy CloudControlPolicy, keys SessionContentKeys) *StreamClient {
	c := newTestClient(StreamStores{})
	c.cloudControl = policy
	c.contentKeys = keys
	c.targetObjects = &targetFixture{objects: map[targetKey]CommandTargetObject{
		{"repo", "repo"}:    {RepoID: "repo", OriginURL: "https://github.com/acme/repo"},
		{"session", "sess"}: {RepoID: "repo"},
		{"chat", "chat"}:    {RepoID: "repo", SessionID: "sess"},
	}}
	return c
}

func newUnownedKeyManager(t *testing.T) *contentkeys.Manager {
	t.Helper()
	manager := contentkeys.New(contentkeys.Config{Roster: unownedRoster{}, Remote: &ContentKeyRemote{}})
	if manager.Sync(t.Context()) == nil {
		t.Fatal("unowned device unexpectedly synchronized")
	}
	return manager
}

func collectReachableBodyPaths(root protoreflect.MessageDescriptor) map[protoreflect.FullName][]protoreflect.FieldDescriptor {
	type queueItem struct {
		md   protoreflect.MessageDescriptor
		path []protoreflect.FieldDescriptor
	}
	sealedBodyName := (&pb.SealedBody{}).ProtoReflect().Descriptor().FullName()
	visited := map[protoreflect.FullName]bool{root.FullName(): true}
	paths := make(map[protoreflect.FullName][]protoreflect.FieldDescriptor)
	queue := []queueItem{{md: root}}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if hasExplicitBodyField(cur.md) {
			paths[cur.md.FullName()] = cur.path
		}
		fields := cur.md.Fields()
		for i := 0; i < fields.Len(); i++ {
			fd := fields.Get(i)
			var child protoreflect.MessageDescriptor
			if fd.IsMap() {
				if fd.MapValue().Kind() == protoreflect.MessageKind {
					child = fd.MapValue().Message()
				}
			} else if fd.Kind() == protoreflect.MessageKind {
				child = fd.Message()
			}
			if child == nil || child.FullName() == sealedBodyName || strings.HasPrefix(string(child.FullName()), "google.protobuf.") {
				continue
			}
			if visited[child.FullName()] {
				continue
			}
			visited[child.FullName()] = true
			nextPath := make([]protoreflect.FieldDescriptor, len(cur.path)+1)
			copy(nextPath, cur.path)
			nextPath[len(cur.path)] = fd
			queue = append(queue, queueItem{md: child, path: nextPath})
		}
	}
	return paths
}

func hasExplicitBodyField(md protoreflect.MessageDescriptor) bool {
	fields := md.Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		if envelope.HasExplicitMark(fd) && envelope.PartOf(fd) == pb.SealPart_SEAL_PART_BODY {
			return true
		}
	}
	return false
}

func materializeDaemonEventPath(path []protoreflect.FieldDescriptor, marker string) *pb.DaemonEvent {
	ev := &pb.DaemonEvent{}
	cur := ev.ProtoReflect()
	for _, fd := range path {
		seedRoutingHeaders(cur)
		if fd.IsMap() {
			m := cur.Mutable(fd).Map()
			k := nonZeroScalar(fd.MapKey()).MapKey()
			v := m.NewValue()
			m.Set(k, v)
			cur = m.Get(k).Message()
			continue
		}
		if fd.IsList() {
			list := cur.Mutable(fd).List()
			elem := list.NewElement()
			list.Append(elem)
			cur = list.Get(0).Message()
			continue
		}
		cur = cur.Mutable(fd).Message()
	}
	seedRoutingHeaders(cur)
	populateExplicitBodyFields(cur, marker)
	return ev
}

func seedRoutingHeaders(msg protoreflect.Message) {
	switch m := msg.Interface().(type) {
	case *pb.Session:
		m.Id = "sess"
		m.RepoId = "repo"
	case *pb.AgentChatMetadata:
		m.Id = "chat"
		m.SessionId = "sess"
	case *pb.ChatStatusDelta:
		m.SessionId = "sess"
		m.AgentSessionId = "chat"
	case *pb.HumanTaskNotice:
		m.HumanTaskId = "task"
		m.SessionId = "sess"
		m.AgentSessionId = "chat"
	case *pb.CronJob:
		m.Id = "cron-1"
		m.RepoId = "repo"
	case *pb.GitHubCallback:
		m.Id = "cb-1"
		m.TargetChatId = "chat"
	case *pb.BroadcastEgress:
		m.BroadcastId = "b-1"
		m.OriginChatId = "chat"
	case *pb.Note:
		m.Id = "note-1"
		m.RepoId = "repo"
	case *pb.AgentAccount:
		m.Id = "acct-1"
		m.Provider = "claude"
	case *pb.AgentAccountUsageReport:
		m.LocalAgentAccountId = "acct-1"
	case *pb.CommandResult:
		m.CommandId = "cmd-1"
	case *pb.SealedCommandError:
		m.CommandId = "cmd-1"
	}
}

func populateExplicitBodyFields(msg protoreflect.Message, marker string) {
	fields := msg.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		if !envelope.HasExplicitMark(fd) || envelope.PartOf(fd) != pb.SealPart_SEAL_PART_BODY {
			continue
		}
		fieldMarker := fmt.Sprintf("%s-%s", marker, fd.Name())
		setFieldWithMarker(msg, fd, fieldMarker, 0)
	}
}

func setFieldWithMarker(msg protoreflect.Message, fd protoreflect.FieldDescriptor, marker string, depth int) {
	if fd.IsMap() {
		m := msg.Mutable(fd).Map()
		k := nonZeroScalar(fd.MapKey()).MapKey()
		if fd.MapValue().Kind() == protoreflect.MessageKind {
			v := m.NewValue()
			populateAllFieldsWithMarker(v.Message(), marker, depth+1)
			m.Set(k, v)
		} else {
			m.Set(k, markerScalar(fd.MapValue(), marker))
		}
		return
	}
	if fd.IsList() {
		list := msg.Mutable(fd).List()
		if fd.Kind() == protoreflect.MessageKind {
			elem := list.NewElement()
			populateAllFieldsWithMarker(elem.Message(), marker, depth+1)
			list.Append(elem)
		} else {
			list.Append(markerScalar(fd, marker))
		}
		return
	}
	if fd.Kind() == protoreflect.MessageKind {
		child := msg.Mutable(fd).Message()
		populateAllFieldsWithMarker(child, marker, depth+1)
		return
	}
	msg.Set(fd, markerScalar(fd, marker))
}

func populateAllFieldsWithMarker(msg protoreflect.Message, marker string, depth int) {
	if depth > 4 {
		return
	}
	if msg.Descriptor().FullName() == "google.protobuf.Timestamp" {
		proto.Merge(msg.Interface(), timestamppb.New(time.Unix(1_700_000_000, 0)))
		return
	}
	fields := msg.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		if oneof := fd.ContainingOneof(); oneof != nil && !oneof.IsSynthetic() && msg.WhichOneof(oneof) != nil {
			continue
		}
		setFieldWithMarker(msg, fd, marker, depth)
	}
}

func markerScalar(fd protoreflect.FieldDescriptor, marker string) protoreflect.Value {
	switch fd.Kind() {
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(marker)
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes([]byte(marker))
	default:
		return nonZeroScalar(fd)
	}
}

func scanSurvivingBodyFields(msg protoreflect.Message, prefix string, out *[]string) {
	sealedBodyName := (&pb.SealedBody{}).ProtoReflect().Descriptor().FullName()
	msg.Range(func(fd protoreflect.FieldDescriptor, val protoreflect.Value) bool {
		if fd.Name() == envelope.SealedBodyFieldName && fd.Kind() == protoreflect.MessageKind && fd.Message().FullName() == sealedBodyName {
			return true
		}
		loc := prefix + "." + string(fd.Name())
		if envelope.HasExplicitMark(fd) && envelope.PartOf(fd) == pb.SealPart_SEAL_PART_BODY {
			*out = append(*out, fmt.Sprintf("body field survived: %s", loc))
			return true
		}
		if fd.IsMap() {
			if fd.MapValue().Kind() == protoreflect.MessageKind {
				val.Map().Range(func(_ protoreflect.MapKey, mv protoreflect.Value) bool {
					scanSurvivingBodyFields(mv.Message(), loc, out)
					return true
				})
			}
			return true
		}
		if fd.IsList() {
			if fd.Kind() == protoreflect.MessageKind {
				list := val.List()
				for i := 0; i < list.Len(); i++ {
					scanSurvivingBodyFields(list.Get(i).Message(), fmt.Sprintf("%s[%d]", loc, i), out)
				}
			}
			return true
		}
		if fd.Kind() == protoreflect.MessageKind && !strings.HasPrefix(string(fd.Message().FullName()), "google.protobuf.") {
			scanSurvivingBodyFields(val.Message(), loc, out)
		}
		return true
	})
}

func seededRedactContentEntries() []egressCoverageEntry {
	return []egressCoverageEntry{
		{
			name: "Session", marker: "egress-marker-session",
			build: func() proto.Message {
				return &pb.Session{
					Id: "sess", RepoId: "repo", Title: "egress-marker-session-title", Plan: "egress-marker-session-plan",
					BranchName: "egress-marker-session-branch", ServeError: "egress-marker-session-serve",
					Attention:   &pb.SessionAttention{Kind: pb.AttentionKind_ATTENTION_KIND_REVIEW, Sentence: "egress-marker-session-att"},
					TrackerRank: &pb.TrackerRank{TierSource: "egress-marker-session-rank"},
				}
			},
		},
		{
			name: "AgentChatMetadata", marker: "egress-marker-chat",
			build: func() proto.Message {
				return &pb.AgentChatMetadata{Id: "chat", SessionId: "sess", Title: "egress-marker-chat-title", LastMessagePreview: "egress-marker-chat-preview"}
			},
		},
		{
			name: "ChatStatusDelta", marker: "egress-marker-status",
			build: func() proto.Message {
				return &pb.ChatStatusDelta{SessionId: "sess", AgentSessionId: "chat", WaitingReason: "egress-marker-status-wait"}
			},
		},
		{
			name: "HumanTaskNotice", marker: "egress-marker-task",
			build: func() proto.Message {
				return &pb.SessionDelta{HumanTaskNotice: &pb.HumanTaskNotice{HumanTaskId: "task", SessionId: "sess", AgentSessionId: "chat", Title: "egress-marker-task-title", Body: "egress-marker-task-body", Options: []string{"egress-marker-task-option"}}}
			},
		},
		{
			name: "CommandResult", marker: "egress-marker-cmderr",
			build: func() proto.Message {
				return &pb.CommandResult{CommandId: "cmd-1", Error: "egress-marker-cmderr-text", ErrorCode: pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION}
			},
		},
		{
			name: "SealedCommandError", marker: "egress-marker-sealederr",
			build: func() proto.Message {
				return &pb.SealedCommandError{CommandId: "cmd-1", Error: "egress-marker-sealederr-text"}
			},
		},
		{
			name: "GetChatTranscriptResponse", marker: "egress-marker-transcript",
			build: func() proto.Message {
				return &pb.GetChatTranscriptResponse{Exists: true, FinalAssistantText: "egress-marker-transcript-final", Reason: "egress-marker-transcript-reason", Messages: []*pb.ChatMessage{{Text: "egress-marker-transcript-msg"}}}
			},
		},
		{
			name: "TrackerIssue", marker: "egress-marker-issue",
			build: func() proto.Message {
				return &pb.TrackerIssue{ExternalId: "ENG-1", Title: "egress-marker-issue-title", Description: "egress-marker-issue-desc", BranchName: "egress-marker-issue-branch", Url: "egress-marker-issue-url", State: "egress-marker-issue-state", ExistingBranch: "egress-marker-issue-existing"}
			},
		},
		{
			name: "GitHubCallback", marker: "egress-marker-callback",
			build: func() proto.Message {
				return &pb.GitHubCallback{Id: "cb-1", TargetChatId: "chat", Message: "egress-marker-callback-msg"}
			},
		},
		{
			name: "BroadcastEgress", marker: "egress-marker-broadcast",
			build: func() proto.Message {
				return &pb.BroadcastEgress{BroadcastId: "b-1", OriginChatId: "chat", Message: "egress-marker-broadcast-msg"}
			},
		},
		{
			name: "CronJob", marker: "egress-marker-cron",
			build: func() proto.Message {
				return &pb.CronJob{Id: "cron-1", RepoId: "repo", Name: "nightly", Prompt: "egress-marker-cron-prompt", GateCommand: "egress-marker-cron-gate"}
			},
		},
		{
			name: "Note", marker: "egress-marker-note",
			build: func() proto.Message {
				return &pb.Note{Id: "note-1", RepoId: "repo", Body: "egress-marker-note-body"}
			},
			extra: func(m proto.Message) []string {
				if m.(*pb.Note).GetBody() != "" {
					return []string{"Note.body survived"}
				}
				return nil
			},
		},
		{
			name: "AgentAccount", marker: "egress-marker-account",
			build: func() proto.Message {
				return &pb.AgentAccount{Id: "acct-1", Provider: "claude", Label: "egress-marker-account-label", LastTestError: "egress-marker-account-err", Usage: &pb.UsageSnapshot{PlanTier: "egress-marker-account-tier"}}
			},
		},
		{
			name: "AgentAccountUsageReport", marker: "egress-marker-usage",
			build: func() proto.Message {
				return &pb.AgentAccountUsageReport{LocalAgentAccountId: "acct-1", Usage: &pb.UsageSnapshot{Status: "egress-marker-usage-status", PlanTier: "egress-marker-usage-tier", Util_5H: 0.5}}
			},
		},
	}
}

func checkEgressCoverage(redactFn func(entry egressCoverageEntry, msg proto.Message), entries []egressCoverageEntry) []string {
	var violations []string
	for _, entry := range entries {
		msg := entry.build()
		redactFn(entry, msg)
		scanSurvivingBodyFields(msg.ProtoReflect(), entry.name, &violations)
		if entry.extra != nil {
			violations = append(violations, entry.extra(msg)...)
		}
		raw, err := proto.Marshal(msg)
		if err != nil {
			violations = append(violations, fmt.Sprintf("%s: marshal error: %v", entry.name, err))
			continue
		}
		if bytes.Contains(raw, []byte(entry.marker)) {
			violations = append(violations, fmt.Sprintf("%s: marker %q survived in serialized bytes", entry.name, entry.marker))
		}
	}
	return violations
}

func TestEgressFailsClosedUnderSwitch_TerminalEncryption_AC295901(t *testing.T) {
	paths := collectReachableBodyPaths((&pb.DaemonEvent{}).ProtoReflect().Descriptor())
	if len(paths) == 0 {
		t.Fatal("DaemonEvent walk found zero body-bearing message descriptors")
	}

	entries := seededRedactContentEntries()
	for fullName, path := range paths {
		p := path
		name := string(fullName)
		marker := "egress-walk-" + strings.ReplaceAll(name, ".", "-")
		entries = append(entries, egressCoverageEntry{
			name:   "DaemonEvent->" + name,
			marker: marker,
			build: func() proto.Message {
				return materializeDaemonEventPath(p, marker)
			},
		})
	}

	modes := []struct {
		name   string
		client func(t *testing.T) *StreamClient
	}{
		{
			name: "no_content_keys",
			client: func(t *testing.T) *StreamClient {
				return newSwitchTestClient(switchOnPolicy(fixedCloudControl("full")), nil)
			},
		},
		{
			name: "legacy_keyless_org",
			client: func(t *testing.T) *StreamClient {
				return newSwitchTestClient(switchOnPolicy(fixedCloudControl("full")), egressKeys{})
			},
		},
		{
			name: "unowned_key_manager",
			client: func(t *testing.T) *StreamClient {
				return newSwitchTestClient(switchOnPolicy(fixedCloudControl("full")), newUnownedKeyManager(t))
			},
		},
		{
			name: "nil_policy_fails_closed",
			client: func(t *testing.T) *StreamClient {
				return newSwitchTestClient(nil, nil)
			},
		},
	}

	for _, tc := range modes {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.client(t)
			violations := checkEgressCoverage(func(_ egressCoverageEntry, msg proto.Message) {
				r := c.newCloudRedactor()
				r.scope = []string{"repo"}
				r.redactForCloud(t.Context(), msg)
			}, entries)
			if len(violations) > 0 {
				t.Fatalf("egress leaked body fields under switch:\n%s", strings.Join(violations, "\n"))
			}
		})
	}

	t.Run("detects_surviving_marker_when_rule_omitted", func(t *testing.T) {
		c := newSwitchTestClient(switchOnPolicy(fixedCloudControl("full")), nil)
		violations := checkEgressCoverage(func(entry egressCoverageEntry, msg proto.Message) {
			if entry.name == "TrackerIssue" {
				return
			}
			r := c.newCloudRedactor()
			r.scope = []string{"repo"}
			r.redactForCloud(t.Context(), msg)
		}, seededRedactContentEntries())
		if len(violations) == 0 {
			t.Fatal("coverage check failed to detect surviving marker when TrackerIssue rule was omitted")
		}
		if !strings.Contains(strings.Join(violations, "\n"), "TrackerIssue") {
			t.Fatalf("expected violation naming TrackerIssue, got: %v", violations)
		}
	})
}

func TestRedactUnderSwitch_TerminalEncryption_AC295901(t *testing.T) {
	scenarios := []struct {
		name   string
		scope  []string
		client func(t *testing.T) *StreamClient
	}{
		{
			name:  "no_key_manager",
			scope: []string{"repo"},
			client: func(t *testing.T) *StreamClient {
				return newSwitchTestClient(switchOnPolicy(fixedCloudControl("full")), nil)
			},
		},
		{
			name:  "unknown_scope",
			scope: []string{"unknown-repo"},
			client: func(t *testing.T) *StreamClient {
				return newSwitchTestClient(switchOnPolicy(fixedCloudControl("full")), egressKeys{key: bytes.Repeat([]byte{1}, 32), held: true})
			},
		},
		{
			name:  "legacy_keyless_org",
			scope: []string{"repo"},
			client: func(t *testing.T) *StreamClient {
				return newSwitchTestClient(switchOnPolicy(fixedCloudControl("full")), egressKeys{})
			},
		},
		{
			name:  "unowned_manager",
			scope: []string{"repo"},
			client: func(t *testing.T) *StreamClient {
				return newSwitchTestClient(switchOnPolicy(fixedCloudControl("full")), newUnownedKeyManager(t))
			},
		},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			c := sc.client(t)
			redact := func(msg proto.Message) {
				r := c.newCloudRedactor()
				r.scope = sc.scope
				r.redactForCloud(t.Context(), msg)
			}

			transcript := &pb.GetChatTranscriptResponse{
				Exists:             true,
				Messages:           []*pb.ChatMessage{{Text: "secret transcript"}},
				FinalAssistantText: "secret final",
				Reason:             "secret reason",
			}
			redact(transcript)
			if !transcript.GetExists() || len(transcript.GetMessages()) != 0 || transcript.GetFinalAssistantText() != "" || transcript.GetReason() != "" || transcript.GetSealedBody() != nil {
				t.Fatalf("transcript leaked under switch: %v", transcript)
			}

			issue := &pb.TrackerIssue{ExternalId: "ENG-1", Title: "Title", Description: "secret desc"}
			redact(issue)
			if issue.GetTitle() != "" || issue.GetDescription() != "" || issue.GetSealedBody() != nil {
				t.Fatalf("tracker issue leaked under switch: %v", issue)
			}

			cron := &pb.CronJob{Id: "c1", RepoId: "repo", Name: "nightly", Prompt: "secret prompt", GateCommand: "secret gate"}
			if sc.name == "unknown_scope" {
				cron.RepoId = "unknown-repo"
			}
			redact(cron)
			if cron.GetName() != "nightly" || cron.GetPrompt() != "" || cron.GetGateCommand() != "" || cron.GetSealedBody() != nil {
				t.Fatalf("cron job leaked under switch: %v", cron)
			}

			note := &pb.Note{Id: "n1", RepoId: "repo", Body: "secret note"}
			redact(note)
			if note.GetId() != "n1" || note.GetBody() != "" {
				t.Fatalf("note leaked under switch: %v", note)
			}

			cb := &pb.GitHubCallback{Id: "cb1", TargetChatId: "chat", Message: "secret cb"}
			if sc.name == "unknown_scope" {
				cb.TargetChatId = "unknown-chat"
			}
			redact(cb)
			if cb.GetId() != "cb1" || cb.GetMessage() != "" || cb.GetSealedBody() != nil {
				t.Fatalf("callback leaked under switch: %v", cb)
			}

			bcast := &pb.BroadcastEgress{BroadcastId: "b1", OriginChatId: "chat", Message: "secret bcast"}
			if sc.name == "unknown_scope" {
				bcast.OriginChatId = "unknown-chat"
			}
			redact(bcast)
			if bcast.GetBroadcastId() != "b1" || bcast.GetMessage() != "" || bcast.GetSealedBody() != nil {
				t.Fatalf("broadcast leaked under switch: %v", bcast)
			}

			sess := &pb.Session{Id: "sess", RepoId: "repo", Title: "secret title", Plan: "secret plan", BranchName: "secret-branch"}
			if sc.name == "unknown_scope" {
				sess.RepoId = "unknown-repo"
			}
			redact(sess)
			if sess.GetId() != "sess" || sess.GetTitle() != "" || sess.GetPlan() != "" || sess.GetBranchName() != "" || sess.GetSealedBody() != nil {
				t.Fatalf("session leaked under switch: %v", sess)
			}

			chat := &pb.AgentChatMetadata{Id: "chat", SessionId: "sess", Title: "secret title", LastMessagePreview: "secret preview"}
			if sc.name == "unknown_scope" {
				chat.SessionId = "unknown-sess"
			}
			redact(chat)
			if chat.GetId() != "chat" || chat.GetTitle() != "" || chat.GetLastMessagePreview() != "" || chat.GetSealedBody() != nil {
				t.Fatalf("chat leaked under switch: %v", chat)
			}

			status := &pb.ChatStatusDelta{SessionId: "sess", AgentSessionId: "chat", Status: pb.ChatStatus_CHAT_STATUS_WAITING, WaitingReason: "secret wait"}
			wantSessionID := "sess"
			if sc.name == "unknown_scope" {
				status.SessionId = "unknown-sess"
				wantSessionID = "unknown-sess"
			}
			redact(status)
			if status.GetSessionId() != wantSessionID || status.GetWaitingReason() != "" || status.GetSealedBody() != nil {
				t.Fatalf("chat status leaked under switch: %v", status)
			}

			acct := &pb.AgentAccount{Id: "acct-1", Provider: "claude", Label: "Work", LastTestError: "secret err", Usage: &pb.UsageSnapshot{PlanTier: "max"}}
			redact(acct)
			if acct.GetId() != "acct-1" || acct.GetLabel() != "" || acct.GetLastTestError() != "" || acct.GetUsage() != nil || acct.GetSealedBody() != nil {
				t.Fatalf("agent account leaked under switch: %v", acct)
			}

			usage := &pb.AgentAccountUsageReport{LocalAgentAccountId: "acct-1", Usage: &pb.UsageSnapshot{Util_5H: 0.7, PlanTier: "max"}}
			redact(usage)
			if usage.GetLocalAgentAccountId() != "acct-1" || usage.GetUsage() != nil || usage.GetSealedBody() != nil {
				t.Fatalf("usage report leaked under switch: %v", usage)
			}
		})
	}

	t.Run("webhook_plaintext_exception_kept_while_session_fails_closed", func(t *testing.T) {
		c := newSwitchTestClient(switchOnPolicy(fixedCloudControl("full")), nil)
		c.webhookFullOrgs.replace([]string{"org-full"}, 1)
		delta := c.buildSessionDelta(t.Context(), &SessionEvent{
			Kind: pb.SessionDelta_KIND_CREATED,
			Session: &pb.Session{
				Id:             "sess",
				RepoId:         "repo",
				OrganizationId: "org-full",
				Title:          "webhook title",
				BranchName:     "feat/webhook",
				Plan:           "secret plan",
			},
		})
		c.newCloudRedactor().redactForCloud(t.Context(), delta)
		if delta.GetWebhookPlaintext().GetTitle() != "webhook title" || delta.GetWebhookPlaintext().GetBranchName() != "feat/webhook" {
			t.Fatalf("webhook plaintext exception stripped under switch: %v", delta.GetWebhookPlaintext())
		}
		if delta.GetSession().GetTitle() != "" || delta.GetSession().GetPlan() != "" || delta.GetSession().GetBranchName() != "" || delta.GetSession().GetSealedBody() != nil {
			t.Fatalf("session body leaked alongside webhook plaintext: %v", delta.GetSession())
		}
	})
}
