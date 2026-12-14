package sealtest_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/api/sealtest"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c" //nolint:staticcheck // SA1019: matches bosso h2c server wiring for Connect bidi streams.
	"google.golang.org/protobuf/proto"
)

type sealtestOrchestratorServer struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler

	mu            sync.Mutex
	wraps         []*pb.ContentKeyWrap
	rotationDue   map[string]bool
	events        chan *pb.DaemonEvent
	outboundCmds  chan *pb.OrchestratorCommand
	streamStarted chan struct{}
	startOnce     sync.Once
}

func newSealtestOrchestratorServer() *sealtestOrchestratorServer {
	return &sealtestOrchestratorServer{
		rotationDue:   make(map[string]bool),
		events:        make(chan *pb.DaemonEvent, 64),
		outboundCmds:  make(chan *pb.OrchestratorCommand, 16),
		streamStarted: make(chan struct{}),
	}
}

func (s *sealtestOrchestratorServer) setRotationDue(orgID string, due bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rotationDue[orgID] = due
}

func (s *sealtestOrchestratorServer) PublishContentKeyWraps(_ context.Context, req *connect.Request[pb.PublishContentKeyWrapsRequest]) (*connect.Response[pb.PublishContentKeyWrapsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range req.Msg.GetWraps() {
		for _, existing := range s.wraps {
			if proto.Equal(existing.GetKeyRef(), w.GetKeyRef()) && existing.GetRecipientDeviceId() == w.GetRecipientDeviceId() {
				return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("wrap already exists"))
			}
		}
	}
	for _, w := range req.Msg.GetWraps() {
		s.wraps = append(s.wraps, proto.CloneOf(w))
		if w.GetKeyRef().GetScopeKind() == pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION {
			s.rotationDue[w.GetKeyRef().GetScopeId()] = false
		}
	}
	return connect.NewResponse(&pb.PublishContentKeyWrapsResponse{}), nil
}

func (s *sealtestOrchestratorServer) ListContentKeyWraps(_ context.Context, req *connect.Request[pb.ListContentKeyWrapsRequest]) (*connect.Response[pb.ListContentKeyWrapsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*pb.ContentKeyWrap
	for _, w := range s.wraps {
		if w.GetKeyRef().GetScopeKind() == req.Msg.GetScopeKind() &&
			w.GetKeyRef().GetScopeId() == req.Msg.GetScopeId() &&
			w.GetRecipientDeviceId() == req.Msg.GetRecipientDeviceId() {
			out = append(out, proto.CloneOf(w))
		}
	}
	return connect.NewResponse(&pb.ListContentKeyWrapsResponse{Wraps: out}), nil
}

func (s *sealtestOrchestratorServer) GetContentKeyRotationState(_ context.Context, req *connect.Request[pb.GetContentKeyRotationStateRequest]) (*connect.Response[pb.GetContentKeyRotationStateResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var latest uint32
	for _, w := range s.wraps {
		if w.GetKeyRef().GetScopeKind() == pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION &&
			w.GetKeyRef().GetScopeId() == req.Msg.GetOrganizationId() &&
			w.GetKeyRef().GetKeyVersion() > latest {
			latest = w.GetKeyRef().GetKeyVersion()
		}
	}
	return connect.NewResponse(&pb.GetContentKeyRotationStateResponse{
		LatestKeyVersion: latest,
		IsRotationDue:    s.rotationDue[req.Msg.GetOrganizationId()],
	}), nil
}

func (s *sealtestOrchestratorServer) DaemonStream(ctx context.Context, stream *connect.BidiStream[pb.DaemonEvent, pb.OrchestratorCommand]) error {
	s.startOnce.Do(func() { close(s.streamStarted) })
	sendCtx, cancelSend := context.WithCancel(ctx)
	sendDone := make(chan struct{})
	go func() {
		defer close(sendDone)
		for {
			select {
			case <-sendCtx.Done():
				return
			case cmd := <-s.outboundCmds:
				if err := stream.Send(cmd); err != nil {
					return
				}
			}
		}
	}()
	defer func() {
		cancelSend()
		<-sendDone
	}()
	for {
		ev, err := stream.Receive()
		if err != nil {
			return nil
		}
		select {
		case s.events <- proto.CloneOf(ev):
		case <-ctx.Done():
			return nil
		}
	}
}

func startSealtestServer(t *testing.T) (*sealtestOrchestratorServer, bossanovav1connect.OrchestratorServiceClient) {
	t.Helper()
	srv := newSealtestOrchestratorServer()
	mux := http.NewServeMux()
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(srv)
	mux.Handle(path, handler)
	h2s := &http2.Server{}
	httpSrv := httptest.NewUnstartedServer(h2c.NewHandler(mux, h2s)) //nolint:staticcheck // SA1019: h2c required for plaintext HTTP/2 bidi streams.
	httpSrv.EnableHTTP2 = true
	httpSrv.Start()
	httpClient := sealtest.NewH2CHTTPClient()
	t.Cleanup(func() {
		httpClient.CloseIdleConnections()
		httpSrv.Close()
	})
	client := bossanovav1connect.NewOrchestratorServiceClient(httpClient, httpSrv.URL)
	return srv, client
}

func TestNewDevice(t *testing.T) {
	dev, err := sealtest.NewDevice("dev-1", "acct-1", true)
	if err != nil {
		t.Fatalf("NewDevice: %v", err)
	}
	if dev.ID != "dev-1" || dev.Account != "acct-1" || !dev.CanWrap {
		t.Fatalf("unexpected device fields: %+v", dev)
	}
	if len(dev.SigningKey) != ed25519.PrivateKeySize {
		t.Fatalf("signing key length = %d, want %d", len(dev.SigningKey), ed25519.PrivateKeySize)
	}
	if len(dev.SigningPublicKey()) != ed25519.PublicKeySize {
		t.Fatalf("signing pub length = %d, want %d", len(dev.SigningPublicKey()), ed25519.PublicKeySize)
	}
	if dev.SealingKey == nil || len(dev.SealingPublicKey()) != 32 {
		t.Fatalf("sealing key invalid: len=%d", len(dev.SealingPublicKey()))
	}
	member := dev.RosterMember(true)
	if member.DeviceID != "dev-1" || !member.CanWrap || len(member.SealingKey) != 32 {
		t.Fatalf("unexpected roster member: %+v", member)
	}
}

func TestKeyManagerSyncAndRotation(t *testing.T) {
	ctx := t.Context()
	srv, client := startSealtestServer(t)

	adminDev, err := sealtest.NewDevice("dev-admin", "user-1", true)
	if err != nil {
		t.Fatalf("admin device: %v", err)
	}
	memberDev, err := sealtest.NewDevice("dev-member", "user-2", false)
	if err != nil {
		t.Fatalf("member device: %v", err)
	}

	const orgID = "org-team-1"
	adminRoster := sealtest.NewInMemoryRoster(sealtest.InMemoryRosterConfig{
		Identity:               adminDev,
		UserID:                 "user-1",
		PersonalOrganizationID: "org-personal-1",
		Repositories:           map[string]string{"https://github.com/acme/app": orgID},
		Scopes: []sealtest.ScopeRoster{
			{
				ScopeKind:      pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER,
				ScopeID:        "user-1",
				Devices:        []sealtest.RosterMember{adminDev.RosterMember(true)},
				CanMint:        true,
				VerifiedRoster: true,
			},
			{
				ScopeKind:      pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
				ScopeID:        orgID,
				Devices:        []sealtest.RosterMember{adminDev.RosterMember(true), memberDev.RosterMember(false)},
				CanMint:        true,
				VerifiedRoster: true,
			},
		},
	})
	memberRoster := sealtest.NewInMemoryRoster(sealtest.InMemoryRosterConfig{
		Identity:               memberDev,
		UserID:                 "user-2",
		PersonalOrganizationID: "org-personal-2",
		Scopes: []sealtest.ScopeRoster{
			{
				ScopeKind:      pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
				ScopeID:        orgID,
				Devices:        []sealtest.RosterMember{adminDev.RosterMember(true), memberDev.RosterMember(false)},
				CanMint:        false,
				VerifiedRoster: true,
			},
		},
	})

	adminKM := sealtest.NewKeyManager(sealtest.KeyManagerConfig{
		Client:    client,
		AuthToken: "jwt-admin",
		Roster:    adminRoster,
	})
	memberKM := sealtest.NewKeyManager(sealtest.KeyManagerConfig{
		Client:    client,
		AuthToken: "jwt-member",
		Roster:    memberRoster,
	})

	if err := adminKM.Sync(ctx); err != nil {
		t.Fatalf("admin Sync v1: %v", err)
	}
	if err := memberKM.Sync(ctx); err != nil {
		t.Fatalf("member Sync v1: %v", err)
	}

	_, refV1, ok := adminKM.SealingKey(pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, orgID)
	if !ok || refV1.GetKeyVersion() != 1 {
		t.Fatalf("org sealing key v1 = (%v, %v), want v1", refV1, ok)
	}

	sessA := &pb.Session{Id: "s-a", OrganizationId: orgID, RepoId: "repo-1", OwnerUserId: "user-1", Title: "secret-A", Plan: "plan-A"}
	sealedA, err := adminKM.SealSession(sessA, pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, orgID)
	if err != nil {
		t.Fatalf("SealSession A: %v", err)
	}
	if sealedA.GetTitle() != "" || sealedA.GetSealedBody() == nil {
		t.Fatalf("sealedA not properly sealed: %+v", sealedA)
	}

	openedA1, err := adminKM.OpenSession(sealedA)
	if err != nil || openedA1.GetTitle() != "secret-A" || openedA1.GetPlan() != "plan-A" {
		t.Fatalf("admin OpenSession A = (%+v, %v)", openedA1, err)
	}
	openedA2, err := memberKM.OpenSession(sealedA)
	if err != nil || openedA2.GetTitle() != "secret-A" {
		t.Fatalf("member OpenSession A = (%+v, %v)", openedA2, err)
	}

	srv.setRotationDue(orgID, true)
	adminRoster.UpdateScopeDevices(
		pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
		orgID,
		[]sealtest.RosterMember{adminDev.RosterMember(true)},
		[]string{memberDev.ID},
	)
	adminKM.Invalidate()
	if err := adminKM.Sync(ctx); err != nil {
		t.Fatalf("admin Sync v2: %v", err)
	}
	_, refV2, ok := adminKM.SealingKey(pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, orgID)
	if !ok || refV2.GetKeyVersion() != 2 {
		t.Fatalf("org sealing key v2 = (%v, %v), want v2", refV2, ok)
	}

	sessB := &pb.Session{Id: "s-b", OrganizationId: orgID, RepoId: "repo-1", OwnerUserId: "user-1", Title: "secret-B"}
	sealedB, err := adminKM.SealSession(sessB, pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, orgID)
	if err != nil {
		t.Fatalf("SealSession B: %v", err)
	}
	openedB1, err := adminKM.OpenSession(sealedB)
	if err != nil || openedB1.GetTitle() != "secret-B" {
		t.Fatalf("admin OpenSession B = (%+v, %v)", openedB1, err)
	}
	if _, err := memberKM.OpenSession(sealedB); err == nil {
		t.Fatal("removed member unexpectedly opened v2 session")
	}

	cloneB := proto.CloneOf(sealedB)
	if err := adminKM.OpenEnvelope(cloneB, []string{"id", "organization_id", "repo_id", "owner_user_id", "created_at"}); err != nil {
		t.Fatalf("OpenEnvelope: %v", err)
	}
	if cloneB.GetTitle() != "secret-B" {
		t.Fatalf("OpenEnvelope title = %q, want secret-B", cloneB.GetTitle())
	}

	view := &pb.SavedView{Id: "v-1", Name: "my-secret-view"}
	sealedView, err := adminKM.SealSavedView(view, "user-1")
	if err != nil || sealedView.GetName() != "" || sealedView.GetSealedBody() == nil {
		t.Fatalf("SealSavedView = (%+v, %v)", sealedView, err)
	}
	openedView, err := adminKM.OpenSavedView(sealedView)
	if err != nil || openedView.GetName() != "my-secret-view" {
		t.Fatalf("OpenSavedView = (%+v, %v)", openedView, err)
	}
}

func TestDaemonStreamSealedAndUnsealed(t *testing.T) {
	ctx := t.Context()
	const (
		marker    = "SEALTEST-MARKER-9981"
		orgID     = "org-stream-1"
		userID    = "user-stream-1"
		repoID    = "repo-stream-1"
		repoURL   = "https://github.com/acme/stream-app"
		sessionID = "sess-stream-1"
		chatID    = "chat-stream-1"
	)

	t.Run("sealed", func(t *testing.T) {
		srv, client := startSealtestServer(t)
		dev, err := sealtest.NewDevice("dev-stream", userID, true)
		if err != nil {
			t.Fatalf("NewDevice: %v", err)
		}
		roster := sealtest.NewInMemoryRoster(sealtest.InMemoryRosterConfig{
			Identity:               dev,
			UserID:                 userID,
			PersonalOrganizationID: "org-personal-stream",
			Repositories:           map[string]string{repoURL: orgID},
			Scopes: []sealtest.ScopeRoster{
				{
					ScopeKind:      pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER,
					ScopeID:        userID,
					Devices:        []sealtest.RosterMember{dev.RosterMember(true)},
					CanMint:        true,
					VerifiedRoster: true,
				},
				{
					ScopeKind:      pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION,
					ScopeID:        orgID,
					Devices:        []sealtest.RosterMember{dev.RosterMember(true)},
					CanMint:        true,
					VerifiedRoster: true,
				},
			},
		})
		km := sealtest.NewKeyManager(sealtest.KeyManagerConfig{
			Client:    client,
			AuthToken: "jwt-user",
			Roster:    roster,
		})
		if err := km.Sync(ctx); err != nil {
			t.Fatalf("KeyManager.Sync: %v", err)
		}

		daemon, err := sealtest.NewDaemon(sealtest.DaemonConfig{
			Client:         client,
			AuthToken:      "jwt-user",
			SessionToken:   "daemon-tok-1",
			DaemonID:       "daemon-stream-1",
			Hostname:       "host-1",
			RepoID:         repoID,
			RepoOriginURL:  repoURL,
			OrganizationID: orgID,
			OwnerUserID:    userID,
			KeyManager:     km,
			Sessions: []*pb.Session{{
				Id:             sessionID,
				RepoId:         repoID,
				OrganizationId: orgID,
				OwnerUserId:    userID,
				Title:          "title-" + marker,
				Plan:           "plan-" + marker,
			}},
			Chats: []*pb.AgentChatMetadata{{
				Id:                 chatID,
				SessionId:          sessionID,
				AgentSessionId:     chatID,
				Title:              "chat-" + marker,
				LastMessagePreview: "preview-" + marker,
			}},
			AgentAccounts: []*pb.AgentAccount{{
				Id:       "acc-1",
				Provider: "claude",
				Label:    "label-" + marker,
			}},
			OnGetChatTranscript: func(_ context.Context, _, _ string, _ int32, _ bool) (*pb.GetChatTranscriptResponse, error) {
				return &pb.GetChatTranscriptResponse{
					Exists:   true,
					Messages: []*pb.ChatMessage{{Role: "assistant", Text: "transcript-" + marker}},
				}, nil
			},
			OnSendChatMessage: func(_ context.Context, _, _ string, _, _ bool) (*pb.SendChatMessageResponse, error) {
				return nil, errors.New("send-err-" + marker)
			},
		})
		if err != nil {
			t.Fatalf("NewDaemon: %v", err)
		}
		daemon.Start(ctx)
		defer daemon.Close()

		if err := daemon.WaitReady(ctx); err != nil {
			t.Fatalf("WaitReady: %v", err)
		}

		snapEv := recvEvent(t, ctx, srv.events)
		snap := snapEv.GetSnapshot()
		if snap == nil || len(snap.GetSessions()) != 1 || len(snap.GetChats()) != 1 || len(snap.GetAgentAccounts()) != 1 {
			t.Fatalf("unexpected initial snapshot: %+v", snapEv)
		}
		if strings.Contains(snap.String(), marker) {
			t.Fatalf("marker leaked in sealed snapshot: %s", snap.String())
		}
		openedSess, err := km.OpenSession(snap.GetSessions()[0])
		if err != nil || openedSess.GetTitle() != "title-"+marker || openedSess.GetPlan() != "plan-"+marker {
			t.Fatalf("OpenSession snapshot = (%+v, %v)", openedSess, err)
		}
		openedChat, err := km.OpenChat(snap.GetChats()[0])
		if err != nil || openedChat.GetTitle() != "chat-"+marker || openedChat.GetLastMessagePreview() != "preview-"+marker {
			t.Fatalf("OpenChat snapshot = (%+v, %v)", openedChat, err)
		}
		openedAcc, err := km.OpenAgentAccount(snap.GetAgentAccounts()[0])
		if err != nil || openedAcc.GetLabel() != "label-"+marker {
			t.Fatalf("OpenAgentAccount snapshot = (%+v, %v)", openedAcc, err)
		}

		daemon.PublishChatStatus(&pb.ChatStatusDelta{
			SessionId:      sessionID,
			AgentSessionId: chatID,
			WaitingReason:  "wait-" + marker,
		})
		if err := daemon.PublishBroadcast(&pb.BroadcastEgress{
			BroadcastId:  "bcast-1",
			OriginChatId: chatID,
			Message:      "bcast-" + marker,
			Selector:     &pb.BroadcastSelector{Clauses: []*pb.BroadcastSelectorClause{{RepoIds: []string{repoID}}}},
		}); err != nil {
			t.Fatalf("PublishBroadcast: %v", err)
		}
		daemon.PublishAgentAccounts([]*pb.AgentAccount{{
			Id:       "acc-2",
			Provider: "claude",
			Label:    "delta-label-" + marker,
		}})

		var gotStatus *pb.ChatStatusDelta
		var gotBroadcast *pb.BroadcastEgress
		var gotAccounts *pb.AgentAccountInventory
		for gotStatus == nil || gotBroadcast == nil || gotAccounts == nil {
			ev := recvEvent(t, ctx, srv.events)
			if strings.Contains(ev.String(), marker) {
				t.Fatalf("marker leaked in sealed event: %s", ev.String())
			}
			switch {
			case ev.GetStatus() != nil:
				gotStatus = ev.GetStatus()
			case ev.GetEgressBroadcast() != nil:
				gotBroadcast = ev.GetEgressBroadcast()
			case ev.GetAgentAccountInventory() != nil:
				gotAccounts = ev.GetAgentAccountInventory()
			}
		}
		openedStatus, err := km.OpenChatStatus(gotStatus)
		if err != nil || openedStatus.GetWaitingReason() != "wait-"+marker {
			t.Fatalf("OpenChatStatus = (%+v, %v)", openedStatus, err)
		}
		openedBcast, err := km.OpenBroadcast(gotBroadcast)
		if err != nil || openedBcast.GetMessage() != "bcast-"+marker {
			t.Fatalf("OpenBroadcast = (%+v, %v)", openedBcast, err)
		}
		openedAcc2, err := km.OpenAgentAccount(gotAccounts.GetAccounts()[0])
		if err != nil || openedAcc2.GetLabel() != "delta-label-"+marker {
			t.Fatalf("OpenAgentAccount delta = (%+v, %v)", openedAcc2, err)
		}

		sealedReq, err := km.SealSendChatMessageRequest(&pb.ProxySendChatMessageRequest{
			AgentSessionId: chatID,
			Message:        "prompt-" + marker,
		}, pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, orgID)
		if err != nil {
			t.Fatalf("SealSendChatMessageRequest: %v", err)
		}
		sendCmd, err := daemon.SignCommand(&pb.OrchestratorCommand{
			CommandId: "cmd-send-err",
			Cmd: &pb.OrchestratorCommand_SendChatMessage{
				SendChatMessage: &pb.SendChatMessageCommand{
					AgentSessionId: chatID,
					SealedBody:     sealedReq.GetSealedBody(),
				},
			},
		})
		if err != nil {
			t.Fatalf("SignCommand(send): %v", err)
		}
		srv.outboundCmds <- sendCmd
		var errResult *pb.CommandResult
		for errResult == nil {
			ev := recvEvent(t, ctx, srv.events)
			if res := ev.GetResult(); res != nil && res.GetCommandId() == "cmd-send-err" {
				errResult = res
			}
		}
		if errResult.GetError() != "" || errResult.GetSealedError() == nil {
			t.Fatalf("expected sealed command error, got error=%q sealed=%v", errResult.GetError(), errResult.GetSealedError())
		}
		openedErr, err := km.OpenCommandError(errResult.GetSealedError())
		if err != nil || !strings.Contains(openedErr.GetError(), marker) {
			t.Fatalf("OpenCommandError = (%+v, %v)", openedErr, err)
		}

		transcriptCmd, err := daemon.SignCommand(&pb.OrchestratorCommand{
			CommandId: "cmd-transcript",
			Cmd: &pb.OrchestratorCommand_GetChatTranscript{
				GetChatTranscript: &pb.GetChatTranscriptCommand{
					SessionId:      sessionID,
					AgentSessionId: chatID,
				},
			},
		})
		if err != nil {
			t.Fatalf("SignCommand(transcript): %v", err)
		}
		srv.outboundCmds <- transcriptCmd
		var transcriptResult *pb.CommandResult
		for transcriptResult == nil {
			ev := recvEvent(t, ctx, srv.events)
			if res := ev.GetResult(); res != nil && res.GetCommandId() == "cmd-transcript" {
				transcriptResult = res
			}
		}
		tr := transcriptResult.GetGetChatTranscript()
		if !transcriptResult.GetOk() || !tr.GetExists() || len(tr.GetMessages()) != 0 || tr.GetFinalAssistantText() != "" || tr.GetReason() != "" || tr.GetSealedBody() == nil {
			t.Fatalf("expected sealed transcript result, got %+v", transcriptResult)
		}
		if strings.Contains(tr.String(), marker) {
			t.Fatalf("marker leaked in sealed transcript: %s", tr.String())
		}
		if err := km.OpenEnvelope(tr, nil); err != nil {
			t.Fatalf("OpenEnvelope(transcript): %v", err)
		}
		if len(tr.GetMessages()) != 1 {
			t.Fatalf("opened transcript messages = %+v, want 1", tr.GetMessages())
		}
		if gotText := tr.GetMessages()[0].GetText(); gotText != "transcript-"+marker {
			t.Fatalf("transcript text = %q, want %q", gotText, "transcript-"+marker)
		}
	})

	t.Run("unsealed control", func(t *testing.T) {
		srv, client := startSealtestServer(t)
		daemon, err := sealtest.NewDaemon(sealtest.DaemonConfig{
			Client:         client,
			AuthToken:      "jwt-user",
			SessionToken:   "daemon-tok-plain",
			DaemonID:       "daemon-plain-1",
			Hostname:       "host-plain",
			RepoID:         repoID,
			RepoOriginURL:  repoURL,
			OrganizationID: orgID,
			OwnerUserID:    userID,
			KeyManager:     nil,
			Sessions: []*pb.Session{{
				Id:             sessionID,
				RepoId:         repoID,
				OrganizationId: orgID,
				OwnerUserId:    userID,
				Title:          "title-" + marker,
				Plan:           "plan-" + marker,
			}},
			Chats: []*pb.AgentChatMetadata{{
				Id:             chatID,
				SessionId:      sessionID,
				AgentSessionId: chatID,
			}},
			OnGetChatTranscript: func(_ context.Context, _, _ string, _ int32, _ bool) (*pb.GetChatTranscriptResponse, error) {
				return &pb.GetChatTranscriptResponse{
					Exists:   true,
					Messages: []*pb.ChatMessage{{Role: "assistant", Text: "transcript-" + marker}},
				}, nil
			},
		})
		if err != nil {
			t.Fatalf("NewDaemon unsealed: %v", err)
		}
		daemon.Start(ctx)
		defer daemon.Close()

		if err := daemon.WaitReady(ctx); err != nil {
			t.Fatalf("WaitReady unsealed: %v", err)
		}
		snapEv := recvEvent(t, ctx, srv.events)
		snap := snapEv.GetSnapshot()
		if snap == nil || len(snap.GetSessions()) != 1 {
			t.Fatalf("unexpected unsealed snapshot: %+v", snapEv)
		}
		if snap.GetSessions()[0].GetTitle() != "title-"+marker || snap.GetSessions()[0].GetPlan() != "plan-"+marker {
			t.Fatalf("unsealed session lost plaintext: %+v", snap.GetSessions()[0])
		}
		if snap.GetSessions()[0].GetSealedBody() != nil {
			t.Fatal("unsealed session unexpectedly carried sealed_body")
		}

		srv.outboundCmds <- &pb.OrchestratorCommand{
			CommandId: "cmd-transcript-plain",
			Cmd: &pb.OrchestratorCommand_GetChatTranscript{
				GetChatTranscript: &pb.GetChatTranscriptCommand{
					SessionId:      sessionID,
					AgentSessionId: chatID,
				},
			},
		}
		var transcriptResult *pb.CommandResult
		for transcriptResult == nil {
			ev := recvEvent(t, ctx, srv.events)
			if res := ev.GetResult(); res != nil && res.GetCommandId() == "cmd-transcript-plain" {
				transcriptResult = res
			}
		}
		tr := transcriptResult.GetGetChatTranscript()
		if !transcriptResult.GetOk() || !tr.GetExists() || tr.GetSealedBody() != nil || len(tr.GetMessages()) != 1 {
			t.Fatalf("unexpected unsealed transcript result: %+v", transcriptResult)
		}
		if gotText := tr.GetMessages()[0].GetText(); gotText != "transcript-"+marker {
			t.Fatalf("unsealed transcript text = %q, want %q", gotText, "transcript-"+marker)
		}
	})
}

func recvEvent(t *testing.T, ctx context.Context, ch <-chan *pb.DaemonEvent) *pb.DaemonEvent {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-ctx.Done():
		t.Fatalf("timed out waiting for daemon event: %v", ctx.Err())
		return nil
	}
}
