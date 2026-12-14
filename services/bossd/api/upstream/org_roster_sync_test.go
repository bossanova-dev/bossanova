package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	org "github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/clocktest"
	"github.com/recurser/bossalib/kit/config"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/streamseal"
)

type organizationSyncCloud struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	records []org.Record
	members []*pb.OrganizationMemberRoster
	legacy  bool
}

func (s *organizationSyncCloud) ListOrganizations(context.Context, *connect.Request[pb.ListOrganizationsRequest]) (*connect.Response[pb.ListOrganizationsResponse], error) {
	return connect.NewResponse(&pb.ListOrganizationsResponse{Organizations: []*pb.Organization{{Id: "org"}}}), nil
}
func (s *organizationSyncCloud) ListOrganizationRosterEntries(context.Context, *connect.Request[pb.ListOrganizationRosterEntriesRequest]) (*connect.Response[pb.ListOrganizationRosterEntriesResponse], error) {
	out := &pb.ListOrganizationRosterEntriesResponse{}
	for _, r := range s.records {
		out.Entries = append(out.Entries, &pb.OrganizationRosterEntry{Entry: r.Entry, Signature: r.Signature})
	}
	if len(s.records) > 0 {
		h := org.EntryHash(s.records[len(s.records)-1].Entry)
		out.Head = &pb.OrganizationRosterHead{OrganizationId: "org", Seq: uint64(len(s.records) - 1), EntryHash: h[:]}
	}
	return connect.NewResponse(out), nil
}
func (s *organizationSyncCloud) ListOrganizationMemberRosters(context.Context, *connect.Request[pb.ListOrganizationMemberRostersRequest]) (*connect.Response[pb.ListOrganizationMemberRostersResponse], error) {
	response := connect.NewResponse(&pb.ListOrganizationMemberRostersResponse{Rosters: s.members})
	if !s.legacy {
		response.Header().Set(org.MemberDeviceRevocationHeader, "1")
	}
	return response, nil
}

type organizationSyncStore struct {
	snapshots map[string]domain.OrganizationRosterSnapshot
}

func (s *organizationSyncStore) List(context.Context) ([]domain.OrganizationRosterSnapshot, error) {
	var out []domain.OrganizationRosterSnapshot
	for _, snapshot := range s.snapshots {
		out = append(out, snapshot)
	}
	return out, nil
}
func (s *organizationSyncStore) Get(_ context.Context, id string) (domain.OrganizationRosterSnapshot, error) {
	return s.snapshots[id], nil
}
func (s *organizationSyncStore) Set(_ context.Context, id string, v domain.OrganizationRosterSnapshot) error {
	s.snapshots[id] = v
	return nil
}

type organizationSyncOwner struct{ roster *device.Roster }

func (s organizationSyncOwner) VerifiedRoster(context.Context) (*device.Roster, error) {
	return s.roster, nil
}

func organizationSyncUser(t *testing.T, user string, seed byte) (ed25519.PrivateKey, *device.Roster, *pb.OrganizationMemberRoster) {
	t.Helper()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, 32))
	id, err := device.DeviceID(key.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	sealing, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{seed}, 32))
	if err != nil {
		t.Fatal(err)
	}
	rec, err := device.Sign(device.Entry{SealingPub: sealing.PublicKey().Bytes(), UserScope: user, Kind: device.KindGenesis, DeviceID: id, DeviceKind: device.DeviceKindCLI, SigningPub: key.Public().(ed25519.PublicKey), Signer: id, CreatedAt: 1}, key)
	if err != nil {
		t.Fatal(err)
	}
	roster, err := device.Verify(user, []device.Record{rec}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := roster.Head()
	return key, roster, &pb.OrganizationMemberRoster{UserId: user, Entries: []*pb.DeviceRosterEntry{{Seq: 0, Entry: rec.Entry, Signature: rec.Signature, EntryHash: h.Hash[:]}}, Head: &pb.DeviceRosterHead{Seq: h.Seq, EntryHash: h.Hash[:]}}
}
func organizationSyncFixture(t *testing.T) (*OrganizationRosterSync, *organizationSyncCloud, *organizationSyncStore, ed25519.PrivateKey, *device.Roster) {
	t.Helper()
	ownerKey, owner, ownerWire := organizationSyncUser(t, "owner", 41)
	teammateKey, teammate, teammateWire := organizationSyncUser(t, "teammate", 42)
	root := owner.GenesisHash()
	signer := owner.Devices()[0].ID
	found, err := org.Sign(org.Entry{OrganizationID: "org", Kind: org.KindFound, Subject: org.Subject{UserID: "owner", Role: org.RoleAdmin, RosterRoot: root[:]}, CreatedAt: 1, SignerUserID: "owner", SignerDeviceID: signer}, ownerKey)
	if err != nil {
		t.Fatal(err)
	}
	prev := org.EntryHash(found.Entry)
	root = teammate.GenesisHash()
	add, err := org.Sign(org.Entry{OrganizationID: "org", Seq: 1, PrevHash: prev[:], Kind: org.KindAddMember, Subject: org.Subject{UserID: "teammate", Role: org.RoleMember, RosterRoot: root[:]}, CreatedAt: 2, SignerUserID: "owner", SignerDeviceID: signer}, ownerKey)
	if err != nil {
		t.Fatal(err)
	}
	cloud := &organizationSyncCloud{records: []org.Record{found, add}, members: []*pb.OrganizationMemberRoster{ownerWire, teammateWire}}
	_, handler := bossanovav1connect.NewOrchestratorServiceHandler(cloud)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	store := &organizationSyncStore{snapshots: make(map[string]domain.OrganizationRosterSnapshot)}
	sync := &OrganizationRosterSync{Client: bossanovav1connect.NewOrchestratorServiceClient(server.Client(), server.URL), Token: func() string { return "daemon" }, UserToken: func() string { return "user" }, Owner: func() deviceroster.Scope { return deviceroster.Scope{UserID: "owner", AccountScope: "local-account"} }, OwnerRoster: organizationSyncOwner{owner}, StoreForScope: func(string) OrganizationRosterStore { return store }}
	return sync, cloud, store, teammateKey, teammate
}
func TestOrgRosterSync(t *testing.T) {
	for _, kind := range []string{"altered", "injected", "rollback", "member-rollback", "restart", "removed", "device-revoked", "forged-signature", "wrong-owner-root"} {
		t.Run(kind, func(t *testing.T) {
			sync, cloud, store, _, teammate := organizationSyncFixture(t)
			ctx := t.Context()
			id := teammate.Devices()[0].ID
			if err := sync.Sync(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := sync.Get(ctx, id); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "altered":
				cloud.records[1].Entry = append([]byte(nil), cloud.records[1].Entry...)
				cloud.records[1].Entry[len(cloud.records[1].Entry)-1] ^= 1
			case "injected":
				cloud.records = append(cloud.records, cloud.records[1])
			case "rollback":
				cloud.records = cloud.records[:1]
			case "member-rollback":
				cloud.members[1].Entries = nil
			case "restart":
				sync = &OrganizationRosterSync{Client: sync.Client, Token: sync.Token, UserToken: sync.UserToken, Owner: sync.Owner, OwnerRoster: sync.OwnerRoster, StoreForScope: sync.StoreForScope}
				cloud.records = cloud.records[:1]
			case "wrong-owner-root":
				_, _, replacement := organizationSyncUser(t, "owner", 99)
				cloud.members[0] = replacement
			case "removed", "forged-signature":
				key, _, _ := organizationSyncUser(t, "owner", 41)
				h := org.EntryHash(cloud.records[1].Entry)
				owner := sync.OwnerRoster.(organizationSyncOwner).roster
				rec, err := org.Sign(org.Entry{OrganizationID: "org", Seq: 2, PrevHash: h[:], Kind: org.KindRemoveMember, Subject: org.Subject{UserID: "teammate"}, CreatedAt: 3, SignerUserID: "owner", SignerDeviceID: owner.Devices()[0].ID}, key)
				if err != nil {
					t.Fatal(err)
				}
				if kind == "forged-signature" {
					rec.Signature = bytes.Repeat([]byte{9}, 64)
				}
				cloud.records = append(cloud.records, rec)
			case "device-revoked":
				key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{42}, 32))
				h := teammate.Head()
				rec, err := device.Sign(device.Entry{UserScope: "teammate", Seq: 1, PrevHash: h.Hash[:], Kind: device.KindRevoke, DeviceID: id, Signer: id, CreatedAt: 3}, key)
				if err != nil {
					t.Fatal(err)
				}
				hash := device.EntryHash(rec.Entry)
				cloud.members[1].Entries = append(cloud.members[1].Entries, &pb.DeviceRosterEntry{Seq: 1, Entry: rec.Entry, Signature: rec.Signature, EntryHash: hash[:]})
				cloud.members[1].Head = &pb.DeviceRosterHead{Seq: 1, EntryHash: hash[:]}
			}
			err := sync.Sync(ctx)
			if kind == "removed" || kind == "device-revoked" {
				if err != nil {
					t.Fatal(err)
				}
				if _, err = sync.Get(ctx, id); !errors.Is(err, domain.ErrNotFound) {
					t.Fatalf("revoked teammate accepted: %v", err)
				}
			} else {
				if err == nil {
					t.Fatal("invalid chain accepted")
				}
				if len(store.snapshots["org"].Records) != 2 {
					t.Fatal("verified head changed")
				}
				if _, err = sync.Get(ctx, id); !errors.Is(err, domain.ErrNotFound) {
					t.Fatalf("rejected refresh retained command authority: %v", err)
				}
			}
		})
	}
}
func TestAuthorizeCommandTeammateSigned_DeviceRoster_AC286501__MultiSurfaceJourneys_AC286501__TerminalEncryption_AC286501(t *testing.T) {
	for _, kind := range []string{"allowed", "owner-only", "asserted-membership", "switch", "ceiling"} {
		t.Run(kind, func(t *testing.T) {
			sync, cloud, _, key, teammate := organizationSyncFixture(t)
			if kind == "asserted-membership" {
				cloud.records = cloud.records[:1]
			}
			if err := sync.Sync(t.Context()); err != nil {
				t.Fatal(err)
			}
			c, handler, _ := targetClient()
			c.cloudControl = targetPolicy{machine: config.CloudControlFull, encryptionRequired: true}
			c.deviceRoster = stubEnrolledRoster{hasOther: true}
			now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
			c.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: sync}, newViewerCommandNonceStub(), "daemon", clocktest.New(now))
			arm := &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Stop{Stop: &pb.StopSessionCommand{SessionId: "sa"}}}
			switch kind {
			case "owner-only":
				arm = &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_Pause{Pause: &pb.PauseSessionCommand{SessionId: "sa"}}}
			case "switch":
				arm = &pb.OrchestratorCommand{Cmd: &pb.OrchestratorCommand_SendChatMessage{SendChatMessage: &pb.SendChatMessageCommand{AgentSessionId: "ca", Submit: true, Message: "/boss switch"}}}
			case "ceiling":
				c.cloudControl = targetPolicy{machine: config.CloudControlFull, repos: map[string]config.CloudControlMode{"a": config.CloudControlReadOnly}, encryptionRequired: true}
			}
			cmd := signTestViewerCommand(t, key, "daemon", teammate.Devices()[0].ID, bytes.Repeat([]byte{4}, streamseal.ViewerCommandNonceSize), now, arm, arm)
			result := c.dispatchCommand(t.Context(), cmd, nil).GetResult()
			allowed := kind == "allowed"
			if result.GetOk() != allowed || (handler.stopCalls.Load() == 1) != allowed {
				t.Fatalf("allowed=%v result=%v", allowed, result)
			}
			if (kind == "owner-only" || kind == "switch") && !strings.Contains(result.GetError(), "teammate scope") {
				t.Fatalf("missing scope refusal: %v", result)
			}
		})
	}
}

func TestOrgRosterSyncTeammateProofPageKey(t *testing.T) {
	sync, _, _, signing, teammate := organizationSyncFixture(t)
	if err := sync.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	f := newProofKeyFixture(t, config.CloudControlFull)
	f.client.viewerCommands = NewViewerCommandVerifier(RosterCommandKeys{Teammates: sync}, newViewerCommandNonceStub(), proofKeyDaemon, clocktest.New(f.now))
	id := teammate.Devices()[0].ID
	nonce := proofKeyNonce(21)
	result := f.dispatch(t, f.signed(t, signing, proofKeyDaemon, id, nonce, proofKeyHead))
	if !result.GetOk() {
		t.Fatalf("teammate proof key refused: %v", result)
	}
	box, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	pc := streamseal.ProofPageKeyContext{DaemonID: proofKeyDaemon, ViewerDeviceID: id, SessionID: proofKeySession, PRNumber: 12, HeadSHA: proofKeyHead, RequestNonce: nonce}
	sealed := result.GetGetProofPageKey()
	key, err := streamseal.OpenProofPageKey(box, f.identity.Public().(ed25519.PublicKey), pc, streamseal.SealedProofPageKey{Box: sealed.Box, Signature: sealed.Signature})
	if err != nil || !bytes.Equal(key, f.pageKey) {
		t.Fatalf("open teammate key: %v", err)
	}
}

func TestOrgRosterSyncRejectsCloudInventedOrganization(t *testing.T) {
	for _, persisted := range []bool{false, true} {
		t.Run(fmt.Sprint(persisted), func(t *testing.T) {
			sync, cloud, store, attackerKey, attacker := organizationSyncFixture(t)
			owner := sync.OwnerRoster.(organizationSyncOwner).roster
			root := attacker.GenesisHash()
			signer := attacker.Devices()[0].ID
			found, err := org.Sign(org.Entry{OrganizationID: "org", Kind: org.KindFound, Subject: org.Subject{UserID: "teammate", Role: org.RoleAdmin, RosterRoot: root[:]}, CreatedAt: 1, SignerUserID: "teammate", SignerDeviceID: signer}, attackerKey)
			if err != nil {
				t.Fatal(err)
			}
			prev := org.EntryHash(found.Entry)
			root = owner.GenesisHash()
			add, err := org.Sign(org.Entry{OrganizationID: "org", Seq: 1, PrevHash: prev[:], Kind: org.KindAddMember, Subject: org.Subject{UserID: "owner", Role: org.RoleMember, RosterRoot: root[:]}, CreatedAt: 2, SignerUserID: "teammate", SignerDeviceID: signer}, attackerKey)
			if err != nil {
				t.Fatal(err)
			}
			cloud.records = []org.Record{found, add}
			if persisted {
				snapshot, err := sync.fetch(t.Context(), "org")
				if err != nil {
					t.Fatal(err)
				}
				store.snapshots["org"] = snapshot
			}
			if err := sync.Sync(t.Context()); err == nil {
				t.Fatal("unendorsed cloud organization trusted")
			}
			if _, err := sync.Get(t.Context(), signer); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("attacker accepted: %v", err)
			}
		})
	}
}

func TestOrgRosterSyncLookupUsesVerifiedCache(t *testing.T) {
	sync, _, _, _, teammate := organizationSyncFixture(t)
	if err := sync.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	sync.UserToken = func() string { t.Error("command lookup attempted network refresh"); return "user" }
	if _, err := sync.Get(t.Context(), teammate.Devices()[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := sync.Get(t.Context(), "unknown-device"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown device: %v", err)
	}
}

func TestOrgRosterSyncUnenrolledMirrorMember(t *testing.T) {
	roster, cloud, _, _, teammate := organizationSyncFixture(t)
	cloud.members = append(cloud.members, &pb.OrganizationMemberRoster{UserId: "unenrolled"})
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := roster.Get(t.Context(), teammate.Devices()[0].ID); err != nil {
		t.Fatalf("unrelated unenrolled member blocked teammate: %v", err)
	}
	cloud.members[1] = &pb.OrganizationMemberRoster{UserId: "teammate"}
	// A required signed member without a roster must still fail closed on first contact.
	roster.StoreForScope = func(string) OrganizationRosterStore {
		return &organizationSyncStore{snapshots: make(map[string]domain.OrganizationRosterSnapshot)}
	}
	if err := roster.Sync(t.Context()); err == nil {
		t.Fatal("required unenrolled member accepted")
	}
}

func TestOrgRosterSyncCanonicalPrecedesAliases(t *testing.T) {
	roster, cloud, _, teammateKey, teammate := organizationSyncFixture(t)
	ownerKey, owner, _ := organizationSyncUser(t, "owner", 41)
	attackerKey, attacker, wire := organizationSyncUser(t, "a-teammate", 91)
	root := attacker.GenesisHash()
	head := org.EntryHash(cloud.records[1].Entry)
	record, err := org.Sign(org.Entry{OrganizationID: "org", Seq: 2, PrevHash: head[:], Kind: org.KindAddMember, Subject: org.Subject{UserID: "a-teammate", Role: org.RoleMember, RosterRoot: root[:]}, CreatedAt: 3, SignerUserID: "owner", SignerDeviceID: owner.Devices()[0].ID}, ownerKey)
	if err != nil {
		t.Fatal(err)
	}
	cloud.records = append(cloud.records, record)
	cloud.members = append(cloud.members, wire)
	id := teammate.Devices()[0].ID
	addAlias := func(member *pb.OrganizationMemberRoster, signer ed25519.PrivateKey, seed byte, alias string) {
		key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, 32))
		deviceID, err := device.DeviceID(key.Public().(ed25519.PublicKey))
		if err != nil {
			t.Fatal(err)
		}
		box, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{seed}, 32))
		if err != nil {
			t.Fatal(err)
		}
		appendOrganizationMemberDevice(t, member, signer, device.Entry{Kind: device.KindAdd, DeviceID: deviceID, CloudID: alias, DeviceKind: device.DeviceKindCLI, SigningPub: key.Public().(ed25519.PublicKey), SealingPub: box.PublicKey().Bytes()})
	}
	addAlias(wire, attackerKey, 92, id)
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	approval, err := roster.Get(t.Context(), id)
	if err != nil || !bytes.Equal(approval.SigningPublicKey, teammateKey.Public().(ed25519.PublicKey)) {
		t.Fatalf("alias shadowed canonical signer: %v", err)
	}
	addAlias(cloud.members[1], teammateKey, 93, "shared-alias")
	addAlias(wire, attackerKey, 94, "shared-alias")
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := roster.Get(t.Context(), "shared-alias"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("ambiguous alias accepted: %v", err)
	}
	appendOrganizationMemberDevice(t, cloud.members[1], teammateKey, device.Entry{Kind: device.KindRevoke, DeviceID: id})
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := roster.Get(t.Context(), id); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("alias restored revoked canonical signer: %v", err)
	}
}

func TestOrgRosterSyncPinnedEndorsementSurvivesOwnerRotation(t *testing.T) {
	roster, cloud, _, _, teammate := organizationSyncFixture(t)
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	ownerKey, owner, _ := organizationSyncUser(t, "owner", 41)
	replacementKey, replacement, _ := organizationSyncUser(t, "owner", 95)
	d := replacement.Devices()[0]
	appendOrganizationMemberDevice(t, cloud.members[0], ownerKey, device.Entry{Kind: device.KindAdd, DeviceID: d.ID, DeviceKind: d.Kind, SigningPub: d.SigningPub, SealingPub: d.SealingPub})
	appendOrganizationMemberDevice(t, cloud.members[0], replacementKey, device.Entry{Kind: device.KindRevoke, DeviceID: owner.Devices()[0].ID})
	snapshot, err := decodeMemberRoster(cloud.members[0])
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := verifyMemberRoster("owner", snapshot, domain.DeviceRosterSnapshot{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	roster.OwnerRoster = organizationSyncOwner{rotated}
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatalf("trusted org lost after owner rotation: %v", err)
	}
	if _, err := roster.Get(t.Context(), teammate.Devices()[0].ID); err != nil {
		t.Fatal(err)
	}
	// The same historical signature cannot establish first-contact trust.
	roster.StoreForScope = func(string) OrganizationRosterStore {
		return &organizationSyncStore{snapshots: make(map[string]domain.OrganizationRosterSnapshot)}
	}
	if err := roster.Sync(t.Context()); err == nil {
		t.Fatal("revoked owner key established first-contact trust")
	}
}

func TestOrgRosterSyncExcludesTeammateHostedServiceDevices(t *testing.T) {
	roster, cloud, _, teammateKey, _ := organizationSyncFixture(t)
	gwPriv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x66}, ed25519.SeedSize))
	gwPub := gwPriv.Public().(ed25519.PublicKey)
	gwID, err := device.DeviceID(gwPub)
	if err != nil {
		t.Fatal(err)
	}
	appendOrganizationMemberDevice(t, cloud.members[1], teammateKey, device.Entry{
		Kind:       device.KindAdd,
		DeviceID:   gwID,
		DeviceKind: device.DeviceKindHostedService,
		Label:      "Bossanova hosted MCP gateway",
		SigningPub: gwPub,
		SealingPub: bytes.Repeat([]byte{0x77}, device.SealingKeySize),
	})
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := roster.Get(t.Context(), gwID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("teammate hosted-service Get(%q) = %v, want ErrNotFound", gwID, err)
	}
}
