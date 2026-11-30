package upstream

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/dbtest"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type viewerCommandApprovalStub struct {
	approvals map[string]*domain.ViewerDeviceApproval
	err       error
	nilRow    bool
}

func (s *viewerCommandApprovalStub) Get(_ context.Context, id string) (*domain.ViewerDeviceApproval, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.nilRow {
		return nil, nil
	}
	approval, ok := s.approvals[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return approval, nil
}

type viewerCommandNonceRecord struct {
	deviceID  string
	nonce     []byte
	expiresAt time.Time
	now       time.Time
}

type viewerCommandNonceStub struct {
	seen    map[string]struct{}
	records []viewerCommandNonceRecord
	calls   int
	err     error
}

func newViewerCommandNonceStub() *viewerCommandNonceStub {
	return &viewerCommandNonceStub{seen: make(map[string]struct{})}
}

func (s *viewerCommandNonceStub) Record(
	_ context.Context,
	viewerDeviceID string,
	nonce []byte,
	expiresAt, now time.Time,
) (bool, error) {
	s.calls++
	if s.err != nil {
		return false, s.err
	}
	key := viewerDeviceID + ":" + hex.EncodeToString(nonce)
	if _, exists := s.seen[key]; exists {
		return false, nil
	}
	s.seen[key] = struct{}{}
	s.records = append(s.records, viewerCommandNonceRecord{
		deviceID:  viewerDeviceID,
		nonce:     bytes.Clone(nonce),
		expiresAt: expiresAt,
		now:       now,
	})
	return true, nil
}

func viewerCommandTestKeyPair(seedByte byte) (ed25519.PublicKey, ed25519.PrivateKey) {
	seed := bytes.Repeat([]byte{seedByte}, ed25519.SeedSize)
	priv := ed25519.NewKeyFromSeed(seed)
	return priv.Public().(ed25519.PublicKey), priv
}

func signTestViewerCommand(
	t *testing.T,
	priv ed25519.PrivateKey,
	daemonID, deviceID string,
	nonce []byte,
	issuedAt time.Time,
	signedCmd, relayedCmd *pb.OrchestratorCommand,
) *pb.OrchestratorCommand {
	t.Helper()
	stmtBytes, err := proto.Marshal(&pb.ViewerCommandStatement{
		DaemonId:       daemonID,
		ViewerDeviceId: deviceID,
		Nonce:          nonce,
		IssuedAt:       timestamppb.New(issuedAt),
		Command:        signedCmd,
	})
	if err != nil {
		t.Fatalf("marshal statement: %v", err)
	}
	sig := ed25519.Sign(priv, streamseal.ViewerCommandSigningInput(stmtBytes))
	out := proto.Clone(relayedCmd).(*pb.OrchestratorCommand)
	out.ViewerSignature = &pb.ViewerCommandSignature{
		Statement: stmtBytes,
		Signature: sig,
	}
	return out
}

func TestViewerCommandVerifierValidAndReplay(t *testing.T) {
	t.Parallel()

	pub, priv := viewerCommandTestKeyPair(0x11)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	issuedAt := now.Add(-30 * time.Second)
	nonce := bytes.Repeat([]byte{0x42}, streamseal.ViewerCommandNonceSize)

	approvals := &viewerCommandApprovalStub{
		approvals: map[string]*domain.ViewerDeviceApproval{
			"viewer-1": {
				ViewerDeviceID:   "viewer-1",
				PublicKey:        bytes.Repeat([]byte{0x01}, 32),
				SigningPublicKey: pub,
			},
		},
	}
	nonces := newViewerCommandNonceStub()
	verifier := NewViewerCommandVerifier(approvals, nonces, "daemon-1", clocktest.New(now))

	signedArm := &pb.OrchestratorCommand{
		Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sess-1"}},
	}
	relayed := &pb.OrchestratorCommand{
		CommandId: "cmd-relayed-1",
		Cmd:       &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sess-1"}},
	}
	cmd := signTestViewerCommand(t, priv, "daemon-1", "viewer-1", nonce, issuedAt, signedArm, relayed)

	if err := verifier.Verify(context.Background(), cmd); err != nil {
		t.Fatalf("Verify valid command: %v", err)
	}
	if nonces.calls != 1 || len(nonces.records) != 1 {
		t.Fatalf("nonce calls=%d records=%d, want 1/1", nonces.calls, len(nonces.records))
	}
	rec := nonces.records[0]
	wantExpires := issuedAt.Add(streamseal.ViewerCommandMaxAge + streamseal.ViewerCommandMaxFutureSkew)
	if rec.deviceID != "viewer-1" || !bytes.Equal(rec.nonce, nonce) || !rec.expiresAt.Equal(wantExpires) || !rec.now.Equal(now) {
		t.Fatalf("recorded nonce = %+v, want device=viewer-1 expiresAt=%v now=%v", rec, wantExpires, now)
	}

	err := verifier.Verify(context.Background(), cmd)
	if !errors.Is(err, ErrViewerCommandReplay) {
		t.Fatalf("replayed Verify err = %v, want ErrViewerCommandReplay", err)
	}
	if nonces.calls != 2 {
		t.Fatalf("nonce calls after replay = %d, want 2", nonces.calls)
	}
}

func TestViewerCommandVerifierRevokedDevice(t *testing.T) {
	t.Parallel()

	pub, priv := viewerCommandTestKeyPair(0x22)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	nonce := bytes.Repeat([]byte{0x23}, streamseal.ViewerCommandNonceSize)

	approvals := &viewerCommandApprovalStub{
		approvals: map[string]*domain.ViewerDeviceApproval{
			"viewer-revoked": {
				ViewerDeviceID:   "viewer-revoked",
				PublicKey:        bytes.Repeat([]byte{0x02}, 32),
				SigningPublicKey: pub,
			},
		},
	}
	nonces := newViewerCommandNonceStub()
	verifier := NewViewerCommandVerifier(approvals, nonces, "daemon-1", clocktest.New(now))

	delete(approvals.approvals, "viewer-revoked")

	arm := &pb.OrchestratorCommand{
		Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sess-1"}},
	}
	cmd := signTestViewerCommand(t, priv, "daemon-1", "viewer-revoked", nonce, now, arm, arm)

	err := verifier.Verify(context.Background(), cmd)
	if !errors.Is(err, streamseal.ErrViewerSignatureUnknownDevice) {
		t.Fatalf("revoked device err = %v, want ErrViewerSignatureUnknownDevice", err)
	}
	if nonces.calls != 0 {
		t.Fatalf("revoked device recorded nonce %d times, want 0", nonces.calls)
	}

	approvals.nilRow = true
	err = verifier.Verify(context.Background(), cmd)
	if !errors.Is(err, streamseal.ErrViewerSignatureUnknownDevice) {
		t.Fatalf("nil approval err = %v, want ErrViewerSignatureUnknownDevice", err)
	}
	if nonces.calls != 0 {
		t.Fatalf("nil approval recorded nonce %d times, want 0", nonces.calls)
	}
}

func TestViewerCommandVerifierDeviceWithoutSigningKey(t *testing.T) {
	t.Parallel()

	_, priv := viewerCommandTestKeyPair(0x33)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	nonce := bytes.Repeat([]byte{0x34}, streamseal.ViewerCommandNonceSize)

	for _, tc := range []struct {
		name       string
		signingKey []byte
	}{
		{name: "nil signing key", signingKey: nil},
		{name: "empty signing key", signingKey: []byte{}},
		{name: "short signing key", signingKey: bytes.Repeat([]byte{0x09}, ed25519.PublicKeySize-1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			approvals := &viewerCommandApprovalStub{
				approvals: map[string]*domain.ViewerDeviceApproval{
					"viewer-v1": {
						ViewerDeviceID:   "viewer-v1",
						PublicKey:        bytes.Repeat([]byte{0x03}, 32),
						SigningPublicKey: tc.signingKey,
					},
				},
			}
			nonces := newViewerCommandNonceStub()
			verifier := NewViewerCommandVerifier(approvals, nonces, "daemon-1", clocktest.New(now))

			arm := &pb.OrchestratorCommand{
				Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sess-1"}},
			}
			cmd := signTestViewerCommand(t, priv, "daemon-1", "viewer-v1", nonce, now, arm, arm)

			err := verifier.Verify(context.Background(), cmd)
			if !errors.Is(err, streamseal.ErrViewerSignatureUnknownDevice) {
				t.Fatalf("err = %v, want ErrViewerSignatureUnknownDevice", err)
			}
			if nonces.calls != 0 {
				t.Fatalf("nonce calls = %d, want 0", nonces.calls)
			}
		})
	}
}

func TestViewerCommandVerifierInvalidDoesNotConsumeNonce(t *testing.T) {
	t.Parallel()

	pub, priv := viewerCommandTestKeyPair(0x44)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	sharedNonce := bytes.Repeat([]byte{0x55}, streamseal.ViewerCommandNonceSize)
	stopArm := &pb.OrchestratorCommand{
		Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sess-1"}},
	}
	pauseArm := &pb.OrchestratorCommand{
		Cmd: &pb.OrchestratorCommand_Pause{Pause: &pb.PauseSessionCommand{SessionId: "sess-1"}},
	}

	cases := []struct {
		name    string
		build   func(t *testing.T) *pb.OrchestratorCommand
		wantErr error
	}{
		{
			name: "bad signature",
			build: func(t *testing.T) *pb.OrchestratorCommand {
				cmd := signTestViewerCommand(t, priv, "daemon-1", "viewer-1", sharedNonce, now, stopArm, stopArm)
				cmd.ViewerSignature.Signature[0] ^= 0xff
				return cmd
			},
			wantErr: streamseal.ErrViewerSignatureInvalid,
		},
		{
			name: "tampered command",
			build: func(t *testing.T) *pb.OrchestratorCommand {
				return signTestViewerCommand(t, priv, "daemon-1", "viewer-1", sharedNonce, now, stopArm, pauseArm)
			},
			wantErr: streamseal.ErrViewerSignatureCommandMismatch,
		},
		{
			name: "wrong daemon",
			build: func(t *testing.T) *pb.OrchestratorCommand {
				return signTestViewerCommand(t, priv, "daemon-other", "viewer-1", sharedNonce, now, stopArm, stopArm)
			},
			wantErr: streamseal.ErrViewerSignatureWrongDaemon,
		},
		{
			name: "expired timestamp",
			build: func(t *testing.T) *pb.OrchestratorCommand {
				return signTestViewerCommand(t, priv, "daemon-1", "viewer-1", sharedNonce, now.Add(-streamseal.ViewerCommandMaxAge-time.Second), stopArm, stopArm)
			},
			wantErr: streamseal.ErrViewerSignatureExpired,
		},
		{
			name: "future beyond skew",
			build: func(t *testing.T) *pb.OrchestratorCommand {
				return signTestViewerCommand(t, priv, "daemon-1", "viewer-1", sharedNonce, now.Add(streamseal.ViewerCommandMaxFutureSkew+time.Second), stopArm, stopArm)
			},
			wantErr: streamseal.ErrViewerSignatureExpired,
		},
		{
			name: "malformed statement bytes",
			build: func(_ *testing.T) *pb.OrchestratorCommand {
				cmd := proto.Clone(stopArm).(*pb.OrchestratorCommand)
				cmd.ViewerSignature = &pb.ViewerCommandSignature{
					Statement: []byte{0xff, 0xff, 0xff},
					Signature: bytes.Repeat([]byte{0x01}, ed25519.SignatureSize),
				}
				return cmd
			},
			wantErr: streamseal.ErrViewerSignatureInvalid,
		},
		{
			name: "empty statement with signature",
			build: func(_ *testing.T) *pb.OrchestratorCommand {
				cmd := proto.Clone(stopArm).(*pb.OrchestratorCommand)
				cmd.ViewerSignature = &pb.ViewerCommandSignature{
					Signature: bytes.Repeat([]byte{0x01}, ed25519.SignatureSize),
				}
				return cmd
			},
			wantErr: streamseal.ErrViewerSignatureInvalid,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			approvals := &viewerCommandApprovalStub{
				approvals: map[string]*domain.ViewerDeviceApproval{
					"viewer-1": {
						ViewerDeviceID:   "viewer-1",
						PublicKey:        bytes.Repeat([]byte{0x04}, 32),
						SigningPublicKey: pub,
					},
				},
			}
			nonces := newViewerCommandNonceStub()
			verifier := NewViewerCommandVerifier(approvals, nonces, "daemon-1", clocktest.New(now))

			badCmd := tc.build(t)
			err := verifier.Verify(context.Background(), badCmd)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Verify(%s) err = %v, want %v", tc.name, err, tc.wantErr)
			}
			if nonces.calls != 0 {
				t.Fatalf("Verify(%s) called nonce recorder %d times, want 0", tc.name, nonces.calls)
			}

			validCmd := signTestViewerCommand(t, priv, "daemon-1", "viewer-1", sharedNonce, now, stopArm, stopArm)
			if err := verifier.Verify(context.Background(), validCmd); err != nil {
				t.Fatalf("subsequent valid Verify with same nonce failed: %v", err)
			}
			if nonces.calls != 1 {
				t.Fatalf("nonce calls after valid command = %d, want 1", nonces.calls)
			}
		})
	}
}

func TestViewerCommandVerifierMissingSignature(t *testing.T) {
	t.Parallel()

	approvals := &viewerCommandApprovalStub{}
	nonces := newViewerCommandNonceStub()
	verifier := NewViewerCommandVerifier(approvals, nonces, "daemon-1", clocktest.New(time.Unix(1_700_000_000, 0).UTC()))

	for _, tc := range []struct {
		name string
		cmd  *pb.OrchestratorCommand
	}{
		{name: "nil command", cmd: nil},
		{name: "nil signature", cmd: &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "s"}}}},
		{name: "empty signature", cmd: &pb.OrchestratorCommand{
			Cmd:             &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "s"}},
			ViewerSignature: &pb.ViewerCommandSignature{},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := verifier.Verify(context.Background(), tc.cmd)
			if !errors.Is(err, streamseal.ErrViewerSignatureMissing) {
				t.Fatalf("Verify(%s) err = %v, want ErrViewerSignatureMissing", tc.name, err)
			}
		})
	}
	if nonces.calls != 0 {
		t.Fatalf("missing signature calls recorded %d nonces, want 0", nonces.calls)
	}
}

func TestViewerCommandVerifierStoreErrorsAndUnconfigured(t *testing.T) {
	t.Parallel()

	pub, priv := viewerCommandTestKeyPair(0x66)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	nonce := bytes.Repeat([]byte{0x67}, streamseal.ViewerCommandNonceSize)
	arm := &pb.OrchestratorCommand{
		Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sess-1"}},
	}
	cmd := signTestViewerCommand(t, priv, "daemon-1", "viewer-1", nonce, now, arm, arm)

	t.Run("approval store transient error", func(t *testing.T) {
		t.Parallel()
		storeErr := errors.New("sqlite busy")
		nonces := newViewerCommandNonceStub()
		verifier := NewViewerCommandVerifier(&viewerCommandApprovalStub{err: storeErr}, nonces, "daemon-1", clocktest.New(now))

		err := verifier.Verify(context.Background(), cmd)
		if !errors.Is(err, storeErr) {
			t.Fatalf("err = %v, want %v", err, storeErr)
		}
		if errors.Is(err, streamseal.ErrViewerSignatureUnknownDevice) {
			t.Fatalf("transient store error must not be masked as unknown device: %v", err)
		}
		if nonces.calls != 0 {
			t.Fatalf("nonce calls = %d, want 0", nonces.calls)
		}
	})

	t.Run("nonce store transient error", func(t *testing.T) {
		t.Parallel()
		storeErr := errors.New("disk full")
		approvals := &viewerCommandApprovalStub{
			approvals: map[string]*domain.ViewerDeviceApproval{
				"viewer-1": {ViewerDeviceID: "viewer-1", PublicKey: bytes.Repeat([]byte{0x05}, 32), SigningPublicKey: pub},
			},
		}
		nonces := newViewerCommandNonceStub()
		nonces.err = storeErr
		verifier := NewViewerCommandVerifier(approvals, nonces, "daemon-1", clocktest.New(now))

		err := verifier.Verify(context.Background(), cmd)
		if !errors.Is(err, storeErr) {
			t.Fatalf("err = %v, want %v", err, storeErr)
		}
	})

	t.Run("unconfigured verifier", func(t *testing.T) {
		t.Parallel()
		approvals := &viewerCommandApprovalStub{}
		nonces := newViewerCommandNonceStub()
		for _, v := range []*ViewerCommandVerifier{
			nil,
			NewViewerCommandVerifier(nil, nonces, "daemon-1", nil),
			NewViewerCommandVerifier(approvals, nil, "daemon-1", nil),
			NewViewerCommandVerifier(approvals, nonces, "", nil),
		} {
			if err := v.Verify(context.Background(), cmd); err == nil {
				t.Fatalf("expected error from unconfigured verifier %#v", v)
			}
		}
	})
}

func TestViewerCommandVerifierSQLiteIntegrationAndStreamClientWiring(t *testing.T) {
	t.Parallel()

	database := dbtest.New(t)
	approvalStore := db.NewViewerDeviceApprovalStore(database)
	nonceStore := db.NewViewerCommandNonceStore(database)

	pub, priv := viewerCommandTestKeyPair(0x77)
	ctx := context.Background()
	if err := approvalStore.Create(ctx, &domain.ViewerDeviceApproval{
		ViewerDeviceID:   "viewer-sqlite",
		PublicKey:        bytes.Repeat([]byte{0x0a}, 32),
		SigningPublicKey: pub,
		Label:            "browser",
	}); err != nil {
		t.Fatalf("create approval: %v", err)
	}

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	verifier := NewViewerCommandVerifier(approvalStore, nonceStore, "daemon-sqlite", clocktest.New(now))
	client := NewStreamClient(StreamClientConfig{
		DaemonID:       "daemon-sqlite",
		ViewerCommands: verifier,
	})
	if client.ViewerCommands() != verifier {
		t.Fatalf("StreamClient.ViewerCommands() = %p, want %p", client.ViewerCommands(), verifier)
	}

	nonce := bytes.Repeat([]byte{0x78}, streamseal.ViewerCommandNonceSize)
	arm := &pb.OrchestratorCommand{
		Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sess-1"}},
	}

	badCmd := signTestViewerCommand(t, priv, "daemon-sqlite", "viewer-sqlite", nonce, now, arm, arm)
	badCmd.ViewerSignature.Signature[0] ^= 0x01
	if err := client.ViewerCommands().Verify(ctx, badCmd); !errors.Is(err, streamseal.ErrViewerSignatureInvalid) {
		t.Fatalf("bad signature err = %v, want ErrViewerSignatureInvalid", err)
	}

	validCmd := signTestViewerCommand(t, priv, "daemon-sqlite", "viewer-sqlite", nonce, now, arm, arm)
	if err := client.ViewerCommands().Verify(ctx, validCmd); err != nil {
		t.Fatalf("valid command err = %v, want nil", err)
	}

	if err := client.ViewerCommands().Verify(ctx, validCmd); !errors.Is(err, ErrViewerCommandReplay) {
		t.Fatalf("replay err = %v, want ErrViewerCommandReplay", err)
	}

	if err := approvalStore.Delete(ctx, "viewer-sqlite"); err != nil {
		t.Fatalf("delete approval: %v", err)
	}
	nonce2 := bytes.Repeat([]byte{0x79}, streamseal.ViewerCommandNonceSize)
	afterRevoke := signTestViewerCommand(t, priv, "daemon-sqlite", "viewer-sqlite", nonce2, now, arm, arm)
	if err := client.ViewerCommands().Verify(ctx, afterRevoke); !errors.Is(err, streamseal.ErrViewerSignatureUnknownDevice) {
		t.Fatalf("revoked device err = %v, want ErrViewerSignatureUnknownDevice", err)
	}

	if err := approvalStore.Create(ctx, &domain.ViewerDeviceApproval{
		ViewerDeviceID: "viewer-sqlite",
		PublicKey:      bytes.Repeat([]byte{0x0b}, 32),
		Label:          "legacy-browser",
	}); err != nil {
		t.Fatalf("create legacy approval: %v", err)
	}
	if err := client.ViewerCommands().Verify(ctx, afterRevoke); !errors.Is(err, streamseal.ErrViewerSignatureUnknownDevice) {
		t.Fatalf("legacy device without signing key err = %v, want ErrViewerSignatureUnknownDevice", err)
	}
}
