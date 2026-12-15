package sealtest

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"github.com/recurser/bossd/internal/deviceroster"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const harnessViewerDeviceID = "sealtest-viewer"

// harnessViewer is the locally approved browser the harness signs cloud
// commands with, so encryption-required admission admits them as it would a
// verified browser's.
type harnessViewer struct {
	key      ed25519.PrivateKey
	approval *domain.ViewerDeviceApproval

	mu     sync.Mutex
	nonces map[string]struct{}
}

func newHarnessViewer() (*harnessViewer, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("sealtest: viewer signing key: %w", err)
	}
	return &harnessViewer{
		key:      key,
		approval: &domain.ViewerDeviceApproval{ViewerDeviceID: harnessViewerDeviceID, SigningPublicKey: pub},
		nonces:   make(map[string]struct{}),
	}, nil
}

func (v *harnessViewer) Get(_ context.Context, id string) (*domain.ViewerDeviceApproval, error) {
	if id != harnessViewerDeviceID {
		return nil, domain.ErrNotFound
	}
	return v.approval, nil
}

func (v *harnessViewer) Record(_ context.Context, viewerDeviceID string, nonce []byte, _, _ time.Time) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	k := viewerDeviceID + "/" + hex.EncodeToString(nonce)
	if _, seen := v.nonces[k]; seen {
		return false, nil
	}
	v.nonces[k] = struct{}{}
	return true, nil
}

func (*harnessViewer) RequestSync()                            {}
func (*harnessViewer) RecordJoinRequest(string)                {}
func (*harnessViewer) ApprovalWait() deviceroster.ApprovalWait { return deviceroster.ApprovalWait{} }
func (*harnessViewer) HasOtherActiveDevice() bool              { return true }

func (v *harnessViewer) verifier(daemonID string) *upstream.ViewerCommandVerifier {
	return upstream.NewViewerCommandVerifier(v, v, daemonID, nil)
}

func (v *harnessViewer) sign(daemonID string, cmd *pb.OrchestratorCommand) (*pb.OrchestratorCommand, error) {
	nonce := make([]byte, streamseal.ViewerCommandNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("sealtest: viewer command nonce: %w", err)
	}
	signed := proto.CloneOf(cmd)
	signed.CommandId = ""
	signed.ViewerSignature = nil
	stmt, err := proto.Marshal(&pb.ViewerCommandStatement{
		DaemonId:       daemonID,
		ViewerDeviceId: harnessViewerDeviceID,
		Nonce:          nonce,
		IssuedAt:       timestamppb.Now(),
		Command:        signed,
	})
	if err != nil {
		return nil, fmt.Errorf("sealtest: marshal viewer command statement: %w", err)
	}
	out := proto.CloneOf(cmd)
	out.ViewerSignature = &pb.ViewerCommandSignature{
		Statement: stmt,
		Signature: ed25519.Sign(v.key, streamseal.ViewerCommandSigningInput(stmt)),
	}
	return out, nil
}

// SignCommand returns cmd signed by the harness's approved viewer device, as a
// verified browser would sign it before bosso relays it.
func (d *Daemon) SignCommand(cmd *pb.OrchestratorCommand) (*pb.OrchestratorCommand, error) {
	return d.viewer.sign(d.daemonID, cmd)
}
