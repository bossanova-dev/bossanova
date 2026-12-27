package cloudrpc

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/domain/rpcerr"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const refusalOrg = "org-refusal"

func refusalFixtures() map[protoreflect.FullName]proto.Message {
	return map[protoreflect.FullName]proto.Message{
		"bossanova.v1.ProxyCreateSessionRequest":      &pb.ProxyCreateSessionRequest{DaemonId: "d-1", RepoId: "repo-1", OrganizationId: refusalOrg, Title: "secret title", Plan: "secret plan"},
		"bossanova.v1.ProxySendChatMessageRequest":    &pb.ProxySendChatMessageRequest{AgentSessionId: "chat-1", OrganizationId: refusalOrg, Message: "secret message"},
		"bossanova.v1.ProxyAnswerChatQuestionRequest": &pb.ProxyAnswerChatQuestionRequest{AgentSessionId: "chat-1", QuestionId: "q-1", OrganizationId: refusalOrg, Answer: &pb.ProxyAnswerChatQuestionRequest_Text{Text: "secret answer"}},
		"bossanova.v1.ProxyAnswerHumanTaskRequest":    &pb.ProxyAnswerHumanTaskRequest{SessionId: "sess-1", AgentSessionId: "chat-1", HumanTaskId: "task-1", OrganizationId: refusalOrg, Answer: "secret answer", ConfidenceReason: "secret reason"},
		"bossanova.v1.ProxyCreateCronJobRequest":      &pb.ProxyCreateCronJobRequest{RepoId: "repo-1", OrganizationId: refusalOrg, Name: "nightly", Prompt: "secret prompt"},
		"bossanova.v1.ProxyUpdateCronJobRequest":      &pb.ProxyUpdateCronJobRequest{Id: "cron-1", OrganizationId: refusalOrg, Prompt: proto.String("secret prompt")},
		"bossanova.v1.ProxyCreateNoteRequest":         &pb.ProxyCreateNoteRequest{RepoId: "repo-1", OrganizationId: refusalOrg, Body: "secret note", Tags: []string{"lesson"}},
		"bossanova.v1.ProxyUpdateNoteRequest":         &pb.ProxyUpdateNoteRequest{RepoId: "repo-1", Id: "note-1", OrganizationId: refusalOrg, Body: proto.String("secret note")},
		"bossanova.v1.CreateSavedViewRequest":         &pb.CreateSavedViewRequest{Name: "secret view"},
		"bossanova.v1.UpdateSavedViewRequest":         &pb.UpdateSavedViewRequest{Id: "view-1", Name: proto.String("secret view")},
		"bossanova.v1.UpdateUserPreferencesRequest":   &pb.UpdateUserPreferencesRequest{IsIdleShown: proto.Bool(true)},
		"bossanova.v1.ProxyAddAgentAccountRequest":    &pb.ProxyAddAgentAccountRequest{Provider: "claude", Label: "secret label", Credential: []byte("secret credential")},
		"bossanova.v1.ProxySaveAgentRequest":          &pb.ProxySaveAgentRequest{DaemonId: "d-1", Name: "goose", VariableName: "KEY", VariableValue: "secret key"},
		"bossanova.v1.ProxyUpdateAgentAccountRequest": &pb.ProxyUpdateAgentAccountRequest{Id: "acct-1", Label: proto.String("secret label")},
		"bossanova.v1.CreateOrganizationNoteRequest":  &pb.CreateOrganizationNoteRequest{OrganizationId: refusalOrg, Body: "secret note", Tags: []string{"secret-tag"}},
		"bossanova.v1.UpdateOrganizationNoteRequest":  &pb.UpdateOrganizationNoteRequest{OrganizationId: refusalOrg, Id: "note-1", Body: proto.String("secret note"), Tags: &pb.NoteTagSet{Tags: []string{"secret-tag"}}},
		"bossanova.v1.CreateTriggerRequest":           &pb.CreateTriggerRequest{OrganizationId: refusalOrg, Name: "secret trigger", TriggerType: "http", Launch: &pb.TriggerLaunchSettings{PromptTemplate: "secret prompt"}},
		"bossanova.v1.UpdateTriggerRequest":           &pb.UpdateTriggerRequest{OrganizationId: refusalOrg, Id: "tr-1", Name: proto.String("secret trigger"), Launch: &pb.TriggerLaunchSettings{PromptTemplate: "secret prompt"}},
	}
}

type refusalCase struct {
	name    string
	cause   error
	install func(*RemoteClient)
}

func refusalCases() []refusalCase {
	daemon := func(sealer sealedBodyOpener) func(*RemoteClient) {
		return func(c *RemoteClient) {
			c.sealed.useSessionClient(c.rpc)
			c.sealed.useFallback(newDaemonSealedOpener(func() sealedBodyOpener { return sealer }))
		}
	}
	return []refusalCase{
		{name: "no key source", cause: errNoKeySource, install: func(*RemoteClient) {}},
		{name: "key cache answers legacy", cause: errLegacyOrganization, install: func(c *RemoteClient) {
			var keys contentKeyReader = stubSealingKeys{}
			c.sealed.keys.Store(&keys)
		}},
		{name: "daemon answers legacy", cause: errLegacyOrganization, install: daemon(&keyHoldingDaemon{legacyOrgs: map[string]bool{refusalOrg: true, "": true}})},
		{name: "no daemon client", cause: errDaemonUnavailable, install: daemon(nil)},
		{name: "daemon unavailable", cause: errDaemonUnavailable, install: daemon(&keyHoldingDaemon{refuse: connect.CodeUnavailable})},
		{name: "daemon too old", cause: errDaemonUnavailable, install: daemon(&keyHoldingDaemon{refuse: connect.CodeUnimplemented})},
	}
}

type refusalOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler

	mu    sync.Mutex
	calls map[string]int
}

func (*refusalOrchestrator) GetTrigger(context.Context, *connect.Request[pb.GetTriggerRequest]) (*connect.Response[pb.GetTriggerResponse], error) {
	return connect.NewResponse(&pb.GetTriggerResponse{Trigger: &pb.Trigger{Id: "tr-1", OrganizationId: refusalOrg, Name: "stored", Launch: &pb.TriggerLaunchSettings{PromptTemplate: "stored"}}}), nil
}

func (*refusalOrchestrator) ListSavedViews(context.Context, *connect.Request[pb.ListSavedViewsRequest]) (*connect.Response[pb.ListSavedViewsResponse], error) {
	return connect.NewResponse(&pb.ListSavedViewsResponse{}), nil
}

func (*refusalOrchestrator) GetUserPreferences(context.Context, *connect.Request[pb.GetUserPreferencesRequest]) (*connect.Response[pb.GetUserPreferencesResponse], error) {
	return connect.NewResponse(&pb.GetUserPreferencesResponse{}), nil
}

func (o *refusalOrchestrator) received(procedure string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls[procedure]
}

func serveRefusalOrchestrator(t *testing.T) (*refusalOrchestrator, string) {
	t.Helper()
	fake := &refusalOrchestrator{calls: map[string]int{}}
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(fake)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		fake.calls[r.URL.Path]++
		fake.mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return fake, srv.URL
}

func orchestratorMethods() map[protoreflect.FullName]protoreflect.MethodDescriptor {
	service := pb.File_bossanova_v1_orchestrator_proto.Services().ByName("OrchestratorService")
	methods := make(map[protoreflect.FullName]protoreflect.MethodDescriptor)
	for i := 0; i < service.Methods().Len(); i++ {
		m := service.Methods().Get(i)
		methods[m.Input().FullName()] = m
	}
	return methods
}

func procedurePath(m protoreflect.MethodDescriptor) string {
	return "/" + string(m.Parent().FullName()) + "/" + string(m.Name())
}

func callProcedure(ctx context.Context, c *RemoteClient, method protoreflect.MethodDescriptor, msg proto.Message) error {
	fn := reflect.ValueOf(c.rpc).MethodByName(string(method.Name()))
	req := reflect.New(fn.Type().In(1).Elem())
	req.Elem().FieldByName("Msg").Set(reflect.ValueOf(msg))
	out := fn.Call([]reflect.Value{reflect.ValueOf(ctx), req})
	err, _ := out[len(out)-1].Interface().(error)
	return err
}

func TestRemoteRefusesUnsealableRequests_TerminalEncryption_AC294101(t *testing.T) {
	methods := orchestratorMethods()
	fixtures := refusalFixtures()
	for name := range sealedRequestIdentities {
		if fixtures[name] == nil {
			t.Fatalf("sealed request type %s has no refusal fixture", name)
		}
	}
	for _, tc := range refusalCases() {
		t.Run(tc.name, func(t *testing.T) {
			for name, msg := range refusalFixtures() {
				fake, url := serveRefusalOrchestrator(t)
				client := NewRemote(url, "token", nil)
				tc.install(client)
				method := methods[name]
				err := callProcedure(t.Context(), client, method, msg)
				assertCannotSeal(t, err, tc.cause)
				if got := fake.received(procedurePath(method)); got != 0 {
					t.Fatalf("%s: orchestrator received %d %s requests, want 0", name, got, method.Name())
				}
			}
		})
	}
}

func TestRemoteRefusesUnhashableNoteTagFilters_TerminalEncryption_AC294101(t *testing.T) {
	for _, tc := range refusalCases() {
		t.Run(tc.name, func(t *testing.T) {
			fake, url := serveRefusalOrchestrator(t)
			client := NewRemote(url, "token", nil)
			tc.install(client)
			_, err := client.ListOrganizationNotes(t.Context(), &pb.ListOrganizationNotesRequest{OrganizationId: refusalOrg, Tags: []string{"secret-tag"}})
			assertCannotSeal(t, err, tc.cause)
			if got := fake.received(bossanovav1connect.OrchestratorServiceListOrganizationNotesProcedure); got != 0 {
				t.Fatalf("orchestrator received %d ListOrganizationNotes requests, want 0", got)
			}
		})
	}
}

func TestRemoteSendsRequestsWithoutContentWithoutKeys_TerminalEncryption_AC294101(t *testing.T) {
	fake, url := serveRefusalOrchestrator(t)
	client := NewRemote(url, "token", nil)
	presealed := &pb.SealedBody{KeyRef: &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: refusalOrg, KeyVersion: 1}, Ciphertext: []byte("sealed")}
	for _, msg := range []proto.Message{
		&pb.UpdateTriggerRequest{OrganizationId: refusalOrg, Id: "tr-1", IsEnabled: proto.Bool(false)},
		&pb.ProxySendChatMessageRequest{AgentSessionId: "chat-1", OrganizationId: refusalOrg, SealedBody: presealed},
	} {
		method := orchestratorMethods()[msg.ProtoReflect().Descriptor().FullName()]
		err := callProcedure(t.Context(), client, method, msg)
		if connect.CodeOf(err) != connect.CodeUnimplemented {
			t.Fatalf("%s err = %v, want the orchestrator's Unimplemented answer", method.Name(), err)
		}
		if got := fake.received(procedurePath(method)); got != 1 {
			t.Fatalf("orchestrator received %d %s requests, want 1", got, method.Name())
		}
	}
}

func TestSealedRootRequestsHaveSealOrRefusePath_TerminalEncryption_AC294102(t *testing.T) {
	service := pb.File_bossanova_v1_orchestrator_proto.Services().ByName("OrchestratorService")
	var sealedRoots int
	for i := 0; i < service.Methods().Len(); i++ {
		m := service.Methods().Get(i)
		if !envelope.IsSealedRoot(m.Input()) {
			continue
		}
		sealedRoots++
		if _, ok := sealedRequestIdentities[m.Input().FullName()]; !ok {
			t.Errorf("%s takes sealed root %s, which has no seal-or-refuse entry in sealedRequestIdentities", m.Name(), m.Input().FullName())
		}
		if !sealedRequestProcedures()[procedurePath(m)] {
			t.Errorf("%s is not refused unsigned by the signing transport", procedurePath(m))
		}
	}
	if sealedRoots == 0 {
		t.Fatal("no OrchestratorService method takes a sealed root; the descriptor walk is broken")
	}
}

type nilResponseSigner struct{}

func (nilResponseSigner) SignCloudRequest(context.Context, *pb.SignCloudRequestRequest) (*pb.SignCloudRequestResponse, error) {
	return nil, nil
}

func TestDeviceSigningTransportRefusesUnsignableSealedRequests_TerminalEncryption_AC294103(t *testing.T) {
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	for _, tc := range []struct {
		name   string
		signer func(origin string) cloudRequestSigner
	}{
		{name: "nil signer", signer: func(string) cloudRequestSigner { return nil }},
		{name: "signer error", signer: func(string) cloudRequestSigner { return cloudSigningDaemon{key: key, unavailable: true} }},
		{name: "nil signature", signer: func(string) cloudRequestSigner { return nilResponseSigner{} }},
		{name: "origin mismatch", signer: func(string) cloudRequestSigner { return cloudSigningDaemon{key: key, origin: "https://other.test"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake, url := serveRefusalOrchestrator(t)
			client := NewRemote(url, "token", NewDeviceSigningTransport(url, tc.signer(url), nil))
			readySealing{chats: []string{"chat-1"}}.install(client)

			_, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{AgentSessionId: "chat-1", Message: "secret message"})
			assertCannotSeal(t, err, errUnsigned)
			if got := rpcerr.Message(err); got != cannotSealText {
				t.Fatalf("RPCMessage = %q, want %q", got, cannotSealText)
			}
			if got := fake.received(bossanovav1connect.OrchestratorServiceProxySendChatMessageProcedure); got != 0 {
				t.Fatalf("orchestrator received %d unsigned ProxySendChatMessage requests, want 0", got)
			}

			if _, err := client.rpc.ProxyListSessions(t.Context(), connect.NewRequest(&pb.ProxyListSessionsRequest{})); connect.CodeOf(err) != connect.CodeUnimplemented {
				t.Fatalf("unsigned ProxyListSessions err = %v, want it sent and answered Unimplemented", err)
			}
			if got := fake.received(bossanovav1connect.OrchestratorServiceProxyListSessionsProcedure); got != 1 {
				t.Fatalf("orchestrator received %d ProxyListSessions requests, want 1", got)
			}
		})
	}
}

type refusingOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
}

var admissionRefusalText = daemoncaps.DeviceVerificationRequiredText("mac-mini")

func (refusingOrchestrator) ProxyGetChatTranscript(context.Context, *connect.Request[pb.ProxyGetChatTranscriptRequest]) (*connect.Response[pb.ProxyGetChatTranscriptResponse], error) {
	return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(admissionRefusalText))
}

func (refusingOrchestrator) ProxyAttachSession(context.Context, *connect.Request[pb.ProxyAttachSessionRequest], *connect.ServerStream[pb.ProxyAttachSessionResponse]) error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New(admissionRefusalText))
}

func assertRefusalPassedThrough(t *testing.T, what string, err error) {
	t.Helper()
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || rpcerr.KindOf(err) != rpcerr.FailedPrecondition {
		t.Fatalf("%s err = %v, want FailedPrecondition", what, err)
	}
	if got := rpcerr.Message(err); got != admissionRefusalText {
		t.Fatalf("%s RPCMessage = %q, want %q unchanged", what, got, admissionRefusalText)
	}
}

func TestRemoteShowsAdmissionRefusalUnchanged_TerminalEncryption_AC294104(t *testing.T) {
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(refusingOrchestrator{})
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := NewRemote(srv.URL, "token", nil)

	_, err := client.GetChatTranscript(t.Context(), &pb.GetChatTranscriptRequest{SessionId: "sess-1", AgentSessionId: "chat-1"})
	assertRefusalPassedThrough(t, "GetChatTranscript", err)

	stream, err := client.AttachSession(t.Context(), "sess-1")
	if err != nil {
		assertRefusalPassedThrough(t, "AttachSession", err)
		return
	}
	defer func() { _ = stream.Close() }()
	if stream.Receive() {
		t.Fatal("attach stream delivered an event, want the refusal")
	}
	assertRefusalPassedThrough(t, "attach stream Err", stream.Err())
}
