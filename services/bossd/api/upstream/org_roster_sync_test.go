package upstream

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/binary"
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
	rotated, err := verifyMemberRoster("owner", snapshot, domain.DeviceRosterSnapshot{})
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

func TestUnboundNonMemberCannotSpoofDeviceRosterUpgrade(t *testing.T) {
	roster, cloud, _, _, teammate := organizationSyncFixture(t)
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	own, err := roster.OwnerRoster.VerifiedRoster(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	outsiderKey, outsiderRoster, outsiderWire := organizationSyncUser(t, "outsider", 96)
	outsiderDevID := outsiderRoster.Devices()[0].ID
	prevHash := outsiderRoster.Head().Hash
	var seqBuf, tsBuf [8]byte
	binary.BigEndian.PutUint64(seqBuf[:], 1)
	binary.BigEndian.PutUint64(tsBuf[:], 1700000101)
	fields := [][]byte{
		{device.EntryVersion},
		[]byte("outsider"),
		seqBuf[:],
		prevHash[:],
		[]byte("future_device_op"),
		[]byte(outsiderDevID),
		nil, nil, nil, nil, nil, nil,
		tsBuf[:],
		[]byte(outsiderDevID),
	}
	var raw bytes.Buffer
	raw.WriteString(device.DomainEntry)
	var lenBuf [4]byte
	for _, field := range fields {
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(field)))
		raw.Write(lenBuf[:])
		raw.Write(field)
	}
	unknownEntry := raw.Bytes()
	unknownHash := device.EntryHash(unknownEntry)
	outsiderWire.Entries = append(outsiderWire.Entries, &pb.DeviceRosterEntry{
		Seq:       1,
		Entry:     unknownEntry,
		Signature: ed25519.Sign(outsiderKey, unknownEntry),
		EntryHash: unknownHash[:],
	})
	outsiderWire.Head = &pb.DeviceRosterHead{Seq: 1, EntryHash: unknownHash[:]}

	// 1. Injecting an unbound non-member with a validly signed unknown entry kind must not fail
	//    OrganizationRosterSync or ContentKeyRoster, nor report a device-roster upgrade problem.
	cloud.members = append(cloud.members, outsiderWire)
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatalf("OrganizationRosterSync.Sync failed on unbound non-member: %v", err)
	}
	if problems := roster.Problems(); len(problems) != 0 {
		t.Fatalf("OrganizationRosterSync.Problems() = %+v, want empty", problems)
	}
	if _, err := roster.Get(t.Context(), teammate.Devices()[0].ID); err != nil {
		t.Fatalf("teammate lost after unbound non-member injection: %v", err)
	}

	ckr := &ContentKeyRoster{
		Client:    roster.Client,
		Token:     roster.Token,
		heads:     make(map[string]org.Head),
		userHeads: make(map[string]device.Head),
	}
	if scope, err := ckr.organization(t.Context(), "org", "owner", own); err != nil || !scope.VerifiedRoster {
		t.Fatalf("ContentKeyRoster.organization = (%+v, %v), want verified roster", scope, err)
	}

	// 2. Substituting a real member's roster with a mismatched genesis + unknown kind must fail
	//    genesis-root binding without returning device.ErrUnknownEntryKind.
	substituted := &pb.OrganizationMemberRoster{
		UserId:  "teammate",
		Head:    outsiderWire.Head,
		Entries: outsiderWire.Entries,
	}
	cloud.members = []*pb.OrganizationMemberRoster{cloud.members[0], substituted}
	if err := roster.Sync(t.Context()); err == nil || errors.Is(err, device.ErrUnknownEntryKind) {
		t.Fatalf("OrganizationRosterSync.Sync substituted member err = %v, want non-upgrade error", err)
	}
	for _, p := range roster.Problems() {
		if strings.Contains(p.Message, "Upgrade Bossanova") {
			t.Fatalf("OrganizationRosterSync reported upgrade problem for mismatched genesis: %+v", p)
		}
	}
	if _, err := ckr.organization(t.Context(), "org", "owner", own); err == nil || errors.Is(err, device.ErrUnknownEntryKind) {
		t.Fatalf("ContentKeyRoster.organization substituted member err = %v, want non-upgrade error", err)
	}
}

func TestRemovedMemberPinAndRevocationsPreservedAgainstTamperedRoster(t *testing.T) {
	for _, tc := range []string{"empty-entries", "substituted-genesis", "omitted"} {
		t.Run(tc, func(t *testing.T) {
			roster, cloud, store, teammateKey, _ := organizationSyncFixture(t)
			ctx := t.Context()

			revokedKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{73}, 32))
			revokedPub := revokedKey.Public().(ed25519.PublicKey)
			revokedID, err := device.DeviceID(revokedPub)
			if err != nil {
				t.Fatal(err)
			}
			revokedBox, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{74}, 32))
			if err != nil {
				t.Fatal(err)
			}
			appendOrganizationMemberDevice(t, cloud.members[1], teammateKey, device.Entry{
				Kind:       device.KindAdd,
				DeviceID:   revokedID,
				DeviceKind: device.DeviceKindCLI,
				SigningPub: revokedPub,
				SealingPub: revokedBox.PublicKey().Bytes(),
			})
			appendOrganizationMemberDevice(t, cloud.members[1], teammateKey, device.Entry{
				Kind:     device.KindRevoke,
				DeviceID: revokedID,
			})

			if err := roster.Sync(ctx); err != nil {
				t.Fatalf("initial Sync: %v", err)
			}
			prevTeammate, ok := store.snapshots["org"].Members["teammate"]
			if !ok || prevTeammate.Head == nil || len(prevTeammate.Entries) != 3 {
				t.Fatalf("initial teammate pin = (%+v, %v), want 3 entries", prevTeammate, ok)
			}

			ownerKey, ownerRoster, _ := organizationSyncUser(t, "owner", 41)
			prevOrgHash := org.EntryHash(cloud.records[1].Entry)
			removeRec, err := org.Sign(org.Entry{
				OrganizationID: "org",
				Seq:            2,
				PrevHash:       prevOrgHash[:],
				Kind:           org.KindRemoveMember,
				Subject:        org.Subject{UserID: "teammate"},
				CreatedAt:      3,
				SignerUserID:   "owner",
				SignerDeviceID: ownerRoster.Devices()[0].ID,
			}, ownerKey)
			if err != nil {
				t.Fatal(err)
			}
			cloud.records = append(cloud.records, removeRec)

			switch tc {
			case "empty-entries":
				cloud.members[1] = &pb.OrganizationMemberRoster{
					UserId: "teammate",
					Head:   cloud.members[1].Head,
				}
			case "substituted-genesis":
				altKey, altRoster, altWire := organizationSyncUser(t, "teammate", 98)
				altDevID := altRoster.Devices()[0].ID
				altPrev := altRoster.Head().Hash
				var seqBuf, tsBuf [8]byte
				binary.BigEndian.PutUint64(seqBuf[:], 1)
				binary.BigEndian.PutUint64(tsBuf[:], 1700000101)
				fields := [][]byte{
					{device.EntryVersion},
					[]byte("teammate"),
					seqBuf[:],
					altPrev[:],
					[]byte("future_device_op"),
					[]byte(altDevID),
					nil, nil, nil, nil, nil, nil,
					tsBuf[:],
					[]byte(altDevID),
				}
				var raw bytes.Buffer
				raw.WriteString(device.DomainEntry)
				var lenBuf [4]byte
				for _, field := range fields {
					binary.BigEndian.PutUint32(lenBuf[:], uint32(len(field)))
					raw.Write(lenBuf[:])
					raw.Write(field)
				}
				unknownEntry := raw.Bytes()
				unknownHash := device.EntryHash(unknownEntry)
				altWire.Entries = append(altWire.Entries, &pb.DeviceRosterEntry{
					Seq:       1,
					Entry:     unknownEntry,
					Signature: ed25519.Sign(altKey, unknownEntry),
					EntryHash: unknownHash[:],
				})
				altWire.Head = &pb.DeviceRosterHead{Seq: 1, EntryHash: unknownHash[:]}
				cloud.members[1] = altWire
			case "omitted":
				cloud.members = cloud.members[:1]
			}

			err = roster.Sync(ctx)
			if tc == "omitted" {
				if err != nil {
					t.Fatalf("Sync(omitted) err = %v, want nil", err)
				}
			} else {
				if !errors.Is(err, device.ErrRollback) {
					t.Fatalf("Sync(%s) err = %v, want device.ErrRollback", tc, err)
				}
				if errors.Is(err, device.ErrUnknownEntryKind) {
					t.Fatalf("Sync(%s) leaked device.ErrUnknownEntryKind: %v", tc, err)
				}
				for _, p := range roster.Problems() {
					if strings.Contains(p.Message, "Upgrade Bossanova") {
						t.Fatalf("Sync(%s) reported upgrade problem: %+v", tc, p)
					}
				}
			}

			gotTeammate, stillPresent := store.snapshots["org"].Members["teammate"]
			if !stillPresent || gotTeammate.Head == nil || gotTeammate.Head.Seq != prevTeammate.Head.Seq || gotTeammate.Head.EntryHash != prevTeammate.Head.EntryHash || len(gotTeammate.Entries) != len(prevTeammate.Entries) {
				t.Fatalf("persisted teammate pin changed: got (%+v, %v), want (%+v, true)", gotTeammate, stillPresent, prevTeammate)
			}

			restarted := &OrganizationRosterSync{
				Client:        roster.Client,
				Token:         roster.Token,
				UserToken:     roster.UserToken,
				Owner:         roster.Owner,
				OwnerRoster:   roster.OwnerRoster,
				StoreForScope: roster.StoreForScope,
			}
			scope, err := restarted.currentScope()
			if err != nil {
				t.Fatalf("restarted currentScope: %v", err)
			}
			if err := restarted.loadRevocations(ctx, scope, store); err != nil {
				t.Fatalf("restarted loadRevocations: %v", err)
			}
			if !restarted.revocations["teammate"][string(revokedPub)] {
				t.Fatalf("restarted revocations missing teammate revoked signing key")
			}
		})
	}
}

func TestContentKeyRosterRejectsForgedOwnerRosterUnknownKind(t *testing.T) {
	roster, cloud, _, _, _ := organizationSyncFixture(t)
	own, err := roster.OwnerRoster.VerifiedRoster(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// Attacker forges a replacement owner device roster with a signed unknown entry kind
	// and a matching org found entry for an unpinned organization.
	forgedKey, forgedRoster, forgedWire := organizationSyncUser(t, "owner", 99)
	forgedDevID := forgedRoster.Devices()[0].ID
	forgedRoot := forgedRoster.GenesisHash()
	var seqBuf, tsBuf [8]byte
	binary.BigEndian.PutUint64(seqBuf[:], 1)
	binary.BigEndian.PutUint64(tsBuf[:], 1700000201)
	var raw bytes.Buffer
	raw.WriteString(device.DomainEntry)
	var lenBuf [4]byte
	for _, field := range [][]byte{
		{device.EntryVersion},
		[]byte("owner"),
		seqBuf[:],
		forgedRoot[:],
		[]byte("future_device_op"),
		[]byte(forgedDevID),
		nil, nil, nil, nil, nil, nil,
		tsBuf[:],
		[]byte(forgedDevID),
	} {
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(field)))
		raw.Write(lenBuf[:])
		raw.Write(field)
	}
	unknownEntry := raw.Bytes()
	unknownHash := device.EntryHash(unknownEntry)
	forgedWire.Entries = append(forgedWire.Entries, &pb.DeviceRosterEntry{
		Seq:       1,
		Entry:     unknownEntry,
		Signature: ed25519.Sign(forgedKey, unknownEntry),
		EntryHash: unknownHash[:],
	})
	forgedWire.Head = &pb.DeviceRosterHead{Seq: 1, EntryHash: unknownHash[:]}

	forgedFound, err := org.Sign(org.Entry{
		OrganizationID: "org",
		Kind:           org.KindFound,
		Subject:        org.Subject{UserID: "owner", Role: org.RoleAdmin, RosterRoot: forgedRoot[:]},
		CreatedAt:      1,
		SignerUserID:   "owner",
		SignerDeviceID: forgedDevID,
	}, forgedKey)
	if err != nil {
		t.Fatal(err)
	}

	cloud.records = []org.Record{forgedFound}
	cloud.members = []*pb.OrganizationMemberRoster{forgedWire}
	ckr := &ContentKeyRoster{
		Client:    roster.Client,
		Token:     roster.Token,
		heads:     make(map[string]org.Head),
		userHeads: make(map[string]device.Head),
	}
	_, err = ckr.organization(t.Context(), "org", "owner", own)
	if err == nil {
		t.Fatal("ContentKeyRoster.organization accepted forged owner roster, want error")
	}
	if errors.Is(err, device.ErrUnknownEntryKind) {
		t.Fatalf("ContentKeyRoster.organization leaked device.ErrUnknownEntryKind for forged owner roster: %v", err)
	}
}
