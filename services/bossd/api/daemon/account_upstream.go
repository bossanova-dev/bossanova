package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"

	"github.com/recurser/bossalib/agentcred"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

// UpstreamPinger checks a third-party profile's key against its endpoint with
// one minimal request. It is the account smoke runner's third-party leg: the
// daemon checks such keys only when its smoke runner also implements Ping.
type UpstreamPinger interface {
	Ping(ctx context.Context, profile *agentcred.UpstreamProfile) error
}

// parseUpstreamCredential returns the third-party profile a Claude credential
// carries, or nil for an Anthropic OAuth token. A JSON credential that is not a
// valid profile is refused, so it can never be stored and later sent to
// Anthropic as a token.
func parseUpstreamCredential(provider string, credential []byte) (*agentcred.UpstreamProfile, error) {
	if domain.AgentAccountProvider(provider) != domain.AgentAccountProviderClaude || !agentcred.IsUpstreamProfileBlob(credential) {
		return nil, nil
	}
	profile, err := agentcred.ParseUpstreamProfile(credential)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return profile, nil
}

// resolveUpstreamAdd turns an add-a-key-to-a-pool request into the full
// profile credential the rest of add stores and checks. Any other credential
// passes through unchanged.
//
// A name that already has a pool takes the pool's stored endpoint, auth scheme
// and model map for whatever the request left blank, and keeps what it stated
// for checkUpstreamPool to compare. A name no pool has yet is refused when
// other pools exist unless the request says it is a new pool, so a mistyped
// name cannot silently start a second pool; the refusal lists the pools there
// are. A request that names a preset is the explicit choice to start that
// provider's pool, so it needs no new-pool flag and joins the pool when one by
// that name already exists.
func (s *Server) resolveUpstreamAdd(ctx context.Context, provider string, credential []byte) ([]byte, error) {
	if !agentcred.DeclaresUpstreamAdd(credential) {
		return credential, nil
	}
	if domain.AgentAccountProvider(provider) != domain.AgentAccountProviderClaude {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("third-party upstream accounts are claude only"))
	}
	add, err := agentcred.ParseUpstreamAdd(credential)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	members, err := s.upstreamPoolMembers(ctx)
	if err != nil {
		return nil, err
	}
	var profile *agentcred.UpstreamProfile
	switch peers := members[add.Name]; {
	case len(peers) > 0:
		if add.NewPool && !add.FromPreset {
			return nil, connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("upstream %q already exists; add the key to it without the new-pool option", add.Name))
		}
		peer, err := s.firstPoolPeerProfile(peers)
		if err != nil {
			return nil, err
		}
		if peer == nil {
			// No stored profile to fill from, so the request must state it all;
			// checkUpstreamPool still compares the endpoint.
			profile, err = add.ForNewPool()
		} else {
			profile, err = add.ForExistingPool(peer)
		}
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
	case len(members) > 0 && !add.NewPool && !add.FromPreset:
		return nil, connect.NewError(connect.CodeFailedPrecondition, unknownUpstreamPoolError(add.Name, members))
	default:
		profile, err = add.ForNewPool()
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
	}
	blob, err := profile.Blob()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("encode upstream profile"))
	}
	return blob, nil
}

// upstreamPoolMembers groups the Claude accounts that sit in a third-party pool
// by pool name.
func (s *Server) upstreamPoolMembers(ctx context.Context) (map[string][]*domain.AgentAccount, error) {
	accounts, err := s.accounts.ListByProvider(ctx, domain.AgentAccountProviderClaude)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("list accounts for upstream pool lookup: %w", err))
	}
	members := map[string][]*domain.AgentAccount{}
	for _, a := range accounts {
		if a.UpstreamName != "" {
			members[a.UpstreamName] = append(members[a.UpstreamName], a)
		}
	}
	return members, nil
}

// firstPoolPeerProfile returns the first readable stored profile among a pool's
// accounts, or nil when none is readable.
func (s *Server) firstPoolPeerProfile(peers []*domain.AgentAccount) (*agentcred.UpstreamProfile, error) {
	for _, a := range peers {
		peer, err := s.poolPeerProfile(a.ID)
		if err != nil {
			return nil, err
		}
		if peer != nil {
			return peer, nil
		}
	}
	return nil, nil
}

// unknownUpstreamPoolError names the pools there are, with their key counts.
func unknownUpstreamPoolError(name string, members map[string][]*domain.AgentAccount) error {
	pools := make([]string, 0, len(members))
	for pool, accounts := range members {
		noun := "keys"
		if len(accounts) == 1 {
			noun = "key"
		}
		pools = append(pools, fmt.Sprintf("%s (%d %s)", pool, len(accounts), noun))
	}
	slices.Sort(pools)
	return fmt.Errorf("upstream %q does not exist; existing pools: %s; to add a key to one of them use its name, or pass --new-pool (MCP: new_pool) to create %q", name, strings.Join(pools, ", "), name)
}

// upstreamPool is the (name, base URL) pair an account's columns record; both
// are empty for Anthropic.
func upstreamPool(profile *agentcred.UpstreamProfile) (name, baseURL string) {
	if profile == nil {
		return "", ""
	}
	return profile.Name, profile.BaseURL.String()
}

// checkUpstreamPool refuses a profile whose pool already holds another account
// on a different endpoint, auth scheme or model ids: rotation inside a pool
// must never move a request, and its key's peers, to another host, and a
// spawned child keeps the model ids of the account it started on, so a swap to
// a peer with other ids would send it models the peer does not know. Maps are
// compared after each family falls back to Default. selfID is the account being
// refreshed, or "" on add, so a pool's only account can refresh to a new map;
// a pool with peers changes its map by removing them and adding them back.
func (s *Server) checkUpstreamPool(ctx context.Context, profile *agentcred.UpstreamProfile, selfID string) error {
	if profile == nil {
		return nil
	}
	accounts, err := s.accounts.ListByProvider(ctx, domain.AgentAccountProviderClaude)
	if err != nil {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("list accounts for upstream pool check: %w", err))
	}
	name, baseURL := upstreamPool(profile)
	for _, a := range accounts {
		if a.ID == selfID || a.UpstreamName != name {
			continue
		}
		if a.UpstreamBaseURL != baseURL {
			return connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("upstream %q already uses %s; every account in a pool shares one endpoint", name, a.UpstreamBaseURL))
		}
		peer, err := s.poolPeerProfile(a.ID)
		if err != nil {
			return err
		}
		if peer != nil && peer.Scheme != profile.Scheme {
			return connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("upstream %q already sends its key as %s; every account in a pool shares one auth scheme", name, peer.Scheme))
		}
		if peer != nil && peer.Models.Resolved() != profile.Models.Resolved() {
			return connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("upstream %q already uses another model; every account in a pool shares one model", name))
		}
	}
	return nil
}

// poolPeerProfile reads a pool member's stored profile. A member with no
// readable profile cannot run, so it constrains nothing and yields nil.
func (s *Server) poolPeerProfile(accountID string) (*agentcred.UpstreamProfile, error) {
	blob, err := s.accountCreds.Load(accountID)
	if errors.Is(err, domain.ErrCredentialNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("load pool member credential for upstream pool check: %w", err))
	}
	peer, err := agentcred.ParseUpstreamProfile(blob)
	if err != nil {
		return nil, nil
	}
	return peer, nil
}

// WithCheckedUpstreamPool runs the add-time pool check for a profile that
// credential sync received, then store, under the lock local adds and refreshes
// hold, so a sync cannot slip a mismatched account in beside one being added.
// selfID is the local row being updated, or "" when sync creates one. Nothing
// pings the endpoint: the sending daemon already did, and a sync that arrives
// while this machine is offline must not drop the key. A key the vendor rejects
// surfaces through the proxy's normal 401 handling.
func (s *Server) WithCheckedUpstreamPool(ctx context.Context, profile *agentcred.UpstreamProfile, selfID string, store func() error) error {
	s.addAccountMu.Lock()
	defer s.addAccountMu.Unlock()
	if err := s.checkUpstreamPool(ctx, profile, selfID); err != nil {
		return err
	}
	return store()
}

// CheckSameUpstream refuses a received profile that would move an existing
// account to another pool or endpoint.
func CheckSameUpstream(a *domain.AgentAccount, profile *agentcred.UpstreamProfile) error {
	return checkSameUpstream(a, profile)
}

// checkSameUpstream refuses a refresh that would move an account to another
// pool or endpoint. Remove and re-add the account instead.
func checkSameUpstream(a *domain.AgentAccount, profile *agentcred.UpstreamProfile) error {
	name, baseURL := upstreamPool(profile)
	if a.UpstreamName == name && a.UpstreamBaseURL == baseURL {
		return nil
	}
	return connect.NewError(connect.CodeFailedPrecondition,
		errors.New("refresh cannot change an account's upstream or endpoint; remove the account and add it again"))
}

// pingUpstream checks the key before anything is stored. A rejection is the
// caller's error; anything else means the endpoint could not confirm the key.
func (s *Server) pingUpstream(ctx context.Context, profile *agentcred.UpstreamProfile) error {
	pinger, ok := s.accountSmoke.(UpstreamPinger)
	if !ok {
		return connect.NewError(connect.CodeUnavailable, errors.New("third-party upstream verification is not configured on this daemon"))
	}
	err := pinger.Ping(ctx, profile)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrUpstreamKeyRejected):
		return connect.NewError(connect.CodeInvalidArgument, err)
	default:
		return connect.NewError(connect.CodeUnavailable, err)
	}
}

// testUpstreamAccount answers TestAgentAccount for a profile account with the
// same ping add uses; a profile has no headless OAuth run to verify with. Only
// a rejection fails the account, since anything else says nothing about the key.
func (s *Server) testUpstreamAccount(ctx context.Context, id string, profile *agentcred.UpstreamProfile) (*connect.Response[pb.TestAgentAccountResponse], error) {
	err := s.pingUpstream(ctx, profile)
	switch {
	case err == nil:
		return s.recordAndRespond(ctx, id, true, "")
	case connect.CodeOf(err) == connect.CodeInvalidArgument:
		return s.recordAndRespond(ctx, id, true, err.Error())
	default:
		return s.recordAndRespond(ctx, id, false, liveSmokeUnavailableDetail)
	}
}

// boundToThirdPartyUpstream reports whether accountID is a third-party profile
// account. A lookup failure reads as false: the caller then behaves as before.
func (s *Server) boundToThirdPartyUpstream(ctx context.Context, accountID string) bool {
	if accountID == "" || s.accounts == nil {
		return false
	}
	a, err := s.accounts.Get(ctx, accountID)
	return err == nil && a != nil && a.UpstreamName != ""
}
