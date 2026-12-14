package cloudrpc

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/domain/rpc"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type sealedSessionOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	session *pb.Session
}

func (s sealedSessionOrchestrator) ProxyListSessions(context.Context, *connect.Request[pb.ProxyListSessionsRequest]) (*connect.Response[pb.ProxyListSessionsResponse], error) {
	return connect.NewResponse(&pb.ProxyListSessionsResponse{Sessions: []*pb.Session{proto.CloneOf(s.session)}}), nil
}
func (s sealedSessionOrchestrator) ProxyGetSession(context.Context, *connect.Request[pb.ProxyGetSessionRequest]) (*connect.Response[pb.ProxyGetSessionResponse], error) {
	return connect.NewResponse(&pb.ProxyGetSessionResponse{Session: proto.CloneOf(s.session)}), nil
}

type sealedSessionFixture struct {
	Key, Session []byte
	Title, Plan  string
}

// serveSealedSession serves the Go-sealed session fixture from list and get.
func serveSealedSession(t *testing.T) (sealedSessionFixture, *pb.Session, string) {
	t.Helper()
	raw, err := os.ReadFile("../../../../../lib/bossalib/kit/envelope/testdata/sealed-session.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture sealedSessionFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	session := new(pb.Session)
	if err := proto.Unmarshal(fixture.Session, session); err != nil {
		t.Fatal(err)
	}
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(sealedSessionOrchestrator{session: session})
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return fixture, session, server.URL
}

func TestRemoteOpensSealedSessions(t *testing.T) {
	fixture, session, url := serveSealedSession(t)
	client := NewRemote(url, "token", nil)
	var reader contentKeyReader = fixtureContentKey{key: fixture.Key}
	client.sealed.keys.Store(&reader)
	sessions, err := client.ListSessions(context.Background(), &pb.ListSessionsRequest{}, rpc.SessionReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Title != fixture.Title || sessions[0].Plan != fixture.Plan {
		t.Fatalf("opened list = %v", sessions)
	}
	got, err := client.GetSession(context.Background(), session.Id, rpc.SessionReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != fixture.Title {
		t.Fatalf("opened get = %v", got)
	}
	client.sealed.keys.Store(nil)
	got, err = client.GetSession(context.Background(), session.Id, rpc.SessionReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Encrypted session" || got.Plan != "" {
		t.Fatalf("unopenable session = %v", got)
	}
}

type fixtureContentKey struct{ key []byte }

func (f fixtureContentKey) Get(ref contentkey.KeyRef) ([]byte, bool) {
	return bytes.Clone(f.key), ref.ScopeID == "org-fixture"
}

type stubSealingKeys struct {
	results    map[string]sealingKeyResult
	userResult *sealingKeyResult
	openKey    []byte
}

func (s stubSealingKeys) Get(ref contentkey.KeyRef) ([]byte, bool) {
	if len(s.openKey) > 0 {
		return bytes.Clone(s.openKey), true
	}
	if s.userResult != nil && ref.ScopeKind == contentkey.ScopeUser && s.userResult.status == sealingKeyReady {
		return bytes.Clone(s.userResult.key), true
	}
	res, ok := s.results[ref.ScopeID]
	if !ok || res.status != sealingKeyReady {
		return nil, false
	}
	return bytes.Clone(res.key), true
}

func (s stubSealingKeys) SealingKey(_ context.Context, organizationID string) (sealingKeyResult, error) {
	res, ok := s.results[organizationID]
	if !ok {
		return sealingKeyResult{status: sealingKeyLegacy}, nil
	}
	res.key = bytes.Clone(res.key)
	return res, nil
}

func (s stubSealingKeys) UserSealingKey(_ context.Context) (sealingKeyResult, error) {
	if s.userResult == nil {
		return sealingKeyResult{status: sealingKeyLegacy}, nil
	}
	res := *s.userResult
	res.key = bytes.Clone(res.key)
	return res, nil
}

type testKeyOpener struct{ key []byte }

func (o testKeyOpener) Open(body *pb.SealedBody, aad []byte) ([]byte, error) {
	ref := body.GetKeyRef()
	return contentkey.Open(o.key, contentkey.Sealed{
		Ref: contentkey.KeyRef{
			ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()),
			ScopeID:   ref.GetScopeId(),
			Version:   ref.GetKeyVersion(),
		},
		Salt:       body.GetSalt(),
		Ciphertext: body.GetCiphertext(),
	}, aad)
}

type sealedCommandOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler

	mu               sync.Mutex
	sessions         map[string]*pb.Session
	repos            []*pb.AggregatedRepo
	cronJobs         []*pb.CronJobWithDaemon
	orgs             []*pb.Organization
	wrapsByDevice    map[string][]*pb.ContentKeyWrap
	rotationByOrg    map[string]*pb.GetContentKeyRotationStateResponse
	callbackResp     *pb.GitHubCallback
	getSessionCalls  int
	listSessionCalls int
	listRepoCalls    int
	sentChats        []*pb.ProxySendChatMessageRequest
	sentCreates      []*pb.ProxyCreateSessionRequest
	sentAnswers      []*pb.ProxyAnswerChatQuestionRequest
	sentCreateCrons  []*pb.ProxyCreateCronJobRequest
	sentUpdateCrons  []*pb.ProxyUpdateCronJobRequest
}

func (s *sealedCommandOrchestrator) ProxyGetSession(_ context.Context, req *connect.Request[pb.ProxyGetSessionRequest]) (*connect.Response[pb.ProxyGetSessionResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.getSessionCalls++
	sess, ok := s.sessions[req.Msg.GetId()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("not found"))
	}
	return connect.NewResponse(&pb.ProxyGetSessionResponse{Session: proto.CloneOf(sess)}), nil
}

func (s *sealedCommandOrchestrator) ProxyListSessions(_ context.Context, _ *connect.Request[pb.ProxyListSessionsRequest]) (*connect.Response[pb.ProxyListSessionsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listSessionCalls++
	list := make([]*pb.Session, 0, len(s.sessions))
	for _, sess := range s.sessions {
		list = append(list, proto.CloneOf(sess))
	}
	return connect.NewResponse(&pb.ProxyListSessionsResponse{Sessions: list}), nil
}

func (s *sealedCommandOrchestrator) ProxyListReposAggregated(_ context.Context, _ *connect.Request[pb.ProxyListReposAggregatedRequest]) (*connect.Response[pb.ProxyListReposAggregatedResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listRepoCalls++
	return connect.NewResponse(&pb.ProxyListReposAggregatedResponse{Repos: s.repos}), nil
}

func (s *sealedCommandOrchestrator) ProxySendChatMessage(_ context.Context, req *connect.Request[pb.ProxySendChatMessageRequest]) (*connect.Response[pb.ProxySendChatMessageResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sentChats = append(s.sentChats, proto.CloneOf(req.Msg))
	return connect.NewResponse(&pb.ProxySendChatMessageResponse{Delivered: true}), nil
}

func (s *sealedCommandOrchestrator) ProxyCreateSession(_ context.Context, req *connect.Request[pb.ProxyCreateSessionRequest], stream *connect.ServerStream[pb.ProxyCreateSessionResponse]) error {
	s.mu.Lock()
	s.sentCreates = append(s.sentCreates, proto.CloneOf(req.Msg))
	s.mu.Unlock()
	return stream.Send(&pb.ProxyCreateSessionResponse{Body: &pb.ProxyCreateSessionResponse_SetupOutput{SetupOutput: "ok"}})
}

func (s *sealedCommandOrchestrator) ProxyCreateGitHubCallback(_ context.Context, _ *connect.Request[pb.ProxyCreateGitHubCallbackRequest]) (*connect.Response[pb.ProxyCreateGitHubCallbackResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return connect.NewResponse(&pb.ProxyCreateGitHubCallbackResponse{GithubCallback: proto.CloneOf(s.callbackResp)}), nil
}

func (s *sealedCommandOrchestrator) ProxyAnswerChatQuestion(_ context.Context, req *connect.Request[pb.ProxyAnswerChatQuestionRequest]) (*connect.Response[pb.ProxyAnswerChatQuestionResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sentAnswers = append(s.sentAnswers, proto.CloneOf(req.Msg))
	return connect.NewResponse(&pb.ProxyAnswerChatQuestionResponse{IsAnswered: true}), nil
}

func (s *sealedCommandOrchestrator) ProxyListCronJobs(_ context.Context, _ *connect.Request[pb.ProxyListCronJobsRequest]) (*connect.Response[pb.ProxyListCronJobsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return connect.NewResponse(&pb.ProxyListCronJobsResponse{Jobs: s.cronJobs}), nil
}

func (s *sealedCommandOrchestrator) ProxyCreateCronJob(_ context.Context, req *connect.Request[pb.ProxyCreateCronJobRequest]) (*connect.Response[pb.ProxyCreateCronJobResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sentCreateCrons = append(s.sentCreateCrons, proto.CloneOf(req.Msg))
	return connect.NewResponse(&pb.ProxyCreateCronJobResponse{Job: &pb.CronJob{Id: "cj-1", RepoId: req.Msg.GetRepoId()}}), nil
}

func (s *sealedCommandOrchestrator) ProxyUpdateCronJob(_ context.Context, req *connect.Request[pb.ProxyUpdateCronJobRequest]) (*connect.Response[pb.ProxyUpdateCronJobResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sentUpdateCrons = append(s.sentUpdateCrons, proto.CloneOf(req.Msg))
	return connect.NewResponse(&pb.ProxyUpdateCronJobResponse{Job: &pb.CronJob{Id: req.Msg.GetId()}}), nil
}

func (s *sealedCommandOrchestrator) ListOrganizations(_ context.Context, _ *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return connect.NewResponse(&pb.ListOrganizationsResponse{Organizations: s.orgs}), nil
}

func (s *sealedCommandOrchestrator) ListContentKeyWraps(_ context.Context, req *connect.Request[pb.ListContentKeyWrapsRequest]) (*connect.Response[pb.ListContentKeyWrapsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var wraps []*pb.ContentKeyWrap
	for _, w := range s.wrapsByDevice[req.Msg.GetRecipientDeviceId()] {
		if req.Msg.GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_UNSPECIFIED &&
			(w.GetKeyRef().GetScopeKind() != req.Msg.GetScopeKind() || w.GetKeyRef().GetScopeId() != req.Msg.GetScopeId()) {
			continue
		}
		wraps = append(wraps, proto.CloneOf(w))
	}
	return connect.NewResponse(&pb.ListContentKeyWrapsResponse{Wraps: wraps}), nil
}

func (s *sealedCommandOrchestrator) GetContentKeyRotationState(_ context.Context, req *connect.Request[pb.GetContentKeyRotationStateRequest]) (*connect.Response[pb.GetContentKeyRotationStateResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, ok := s.rotationByOrg[req.Msg.GetOrganizationId()]
	if !ok {
		return connect.NewResponse(&pb.GetContentKeyRotationStateResponse{}), nil
	}
	return connect.NewResponse(proto.CloneOf(state)), nil
}

func newSealedCommandServer(t *testing.T, handler *sealedCommandOrchestrator) string {
	t.Helper()
	path, h := bossanovav1connect.NewOrchestratorServiceHandler(handler)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestRemoteSealsChatMessage(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, contentkey.KeySize)
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-team", Version: 1}
	chat1 := "chat-1"
	chat2 := "chat-2"
	chatWarm := "chat-warm"

	server := &sealedCommandOrchestrator{
		sessions: map[string]*pb.Session{
			"sess-1":    {Id: "sess-1", OrganizationId: "org-team", AgentSessionId: &chat1},
			"sess-2":    {Id: "sess-2", OrganizationId: "org-team", AgentSessionId: &chat2},
			"sess-warm": {Id: "sess-warm", OrganizationId: "org-team", AgentSessionId: &chatWarm},
		},
	}
	url := newSealedCommandServer(t, server)

	t.Run("SendChatMessage seals via RemoteClient and caches org lookup", func(t *testing.T) {
		client := NewRemote(url, "token", nil)
		client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
			"org-team": {status: sealingKeyReady, key: key, ref: ref},
		}})

		for _, msg := range []string{"First secret reply", "Second secret reply"} {
			if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
				AgentSessionId: chat1,
				Message:        msg,
				Submit:         true,
			}); err != nil {
				t.Fatalf("SendChatMessage(%q): %v", msg, err)
			}
		}

		server.mu.Lock()
		gotChats := append([]*pb.ProxySendChatMessageRequest(nil), server.sentChats...)
		listCalls := server.listSessionCalls
		server.mu.Unlock()

		if listCalls != 1 {
			t.Fatalf("ProxyListSessions calls = %d, want 1 (second send must hit cache)", listCalls)
		}
		if len(gotChats) != 2 {
			t.Fatalf("sent chat count = %d, want 2", len(gotChats))
		}
		for i, wantMsg := range []string{"First secret reply", "Second secret reply"} {
			wire := gotChats[i]
			if wire.GetMessage() != "" {
				t.Fatalf("send[%d] wire message = %q, want empty", i, wire.GetMessage())
			}
			if wire.GetOrganizationId() != "org-team" {
				t.Fatalf("send[%d] organization_id = %q, want org-team", i, wire.GetOrganizationId())
			}
			if wire.GetSealedBody().GetSealedType() != "bossanova.v1.ProxySendChatMessageRequest" {
				t.Fatalf("send[%d] sealed_type = %q", i, wire.GetSealedBody().GetSealedType())
			}
			cmd := &pb.SendChatMessageCommand{
				AgentSessionId: wire.GetAgentSessionId(),
				SealedBody:     wire.GetSealedBody(),
			}
			if err := envelope.OpenAs(cmd, (&pb.ProxySendChatMessageRequest{}).ProtoReflect().Type(), []string{"agent_session_id"}, testKeyOpener{key: key}); err != nil {
				t.Fatalf("send[%d] OpenAs: %v", i, err)
			}
			if cmd.GetMessage() != wantMsg || cmd.GetSealedBody() != nil {
				t.Fatalf("send[%d] opened = %q (sealed=%v), want %q", i, cmd.GetMessage(), cmd.GetSealedBody(), wantMsg)
			}
		}
	})

	t.Run("ProxySendChatMessage with session_id caches ProxyGetSession lookup", func(t *testing.T) {
		server.mu.Lock()
		server.getSessionCalls = 0
		server.sentChats = nil
		server.mu.Unlock()

		client := NewRemote(url, "token", nil)
		client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
			"org-team": {status: sealingKeyReady, key: key, ref: ref},
		}})

		for _, msg := range []string{"Session lookup one", "Session lookup two"} {
			if _, err := client.rpc.ProxySendChatMessage(t.Context(), connect.NewRequest(&pb.ProxySendChatMessageRequest{
				SessionId:      "sess-2",
				AgentSessionId: chat2,
				Message:        msg,
			})); err != nil {
				t.Fatalf("ProxySendChatMessage(%q): %v", msg, err)
			}
		}

		server.mu.Lock()
		getCalls := server.getSessionCalls
		gotChats := append([]*pb.ProxySendChatMessageRequest(nil), server.sentChats...)
		server.mu.Unlock()

		if getCalls != 1 {
			t.Fatalf("ProxyGetSession calls = %d, want 1 (second send must hit cache)", getCalls)
		}
		if len(gotChats) != 2 || gotChats[1].GetOrganizationId() != "org-team" || gotChats[1].GetMessage() != "" {
			t.Fatalf("unexpected wire requests: %v", gotChats)
		}
		cmd := &pb.SendChatMessageCommand{AgentSessionId: chat2, SealedBody: gotChats[1].GetSealedBody()}
		if err := envelope.OpenAs(cmd, (&pb.ProxySendChatMessageRequest{}).ProtoReflect().Type(), []string{"agent_session_id"}, testKeyOpener{key: key}); err != nil {
			t.Fatalf("OpenAs: %v", err)
		}
		if cmd.GetMessage() != "Session lookup two" {
			t.Fatalf("opened message = %q", cmd.GetMessage())
		}
	})

	t.Run("GetSession warms org cache for SendChatMessage without extra list RPC", func(t *testing.T) {
		server.mu.Lock()
		server.getSessionCalls = 0
		server.listSessionCalls = 0
		server.sentChats = nil
		server.mu.Unlock()

		client := NewRemote(url, "token", nil)
		client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
			"org-team": {status: sealingKeyReady, key: key, ref: ref},
		}})

		if _, err := client.GetSession(t.Context(), "sess-warm", rpc.SessionReadOptions{}); err != nil {
			t.Fatalf("GetSession: %v", err)
		}
		if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
			AgentSessionId: chatWarm,
			Message:        "Warm path secret",
			Submit:         true,
		}); err != nil {
			t.Fatalf("SendChatMessage: %v", err)
		}

		server.mu.Lock()
		listCalls := server.listSessionCalls
		getCalls := server.getSessionCalls
		gotChats := append([]*pb.ProxySendChatMessageRequest(nil), server.sentChats...)
		server.mu.Unlock()

		if listCalls != 0 || getCalls != 1 {
			t.Fatalf("calls: get=%d list=%d, want get=1 list=0", getCalls, listCalls)
		}
		if len(gotChats) != 1 || gotChats[0].GetMessage() != "" || gotChats[0].GetOrganizationId() != "org-team" {
			t.Fatalf("unexpected warm wire request: %v", gotChats)
		}
	})
}

func TestRemoteSealsStreamingCreateSession(t *testing.T) {
	key := bytes.Repeat([]byte{0x55}, contentkey.KeySize)
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-team", Version: 1}
	server := &sealedCommandOrchestrator{
		repos: []*pb.AggregatedRepo{
			{OrganizationId: "org-team", Daemons: []*pb.DaemonRepoRef{{DaemonId: "d-1", RepoId: "repo-1"}}},
		},
	}
	url := newSealedCommandServer(t, server)
	client := NewRemote(url, "token", nil)
	client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
		"org-team": {status: sealingKeyReady, key: key, ref: ref},
	}})

	stream, err := client.rpc.ProxyCreateSession(t.Context(), connect.NewRequest(&pb.ProxyCreateSessionRequest{
		DaemonId:     "d-1",
		RepoId:       "repo-1",
		Title:        "Secret session title",
		Plan:         "Secret session plan",
		TrackerIssue: &pb.TrackerIssue{ExternalId: "BOS-2879", Description: "Secret issue body"},
	}))
	if err != nil {
		t.Fatalf("ProxyCreateSession: %v", err)
	}
	for stream.Receive() {
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream err: %v", err)
	}
	_ = stream.Close()

	server.mu.Lock()
	creates := append([]*pb.ProxyCreateSessionRequest(nil), server.sentCreates...)
	server.mu.Unlock()
	if len(creates) != 1 {
		t.Fatalf("sent creates = %d, want 1", len(creates))
	}
	wire := creates[0]
	if wire.GetTitle() != "" || wire.GetPlan() != "" || wire.GetTrackerIssue().GetDescription() != "" {
		t.Fatalf("wire create leaked body fields: %v", wire)
	}
	if wire.GetOrganizationId() != "org-team" || wire.GetSealedBody().GetSealedType() != "bossanova.v1.ProxyCreateSessionRequest" {
		t.Fatalf("wire create metadata: org=%q type=%q", wire.GetOrganizationId(), wire.GetSealedBody().GetSealedType())
	}
	cmd := &pb.CreateSessionCommand{
		RepoId:       wire.GetRepoId(),
		TrackerIssue: proto.CloneOf(wire.GetTrackerIssue()),
		SealedBody:   wire.GetSealedBody(),
	}
	if err := envelope.OpenAs(cmd, (&pb.ProxyCreateSessionRequest{}).ProtoReflect().Type(), []string{"repo_id"}, testKeyOpener{key: key}); err != nil {
		t.Fatalf("OpenAs CreateSession: %v", err)
	}
	if cmd.GetTitle() != "Secret session title" || cmd.GetPlan() != "Secret session plan" || cmd.GetTrackerIssue().GetDescription() != "Secret issue body" {
		t.Fatalf("opened create = %v", cmd)
	}
}

func TestRemoteLegacyAndRotationPendingSealing(t *testing.T) {
	chatLegacy := "chat-legacy"
	chatPending := "chat-pending"
	server := &sealedCommandOrchestrator{
		sessions: map[string]*pb.Session{
			"sess-legacy":  {Id: "sess-legacy", OrganizationId: "org-legacy", AgentSessionId: &chatLegacy},
			"sess-pending": {Id: "sess-pending", OrganizationId: "org-pending", AgentSessionId: &chatPending},
		},
	}
	url := newSealedCommandServer(t, server)
	client := NewRemote(url, "token", nil)
	client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
		"org-legacy":  {status: sealingKeyLegacy},
		"org-pending": {status: sealingKeyRotationPending},
	}})

	_, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
		AgentSessionId: chatLegacy,
		Message:        "Legacy plaintext",
		Submit:         true,
	})
	assertCannotSeal(t, err, errLegacyOrganization)
	server.mu.Lock()
	legacyCount := len(server.sentChats)
	server.mu.Unlock()
	if legacyCount != 0 {
		t.Fatalf("legacy SendChatMessage reached the server %d times, want 0", legacyCount)
	}

	_, err = client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
		AgentSessionId: chatPending,
		Message:        "Must not send",
		Submit:         true,
	})
	if err == nil || !strings.Contains(err.Error(), rotationPendingMessage) {
		t.Fatalf("rotation-pending SendChatMessage err = %v, want %q", err, rotationPendingMessage)
	}
	_, err = client.rpc.ProxyCreateSession(t.Context(), connect.NewRequest(&pb.ProxyCreateSessionRequest{
		DaemonId:       "d-1",
		RepoId:         "repo-1",
		OrganizationId: "org-pending",
		Title:          "Must not send",
	}))
	if err == nil || connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), rotationPendingMessage) {
		t.Fatalf("rotation-pending ProxyCreateSession err = %v, want FailedPrecondition %q", err, rotationPendingMessage)
	}
	server.mu.Lock()
	gotChats := len(server.sentChats)
	gotCreates := len(server.sentCreates)
	server.mu.Unlock()
	if gotChats != 0 || gotCreates != 0 {
		t.Fatalf("rotation-pending requests reached server: chats=%d creates=%d", gotChats, gotCreates)
	}

	preSealed := &pb.SealedBody{
		KeyRef:     &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-pending", KeyVersion: 1},
		Salt:       bytes.Repeat([]byte{0x99}, 32),
		Ciphertext: []byte("already-sealed"),
		SealedType: "bossanova.v1.ProxySendChatMessageRequest",
	}
	if _, err := client.rpc.ProxySendChatMessage(t.Context(), connect.NewRequest(&pb.ProxySendChatMessageRequest{
		AgentSessionId: chatPending,
		OrganizationId: "org-pending",
		SealedBody:     proto.CloneOf(preSealed),
	})); err != nil {
		t.Fatalf("pre-sealed send: %v", err)
	}
	server.mu.Lock()
	gotPre := proto.CloneOf(server.sentChats[len(server.sentChats)-1])
	server.mu.Unlock()
	if !proto.Equal(gotPre.GetSealedBody(), preSealed) {
		t.Fatalf("pre-sealed body was modified: got %v, want %v", gotPre.GetSealedBody(), preSealed)
	}
}

func TestRemoteContentKeysSealingRotationState(t *testing.T) {
	sealing, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	adminKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{21}, ed25519.SeedSize))
	memberKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{22}, ed25519.SeedSize))
	revokedKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{23}, ed25519.SeedSize))

	admin, adminID := contentKeyTestRoster(t, "admin", adminKey, sealing)
	member, memberID := contentKeyTestRoster(t, "user", memberKey, sealing)
	revokedMember, revokedID := contentKeyTestRoster(t, "ex-user", revokedKey, sealing)

	adminRoot := admin.GenesisHash()
	memberRoot := member.GenesisHash()
	found, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-rot",
		Kind:           orgroster.KindFound,
		Subject:        orgroster.Subject{UserID: "admin", Role: orgroster.RoleAdmin, RosterRoot: adminRoot[:]},
		SignerUserID:   "admin",
		SignerDeviceID: adminID,
	}, adminKey)
	if err != nil {
		t.Fatal(err)
	}
	prev := orgroster.EntryHash(found.Entry)
	add, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-rot",
		Seq:            1,
		PrevHash:       prev[:],
		Kind:           orgroster.KindAddMember,
		Subject:        orgroster.Subject{UserID: "user", Role: orgroster.RoleMember, RosterRoot: memberRoot[:]},
		SignerUserID:   "admin",
		SignerDeviceID: adminID,
	}, adminKey)
	if err != nil {
		t.Fatal(err)
	}
	org, err := orgroster.Verify("org-rot", []orgroster.Record{found, add}, nil, orgroster.UserRostersFunc(func(userID string, root [32]byte) (*deviceroster.Roster, error) {
		if userID == "admin" && root == adminRoot {
			return admin, nil
		}
		return nil, errors.New("unknown user")
	}))
	if err != nil {
		t.Fatal(err)
	}

	keyV1 := bytes.Repeat([]byte{0x11}, contentkey.KeySize)
	keyV2 := bytes.Repeat([]byte{0x22}, contentkey.KeySize)
	refV1 := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-rot", Version: 1}
	refV2 := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-rot", Version: 2}
	wrapV1, err := contentkey.Wrap(keyV1, refV1, memberID, sealing.PublicKey().Bytes(), adminID, adminKey)
	if err != nil {
		t.Fatal(err)
	}
	wrapV2, err := contentkey.Wrap(keyV2, refV2, memberID, sealing.PublicKey().Bytes(), adminID, adminKey)
	if err != nil {
		t.Fatal(err)
	}
	revokedWrapV2, err := contentkey.Wrap(keyV2, refV2, revokedID, sealing.PublicKey().Bytes(), adminID, adminKey)
	if err != nil {
		t.Fatal(err)
	}

	chatID := "chat-rot"
	server := &sealedCommandOrchestrator{
		sessions: map[string]*pb.Session{
			"sess-rot": {Id: "sess-rot", OrganizationId: "org-rot", AgentSessionId: &chatID},
		},
		orgs: []*pb.Organization{{Id: "org-rot", IsPersonal: false}},
		wrapsByDevice: map[string][]*pb.ContentKeyWrap{
			memberID: {contentKeyTestProto(wrapV1)},
		},
		rotationByOrg: map[string]*pb.GetContentKeyRotationStateResponse{
			"org-rot": {LatestKeyVersion: 1, IsRotationDue: false},
		},
	}
	url := newSealedCommandServer(t, server)
	client := NewRemote(url, "token", nil)
	rosters := ContentKeyRosters{
		User:          member,
		Organizations: map[string]*orgroster.Roster{"org-rot": org},
		Members:       map[string]*deviceroster.Roster{"admin": admin, "user": member},
	}
	keys, err := client.NewContentKeys(ContentKeyDevice{ID: memberID, SealingKey: sealing}, rosters)
	if err != nil {
		t.Fatal(err)
	}
	if err := keys.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}

	if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
		AgentSessionId: chatID,
		Message:        "Version 1 secret",
		Submit:         true,
	}); err != nil {
		t.Fatalf("v1 send: %v", err)
	}
	server.mu.Lock()
	wireV1 := proto.CloneOf(server.sentChats[0])
	server.mu.Unlock()
	if wireV1.GetMessage() != "" || wireV1.GetSealedBody().GetKeyRef().GetKeyVersion() != 1 {
		t.Fatalf("v1 wire = %v", wireV1)
	}

	server.mu.Lock()
	server.wrapsByDevice[memberID] = []*pb.ContentKeyWrap{contentKeyTestProto(wrapV1), contentKeyTestProto(wrapV2)}
	server.rotationByOrg["org-rot"] = &pb.GetContentKeyRotationStateResponse{LatestKeyVersion: 2, IsRotationDue: false}
	server.mu.Unlock()
	if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
		AgentSessionId: chatID,
		Message:        "Version 2 secret",
		Submit:         true,
	}); err != nil {
		t.Fatalf("v2 send: %v", err)
	}
	server.mu.Lock()
	wireV2 := proto.CloneOf(server.sentChats[1])
	server.mu.Unlock()
	if wireV2.GetMessage() != "" || wireV2.GetSealedBody().GetKeyRef().GetKeyVersion() != 2 {
		t.Fatalf("v2 wire = %v", wireV2)
	}

	server.mu.Lock()
	server.rotationByOrg["org-rot"] = &pb.GetContentKeyRotationStateResponse{LatestKeyVersion: 2, IsRotationDue: true}
	server.mu.Unlock()
	if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
		AgentSessionId: chatID,
		Message:        "Blocked by rotation due",
		Submit:         true,
	}); err == nil || !strings.Contains(err.Error(), rotationPendingMessage) {
		t.Fatalf("rotation due err = %v", err)
	}

	server.mu.Lock()
	server.rotationByOrg["org-rot"] = &pb.GetContentKeyRotationStateResponse{LatestKeyVersion: 2, IsRotationDue: false}
	server.wrapsByDevice[revokedID] = []*pb.ContentKeyWrap{contentKeyTestProto(revokedWrapV2)}
	server.mu.Unlock()
	rostersWithRemoved := rosters
	rostersWithRemoved.Members = map[string]*deviceroster.Roster{"admin": admin, "user": member, "ex-user": revokedMember}
	if err := keys.SetRosters(rostersWithRemoved); err != nil {
		t.Fatal(err)
	}
	if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
		AgentSessionId: chatID,
		Message:        "Blocked by removed recipient",
		Submit:         true,
	}); err == nil || !strings.Contains(err.Error(), rotationPendingMessage) {
		t.Fatalf("revoked recipient err = %v", err)
	}

	userKey := bytes.Repeat([]byte{0x33}, contentkey.KeySize)
	userRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user", Version: 1}
	userWrap, err := contentkey.Wrap(userKey, userRef, memberID, sealing.PublicKey().Bytes(), memberID, memberKey)
	if err != nil {
		t.Fatal(err)
	}
	personalChat := "chat-personal"
	server.mu.Lock()
	server.orgs = append(server.orgs, &pb.Organization{Id: "org-personal", IsPersonal: true})
	server.sessions["sess-personal"] = &pb.Session{Id: "sess-personal", OrganizationId: "org-personal", AgentSessionId: &personalChat}
	server.wrapsByDevice[memberID] = append(server.wrapsByDevice[memberID], contentKeyTestProto(userWrap))
	server.mu.Unlock()
	if err := keys.SetRosters(rosters); err != nil {
		t.Fatal(err)
	}
	if err := keys.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
		AgentSessionId: personalChat,
		Message:        "Personal secret",
		Submit:         true,
	}); err != nil {
		t.Fatalf("personal send: %v", err)
	}
	server.mu.Lock()
	wirePersonal := proto.CloneOf(server.sentChats[len(server.sentChats)-1])
	server.mu.Unlock()
	if wirePersonal.GetMessage() != "" || wirePersonal.GetSealedBody().GetKeyRef().GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER {
		t.Fatalf("personal wire = %v", wirePersonal)
	}
}

func TestRemoteOpensSealedGitHubCallback(t *testing.T) {
	key := bytes.Repeat([]byte{0x77}, contentkey.KeySize)
	ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-team", KeyVersion: 1}
	sealedCB, err := envelope.Seal(&pb.GitHubCallback{
		Id:           "cb-1",
		TargetChatId: "chat-1",
		Message:      "Opened callback message",
	}, ref, []string{"id", "target_chat_id"}, bodyKeySealer{key: key})
	if err != nil {
		t.Fatal(err)
	}
	server := &sealedCommandOrchestrator{callbackResp: sealedCB}
	url := newSealedCommandServer(t, server)
	client := NewRemote(url, "token", nil)
	client.useSealedKeys(stubSealingKeys{openKey: key})

	resp, err := client.CreateGitHubCallback(t.Context(), &pb.CreateGitHubCallbackRequest{
		TargetChatId: "chat-1",
		RepoOwner:    "acme",
		RepoName:     "web",
		Message:      "x",
	})
	if err != nil {
		t.Fatalf("CreateGitHubCallback: %v", err)
	}
	if resp.GetGithubCallback().GetMessage() != "Opened callback message" || resp.GetGithubCallback().GetSealedBody() != nil {
		t.Fatalf("callback = %v", resp.GetGithubCallback())
	}
}

func TestRemoteSealsCronAndQuestionCommands(t *testing.T) {
	key := bytes.Repeat([]byte{0x66}, contentkey.KeySize)
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-team", Version: 1}
	server := &sealedCommandOrchestrator{
		sessions: map[string]*pb.Session{
			"sess-q": {Id: "sess-q", OrganizationId: "org-team"},
		},
		repos: []*pb.AggregatedRepo{
			{OrganizationId: "org-team", Daemons: []*pb.DaemonRepoRef{{DaemonId: "d-1", RepoId: "repo-cron"}}},
		},
		cronJobs: []*pb.CronJobWithDaemon{
			{OrganizationId: "org-team", Job: &pb.CronJob{Id: "cj-1", RepoId: "repo-cron"}},
		},
	}
	url := newSealedCommandServer(t, server)
	client := NewRemote(url, "token", nil)
	client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
		"org-team": {status: sealingKeyReady, key: key, ref: ref},
	}})

	if _, err := client.CreateCronJob(t.Context(), &pb.CreateCronJobRequest{
		RepoId:      "repo-cron",
		Name:        "nightly",
		Prompt:      "Secret cron prompt",
		GateCommand: "secret-gate",
		Schedule:    "0 3 * * *",
	}); err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}
	prompt := "Updated secret prompt"
	if _, err := client.UpdateCronJob(t.Context(), &pb.UpdateCronJobRequest{
		Id:     "cj-1",
		Prompt: &prompt,
	}); err != nil {
		t.Fatalf("UpdateCronJob: %v", err)
	}
	if _, err := client.rpc.ProxyAnswerChatQuestion(t.Context(), connect.NewRequest(&pb.ProxyAnswerChatQuestionRequest{
		SessionId:      "sess-q",
		AgentSessionId: "chat-q",
		QuestionId:     "q-1",
		Answer:         &pb.ProxyAnswerChatQuestionRequest_Text{Text: "Secret answer"},
	})); err != nil {
		t.Fatalf("ProxyAnswerChatQuestion: %v", err)
	}

	server.mu.Lock()
	createCron := proto.CloneOf(server.sentCreateCrons[0])
	updateCron := proto.CloneOf(server.sentUpdateCrons[0])
	answer := proto.CloneOf(server.sentAnswers[0])
	server.mu.Unlock()

	if createCron.GetPrompt() != "" || createCron.GetGateCommand() != "" || createCron.GetOrganizationId() != "org-team" {
		t.Fatalf("create cron wire leaked: %v", createCron)
	}
	createCmd := &pb.CreateCronJobCommand{RepoId: createCron.GetRepoId(), SealedBody: createCron.GetSealedBody()}
	if err := envelope.OpenAs(createCmd, (&pb.ProxyCreateCronJobRequest{}).ProtoReflect().Type(), []string{"repo_id"}, testKeyOpener{key: key}); err != nil {
		t.Fatalf("OpenAs CreateCronJob: %v", err)
	}
	if createCmd.GetPrompt() != "Secret cron prompt" || createCmd.GetGateCommand() != "secret-gate" {
		t.Fatalf("opened create cron = %v", createCmd)
	}

	if updateCron.GetPrompt() != "" || updateCron.GetOrganizationId() != "org-team" {
		t.Fatalf("update cron wire leaked: %v", updateCron)
	}
	updateCmd := &pb.UpdateCronJobCommand{Id: updateCron.GetId(), SealedBody: updateCron.GetSealedBody()}
	if err := envelope.OpenAs(updateCmd, (&pb.ProxyUpdateCronJobRequest{}).ProtoReflect().Type(), []string{"id"}, testKeyOpener{key: key}); err != nil {
		t.Fatalf("OpenAs UpdateCronJob: %v", err)
	}
	if updateCmd.GetPrompt() != "Updated secret prompt" {
		t.Fatalf("opened update cron = %v", updateCmd)
	}

	if answer.GetText() != "" || answer.GetOrganizationId() != "org-team" {
		t.Fatalf("answer wire leaked: %v", answer)
	}
	answerCmd := &pb.AnswerChatQuestionCommand{AgentSessionId: answer.GetAgentSessionId(), QuestionId: answer.GetQuestionId(), SealedBody: answer.GetSealedBody()}
	if err := envelope.OpenAs(answerCmd, (&pb.ProxyAnswerChatQuestionRequest{}).ProtoReflect().Type(), []string{"agent_session_id", "question_id"}, testKeyOpener{key: key}); err != nil {
		t.Fatalf("OpenAs AnswerChatQuestion: %v", err)
	}
	if answerCmd.GetText() != "Secret answer" {
		t.Fatalf("opened answer = %v", answerCmd)
	}
}

type sealedRepairDoctorOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	mu   sync.Mutex
	resp *pb.ProxyRepairDoctorResponse
}

func (s *sealedRepairDoctorOrchestrator) ProxyRepairDoctor(context.Context, *connect.Request[pb.ProxyRepairDoctorRequest]) (*connect.Response[pb.ProxyRepairDoctorResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return connect.NewResponse(proto.CloneOf(s.resp)), nil
}

func TestOpensSealedRepairDoctor(t *testing.T) {
	userKey := bytes.Repeat([]byte{0x88}, contentkey.KeySize)
	userRef := &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER,
		ScopeId:    "user-repair",
		KeyVersion: 1,
	}
	sealer := bodyKeySealer{key: userKey}
	modTime := timestamppb.New(timestamppb.Now().AsTime().UTC().Truncate(1))

	sealedCheck, err := envelope.Seal(&pb.RepairDoctorCheck{
		Name:   "[box-a] claude",
		Ok:     true,
		Detail: "claude v1.2.3 ready",
	}, userRef, nil, sealer)
	if err != nil {
		t.Fatalf("seal check: %v", err)
	}
	sealedMultiLog, err := envelope.Seal(&pb.RepairLogSnapshot{
		Path:       "/var/log/bossd/repair-1.log",
		SizeBytes:  512,
		ModifiedAt: modTime,
		HeadLine:   "repair started for PR #42",
		Hostname:   "box-a",
	}, userRef, nil, sealer)
	if err != nil {
		t.Fatalf("seal multi log: %v", err)
	}
	sealedSingleLog, err := envelope.Seal(&pb.RepairLogSnapshot{
		Path:       "/var/log/bossd/repair-2.log",
		SizeBytes:  128,
		ModifiedAt: modTime,
		HeadLine:   "single daemon log line",
	}, userRef, nil, sealer)
	if err != nil {
		t.Fatalf("seal single log: %v", err)
	}

	orch := &sealedRepairDoctorOrchestrator{
		resp: &pb.ProxyRepairDoctorResponse{
			Checks:     []*pb.RepairDoctorCheck{sealedCheck},
			RecentLogs: []*pb.RepairLogSnapshot{sealedMultiLog, sealedSingleLog},
		},
	}
	path, h := bossanovav1connect.NewOrchestratorServiceHandler(orch)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := NewRemote(srv.URL, "token", nil)
	client.useSealedKeys(stubSealingKeys{
		userResult: &sealingKeyResult{
			status: sealingKeyReady,
			key:    userKey,
			ref:    contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user-repair", Version: 1},
		},
	})

	got, err := client.RepairDoctor(t.Context())
	if err != nil {
		t.Fatalf("RepairDoctor(opened): %v", err)
	}
	if len(got.GetChecks()) != 1 {
		t.Fatalf("checks count = %d, want 1", len(got.GetChecks()))
	}
	ck := got.GetChecks()[0]
	if ck.GetName() != "[box-a] claude" || !ck.GetOk() || ck.GetDetail() != "claude v1.2.3 ready" || ck.GetSealedBody() != nil {
		t.Fatalf("opened check = %+v", ck)
	}
	if len(got.GetRecentLogs()) != 2 {
		t.Fatalf("recent logs count = %d, want 2", len(got.GetRecentLogs()))
	}
	multi := got.GetRecentLogs()[0]
	if multi.GetPath() != "[box-a] /var/log/bossd/repair-1.log" || multi.GetHeadLine() != "repair started for PR #42" ||
		multi.GetSizeBytes() != 512 || multi.GetHostname() != "box-a" || multi.GetSealedBody() != nil {
		t.Fatalf("opened multi log = %+v", multi)
	}
	single := got.GetRecentLogs()[1]
	if single.GetPath() != "/var/log/bossd/repair-2.log" || single.GetHeadLine() != "single daemon log line" ||
		single.GetSizeBytes() != 128 || single.GetHostname() != "" || single.GetSealedBody() != nil {
		t.Fatalf("opened single log = %+v", single)
	}

	untrustedCheck := proto.CloneOf(sealedCheck)
	untrustedCheck.Detail = "untrusted plaintext detail"
	untrustedMulti := proto.CloneOf(sealedMultiLog)
	untrustedMulti.Path = "/untrusted/path"
	untrustedMulti.HeadLine = "untrusted head"
	orch.mu.Lock()
	orch.resp = &pb.ProxyRepairDoctorResponse{
		Checks:     []*pb.RepairDoctorCheck{untrustedCheck},
		RecentLogs: []*pb.RepairLogSnapshot{untrustedMulti},
	}
	orch.mu.Unlock()

	client.useSealedKeys(nil)
	locked, err := client.RepairDoctor(t.Context())
	if err != nil {
		t.Fatalf("RepairDoctor(locked): %v", err)
	}
	if len(locked.GetChecks()) != 1 || locked.GetChecks()[0].GetDetail() != "" ||
		locked.GetChecks()[0].GetName() != "[box-a] claude" || !locked.GetChecks()[0].GetOk() ||
		locked.GetChecks()[0].GetSealedBody() == nil {
		t.Fatalf("locked check = %+v, want empty detail and preserved headers", locked.GetChecks())
	}
	if len(locked.GetRecentLogs()) != 1 || locked.GetRecentLogs()[0].GetPath() != "" ||
		locked.GetRecentLogs()[0].GetHeadLine() != "" || locked.GetRecentLogs()[0].GetSizeBytes() != 512 ||
		locked.GetRecentLogs()[0].GetHostname() != "box-a" || locked.GetRecentLogs()[0].GetSealedBody() == nil {
		t.Fatalf("locked log = %+v, want empty path/head_line and preserved headers", locked.GetRecentLogs())
	}
}

type sealedPROrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	prs []*pb.PRSummary
}

func (s sealedPROrchestrator) ProxyListRepoPRs(context.Context, *connect.Request[pb.ProxyListRepoPRsRequest]) (*connect.Response[pb.ProxyListRepoPRsResponse], error) {
	out := make([]*pb.PRSummary, len(s.prs))
	for i, pr := range s.prs {
		out[i] = proto.CloneOf(pr)
	}
	return connect.NewResponse(&pb.ProxyListRepoPRsResponse{PullRequests: out}), nil
}

func TestOpensSealedPRSummary(t *testing.T) {
	key := bytes.Repeat([]byte{0x44}, contentkey.KeySize)
	wrongKey := bytes.Repeat([]byte{0x99}, contentkey.KeySize)
	ref := &pb.ContentKeyRef{
		ScopeKind:  pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
		ScopeId:    "org-pr",
		KeyVersion: 1,
	}
	plain := &pb.PRSummary{
		Number:     42,
		Title:      "Seal pull-request titles",
		HeadBranch: "feat/seal-pr",
		State:      pb.PRState_PR_STATE_OPEN,
		Author:     "alice",
		HeadSha:    "deadbeef0123456789",
		CommitAuthors: []*pb.PRCommitAuthor{
			{Login: "alice", Email: "alice@secret.example"},
			{Login: "bob", Email: "bob@secret.example"},
		},
		HasAllCommitAuthors:  true,
		IsConflicted:         true,
		IsDraft:              true,
		BaseBranch:           "main",
		SessionId:            "sess-pr",
		SessionDisplayStatus: pb.DisplayStatus_DISPLAY_STATUS_REVIEW,
	}
	sealedPR, err := envelope.Seal(plain, ref, []string{"number"}, bodyKeySealer{key: key})
	if err != nil {
		t.Fatalf("seal PRSummary: %v", err)
	}
	if sealedPR.GetTitle() != "" || sealedPR.GetAuthor() != "" || len(sealedPR.GetCommitAuthors()) != 0 || sealedPR.GetSealedBody() == nil {
		t.Fatalf("wire PRSummary not sealed: %v", sealedPR)
	}

	assertHeaders := func(t *testing.T, got *pb.PRSummary) {
		t.Helper()
		if got.GetNumber() != 42 ||
			got.GetHeadBranch() != "feat/seal-pr" ||
			got.GetState() != pb.PRState_PR_STATE_OPEN ||
			got.GetHeadSha() != "deadbeef0123456789" ||
			!got.GetHasAllCommitAuthors() ||
			!got.GetIsConflicted() ||
			!got.GetIsDraft() ||
			got.GetBaseBranch() != "main" ||
			got.GetSessionId() != "sess-pr" ||
			got.GetSessionDisplayStatus() != pb.DisplayStatus_DISPLAY_STATUS_REVIEW {
			t.Fatalf("PRSummary headers changed: %v", got)
		}
	}

	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(sealedPROrchestrator{prs: []*pb.PRSummary{sealedPR}})
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	t.Run("opens sealed summary with key", func(t *testing.T) {
		client := NewRemote(server.URL, "token", nil)
		client.useSealedKeys(stubSealingKeys{openKey: key})

		resp, err := client.rpc.ProxyListRepoPRs(t.Context(), connect.NewRequest(&pb.ProxyListRepoPRsRequest{RepoId: "repo-1"}))
		if err != nil {
			t.Fatalf("ProxyListRepoPRs: %v", err)
		}
		if len(resp.Msg.GetPullRequests()) != 1 {
			t.Fatalf("pull_requests count = %d, want 1", len(resp.Msg.GetPullRequests()))
		}
		got := resp.Msg.GetPullRequests()[0]
		assertHeaders(t, got)
		if got.GetSealedBody() != nil {
			t.Fatalf("sealed_body was not cleared: %v", got.GetSealedBody())
		}
		if got.GetTitle() != plain.Title || got.GetAuthor() != plain.Author {
			t.Fatalf("opened PRSummary = %v, want title %q and author %q", got, plain.Title, plain.Author)
		}
		authors := got.GetCommitAuthors()
		if len(authors) != 2 ||
			authors[0].GetLogin() != "alice" || authors[0].GetEmail() != "alice@secret.example" ||
			authors[1].GetLogin() != "bob" || authors[1].GetEmail() != "bob@secret.example" {
			t.Fatalf("opened commit_authors = %v, want alice and bob", authors)
		}
	})

	for _, tc := range []struct {
		name string
		keys contentKeyReader
	}{
		{name: "wrong key leaves title empty", keys: stubSealingKeys{openKey: wrongKey}},
		{name: "missing key leaves title empty", keys: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := NewRemote(server.URL, "token", nil)
			client.useSealedKeys(tc.keys)

			resp, err := client.rpc.ProxyListRepoPRs(t.Context(), connect.NewRequest(&pb.ProxyListRepoPRsRequest{RepoId: "repo-1"}))
			if err != nil {
				t.Fatalf("ProxyListRepoPRs: %v", err)
			}
			got := resp.Msg.GetPullRequests()[0]
			assertHeaders(t, got)
			if got.GetTitle() != "" {
				t.Fatalf("unopenable PRSummary title = %q, want empty (not %q)", got.GetTitle(), encryptedSessionTitle)
			}
			if got.GetAuthor() != "" || len(got.GetCommitAuthors()) != 0 {
				t.Fatalf("unopenable PRSummary leaked body: %v", got)
			}
			if got.GetSealedBody() == nil {
				t.Fatal("unopenable PRSummary cleared sealed_body")
			}
		})
	}
}
