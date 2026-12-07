package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/devicesig"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

func TestSignCloudRequest_DeviceRoster_AC286601(t *testing.T) {
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	signer, err := NewCloudRequestSigner("https://CLOUD.test:443/prefix", key)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Config{CloudRequestSigner: signer})
	hash := sha256.Sum256([]byte("request body"))
	unary := bossanovav1connect.OrchestratorServiceProxyListSessionsProcedure
	for _, tc := range []struct {
		name, method, procedure string
		hash                    []byte
		code                    connect.Code
	}{
		{"unary", "POST", unary, hash[:], 0},
		{"GET unary", "GET", unary, hash[:], 0},
		{"unbound unary", "POST", unary, nil, connect.CodeInvalidArgument},
		{"bad hash", "POST", unary, []byte{1}, connect.CodeInvalidArgument},
		{"unknown stream", "POST", "/unknown/stream", nil, connect.CodeInvalidArgument},
		{"query cannot disguise unary", "POST", unary + "?stream=true", nil, connect.CodeInvalidArgument},
		{"empty method", "", unary, hash[:], connect.CodeInvalidArgument},
		{"invalid procedure", "POST", "", hash[:], connect.CodeInvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := srv.SignCloudRequest(context.Background(), connect.NewRequest(&pb.SignCloudRequestRequest{Method: tc.method, Procedure: tc.procedure, BodySha256: tc.hash}))
			if tc.code != 0 {
				if connect.CodeOf(err) != tc.code {
					t.Fatalf("error = %v, want %v", err, tc.code)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			msg := resp.Msg
			if msg.Origin != "https://cloud.test" {
				t.Fatalf("origin = %q", msg.Origin)
			}
			statement := devicesig.Request{Origin: msg.Origin, Method: tc.method, Procedure: tc.procedure, BodySHA256: tc.hash, DeviceID: msg.DeviceId, SignedAt: msg.SignedAtUnix, Nonce: msg.Nonce}
			pub := key.Public().(ed25519.PublicKey)
			if err := devicesig.Verify(pub, statement, msg.Signature, time.Now()); err != nil {
				t.Fatal(err)
			}
			statement.Origin = "https://another.test"
			if err := devicesig.Verify(pub, statement, msg.Signature, time.Now()); err == nil {
				t.Fatal("signature accepted for another origin")
			}
			statement.Origin = msg.Origin
			statement.BodySHA256 = bytes.Repeat([]byte{1}, sha256.Size)
			if err := devicesig.Verify(pub, statement, msg.Signature, time.Now()); err == nil {
				t.Fatal("signature accepted for changed body")
			}
		})
	}
	service := pb.File_bossanova_v1_orchestrator_proto.Services().ByName("OrchestratorService")
	for i := 0; i < service.Methods().Len(); i++ {
		m := service.Methods().Get(i)
		if !m.IsStreamingServer() && !m.IsStreamingClient() {
			continue
		}
		path := "/" + string(service.FullName()) + "/" + string(m.Name())
		if _, err := srv.SignCloudRequest(context.Background(), connect.NewRequest(&pb.SignCloudRequestRequest{Method: "POST", Procedure: path})); err != nil {
			t.Fatalf("stream %s: %v", path, err)
		}
	}
	if _, err := New(Config{}).SignCloudRequest(context.Background(), connect.NewRequest(&pb.SignCloudRequestRequest{Method: "POST", Procedure: unary, BodySha256: hash[:]})); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("unconfigured error = %v", err)
	}
}

func TestSignCloudRequestWithoutIdentityKeepsSigningDisabled(t *testing.T) {
	signer, err := NewCloudRequestSigner("https://cloud.test", nil)
	if err != nil {
		t.Fatalf("absent identity must preserve unsigned upstream setup: %v", err)
	}
	if signer != nil {
		t.Fatal("absent identity enabled cloud signing")
	}
	srv := New(Config{CloudRequestSigner: signer})
	_, err = srv.SignCloudRequest(t.Context(), connect.NewRequest(&pb.SignCloudRequestRequest{Method: "POST", Procedure: bossanovav1connect.OrchestratorServiceProxyListSessionsProcedure}))
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("signing without an identity: %v, want unavailable", err)
	}
	if _, err := NewCloudRequestSigner("https://cloud.test", ed25519.PrivateKey{1}); err == nil {
		t.Fatal("malformed identity accepted")
	}
}
