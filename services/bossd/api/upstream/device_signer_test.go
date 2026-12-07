package upstream

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/devicesig"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
)

type signingTransportProbe struct {
	roundTrip func(*http.Request) (*http.Response, error)
	redials   int
}

func (p *signingTransportProbe) RoundTrip(r *http.Request) (*http.Response, error) {
	return p.roundTrip(r)
}
func (p *signingTransportProbe) Redial() { p.redials++ }

type unreadableSigningBody struct{ t *testing.T }

func (b unreadableSigningBody) Read([]byte) (int, error) {
	b.t.Fatal("streaming body was read before transport")
	return 0, io.EOF
}
func (b unreadableSigningBody) Close() error { return nil }

func TestDeviceSigner(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id, err := deviceroster.DeviceID(pub)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path, origin, basePath string
		stream, unsigned             bool
	}{
		{name: "unary", path: bossanovav1connect.OrchestratorServiceRegisterDaemonProcedure},
		{name: "query", path: bossanovav1connect.OrchestratorServiceRegisterDaemonProcedure + "?message=value"},
		{name: "daemon stream", path: bossanovav1connect.OrchestratorServiceDaemonStreamProcedure, stream: true},
		{name: "terminal stream", path: bossanovav1connect.OrchestratorServiceTerminalStreamProcedure, stream: true},
		{name: "prefixed unary", basePath: "/grpc", path: bossanovav1connect.OrchestratorServiceRegisterDaemonProcedure},
		{name: "prefixed query", basePath: "/grpc", path: bossanovav1connect.OrchestratorServiceRegisterDaemonProcedure + "?message=value"},
		{name: "prefixed daemon stream", basePath: "/grpc", path: bossanovav1connect.OrchestratorServiceDaemonStreamProcedure, stream: true},
		{name: "prefixed terminal stream", basePath: "/grpc/", path: bossanovav1connect.OrchestratorServiceTerminalStreamProcedure, stream: true},
		{name: "other origin", path: "/unary", origin: "https://other.test", unsigned: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origin := tc.origin
			if origin == "" {
				origin = "https://cloud.test"
			}
			req, err := http.NewRequest("POST", origin+strings.TrimRight(tc.basePath, "/")+tc.path, strings.NewReader("payload"))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer bearer")
			if tc.stream {
				req.Body = unreadableSigningBody{t}
			}
			var nonces []string
			probe := &signingTransportProbe{roundTrip: func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Authorization") != "Bearer bearer" {
					t.Fatal("bearer lost")
				}
				if tc.unsigned {
					if r.Header.Get(devicesig.HeaderDeviceID) != "" {
						t.Fatal("signed foreign origin")
					}
					return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
				}
				gotID, at, nonce, sig, err := devicesig.ParseHeaders(r.Header)
				if err != nil {
					t.Fatal(err)
				}
				if gotID != id {
					t.Fatalf("device=%s want %s", gotID, id)
				}
				nonces = append(nonces, string(nonce))
				statement := devicesig.Request{Origin: "https://cloud.test", Method: "POST", Procedure: tc.path, DeviceID: id, SignedAt: at, Nonce: nonce}
				if !tc.stream {
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Fatal(err)
					}
					if string(body) != "payload" {
						t.Fatalf("body=%q", body)
					}
					hash := sha256.Sum256(body)
					statement.BodySHA256 = hash[:]
				}
				if err := devicesig.Verify(pub, statement, sig, time.Now()); err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
			}}
			signer, err := NewDeviceSigningTransport("https://cloud.test:443"+tc.basePath, key, probe)
			if err != nil {
				t.Fatal(err)
			}
			response, err := signer.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = response.Body.Close()
			if !tc.unsigned && req.Header.Get(devicesig.HeaderDeviceID) != "" {
				t.Fatal("mutated caller headers")
			}
			if tc.stream {
				response, err := signer.RoundTrip(req)
				if err != nil {
					t.Fatal(err)
				}
				_ = response.Body.Close()
				if nonces[0] == nonces[1] {
					t.Fatal("redial reused nonce")
				}
			}
			signer.Redial()
			if probe.redials != 1 {
				t.Fatal("redial did not reach connection pool")
			}
		})
	}
}
