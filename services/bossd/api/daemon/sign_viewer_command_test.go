package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	"github.com/recurser/bossalib/contract/daemon/callerorigin"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"github.com/rs/zerolog"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/protobuf/proto"
)

const viewerCmdTestOrigin = "https://cloud.test"

func viewerCmdTestCloudSigner(t *testing.T) *CloudRequestSigner {
	t.Helper()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x31}, ed25519.SeedSize))
	signer, err := NewCloudRequestSigner(viewerCmdTestOrigin, key)
	if err != nil {
		t.Fatalf("NewCloudRequestSigner: %v", err)
	}
	return signer
}

type viewerCmdTestRosterRemote struct {
	mu      sync.Mutex
	records []core.Record
}

func (r *viewerCmdTestRosterRemote) List(_ context.Context, since uint64) (deviceroster.Listing, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var head *core.Head
	if len(r.records) > 0 {
		last := r.records[len(r.records)-1]
		head = &core.Head{Seq: uint64(len(r.records) - 1), Hash: core.EntryHash(last.Entry)}
	}
	if since >= uint64(len(r.records)) {
		return deviceroster.Listing{Head: head}, nil
	}
	out := append([]core.Record(nil), r.records[since:]...)
	return deviceroster.Listing{Records: out, Head: head}, nil
}

func (r *viewerCmdTestRosterRemote) Append(_ context.Context, rec core.Record, prev *core.Head) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.records) == 0 {
		if prev != nil {
			return deviceroster.ErrHeadMismatch
		}
	} else {
		last := r.records[len(r.records)-1]
		if prev == nil || prev.Seq != uint64(len(r.records)-1) || prev.Hash != core.EntryHash(last.Entry) {
			return deviceroster.ErrHeadMismatch
		}
	}
	r.records = append(r.records, rec)
	return nil
}

type viewerCmdTestRosterStore struct {
	snapshot domain.DeviceRosterSnapshot
}

func (s *viewerCmdTestRosterStore) Get(context.Context) (domain.DeviceRosterSnapshot, error) {
	return s.snapshot, nil
}

func (s *viewerCmdTestRosterStore) Set(_ context.Context, v domain.DeviceRosterSnapshot) error {
	s.snapshot = v
	return nil
}

type viewerCmdTestSignerSpy struct {
	inner RosterSigner
	err   error
	calls atomic.Int32
}

func (s *viewerCmdTestSignerSpy) SignOrganizationEntry(ctx context.Context, raw []byte) (orgroster.Record, error) {
	if s.inner != nil {
		return s.inner.SignOrganizationEntry(ctx, raw)
	}
	return orgroster.Record{}, s.err
}

func (s *viewerCmdTestSignerSpy) SignViewerStatement(ctx context.Context, build func(string) ([]byte, error)) ([]byte, []byte, error) {
	s.calls.Add(1)
	if s.err != nil {
		return nil, nil, s.err
	}
	return s.inner.SignViewerStatement(ctx, build)
}

func newSyncedTestRosterSigner(t *testing.T, seed byte, remote deviceroster.Remote) (*deviceroster.Service, ed25519.PublicKey, string) {
	t.Helper()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
	pub := key.Public().(ed25519.PublicKey)
	deviceID, err := core.DeviceID(pub)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := deviceroster.New(deviceroster.Config{
		UserScope:   "user-1",
		DaemonID:    "daemon-local",
		IdentityKey: key,
		Remote:      remote,
		Store:       &viewerCmdTestRosterStore{},
		Logger:      zerolog.Nop(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	return svc, pub, deviceID
}

func marshalTestOrchestratorCommand(t *testing.T, cmd *pb.OrchestratorCommand) []byte {
	t.Helper()
	raw, err := proto.Marshal(cmd)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSignViewerCommand_TerminalEncryption_AC296801(t *testing.T) {
	remote := &viewerCmdTestRosterRemote{}
	memberSvc, memberPub, memberDeviceID := newSyncedTestRosterSigner(t, 21, remote)
	nonMemberSvc, _, _ := newSyncedTestRosterSigner(t, 22, remote)

	cmd := &pb.OrchestratorCommand{
		CommandId: "caller-supplied-cmd-id",
		ViewerSignature: &pb.ViewerCommandSignature{
			Statement: []byte("stale-statement"),
			Signature: []byte("stale-signature"),
		},
		Cmd: &pb.OrchestratorCommand_GetNote{
			GetNote: &pb.GetNoteCommand{Id: "note-42"},
		},
	}
	rawCmd := marshalTestOrchestratorCommand(t, cmd)

	t.Run("active roster member signs verifiable statement", func(t *testing.T) {
		srv := New(Config{RosterSigner: memberSvc, CloudRequestSigner: viewerCmdTestCloudSigner(t)})
		resp1, err := srv.SignViewerCommand(t.Context(), connect.NewRequest(&pb.SignViewerCommandRequest{
			CloudOrigin: viewerCmdTestOrigin,
			DaemonId:    "daemon-target",
			Command:     rawCmd,
		}))
		if err != nil {
			t.Fatalf("SignViewerCommand: %v", err)
		}
		sig := &streamseal.ViewerCommandSignature{
			Statement: resp1.Msg.Statement,
			Signature: resp1.Msg.Signature,
		}
		relayed := &pb.OrchestratorCommand{
			CommandId: "bosso-relayed-cmd-id",
			ViewerSignature: &pb.ViewerCommandSignature{
				Statement: resp1.Msg.Statement,
				Signature: resp1.Msg.Signature,
			},
			Cmd: &pb.OrchestratorCommand_GetNote{
				GetNote: &pb.GetNoteCommand{Id: "note-42"},
			},
		}
		verified, err := streamseal.VerifyViewerCommand(sig, relayed, "daemon-target", memberPub, time.Now().UTC())
		if err != nil {
			t.Fatalf("VerifyViewerCommand: %v", err)
		}
		if verified.ViewerDeviceID != memberDeviceID {
			t.Fatalf("viewer_device_id = %q, want %q", verified.ViewerDeviceID, memberDeviceID)
		}
		if verified.DaemonID != "daemon-target" {
			t.Fatalf("daemon_id = %q, want daemon-target", verified.DaemonID)
		}
		if len(verified.Nonce) != streamseal.ViewerCommandNonceSize {
			t.Fatalf("nonce len = %d, want %d", len(verified.Nonce), streamseal.ViewerCommandNonceSize)
		}
		if _, err := streamseal.VerifyViewerCommand(sig, relayed, "daemon-other", memberPub, time.Now().UTC()); !errors.Is(err, streamseal.ErrViewerSignatureWrongDaemon) {
			t.Fatalf("wrong daemon verify error = %v, want ErrViewerSignatureWrongDaemon", err)
		}

		resp2, err := srv.SignViewerCommand(t.Context(), connect.NewRequest(&pb.SignViewerCommandRequest{
			CloudOrigin: viewerCmdTestOrigin,
			DaemonId:    "daemon-target",
			Command:     rawCmd,
		}))
		if err != nil {
			t.Fatalf("second SignViewerCommand: %v", err)
		}
		verified2, err := streamseal.VerifyViewerCommand(
			&streamseal.ViewerCommandSignature{Statement: resp2.Msg.Statement, Signature: resp2.Msg.Signature},
			relayed,
			"daemon-target",
			memberPub,
			time.Now().UTC(),
		)
		if err != nil {
			t.Fatalf("second VerifyViewerCommand: %v", err)
		}
		if bytes.Equal(verified.Nonce, verified2.Nonce) {
			t.Fatal("two SignViewerCommand calls reused the same nonce")
		}
	})

	noArmRaw := marshalTestOrchestratorCommand(t, &pb.OrchestratorCommand{CommandId: "only-id"})
	for _, tc := range []struct {
		name   string
		signer RosterSigner
		req    *pb.SignViewerCommandRequest
		want   connect.Code
	}{
		{
			name:   "empty daemon_id",
			signer: memberSvc,
			req:    &pb.SignViewerCommandRequest{CloudOrigin: viewerCmdTestOrigin, DaemonId: "", Command: rawCmd},
			want:   connect.CodeInvalidArgument,
		},
		{
			name:   "whitespace daemon_id",
			signer: memberSvc,
			req:    &pb.SignViewerCommandRequest{CloudOrigin: viewerCmdTestOrigin, DaemonId: "   ", Command: rawCmd},
			want:   connect.CodeInvalidArgument,
		},
		{
			name:   "empty command",
			signer: memberSvc,
			req:    &pb.SignViewerCommandRequest{CloudOrigin: viewerCmdTestOrigin, DaemonId: "daemon-target", Command: nil},
			want:   connect.CodeInvalidArgument,
		},
		{
			name:   "invalid protobuf command",
			signer: memberSvc,
			req:    &pb.SignViewerCommandRequest{CloudOrigin: viewerCmdTestOrigin, DaemonId: "daemon-target", Command: []byte{0xff, 0xff, 0xff}},
			want:   connect.CodeInvalidArgument,
		},
		{
			name:   "command with no arm",
			signer: memberSvc,
			req:    &pb.SignViewerCommandRequest{CloudOrigin: viewerCmdTestOrigin, DaemonId: "daemon-target", Command: noArmRaw},
			want:   connect.CodeInvalidArgument,
		},
		{
			name:   "non-member daemon",
			signer: nonMemberSvc,
			req:    &pb.SignViewerCommandRequest{CloudOrigin: viewerCmdTestOrigin, DaemonId: "daemon-target", Command: rawCmd},
			want:   connect.CodeFailedPrecondition,
		},
		{
			name:   "wrong user scope",
			signer: &viewerCmdTestSignerSpy{err: core.ErrWrongUserScope},
			req:    &pb.SignViewerCommandRequest{CloudOrigin: viewerCmdTestOrigin, DaemonId: "daemon-target", Command: rawCmd},
			want:   connect.CodeFailedPrecondition,
		},
		{
			name:   "no signer configured",
			signer: nil,
			req:    &pb.SignViewerCommandRequest{CloudOrigin: viewerCmdTestOrigin, DaemonId: "daemon-target", Command: rawCmd},
			want:   connect.CodeUnavailable,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := New(Config{RosterSigner: tc.signer, CloudRequestSigner: viewerCmdTestCloudSigner(t)})
			resp, err := srv.SignViewerCommand(t.Context(), connect.NewRequest(tc.req))
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("error = %v (code %v), want %v", err, connect.CodeOf(err), tc.want)
			}
			if resp != nil {
				t.Fatalf("expected nil response on error, got %+v", resp)
			}
		})
	}
}

func TestSignViewerCommandCallerGate_TerminalEncryption_AC296802(t *testing.T) {
	remote := &viewerCmdTestRosterRemote{}
	memberSvc, memberPub, _ := newSyncedTestRosterSigner(t, 25, remote)
	cmd := &pb.OrchestratorCommand{
		Cmd: &pb.OrchestratorCommand_SendChatMessage{
			SendChatMessage: &pb.SendChatMessageCommand{
				AgentSessionId: "chat-1",
				Message:        "hello",
				Submit:         true,
			},
		},
	}
	rawCmd := marshalTestOrchestratorCommand(t, cmd)

	cases := []struct {
		name    string
		p       domain.CallerPrincipal
		origin  *callerorigin.Assertion
		allowed bool
	}{
		{
			name:    "operator",
			p:       domain.CallerPrincipal{Kind: domain.CallerOperator},
			allowed: true,
		},
		{
			name:    "build agent chat",
			p:       domain.CallerPrincipal{Kind: domain.CallerAgentChat, AgentSessionID: "chat-build", SessionID: "sess-1", Role: domain.AgentChatRoleBuild},
			allowed: false,
		},
		{
			name:    "coordinator agent chat",
			p:       domain.CallerPrincipal{Kind: domain.CallerAgentChat, AgentSessionID: "chat-coord", SessionID: "sess-1", Role: domain.AgentChatRoleCoordinator},
			allowed: false,
		},
		{
			name:    "daemon child",
			p:       domain.CallerPrincipal{Kind: domain.CallerDaemonChild},
			allowed: false,
		},
		{
			name:    "unattested",
			p:       domain.CallerPrincipal{Kind: domain.CallerUnattested},
			allowed: false,
		},
		{
			name:    "forwarded operator",
			p:       sshdOperator,
			origin:  &callerorigin.Assertion{Kind: callerorigin.KindOperator, Host: "laptop"},
			allowed: true,
		},
		{
			name:    "forwarded agent chat",
			p:       sshdOperator,
			origin:  &callerorigin.Assertion{Kind: callerorigin.KindAgentChat, AgentSessionID: "chat-remote", Host: "laptop"},
			allowed: false,
		},
		{
			name:    "forwarded daemon child",
			p:       sshdOperator,
			origin:  &callerorigin.Assertion{Kind: callerorigin.KindDaemonChild, Host: "laptop"},
			allowed: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newOperatorMergeHarness(t, headPin)
			spy := &viewerCmdTestSignerSpy{inner: memberSvc}
			h.srv.rosterSigner = spy
			h.srv.cloudRequestSigner = viewerCmdTestCloudSigner(t)
			client := serveGated(t, h, tc.p, tc.origin)

			resp, err := client.SignViewerCommand(t.Context(), connect.NewRequest(&pb.SignViewerCommandRequest{
				CloudOrigin: viewerCmdTestOrigin,
				DaemonId:    "daemon-target",
				Command:     rawCmd,
			}))
			if !tc.allowed {
				if connect.CodeOf(err) != connect.CodePermissionDenied {
					t.Fatalf("error = %v, want PermissionDenied", err)
				}
				if resp != nil {
					t.Fatalf("refused caller received response: %+v", resp)
				}
				if spy.calls.Load() != 0 {
					t.Fatalf("refused caller invoked signer %d times", spy.calls.Load())
				}
				return
			}
			if err != nil {
				t.Fatalf("allowed caller failed: %v", err)
			}
			if spy.calls.Load() != 1 {
				t.Fatalf("signer calls = %d, want 1", spy.calls.Load())
			}
			if _, err := streamseal.VerifyViewerCommand(
				&streamseal.ViewerCommandSignature{Statement: resp.Msg.Statement, Signature: resp.Msg.Signature},
				cmd,
				"daemon-target",
				memberPub,
				time.Now().UTC(),
			); err != nil {
				t.Fatalf("VerifyViewerCommand: %v", err)
			}
		})
	}
}

func TestSignViewerCommandSignsOnlyForConfiguredCloud(t *testing.T) {
	remote := &viewerCmdTestRosterRemote{}
	memberSvc, _, _ := newSyncedTestRosterSigner(t, 26, remote)
	rawCmd := marshalTestOrchestratorCommand(t, &pb.OrchestratorCommand{
		Cmd: &pb.OrchestratorCommand_GetNote{GetNote: &pb.GetNoteCommand{Id: "note-1"}},
	})

	for _, tc := range []struct {
		name        string
		origin      string
		cloudSigner bool
		want        connect.Code
		mismatch    bool
	}{
		{name: "same origin in another spelling", origin: "HTTPS://Cloud.Test:443", cloudSigner: true},
		{name: "foreign origin", origin: "https://attacker.example", cloudSigner: true, want: connect.CodeFailedPrecondition, mismatch: true},
		{name: "missing origin", origin: "", cloudSigner: true, want: connect.CodeInvalidArgument},
		{name: "no configured cloud", origin: viewerCmdTestOrigin, want: connect.CodeUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spy := &viewerCmdTestSignerSpy{inner: memberSvc}
			cfg := Config{RosterSigner: spy}
			if tc.cloudSigner {
				cfg.CloudRequestSigner = viewerCmdTestCloudSigner(t)
			}
			resp, err := New(cfg).SignViewerCommand(t.Context(), connect.NewRequest(&pb.SignViewerCommandRequest{
				DaemonId:    "daemon-target",
				Command:     rawCmd,
				CloudOrigin: tc.origin,
			}))
			if tc.want == 0 {
				if err != nil || len(resp.Msg.GetSignature()) == 0 {
					t.Fatalf("SignViewerCommand = %v, %v; want a signature", resp, err)
				}
				return
			}
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if spy.calls.Load() != 0 {
				t.Fatalf("refused request invoked the roster signer %d times", spy.calls.Load())
			}
			if tc.mismatch && !hasViewerOriginMismatchReason(err) {
				t.Fatalf("error = %v, want reason %s", err, daemoncaps.ViewerCommandOriginMismatchReason)
			}
		})
	}
}

func hasViewerOriginMismatchReason(err error) bool {
	var source *connect.Error
	if !errors.As(err, &source) {
		return false
	}
	for _, detail := range source.Details() {
		value, valueErr := detail.Value()
		info, ok := value.(*errdetails.ErrorInfo)
		if valueErr == nil && ok && info.GetReason() == daemoncaps.ViewerCommandOriginMismatchReason && info.GetDomain() == daemoncaps.ErrorInfoDomain {
			return true
		}
	}
	return false
}
