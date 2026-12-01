package upstream

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"time"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
)

var ErrViewerCommandReplay = errors.New("viewer command signature: replayed nonce")

type ViewerCommandApprovalReader interface {
	Get(ctx context.Context, id string) (*domain.ViewerDeviceApproval, error)
}

type ViewerCommandNonceRecorder interface {
	Record(ctx context.Context, viewerDeviceID string, nonce []byte, expiresAt, now time.Time) (bool, error)
}

type ViewerCommandVerifier struct {
	approvals ViewerCommandApprovalReader
	nonces    ViewerCommandNonceRecorder
	daemonID  string
	clock     Clock
}

func NewViewerCommandVerifier(
	approvals ViewerCommandApprovalReader,
	nonces ViewerCommandNonceRecorder,
	daemonID string,
	clock Clock,
) *ViewerCommandVerifier {
	if clock == nil {
		clock = realClock{}
	}
	return &ViewerCommandVerifier{
		approvals: approvals,
		nonces:    nonces,
		daemonID:  daemonID,
		clock:     clock,
	}
}

// VerifiedViewerCommand is a command a locally approved viewer device signed.
type VerifiedViewerCommand struct {
	Statement *streamseal.ViewerCommandStatement
	Approval  *domain.ViewerDeviceApproval
}

func (v *ViewerCommandVerifier) Verify(ctx context.Context, cmd *pb.OrchestratorCommand) error {
	_, err := v.Authorize(ctx, cmd)
	return err
}

// Authorize verifies cmd's viewer signature, consumes its nonce and returns the
// signed statement with the approval of the device that signed it.
func (v *ViewerCommandVerifier) Authorize(ctx context.Context, cmd *pb.OrchestratorCommand) (VerifiedViewerCommand, error) {
	approval, stmt, err := v.authorize(ctx, cmd)
	return VerifiedViewerCommand{Statement: stmt, Approval: approval}, err
}

func (v *ViewerCommandVerifier) authorize(ctx context.Context, cmd *pb.OrchestratorCommand) (*domain.ViewerDeviceApproval, *streamseal.ViewerCommandStatement, error) {
	if cmd == nil || cmd.GetViewerSignature() == nil {
		return nil, nil, streamseal.ErrViewerSignatureMissing
	}
	sig := &streamseal.ViewerCommandSignature{
		Statement: cmd.GetViewerSignature().GetStatement(),
		Signature: cmd.GetViewerSignature().GetSignature(),
	}
	if len(sig.Statement) == 0 && len(sig.Signature) == 0 {
		return nil, nil, streamseal.ErrViewerSignatureMissing
	}
	if len(sig.Statement) == 0 {
		return nil, nil, streamseal.ErrViewerSignatureInvalid
	}
	if v == nil || v.approvals == nil || v.nonces == nil || v.daemonID == "" {
		return nil, nil, errors.New("viewer command verifier is not configured")
	}

	deviceID, err := streamseal.PeekViewerDeviceID(sig.Statement)
	if err != nil {
		return nil, nil, err
	}

	approval, err := v.approvals.Get(ctx, deviceID)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && approval == nil) {
		return nil, nil, streamseal.ErrViewerSignatureUnknownDevice
	}
	if err != nil {
		return nil, nil, fmt.Errorf("lookup viewer device approval: %w", err)
	}
	if len(approval.SigningPublicKey) != ed25519.PublicKeySize {
		return nil, nil, streamseal.ErrViewerSignatureUnknownDevice
	}

	clock := v.clock
	if clock == nil {
		clock = realClock{}
	}
	now := clock.Now().UTC()

	stmt, err := streamseal.VerifyViewerCommand(sig, cmd, v.daemonID, approval.SigningPublicKey, now)
	if err != nil {
		return nil, nil, err
	}

	expiresAt := stmt.IssuedAt.Add(streamseal.ViewerCommandMaxAge + streamseal.ViewerCommandMaxFutureSkew)
	recorded, err := v.nonces.Record(ctx, stmt.ViewerDeviceID, stmt.Nonce, expiresAt, now)
	if err != nil {
		return nil, nil, fmt.Errorf("record viewer command nonce: %w", err)
	}
	if !recorded {
		return nil, nil, ErrViewerCommandReplay
	}
	return approval, stmt, nil
}
