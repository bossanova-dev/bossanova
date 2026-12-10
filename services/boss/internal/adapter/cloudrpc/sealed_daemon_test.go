package cloudrpc

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/domain/rpc"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossalib/notetag"
)

// keyHoldingDaemon stands in for the local bossd: it opens and seals with the
// key it holds, or refuses every call with refuse.
type keyHoldingDaemon struct {
	key        []byte
	v1Key      []byte
	ref        contentkey.KeyRef
	legacyOrgs map[string]bool
	refuse     connect.Code
	mu         sync.Mutex
	calls      int
}

func (d *keyHoldingDaemon) OpenSealedBody(_ context.Context, req *pb.OpenSealedBodyRequest) (*pb.OpenSealedBodyResponse, error) {
	d.mu.Lock()
	d.calls++
	d.mu.Unlock()
	if d.refuse != 0 {
		return nil, connect.NewError(d.refuse, errors.New("refused"))
	}
	ref := req.GetBody().GetKeyRef()
	sealed := contentkey.Sealed{Ref: contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()), ScopeID: ref.GetScopeId(), Version: ref.GetKeyVersion()}, Salt: req.GetBody().GetSalt(), Ciphertext: req.GetBody().GetCiphertext()}
	plaintext, err := contentkey.Open(d.key, sealed, req.GetHeaderAad())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return &pb.OpenSealedBodyResponse{Plaintext: plaintext}, nil
}

func (d *keyHoldingDaemon) SealBody(_ context.Context, req *pb.SealBodyRequest) (*pb.SealBodyResponse, error) {
	d.mu.Lock()
	d.calls++
	d.mu.Unlock()
	if d.refuse != 0 {
		return nil, connect.NewError(d.refuse, errors.New("refused"))
	}
	if d.legacyOrgs[req.GetOrganizationId()] {
		return &pb.SealBodyResponse{IsLegacy: true}, nil
	}
	ref := d.ref
	if ref.Version == 0 {
		ref = contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: req.GetOrganizationId(), Version: 1}
	}
	var (
		sealed contentkey.Sealed
		err    error
	)
	if idempKey := strings.TrimSpace(req.GetIdempotencyKey()); idempKey != "" {
		sealed, err = contentkey.SealDeterministic(d.key, ref, req.GetHeaderAad(), req.GetPlaintext(), idempKey)
	} else {
		sealed, err = contentkey.Seal(d.key, ref, req.GetHeaderAad(), req.GetPlaintext())
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return &pb.SealBodyResponse{
		Body: &pb.SealedBody{
			KeyRef:     &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope(ref.ScopeKind), ScopeId: ref.ScopeID, KeyVersion: ref.Version},
			Salt:       sealed.Salt,
			Ciphertext: sealed.Ciphertext,
		},
	}, nil
}

func (d *keyHoldingDaemon) HashOrganizationNoteTags(_ context.Context, req *pb.HashOrganizationNoteTagsRequest) (*pb.HashOrganizationNoteTagsResponse, error) {
	d.mu.Lock()
	d.calls++
	d.mu.Unlock()
	if d.refuse != 0 {
		return nil, connect.NewError(d.refuse, errors.New("refused"))
	}
	if d.legacyOrgs[req.GetOrganizationId()] {
		return &pb.HashOrganizationNoteTagsResponse{IsLegacy: true}, nil
	}
	v1Key := d.v1Key
	if len(v1Key) == 0 {
		v1Key = d.key
	}
	var (
		hashes []string
		err    error
	)
	if req.GetIsFilter() {
		hashes, err = notetag.HashFilter(v1Key, req.GetTags())
	} else {
		hashes, err = notetag.HashAll(v1Key, req.GetTags())
	}
	if err != nil {
		if errors.Is(err, notetag.ErrInvalidTag) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return &pb.HashOrganizationNoteTagsResponse{TagHashes: hashes}, nil
}

func (d *keyHoldingDaemon) callCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls
}

func remoteWithDaemon(url string, daemon *keyHoldingDaemon) (*RemoteClient, *daemonSealedOpener) {
	client := NewRemote(url, "token", nil)
	client.sealed.useSessionClient(client.rpc)
	opener := newDaemonSealedOpener(func() sealedBodyOpener { return daemon })
	client.sealed.useFallback(opener)
	return client, opener
}

func TestRemoteOpensSealedSessionsThroughTheDaemon(t *testing.T) {
	fixture, session, url := serveSealedSession(t)
	client, _ := remoteWithDaemon(url, &keyHoldingDaemon{key: fixture.Key})
	sessions, err := client.ListSessions(t.Context(), &pb.ListSessionsRequest{}, rpc.SessionReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Title != fixture.Title || sessions[0].Plan != fixture.Plan {
		t.Fatalf("opened list = %v", sessions)
	}
	got, err := client.GetSession(t.Context(), session.Id, rpc.SessionReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != fixture.Title || got.Plan != fixture.Plan {
		t.Fatalf("opened get = %v", got)
	}
}

func TestRemoteShowsPlaceholderWhenTheDaemonRefuses(t *testing.T) {
	fixture, session, url := serveSealedSession(t)
	for _, tc := range []struct {
		name string
		code connect.Code
		// asks is how many of three reads reach the daemon.
		asks int
	}{
		{"unreachable daemon backs off", connect.CodeUnavailable, 1},
		{"agent chat caller backs off", connect.CodePermissionDenied, 1},
		{"older daemon backs off", connect.CodeUnimplemented, 1},
		{"key not held is per body", connect.CodeNotFound, 3},
		{"body did not authenticate is per body", connect.CodeInvalidArgument, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			daemon := &keyHoldingDaemon{key: fixture.Key, refuse: tc.code}
			client, _ := remoteWithDaemon(url, daemon)
			for range 3 {
				got, err := client.GetSession(t.Context(), session.Id, rpc.SessionReadOptions{})
				if err != nil {
					t.Fatal(err)
				}
				if got.Title != encryptedSessionTitle || got.Plan != "" {
					t.Fatalf("refused session = %v", got)
				}
			}
			if daemon.callCount() != tc.asks {
				t.Fatalf("daemon asked %d times, want %d", daemon.callCount(), tc.asks)
			}
		})
	}
}

func TestDaemonOpenerRetriesAfterBackoff(t *testing.T) {
	fixture, session, url := serveSealedSession(t)
	daemon := &keyHoldingDaemon{key: fixture.Key, refuse: connect.CodeUnavailable}
	client, opener := remoteWithDaemon(url, daemon)
	now := time.Unix(1_800_000_000, 0)
	opener.now = func() time.Time { return now }
	if got, err := client.GetSession(t.Context(), session.Id, rpc.SessionReadOptions{}); err != nil || got.Title != encryptedSessionTitle {
		t.Fatalf("unreachable daemon: %v %v", got, err)
	}
	daemon.refuse = 0
	now = now.Add(daemonOpenBackoff)
	if got, err := client.GetSession(t.Context(), session.Id, rpc.SessionReadOptions{}); err != nil || got.Title != fixture.Title {
		t.Fatalf("daemon back after backoff: %v %v", got, err)
	}
}

func TestKeyCacheTakesPrecedenceOverTheDaemon(t *testing.T) {
	fixture, session, url := serveSealedSession(t)
	daemon := &keyHoldingDaemon{key: fixture.Key}
	client, _ := remoteWithDaemon(url, daemon)
	var reader contentKeyReader = fixtureContentKey{key: fixture.Key}
	client.sealed.keys.Store(&reader)
	got, err := client.GetSession(t.Context(), session.Id, rpc.SessionReadOptions{})
	if err != nil || got.Title != fixture.Title {
		t.Fatalf("key cache open: %v %v", got, err)
	}
	if daemon.callCount() != 0 {
		t.Fatalf("daemon asked %d times with a key cache installed", daemon.callCount())
	}
}

func TestDaemonOpenerDialsOnlyForSealedBodies(t *testing.T) {
	dials := 0
	opener := newDaemonSealedOpener(func() sealedBodyOpener { dials++; return nil })
	if dials != 0 {
		t.Fatal("constructing the opener dialed the daemon")
	}
	for range 2 {
		if _, ok := opener.openSealed(t.Context(), &pb.SealedBody{}, nil); ok {
			t.Fatal("opened without a daemon")
		}
	}
	if dials != 1 {
		t.Fatalf("dialed %d times, want once", dials)
	}
}

func TestNewLocalRemoteInstallsDaemonSealer(t *testing.T) {
	client := NewLocalRemote("http://127.0.0.1:1", "token")
	fb := client.sealed.fallback.Load()
	if fb == nil {
		t.Fatal("NewLocalRemote installed no fallback")
	}
	if _, ok := (*fb).(bodySealer); !ok {
		t.Fatalf("NewLocalRemote fallback %T does not implement bodySealer", *fb)
	}
}

func TestRemoteSealsCommandsThroughTheLocalDaemon(t *testing.T) {
	key := bytes.Repeat([]byte{0x91}, contentkey.KeySize)
	chatTeam := "chat-daemon-seal"
	chatLegacy := "chat-daemon-legacy"
	server := &sealedCommandOrchestrator{
		sessions: map[string]*pb.Session{
			"sess-team":   {Id: "sess-team", OrganizationId: "org-team", AgentSessionId: &chatTeam},
			"sess-legacy": {Id: "sess-legacy", OrganizationId: "org-legacy", AgentSessionId: &chatLegacy},
		},
	}
	url := newSealedCommandServer(t, server)
	daemon := &keyHoldingDaemon{
		key:        key,
		legacyOrgs: map[string]bool{"org-legacy": true},
	}
	client, _ := remoteWithDaemon(url, daemon)

	if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
		AgentSessionId: chatTeam,
		Message:        "Sealed through local bossd",
		Submit:         true,
	}); err != nil {
		t.Fatalf("SendChatMessage through daemon: %v", err)
	}
	server.mu.Lock()
	wire := server.sentChats[0]
	server.mu.Unlock()
	if wire.GetMessage() != "" || wire.GetOrganizationId() != "org-team" || wire.GetSealedBody().GetSealedType() != "bossanova.v1.ProxySendChatMessageRequest" {
		t.Fatalf("wire = %v", wire)
	}
	cmd := &pb.SendChatMessageCommand{AgentSessionId: chatTeam, SealedBody: wire.GetSealedBody()}
	if err := envelope.OpenAs(cmd, (&pb.ProxySendChatMessageRequest{}).ProtoReflect().Type(), []string{"agent_session_id"}, testKeyOpener{key: key}); err != nil {
		t.Fatalf("OpenAs daemon-sealed command: %v", err)
	}
	if cmd.GetMessage() != "Sealed through local bossd" {
		t.Fatalf("opened message = %q", cmd.GetMessage())
	}

	if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
		AgentSessionId: chatLegacy,
		Message:        "Confirmed legacy plaintext",
		Submit:         true,
	}); err != nil {
		t.Fatalf("legacy SendChatMessage: %v", err)
	}
	server.mu.Lock()
	legacyWire := server.sentChats[1]
	server.mu.Unlock()
	if legacyWire.GetMessage() != "Confirmed legacy plaintext" || legacyWire.GetSealedBody() != nil {
		t.Fatalf("legacy wire = %v", legacyWire)
	}

	for _, code := range []connect.Code{connect.CodeFailedPrecondition, connect.CodePermissionDenied, connect.CodeUnavailable} {
		daemon.refuse = code
		before := len(server.sentChats)
		if _, err := client.SendChatMessage(t.Context(), &pb.SendChatMessageRequest{
			AgentSessionId: chatTeam,
			Message:        "Must fail closed",
			Submit:         true,
		}); err == nil {
			t.Fatalf("code %v: SendChatMessage succeeded, want fail-closed error", code)
		}
		if len(server.sentChats) != before {
			t.Fatalf("code %v: plaintext leaked to server", code)
		}
	}
}
