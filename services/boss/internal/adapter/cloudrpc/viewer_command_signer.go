package cloudrpc

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"sync/atomic"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/devicesig"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/protobuf/proto"
)

const (
	viewerCommandHeader          = "Bossanova-Viewer-Command"
	maxViewerCommandHeaderBytes  = 64 << 10
	viewerCommandTooLargeMessage = "this message is too large to sign for a machine that requires encryption; shorten it"
)

type localViewerCommandSigner interface {
	SignViewerCommand(context.Context, *pb.SignViewerCommandRequest) (*pb.SignViewerCommandResponse, error)
}

type lazyViewerCommandSigner struct {
	dial func() localViewerCommandSigner
}

func (l *lazyViewerCommandSigner) SignViewerCommand(ctx context.Context, req *pb.SignViewerCommandRequest) (*pb.SignViewerCommandResponse, error) {
	client := l.dial()
	if client == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("local daemon unavailable"))
	}
	return client.SignViewerCommand(ctx, req)
}

type viewerCommandSigner struct {
	targets *sealedInterceptor
	origin  string
	signer  atomic.Pointer[localViewerCommandSigner]
}

// newViewerCommandSigner binds signing to cloudURL's origin. A URL with no
// canonical origin leaves every request unsigned.
func newViewerCommandSigner(targets *sealedInterceptor, cloudURL string) *viewerCommandSigner {
	v := &viewerCommandSigner{targets: targets}
	if parsed, err := url.Parse(cloudURL); err == nil {
		v.origin, _ = devicesig.CanonicalOrigin(parsed.Scheme + "://" + parsed.Host)
	}
	return v
}

func (c *RemoteClient) useViewerCommandSigner(signer localViewerCommandSigner) {
	if signer == nil {
		c.viewerSigner.signer.Store(nil)
		return
	}
	c.viewerSigner.signer.Store(&signer)
	if c.rpc != nil {
		c.sealed.useSessionClient(c.rpc)
	}
}

func (v *viewerCommandSigner) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, request connect.AnyRequest) (connect.AnyResponse, error) {
		signerPtr := v.signer.Load()
		if signerPtr == nil || request == nil || v.origin == "" {
			return next(ctx, request)
		}
		decision, ok := viewerCommandDecisions[request.Spec().Procedure]
		if !ok || decision.builder == nil {
			return next(ctx, request)
		}
		msg, ok := request.Any().(proto.Message)
		if !ok {
			return next(ctx, request)
		}
		cmd, ok := decision.builder(msg)
		if !ok || cmd == nil {
			return next(ctx, request)
		}
		lookupCtx, lookup := withViewerLookupError(ctx)
		pairs := v.targets.resolveViewerPairs(lookupCtx, decision, msg, cmd)
		if len(pairs) == 0 {
			if err := v.unresolvedRefusal(ctx, *signerPtr, decision, msg, cmd, lookup); err != nil {
				return nil, err
			}
			return next(ctx, request)
		}
		if len(pairs) > maxViewerCommandSignatures {
			return nil, errTooManyViewerTargets()
		}
		headerValue, err := signViewerCommandHeader(ctx, *signerPtr, v.origin, pairs)
		if err != nil {
			return nil, err
		}
		if headerValue != "" {
			setResolvedCronDaemonID(msg, pairs[0].target.daemonID)
			request.Header().Set(viewerCommandHeader, headerValue)
		}
		return next(ctx, request)
	}
}

type viewerLookupErrorKey struct{}

// viewerLookupError keeps the first target-lookup RPC failure of one signing
// attempt, so an unresolved control call reports it instead of a device
// verification refusal. NotFound means the lookup found no daemon, which
// stays a device verification refusal.
type viewerLookupError struct{ err error }

// withViewerLookupError reuses a recorder already on ctx, so a lookup RPC that
// passes through this interceptor again reports into the outer attempt.
func withViewerLookupError(ctx context.Context) (context.Context, *viewerLookupError) {
	if rec, ok := ctx.Value(viewerLookupErrorKey{}).(*viewerLookupError); ok {
		return ctx, rec
	}
	rec := &viewerLookupError{}
	return context.WithValue(ctx, viewerLookupErrorKey{}, rec), rec
}

func noteViewerLookupError(ctx context.Context, err error) {
	if rec, ok := ctx.Value(viewerLookupErrorKey{}).(*viewerLookupError); ok && rec.err == nil && err != nil && connect.CodeOf(err) != connect.CodeNotFound {
		rec.err = err
	}
}

// unresolvedRefusal is the error for a call whose target did not resolve, or
// nil to send it unsigned.
func (v *viewerCommandSigner) unresolvedRefusal(ctx context.Context, signer localViewerCommandSigner, decision viewerCommandDecision, msg proto.Message, cmd *pb.OrchestratorCommand, lookup *viewerLookupError) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !decision.refuseUnresolved || isUnaddressedRequest(msg) {
		return nil
	}
	if signsForOtherOrigin(ctx, signer, v.origin, cmd) {
		return nil
	}
	if lookup.err != nil {
		return lookup.err
	}
	return deviceVerificationRequiredError("")
}

func (*viewerCommandSigner) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (*viewerCommandSigner) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

func signViewerCommandHeader(ctx context.Context, signer localViewerCommandSigner, origin string, pairs []viewerSignaturePair) (string, error) {
	tokens := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		token, err := signViewerCommandToken(ctx, signer, origin, pair)
		if err != nil || token == "" {
			return "", err
		}
		tokens = append(tokens, token)
	}
	header := strings.Join(tokens, ",")
	if len(header) > maxViewerCommandHeaderBytes {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New(viewerCommandTooLargeMessage))
	}
	return header, nil
}

func signViewerCommandToken(ctx context.Context, signer localViewerCommandSigner, origin string, pair viewerSignaturePair) (string, error) {
	target := pair.target
	cmdBytes, err := proto.Marshal(pair.cmd)
	if err != nil {
		return "", connect.NewError(connect.CodeInternal, err)
	}
	signCtx, cancel := context.WithTimeout(ctx, daemonOpenTimeout)
	defer cancel()
	resp, err := signer.SignViewerCommand(signCtx, &pb.SignViewerCommandRequest{
		DaemonId:    target.daemonID,
		Command:     cmdBytes,
		CloudOrigin: origin,
	})
	if err != nil {
		if ctx.Err() != nil {
			if errors.Is(err, ctx.Err()) {
				return "", err
			}
			return "", ctx.Err()
		}
		if isViewerOriginMismatch(err) {
			return "", nil
		}
		if isViewerSigningRefusal(err) {
			return "", deviceVerificationRequiredError(target.displayHost())
		}
		return "", err
	}
	if resp == nil || len(resp.GetStatement()) == 0 || len(resp.GetSignature()) == 0 {
		return "", deviceVerificationRequiredError(target.displayHost())
	}
	wire, err := proto.Marshal(&pb.ViewerCommandSignature{
		Statement: resp.GetStatement(),
		Signature: resp.GetSignature(),
	})
	if err != nil {
		return "", connect.NewError(connect.CodeInternal, err)
	}
	return base64.RawURLEncoding.EncodeToString(wire), nil
}

// originProbeDaemonID names no real daemon: the probe only learns whether the
// local daemon signs for origin, and its signature is discarded.
const originProbeDaemonID = "origin-probe"

// signsForOtherOrigin reports whether the local daemon signs only for another
// cloud. An unresolved call to that cloud then goes out unsigned, as a
// resolved one does, instead of being refused here.
func signsForOtherOrigin(ctx context.Context, signer localViewerCommandSigner, origin string, cmd *pb.OrchestratorCommand) bool {
	cmdBytes, err := proto.Marshal(cmd)
	if err != nil {
		return false
	}
	signCtx, cancel := context.WithTimeout(ctx, daemonOpenTimeout)
	defer cancel()
	_, err = signer.SignViewerCommand(signCtx, &pb.SignViewerCommandRequest{
		DaemonId:    originProbeDaemonID,
		Command:     cmdBytes,
		CloudOrigin: origin,
	})
	return isViewerOriginMismatch(err)
}

func isViewerOriginMismatch(err error) bool {
	var source *connect.Error
	if !errors.As(err, &source) || source.Code() != connect.CodeFailedPrecondition {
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

func isViewerSigningRefusal(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	switch connect.CodeOf(err) {
	case connect.CodeUnavailable, connect.CodeUnimplemented, connect.CodeDeadlineExceeded, connect.CodeFailedPrecondition:
		return true
	default:
		return false
	}
}

func isUnaddressedRequest(msg proto.Message) bool {
	switch req := msg.(type) {
	case *pb.ProxyCreateSessionLabelRequest:
		return strings.TrimSpace(req.GetDaemonId()) == ""
	case *pb.ProxyUpdateSessionLabelRequest:
		return strings.TrimSpace(req.GetDaemonId()) == ""
	case *pb.ProxyDeleteSessionLabelRequest:
		return strings.TrimSpace(req.GetDaemonId()) == ""
	case *pb.ProxyDeleteNoteRequest:
		return strings.TrimSpace(req.GetRepoId()) == ""
	default:
		return false
	}
}

func deviceVerificationRequiredError(hostname string) error {
	if hostname == "" {
		hostname = cannotSealTarget
	}
	return connect.NewError(connect.CodeFailedPrecondition, errors.New(daemoncaps.DeviceVerificationRequiredText(hostname)))
}
