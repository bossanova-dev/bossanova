package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/deviceroster"
)

type ContentKeyRoster struct {
	Roster interface {
		SyncVerifiedRoster(context.Context) (*core.Roster, deviceroster.Scope, error)
	}
	Client           bossanovav1connect.OrchestratorServiceClient
	Token, UserToken func() string
	SigningKey       ed25519.PrivateKey
	SealingKey       *ecdh.PrivateKey
	Pins             ContentKeyPinStorage
	heads            map[string]orgroster.Head
	userHeads        map[string]core.Head
	account          string
	// orgs and repos are the last organization list and per-organization
	// repository lists that loaded, used for routing when a later listing fails.
	orgs       []*pb.Organization
	orgsLoaded bool
	repos      map[string][]string
}

func (r *ContentKeyRoster) Snapshot(ctx context.Context) (contentkeys.Snapshot, error) {
	if r.Roster == nil || r.Client == nil || r.Token == nil || r.UserToken == nil || len(r.SigningKey) != ed25519.PrivateKeySize || r.SealingKey == nil {
		return contentkeys.Snapshot{}, errors.New("content key roster dependencies unavailable")
	}
	user, scope, err := r.verifiedOwner(ctx)
	if err != nil {
		return contentkeys.Snapshot{}, err
	}
	id, err := core.DeviceID(ed25519.PublicKey(r.SigningKey[ed25519.SeedSize:]))
	if err != nil {
		return contentkeys.Snapshot{}, err
	}
	if err := r.loadPins(scope.AccountScope); err != nil {
		return contentkeys.Snapshot{}, err
	}

	snapshot := contentkeys.Snapshot{Identity: contentkeys.Identity{DeviceID: id, Account: scope.AccountScope, SigningKey: r.SigningKey, SealingKey: r.SealingKey}}
	snapshot.Scopes = append(snapshot.Scopes, r.userScope(user, scope.UserID, id))
	snapshot.Sessions = contentkeys.SessionScopes{UserID: scope.UserID, Repositories: make(map[string]string)}
	// Each organization succeeds or fails on its own; none can keep the user scope from syncing.
	for _, org := range r.organizations(ctx, &snapshot) {
		r.addOrganization(ctx, &snapshot, org, user)
	}
	if r.Pins != nil {
		if err := r.Pins.Set(scope.AccountScope, ContentKeyPins{Organizations: r.heads, Users: r.userHeads}); err != nil {
			return contentkeys.Snapshot{}, err
		}
	}
	return snapshot, nil
}

// verifiedOwner records enrollment before any key can load, so a later missing owner stays fail-closed.
func (r *ContentKeyRoster) verifiedOwner(ctx context.Context) (*core.Roster, deviceroster.Scope, error) {
	user, scope, err := r.Roster.SyncVerifiedRoster(ctx)
	if errors.Is(err, deviceroster.ErrNoOwner) {
		return nil, deviceroster.Scope{}, r.ownerless(err)
	}
	if err != nil {
		return nil, deviceroster.Scope{}, err
	}
	if r.Pins != nil {
		if err := r.Pins.MarkEnrolled(); err != nil {
			return nil, deviceroster.Scope{}, err
		}
	}
	return user, scope, nil
}

// userScope lists the owner's roster devices. Any active, signing-capable daemon
// whose roster sealing key is its own may mint the user scope's first key; the
// content-key manager mints only while no device on the roster holds a version.
func (r *ContentKeyRoster) userScope(user *core.Roster, userID, deviceID string) contentkeys.ScopeRoster {
	own := contentkeys.ScopeRoster{Scope: contentkeys.Scope{Kind: contentkey.ScopeUser, ID: userID}}
	for _, d := range user.Devices() {
		addContentDevice(&own, d, true)
		if d.ID == deviceID && d.Active && d.CanSign() && bytes.Equal(d.SealingPub, r.SealingKey.PublicKey().Bytes()) {
			own.CanMint = true
		}
	}
	return own
}

// organizations lists the owner's organizations, falling back to the last list
// that loaded. With no list at all, routing is unresolved and only the user scope syncs.
func (r *ContentKeyRoster) organizations(ctx context.Context, snapshot *contentkeys.Snapshot) []*pb.Organization {
	resp, err := r.Client.ListOrganizations(ctx, authenticatedRequest(&pb.ListOrganizationsRequest{}, r.UserToken()))
	if err == nil {
		r.orgs, r.orgsLoaded = resp.Msg.Organizations, true
		return r.orgs
	}
	snapshot.Routing = append(snapshot.Routing, contentkeys.RoutingError{Err: fmt.Errorf("list organizations: %w", err)})
	snapshot.Sessions.Unresolved = snapshot.Sessions.Unresolved || !r.orgsLoaded
	return r.orgs
}

func (r *ContentKeyRoster) addOrganization(ctx context.Context, snapshot *contentkeys.Snapshot, org *pb.Organization, user *core.Roster) {
	if org == nil || org.Id == "" {
		snapshot.Routing = append(snapshot.Routing, contentkeys.RoutingError{Err: errors.New("missing organization")})
		snapshot.Sessions.Unresolved = true
		return
	}
	_, pinnedTeam := r.heads[org.Id]
	if org.IsPersonal && !pinnedTeam {
		if snapshot.Sessions.PersonalOrganizationID == "" {
			snapshot.Sessions.PersonalOrganizationID = org.Id
		}
	} else {
		roster, err := r.organization(ctx, org.Id, snapshot.Sessions.UserID, user)
		// A never-founded roster authorizes no wrap, so its scope stays keyless until bosso reports a key.
		if err != nil && !errors.Is(err, orgroster.ErrEmptyChain) {
			roster = contentkeys.ScopeRoster{Scope: roster.Scope, Err: fmt.Errorf("verify organization roster: %w", err)}
		}
		snapshot.Scopes = append(snapshot.Scopes, roster)
	}
	repos, err := r.repositories(ctx, org.Id)
	if err != nil {
		snapshot.Routing = append(snapshot.Routing, contentkeys.RoutingError{OrganizationID: org.Id, Err: fmt.Errorf("list repositories: %w", err)})
		cached, ok := r.repos[org.Id]
		snapshot.Sessions.Unresolved = snapshot.Sessions.Unresolved || !ok
		repos = cached
	}
	for _, repo := range repos {
		snapshot.Sessions.Repositories[repo] = org.Id
	}
}

// repositories lists an organization's repositories and remembers them for a later failed listing.
func (r *ContentKeyRoster) repositories(ctx context.Context, orgID string) ([]string, error) {
	mappings, err := r.Client.ListRepoOrganizations(ctx, authenticatedRequest(&pb.ListRepoOrganizationsRequest{OrganizationId: orgID}, r.UserToken()))
	if err != nil {
		return nil, err
	}
	repos := make([]string, 0, len(mappings.Msg.Mappings))
	for _, mapping := range mappings.Msg.Mappings {
		if mapping.GetOrganizationId() != orgID {
			return nil, errors.New("repository organization mismatch")
		}
		repos = append(repos, vcs.CanonicalRepoURL(mapping.GetRepoOriginUrl()))
	}
	if r.repos == nil {
		r.repos = make(map[string][]string)
	}
	r.repos[orgID] = repos
	return repos, nil
}

// ownerless reports ErrUnowned only for a device that never had a verified owner; an enrolled device stays fail-closed.
func (r *ContentKeyRoster) ownerless(cause error) error {
	if r.Pins == nil {
		return cause
	}
	enrolled, err := r.Pins.Enrolled()
	if err != nil {
		return errors.Join(cause, err)
	}
	if enrolled {
		return cause
	}
	return fmt.Errorf("%w: %w", contentkeys.ErrUnowned, cause)
}
func (r *ContentKeyRoster) loadPins(account string) error {
	if r.account != account {
		r.heads = make(map[string]orgroster.Head)
		r.userHeads = make(map[string]core.Head)
		r.orgs, r.orgsLoaded = nil, false
		r.repos = make(map[string][]string)
		r.account = account
		if r.Pins != nil {
			pins, err := r.Pins.Get(account)
			if err != nil {
				r.account = ""
				return err
			}
			if pins.Organizations != nil {
				r.heads = pins.Organizations
			}
			if pins.Users != nil {
				r.userHeads = pins.Users
			}
		}
	}
	return nil
}

type orgDeviceKey struct {
	signingPub []byte
	sealingPub []byte
}

func (k orgDeviceKey) equal(other orgDeviceKey) bool {
	return len(k.signingPub) > 0 && len(k.sealingPub) > 0 &&
		bytes.Equal(k.signingPub, other.signingPub) &&
		bytes.Equal(k.sealingPub, other.sealingPub)
}

type activeOrgDevice struct {
	kind core.DeviceKind
	key  orgDeviceKey
}

type orgDeviceCollector struct {
	active        map[string]activeOrgDevice
	revokedHosted map[string][]orgDeviceKey
	revokedOther  map[string]bool
	revokedOrder  []string
	revokedSeen   map[string]bool
}

func newOrgDeviceCollector() *orgDeviceCollector {
	return &orgDeviceCollector{
		active:        make(map[string]activeOrgDevice),
		revokedHosted: make(map[string][]orgDeviceKey),
		revokedOther:  make(map[string]bool),
		revokedSeen:   make(map[string]bool),
	}
}

func (c *orgDeviceCollector) add(scope *contentkeys.ScopeRoster, d core.Device, canWrap bool) error {
	key := orgDeviceKey{signingPub: d.SigningPub, sealingPub: d.SealingPub}
	if !d.Active {
		if d.Kind == core.DeviceKindHostedService {
			c.revokedHosted[d.ID] = append(c.revokedHosted[d.ID], key)
		} else {
			c.revokedOther[d.ID] = true
		}
		if !c.revokedSeen[d.ID] {
			c.revokedSeen[d.ID] = true
			c.revokedOrder = append(c.revokedOrder, d.ID)
		}
		return nil
	}
	if prev, ok := c.active[d.ID]; ok {
		if prev.kind != core.DeviceKindHostedService || d.Kind != core.DeviceKindHostedService || !prev.key.equal(key) {
			return fmt.Errorf("conflicting active org device %s across member rosters", d.ID)
		}
		return nil
	}
	c.active[d.ID] = activeOrgDevice{
		kind: d.Kind,
		key:  key,
	}
	var signingKey ed25519.PublicKey
	if d.CanSign() {
		signingKey = d.SigningPub
	}
	scope.Devices = append(scope.Devices, contentkeys.Device{
		ID:         d.ID,
		SigningKey: signingKey,
		SealingKey: d.SealingPub,
		CanWrap:    canWrap && d.CanSign(),
	})
	return nil
}

func (c *orgDeviceCollector) hostedRevocationSuppressed(id string) bool {
	active, ok := c.active[id]
	if !ok || active.kind != core.DeviceKindHostedService {
		return false
	}
	for _, rk := range c.revokedHosted[id] {
		if !active.key.equal(rk) {
			return false
		}
	}
	return true
}

func (c *orgDeviceCollector) finalize(scope *contentkeys.ScopeRoster) error {
	for id, active := range c.active {
		if active.kind == core.DeviceKindHostedService && c.revokedOther[id] {
			return fmt.Errorf("conflicting org device %s: active hosted-service collides with revoked device", id)
		}
		if active.kind != core.DeviceKindHostedService && len(c.revokedHosted[id]) > 0 {
			return fmt.Errorf("conflicting org device %s: active device collides with revoked hosted-service", id)
		}
	}
	for _, id := range c.revokedOrder {
		if c.revokedOther[id] || (len(c.revokedHosted[id]) > 0 && !c.hostedRevocationSuppressed(id)) {
			scope.Revoked = append(scope.Revoked, id)
		}
	}
	return nil
}

func addContentDevice(scope *contentkeys.ScopeRoster, d core.Device, canWrap bool) {
	if !d.Active {
		scope.Revoked = append(scope.Revoked, d.ID)
		return
	}
	var signingKey ed25519.PublicKey
	if d.CanSign() {
		signingKey = d.SigningPub
	}
	scope.Devices = append(scope.Devices, contentkeys.Device{ID: d.ID, SigningKey: signingKey, SealingKey: d.SealingPub, CanWrap: canWrap && d.CanSign()})
}

type contentKeyMemberResolver struct {
	roster             *ContentKeyRoster
	orgID              string
	userID             string
	own                *core.Roster
	candidates         map[string]memberRosterCandidate
	users              map[string]*core.Roster
	allowUnpinnedReset bool
}

func (m *contentKeyMemberResolver) resolve(id string, root [32]byte) (*core.Roster, error) {
	if user, ok := m.users[id]; ok {
		if user.GenesisHash() != root {
			return nil, errors.New("member roster root mismatch")
		}
		return user, nil
	}
	cand, ok := m.candidates[id]
	if !ok {
		return nil, errors.New("member device roster unavailable")
	}
	if cand.duplicate {
		return nil, errors.New("duplicate member device roster")
	}
	verified, err := m.roster.verifyMemberRoster(m.orgID, m.userID, m.own, cand.msg, root, m.allowUnpinnedReset)
	if err != nil {
		return nil, err
	}
	m.users[id] = verified
	return verified, nil
}

func collectOrgDevices(out *contentkeys.ScopeRoster, roster *orgroster.Roster, userID string, resolver *contentKeyMemberResolver) error {
	collector := newOrgDeviceCollector()
	for _, member := range roster.Members() {
		user, err := resolver.resolve(member.UserID, member.RosterRoot)
		if err != nil {
			return err
		}
		admin := member.Role == orgroster.RoleAdmin
		if member.UserID == userID {
			out.CanMint = admin
		}
		for _, d := range user.Devices() {
			if err := collector.add(out, d, admin); err != nil {
				return err
			}
		}
	}
	return collector.finalize(out)
}

func (r *ContentKeyRoster) organization(ctx context.Context, orgID, userID string, own *core.Roster) (contentkeys.ScopeRoster, error) {
	out := contentkeys.ScopeRoster{Scope: contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: orgID}}
	list := connect.NewRequest(&pb.ListOrganizationRosterEntriesRequest{OrganizationId: orgID})
	list.Header().Set("Authorization", "Bearer "+r.Token())
	result, err := r.Client.ListOrganizationRosterEntries(ctx, list)
	if err != nil {
		return out, err
	}
	if _, pinned := r.heads[orgID]; len(result.Msg.Entries) == 0 && !pinned {
		return out, fmt.Errorf("organization %s: %w", orgID, orgroster.ErrEmptyChain)
	}
	candidates, err := r.fetchMemberRosters(ctx, orgID)
	if err != nil {
		return out, err
	}
	var records []orgroster.Record
	for _, e := range result.Msg.Entries {
		if e == nil {
			return out, errors.New("missing organization roster entry")
		}
		records = append(records, orgroster.Record{Entry: e.Entry, Signature: e.Signature})
	}
	var pinned *orgroster.Head
	if h, ok := r.heads[orgID]; ok {
		pinned = &h
	}
	resolver := &contentKeyMemberResolver{
		roster:             r,
		orgID:              orgID,
		userID:             userID,
		own:                own,
		candidates:         candidates,
		users:              make(map[string]*core.Roster),
		allowUnpinnedReset: !hasUnknownOrgEntryKind(records),
	}
	roster, err := orgroster.VerifyAsMember(orgID, records, pinned, orgroster.UserRostersFunc(resolver.resolve), userID)
	if err != nil {
		return out, err
	}
	head := roster.Head()
	remote := result.Msg.Head
	if remote == nil || remote.OrganizationId != orgID || head.Seq != remote.Seq || !bytes.Equal(head.Hash[:], remote.EntryHash) {
		return out, errors.New("organization roster head mismatch")
	}
	if err := collectOrgDevices(&out, roster, userID, resolver); err != nil {
		return out, err
	}
	r.heads[orgID] = head
	for id, user := range resolver.users {
		r.userHeads[orgID+"\x00"+id] = user.Head()
	}
	out.VerifiedRoster = true
	return out, nil
}

type memberRosterCandidate struct {
	msg       *pb.OrganizationMemberRoster
	duplicate bool
}

func (r *ContentKeyRoster) fetchMemberRosters(ctx context.Context, orgID string) (map[string]memberRosterCandidate, error) {
	req := connect.NewRequest(&pb.ListOrganizationMemberRostersRequest{OrganizationId: orgID})
	req.Header().Set("Authorization", "Bearer "+r.Token())
	members, err := r.Client.ListOrganizationMemberRosters(ctx, req)
	if err != nil {
		return nil, err
	}
	candidates := make(map[string]memberRosterCandidate, len(members.Msg.Rosters))
	for _, member := range members.Msg.Rosters {
		if member == nil {
			continue
		}
		if _, exists := candidates[member.UserId]; exists {
			candidates[member.UserId] = memberRosterCandidate{duplicate: true}
			continue
		}
		candidates[member.UserId] = memberRosterCandidate{msg: member}
	}
	return candidates, nil
}

func hasUnknownOrgEntryKind(records []orgroster.Record) bool {
	for _, rec := range records {
		if _, err := orgroster.Decode(rec.Entry); errors.Is(err, orgroster.ErrUnknownEntryKind) {
			return true
		}
	}
	return false
}

func (r *ContentKeyRoster) verifyMemberRoster(orgID, userID string, own *core.Roster, member *pb.OrganizationMemberRoster, expectedRoot [32]byte, allowUnpinnedReset bool) (*core.Roster, error) {
	if member == nil || member.Head == nil || len(member.Entries) == 0 || member.Entries[0] == nil {
		return nil, errors.New("member device roster unavailable")
	}
	// Bind genesis to the organization-pinned root before core.Verify so an
	// unbound or substituted roster cannot spoof core.ErrUnknownEntryKind.
	if core.EntryHash(member.Entries[0].Entry) != expectedRoot {
		return nil, errors.New("member roster root mismatch")
	}
	if member.UserId == userID {
		if own == nil || expectedRoot != own.GenesisHash() {
			return nil, errors.New("owner roster differs from locally verified roster")
		}
	}
	records := make([]core.Record, 0, len(member.Entries))
	for _, e := range member.Entries {
		if e == nil {
			return nil, errors.New("missing member roster entry")
		}
		records = append(records, core.Record{Entry: e.Entry, Signature: e.Signature})
	}
	var pinned *core.Head
	pinID := orgID + "\x00" + member.UserId
	if h, ok := r.userHeads[pinID]; ok {
		pinned = &h
	}
	if member.UserId == userID {
		ownHead := own.Head()
		if pinned == nil || pinned.Seq < ownHead.Seq {
			pinned = &ownHead
		}
	}
	verified, err := verifyBoundMemberRecords(member.UserId, records, pinned, expectedRoot, allowUnpinnedReset)
	if err != nil {
		return nil, err
	}
	// A member roster reset past our pin is never trusted for them.
	if err := verified.RequireTrusted(); err != nil {
		return nil, err
	}
	head := verified.Head()
	if head.Seq != member.Head.Seq || !bytes.Equal(head.Hash[:], member.Head.EntryHash) {
		return nil, errors.New("member roster head mismatch")
	}
	if verified.GenesisHash() != expectedRoot {
		return nil, errors.New("member roster root mismatch")
	}
	if member.UserId == userID && (verified.GenesisHash() != own.GenesisHash() || head != own.Head()) {
		return nil, errors.New("owner roster differs from locally verified roster")
	}
	return verified, nil
}

func verifyBoundMemberRecords(userID string, records []core.Record, pinned *core.Head, expectedRoot [32]byte, allowUnpinnedReset bool) (*core.Roster, error) {
	if pinned != nil {
		return core.Verify(userID, records, pinned)
	}
	// Pin to the organization-bound genesis first so a server-appended
	// self-signed reset followed by an unknown entry kind fails closed
	// instead of returning core.ErrUnknownEntryKind.
	genesisPin := core.Head{Seq: 0, Hash: expectedRoot}
	verified, err := core.Verify(userID, records, &genesisPin)
	if err == nil && allowUnpinnedReset {
		if _, pending := verified.PendingReset(); pending {
			return core.Verify(userID, records, nil)
		}
	}
	return verified, err
}
