package cloudrpc

import (
	"context"
	"errors"
	"sync"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
)

const cannotSealTarget = "this machine"

var (
	errNoKeySource       = errors.New("no content key cache or local daemon sealer is installed")
	errDaemonUnavailable = errors.New("local daemon cannot seal for this device; start it with 'boss daemon start'")
	errUnsigned          = errors.New("local daemon could not sign the sealed request")
)

type cannotSealError struct{ cause error }

func (*cannotSealError) Error() string {
	return daemoncaps.DeviceVerificationRequiredText(cannotSealTarget)
}

func (e *cannotSealError) Unwrap() error { return e.cause }

func errCannotSeal(cause error) error {
	return connect.NewError(connect.CodeFailedPrecondition, &cannotSealError{cause: cause})
}

func surfaceCannotSeal(err error) error {
	var refusal *cannotSealError
	if errors.As(err, &refusal) {
		return errCannotSeal(refusal.cause)
	}
	return err
}

func daemonCannotSeal(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return err
	}
	switch connect.CodeOf(err) {
	case connect.CodeUnavailable, connect.CodeUnimplemented, connect.CodeDeadlineExceeded:
		return errCannotSeal(errors.Join(errDaemonUnavailable, err))
	default:
		return err
	}
}

// CloseRequest does nothing once the stream's first send was refused: closing
// the request would open the HTTP call and reach the orchestrator anyway.
func (c *sealedClientConn) CloseRequest() error {
	if c.refused {
		return nil
	}
	return c.StreamingClientConn.CloseRequest()
}

// CloseResponse does nothing for a refused stream, which has no response to
// wait for.
func (c *sealedClientConn) CloseResponse() error {
	if c.refused {
		return nil
	}
	return c.StreamingClientConn.CloseResponse()
}

var sealedRequestProcedures = sync.OnceValue(func() map[string]bool {
	service := pb.File_bossanova_v1_orchestrator_proto.Services().ByName("OrchestratorService")
	sealed := make(map[string]bool)
	for i := 0; i < service.Methods().Len(); i++ {
		m := service.Methods().Get(i)
		if _, ok := sealedRequestIdentities[m.Input().FullName()]; ok {
			sealed["/"+string(service.FullName())+"/"+string(m.Name())] = true
		}
	}
	return sealed
})
