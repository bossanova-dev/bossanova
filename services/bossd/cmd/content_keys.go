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
	w.contentKeys = contentkeys.New(contentkeys.Config{Roster: roster, Remote: &upstream.ContentKeyRemote{Client: client, Token: token}})
	w.trackerIssueLeaseKeyScope = leaseKeyScopeResolver(client, userToken, owner)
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
