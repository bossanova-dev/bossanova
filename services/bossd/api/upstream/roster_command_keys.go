package upstream

import (
	"context"
	"crypto/ed25519"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

type RosterCommandKeyReader interface {
	SigningDevice(context.Context, string) (core.Device, error)
}

// RosterCommandKeys resolves signing keys from locally verified owner and teammate rosters.
type RosterCommandKeys struct {
	Roster    RosterCommandKeyReader
	Teammates ViewerCommandApprovalReader
}

func (r RosterCommandKeys) Get(ctx context.Context, id string) (*domain.ViewerDeviceApproval, error) {
	if r.Roster != nil {
		device, err := r.Roster.SigningDevice(ctx, id)
		if err == nil && len(device.SigningPub) == ed25519.PublicKeySize {
			return &domain.ViewerDeviceApproval{ViewerDeviceID: id, SigningPublicKey: device.SigningPub, CanSignRosters: device.Kind.CanSign()}, nil
		}
	}
	if r.Teammates != nil {
		return r.Teammates.Get(ctx, id)
	}
	return nil, domain.ErrNotFound
}
