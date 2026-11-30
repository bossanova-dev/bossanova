package streamseal

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type commandVectorPayload struct {
	Kind           string `json:"kind"`
	SessionID      string `json:"sessionId"`
	AgentSessionID string `json:"agentSessionId"`
}

type commandVectorCase struct {
	Name                string               `json:"name"`
	DaemonID            string               `json:"daemonId"`
	ViewerDeviceID      string               `json:"viewerDeviceId"`
	Nonce               string               `json:"nonce"`
	IssuedAtUnixSeconds int64                `json:"issuedAtUnixSeconds"`
	IssuedAtNanos       int32                `json:"issuedAtNanos"`
	SigningDomain       string               `json:"signingDomain"`
	Command             commandVectorPayload `json:"command"`
	RelayedCommandID    string               `json:"relayedCommandId"`
	RelayedCommand      string               `json:"relayedCommand"`
	Statement           string               `json:"statement"`
	Signature           string               `json:"signature"`
	ViewerSignature     string               `json:"viewerSignature"`
	ExpectedError       string               `json:"expectedError"`
}

type commandVectors struct {
	Version                int                 `json:"version"`
	Encoding               string              `json:"encoding"`
	Domain                 string              `json:"domain"`
	NowUnixSeconds         int64               `json:"nowUnixSeconds"`
	OwnDaemonID            string              `json:"ownDaemonId"`
	SigningSeed            string              `json:"signingSeed"`
	SigningPrivateKeyPKCS8 string              `json:"signingPrivateKeyPkcs8"`
	SigningPublicKey       string              `json:"signingPublicKey"`
	Cases                  []commandVectorCase `json:"cases"`
}

func TestViewerCommandVectors(t *testing.T) {
	const path = "testdata/command_vectors.json"
	if *updateVectors {
		v := generateCommandVectors(t)
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v commandVectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if v.Version != 1 {
		t.Fatalf("unsupported vector version %d", v.Version)
	}
	if v.Domain != ViewerCommandDomain {
		t.Fatalf("domain = %q, want %q", v.Domain, ViewerCommandDomain)
	}
	seed := unhex(t, v.SigningSeed)
	priv := ed25519.NewKeyFromSeed(seed)
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		t.Fatal("derived public key is not ed25519.PublicKey")
	}
	if !bytes.Equal(pub, unhex(t, v.SigningPublicKey)) {
		t.Fatal("signingPublicKey differs from derived key")
	}
	parsedKey, err := x509.ParsePKCS8PrivateKey(unhex(t, v.SigningPrivateKeyPKCS8))
	if err != nil {
		t.Fatalf("parse pkcs8 private key: %v", err)
	}
	parsedPriv, ok := parsedKey.(ed25519.PrivateKey)
	if !ok || !bytes.Equal(parsedPriv, priv) {
		t.Fatal("signingPrivateKeyPkcs8 does not match signingSeed")
	}
	want := generateCommandVectors(t)
	if !reflect.DeepEqual(v, want) {
		t.Fatal("committed command_vectors.json differs from deterministic generator; run with -update")
	}

	now := time.Unix(v.NowUnixSeconds, 0).UTC()
	expectedNames := []string{
		"valid",
		"wrong_daemon",
		"expired",
		"future_beyond_skew",
		"tampered_arm",
		"wrong_domain",
		"short_nonce",
	}
	if len(v.Cases) != len(expectedNames) {
		t.Fatalf("got %d cases, want %d", len(v.Cases), len(expectedNames))
	}
	for i, c := range v.Cases {
		if c.Name != expectedNames[i] {
			t.Fatalf("case[%d].name = %q, want %q", i, c.Name, expectedNames[i])
		}
		t.Run(c.Name, func(t *testing.T) {
			stmtBytes := unhex(t, c.Statement)
			sigBytes := unhex(t, c.Signature)
			var wireSig pb.ViewerCommandSignature
			if err := proto.Unmarshal(unhex(t, c.ViewerSignature), &wireSig); err != nil {
				t.Fatalf("unmarshal viewerSignature: %v", err)
			}
			if !bytes.Equal(wireSig.GetStatement(), stmtBytes) || !bytes.Equal(wireSig.GetSignature(), sigBytes) {
				t.Fatal("viewerSignature fields do not match statement/signature")
			}
			var relayed pb.OrchestratorCommand
			if err := proto.Unmarshal(unhex(t, c.RelayedCommand), &relayed); err != nil {
				t.Fatalf("unmarshal relayedCommand: %v", err)
			}
			if relayed.GetCommandId() != c.RelayedCommandID {
				t.Fatalf("relayed command_id = %q, want %q", relayed.GetCommandId(), c.RelayedCommandID)
			}
			peeked, err := PeekViewerDeviceID(stmtBytes)
			if err != nil || peeked != c.ViewerDeviceID {
				t.Fatalf("PeekViewerDeviceID = (%q, %v), want (%q, nil)", peeked, err, c.ViewerDeviceID)
			}
			got, err := VerifyViewerCommand(
				&ViewerCommandSignature{Statement: stmtBytes, Signature: sigBytes},
				&relayed,
				v.OwnDaemonID,
				pub,
				now,
			)
			wantErr := expectedVectorError(t, c.ExpectedError)
			if !errors.Is(err, wantErr) {
				t.Fatalf("VerifyViewerCommand error = %v, want %v", err, wantErr)
			}
			if wantErr == nil {
				if got == nil {
					t.Fatal("expected non-nil decoded statement")
				}
				if got.DaemonID != c.DaemonID || got.ViewerDeviceID != c.ViewerDeviceID {
					t.Fatalf("decoded ids = (%q, %q), want (%q, %q)", got.DaemonID, got.ViewerDeviceID, c.DaemonID, c.ViewerDeviceID)
				}
				if !bytes.Equal(got.Nonce, unhex(t, c.Nonce)) {
					t.Fatalf("decoded nonce = %x, want %s", got.Nonce, c.Nonce)
				}
				wantIssuedAt := time.Unix(c.IssuedAtUnixSeconds, int64(c.IssuedAtNanos)).UTC()
				if !got.IssuedAt.Equal(wantIssuedAt) {
					t.Fatalf("decoded issuedAt = %v, want %v", got.IssuedAt, wantIssuedAt)
				}
				wantCmd := buildVectorCommand(t, c.Command)
				if !proto.Equal(got.Command, wantCmd) {
					t.Fatalf("decoded command differs: got %v, want %v", got.Command, wantCmd)
				}
			}
		})
	}
}

func expectedVectorError(t *testing.T, name string) error {
	t.Helper()
	switch name {
	case "":
		return nil
	case "missing":
		return ErrViewerSignatureMissing
	case "invalid":
		return ErrViewerSignatureInvalid
	case "wrong_daemon":
		return ErrViewerSignatureWrongDaemon
	case "expired":
		return ErrViewerSignatureExpired
	case "command_mismatch":
		return ErrViewerSignatureCommandMismatch
	case "unknown_device":
		return ErrViewerSignatureUnknownDevice
	default:
		t.Fatalf("unknown expectedError %q", name)
		return nil
	}
}

func buildVectorCommand(t *testing.T, p commandVectorPayload) *pb.OrchestratorCommand {
	t.Helper()
	switch p.Kind {
	case "stop_chat":
		return &pb.OrchestratorCommand{
			Cmd: &pb.OrchestratorCommand_StopChat{
				StopChat: &pb.StopChatCommand{
					SessionId:      p.SessionID,
					AgentSessionId: p.AgentSessionID,
				},
			},
		}
	default:
		t.Fatalf("unsupported vector command kind %q", p.Kind)
		return nil
	}
}

func generateCommandVectors(t *testing.T) commandVectors {
	t.Helper()
	seed := bytes.Repeat([]byte{0x51}, ed25519.SeedSize)
	priv := ed25519.NewKeyFromSeed(seed)
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		t.Fatal("derived public key is not ed25519.PublicKey")
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal pkcs8: %v", err)
	}
	const (
		nowUnix   int64 = 1764460800
		ownDaemon       = "daemon-vector"
		deviceID        = "viewer-vector"
	)
	baseNonce := []byte{
		0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08,
		0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10,
	}
	baseCmd := commandVectorPayload{
		Kind:           "stop_chat",
		SessionID:      "session-vector-1",
		AgentSessionID: "chat-vector-1",
	}
	tamperedCmd := commandVectorPayload{
		Kind:           "stop_chat",
		SessionID:      "session-vector-1",
		AgentSessionID: "chat-vector-tampered",
	}
	type spec struct {
		name          string
		daemonID      string
		nonce         []byte
		issuedAtUnix  int64
		signingDomain string
		relayedCmd    commandVectorPayload
		relayedCmdID  string
		expectedError string
	}
	specs := []spec{
		{
			name:          "valid",
			daemonID:      ownDaemon,
			nonce:         baseNonce,
			issuedAtUnix:  nowUnix,
			signingDomain: ViewerCommandDomain,
			relayedCmd:    baseCmd,
			relayedCmdID:  "cmd-vector-1",
			expectedError: "",
		},
		{
			name:          "wrong_daemon",
			daemonID:      "daemon-other",
			nonce:         baseNonce,
			issuedAtUnix:  nowUnix,
			signingDomain: ViewerCommandDomain,
			relayedCmd:    baseCmd,
			relayedCmdID:  "cmd-vector-2",
			expectedError: "wrong_daemon",
		},
		{
			name:          "expired",
			daemonID:      ownDaemon,
			nonce:         baseNonce,
			issuedAtUnix:  nowUnix - int64(ViewerCommandMaxAge.Seconds()) - 1,
			signingDomain: ViewerCommandDomain,
			relayedCmd:    baseCmd,
			relayedCmdID:  "cmd-vector-3",
			expectedError: "expired",
		},
		{
			name:          "future_beyond_skew",
			daemonID:      ownDaemon,
			nonce:         baseNonce,
			issuedAtUnix:  nowUnix + int64(ViewerCommandMaxFutureSkew.Seconds()) + 1,
			signingDomain: ViewerCommandDomain,
			relayedCmd:    baseCmd,
			relayedCmdID:  "cmd-vector-4",
			expectedError: "expired",
		},
		{
			name:          "tampered_arm",
			daemonID:      ownDaemon,
			nonce:         baseNonce,
			issuedAtUnix:  nowUnix,
			signingDomain: ViewerCommandDomain,
			relayedCmd:    tamperedCmd,
			relayedCmdID:  "cmd-vector-5",
			expectedError: "command_mismatch",
		},
		{
			name:          "wrong_domain",
			daemonID:      ownDaemon,
			nonce:         baseNonce,
			issuedAtUnix:  nowUnix,
			signingDomain: "bossanova viewer command v0\x00",
			relayedCmd:    baseCmd,
			relayedCmdID:  "cmd-vector-6",
			expectedError: "invalid",
		},
		{
			name:          "short_nonce",
			daemonID:      ownDaemon,
			nonce:         baseNonce[:ViewerCommandNonceSize-1],
			issuedAtUnix:  nowUnix,
			signingDomain: ViewerCommandDomain,
			relayedCmd:    baseCmd,
			relayedCmdID:  "cmd-vector-7",
			expectedError: "invalid",
		},
	}

	marshalOpts := proto.MarshalOptions{Deterministic: true}
	h := hex.EncodeToString
	cases := make([]commandVectorCase, 0, len(specs))
	for _, s := range specs {
		stmtMsg := &pb.ViewerCommandStatement{
			DaemonId:       s.daemonID,
			ViewerDeviceId: deviceID,
			Nonce:          bytes.Clone(s.nonce),
			IssuedAt:       timestamppb.New(time.Unix(s.issuedAtUnix, 0).UTC()),
			Command:        buildVectorCommand(t, baseCmd),
		}
		stmtBytes, err := marshalOpts.Marshal(stmtMsg)
		if err != nil {
			t.Fatalf("marshal statement %s: %v", s.name, err)
		}
		signingInput := make([]byte, 0, len(s.signingDomain)+len(stmtBytes))
		signingInput = append(signingInput, s.signingDomain...)
		signingInput = append(signingInput, stmtBytes...)
		sigBytes := ed25519.Sign(priv, signingInput)

		wireSig := &pb.ViewerCommandSignature{
			Statement: stmtBytes,
			Signature: sigBytes,
		}
		wireSigBytes, err := marshalOpts.Marshal(wireSig)
		if err != nil {
			t.Fatalf("marshal viewerSignature %s: %v", s.name, err)
		}

		relayed := buildVectorCommand(t, s.relayedCmd)
		relayed.CommandId = s.relayedCmdID
		relayed.ViewerSignature = wireSig
		relayedBytes, err := marshalOpts.Marshal(relayed)
		if err != nil {
			t.Fatalf("marshal relayedCommand %s: %v", s.name, err)
		}

		cases = append(cases, commandVectorCase{
			Name:                s.name,
			DaemonID:            s.daemonID,
			ViewerDeviceID:      deviceID,
			Nonce:               h(s.nonce),
			IssuedAtUnixSeconds: s.issuedAtUnix,
			IssuedAtNanos:       0,
			SigningDomain:       s.signingDomain,
			Command:             baseCmd,
			RelayedCommandID:    s.relayedCmdID,
			RelayedCommand:      h(relayedBytes),
			Statement:           h(stmtBytes),
			Signature:           h(sigBytes),
			ViewerSignature:     h(wireSigBytes),
			ExpectedError:       s.expectedError,
		})
	}

	return commandVectors{
		Version:                1,
		Encoding:               "All byte fields are lowercase hex. Ed25519 signs UTF-8 signingDomain || statement bytes. Statement and signature wire payloads use deterministic protobuf encoding.",
		Domain:                 ViewerCommandDomain,
		NowUnixSeconds:         nowUnix,
		OwnDaemonID:            ownDaemon,
		SigningSeed:            h(seed),
		SigningPrivateKeyPKCS8: h(pkcs8),
		SigningPublicKey:       h(pub),
		Cases:                  cases,
	}
}

func signTestStatement(t *testing.T, priv ed25519.PrivateKey, stmt *pb.ViewerCommandStatement) *ViewerCommandSignature {
	t.Helper()
	raw, err := (proto.MarshalOptions{Deterministic: true}).Marshal(stmt)
	if err != nil {
		t.Fatalf("marshal statement: %v", err)
	}
	return signTestRawStatement(priv, raw)
}

func signTestRawStatement(priv ed25519.PrivateKey, raw []byte) *ViewerCommandSignature {
	return &ViewerCommandSignature{
		Statement: raw,
		Signature: ed25519.Sign(priv, ViewerCommandSigningInput(raw)),
	}
}

func testCommandKeypair(t *testing.T) (ed25519.PrivateKey, ed25519.PublicKey) {
	t.Helper()
	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x52}, ed25519.SeedSize))
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		t.Fatal("derived public key is not ed25519.PublicKey")
	}
	return priv, pub
}

func baseTestStatement(now time.Time) *pb.ViewerCommandStatement {
	return &pb.ViewerCommandStatement{
		DaemonId:       "daemon-1",
		ViewerDeviceId: "viewer-1",
		Nonce:          bytes.Repeat([]byte{0xab}, ViewerCommandNonceSize),
		IssuedAt:       timestamppb.New(now),
		Command: &pb.OrchestratorCommand{
			Cmd: &pb.OrchestratorCommand_StopChat{
				StopChat: &pb.StopChatCommand{
					SessionId:      "sess-1",
					AgentSessionId: "chat-1",
				},
			},
		},
	}
}

func baseTestRelayed(commandID string, sig *ViewerCommandSignature) *pb.OrchestratorCommand {
	cmd := &pb.OrchestratorCommand{
		CommandId: commandID,
		Cmd: &pb.OrchestratorCommand_StopChat{
			StopChat: &pb.StopChatCommand{
				SessionId:      "sess-1",
				AgentSessionId: "chat-1",
			},
		},
	}
	if sig != nil {
		cmd.ViewerSignature = &pb.ViewerCommandSignature{
			Statement: sig.Statement,
			Signature: sig.Signature,
		}
	}
	return cmd
}

func TestViewerCommandVerificationRules(t *testing.T) {
	priv, pub := testCommandKeypair(t)
	now := time.Unix(1764460800, 0).UTC()

	t.Run("relayed command_id differs from empty and carries viewer_signature", func(t *testing.T) {
		sig := signTestStatement(t, priv, baseTestStatement(now))
		relayed := baseTestRelayed("relayed-id-999", sig)
		got, err := VerifyViewerCommand(sig, relayed, "daemon-1", pub, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.DaemonID != "daemon-1" || got.ViewerDeviceID != "viewer-1" {
			t.Fatalf("unexpected statement metadata: %+v", got)
		}
		got.Nonce[0] ^= 0xff
		got2, err := VerifyViewerCommand(sig, relayed, "daemon-1", pub, now)
		if err != nil {
			t.Fatalf("second verify failed: %v", err)
		}
		if got2.Nonce[0] != 0xab {
			t.Fatal("VerifyViewerCommand aliased statement nonce bytes")
		}
	})

	t.Run("relayed command has different arm kind", func(t *testing.T) {
		sig := signTestStatement(t, priv, baseTestStatement(now))
		relayed := &pb.OrchestratorCommand{
			CommandId: "cmd-different-arm",
			Cmd: &pb.OrchestratorCommand_Stop{
				Stop: &pb.StopSessionCommand{SessionId: "sess-1"},
			},
		}
		if _, err := VerifyViewerCommand(sig, relayed, "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureCommandMismatch) {
			t.Fatalf("error = %v, want %v", err, ErrViewerSignatureCommandMismatch)
		}
	})

	t.Run("unset arm in signed command omitted", func(t *testing.T) {
		stmt := baseTestStatement(now)
		stmt.Command = nil
		sig := signTestStatement(t, priv, stmt)
		if _, err := VerifyViewerCommand(sig, baseTestRelayed("cmd-1", sig), "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureCommandMismatch) {
			t.Fatalf("error = %v, want %v", err, ErrViewerSignatureCommandMismatch)
		}
	})

	t.Run("unset arm in signed command empty message", func(t *testing.T) {
		stmt := baseTestStatement(now)
		stmt.Command = &pb.OrchestratorCommand{}
		sig := signTestStatement(t, priv, stmt)
		if _, err := VerifyViewerCommand(sig, baseTestRelayed("cmd-1", sig), "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureCommandMismatch) {
			t.Fatalf("error = %v, want %v", err, ErrViewerSignatureCommandMismatch)
		}
	})

	t.Run("unset arm in relayed command", func(t *testing.T) {
		sig := signTestStatement(t, priv, baseTestStatement(now))
		relayed := &pb.OrchestratorCommand{CommandId: "cmd-empty-arm"}
		if _, err := VerifyViewerCommand(sig, relayed, "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureCommandMismatch) {
			t.Fatalf("error = %v, want %v", err, ErrViewerSignatureCommandMismatch)
		}
		var typedNil *pb.OrchestratorCommand
		if _, err := VerifyViewerCommand(sig, typedNil, "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureCommandMismatch) {
			t.Fatalf("typed nil error = %v, want %v", err, ErrViewerSignatureCommandMismatch)
		}
		if _, err := VerifyViewerCommand(sig, nil, "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureInvalid) {
			t.Fatalf("untyped nil error = %v, want %v", err, ErrViewerSignatureInvalid)
		}
	})

	t.Run("signed command carrying command_id or viewer_signature refused", func(t *testing.T) {
		stmtWithID := baseTestStatement(now)
		stmtWithID.Command.CommandId = "cmd-1"
		sigID := signTestStatement(t, priv, stmtWithID)
		if _, err := VerifyViewerCommand(sigID, baseTestRelayed("cmd-1", sigID), "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureCommandMismatch) {
			t.Fatalf("signed command_id error = %v, want %v", err, ErrViewerSignatureCommandMismatch)
		}

		stmtWithSig := baseTestStatement(now)
		stmtWithSig.Command.ViewerSignature = &pb.ViewerCommandSignature{}
		sigNested := signTestStatement(t, priv, stmtWithSig)
		if _, err := VerifyViewerCommand(sigNested, baseTestRelayed("cmd-1", sigNested), "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureCommandMismatch) {
			t.Fatalf("signed viewer_signature error = %v, want %v", err, ErrViewerSignatureCommandMismatch)
		}
	})

	t.Run("missing signature variants", func(t *testing.T) {
		relayed := baseTestRelayed("cmd-1", nil)
		for _, sig := range []*ViewerCommandSignature{
			nil,
			{},
			{Statement: []byte{}, Signature: []byte{}},
		} {
			if _, err := VerifyViewerCommand(sig, relayed, "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureMissing) {
				t.Fatalf("sig %+v error = %v, want %v", sig, err, ErrViewerSignatureMissing)
			}
		}
		emptyStmtSig := &ViewerCommandSignature{Signature: make([]byte, ed25519.SignatureSize)}
		if _, err := VerifyViewerCommand(emptyStmtSig, relayed, "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureInvalid) {
			t.Fatalf("empty statement error = %v, want %v", err, ErrViewerSignatureInvalid)
		}
	})

	t.Run("unknown or invalid signing key", func(t *testing.T) {
		sig := signTestStatement(t, priv, baseTestStatement(now))
		relayed := baseTestRelayed("cmd-1", sig)
		for _, key := range []ed25519.PublicKey{nil, {}, make(ed25519.PublicKey, ed25519.PublicKeySize-1), make(ed25519.PublicKey, ed25519.PublicKeySize+1)} {
			if _, err := VerifyViewerCommand(sig, relayed, "daemon-1", key, now); !errors.Is(err, ErrViewerSignatureUnknownDevice) {
				t.Fatalf("key len %d error = %v, want %v", len(key), err, ErrViewerSignatureUnknownDevice)
			}
		}
		otherPriv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x99}, ed25519.SeedSize))
		otherPub, ok := otherPriv.Public().(ed25519.PublicKey)
		if !ok {
			t.Fatal("other public key is not ed25519.PublicKey")
		}
		if _, err := VerifyViewerCommand(sig, relayed, "daemon-1", otherPub, now); !errors.Is(err, ErrViewerSignatureInvalid) {
			t.Fatalf("wrong key error = %v, want %v", err, ErrViewerSignatureInvalid)
		}
		shortSig := &ViewerCommandSignature{Statement: sig.Statement, Signature: sig.Signature[:ed25519.SignatureSize-1]}
		if _, err := VerifyViewerCommand(shortSig, relayed, "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureInvalid) {
			t.Fatalf("short signature error = %v, want %v", err, ErrViewerSignatureInvalid)
		}
	})

	t.Run("window boundaries", func(t *testing.T) {
		cases := []struct {
			name    string
			issued  time.Time
			wantErr error
		}{
			{"exact_max_age", now.Add(-ViewerCommandMaxAge), nil},
			{"past_max_age_1ns", now.Add(-ViewerCommandMaxAge - time.Nanosecond), ErrViewerSignatureExpired},
			{"exact_max_future", now.Add(ViewerCommandMaxFutureSkew), nil},
			{"past_max_future_1ns", now.Add(ViewerCommandMaxFutureSkew + time.Nanosecond), ErrViewerSignatureExpired},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				sig := signTestStatement(t, priv, baseTestStatement(tc.issued))
				_, err := VerifyViewerCommand(sig, baseTestRelayed("cmd-1", sig), "daemon-1", pub, now)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("error = %v, want %v", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("empty viewer_device_id and empty ownDaemonID", func(t *testing.T) {
		stmtNoDevice := baseTestStatement(now)
		stmtNoDevice.ViewerDeviceId = ""
		sigNoDevice := signTestStatement(t, priv, stmtNoDevice)
		if _, err := VerifyViewerCommand(sigNoDevice, baseTestRelayed("cmd-1", sigNoDevice), "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureUnknownDevice) {
			t.Fatalf("empty viewer_device_id error = %v, want %v", err, ErrViewerSignatureUnknownDevice)
		}

		sig := signTestStatement(t, priv, baseTestStatement(now))
		if _, err := VerifyViewerCommand(sig, baseTestRelayed("cmd-1", sig), "", pub, now); !errors.Is(err, ErrViewerSignatureWrongDaemon) {
			t.Fatalf("empty ownDaemonID error = %v, want %v", err, ErrViewerSignatureWrongDaemon)
		}
	})

	t.Run("nonce lengths", func(t *testing.T) {
		for _, n := range []int{0, 15, 17} {
			stmt := baseTestStatement(now)
			stmt.Nonce = bytes.Repeat([]byte{0x01}, n)
			sig := signTestStatement(t, priv, stmt)
			if _, err := VerifyViewerCommand(sig, baseTestRelayed("cmd-1", sig), "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureInvalid) {
				t.Fatalf("nonce len %d error = %v, want %v", n, err, ErrViewerSignatureInvalid)
			}
		}
	})

	t.Run("malformed wire bytes and unknown fields", func(t *testing.T) {
		relayed := baseTestRelayed("cmd-1", nil)
		stmtNoTime := baseTestStatement(now)
		stmtNoTime.IssuedAt = nil
		if _, err := VerifyViewerCommand(signTestStatement(t, priv, stmtNoTime), relayed, "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureInvalid) {
			t.Fatalf("missing issued_at error = %v, want %v", err, ErrViewerSignatureInvalid)
		}
		stmtBadNanos := baseTestStatement(now)
		stmtBadNanos.IssuedAt = &timestamppb.Timestamp{Seconds: now.Unix(), Nanos: 1_000_000_000}
		if _, err := VerifyViewerCommand(signTestStatement(t, priv, stmtBadNanos), relayed, "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureInvalid) {
			t.Fatalf("invalid nanos error = %v, want %v", err, ErrViewerSignatureInvalid)
		}
		if _, err := VerifyViewerCommand(signTestRawStatement(priv, []byte{0xff, 0xff}), relayed, "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureInvalid) {
			t.Fatalf("malformed wire error = %v, want %v", err, ErrViewerSignatureInvalid)
		}
		badUTF8 := protowire.AppendTag(nil, 1, protowire.BytesType)
		badUTF8 = protowire.AppendBytes(badUTF8, []byte{0xff, 0xfe})
		if _, err := VerifyViewerCommand(signTestRawStatement(priv, badUTF8), relayed, "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureInvalid) {
			t.Fatalf("invalid utf8 error = %v, want %v", err, ErrViewerSignatureInvalid)
		}
		badWireType := protowire.AppendTag(nil, 3, protowire.VarintType)
		badWireType = protowire.AppendVarint(badWireType, 42)
		if _, err := VerifyViewerCommand(signTestRawStatement(priv, badWireType), relayed, "daemon-1", pub, now); !errors.Is(err, ErrViewerSignatureInvalid) {
			t.Fatalf("wrong wire type error = %v, want %v", err, ErrViewerSignatureInvalid)
		}
		validRaw, err := (proto.MarshalOptions{Deterministic: true}).Marshal(baseTestStatement(now))
		if err != nil {
			t.Fatal(err)
		}
		withUnknown := protowire.AppendTag(bytes.Clone(validRaw), 99, protowire.VarintType)
		withUnknown = protowire.AppendVarint(withUnknown, 12345)
		if _, err := VerifyViewerCommand(signTestRawStatement(priv, withUnknown), relayed, "daemon-1", pub, now); err != nil {
			t.Fatalf("unknown field should be skipped, got error: %v", err)
		}
	})
}

func TestViewerCommandPeekDeviceID(t *testing.T) {
	now := time.Unix(1764460800, 0).UTC()
	validRaw, err := (proto.MarshalOptions{Deterministic: true}).Marshal(baseTestStatement(now))
	if err != nil {
		t.Fatal(err)
	}
	id, err := PeekViewerDeviceID(validRaw)
	if err != nil || id != "viewer-1" {
		t.Fatalf("PeekViewerDeviceID(valid) = (%q, %v), want (viewer-1, nil)", id, err)
	}

	for _, raw := range [][]byte{nil, {}} {
		if _, err := PeekViewerDeviceID(raw); !errors.Is(err, ErrViewerSignatureUnknownDevice) {
			t.Fatalf("PeekViewerDeviceID(empty) error = %v, want %v", err, ErrViewerSignatureUnknownDevice)
		}
	}
	noDevice := baseTestStatement(now)
	noDevice.ViewerDeviceId = ""
	noDeviceRaw, err := (proto.MarshalOptions{Deterministic: true}).Marshal(noDevice)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PeekViewerDeviceID(noDeviceRaw); !errors.Is(err, ErrViewerSignatureUnknownDevice) {
		t.Fatalf("PeekViewerDeviceID(no device) error = %v, want %v", err, ErrViewerSignatureUnknownDevice)
	}

	if _, err := PeekViewerDeviceID([]byte{0xff, 0xff}); !errors.Is(err, ErrViewerSignatureInvalid) {
		t.Fatalf("corrupt tag error = %v, want %v", err, ErrViewerSignatureInvalid)
	}
	wrongType := protowire.AppendTag(nil, 2, protowire.VarintType)
	wrongType = protowire.AppendVarint(wrongType, 1)
	if _, err := PeekViewerDeviceID(wrongType); !errors.Is(err, ErrViewerSignatureInvalid) {
		t.Fatalf("wrong wire type error = %v, want %v", err, ErrViewerSignatureInvalid)
	}
	badUTF8 := protowire.AppendTag(nil, 2, protowire.BytesType)
	badUTF8 = protowire.AppendBytes(badUTF8, []byte{0x80, 0xff})
	if _, err := PeekViewerDeviceID(badUTF8); !errors.Is(err, ErrViewerSignatureInvalid) {
		t.Fatalf("invalid utf8 error = %v, want %v", err, ErrViewerSignatureInvalid)
	}
	trailingCorrupt := append(bytes.Clone(validRaw), 0x80)
	if _, err := PeekViewerDeviceID(trailingCorrupt); !errors.Is(err, ErrViewerSignatureInvalid) {
		t.Fatalf("trailing corrupt error = %v, want %v", err, ErrViewerSignatureInvalid)
	}
}
