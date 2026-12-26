package upstream

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/devicesig"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

const deviceSigningReadMaxBytes = 32 << 20

// DeviceSigningTransport adds origin-bound possession proofs to cloud requests.
type DeviceSigningTransport struct {
	base             http.RoundTripper
	origin, deviceID string
	basePath         string
	key              ed25519.PrivateKey
}

// NewDeviceSigningTransport wraps the existing connection pool without changing its lifetime.
func NewDeviceSigningTransport(cloudURL string, key ed25519.PrivateKey, base http.RoundTripper) (*DeviceSigningTransport, error) {
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("device signing requires an Ed25519 identity key")
	}
	parsed, err := url.Parse(cloudURL)
	if err != nil {
		return nil, fmt.Errorf("device signing cloud URL: %w", err)
	}
	origin, err := devicesig.CanonicalOrigin(parsed.Scheme + "://" + parsed.Host)
	if err != nil {
		return nil, err
	}
	id, err := deviceroster.DeviceID(ed25519.PublicKey(key[ed25519.SeedSize:]))
	if err != nil {
		return nil, err
	}
	if base == nil {
		base = http.DefaultTransport
	}
	return &DeviceSigningTransport{base: base, origin: origin, deviceID: id, basePath: strings.TrimRight(parsed.EscapedPath(), "/"), key: append(ed25519.PrivateKey(nil), key...)}, nil
}

var deviceSigningStreams = sync.OnceValue(func() map[string]bool {
	service := pb.File_bossanova_v1_orchestrator_proto.Services().ByName("OrchestratorService")
	streams := make(map[string]bool)
	for j := 0; j < service.Methods().Len(); j++ {
		m := service.Methods().Get(j)
		if m.IsStreamingClient() || m.IsStreamingServer() {
			streams["/"+string(service.FullName())+"/"+string(m.Name())] = true
		}
	}
	return streams
})

// RoundTrip signs each attempt afresh; stream bodies remain untouched until the transport sends them.
func (t *DeviceSigningTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	origin, err := devicesig.CanonicalOrigin(req.URL.Scheme + "://" + req.URL.Host)
	if err != nil || origin != t.origin {
		return t.base.RoundTrip(req)
	}
	signed := req.Clone(req.Context())
	procedure := req.URL.EscapedPath()
	if strings.HasPrefix(procedure, t.basePath+"/") {
		procedure = strings.TrimPrefix(procedure, t.basePath)
	}
	statement := devicesig.Request{Origin: t.origin, Method: req.Method, Procedure: procedure, DeviceID: t.deviceID, SignedAt: time.Now().Unix(), Nonce: make([]byte, devicesig.NonceSize)}
	if req.URL.RawQuery != "" {
		statement.Procedure += "?" + req.URL.RawQuery
	}
	if !deviceSigningStreams()[procedure] {
		var body []byte
		if req.Body != nil {
			body, err = io.ReadAll(io.LimitReader(req.Body, deviceSigningReadMaxBytes+1))
			_ = req.Body.Close()
			if err != nil {
				return nil, fmt.Errorf("read cloud request for device signature: %w", err)
			}
		}
		if len(body) > deviceSigningReadMaxBytes {
			return nil, errors.New("cloud request exceeds device signing read limit")
		}
		signed.Body = io.NopCloser(bytes.NewReader(body))
		hash := sha256.Sum256(body)
		statement.BodySHA256 = hash[:]
	}
	if _, err := rand.Read(statement.Nonce); err != nil {
		return nil, fmt.Errorf("device signing nonce: %w", err)
	}
	for name, values := range devicesig.Headers(statement, devicesig.Sign(t.key, statement)) {
		signed.Header[name] = values
	}
	return t.base.RoundTrip(signed)
}

// Redial preserves the upstream reconnect path through the signing wrapper.
func (t *DeviceSigningTransport) Redial() {
	if redialer, ok := t.base.(interface{ Redial() }); ok {
		redialer.Redial()
	}
}

// CloseIdleConnections releases the underlying pool's idle connections.
func (t *DeviceSigningTransport) CloseIdleConnections() { closeTransportIdleConnections(t.base) }

// CloseConnections closes the wrapped transport's connections, busy ones too.
func (t *DeviceSigningTransport) CloseConnections() { closeTransportConnections(t.base) }
