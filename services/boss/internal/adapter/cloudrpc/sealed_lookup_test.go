package cloudrpc

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type sealedLookupOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler

	mu               sync.Mutex
	sessions         []*pb.Session
	chatsBySession   map[string][]*pb.AgentChat
	repos            []*pb.AggregatedRepo
	cronJobs         []*pb.CronJobWithDaemon
	orgs             []*pb.Organization
	listSessionsErr  error
	listReposErr     error
	listCronJobsErr  error
	listSessionsReqs []*pb.ProxyListSessionsRequest
	listChatsCalls   int
	sentChats        []*pb.ProxySendChatMessageRequest
	sentCreates      []*pb.ProxyCreateSessionRequest
	sentCreateCrons  []*pb.ProxyCreateCronJobRequest
	sentUpdateCrons  []*pb.ProxyUpdateCronJobRequest
}

func (s *sealedLookupOrchestrator) ProxyListSessions(_ context.Context, req *connect.Request[pb.ProxyListSessionsRequest]) (*connect.Response[pb.ProxyListSessionsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listSessionsReqs = append(s.listSessionsReqs, proto.CloneOf(req.Msg))
	if s.listSessionsErr != nil {
		return nil, s.listSessionsErr
	}
	var out []*pb.Session
	for _, sess := range s.sessions {
		if !req.Msg.GetIncludeArchived() && sess.GetArchivedAt() != nil {
			continue
		}
		out = append(out, proto.CloneOf(sess))
	}
	return connect.NewResponse(&pb.ProxyListSessionsResponse{Sessions: out}), nil
}

func (s *sealedLookupOrchestrator) ProxyListChats(_ context.Context, req *connect.Request[pb.ProxyListChatsRequest]) (*connect.Response[pb.ProxyListChatsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listChatsCalls++
	return connect.NewResponse(&pb.ProxyListChatsResponse{Chats: s.chatsBySession[req.Msg.GetSessionId()]}), nil
}

func (s *sealedLookupOrchestrator) ProxyListReposAggregated(_ context.Context, _ *connect.Request[pb.ProxyListReposAggregatedRequest]) (*connect.Response[pb.ProxyListReposAggregatedResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listReposErr != nil {
		return nil, s.listReposErr
	}
	return connect.NewResponse(&pb.ProxyListReposAggregatedResponse{Repos: s.repos}), nil
}

func (s *sealedLookupOrchestrator) ProxyListCronJobs(_ context.Context, _ *connect.Request[pb.ProxyListCronJobsRequest]) (*connect.Response[pb.ProxyListCronJobsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listCronJobsErr != nil {
		return nil, s.listCronJobsErr
	}
	return connect.NewResponse(&pb.ProxyListCronJobsResponse{Jobs: s.cronJobs}), nil
}

func (s *sealedLookupOrchestrator) ListOrganizations(_ context.Context, _ *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return connect.NewResponse(&pb.ListOrganizationsResponse{Organizations: s.orgs}), nil
}

func (s *sealedLookupOrchestrator) ProxySendChatMessage(_ context.Context, req *connect.Request[pb.ProxySendChatMessageRequest]) (*connect.Response[pb.ProxySendChatMessageResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sentChats = append(s.sentChats, proto.CloneOf(req.Msg))
	return connect.NewResponse(&pb.ProxySendChatMessageResponse{Delivered: true}), nil
}

func (s *sealedLookupOrchestrator) ProxyCreateSession(_ context.Context, req *connect.Request[pb.ProxyCreateSessionRequest], stream *connect.ServerStream[pb.ProxyCreateSessionResponse]) error {
	s.mu.Lock()
	s.sentCreates = append(s.sentCreates, proto.CloneOf(req.Msg))
	s.mu.Unlock()
	return stream.Send(&pb.ProxyCreateSessionResponse{Body: &pb.ProxyCreateSessionResponse_SetupOutput{SetupOutput: "ok"}})
}

func (s *sealedLookupOrchestrator) ProxyCreateCronJob(_ context.Context, req *connect.Request[pb.ProxyCreateCronJobRequest]) (*connect.Response[pb.ProxyCreateCronJobResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sentCreateCrons = append(s.sentCreateCrons, proto.CloneOf(req.Msg))
	return connect.NewResponse(&pb.ProxyCreateCronJobResponse{Job: &pb.CronJob{Id: "cj-new", RepoId: req.Msg.GetRepoId()}}), nil
}

func (s *sealedLookupOrchestrator) ProxyUpdateCronJob(_ context.Context, req *connect.Request[pb.ProxyUpdateCronJobRequest]) (*connect.Response[pb.ProxyUpdateCronJobResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sentUpdateCrons = append(s.sentUpdateCrons, proto.CloneOf(req.Msg))
	return connect.NewResponse(&pb.ProxyUpdateCronJobResponse{Job: &pb.CronJob{Id: req.Msg.GetId()}}), nil
}

func newSealedLookupServer(t *testing.T, handler *sealedLookupOrchestrator) string {
	t.Helper()
	path, h := bossanovav1connect.NewOrchestratorServiceHandler(handler)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestRemoteSealerFailsClosedOnOrgLookupFailureOrOmission(t *testing.T) {
	key := bytes.Repeat([]byte{0x44}, contentkey.KeySize)
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-team", Version: 1}
	chatNoOrg := "chat-no-org"

	t.Run("RPC error during chat org lookup fails closed", func(t *testing.T) {
		server := &sealedLookupOrchestrator{
			listSessionsErr: connect.NewError(connect.CodeUnavailable, errors.New("bosso down")),
		}
		client := NewRemote(newSealedLookupServer(t, server), "token", nil)
		client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
			"org-team": {status: sealingKeyReady, key: key, ref: ref},
		}})
		if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
			AgentSessionId: "chat-1",
			Message:        "Secret must not leak",
		}); err == nil {
			t.Fatal("SendChatMessage succeeded on org lookup error, want fail-closed error")
		}
		if len(server.sentChats) != 0 {
			t.Fatalf("plaintext chat leaked on lookup error: %v", server.sentChats)
		}
	})

	t.Run("omitted organization_id on session fails closed", func(t *testing.T) {
		server := &sealedLookupOrchestrator{
			sessions: []*pb.Session{{Id: "sess-no-org", OrganizationId: "", AgentSessionId: &chatNoOrg}},
		}
		client := NewRemote(newSealedLookupServer(t, server), "token", nil)
		client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
			"org-team": {status: sealingKeyReady, key: key, ref: ref},
		}})
		if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
			AgentSessionId: chatNoOrg,
			Message:        "Secret must not leak",
		}); err == nil {
			t.Fatal("SendChatMessage succeeded with empty organization_id, want fail-closed error")
		}
		if len(server.sentChats) != 0 {
			t.Fatalf("plaintext chat leaked when organization_id omitted: %v", server.sentChats)
		}
	})

	t.Run("RPC error during cron org lookup fails closed", func(t *testing.T) {
		server := &sealedLookupOrchestrator{
			listCronJobsErr: connect.NewError(connect.CodeUnavailable, errors.New("cron list failed")),
		}
		client := NewRemote(newSealedLookupServer(t, server), "token", nil)
		client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
			"org-team": {status: sealingKeyReady, key: key, ref: ref},
		}})
		prompt := "Secret cron prompt"
		if _, err := client.UpdateCronJob(t.Context(), &pb.UpdateCronJobRequest{
			Id:     "cj-1",
			Prompt: &prompt,
		}); err == nil {
			t.Fatal("UpdateCronJob succeeded on org lookup error, want fail-closed error")
		}
		if len(server.sentUpdateCrons) != 0 {
			t.Fatalf("plaintext cron update leaked: %v", server.sentUpdateCrons)
		}
	})
}

func TestRemoteSealsUnmappedPersonalRepoRequests(t *testing.T) {
	key := bytes.Repeat([]byte{0x52}, contentkey.KeySize)
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user-1", Version: 1}
	server := &sealedLookupOrchestrator{
		repos: []*pb.AggregatedRepo{
			{OrganizationId: "", Daemons: []*pb.DaemonRepoRef{{DaemonId: "d-1", RepoId: "repo-personal"}}},
		},
		orgs: []*pb.Organization{
			{Id: "org-team", IsPersonal: false},
			{Id: "org-personal", IsPersonal: true},
		},
	}
	client := NewRemote(newSealedLookupServer(t, server), "token", nil)
	client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
		"org-personal": {status: sealingKeyReady, key: key, ref: ref},
	}})

	if _, err := client.CreateCronJob(t.Context(), &pb.CreateCronJobRequest{
		RepoId: "repo-personal",
		Name:   "personal-job",
		Prompt: "Secret personal cron prompt",
	}); err != nil {
		t.Fatalf("CreateCronJob on unmapped repo: %v", err)
	}
	if len(server.sentCreateCrons) != 1 {
		t.Fatalf("sentCreateCrons = %d, want 1", len(server.sentCreateCrons))
	}
	cronWire := server.sentCreateCrons[0]
	if cronWire.GetOrganizationId() != "org-personal" || cronWire.GetPrompt() != "" || cronWire.GetSealedBody() == nil {
		t.Fatalf("cron wire = %v, want sealed under org-personal", cronWire)
	}

	stream, err := client.rpc.ProxyCreateSession(t.Context(), connect.NewRequest(&pb.ProxyCreateSessionRequest{
		DaemonId: "d-1",
		RepoId:   "repo-personal",
		Title:    "Secret personal session",
		Plan:     "Secret personal plan",
	}))
	if err != nil {
		t.Fatalf("ProxyCreateSession on unmapped repo: %v", err)
	}
	for stream.Receive() {
	}
	if err := stream.Err(); err != nil {
		t.Fatalf("stream err: %v", err)
	}
	_ = stream.Close()
	if len(server.sentCreates) != 1 {
		t.Fatalf("sentCreates = %d, want 1", len(server.sentCreates))
	}
	createWire := server.sentCreates[0]
	if createWire.GetOrganizationId() != "org-personal" || createWire.GetTitle() != "" || createWire.GetPlan() != "" || createWire.GetSealedBody() == nil {
		t.Fatalf("create wire = %v, want sealed under org-personal", createWire)
	}
}

func TestRemoteCronLookupResolvesMappedRepoOrgWithoutPoisoningRepoCache(t *testing.T) {
	keyB := bytes.Repeat([]byte{0x6b}, contentkey.KeySize)
	refB := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-B", Version: 1}
	server := &sealedLookupOrchestrator{
		repos: []*pb.AggregatedRepo{
			{OrganizationId: "org-B", Daemons: []*pb.DaemonRepoRef{{DaemonId: "d-orgA", RepoId: "repo-mapped-b"}}},
		},
		cronJobs: []*pb.CronJobWithDaemon{
			// Daemon is claimed in org-A, while repo-mapped-b belongs to org-B.
			{OrganizationId: "org-A", DaemonId: "d-orgA", Job: &pb.CronJob{Id: "cj-cross", RepoId: "repo-mapped-b"}},
		},
	}
	client := NewRemote(newSealedLookupServer(t, server), "token", nil)
	client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
		"org-B": {status: sealingKeyReady, key: keyB, ref: refB},
	}})

	if _, err := client.rpc.ProxyListCronJobs(t.Context(), connect.NewRequest(&pb.ProxyListCronJobsRequest{})); err != nil {
		t.Fatalf("ProxyListCronJobs: %v", err)
	}
	prompt := "Updated secret prompt"
	if _, err := client.UpdateCronJob(t.Context(), &pb.UpdateCronJobRequest{
		Id:     "cj-cross",
		Prompt: &prompt,
	}); err != nil {
		t.Fatalf("UpdateCronJob: %v", err)
	}
	if len(server.sentUpdateCrons) != 1 || server.sentUpdateCrons[0].GetOrganizationId() != "org-B" || server.sentUpdateCrons[0].GetPrompt() != "" || server.sentUpdateCrons[0].GetSealedBody() == nil {
		t.Fatalf("update cron wire = %v, want sealed under org-B", server.sentUpdateCrons)
	}

	if _, err := client.CreateCronJob(t.Context(), &pb.CreateCronJobRequest{
		RepoId: "repo-mapped-b",
		Name:   "cross-org-create",
		Prompt: "New secret prompt",
	}); err != nil {
		t.Fatalf("CreateCronJob: %v", err)
	}
	if len(server.sentCreateCrons) != 1 || server.sentCreateCrons[0].GetOrganizationId() != "org-B" || server.sentCreateCrons[0].GetPrompt() != "" || server.sentCreateCrons[0].GetSealedBody() == nil {
		t.Fatalf("create cron wire = %v, want sealed under org-B (not poisoned by org-A)", server.sentCreateCrons)
	}
}

func TestRemoteChatOrgLookupSkipsArchivedAndNegativeCachesMisses(t *testing.T) {
	key := bytes.Repeat([]byte{0x7a}, contentkey.KeySize)
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-team", Version: 1}
	now := time.Unix(1_800_000_000, 0)
	primary := "chat-primary"
	archPrimary := "chat-arch"
	server := &sealedLookupOrchestrator{
		sessions: []*pb.Session{
			{Id: "sess-active", OrganizationId: "org-team", AgentSessionId: &primary},
			{Id: "sess-arch-1", OrganizationId: "org-team", AgentSessionId: &archPrimary, ArchivedAt: timestamppb.New(now)},
			{Id: "sess-arch-2", OrganizationId: "org-team", ArchivedAt: timestamppb.New(now)},
		},
		chatsBySession: map[string][]*pb.AgentChat{
			"sess-active": {{SessionId: "sess-active", AgentSessionId: "chat-secondary"}},
		},
	}
	client := NewRemote(newSealedLookupServer(t, server), "token", nil)
	client.sealed.now = func() time.Time { return now }
	client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
		"org-team": {status: sealingKeyReady, key: key, ref: ref},
	}})

	for range 2 {
		if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
			AgentSessionId: "chat-missing",
			Message:        "Unknown chat",
		}); err == nil {
			t.Fatal("SendChatMessage to missing chat succeeded, want error")
		}
	}
	server.mu.Lock()
	listReqs := append([]*pb.ProxyListSessionsRequest(nil), server.listSessionsReqs...)
	listChats := server.listChatsCalls
	server.mu.Unlock()
	if len(listReqs) != 1 || listReqs[0].GetIncludeArchived() {
		t.Fatalf("ProxyListSessions requests = %v, want 1 active-only request", listReqs)
	}
	if listChats != 1 {
		t.Fatalf("ProxyListChats calls = %d, want 1 (archived skipped and miss negative-cached)", listChats)
	}

	// Secondary chat discovered during the active scan is already cached and seals without extra RPCs.
	if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
		AgentSessionId: "chat-secondary",
		Message:        "Secondary chat secret",
	}); err != nil {
		t.Fatalf("SendChatMessage to secondary chat: %v", err)
	}
	server.mu.Lock()
	afterListChats := server.listChatsCalls
	sent := append([]*pb.ProxySendChatMessageRequest(nil), server.sentChats...)
	server.mu.Unlock()
	if afterListChats != 1 || len(sent) != 1 || sent[0].GetMessage() != "" || sent[0].GetOrganizationId() != "org-team" {
		t.Fatalf("secondary chat send: listChats=%d sent=%v", afterListChats, sent)
	}
}
