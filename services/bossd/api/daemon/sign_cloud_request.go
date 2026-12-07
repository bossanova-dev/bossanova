package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/devicesig"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// CloudRequestSigner holds the daemon's cloud identity without exposing its key.
type CloudRequestSigner struct {
	origin   string
	deviceID string
	key      ed25519.PrivateKey
}

// NewCloudRequestSigner binds the local signing RPC to the configured cloud.
func NewCloudRequestSigner(cloudURL string, key ed25519.PrivateKey) (*CloudRequestSigner, error) {
	if len(key) == 0 {
		return nil, nil
	}
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("cloud signing requires an Ed25519 identity")
	}
	parsed, err := url.Parse(cloudURL)
	if err != nil {
		return nil, err
	}
	origin, err := devicesig.CanonicalOrigin(parsed.Scheme + "://" + parsed.Host)
	if err != nil {
		return nil, err
	}
	id, err := deviceroster.DeviceID(ed25519.PublicKey(key[ed25519.SeedSize:]))
	if err != nil {
		return nil, err
	}
	return &CloudRequestSigner{origin: origin, deviceID: id, key: append(ed25519.PrivateKey(nil), key...)}, nil
}

// SignCloudRequest admits the same local callers as ordinary socket RPCs. The
// origin, timestamp and nonce are daemon-owned, even before roster enrollment.
func (s *Server) SignCloudRequest(_ context.Context, req *connect.Request[pb.SignCloudRequestRequest]) (*connect.Response[pb.SignCloudRequestResponse], error) {
	signer := s.cloudRequestSigner
	if signer == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("cloud request signing is not configured"))
	}
	r := req.Msg
	if r.Method == "" || !strings.HasPrefix(r.Procedure, "/") || strings.ContainsAny(r.Procedure, "\r\n#") {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("an HTTP method and cloud procedure are required"))
	}
	if _, err := http.NewRequest(r.Method, signer.origin+r.Procedure, nil); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid HTTP method or cloud procedure"))
	}
	path, _, _ := strings.Cut(r.Procedure, "?")
	if len(r.BodySha256) != sha256.Size && (len(r.BodySha256) != 0 || !cloudStreamingProcedure(path)) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a SHA-256 body digest is required for unary procedures"))
	}
	statement := devicesig.Request{Origin: signer.origin, Method: r.Method, Procedure: r.Procedure, BodySHA256: r.BodySha256, DeviceID: signer.deviceID, SignedAt: time.Now().Unix(), Nonce: make([]byte, devicesig.NonceSize)}
	if _, err := rand.Read(statement.Nonce); err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("cannot create signing nonce"))
	}
	return connect.NewResponse(&pb.SignCloudRequestResponse{Origin: signer.origin, DeviceId: signer.deviceID, SignedAtUnix: statement.SignedAt, Nonce: statement.Nonce, Signature: devicesig.Sign(signer.key, statement)}), nil
}

func cloudStreamingProcedure(path string) bool {
	service := pb.File_bossanova_v1_orchestrator_proto.Services().ByName("OrchestratorService")
	prefix := "/" + string(service.FullName()) + "/"
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	m := service.Methods().ByName(protoreflect.Name(strings.TrimPrefix(path, prefix)))
	return m != nil && (m.IsStreamingClient() || m.IsStreamingServer())
}
