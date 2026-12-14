package cloudrpc

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/domain/rpc"
	"github.com/recurser/boss/internal/domain/rpcerr"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	"github.com/recurser/bossalib/contract/cloud/devicesig"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type recordedViewerSign struct {
	daemonID string
	cmd      *pb.OrchestratorCommand
}

type cloudrpcFakeViewerSigner struct {
	mu       sync.Mutex
	err      error
	resp     *pb.SignViewerCommandResponse
	override func(*pb.SignViewerCommandRequest) (*pb.SignViewerCommandResponse, error)
	calls    int
	origins  []string
	signed   []recordedViewerSign
}

func (f *cloudrpcFakeViewerSigner) SignViewerCommand(_ context.Context, req *pb.SignViewerCommandRequest) (*pb.SignViewerCommandResponse, error) {
	cmd := &pb.OrchestratorCommand{}
	_ = proto.Unmarshal(req.GetCommand(), cmd)

	f.mu.Lock()
	f.calls++
	f.origins = append(f.origins, req.GetCloudOrigin())
	f.signed = append(f.signed, recordedViewerSign{daemonID: req.GetDaemonId(), cmd: proto.CloneOf(cmd)})
	override := f.override
	err := f.err
	resp := f.resp
	f.mu.Unlock()

	if override != nil {
		return override(req)
	}
	if err != nil {
		return nil, err
	}
	if resp != nil {
		return resp, nil
	}
	if err := proto.Unmarshal(req.GetCommand(), cmd); err != nil {
		return nil, err
	}
	stmtBytes, err := proto.Marshal(&pb.ViewerCommandStatement{
		DaemonId:       req.GetDaemonId(),
		ViewerDeviceId: "viewer-device-1",
		Nonce:          bytes.Repeat([]byte{0x42}, 16),
		IssuedAt:       timestamppb.Now(),
		Command:        cmd,
	})
	if err != nil {
		return nil, err
	}
	return &pb.SignViewerCommandResponse{
		Statement: stmtBytes,
		Signature: bytes.Repeat([]byte{0xaa}, 64),
	}, nil
}

type recordedViewerCall struct {
	procedure string
	headers   []string
	req       proto.Message
}

type cloudrpcViewerCommandOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler

	mu                    sync.Mutex
	sessions              []*pb.Session
	chatsBySession        map[string][]*pb.AgentChat
	repos                 []*pb.AggregatedRepo
	daemons               []*pb.DaemonInfo
	failedDaemonOrgs      []*pb.OrganizationDaemonReadFailure
	cronJobs              []*pb.CronJobWithDaemon
	requireSignedCronList bool
	emptyTrashFn          func(*pb.ProxyEmptyTrashRequest) (*pb.ProxyEmptyTrashResponse, error)
	getSessionErr         error
	listDaemonsErr        error
	recorded              []recordedViewerCall
}

func (o *cloudrpcViewerCommandOrchestrator) record(proc string, hdr http.Header, req proto.Message) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.recorded = append(o.recorded, recordedViewerCall{
		procedure: proc,
		headers:   append([]string(nil), hdr.Values(viewerCommandHeader)...),
		req:       proto.Clone(req),
	})
}

func (o *cloudrpcViewerCommandOrchestrator) lastCall(t *testing.T, proc string) recordedViewerCall {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := len(o.recorded) - 1; i >= 0; i-- {
		if o.recorded[i].procedure == proc {
			return o.recorded[i]
		}
	}
	t.Fatalf("server recorded no call for procedure %q", proc)
	return recordedViewerCall{}
}

func (o *cloudrpcViewerCommandOrchestrator) callCount(proc string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := 0
	for _, c := range o.recorded {
		if c.procedure == proc {
			n++
		}
	}
	return n
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyGetSession(_ context.Context, req *connect.Request[pb.ProxyGetSessionRequest]) (*connect.Response[pb.ProxyGetSessionResponse], error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.getSessionErr != nil {
		return nil, o.getSessionErr
	}
	for _, s := range o.sessions {
		if s.GetId() == req.Msg.GetId() {
			return connect.NewResponse(&pb.ProxyGetSessionResponse{Session: proto.CloneOf(s)}), nil
		}
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("session not found"))
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyListSessions(_ context.Context, req *connect.Request[pb.ProxyListSessionsRequest]) (*connect.Response[pb.ProxyListSessionsResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyListSessionsProcedure, req.Header(), req.Msg)
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]*pb.Session, 0, len(o.sessions))
	for _, s := range o.sessions {
		if !req.Msg.GetIncludeArchived() && s.GetArchivedAt() != nil {
			continue
		}
		out = append(out, proto.CloneOf(s))
	}
	return connect.NewResponse(&pb.ProxyListSessionsResponse{Sessions: out}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyListChats(_ context.Context, req *connect.Request[pb.ProxyListChatsRequest]) (*connect.Response[pb.ProxyListChatsResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyListChatsProcedure, req.Header(), req.Msg)
	o.mu.Lock()
	defer o.mu.Unlock()
	return connect.NewResponse(&pb.ProxyListChatsResponse{Chats: o.chatsBySession[req.Msg.GetSessionId()]}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyListReposAggregated(_ context.Context, req *connect.Request[pb.ProxyListReposAggregatedRequest]) (*connect.Response[pb.ProxyListReposAggregatedResponse], error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if req.Msg.OrganizationId != nil {
		narrowed := make([]*pb.AggregatedRepo, 0, len(o.repos))
		for _, repo := range o.repos {
			if repo.GetOrganizationId() == req.Msg.GetOrganizationId() {
				narrowed = append(narrowed, repo)
			}
		}
		return connect.NewResponse(&pb.ProxyListReposAggregatedResponse{Repos: narrowed}), nil
	}
	return connect.NewResponse(&pb.ProxyListReposAggregatedResponse{Repos: o.repos}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ListDaemons(_ context.Context, req *connect.Request[pb.ListDaemonsRequest]) (*connect.Response[pb.ListDaemonsResponse], error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.listDaemonsErr != nil {
		return nil, o.listDaemonsErr
	}
	if req.Msg.OrganizationId != nil {
		narrowed := make([]*pb.DaemonInfo, 0, len(o.daemons))
		for _, d := range o.daemons {
			if d.GetOrganizationId() == req.Msg.GetOrganizationId() {
				narrowed = append(narrowed, d)
			}
		}
		return connect.NewResponse(&pb.ListDaemonsResponse{Daemons: narrowed}), nil
	}
	return connect.NewResponse(&pb.ListDaemonsResponse{
		Daemons:             o.daemons,
		FailedOrganizations: o.failedDaemonOrgs,
	}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyListCronJobs(_ context.Context, req *connect.Request[pb.ProxyListCronJobsRequest]) (*connect.Response[pb.ProxyListCronJobsResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyListCronJobsProcedure, req.Header(), req.Msg)
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.requireSignedCronList {
		return connect.NewResponse(&pb.ProxyListCronJobsResponse{Jobs: o.cronJobs}), nil
	}
	signedDaemons := signedListCronJobsDaemons(req.Header())
	var filtered []*pb.CronJobWithDaemon
	for _, entry := range o.cronJobs {
		if signedDaemons[entry.GetDaemonId()] {
			filtered = append(filtered, entry)
		}
	}
	return connect.NewResponse(&pb.ProxyListCronJobsResponse{Jobs: filtered}), nil
}

func signedListCronJobsDaemons(hdr http.Header) map[string]bool {
	out := make(map[string]bool)
	values := hdr.Values(viewerCommandHeader)
	if len(values) != 1 || values[0] == "" {
		return out
	}
	want := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_ListCronJobs{ListCronJobs: &pb.ListCronJobsCommand{}}}
	for _, part := range strings.Split(values[0], ",") {
		wire, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(part))
		if err != nil {
			continue
		}
		sig := &pb.ViewerCommandSignature{}
		if err := proto.Unmarshal(wire, sig); err != nil {
			continue
		}
		stmt := &pb.ViewerCommandStatement{}
		if err := proto.Unmarshal(sig.GetStatement(), stmt); err != nil {
			continue
		}
		if proto.Equal(stmt.GetCommand(), want) && stmt.GetDaemonId() != "" {
			out[stmt.GetDaemonId()] = true
		}
	}
	return out
}

func (o *cloudrpcViewerCommandOrchestrator) ProxySendChatMessage(_ context.Context, req *connect.Request[pb.ProxySendChatMessageRequest]) (*connect.Response[pb.ProxySendChatMessageResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxySendChatMessageProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxySendChatMessageResponse{Delivered: true}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyGetChatTranscript(_ context.Context, req *connect.Request[pb.ProxyGetChatTranscriptRequest]) (*connect.Response[pb.ProxyGetChatTranscriptResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyGetChatTranscriptProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyGetChatTranscriptResponse{Exists: true}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyCreateCronJob(_ context.Context, req *connect.Request[pb.ProxyCreateCronJobRequest]) (*connect.Response[pb.ProxyCreateCronJobResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyCreateCronJobProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyCreateCronJobResponse{Job: &pb.CronJob{Id: "cron-created", RepoId: req.Msg.GetRepoId()}}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyUpdateCronJob(_ context.Context, req *connect.Request[pb.ProxyUpdateCronJobRequest]) (*connect.Response[pb.ProxyUpdateCronJobResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyUpdateCronJobProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyUpdateCronJobResponse{Job: &pb.CronJob{Id: req.Msg.GetId()}}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyGetNote(_ context.Context, req *connect.Request[pb.ProxyGetNoteRequest]) (*connect.Response[pb.ProxyGetNoteResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyGetNoteProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyGetNoteResponse{Note: &pb.Note{Id: req.Msg.GetId()}}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyListNotes(_ context.Context, req *connect.Request[pb.ProxyListNotesRequest]) (*connect.Response[pb.ProxyListNotesResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyListNotesProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyListNotesResponse{}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyCreateNote(_ context.Context, req *connect.Request[pb.ProxyCreateNoteRequest]) (*connect.Response[pb.ProxyCreateNoteResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyCreateNoteProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyCreateNoteResponse{Note: &pb.Note{Id: "note-created"}}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyUpdateNote(_ context.Context, req *connect.Request[pb.ProxyUpdateNoteRequest]) (*connect.Response[pb.ProxyUpdateNoteResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyUpdateNoteResponse{Note: &pb.Note{Id: req.Msg.GetId()}}), nil
}

func (o *cloudrpcViewerCommandOrchestrator) ProxyListGitHubCallbacks(_ context.Context, req *connect.Request[pb.ProxyListGitHubCallbacksRequest]) (*connect.Response[pb.ProxyListGitHubCallbacksResponse], error) {
	o.record(bossanovav1connect.OrchestratorServiceProxyListGitHubCallbacksProcedure, req.Header(), req.Msg)
	return connect.NewResponse(&pb.ProxyListGitHubCallbacksResponse{}), nil
}

func newViewerCommandTestServer(t *testing.T, handler *cloudrpcViewerCommandOrchestrator) string {
	t.Helper()
	path, h := bossanovav1connect.NewOrchestratorServiceHandler(handler)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func decodeSingleViewerStatement(t *testing.T, call recordedViewerCall) *pb.ViewerCommandStatement {
	t.Helper()
	if len(call.headers) != 1 {
		t.Fatalf("%s: got %d %s headers, want 1", call.procedure, len(call.headers), viewerCommandHeader)
	}
	return decodeViewerToken(t, call.procedure, call.headers[0])
}

// viewerOriginMismatchError is bossd's refusal to sign for a cloud other than
// its own.
func viewerOriginMismatchError(t *testing.T) error {
	t.Helper()
	mismatch := connect.NewError(connect.CodeFailedPrecondition, errors.New("this daemon signs viewer commands only for https://bossanova.dev"))
	detail, err := connect.NewErrorDetail(&errdetails.ErrorInfo{Reason: daemoncaps.ViewerCommandOriginMismatchReason, Domain: daemoncaps.ErrorInfoDomain})
	if err != nil {
		t.Fatalf("NewErrorDetail: %v", err)
	}
	mismatch.AddDetail(detail)
	return mismatch
}

func assertSignedMatchesWire(t *testing.T, call recordedViewerCall, wantDaemonID string) {
	t.Helper()
	stmt := decodeSingleViewerStatement(t, call)
	if stmt.GetDaemonId() != wantDaemonID {
		t.Fatalf("%s: statement daemon_id = %q, want %q", call.procedure, stmt.GetDaemonId(), wantDaemonID)
	}
	decision, ok := viewerCommandDecisions[call.procedure]
	if !ok || decision.builder == nil {
		t.Fatalf("missing builder for %q", call.procedure)
	}
	wantCmd, ok := decision.builder(call.req)
	if !ok {
		t.Fatalf("builder(%s) returned ok == false for wire request %v", call.procedure, call.req)
	}
	if !proto.Equal(stmt.GetCommand(), wantCmd) {
		t.Fatalf("%s: signed command != builder(wire request):\ngot:  %v\nwant: %v", call.procedure, stmt.GetCommand(), wantCmd)
	}
}

func TestViewerCommandSignerSignsInScopeProcedures_TerminalEncryption_AC296804(t *testing.T) {
	key := bytes.Repeat([]byte{0x77}, contentkey.KeySize)
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 1}
	primaryChat := "chat-primary"
	noOrgPrimaryChat := "chat-no-org"

	newFixture := func() *cloudrpcViewerCommandOrchestrator {
		return &cloudrpcViewerCommandOrchestrator{
			sessions: []*pb.Session{
				{Id: "sess-1", OrganizationId: "org-1", DaemonId: "daemon-sess", AgentSessionId: &primaryChat},
				{Id: "sess-no-org", OrganizationId: "", DaemonId: "daemon-no-org", AgentSessionId: &noOrgPrimaryChat},
			},
			chatsBySession: map[string][]*pb.AgentChat{
				"sess-1":      {{Id: "c-sec-1", SessionId: "sess-1", AgentSessionId: "chat-secondary"}},
				"sess-no-org": {{Id: "c-sec-2", SessionId: "sess-no-org", AgentSessionId: "chat-secondary-no-org"}},
			},
			repos: []*pb.AggregatedRepo{
				{
					OrganizationId: "org-1",
					Daemons: []*pb.DaemonRepoRef{
						{DaemonId: "daemon-own-1", RepoId: "repo-single", DaemonHostname: "macbook.local"},
						{DaemonId: "daemon-peer", RepoId: "repo-single", DaemonHostname: "teammate.local"},
					},
				},
				{
					OrganizationId: "org-1",
					Daemons: []*pb.DaemonRepoRef{
						{DaemonId: "daemon-own-1", RepoId: "repo-shared", DaemonHostname: "macbook.local"},
						{DaemonId: "daemon-own-2", RepoId: "repo-shared", DaemonHostname: "studio.local"},
					},
				},
			},
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-own-1", Hostname: "macbook.local", Online: true, OrganizationId: "org-1"},
				{DaemonId: "daemon-own-2", Hostname: "studio.local", Online: false, OrganizationId: "org-1"},
			},
			cronJobs: []*pb.CronJobWithDaemon{
				{
					Job:            &pb.CronJob{Id: "cron-1", RepoId: "repo-single"},
					DaemonId:       "daemon-cron-owner",
					DaemonHostname: "cronbox.local",
					OrganizationId: "org-1",
				},
			},
		}
	}

	t.Run("signs sealed ProxySendChatMessage for primary chat after sealing", func(t *testing.T) {
		server := newFixture()
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
			"org-1": {status: sealingKeyReady, key: key, ref: ref},
		}})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
			AgentSessionId: primaryChat,
			Message:        "secret message body",
			Submit:         true,
		}); err != nil {
			t.Fatalf("SendChatMessage: %v", err)
		}
		call := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxySendChatMessageProcedure)
		wire := call.req.(*pb.ProxySendChatMessageRequest)
		if wire.GetSealedBody() == nil || wire.GetMessage() != "" {
			t.Fatalf("expected sealed wire request before signing, got %v", wire)
		}
		assertSignedMatchesWire(t, call, "daemon-sess")
	})

	t.Run("resolves secondary chat and session with empty organization_id", func(t *testing.T) {
		server := newFixture()
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useSealedKeys(anyOrgSealingKeys{key: readySealingKey})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
			AgentSessionId: "chat-secondary",
			Message:        "hello secondary",
			Submit:         true,
		}); err != nil {
			t.Fatalf("SendChatMessage secondary: %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxySendChatMessageProcedure), "daemon-sess")

		if _, err := client.GetChatTranscript(t.Context(), &pb.GetChatTranscriptRequest{
			SessionId:      "sess-no-org",
			AgentSessionId: noOrgPrimaryChat,
			MaxMessages:    5,
		}); err != nil {
			t.Fatalf("GetChatTranscript(sess-no-org): %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyGetChatTranscriptProcedure), "daemon-no-org")

		if _, err := client.GetChatTranscript(t.Context(), &pb.GetChatTranscriptRequest{
			AgentSessionId: "chat-secondary-no-org",
			MaxMessages:    5,
		}); err != nil {
			t.Fatalf("GetChatTranscript(chat-secondary-no-org): %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyGetChatTranscriptProcedure), "daemon-no-org")

		if _, err := client.ListGitHubCallbacks(t.Context(), &pb.ListGitHubCallbacksRequest{
			TargetChatId: proto.String(primaryChat),
			RepoOwner:    proto.String("acme"),
		}); err != nil {
			t.Fatalf("ListGitHubCallbacks: %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyListGitHubCallbacksProcedure), "daemon-sess")
	})

	t.Run("resolves single own repo holder and signs all note procedures", func(t *testing.T) {
		server := newFixture()
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useSealedKeys(anyOrgSealingKeys{key: readySealingKey})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		if _, err := client.GetNote(t.Context(), "repo-single", "note-1"); err != nil {
			t.Fatalf("GetNote: %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyGetNoteProcedure), "daemon-own-1")

		if _, err := client.ListNotes(t.Context(), &pb.ListNotesRequest{RepoId: proto.String("  repo-single  "), Limit: 10}); err != nil {
			t.Fatalf("ListNotes: %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyListNotesProcedure), "daemon-own-1")

		if _, err := client.CreateNote(t.Context(), &pb.CreateNoteRequest{RepoId: "repo-single", Body: "note body", Tags: []string{"t1"}}); err != nil {
			t.Fatalf("CreateNote: %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyCreateNoteProcedure), "daemon-own-1")

		if _, err := client.UpdateNote(t.Context(), "repo-single", &pb.UpdateNoteRequest{Id: "note-1", Body: proto.String("edited")}); err != nil {
			t.Fatalf("UpdateNote: %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure), "daemon-own-1")
	})

	t.Run("resolves cron create and update by explicit daemon_id, sole Ready daemon, and cron id after sealing", func(t *testing.T) {
		server := newFixture()
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
			"org-1": {status: sealingKeyReady, key: key, ref: ref},
		}})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		if _, err := client.CreateCronJobOn(t.Context(), "daemon-explicit", &pb.CreateCronJobRequest{
			RepoId:   "repo-single",
			Name:     "explicit-cron",
			Prompt:   "secret cron prompt",
			Schedule: "0 * * * *",
		}); err != nil {
			t.Fatalf("CreateCronJobOn explicit: %v", err)
		}
		createExplicitCall := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyCreateCronJobProcedure)
		if createExplicitCall.req.(*pb.ProxyCreateCronJobRequest).GetSealedBody() == nil {
			t.Fatal("expected sealed ProxyCreateCronJobRequest")
		}
		assertSignedMatchesWire(t, createExplicitCall, "daemon-explicit")

		if _, err := client.CreateCronJob(t.Context(), &pb.CreateCronJobRequest{
			RepoId:   "repo-single",
			Name:     "sole-ready-cron",
			Prompt:   "another secret prompt",
			Schedule: "0 * * * *",
		}); err != nil {
			t.Fatalf("CreateCronJob sole ready: %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyCreateCronJobProcedure), "daemon-own-1")

		if _, err := client.UpdateCronJobOn(t.Context(), "daemon-explicit-update", &pb.UpdateCronJobRequest{
			Id:     "cron-1",
			Prompt: proto.String("sealed update prompt"),
		}); err != nil {
			t.Fatalf("UpdateCronJobOn explicit: %v", err)
		}
		updateExplicitCall := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateCronJobProcedure)
		if updateExplicitCall.req.(*pb.ProxyUpdateCronJobRequest).GetSealedBody() == nil {
			t.Fatal("expected sealed ProxyUpdateCronJobRequest")
		}
		assertSignedMatchesWire(t, firstViewerToken(updateExplicitCall), "daemon-explicit-update")

		if _, err := client.UpdateCronJob(t.Context(), &pb.UpdateCronJobRequest{
			Id:     "cron-1",
			Prompt: proto.String("sealed resolved update prompt"),
		}); err != nil {
			t.Fatalf("UpdateCronJob resolved: %v", err)
		}
		assertSignedMatchesWire(t, firstViewerToken(server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateCronJobProcedure)), "daemon-cron-owner")
	})

	t.Run("routes a cron create with no daemon_id to the repo's own holder and signs it once", func(t *testing.T) {
		server := newFixture()
		server.daemons = []*pb.DaemonInfo{
			{DaemonId: "daemon-own-1", Hostname: "macbook.local", Online: true, OrganizationId: "org-1"},
			{DaemonId: "daemon-other-org", Hostname: "work.local", Online: true, OrganizationId: "org-2"},
			{DaemonId: "daemon-third", Hostname: "lab.local", Online: true, OrganizationId: "org-3"},
		}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useSealedKeys(stubSealingKeys{results: map[string]sealingKeyResult{
			"org-1": {status: sealingKeyReady, key: key, ref: ref},
		}})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		// A prompt large enough that one signature per online daemon would
		// overflow the 64 KiB header cap; a single routed signature fits.
		if _, err := client.CreateCronJob(t.Context(), &pb.CreateCronJobRequest{
			RepoId:   "repo-single",
			Name:     "routed-cron",
			Prompt:   strings.Repeat("p", 20<<10),
			Schedule: "0 * * * *",
		}); err != nil {
			t.Fatalf("CreateCronJob: %v", err)
		}
		call := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyCreateCronJobProcedure)
		if got := call.req.(*pb.ProxyCreateCronJobRequest).GetDaemonId(); got != "daemon-own-1" {
			t.Fatalf("wire daemon_id = %q, want the repo's own holder daemon-own-1", got)
		}
		assertSignedMatchesWire(t, call, "daemon-own-1")
	})

	t.Run("leaves a cron create unrouted and unsigned when the repo has several own holders", func(t *testing.T) {
		server := newFixture()
		server.daemons = []*pb.DaemonInfo{
			{DaemonId: "daemon-own-1", Hostname: "macbook.local", Online: true, OrganizationId: "org-1"},
			{DaemonId: "daemon-own-2", Hostname: "studio.local", Online: true, OrganizationId: "org-1"},
		}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useSealedKeys(anyOrgSealingKeys{key: readySealingKey})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		if _, err := client.CreateCronJob(t.Context(), &pb.CreateCronJobRequest{
			RepoId:   "repo-shared",
			Name:     "ambiguous-cron",
			Prompt:   "prompt",
			Schedule: "0 * * * *",
		}); err != nil {
			t.Fatalf("CreateCronJob: %v", err)
		}
		call := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyCreateCronJobProcedure)
		if got := call.req.(*pb.ProxyCreateCronJobRequest).GetDaemonId(); got != "" {
			t.Fatalf("wire daemon_id = %q, want empty so bosso picks", got)
		}
		if len(call.headers) != 0 {
			t.Fatalf("ambiguous cron create sent headers %v, want none", call.headers)
		}
	})

	t.Run("passes header-only and unresolved targets through unsigned", func(t *testing.T) {
		server := newFixture()
		server.daemons = []*pb.DaemonInfo{
			{DaemonId: "daemon-own-1", Hostname: "macbook.local", Online: true, OrganizationId: "org-1"},
			{DaemonId: "daemon-own-2", Hostname: "studio.local", Online: true, OrganizationId: "org-1"},
		}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useSealedKeys(anyOrgSealingKeys{key: readySealingKey})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		if _, err := client.ListSessions(t.Context(), &pb.ListSessionsRequest{}, rpc.SessionReadOptions{}); err != nil {
			t.Fatalf("ListSessions: %v", err)
		}
		if got := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyListSessionsProcedure).headers; len(got) != 0 {
			t.Fatalf("ProxyListSessions sent headers %v, want none", got)
		}

		client.sealed.cacheChatOrg("chat-unknown", "org-1")
		if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
			AgentSessionId: "chat-unknown",
			Message:        "hello unknown",
			Submit:         true,
		}); err != nil {
			t.Fatalf("SendChatMessage unknown: %v", err)
		}
		if got := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxySendChatMessageProcedure).headers; len(got) != 0 {
			t.Fatalf("SendChatMessage unknown sent headers %v, want none", got)
		}
	})
}

func TestViewerCommandSignerRefusesWhenDaemonCannotSign_TerminalEncryption_AC296805(t *testing.T) {
	primaryChat := "chat-refuse"
	newServer := func() *cloudrpcViewerCommandOrchestrator {
		return &cloudrpcViewerCommandOrchestrator{
			sessions: []*pb.Session{
				{Id: "sess-refuse", DaemonId: "daemon-no-host", AgentSessionId: &primaryChat},
			},
			repos: []*pb.AggregatedRepo{
				{
					OrganizationId: "org-1",
					Daemons: []*pb.DaemonRepoRef{
						{DaemonId: "daemon-host-1", RepoId: "repo-host", DaemonHostname: "studio.local"},
					},
				},
			},
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-host-1", Hostname: "studio.local", Online: true},
			},
		}
	}

	refusalCases := []struct {
		name   string
		signer localViewerCommandSigner
	}{
		{
			name:   "no daemon client",
			signer: &lazyViewerCommandSigner{dial: func() localViewerCommandSigner { return nil }},
		},
		{
			name:   "Unavailable",
			signer: &cloudrpcFakeViewerSigner{err: connect.NewError(connect.CodeUnavailable, errors.New("socket down"))},
		},
		{
			name:   "Unimplemented",
			signer: &cloudrpcFakeViewerSigner{err: connect.NewError(connect.CodeUnimplemented, errors.New("old daemon"))},
		},
		{
			name:   "FailedPrecondition",
			signer: &cloudrpcFakeViewerSigner{err: connect.NewError(connect.CodeFailedPrecondition, errors.New("not enrolled"))},
		},
		{
			name:   "DeadlineExceeded",
			signer: &cloudrpcFakeViewerSigner{err: connect.NewError(connect.CodeDeadlineExceeded, errors.New("timed out"))},
		},
		{
			name:   "empty response",
			signer: &cloudrpcFakeViewerSigner{resp: &pb.SignViewerCommandResponse{}},
		},
		{
			name: "nil response",
			signer: &cloudrpcFakeViewerSigner{override: func(*pb.SignViewerCommandRequest) (*pb.SignViewerCommandResponse, error) {
				return nil, nil
			}},
		},
	}

	for _, tc := range refusalCases {
		t.Run(tc.name+" uses hostname when known", func(t *testing.T) {
			server := newServer()
			client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
			client.useViewerCommandSigner(tc.signer)

			_, err := client.GetNote(t.Context(), "repo-host", "note-1")
			if err == nil {
				t.Fatal("GetNote succeeded when daemon could not sign, want FailedPrecondition")
			}
			if connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("code = %v, want %v", connect.CodeOf(err), connect.CodeFailedPrecondition)
			}
			var connectErr *connect.Error
			if !errors.As(err, &connectErr) {
				t.Fatalf("expected *connect.Error in chain, got %T", err)
			}
			wantText := daemoncaps.DeviceVerificationRequiredText("studio.local")
			if connectErr.Message() != wantText {
				t.Fatalf("connectErr.Message() = %q, want %q", connectErr.Message(), wantText)
			}
			if rpcerr.Message(err) != wantText {
				t.Fatalf("rpcerr.Message(err) = %q, want %q", rpcerr.Message(err), wantText)
			}
			if server.callCount(bossanovav1connect.OrchestratorServiceProxyGetNoteProcedure) != 0 {
				t.Fatalf("server received ProxyGetNote despite signing refusal")
			}
		})
	}

	t.Run("falls back to daemon id when hostname unknown", func(t *testing.T) {
		server := newServer()
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{
			err: connect.NewError(connect.CodeFailedPrecondition, errors.New("not a member")),
		})

		_, err := client.GetChatTranscript(t.Context(), &pb.GetChatTranscriptRequest{
			SessionId:      "sess-refuse",
			AgentSessionId: primaryChat,
		})
		if err == nil {
			t.Fatal("GetChatTranscript succeeded when daemon could not sign, want FailedPrecondition")
		}
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("code = %v, want %v", connect.CodeOf(err), connect.CodeFailedPrecondition)
		}
		wantText := daemoncaps.DeviceVerificationRequiredText("daemon-no-host")
		if rpcerr.Message(err) != wantText {
			t.Fatalf("rpcerr.Message(err) = %q, want %q", rpcerr.Message(err), wantText)
		}
		if server.callCount(bossanovav1connect.OrchestratorServiceProxyGetChatTranscriptProcedure) != 0 {
			t.Fatal("server received ProxyGetChatTranscript despite signing refusal")
		}
	})

	t.Run("encoded signature over 64 KiB returns InvalidArgument and sends nothing", func(t *testing.T) {
		server := newServer()
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useSealedKeys(anyOrgSealingKeys{key: readySealingKey})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		client.sealed.cacheChatOrg(primaryChat, "org-1")
		_, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
			AgentSessionId: primaryChat,
			Message:        string(bytes.Repeat([]byte("a"), 50*1024)),
			Submit:         true,
		})
		if err == nil {
			t.Fatal("oversized SendChatMessage succeeded, want InvalidArgument")
		}
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("code = %v, want %v", connect.CodeOf(err), connect.CodeInvalidArgument)
		}
		var connectErr *connect.Error
		if !errors.As(err, &connectErr) {
			t.Fatalf("expected *connect.Error in chain, got %T", err)
		}
		if connectErr.Message() != viewerCommandTooLargeMessage {
			t.Fatalf("connectErr.Message() = %q, want %q", connectErr.Message(), viewerCommandTooLargeMessage)
		}
		if server.callCount(bossanovav1connect.OrchestratorServiceProxySendChatMessageProcedure) != 0 {
			t.Fatal("server received oversized ProxySendChatMessage")
		}
	})
}

func TestViewerCommandSignerPreservesNonRefusalErrors(t *testing.T) {
	primaryChat := "chat-preserve"
	newServer := func() *cloudrpcViewerCommandOrchestrator {
		return &cloudrpcViewerCommandOrchestrator{
			sessions: []*pb.Session{
				{Id: "sess-preserve", DaemonId: "daemon-1", AgentSessionId: &primaryChat},
			},
			repos: []*pb.AggregatedRepo{
				{
					OrganizationId: "org-1",
					Daemons: []*pb.DaemonRepoRef{
						{DaemonId: "daemon-1", RepoId: "repo-preserve", DaemonHostname: "studio.local"},
					},
				},
			},
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-1", Hostname: "studio.local", Online: true},
			},
		}
	}

	preservedCases := []struct {
		name string
		code connect.Code
		msg  string
	}{
		{
			name: "PermissionDenied from caller gate",
			code: connect.CodePermissionDenied,
			msg:  "signing a viewer command is the operator's call; bossd attributed this call to agent chat c-1 (role agent). Run it from your own terminal",
		},
		{
			name: "InvalidArgument from daemon",
			code: connect.CodeInvalidArgument,
			msg:  "command arm is required",
		},
		{
			name: "Internal from daemon",
			code: connect.CodeInternal,
			msg:  "create viewer command nonce: entropy failure",
		},
	}

	for _, tc := range preservedCases {
		t.Run(tc.name, func(t *testing.T) {
			server := newServer()
			client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
			client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{
				err: connect.NewError(tc.code, errors.New(tc.msg)),
			})

			_, err := client.GetNote(t.Context(), "repo-preserve", "note-1")
			if err == nil {
				t.Fatalf("GetNote succeeded, want %v", tc.code)
			}
			if connect.CodeOf(err) != tc.code {
				t.Fatalf("code = %v, want %v", connect.CodeOf(err), tc.code)
			}
			if rpcerr.Message(err) != tc.msg {
				t.Fatalf("rpcerr.Message(err) = %q, want %q", rpcerr.Message(err), tc.msg)
			}
			if server.callCount(bossanovav1connect.OrchestratorServiceProxyGetNoteProcedure) != 0 {
				t.Fatal("server received ProxyGetNote despite signing error")
			}
		})
	}

	t.Run("preserves expired parent context deadline instead of device verification error", func(t *testing.T) {
		server := newServer()
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useSealedKeys(anyOrgSealingKeys{key: readySealingKey})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		if _, err := client.GetChatTranscript(t.Context(), &pb.GetChatTranscriptRequest{
			SessionId:      "sess-preserve",
			AgentSessionId: primaryChat,
		}); err != nil {
			t.Fatalf("warm GetChatTranscript: %v", err)
		}

		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{
			err: connect.NewError(connect.CodeDeadlineExceeded, context.DeadlineExceeded),
		})
		expiredCtx, cancel := context.WithDeadline(t.Context(), time.Unix(0, 0))
		defer cancel()

		_, err := client.GetChatTranscript(expiredCtx, &pb.GetChatTranscriptRequest{
			SessionId:      "sess-preserve",
			AgentSessionId: primaryChat,
		})
		if err == nil {
			t.Fatal("GetChatTranscript with expired context succeeded, want DeadlineExceeded")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want errors.Is(_, context.DeadlineExceeded)", err)
		}
		if connect.CodeOf(err) == connect.CodeFailedPrecondition {
			t.Fatalf("expired parent deadline rewritten to FailedPrecondition: %v", err)
		}
		if server.callCount(bossanovav1connect.OrchestratorServiceProxyGetChatTranscriptProcedure) != 1 {
			t.Fatalf("server received ProxyGetChatTranscript on expired context (calls=%d, want 1)", server.callCount(bossanovav1connect.OrchestratorServiceProxyGetChatTranscriptProcedure))
		}
	})
}

func TestViewerCommandTargetCacheRefreshesLongLivedSession(t *testing.T) {
	t.Run("refreshes ownDaemons when a new owned daemon connects later", func(t *testing.T) {
		server := &cloudrpcViewerCommandOrchestrator{
			repos: []*pb.AggregatedRepo{
				{
					OrganizationId: "org-1",
					Daemons:        []*pb.DaemonRepoRef{{DaemonId: "daemon-own-1", RepoId: "repo-1", DaemonHostname: "macbook.local"}},
				},
			},
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-own-1", Hostname: "macbook.local", Online: true},
			},
		}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useSealedKeys(anyOrgSealingKeys{key: readySealingKey})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		if _, err := client.UpdateNote(t.Context(), "repo-1", &pb.UpdateNoteRequest{Id: "n-1", Body: proto.String("first")}); err != nil {
			t.Fatalf("UpdateNote(repo-1): %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure), "daemon-own-1")

		server.mu.Lock()
		server.daemons = append(server.daemons, &pb.DaemonInfo{DaemonId: "daemon-own-2", Hostname: "studio.local", Online: true})
		server.repos = append(server.repos, &pb.AggregatedRepo{
			OrganizationId: "org-1",
			Daemons:        []*pb.DaemonRepoRef{{DaemonId: "daemon-own-2", RepoId: "repo-2", DaemonHostname: "studio.local"}},
		})
		server.mu.Unlock()

		if _, err := client.UpdateNote(t.Context(), "repo-2", &pb.UpdateNoteRequest{Id: "n-2", Body: proto.String("second")}); err != nil {
			t.Fatalf("UpdateNote(repo-2): %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure), "daemon-own-2")
	})

	t.Run("clears stale repo holders on refresh and on ListRepos response", func(t *testing.T) {
		for _, viaListRepos := range []bool{false, true} {
			name := "via resolveRepoDaemon refresh"
			if viaListRepos {
				name = "via ListReposAggregated replacement"
			}
			t.Run(name, func(t *testing.T) {
				server := &cloudrpcViewerCommandOrchestrator{
					repos: []*pb.AggregatedRepo{
						{
							OrganizationId: "org-1",
							Daemons: []*pb.DaemonRepoRef{
								{DaemonId: "daemon-own-1", RepoId: "repo-shared", DaemonHostname: "macbook.local"},
								{DaemonId: "daemon-own-2", RepoId: "repo-shared", DaemonHostname: "studio.local"},
							},
						},
					},
					daemons: []*pb.DaemonInfo{
						{DaemonId: "daemon-own-1", Hostname: "macbook.local", Online: true},
						{DaemonId: "daemon-own-2", Hostname: "studio.local", Online: true},
					},
				}
				client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
				client.useSealedKeys(anyOrgSealingKeys{key: readySealingKey})
				client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

				createCron := func(name string) recordedViewerCall {
					t.Helper()
					if _, err := client.CreateCronJob(t.Context(), &pb.CreateCronJobRequest{
						RepoId: "repo-shared", Name: name, Prompt: "prompt", Schedule: "0 * * * *",
					}); err != nil {
						t.Fatalf("CreateCronJob(%s): %v", name, err)
					}
					return server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyCreateCronJobProcedure)
				}
				if got := createCron("multi-holder"); len(got.headers) != 0 || got.req.(*pb.ProxyCreateCronJobRequest).GetDaemonId() != "" {
					t.Fatalf("multi-holder cron create sent daemon_id %q and headers %v, want neither",
						got.req.(*pb.ProxyCreateCronJobRequest).GetDaemonId(), got.headers)
				}

				server.mu.Lock()
				server.repos = []*pb.AggregatedRepo{
					{
						OrganizationId: "org-1",
						Daemons: []*pb.DaemonRepoRef{
							{DaemonId: "daemon-own-1", RepoId: "repo-shared", DaemonHostname: "macbook.local"},
						},
					},
				}
				server.mu.Unlock()

				if viaListRepos {
					if _, err := client.ListReposAggregated(t.Context(), "org-1"); err != nil {
						t.Fatalf("ListReposAggregated: %v", err)
					}
				}

				assertSignedMatchesWire(t, createCron("single"), "daemon-own-1")
			})
		}
	})

	t.Run("does not pin holders from an organization-filtered repo list", func(t *testing.T) {
		server := &cloudrpcViewerCommandOrchestrator{
			repos: []*pb.AggregatedRepo{
				{
					OrganizationId: "org-1",
					Daemons:        []*pb.DaemonRepoRef{{DaemonId: "daemon-own-1", RepoId: "repo-x", DaemonHostname: "macbook.local"}},
				},
				{
					OrganizationId: "org-2",
					Daemons:        []*pb.DaemonRepoRef{{DaemonId: "daemon-own-2", RepoId: "repo-x", DaemonHostname: "studio.local"}},
				},
			},
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-own-1", Hostname: "macbook.local", Online: true},
				{DaemonId: "daemon-own-2", Hostname: "studio.local", Online: true},
			},
		}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useSealedKeys(anyOrgSealingKeys{key: readySealingKey})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		if _, err := client.ListReposAggregated(t.Context(), "org-1"); err != nil {
			t.Fatalf("ListReposAggregated(org-1): %v", err)
		}
		if _, err := client.UpdateNote(t.Context(), "repo-x", &pb.UpdateNoteRequest{Id: "n-1", Body: proto.String("held twice")}); err != nil {
			t.Fatalf("UpdateNote(repo-x): %v", err)
		}
		assertViewerStatementDaemons(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure), "daemon-own-1", "daemon-own-2")
	})

	t.Run("does not pin incomplete ownDaemons when ListDaemons reports failed org shards", func(t *testing.T) {
		server := &cloudrpcViewerCommandOrchestrator{
			repos: []*pb.AggregatedRepo{
				{
					OrganizationId: "org-1",
					Daemons:        []*pb.DaemonRepoRef{{DaemonId: "daemon-own-1", RepoId: "repo-1", DaemonHostname: "macbook.local"}},
				},
				{
					OrganizationId: "org-2",
					Daemons:        []*pb.DaemonRepoRef{{DaemonId: "daemon-own-2", RepoId: "repo-2", DaemonHostname: "studio.local"}},
				},
			},
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-own-1", Hostname: "macbook.local", Online: true},
			},
			failedDaemonOrgs: []*pb.OrganizationDaemonReadFailure{
				{OrganizationId: "org-2", Reason: "shard unavailable"},
			},
		}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useSealedKeys(anyOrgSealingKeys{key: readySealingKey})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		if _, err := client.UpdateNote(t.Context(), "repo-1", &pb.UpdateNoteRequest{Id: "n-1", Body: proto.String("org1")}); err != nil {
			t.Fatalf("UpdateNote(repo-1): %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure), "daemon-own-1")

		server.mu.Lock()
		server.daemons = []*pb.DaemonInfo{
			{DaemonId: "daemon-own-1", Hostname: "macbook.local", Online: true},
			{DaemonId: "daemon-own-2", Hostname: "studio.local", Online: true},
		}
		server.failedDaemonOrgs = nil
		server.mu.Unlock()

		if _, err := client.UpdateNote(t.Context(), "repo-2", &pb.UpdateNoteRequest{Id: "n-2", Body: proto.String("org2")}); err != nil {
			t.Fatalf("UpdateNote(repo-2): %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure), "daemon-own-2")
	})

	t.Run("expires repoDaemons and ownDaemons after TTL and merges ListDaemons responses", func(t *testing.T) {
		now := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
		server := &cloudrpcViewerCommandOrchestrator{
			repos: []*pb.AggregatedRepo{
				{
					OrganizationId: "org-1",
					Daemons:        []*pb.DaemonRepoRef{{DaemonId: "daemon-own-1", RepoId: "repo-1", DaemonHostname: "macbook.local"}},
				},
				{
					OrganizationId: "org-2",
					Daemons:        []*pb.DaemonRepoRef{{DaemonId: "daemon-own-2", RepoId: "repo-2", DaemonHostname: "studio.local"}},
				},
			},
			daemons: []*pb.DaemonInfo{
				{DaemonId: "daemon-own-1", Hostname: "macbook.local", Online: true},
			},
		}
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.sealed.now = func() time.Time { return now }
		client.useSealedKeys(anyOrgSealingKeys{key: readySealingKey})
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{})

		if _, err := client.UpdateNote(t.Context(), "repo-1", &pb.UpdateNoteRequest{Id: "n-1", Body: proto.String("initial")}); err != nil {
			t.Fatalf("UpdateNote(initial): %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure), "daemon-own-1")

		// An org-filtered ListDaemons response merges daemon-own-2 without dropping daemon-own-1.
		server.mu.Lock()
		server.daemons = []*pb.DaemonInfo{
			{DaemonId: "daemon-own-2", Hostname: "studio.local", Online: true},
		}
		server.mu.Unlock()
		if _, err := client.ListDaemons(t.Context(), "org-2"); err != nil {
			t.Fatalf("ListDaemons(org-2): %v", err)
		}
		if _, err := client.UpdateNote(t.Context(), "repo-1", &pb.UpdateNoteRequest{Id: "n-1", Body: proto.String("still-own-1")}); err != nil {
			t.Fatalf("UpdateNote(repo-1 after org-2 list): %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure), "daemon-own-1")
		if _, err := client.UpdateNote(t.Context(), "repo-2", &pb.UpdateNoteRequest{Id: "n-2", Body: proto.String("merged-own-2")}); err != nil {
			t.Fatalf("UpdateNote(repo-2 after org-2 list): %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure), "daemon-own-2")

		// Move repo-1 to daemon-own-2 and advance past TTL: cache expires and re-fetches.
		server.mu.Lock()
		server.repos = []*pb.AggregatedRepo{
			{
				OrganizationId: "org-1",
				Daemons:        []*pb.DaemonRepoRef{{DaemonId: "daemon-own-2", RepoId: "repo-1", DaemonHostname: "studio.local"}},
			},
		}
		server.daemons = []*pb.DaemonInfo{
			{DaemonId: "daemon-own-1", Hostname: "macbook.local", Online: true},
			{DaemonId: "daemon-own-2", Hostname: "studio.local", Online: true},
		}
		server.mu.Unlock()
		now = now.Add(viewerTargetCacheTTL + time.Second)

		if _, err := client.UpdateNote(t.Context(), "repo-1", &pb.UpdateNoteRequest{Id: "n-1", Body: proto.String("moved")}); err != nil {
			t.Fatalf("UpdateNote(after TTL): %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyUpdateNoteProcedure), "daemon-own-2")
	})
}

func TestNewLocalRemoteInstallsViewerCommandSigner(t *testing.T) {
	client := NewLocalRemote("http://127.0.0.1:1", "token")
	if client.viewerSigner == nil || client.viewerSigner.signer.Load() == nil {
		t.Fatal("NewLocalRemote installed no viewer command signer")
	}
}

func TestViewerCommandSignerBindsToCloudOrigin(t *testing.T) {
	primaryChat := "chat-origin"
	newServer := func() *cloudrpcViewerCommandOrchestrator {
		return &cloudrpcViewerCommandOrchestrator{
			sessions: []*pb.Session{{Id: "sess-origin", OrganizationId: "org-1", DaemonId: "daemon-1", AgentSessionId: &primaryChat}},
		}
	}

	t.Run("asks the daemon to sign for the client's own cloud origin", func(t *testing.T) {
		server := newServer()
		serverURL := newViewerCommandTestServer(t, server)
		client := NewRemote(serverURL, "token", nil)
		signer := &cloudrpcFakeViewerSigner{}
		client.useViewerCommandSigner(signer)

		if _, err := client.GetChatTranscript(t.Context(), &pb.GetChatTranscriptRequest{SessionId: "sess-origin", AgentSessionId: primaryChat}); err != nil {
			t.Fatalf("GetChatTranscript: %v", err)
		}
		assertSignedMatchesWire(t, server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyGetChatTranscriptProcedure), "daemon-1")
		signer.mu.Lock()
		origins := append([]string(nil), signer.origins...)
		signer.mu.Unlock()
		want, err := devicesig.CanonicalOrigin(serverURL)
		if err != nil {
			t.Fatalf("CanonicalOrigin(%q): %v", serverURL, err)
		}
		if len(origins) != 1 || origins[0] != want {
			t.Fatalf("signing request origins = %q, want [%q]", origins, want)
		}
	})

	t.Run("sends unsigned when the daemon belongs to another cloud", func(t *testing.T) {
		server := newServer()
		client := NewRemote(newViewerCommandTestServer(t, server), "token", nil)
		client.useViewerCommandSigner(&cloudrpcFakeViewerSigner{err: viewerOriginMismatchError(t)})

		if _, err := client.GetChatTranscript(t.Context(), &pb.GetChatTranscriptRequest{SessionId: "sess-origin", AgentSessionId: primaryChat}); err != nil {
			t.Fatalf("GetChatTranscript: %v", err)
		}
		if got := server.lastCall(t, bossanovav1connect.OrchestratorServiceProxyGetChatTranscriptProcedure).headers; len(got) != 0 {
			t.Fatalf("foreign-cloud request sent viewer headers %v, want none", got)
		}
	})
}
