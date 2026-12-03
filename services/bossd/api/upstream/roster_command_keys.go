package upstream

import (
	"context"
	"crypto/ed25519"

	"github.com/recurser/bossd/internal/domain"
)

type RosterCommandKeyReader interface {
	SigningKey(context.Context, string) (ed25519.PublicKey, error)
}

// RosterCommandKeys accepts signing keys from the owner's locally verified roster.
type RosterCommandKeys struct {
	Roster RosterCommandKeyReader
}

func (r RosterCommandKeys) Get(ctx context.Context, id string) (*domain.ViewerDeviceApproval, error) {
	if r.Roster == nil {
		return nil, domain.ErrNotFound
	}
	key, err := r.Roster.SigningKey(ctx, id)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, domain.ErrNotFound
	}
	return &domain.ViewerDeviceApproval{ViewerDeviceID: id, SigningPublicKey: key}, nil
}
