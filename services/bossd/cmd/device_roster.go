package main

import (
	"context"
	"crypto/ed25519"
	"strings"
	"sync/atomic"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/rs/zerolog/log"
)

func (w *daemonWiring) wireDeviceRoster(cfg *upstream.Config, client bossanovav1connect.OrchestratorServiceClient, token func() string, identity ed25519.PrivateKey, owner func() deviceroster.Scope) *deviceroster.CombinedApprovals {
	if owner == nil || w.deviceRosterStore == nil {
		return nil
	}
	remote := &upstream.DeviceRosterRemote{Client: client, Token: token}
	service, err := deviceroster.New(deviceroster.Config{ResolveScope: owner, DaemonID: cfg.DaemonID, IdentityKey: identity, StoreForScope: func(accountScope string) deviceroster.Store {
		return w.deviceRosterStore(cfg.OrchestratorURL + "\x00" + accountScope)
	}, Remote: remote, JoinRemote: &upstream.DeviceJoinRemote{Roster: remote}, Logger: log.Logger.With().Str("component", "device-roster").Logger()})
	if err != nil {
		log.Error().Err(err).Msg("device roster unavailable")
		return nil
	}
	w.deviceRoster = service
	return deviceroster.CombineApprovals(service, w.viewerApprovals)
}

func (w *daemonWiring) commandSigningKeys() upstream.RosterCommandKeys {
	keys := upstream.RosterCommandKeys{}
	if w.deviceRoster != nil {
		keys.Roster = w.deviceRoster
	}
	return keys
}

type rosterRegistrationOwner struct {
	identity       atomic.Pointer[deviceroster.Scope]
	onRegistration func(bool)
}

func (o *rosterRegistrationOwner) Get() deviceroster.Scope {
	if id := o.identity.Load(); id != nil {
		return *id
	}
	return deviceroster.Scope{}
}
func (o *rosterRegistrationOwner) intercept(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		response, err := next(ctx, req)
		if err == nil {
			if registration, ok := response.Any().(*pb.RegisterDaemonResponse); ok {
				id := deviceroster.Scope{UserID: registration.UserId, AccountScope: credentialUserNamespace(strings.TrimPrefix(req.Header().Get("Authorization"), "Bearer "))}
				previous := o.Get()
				o.identity.Store(&id)
				if o.onRegistration != nil {
					o.onRegistration(previous != id)
				}
			}
		}
		return response, err
	}
}
