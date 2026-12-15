package upstream

import (
	"context"
	"crypto/ed25519"
	"errors"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect"
	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

type OrganizationRosterStore interface {
	List(context.Context) ([]domain.OrganizationRosterSnapshot, error)
	Get(context.Context, string) (domain.OrganizationRosterSnapshot, error)
	Set(context.Context, string, domain.OrganizationRosterSnapshot) error
}

type VerifiedOwnerRoster interface {
	VerifiedRoster(context.Context) (*device.Roster, error)
}

type verifiedOrganization struct {
	roster  *org.Roster
	members map[string]*device.Roster
}

type OrganizationRosterSync struct {
	Client        bossanovav1connect.OrchestratorServiceClient
	Token         func() string
	UserToken     func() string
	Owner         func() deviceroster.Scope
	OwnerRoster   VerifiedOwnerRoster
	StoreForScope func(string) OrganizationRosterStore
	// Signer founds an unfounded roster this daemon's owner alone may found; nil never founds.
	Signer OrganizationRosterSigner

	mu                sync.Mutex
	syncMu            sync.Mutex
	scope             deviceroster.Scope
	verified          map[string]verifiedOrganization
	pendingOrgs       map[string]struct{}
	persisted         map[string]*org.Roster
	revision          uint64
	generations       map[string]uint64
	epoch             uint64
	requests          chan struct{}
	revocations       map[string]map[string]bool
	loadedRevocations bool
	subscribers       map[string]map[chan struct{}]struct{}
	// held keeps each teammate subscriber's authorization from before the last
	// invalidation until no sync owns it any more.
	held map[string]heldSubscriber
	// refreshOwed is set from an epoch invalidation until that epoch's refresh
	// ends or no refresh loop remains to run it.
	refreshOwed bool
	// syncing counts the epoch refreshes and single-org syncs in flight.
	syncing int
	// runners counts the refresh loops that run requested epochs.
	runners int
	// listed is set once the current epoch has recorded its organization list;
	// until then a teammate role cannot account for every organization.
	listed bool
	// listedOrgs is the current epoch's recorded organization list.
	listedOrgs map[string]struct{}
	// problems holds each listed organization whose roster the last sync could not verify.
	problems map[string]domain.OrganizationRosterProblem
}

func (s *OrganizationRosterSync) currentScope() (deviceroster.Scope, error) {
	if s.Owner == nil || s.OwnerRoster == nil || s.StoreForScope == nil {
		return deviceroster.Scope{}, errors.New("organization roster dependencies unavailable")
	}
	scope := s.Owner()
	if scope.UserID == "" || scope.AccountScope == "" {
		return scope, errors.New("organization roster owner unavailable")
	}
	if s.scope != scope {
		s.revokeActiveSubscribersLocked()
		s.revokeHeldSubscribersLocked()
		s.refreshOwed = false
		s.listed = false
		s.listedOrgs = nil
		s.epoch++
		s.scope = scope
		s.verified = make(map[string]verifiedOrganization)
		s.pendingOrgs = make(map[string]struct{})
		s.persisted = make(map[string]*org.Roster)
		s.generations = make(map[string]uint64)
		s.revocations = make(map[string]map[string]bool)
		s.loadedRevocations = false
		s.problems = nil
	}
	return scope, nil
}

func (s *OrganizationRosterSync) Sync(ctx context.Context) error {
	if s == nil {
		return errors.New("organization roster remote unavailable")
	}
	epoch, err := s.invalidateOrganizations()
	if err != nil {
		return err
	}
	return s.syncOrganizations(ctx, epoch)
}

func (s *OrganizationRosterSync) syncOrganizations(ctx context.Context, epoch uint64) (err error) {
	s.beginSync()
	defer s.endRefresh(epoch)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if s.Client == nil || s.UserToken == nil {
		return errors.New("organization roster remote unavailable")
	}
	req := authenticatedRequest(&pb.ListOrganizationsRequest{}, s.UserToken())
	response, err := s.Client.ListOrganizations(ctx, req)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(response.Msg.Organizations))
	for _, organization := range response.Msg.Organizations {
		if id := organization.GetId(); id != "" {
			ids = append(ids, id)
		}
	}
	if err := s.recordEpochOrganizations(epoch, ids); err != nil {
		return err
	}
	var failures []error
	for _, organization := range response.Msg.Organizations {
		id := organization.GetId()
		pending, err := s.organizationPending(id, epoch)
		if err != nil {
			return err
		}
		if !pending {
			continue
		}
		_, err = s.syncOrganization(ctx, id, &epoch, nil)
		var who foundability
		switch {
		case errors.Is(err, errRosterNotFounded):
			var foundErr error
			if who, foundErr = s.foundIfOnlyOwner(ctx, organization); foundErr != nil {
				err = errors.Join(err, foundErr)
			} else if who == foundable {
				_, err = s.syncOrganization(ctx, id, &epoch, nil)
			}
		case err != nil:
			// A reset revoked every device that signed a sole owner's roster.
			if refounded, refoundErr := s.refoundIfOnlyMember(ctx, organization); refoundErr != nil {
				err = errors.Join(err, refoundErr)
			} else if refounded {
				_, err = s.syncOrganization(ctx, id, &epoch, nil)
			}
		}
		s.recordOrganizationProblem(id, err, who)
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func authenticatedRequest[T any](msg *T, token string) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set("Authorization", "Bearer "+token)
	return req
}

func (s *OrganizationRosterSync) SyncOrganization(ctx context.Context, id string) (err error) {
	_, err = s.syncOrganization(ctx, id, nil, nil)
	if !errors.Is(err, errRosterNotFounded) {
		s.recordOrganizationProblem(id, err, 0)
	}
	return err
}

// TrustHead anchors organization id at the roster entry whose hash is head.
// The head must come from a source the owner trusts more than bosso: the
// owner at this machine, or one of the owner's own signing devices after a
// fingerprint comparison with an admin. The anchored chain must list the
// owner's own root as an active member. The anchor is stored with the
// verified snapshot, so later syncs accept the admin-signed chain that
// extends it without the owner ever signing an entry. It returns the
// anchored sequence number.
func (s *OrganizationRosterSync) TrustHead(ctx context.Context, id string, head [32]byte) (uint64, error) {
	if s == nil {
		return 0, errors.New("organization roster remote unavailable")
	}
	seq, err := s.syncOrganization(ctx, id, nil, &head)
	if err == nil {
		s.recordOrganizationProblem(id, nil, 0)
	}
	return seq, err
}

func (s *OrganizationRosterSync) syncOrganization(ctx context.Context, id string, epoch *uint64, trust *[32]byte) (anchored uint64, err error) {
	scope, revision, err := s.invalidateOrganization(id, epoch)
	if err != nil {
		return 0, err
	}
	if epoch == nil {
		defer s.endSync()
		defer func() {
			if err != nil {
				s.retryPendingOrganization(id)
			}
		}()
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if id == "" || s.Client == nil || s.Token == nil {
		return 0, errors.New("organization roster remote unavailable")
	}
	store := s.StoreForScope(scope.AccountScope)
	if store == nil {
		return 0, errors.New("organization roster store unavailable")
	}
	if err := s.loadRevocations(ctx, scope, store); err != nil {
		return 0, err
	}
	previous, err := store.Get(ctx, id)
	if err != nil {
		return 0, err
	}
	next, err := s.fetch(ctx, id)
	if errors.Is(err, errRosterNotFounded) && previous.Head != nil {
		// A roster this daemon verified once never reads as unfounded, so it is never re-founded.
		return 0, org.ErrRollback
	}
	if err != nil {
		return 0, err
	}
	fetched := make(map[string]bool, len(next.Members))
	for user := range next.Members {
		fetched[user] = true
	}
	for user, snapshot := range previous.Members {
		if _, present := next.Members[user]; !present {
			next.Members[user] = snapshot
		}
	}
	next.Anchor = previous.Anchor
	if trust != nil {
		if next.Anchor, err = trustedAnchor(next, *trust); err != nil {
			return 0, err
		}
	}
	verified, err := verifyOrganization(ctx, id, scope.UserID, next, previous, fetched, s.OwnerRoster, trust != nil)
	if err != nil {
		return 0, err
	}
	if s.Owner() != scope {
		return 0, errors.New("organization roster account changed during sync")
	}
	filteredMembers := make(map[string]domain.DeviceRosterSnapshot, len(verified.members))
	for user := range verified.members {
		if snap, ok := next.Members[user]; ok {
			filteredMembers[user] = snap
		}
	}
	next.Members = filteredMembers
	if err := store.Set(ctx, id, next); err != nil {
		return 0, err
	}
	if err := s.rememberRevocations(scope, verified.members); err != nil {
		return 0, err
	}
	if err := s.publishOrganization(scope, id, revision, verified); err != nil {
		return 0, err
	}
	if next.Anchor != nil {
		anchored = next.Anchor.Seq
	}
	return anchored, nil
}

type orgRosterVerifier struct {
	owner             string
	own               *device.Roster
	next              domain.OrganizationRosterSnapshot
	previous          domain.OrganizationRosterSnapshot
	members           map[string]*device.Roster
	freshTrust        bool
	hasUnknownOrgKind bool
}

func (v *orgRosterVerifier) resolveMember(user string, expectedRoot [32]byte) (*device.Roster, error) {
	if r, ok := v.members[user]; ok {
		if r.GenesisHash() != expectedRoot {
			return nil, org.ErrRosterUnavailable
		}
		return r, nil
	}
	snapshot, present := v.next.Members[user]
	if !present || len(snapshot.Entries) == 0 {
		return nil, org.ErrRosterUnavailable
	}
	// Bind genesis to the organization-pinned root before device.Verify so an
	// unbound or substituted roster cannot spoof device.ErrUnknownEntryKind.
	if device.EntryHash(snapshot.Entries[0].Entry) != expectedRoot {
		return nil, org.ErrRosterUnavailable
	}
	var ownerRoster *device.Roster
	if user == v.owner {
		ownerRoster = v.own
	}
	allowUnpinnedReset := !v.freshTrust && !v.hasUnknownOrgKind
	roster, err := verifyMemberRosterWithPolicy(user, snapshot, v.previous.Members[user], ownerRoster, allowUnpinnedReset)
	if err != nil {
		if v.freshTrust && user != v.owner && v.previous.Members[user].Head == nil && errors.Is(err, device.ErrUntrustedReset) {
			return nil, errors.New("trusted organization roster lists a teammate whose devices were reset before this machine pinned their roster")
		}
		return nil, err
	}
	if roster.GenesisHash() != expectedRoot {
		return nil, org.ErrRosterUnavailable
	}
	if v.freshTrust && user != v.owner && v.previous.Members[user].Head == nil && len(roster.Resets()) > 0 {
		return nil, errors.New("trusted organization roster lists a teammate whose devices were reset before this machine pinned their roster")
	}
	v.members[user] = roster
	return roster, nil
}

func (v *orgRosterVerifier) verifyActiveMembers(roster *org.Roster, fetched map[string]bool) error {
	for _, member := range roster.Members() {
		if !fetched[member.UserID] {
			return org.ErrRosterUnavailable
		}
		r, err := v.resolveMember(member.UserID, member.RosterRoot)
		if err != nil {
			return err
		}
		if r.GenesisHash() != member.RosterRoot {
			return org.ErrRosterUnavailable
		}
	}
	return nil
}

func collectHistoricalMemberRoots(roster *org.Roster, records []org.Record) (map[string][][32]byte, error) {
	roots := make(map[string][][32]byte)
	for _, rec := range records {
		entry, err := org.Decode(rec.Entry)
		if err != nil {
			return nil, err
		}
		if entry.Kind != org.KindFound && entry.Kind != org.KindAddMember && entry.Kind != org.KindRefound {
			continue
		}
		if _, _, active := roster.Role(entry.Subject.UserID); active {
			continue
		}
		var root [32]byte
		copy(root[:], entry.Subject.RosterRoot)
		roots[entry.Subject.UserID] = append(roots[entry.Subject.UserID], root)
	}
	return roots, nil
}

func (v *orgRosterVerifier) verifyHistoricalMembers(roster *org.Roster, records []org.Record) error {
	rootsByUser, err := collectHistoricalMemberRoots(roster, records)
	if err != nil {
		return err
	}
	for user, roots := range rootsByUser {
		if err := v.verifyHistoricalMember(user, roots); err != nil {
			return err
		}
	}
	for user, prev := range v.previous.Members {
		if _, ok := v.members[user]; ok || prev.Head == nil {
			continue
		}
		if err := v.verifyPinnedMember(user, prev); err != nil {
			return err
		}
	}
	return nil
}

func (v *orgRosterVerifier) verifyHistoricalMember(user string, roots [][32]byte) error {
	prev, hasPrev := v.previous.Members[user]
	pinned := hasPrev && prev.Head != nil
	snapshot, present := v.next.Members[user]
	if !present || len(snapshot.Entries) == 0 {
		if pinned {
			return device.ErrRollback
		}
		return nil
	}
	snapGenesis := device.EntryHash(snapshot.Entries[0].Entry)
	if pinned && len(prev.Entries) > 0 && snapGenesis != device.EntryHash(prev.Entries[0].Entry) {
		return device.ErrRollback
	}
	if !slices.Contains(roots, snapGenesis) {
		if pinned {
			return device.ErrRollback
		}
		return nil
	}
	_, err := v.resolveMember(user, snapGenesis)
	return err
}

func (v *orgRosterVerifier) verifyPinnedMember(user string, prev domain.DeviceRosterSnapshot) error {
	snapshot, present := v.next.Members[user]
	if !present || len(snapshot.Entries) == 0 || len(prev.Entries) == 0 {
		return device.ErrRollback
	}
	expectedRoot := device.EntryHash(prev.Entries[0].Entry)
	if device.EntryHash(snapshot.Entries[0].Entry) != expectedRoot {
		return device.ErrRollback
	}
	_, err := v.resolveMember(user, expectedRoot)
	return err
}

func verifyOrganization(ctx context.Context, id, owner string, next, previous domain.OrganizationRosterSnapshot, fetched map[string]bool, source VerifiedOwnerRoster, freshTrust bool) (verifiedOrganization, error) {
	out := verifiedOrganization{members: make(map[string]*device.Roster)}
	if next.Head == nil {
		return out, org.ErrRollback
	}
	own, err := source.VerifiedRoster(ctx)
	if err != nil || own == nil || own.UserScope() != owner {
		return out, errors.New("verified owner roster unavailable")
	}
	if err := own.RequireTrusted(); err != nil {
		return out, err
	}
	records := make([]org.Record, 0, len(next.Records))
	for _, r := range next.Records {
		records = append(records, org.Record{Entry: r.Entry, Signature: r.Signature})
	}
	verifier := &orgRosterVerifier{
		owner:             owner,
		own:               own,
		next:              next,
		previous:          previous,
		members:           out.members,
		freshTrust:        freshTrust,
		hasUnknownOrgKind: hasUnknownOrgEntryKind(records),
	}
	pinned, err := verificationPin(records, previous.Head, next.Anchor, freshTrust)
	if err != nil {
		return out, err
	}
	// The owner trusts their own refound once they trusted the reset behind it.
	roster, err := org.VerifyAsMember(id, records, pinned, org.UserRostersFunc(verifier.resolveMember), owner)
	if err != nil {
		return out, err
	}
	if roster.Head() != (org.Head{Seq: next.Head.Seq, Hash: next.Head.EntryHash}) {
		return out, errors.New("organization roster head mismatch")
	}
	if err := verifier.verifyActiveMembers(roster, fetched); err != nil {
		return out, err
	}
	if err := verifier.verifyHistoricalMembers(roster, records); err != nil {
		return out, err
	}
	if freshTrust {
		if err := requireFreshAnchorTrusted(records, next.Anchor, owner, out.members, previous.Members); err != nil {
			return out, err
		}
	}
	_, root, active := roster.Role(owner)
	if active && root != own.GenesisHash() {
		return out, errors.New("organization owner root mismatch")
	}
	if freshTrust && !active {
		return out, errors.New("trusted organization roster does not list this machine's owner")
	}
	if !anchoredOrganization(records, next.Anchor) && !ownerEndorsedOrganization(records, own, pinned) {
		return out, errRosterNotAnchored
	}
	out.roster = roster
	return out, nil
}

func (s *OrganizationRosterSync) Get(ctx context.Context, id string) (*domain.ViewerDeviceApproval, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	scope, err := s.currentScope()
	if err != nil {
		return nil, domain.ErrNotFound
	}
	if _, err := s.OwnerRoster.VerifiedRoster(ctx); err != nil {
		return nil, domain.ErrNotFound
	}
	if state, ok := s.lookupTeammateLocked(scope.UserID, id); ok {
		return &domain.ViewerDeviceApproval{
			ViewerDeviceID:   id,
			PublicKey:        state.device.SealingPub,
			SigningPublicKey: state.device.SigningPub,
			IsTeammate:       true,
			TeammateRole:     string(state.role),
		}, nil
	}
	return nil, domain.ErrNotFound
}

func (s *OrganizationRosterSync) Subscribe(id string) (<-chan struct{}, func()) {
	if s == nil {
		return make(chan struct{}), func() {}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan struct{})
	if s.subscribers == nil {
		s.subscribers = make(map[string]map[chan struct{}]struct{})
	}
	if s.subscribers[id] == nil {
		s.subscribers[id] = make(map[chan struct{}]struct{})
	}
	s.subscribers[id][ch] = struct{}{}
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subscribers[id], ch)
		if len(s.subscribers[id]) == 0 {
			delete(s.subscribers, id)
		}
	}
}

// AdminSigningKey returns the verified Ed25519 signing public key for deviceID
// on approverUserID's device roster iff organizationID's verified roster lists
// approverUserID as an active admin and pins that device roster's root.
func (s *OrganizationRosterSync) AdminSigningKey(ctx context.Context, organizationID, approverUserID, deviceID string) (ed25519.PublicKey, error) {
	if s == nil || organizationID == "" || approverUserID == "" || deviceID == "" {
		return nil, errors.New("organization admin verifier unavailable")
	}
	lookup := func() (ed25519.PublicKey, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		scope, err := s.currentScope()
		if err != nil {
			return nil, err
		}
		vo, ok := s.verified[organizationID]
		if !ok || vo.roster == nil {
			return nil, errors.New("verified organization roster unavailable")
		}
		if _, _, active := vo.roster.Role(scope.UserID); !active {
			return nil, errors.New("local user is not an active organization member")
		}
		role, root, active := vo.roster.Role(approverUserID)
		if !active || role != org.RoleAdmin {
			return nil, errors.New("approver is not an active organization admin")
		}
		memberRoster := vo.members[approverUserID]
		if memberRoster == nil || memberRoster.GenesisHash() != root {
			return nil, errors.New("approver device roster unavailable or root mismatch")
		}
		dev, ok := memberRoster.Active(deviceID)
		if !ok || !dev.CanSign() {
			return nil, errors.New("approver device is not an active signing device")
		}
		if s.revocations[approverUserID][string(dev.SigningPub)] {
			return nil, errors.New("approver device signing key is revoked")
		}
		return append(ed25519.PublicKey(nil), dev.SigningPub...), nil
	}
	if pub, err := lookup(); err == nil {
		return pub, nil
	}
	if err := s.SyncOrganization(ctx, organizationID); err != nil {
		return nil, err
	}
	return lookup()
}

func verifyMemberRoster(user string, snapshot, previous domain.DeviceRosterSnapshot) (*device.Roster, error) {
	return verifyMemberRosterWithPolicy(user, snapshot, previous, nil, true)
}

func verifyMemberRosterWithPolicy(user string, snapshot, previous domain.DeviceRosterSnapshot, own *device.Roster, allowUnpinnedReset bool) (*device.Roster, error) {
	var pinned *device.Head
	if old := previous.Head; old != nil {
		pinned = &device.Head{Seq: old.Seq, Hash: old.EntryHash}
	}
	if own != nil {
		head := own.Head()
		if pinned == nil || pinned.Seq < head.Seq {
			pinned = &head
		}
	}
	records := make([]device.Record, 0, len(snapshot.Entries))
	for _, record := range snapshot.Entries {
		records = append(records, device.Record{Entry: record.Entry, Signature: record.Signature})
	}
	var roster *device.Roster
	var err error
	if pinned != nil || len(records) == 0 {
		roster, err = device.Verify(user, records, pinned)
	} else {
		// Pin to the member's genesis first so a server-appended self-signed
		// reset followed by an unknown entry kind fails closed instead of
		// returning device.ErrUnknownEntryKind.
		genesisPin := device.Head{Seq: 0, Hash: device.EntryHash(records[0].Entry)}
		roster, err = device.Verify(user, records, &genesisPin)
		if err == nil && allowUnpinnedReset {
			if _, pending := roster.PendingReset(); pending {
				roster, err = device.Verify(user, records, nil)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	// A teammate cannot re-trust a member's reset, so it fails closed.
	if err := roster.RequireTrusted(); err != nil {
		return nil, err
	}
	if snapshot.Head == nil || roster.Head() != (device.Head{Seq: snapshot.Head.Seq, Hash: snapshot.Head.EntryHash}) {
		return nil, errors.New("member roster head mismatch")
	}
	if own != nil && roster.GenesisHash() != own.GenesisHash() {
		return nil, errors.New("owner roster root mismatch")
	}
	return roster, nil
}

func ownerEndorsedOrganization(records []org.Record, own *device.Roster, pinned *org.Head) bool {
	for _, record := range records {
		entry, err := org.Decode(record.Entry)
		if err != nil || entry.SignerUserID != own.UserScope() {
			continue
		}
		for _, signer := range own.Devices() {
			// A previously authenticated prefix keeps its endorsement after key rotation.
			trustedPrefix := pinned != nil && entry.Seq <= pinned.Seq
			if signer.ID == entry.SignerDeviceID && signer.Kind.CanSign() && (signer.Active || trustedPrefix) && len(signer.SigningPub) == ed25519.PublicKeySize && ed25519.Verify(signer.SigningPub, record.Entry, record.Signature) {
				return true
			}
		}
	}
	return false
}

// requireAnchorSignerNeverReset refuses a fresh anchor signed by a teammate
// whose device roster was ever reset. The owner matched that teammate by genesis
// fingerprint, which does not vouch for keys a self-signed reset brought in, and
// bosso alone can append one. The pinned prefix skips signature checks, so the
// anchor entry must also verify against an active signing device of the served
// roster: a roster cut off before its reset lacks the key the reset brought in.
func requireAnchorSignerNeverReset(records []org.Record, anchor *domain.DeviceRosterHead, owner string, members map[string]*device.Roster) error {
	if anchor == nil || anchor.Seq >= uint64(len(records)) {
		return org.ErrRollback
	}
	entry, err := org.Decode(records[anchor.Seq].Entry)
	if err != nil {
		return err
	}
	if entry.SignerUserID == owner {
		return nil
	}
	signer := members[entry.SignerUserID]
	if signer == nil {
		return org.ErrRosterUnavailable
	}
	if len(signer.Resets()) > 0 {
		return errors.New("trusted organization roster head was signed by a teammate whose devices were reset")
	}
	dev, ok := signer.Active(entry.SignerDeviceID)
	if !ok || !dev.CanSign() || !ed25519.Verify(dev.SigningPub, records[anchor.Seq].Entry, records[anchor.Seq].Signature) {
		return errors.New("trusted organization roster head is not signed by an active device of its signer")
	}
	return nil
}

// requireFreshAnchorTrusted applies the checks a freshly trusted anchor needs
// before its unverified prefix is accepted.
func requireFreshAnchorTrusted(records []org.Record, anchor *domain.DeviceRosterHead, owner string, members map[string]*device.Roster, previous map[string]domain.DeviceRosterSnapshot) error {
	if err := requireAnchorSignerNeverReset(records, anchor, owner, members); err != nil {
		return err
	}
	return requireTeammateResetsPinned(owner, members, previous)
}

// requireTeammateResetsPinned refuses a fresh anchor while a teammate's device
// roster carries a reset this daemon never pinned. With no pin, device.Verify
// trusts a self-signed reset bosso can append, and the anchor's prefix skips
// the signature checks that would expose the keys it brought in.
func requireTeammateResetsPinned(owner string, members map[string]*device.Roster, previous map[string]domain.DeviceRosterSnapshot) error {
	for user, roster := range members {
		if user != owner && previous[user].Head == nil && len(roster.Resets()) > 0 {
			return errors.New("trusted organization roster lists a teammate whose devices were reset before this machine pinned their roster")
		}
	}
	return nil
}

// trustedAnchor locates the entry whose hash is head in next's chain.
func trustedAnchor(next domain.OrganizationRosterSnapshot, head [32]byte) (*domain.DeviceRosterHead, error) {
	for seq, record := range next.Records {
		if org.EntryHash(record.Entry) == head {
			return &domain.DeviceRosterHead{Seq: uint64(seq), EntryHash: head, VerifiedAt: time.Now().UTC()}, nil
		}
	}
	return nil, errors.New("organization roster does not contain the trusted head")
}

// anchoredOrganization reports whether records still pass through the stored
// trusted anchor. Verify has already checked every link of records.
func anchoredOrganization(records []org.Record, anchor *domain.DeviceRosterHead) bool {
	return anchor != nil && anchor.Seq < uint64(len(records)) && org.EntryHash(records[anchor.Seq].Entry) == anchor.EntryHash
}

// verificationPin picks the head below which records are not re-verified. A
// fresh trust anchor vouches for its own prefix; the previously verified head
// still has to lie on the chain, so trusting cannot roll the roster back.
func verificationPin(records []org.Record, previous, anchor *domain.DeviceRosterHead, freshTrust bool) (*org.Head, error) {
	var pinned *org.Head
	if previous != nil {
		pinned = &org.Head{Seq: previous.Seq, Hash: previous.EntryHash}
	}
	if !freshTrust || anchor == nil {
		return pinned, nil
	}
	if pinned != nil {
		if pinned.Seq >= uint64(len(records)) {
			return nil, org.ErrRollback
		}
		if org.EntryHash(records[pinned.Seq].Entry) != pinned.Hash {
			return nil, org.ErrFork
		}
		if pinned.Seq >= anchor.Seq {
			return pinned, nil
		}
	}
	return &org.Head{Seq: anchor.Seq, Hash: anchor.EntryHash}, nil
}
