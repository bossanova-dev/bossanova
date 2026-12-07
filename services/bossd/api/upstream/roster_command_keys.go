package upstream

import (
	"context"
	"crypto/ed25519"

	"github.com/recurser/bossd/internal/domain"
)

type RosterCommandKeyReader interface {
	SigningKey(context.Context, string) (ed25519.PublicKey, error)
}

// RosterCommandKeys resolves signing keys from locally verified owner and teammate rosters.
type RosterCommandKeys struct {
	Roster    RosterCommandKeyReader
	Teammates ViewerCommandApprovalReader
}

func (r RosterCommandKeys) Get(ctx context.Context, id string) (*domain.ViewerDeviceApproval, error) {
	if r.Roster != nil {
		key, err := r.Roster.SigningKey(ctx, id)
		if err == nil && len(key) == ed25519.PublicKeySize {
			return &domain.ViewerDeviceApproval{ViewerDeviceID: id, SigningPublicKey: key}, nil
		}
	}
	if r.Teammates != nil {
		return r.Teammates.Get(ctx, id)
	}
	return nil, domain.ErrNotFound
}
