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

func (v *ViewerCommandVerifier) Verify(ctx context.Context, cmd *pb.OrchestratorCommand) error {
	if cmd == nil || cmd.GetViewerSignature() == nil {
		return streamseal.ErrViewerSignatureMissing
	}
	sig := &streamseal.ViewerCommandSignature{
		Statement: cmd.GetViewerSignature().GetStatement(),
		Signature: cmd.GetViewerSignature().GetSignature(),
	}
	if len(sig.Statement) == 0 && len(sig.Signature) == 0 {
		return streamseal.ErrViewerSignatureMissing
	}
	if len(sig.Statement) == 0 {
		return streamseal.ErrViewerSignatureInvalid
	}
	if v == nil || v.approvals == nil || v.nonces == nil || v.daemonID == "" {
		return errors.New("viewer command verifier is not configured")
	}

	deviceID, err := streamseal.PeekViewerDeviceID(sig.Statement)
	if err != nil {
		return err
	}

	approval, err := v.approvals.Get(ctx, deviceID)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && approval == nil) {
		return streamseal.ErrViewerSignatureUnknownDevice
	}
	if err != nil {
		return fmt.Errorf("lookup viewer device approval: %w", err)
	}
	if len(approval.SigningPublicKey) != ed25519.PublicKeySize {
		return streamseal.ErrViewerSignatureUnknownDevice
	}

	clock := v.clock
	if clock == nil {
		clock = realClock{}
	}
	now := clock.Now().UTC()

	stmt, err := streamseal.VerifyViewerCommand(sig, cmd, v.daemonID, approval.SigningPublicKey, now)
	if err != nil {
		return err
	}

	expiresAt := stmt.IssuedAt.Add(streamseal.ViewerCommandMaxAge + streamseal.ViewerCommandMaxFutureSkew)
	recorded, err := v.nonces.Record(ctx, stmt.ViewerDeviceID, stmt.Nonce, expiresAt, now)
	if err != nil {
		return fmt.Errorf("record viewer command nonce: %w", err)
	}
	if !recorded {
		return ErrViewerCommandReplay
	}
	return nil
}
