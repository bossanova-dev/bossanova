package main

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"os"
	"strings"
	"sync/atomic"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/daemonstate"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"

	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/rs/zerolog/log"
)

func (w *daemonWiring) wireDeviceRoster(cfg *upstream.Config, client bossanovav1connect.OrchestratorServiceClient, token, userToken func() string, identity ed25519.PrivateKey, owner func() deviceroster.Scope) *deviceroster.CombinedApprovals {
	return w.wireDeviceRosterWithKeyLoader(cfg, client, token, userToken, identity, owner, upstream.LoadDeviceKey)
}

func (w *daemonWiring) wireDeviceRosterWithKeyLoader(cfg *upstream.Config, client bossanovav1connect.OrchestratorServiceClient, token, userToken func() string, identity ed25519.PrivateKey, owner func() deviceroster.Scope, load func(string) (*ecdh.PrivateKey, error)) *deviceroster.CombinedApprovals {
	if owner == nil || w.deviceRosterStore == nil {
		return nil
	}
	remote := &upstream.DeviceRosterRemote{Client: client, Token: token}
	var resolveSealingPublic func() ([]byte, error)
	if client != nil {
		resolveSealingPublic = func() ([]byte, error) {
			key, err := load(cfg.DaemonID + "/content-keys")
			if err != nil {
				return nil, err
			}
			return key.PublicKey().Bytes(), nil
		}
	}
	service, err := deviceroster.New(deviceroster.Config{ResolveScope: owner, DaemonID: cfg.DaemonID, JoinLabel: cfg.Hostname, IdentityKey: identity, ResolveSealingPublicKey: resolveSealingPublic, OnChange: func() {
		if w.contentKeys != nil {
			w.contentKeys.Invalidate()
			w.contentKeys.RequestSync()
		}
		// A membership change can make this daemon, or a newly approved
		// peer, eligible for credential sharing without a manual step.
		w.credentialEnrollment.Nudge()
	}, OnResetTrusted: func() {
		// Keys held under the previous epoch belong to devices the reset revoked.
		if w.contentKeys != nil {
			w.contentKeys.Reset()
			w.contentKeys.RequestSync()
		}
	}, StoreForScope: func(accountScope string) deviceroster.Store {
		return w.deviceRosterStore(cfg.OrchestratorURL + "\x00" + accountScope)
	}, CarryOver: w.rosterCarryOverDevices, RegisterBrowser: browserRegistration(client, userToken), Remote: remote, JoinRemote: &upstream.DeviceJoinRemote{Roster: remote}, Logger: log.Logger.With().Str("component", "device-roster").Logger()})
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
		if w.organizationRoster != nil {
			keys.Teammates = w.organizationRoster
		}
	}
	return keys
}

func (w *daemonWiring) terminalSealingConfig(daemonID string, identityKey ed25519.PrivateKey, rosterApprovals *deviceroster.CombinedApprovals) upstream.TerminalSealingConfig {
	var approvals upstream.ViewerApprovalReader
	if rosterApprovals != nil {
		approvals = rosterApprovals
	} else if w.viewerApprovals != nil {
		approvals = w.viewerApprovals
	}
	if w.deviceRoster != nil && w.organizationRoster != nil && approvals != nil {
		approvals = deviceroster.CombineApprovals(approvals, w.organizationRoster)
	}
	return upstream.TerminalSealingConfig{
		DaemonID:    daemonID,
		IdentityKey: identityKey,
		Approvals:   approvals,
	}
}

type rosterRegistrationOwner struct {
	identity       atomic.Pointer[deviceroster.Scope]
	onRegistration func(bool)
	// onName gets what the cloud calls this computer.
	onName func(string)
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
				if o.onName != nil {
					o.onName(registration.GetComputerName())
				}
				if o.onRegistration != nil {
					o.onRegistration(previous != id)
				}
			}
		}
		return response, err
	}
}

// learnComputerName keeps what the cloud calls this computer, also for the
// command line, which matches a project's computers by name.
func (w *daemonWiring) learnComputerName(name string) {
	w.computerName.Learn(name)
	metadata, err := daemonstate.Read(w.appDataDir)
	if err != nil || metadata.PID != os.Getpid() || metadata.CloudName == w.computerName.String() {
		return
	}
	metadata.CloudName = w.computerName.String()
	if err := daemonstate.Write(w.appDataDir, metadata); err != nil {
		log.Warn().Err(err).Msg("keep this computer's name failed")
	}
}

func (w *daemonWiring) wireOrganizationRoster(cfg *upstream.Config, client bossanovav1connect.OrchestratorServiceClient, token func() string, provider upstream.TokenProvider, fallback string, owner func() deviceroster.Scope) {
	if w.deviceRoster == nil || w.organizationRosterStore == nil {
		return
	}
	userToken := func() string {
		if provider != nil {
			return provider.Token()
		}
		return fallback
	}
	w.cloud = &cloudTeams{client: client, userToken: userToken, owner: owner}
	w.teams = *w.cloud
	w.organizationRoster = &upstream.OrganizationRosterSync{Client: client, Token: token, UserToken: userToken, Owner: owner, OwnerRoster: w.deviceRoster, Signer: w.deviceRoster, StoreForScope: func(account string) upstream.OrganizationRosterStore {
		return w.organizationRosterStore(cfg.OrchestratorURL + "\x00" + account)
	}}
	w.deviceRoster.SetOrganizationAdminSigningKey(w.organizationRoster.AdminSigningKey)
}
