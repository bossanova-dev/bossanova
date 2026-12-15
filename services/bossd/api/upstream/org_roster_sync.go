package upstream

import (
	"context"
	"crypto/ed25519"
	"errors"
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
		err = s.syncOrganization(ctx, id, &epoch)
		var who foundability
		if errors.Is(err, errRosterNotFounded) {
			var foundErr error
			if who, foundErr = s.foundIfOnlyOwner(ctx, organization); foundErr != nil {
				err = errors.Join(err, foundErr)
			} else if who == foundable {
				err = s.syncOrganization(ctx, id, &epoch)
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
	err = s.syncOrganization(ctx, id, nil)
	if !errors.Is(err, errRosterNotFounded) {
		s.recordOrganizationProblem(id, err, 0)
	}
	return err
}

func (s *OrganizationRosterSync) syncOrganization(ctx context.Context, id string, epoch *uint64) (err error) {
	scope, revision, err := s.invalidateOrganization(id, epoch)
	if err != nil {
		return err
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
		return errors.New("organization roster remote unavailable")
	}
	store := s.StoreForScope(scope.AccountScope)
	if store == nil {
		return errors.New("organization roster store unavailable")
	}
	if err := s.loadRevocations(ctx, scope, store); err != nil {
		return err
	}
	previous, err := store.Get(ctx, id)
	if err != nil {
		return err
	}
	next, err := s.fetch(ctx, id)
	if errors.Is(err, errRosterNotFounded) && previous.Head != nil {
		// A roster this daemon verified once never reads as unfounded, so it is never re-founded.
		return org.ErrRollback
	}
	if err != nil {
		return err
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
	verified, err := verifyOrganization(ctx, id, scope.UserID, next, previous, fetched, s.OwnerRoster)
	if err != nil {
		return err
	}
	if s.Owner() != scope {
		return errors.New("organization roster account changed during sync")
	}
	if err := store.Set(ctx, id, next); err != nil {
		return err
	}
	if err := s.rememberRevocations(scope, verified.members); err != nil {
		return err
	}
	return s.publishOrganization(scope, id, revision, verified)
}

func verifyOrganization(ctx context.Context, id, owner string, next, previous domain.OrganizationRosterSnapshot, fetched map[string]bool, source VerifiedOwnerRoster) (verifiedOrganization, error) {
	out := verifiedOrganization{members: make(map[string]*device.Roster)}
	if next.Head == nil {
		return out, org.ErrRollback
	}
	own, err := source.VerifiedRoster(ctx)
	if err != nil || own == nil || own.UserScope() != owner {
		return out, errors.New("verified owner roster unavailable")
	}
	for user, snapshot := range next.Members {
		var ownerRoster *device.Roster
		if user == owner {
			ownerRoster = own
		}
		roster, err := verifyMemberRoster(user, snapshot, previous.Members[user], ownerRoster)
		if err != nil {
			return out, err
		}
		out.members[user] = roster
	}

	records := make([]org.Record, 0, len(next.Records))
	for _, r := range next.Records {
		records = append(records, org.Record{Entry: r.Entry, Signature: r.Signature})
	}
	var pinned *org.Head
	if previous.Head != nil {
		pinned = &org.Head{Seq: previous.Head.Seq, Hash: previous.Head.EntryHash}
	}
	roster, err := org.Verify(id, records, pinned, org.UserRostersFunc(func(user string, root [32]byte) (*device.Roster, error) {
		r := out.members[user]
		if r == nil || r.GenesisHash() != root {
			return nil, org.ErrRosterUnavailable
		}
		return r, nil
	}))
	if err != nil {
		return out, err
	}
	if roster.Head() != (org.Head{Seq: next.Head.Seq, Hash: next.Head.EntryHash}) {
		return out, errors.New("organization roster head mismatch")
	}
	for _, member := range roster.Members() {
		r := out.members[member.UserID]
		if !fetched[member.UserID] || r == nil || r.GenesisHash() != member.RosterRoot {
			return out, org.ErrRosterUnavailable
		}
	}
	if _, root, active := roster.Role(owner); active && root != own.GenesisHash() {
		return out, errors.New("organization owner root mismatch")
	}
	if !ownerEndorsedOrganization(records, own, pinned) {
		return out, errors.New("organization roster lacks active owner endorsement")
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

func verifyMemberRoster(user string, snapshot, previous domain.DeviceRosterSnapshot, own *device.Roster) (*device.Roster, error) {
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
	roster, err := device.Verify(user, records, pinned)
	if err != nil {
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
