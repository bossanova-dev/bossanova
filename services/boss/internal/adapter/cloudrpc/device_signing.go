package cloudrpc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"connectrpc.com/connect"
	"github.com/recurser/boss/internal/adapter/daemonrpc"
	"github.com/recurser/bossalib/contract/cloud/devicesig"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

const deviceSigningReadMaxBytes = 32 << 20

type cloudRequestSigner interface {
	SignCloudRequest(context.Context, *pb.SignCloudRequestRequest) (*pb.SignCloudRequestResponse, error)
}

// DeviceSigningTransport asks the local daemon to sign requests for its cloud.
type DeviceSigningTransport struct {
	base     http.RoundTripper
	signer   cloudRequestSigner
	basePath string
}

// NewDeviceSigningTransport retains the caller's connection pool and bearer auth.
func NewDeviceSigningTransport(cloudURL string, signer cloudRequestSigner, base http.RoundTripper) *DeviceSigningTransport {
	if base == nil {
		base = http.DefaultTransport
	}
	parsed, _ := url.Parse(cloudURL)
	var basePath string
	if parsed != nil {
		basePath = strings.TrimRight(parsed.EscapedPath(), "/")
	}
	return &DeviceSigningTransport{base: base, signer: signer, basePath: basePath}
}

// LocalDeviceSigningTransport uses the daemon selected by this CLI's profile.
// Failure to resolve or reach that daemon keeps a cloud request unsigned, and
// refuses one that carries a sealed body.
func LocalDeviceSigningTransport(cloudURL string) *DeviceSigningTransport {
	socket, err := daemonrpc.DefaultSocketPath()
	if err != nil {
		return NewDeviceSigningTransport(cloudURL, nil, nil)
	}
	return NewDeviceSigningTransport(cloudURL, daemonrpc.NewLocal(socket), nil)
}

var cloudStreamingProcedures = sync.OnceValue(func() map[string]bool {
	service := pb.File_bossanova_v1_orchestrator_proto.Services().ByName("OrchestratorService")
	streams := make(map[string]bool)
	for i := 0; i < service.Methods().Len(); i++ {
		m := service.Methods().Get(i)
		if m.IsStreamingClient() || m.IsStreamingServer() {
			streams["/"+string(service.FullName())+"/"+string(m.Name())] = true
		}
	}
	return streams
})

// RoundTrip binds the exact unary bytes and leaves streaming bodies unread.
func (t *DeviceSigningTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	signed := req.Clone(req.Context())
	for _, name := range []string{devicesig.HeaderDeviceID, devicesig.HeaderSignedAt, devicesig.HeaderNonce, devicesig.HeaderSignature} {
		signed.Header.Del(name)
	}
	if err := t.signOrRefuse(req, signed); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(signed)
}

func (t *DeviceSigningTransport) signOrRefuse(req, signed *http.Request) error {
	procedure := req.URL.EscapedPath()
	if strings.HasPrefix(procedure, t.basePath+"/") {
		procedure = strings.TrimPrefix(procedure, t.basePath)
	}
	headers, err := t.sign(req, signed, procedure)
	if err != nil {
		return err
	}
	if headers == nil {
		if sealedRequestProcedures()[procedure] {
			return errCannotSeal(errUnsigned)
		}
		return nil
	}
	for name, values := range headers {
		signed.Header[name] = values
	}
	return nil
}

func (t *DeviceSigningTransport) sign(req, signed *http.Request, procedure string) (http.Header, error) {
	if t.signer == nil {
		return nil, nil
	}
	origin, err := devicesig.CanonicalOrigin(req.URL.Scheme + "://" + req.URL.Host)
	if err != nil {
		return nil, nil
	}
	signing := &pb.SignCloudRequestRequest{Method: req.Method, Procedure: procedure}
	if req.URL.RawQuery != "" {
		signing.Procedure += "?" + req.URL.RawQuery
	}
	if !cloudStreamingProcedures()[procedure] {
		hash, bindErr := bindUnaryBody(req, signed)
		if bindErr != nil {
			return nil, bindErr
		}
		signing.BodySha256 = hash
	}
	response, err := t.signer.SignCloudRequest(req.Context(), signing)
	if err != nil || response == nil {
		return nil, nil
	}
	daemonOrigin, err := devicesig.CanonicalOrigin(response.Origin)
	if err != nil || daemonOrigin != origin {
		return nil, nil
	}
	statement := devicesig.Request{DeviceID: response.DeviceId, SignedAt: response.SignedAtUnix, Nonce: response.Nonce}
	return devicesig.Headers(statement, response.Signature), nil
}

func bindUnaryBody(req, signed *http.Request) ([]byte, error) {
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(io.LimitReader(req.Body, deviceSigningReadMaxBytes+1))
		_ = req.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("read cloud request for signing: %w", err)
		}
	}
	if len(body) > deviceSigningReadMaxBytes {
		return nil, errors.New("cloud request exceeds device signing read limit")
	}
	signed.Body = io.NopCloser(bytes.NewReader(body))
	hash := sha256.Sum256(body)
	return hash[:], nil
}

func deviceApprovalGuidance(err error) error {
	var source *connect.Error
	if !errors.As(err, &source) {
		return err
	}
	for _, detail := range source.Details() {
		value, e := detail.Value()
		info, ok := value.(*errdetails.ErrorInfo)
		if e != nil || !ok || info.GetReason() != "DEVICE_NOT_APPROVED" || info.GetDomain() != "bossanova.dev" {
			continue
		}
		refusal := connect.NewError(source.Code(), errors.New("device approval required; start the local daemon with 'boss daemon start' and approve its device"))
		for _, d := range source.Details() {
			refusal.AddDetail(d)
		}
		return refusal
	}
	return err
}
