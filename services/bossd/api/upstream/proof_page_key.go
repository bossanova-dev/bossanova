package upstream

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/proofseal"
	"github.com/recurser/bossd/internal/streamseal"
)

const (
	proofPageKeyUnavailable = "hosted proof page keys are unavailable on this daemon"
	proofPageKeyNotSigned   = "this browser is not an approved viewer device on this machine"
	noProofPageForHead      = "this daemon published no hosted proof page for that head"
)

// ProofPageKeySessions reads the pull request a session tracks.
type ProofPageKeySessions interface {
	Get(ctx context.Context, id string) (*models.Session, error)
}

// ProofPageKeyLinks reads the page link, key fragment included, that this
// daemon recorded when it published a hosted proof page.
type ProofPageKeyLinks interface {
	GetByHead(ctx context.Context, repoID string, prNumber int, headSHA string) (domain.ProofPageLink, error)
}

// ProofPageKeyConfig lets the daemon answer a signed browser request for a
// hosted proof page key. The key leaves only sealed to the requesting viewer
// device and signed by IdentityKey, so the orchestrator relaying it never
// holds the plaintext.
type ProofPageKeyConfig struct {
	IdentityKey ed25519.PrivateKey
	Sessions    ProofPageKeySessions
	Links       ProofPageKeyLinks
}

func (p ProofPageKeyConfig) isAvailable() bool {
	return len(p.IdentityKey) == ed25519.PrivateKeySize && p.Sessions != nil && p.Links != nil
}

func (c *StreamClient) dispatchGetProofPageKey(ctx context.Context, cmd *pb.OrchestratorCommand, outbound chan<- *pb.DaemonEvent) *pb.DaemonEvent {
	cmdID := cmd.GetCommandId()
	if !c.proofPageKeys.isAvailable() || c.viewerCommands == nil {
		return commandErrCode(cmdID, proofPageKeyUnavailable, pb.CommandResult_ERROR_CODE_FAILED_PRECONDITION)
	}
	return c.runAsyncCommand(ctx, outbound, func() *pb.DaemonEvent {
		result, err := c.sealProofPageKey(ctx, cmd)
		if err != nil {
			return commandErrCode(cmdID, refusalText(err), classifyCommandError(err))
		}
		return &pb.DaemonEvent{Event: &pb.DaemonEvent_Result{Result: &pb.CommandResult{
			CommandId: cmdID, Ok: true, Payload: &pb.CommandResult_GetProofPageKey{GetProofPageKey: result},
		}}}
	})
}

func (c *StreamClient) sealProofPageKey(ctx context.Context, cmd *pb.OrchestratorCommand) (*pb.GetProofPageKeyResult, error) {
	verified, err := c.viewerCommands.Authorize(ctx, cmd)
	if err != nil {
		c.logger.Info().Err(err).Str("command_id", cmd.GetCommandId()).Msg("proof page key request refused")
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(proofPageKeyNotSigned))
	}
	req := cmd.GetGetProofPageKey()
	sess, err := c.proofPageKeys.Sessions.Get(ctx, req.GetSessionId())
	if err != nil || sess == nil || sess.PRNumber == nil || *sess.PRNumber < 1 {
		return nil, connect.NewError(connect.CodeNotFound, errors.New(noProofPageForHead))
	}
	link, err := c.proofPageKeys.Links.GetByHead(ctx, sess.RepoID, *sess.PRNumber, req.GetHeadSha())
	if errors.Is(err, domain.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New(noProofPageForHead))
	}
	if err != nil {
		return nil, fmt.Errorf("read proof page link: %w", err)
	}
	key, err := proofseal.PageURLKey(link.PageURL)
	if err != nil {
		return nil, fmt.Errorf("read proof page key: %w", err)
	}
	defer clear(key)
	pc := streamseal.ProofPageKeyContext{
		DaemonID:       c.daemonID,
		ViewerDeviceID: verified.Statement.ViewerDeviceID,
		SessionID:      req.GetSessionId(),
		PRNumber:       *sess.PRNumber,
		HeadSHA:        req.GetHeadSha(),
		RequestNonce:   verified.Statement.Nonce,
	}
	sealed, err := streamseal.SealProofPageKey(verified.Approval.PublicKey, key, pc, c.proofPageKeys.IdentityKey)
	if err != nil {
		return nil, fmt.Errorf("seal proof page key: %w", err)
	}
	return &pb.GetProofPageKeyResult{Box: sealed.Box, Signature: sealed.Signature, HeadSha: req.GetHeadSha(), DaemonId: c.daemonID}, nil
}
