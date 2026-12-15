package main

import (
	"context"
	"crypto/ed25519"
	"errors"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/vcs"
	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/api/upstream"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/rs/zerolog/log"
)

func (w *daemonWiring) wireContentKeys(client bossanovav1connect.OrchestratorServiceClient, token, userToken func() string, owner func() deviceroster.Scope, signing ed25519.PrivateKey, daemonID, origin string) {
	if w.deviceRoster == nil {
		return
	}
	roster := &deferredContentKeyRoster{load: func() (contentkeys.Roster, error) {
		key, err := upstream.LoadDeviceKey(daemonID + "/content-keys")
		if err != nil {
			return nil, err
		}
		pins, err := upstream.OpenContentKeyPinStore(origin + "\x00" + daemonID)
		if err != nil {
			return nil, err
		}
		return &upstream.ContentKeyRoster{Roster: w.deviceRoster, Client: client, Token: token, UserToken: userToken, SigningKey: signing, SealingKey: key, Pins: pins}, nil
	}}
	held := &deferredHeldScopes{namespace: origin + "\x00" + daemonID}
	w.contentKeys = contentkeys.New(contentkeys.Config{
		Roster: roster,
		Remote: &upstream.ContentKeyRemote{Client: client, Token: token},
		Held:   held,
		Logger: log.Logger.With().Str("component", "content-keys").Logger(),
		OnKeysAvailable: func() {
			w.credentialEnrollment.Nudge()
			w.noteSyncWorker.Nudge()
		},
	})
	w.trackerIssueLeaseKeyScope = leaseKeyScopeResolver(client, userToken, owner)
}

// encryptionStatusSources reports nothing on a local-only daemon, which has no roster or content keys.
func (w *daemonWiring) encryptionStatusSources() server.EncryptionStatusSources {
	if w.deviceRoster == nil || w.contentKeys == nil {
		return server.EncryptionStatusSources{}
	}
	out := server.EncryptionStatusSources{DeviceRoster: w.deviceRoster, ContentKeys: w.contentKeys}
	if w.organizationRoster != nil {
		out.OrganizationRoster = w.organizationRoster
	}
	return out
}

type leaseKeyScopeClient interface {
	GetRepoOrganization(context.Context, *connect.Request[pb.GetRepoOrganizationRequest]) (*connect.Response[pb.GetRepoOrganizationResponse], error)
	GetOrganization(context.Context, *connect.Request[pb.GetOrganizationRequest]) (*connect.Response[pb.GetOrganizationResponse], error)
}

func leaseKeyScopeResolver(client leaseKeyScopeClient, userToken func() string, owner func() deviceroster.Scope) func(context.Context, string) (contentkey.KeyRef, error) {
	return func(ctx context.Context, origin string) (contentkey.KeyRef, error) {
		if origin != "" {
			req := connect.NewRequest(&pb.GetRepoOrganizationRequest{RepoOriginUrl: vcs.CanonicalRepoURL(origin)})
			req.Header().Set("Authorization", "Bearer "+userToken())
			out, err := client.GetRepoOrganization(ctx, req)
			if err != nil {
				return contentkey.KeyRef{}, err
			}
			if orgID := out.Msg.GetMapping().GetOrganizationId(); orgID != "" {
				orgReq := connect.NewRequest(&pb.GetOrganizationRequest{OrganizationId: orgID})
				orgReq.Header().Set("Authorization", "Bearer "+userToken())
				org, err := client.GetOrganization(ctx, orgReq)
				if err != nil {
					return contentkey.KeyRef{}, err
				}
				if org.Msg.GetOrganization().GetId() != orgID {
					return contentkey.KeyRef{}, errors.New("lease organization unavailable")
				}
				if !org.Msg.Organization.IsPersonal {
					return contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: orgID, Version: 1}, nil
				}
				if personalUserID := org.Msg.Organization.GetPersonalUserId(); personalUserID != "" {
					return contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: personalUserID, Version: 1}, nil
				}
				return contentkey.KeyRef{}, errors.New("lease personal organization owner unavailable")
			}
		}
		if userID := owner().UserID; userID != "" {
			return contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: userID, Version: 1}, nil
		}
		return contentkey.KeyRef{}, errors.New("lease content key owner unavailable")
	}
}

type deferredContentKeyRoster struct {
	load   func() (contentkeys.Roster, error)
	roster contentkeys.Roster
}

func (r *deferredContentKeyRoster) Snapshot(ctx context.Context) (contentkeys.Snapshot, error) {
	if r.roster == nil {
		roster, err := r.load()
		if err != nil {
			log.Warn().Err(err).Msg("content key identity unavailable")
			return contentkeys.Snapshot{}, err
		}
		r.roster = roster
	}
	return r.roster.Snapshot(ctx)
}

// deferredHeldScopes opens the keyring on first use; Manager.Sync serializes every call.
type deferredHeldScopes struct {
	namespace string
	store     *upstream.ContentKeyPinStore
}

func (d *deferredHeldScopes) load() (*upstream.ContentKeyPinStore, error) {
	if d.store == nil {
		store, err := upstream.OpenContentKeyPinStore(d.namespace)
		if err != nil {
			return nil, err
		}
		d.store = store
	}
	return d.store, nil
}

func (d *deferredHeldScopes) HeldScopes(account string) ([]contentkeys.Scope, error) {
	store, err := d.load()
	if err != nil {
		return nil, err
	}
	return store.HeldScopes(account)
}

func (d *deferredHeldScopes) MarkHeldScopes(account string, scopes []contentkeys.Scope) error {
	store, err := d.load()
	if err != nil {
		return err
	}
	return store.MarkHeldScopes(account, scopes)
}

func (w *daemonWiring) onRosterRegistration(changed bool) {
	if w.deviceRoster == nil {
		return
	}
	if changed {
		w.deviceRoster.Invalidate()
		if w.contentKeys != nil {
			w.contentKeys.Reset()
		}
	}
	w.deviceRoster.RequestSync()
	if w.contentKeys != nil {
		w.contentKeys.Invalidate()
		w.contentKeys.RequestSync()
	}
}
