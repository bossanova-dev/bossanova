package upstream

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

// foundingCloud is bosso for one organization with no roster yet. Like bosso it
// accepts a genesis only while the organization has no head.
type foundingCloud struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	mu           sync.Mutex
	organization *pb.Organization
	owners       []string
	records      []org.Record
	members      []*pb.OrganizationMemberRoster
	appends      int
}

func (c *foundingCloud) ListOrganizations(context.Context, *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	return connect.NewResponse(&pb.ListOrganizationsResponse{Organizations: []*pb.Organization{c.organization}}), nil
}

func (c *foundingCloud) ListOrganizationMembers(context.Context, *connect.Request[pb.ListOrganizationMembersRequest]) (*connect.Response[pb.ListOrganizationMembersResponse], error) {
	out := &pb.ListOrganizationMembersResponse{}
	for _, owner := range c.owners {
		out.Members = append(out.Members, &pb.OrganizationMember{UserId: owner, Role: pb.MemberRole_MEMBER_ROLE_OWNER})
	}
	out.Members = append(out.Members, &pb.OrganizationMember{UserId: "teammate", Role: pb.MemberRole_MEMBER_ROLE_USER})
	return connect.NewResponse(out), nil
}

func (c *foundingCloud) ListOrganizationRosterEntries(context.Context, *connect.Request[pb.ListOrganizationRosterEntriesRequest]) (*connect.Response[pb.ListOrganizationRosterEntriesResponse], error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := &pb.ListOrganizationRosterEntriesResponse{}
	for _, r := range c.records {
		out.Entries = append(out.Entries, &pb.OrganizationRosterEntry{Entry: r.Entry, Signature: r.Signature})
	}
	if len(c.records) > 0 {
		h := org.EntryHash(c.records[len(c.records)-1].Entry)
		out.Head = &pb.OrganizationRosterHead{OrganizationId: c.organization.Id, Seq: uint64(len(c.records) - 1), EntryHash: h[:]}
	}
	return connect.NewResponse(out), nil
}

func (c *foundingCloud) ListOrganizationMemberRosters(context.Context, *connect.Request[pb.ListOrganizationMemberRostersRequest]) (*connect.Response[pb.ListOrganizationMemberRostersResponse], error) {
	response := connect.NewResponse(&pb.ListOrganizationMemberRostersResponse{Rosters: c.members})
	response.Header().Set(org.MemberDeviceRevocationHeader, "1")
	return response, nil
}

func (c *foundingCloud) AppendOrganizationRosterEntry(_ context.Context, req *connect.Request[pb.AppendOrganizationRosterEntryRequest]) (*connect.Response[pb.AppendOrganizationRosterEntryResponse], error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, err := org.Decode(req.Msg.Entry)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if len(c.records) > 0 || entry.Seq != 0 || len(req.Msg.ExpectedPrevHash) != 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("organization roster head mismatch"))
	}
	c.appends++
	c.records = append(c.records, org.Record{Entry: req.Msg.Entry, Signature: req.Msg.Signature})
	return connect.NewResponse(&pb.AppendOrganizationRosterEntryResponse{}), nil
}

func (c *foundingCloud) state() (records, appends int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.records), c.appends
}

// foundingSigner signs as deviceroster.Service does: it names its own device and, for a genesis, its own root.
type foundingSigner struct {
	key    ed25519.PrivateKey
	roster *device.Roster
}

func (s foundingSigner) SignOrganizationEntry(_ context.Context, raw []byte) (org.Record, error) {
	entry, err := org.Decode(raw)
	if err != nil {
		return org.Record{}, err
	}
	entry.SignerUserID = s.roster.UserScope()
	entry.SignerDeviceID = s.roster.Devices()[0].ID
	if entry.Kind == org.KindFound {
		root := s.roster.GenesisHash()
		entry.Subject = org.Subject{UserID: entry.SignerUserID, Role: org.RoleAdmin, RosterRoot: root[:]}
	}
	return org.Sign(entry, s.key)
}

func foundingFixture(t *testing.T, organization *pb.Organization, owners ...string) (*foundingCloud, func() *OrganizationRosterSync) {
	t.Helper()
	key, owner, ownerWire := organizationSyncUser(t, "owner", 41)
	_, _, teammateWire := organizationSyncUser(t, "teammate", 42)
	cloud := &foundingCloud{organization: organization, owners: owners, members: []*pb.OrganizationMemberRoster{ownerWire, teammateWire}}
	_, handler := bossanovav1connect.NewOrchestratorServiceHandler(cloud)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	daemon := func() *OrganizationRosterSync {
		store := &organizationSyncStore{snapshots: make(map[string]domain.OrganizationRosterSnapshot)}
		return &OrganizationRosterSync{
			Client: bossanovav1connect.NewOrchestratorServiceClient(server.Client(), server.URL), Token: func() string { return "daemon" }, UserToken: func() string { return "user" },
			Owner:       func() deviceroster.Scope { return deviceroster.Scope{UserID: "owner", AccountScope: "local-account"} },
			OwnerRoster: organizationSyncOwner{owner}, Signer: foundingSigner{key: key, roster: owner},
			StoreForScope: func(string) OrganizationRosterStore { return store },
		}
	}
	return cloud, daemon
}

func ownedOrganization(members int32) *pb.Organization {
	return &pb.Organization{Id: "org", CallerRole: pb.MemberRole_MEMBER_ROLE_OWNER, MemberCount: members}
}

func TestOrgRosterSyncFoundsWhenOwnerIsOnlyPossibleFounder_TerminalEncryption_AC301301(t *testing.T) {
	personalOwner := "owner"
	cases := map[string]struct {
		organization *pb.Organization
		owners       []string
	}{
		"sole member":                   {organization: ownedOrganization(1), owners: []string{"owner"}},
		"sole owner among members":      {organization: ownedOrganization(3), owners: []string{"owner"}},
		"personal organization":         {organization: &pb.Organization{Id: "org", CallerRole: pb.MemberRole_MEMBER_ROLE_OWNER, IsPersonal: true, MemberCount: 2, PersonalUserId: &personalOwner}},
		"personal organization, legacy": {organization: &pb.Organization{Id: "org", CallerRole: pb.MemberRole_MEMBER_ROLE_OWNER, IsPersonal: true, MemberCount: 1}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cloud, daemon := foundingFixture(t, tc.organization, tc.owners...)
			sync := daemon()
			if err := sync.Sync(t.Context()); err != nil {
				t.Fatalf("Sync: %v", err)
			}
			if records, appends := cloud.state(); records != 1 || appends != 1 {
				t.Fatalf("founding wrote %d records in %d appends, want one genesis", records, appends)
			}
			if problems := sync.Problems(); len(problems) != 0 {
				t.Fatalf("founded roster still reports problems: %+v", problems)
			}
			if err := sync.Sync(t.Context()); err != nil {
				t.Fatalf("second Sync: %v", err)
			}
			if _, appends := cloud.state(); appends != 1 {
				t.Fatalf("a founded roster was founded again (%d appends)", appends)
			}
			roster, err := org.Verify("org", cloud.records, nil, org.UserRostersFunc(func(string, [32]byte) (*device.Roster, error) {
				return sync.OwnerRoster.(organizationSyncOwner).roster, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			if role, _, active := roster.Role("owner"); !active || role != org.RoleAdmin || len(roster.Members()) != 1 {
				t.Fatalf("genesis does not name the owner as only admin: %+v", roster.Members())
			}
		})
	}
}

func TestOrgRosterSyncLeavesFoundingToOwnersOtherwise_TerminalEncryption_AC301301(t *testing.T) {
	cases := map[string]struct {
		organization *pb.Organization
		owners       []string
		remedy       string
	}{
		"several owners": {organization: ownedOrganization(3), owners: []string{"owner", "other-owner"}, remedy: "several owners"},
		"not an owner":   {organization: &pb.Organization{Id: "org", CallerRole: pb.MemberRole_MEMBER_ROLE_USER, MemberCount: 2}, owners: []string{"other-owner"}, remedy: "An owner of this organization"},
		"someone else's personal organization": {organization: func() *pb.Organization {
			other := "other-owner"
			return &pb.Organization{Id: "org", CallerRole: pb.MemberRole_MEMBER_ROLE_OWNER, IsPersonal: true, MemberCount: 2, PersonalUserId: &other}
		}(), owners: []string{"owner", "other-owner"}, remedy: "several owners"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cloud, daemon := foundingFixture(t, tc.organization, tc.owners...)
			sync := daemon()
			if err := sync.Sync(t.Context()); !errors.Is(err, errRosterNotFounded) {
				t.Fatalf("Sync err = %v, want not founded", err)
			}
			if records, _ := cloud.state(); records != 0 {
				t.Fatal("a daemon founded a roster another owner could have founded")
			}
			problems := sync.Problems()
			if len(problems) != 1 || problems[0].OrganizationID != "org" || !strings.Contains(problems[0].Remedy, tc.remedy) || !strings.Contains(problems[0].Remedy, "boss org roster found --org org") {
				t.Fatalf("problems = %+v, want the founding remedy", problems)
			}
		})
	}
}

func TestOrgRosterSyncNeverRefoundsAVerifiedRoster_TerminalEncryption_AC301301(t *testing.T) {
	cloud, daemon := foundingFixture(t, ownedOrganization(1), "owner")
	sync := daemon()
	if err := sync.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	cloud.mu.Lock()
	cloud.records = nil
	cloud.mu.Unlock()
	if err := sync.Sync(t.Context()); !errors.Is(err, org.ErrRollback) {
		t.Fatalf("an erased roster read as %v, want a rollback", err)
	}
	if _, appends := cloud.state(); appends != 1 {
		t.Fatalf("an erased verified roster was founded again (%d appends)", appends)
	}
	if problems := sync.Problems(); len(problems) != 1 || !strings.Contains(problems[0].Remedy, "Compare heads") {
		t.Fatalf("problems = %+v, want the rollback remedy", problems)
	}
}

func TestOrgRosterSyncConcurrentDaemonsFoundOnce_TerminalEncryption_AC301301(t *testing.T) {
	cloud, daemon := foundingFixture(t, ownedOrganization(1), "owner")
	daemons := []*OrganizationRosterSync{daemon(), daemon(), daemon()}
	var wg sync.WaitGroup
	errs := make([]error, len(daemons))
	for i, d := range daemons {
		wg.Go(func() { errs[i] = d.Sync(t.Context()) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("daemon %d: %v", i, err)
		}
	}
	if records, appends := cloud.state(); records != 1 || appends != 1 {
		t.Fatalf("concurrent daemons wrote %d records in %d appends, want one genesis", records, appends)
	}
	for i, d := range daemons {
		if problems := d.Problems(); len(problems) != 0 {
			t.Fatalf("daemon %d still reports %+v", i, problems)
		}
	}
}

func TestOrgRosterSyncRefusesAGenesisNotNamingTheOwner(t *testing.T) {
	cloud, daemon := foundingFixture(t, ownedOrganization(1), "owner")
	sync := daemon()
	otherKey, other, _ := organizationSyncUser(t, "intruder", 77)
	sync.Signer = foundingSigner{key: otherKey, roster: other}
	if err := sync.Sync(t.Context()); err == nil {
		t.Fatal("Sync accepted a genesis signed for another user")
	}
	if records, _ := cloud.state(); records != 0 {
		t.Fatal("a genesis that does not name this owner was published")
	}
}
