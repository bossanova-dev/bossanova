package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/recurser/bossalib/agentcred"
	server "github.com/recurser/bossd/api/daemon"
	"github.com/recurser/bossd/internal/credsync"
	"github.com/rs/zerolog/log"
)

// Third-party upstream profiles travel through credential sync only as
// end-to-end encrypted blobs under their own authenticated kind (see
// credsync.CredentialKindUpstreamProfile), so a daemon that predates profiles
// cannot open one. This file is the receiving daemon's own decision: it parses
// the profile, runs the add-time pool check and stores the key under the
// profile keyring item, or stores nothing.
var (
	errMalformedUpstreamProfile = errors.New("credential sync: received a third-party credential that is not a valid upstream profile")
	errUpstreamProviderMismatch = errors.New("credential sync: a third-party upstream profile arrived for a provider other than claude")
	errUpstreamKindChanged      = errors.New("credential sync: an Anthropic credential arrived for a third-party upstream account; nothing was changed")
	errUpstreamGuardUnavailable = errors.New("credential sync: this daemon cannot check upstream pools, so a third-party account was not installed")
)

// upstreamPoolGuard is the daemon server, which runs the add-time pool check
// around a store; nil when this daemon has no server to ask.
func (s *daemonCredentialSync) upstreamPoolGuard() *server.Server {
	return s.w.srv
}

// installUpstreamProfile installs a received profile only when its base URL and
// model map match the pool's existing accounts here. On a mismatch, or any
// failure, it stores no row and no keyring item, and the returned error names
// the pool for the daemon's sync log; the key never appears in it.
func (s *daemonCredentialSync) installUpstreamProfile(ctx context.Context, meta credsync.AgentAccountMetadata, blob []byte, v int64) error {
	if meta.Provider != "claude" {
		return errUpstreamProviderMismatch
	}
	profile, err := agentcred.ParseUpstreamProfile(blob)
	if err != nil {
		return fmt.Errorf("%w: %w", errMalformedUpstreamProfile, err)
	}
	guard := s.upstreamPoolGuard()
	if guard == nil {
		return errUpstreamGuardUnavailable
	}
	selfID := ""
	local, err := s.Lookup(ctx, meta.SyncedAgentAccountID)
	switch {
	case err == nil:
		selfID = local.LocalID
	case !errors.Is(err, credsync.ErrNotFound):
		return err
	}
	err = guard.WithCheckedUpstreamPool(ctx, profile, selfID, func() error {
		return s.installCredential(ctx, meta, profile, blob, v)
	})
	if err != nil {
		log.Warn().Err(err).Str("upstream", profile.Name).Str("synced_account_id", meta.SyncedAgentAccountID).
			Msg("credential sync did not install a third-party upstream account")
		return fmt.Errorf("third-party upstream %q was not installed from sync: %w", profile.Name, err)
	}
	return nil
}

// checkLinkedPool guards an update to a row sync already linked: a profile may
// replace only a key in the same pool and endpoint, and a plain credential may
// never replace a profile, since the plain keyring item would then shadow it.
func (s *daemonCredentialSync) checkLinkedPool(ctx context.Context, localID string, profile *agentcred.UpstreamProfile) error {
	row, err := s.w.accounts.Get(ctx, localID)
	if err != nil {
		return err
	}
	if profile == nil {
		if row.UpstreamName != "" {
			return errUpstreamKindChanged
		}
		return nil
	}
	return server.CheckSameUpstream(row, profile)
}
