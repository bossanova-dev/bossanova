package cloudrpc

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/devicesig"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

type cloudSigningDaemon struct {
	key         ed25519.PrivateKey
	origin      string
	unavailable bool
}

func (d cloudSigningDaemon) SignCloudRequest(_ context.Context, r *pb.SignCloudRequestRequest) (*pb.SignCloudRequestResponse, error) {
	if d.unavailable {
		return nil, errors.New("daemon unavailable")
	}
	id, _ := deviceroster.DeviceID(d.key.Public().(ed25519.PublicKey))
	statement := devicesig.Request{Origin: d.origin, Method: r.Method, Procedure: r.Procedure, BodySHA256: r.BodySha256, DeviceID: id, SignedAt: time.Now().Unix(), Nonce: make([]byte, devicesig.NonceSize)}
	return &pb.SignCloudRequestResponse{Origin: d.origin, DeviceId: id, SignedAtUnix: statement.SignedAt, Nonce: statement.Nonce, Signature: devicesig.Sign(d.key, statement)}, nil
}

type cloudSigningProbe func(*http.Request) (*http.Response, error)

func (p cloudSigningProbe) RoundTrip(r *http.Request) (*http.Response, error) { return p(r) }

type signingStreamBody struct{ t *testing.T }

func (b signingStreamBody) Read([]byte) (int, error) {
	b.t.Fatal("stream consumed before network transport")
	return 0, io.EOF
}
func (b signingStreamBody) Close() error { return nil }

func TestDeviceSigningTransport_MultiSurfaceJourneys_AC286601(t *testing.T) {
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	for _, tc := range []struct {
		name, url             string
		unavailable, unsigned bool
	}{
		{name: "matching origin", url: "https://CLOUD.test:443"},
		{name: "different origin", url: "https://other.test", unsigned: true},
		{name: "daemon unavailable", url: "https://cloud.test", unavailable: true, unsigned: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := "request body"
			probe := cloudSigningProbe(func(r *http.Request) (*http.Response, error) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatal(err)
				}
				if string(b) != original {
					t.Fatalf("body=%q", b)
				}
				if tc.unsigned {
					if r.Header.Get(devicesig.HeaderSignature) != "" {
						t.Fatal("foreign or unavailable daemon signature sent")
					}
				} else {
					id, at, nonce, sig, err := devicesig.ParseHeaders(r.Header)
					if err != nil {
						t.Fatal(err)
					}
					hash := sha256.Sum256(b)
					statement := devicesig.Request{Origin: "https://cloud.test", Method: r.Method, Procedure: strings.TrimPrefix(r.URL.EscapedPath(), "/prefix") + "?" + r.URL.RawQuery, BodySHA256: hash[:], DeviceID: id, SignedAt: at, Nonce: nonce}
					if err := devicesig.Verify(key.Public().(ed25519.PublicKey), statement, sig, time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				return &http.Response{StatusCode: 200, Body: http.NoBody, Header: make(http.Header)}, nil
			})
			transport := NewDeviceSigningTransport(tc.url+"/prefix", cloudSigningDaemon{key: key, origin: "https://cloud.test", unavailable: tc.unavailable}, probe)
			req, err := http.NewRequest("POST", tc.url+"/prefix"+bossanovav1connect.OrchestratorServiceProxyListSessionsProcedure+"?key=value", strings.NewReader(original))
			if err != nil {
				t.Fatal(err)
			}
			if tc.unsigned {
				req.Header.Set(devicesig.HeaderSignature, "stale")
			}
			resp, err := transport.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if !tc.unsigned && req.Header.Get(devicesig.HeaderSignature) != "" {
				t.Fatal("transport mutated caller headers")
			}
		})
	}
}

func TestDeviceSigningTransportStream(t *testing.T) {
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	service := pb.File_bossanova_v1_orchestrator_proto.Services().ByName("OrchestratorService")
	for i := 0; i < service.Methods().Len(); i++ {
		m := service.Methods().Get(i)
		if !m.IsStreamingClient() && !m.IsStreamingServer() {
			continue
		}
		path := "/" + string(service.FullName()) + "/" + string(m.Name())
		transport := NewDeviceSigningTransport("https://cloud.test", cloudSigningDaemon{key: key, origin: "https://cloud.test"}, cloudSigningProbe(func(r *http.Request) (*http.Response, error) {
			id, at, nonce, sig, err := devicesig.ParseHeaders(r.Header)
			if err != nil {
				t.Fatal(err)
			}
			statement := devicesig.Request{Origin: "https://cloud.test", Method: "POST", Procedure: path, DeviceID: id, SignedAt: at, Nonce: nonce}
			if err := devicesig.Verify(key.Public().(ed25519.PublicKey), statement, sig, time.Now()); err != nil {
				t.Fatal(err)
			}
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		}))
		req, err := http.NewRequest("POST", "https://cloud.test"+path, signingStreamBody{t})
		if err != nil {
			t.Fatal(err)
		}
		resp, err := transport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
}

func TestDeviceSigningTransportApprovalGuidance_RepoSettings_AC286601(t *testing.T) {
	handler := connect.NewUnaryHandler(bossanovav1connect.OrchestratorServiceProxyListSessionsProcedure, func(context.Context, *connect.Request[pb.ProxyListSessionsRequest]) (*connect.Response[pb.ProxyListSessionsResponse], error) {
		err := connect.NewError(connect.CodePermissionDenied, errors.New("device approval required"))
		detail, e := connect.NewErrorDetail(&errdetails.ErrorInfo{Reason: "DEVICE_NOT_APPROVED", Domain: "bossanova.dev"})
		if e != nil {
			t.Fatal(e)
		}
		err.AddDetail(detail)
		return nil, err
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	err := NewRemote(srv.URL, "token", nil).Ping(context.Background())
	if connect.CodeOf(err) != connect.CodePermissionDenied || !strings.Contains(err.Error(), "boss daemon start") {
		t.Fatalf("error = %v, want permission refusal with daemon guidance", err)
	}
}

func TestDeviceSigningTransportRemoteClient_Sessions_AC286601(t *testing.T) {
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	handler := connect.NewUnaryHandler(bossanovav1connect.OrchestratorServiceProxyListSessionsProcedure, func(_ context.Context, r *connect.Request[pb.ProxyListSessionsRequest]) (*connect.Response[pb.ProxyListSessionsResponse], error) {
		if r.Header().Get("Authorization") != "Bearer token" {
			t.Error("bearer header missing")
		}
		return connect.NewResponse(&pb.ProxyListSessionsResponse{}), nil
	})
	var origin string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
		r.Body = io.NopCloser(bytes.NewReader(body))
		id, at, nonce, sig, err := devicesig.ParseHeaders(r.Header)
		if err != nil {
			t.Error(err)
			w.WriteHeader(401)
			return
		}
		hash := sha256.Sum256(body)
		statement := devicesig.Request{Origin: origin, Method: r.Method, Procedure: r.URL.EscapedPath(), BodySHA256: hash[:], DeviceID: id, SignedAt: at, Nonce: nonce}
		if err := devicesig.Verify(key.Public().(ed25519.PublicKey), statement, sig, time.Now()); err != nil {
			t.Error(err)
			w.WriteHeader(401)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	origin = srv.URL
	client := NewRemote(srv.URL, "token", NewDeviceSigningTransport(srv.URL, cloudSigningDaemon{key: key, origin: origin}, nil))
	if err := client.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
}
