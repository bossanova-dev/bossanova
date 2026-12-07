package upstream

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/internal/contentkeys"
)

type ContentKeyRemote struct {
	Client bossanovav1connect.OrchestratorServiceClient
	Token  func() string
}

func (r *ContentKeyRemote) List(ctx context.Context, scope contentkeys.Scope, recipient string) ([]contentkey.WrappedKey, error) {
	var out []contentkey.WrappedKey
	token := ""
	seen := make(map[string]bool)
	for {
		req := connect.NewRequest(&pb.ListContentKeyWrapsRequest{ScopeKind: pb.ContentKeyScope(scope.Kind), ScopeId: scope.ID, RecipientDeviceId: recipient, PageToken: token})
		req.Header().Set("Authorization", "Bearer "+r.Token())
		resp, err := r.Client.ListContentKeyWraps(ctx, req)
		if err != nil {
			return nil, err
		}
		for _, w := range resp.Msg.Wraps {
			if w == nil || w.KeyRef == nil {
				return nil, errors.New("missing content key wrap")
			}
			ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(w.KeyRef.ScopeKind), ScopeID: w.KeyRef.ScopeId, Version: w.KeyRef.KeyVersion}
			if !ref.Valid() || ref.ScopeKind != scope.Kind || ref.ScopeID != scope.ID || w.RecipientDeviceId != recipient {
				return nil, errors.New("content key wrap scope or recipient mismatch")
			}
			out = append(out, contentkey.WrappedKey{Ref: ref, RecipientDeviceID: w.RecipientDeviceId, SignerDeviceID: w.SignerDeviceId, Box: w.WrapBox, Signature: w.Signature})
		}
		token = resp.Msg.NextPageToken
		if token == "" {
			return out, nil
		}
		if seen[token] {
			return nil, errors.New("content key pagination loop")
		}
		seen[token] = true
	}
}
func (r *ContentKeyRemote) Publish(ctx context.Context, wraps []contentkey.WrappedKey) error {
	wire := make([]*pb.ContentKeyWrap, 0, len(wraps))
	for _, w := range wraps {
		wire = append(wire, &pb.ContentKeyWrap{KeyRef: &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope(w.Ref.ScopeKind), ScopeId: w.Ref.ScopeID, KeyVersion: w.Ref.Version}, RecipientDeviceId: w.RecipientDeviceID, SignerDeviceId: w.SignerDeviceID, WrapBox: w.Box, Signature: w.Signature})
	}
	req := connect.NewRequest(&pb.PublishContentKeyWrapsRequest{Wraps: wire})
	req.Header().Set("Authorization", "Bearer "+r.Token())
	_, err := r.Client.PublishContentKeyWraps(ctx, req)
	if connect.CodeOf(err) == connect.CodeAlreadyExists {
		return contentkeys.ErrAlreadyExists
	}
	return err
}
func (r *ContentKeyRemote) Rotation(ctx context.Context, org string) (contentkeys.Rotation, error) {
	req := connect.NewRequest(&pb.GetContentKeyRotationStateRequest{OrganizationId: org})
	req.Header().Set("Authorization", "Bearer "+r.Token())
	resp, err := r.Client.GetContentKeyRotationState(ctx, req)
	if err != nil {
		return contentkeys.Rotation{}, fmt.Errorf("content key rotation: %w", err)
	}
	return contentkeys.Rotation{Latest: resp.Msg.LatestKeyVersion, Due: resp.Msg.IsRotationDue}, nil
}
