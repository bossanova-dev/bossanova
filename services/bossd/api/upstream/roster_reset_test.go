package upstream

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"testing"

	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

type resetChain struct {
	t       *testing.T
	records []device.Record
}

func resetChainKey(seed byte) (ed25519.PrivateKey, ed25519.PublicKey, string) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
	pub := key.Public().(ed25519.PublicKey)
	id, _ := device.DeviceID(pub)
	return key, pub, id
}

func resetChainSealing(seed byte) *ecdh.PrivateKey {
	key, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{seed}, 32))
	if err != nil {
		panic(err)
	}
	return key
}

func (c *resetChain) append(kind device.EntryKind, subjectSeed byte, deviceKind device.DeviceKind, signerSeed byte) string {
	c.t.Helper()
	_, pub, id := resetChainKey(subjectSeed)
	signerKey, _, signerID := resetChainKey(signerSeed)
	entry := device.Entry{
		UserScope: "member", Seq: uint64(len(c.records)), Kind: kind, DeviceID: id, DeviceKind: deviceKind,
		Label: "device", SigningPub: pub, SealingPub: resetChainSealing(subjectSeed).PublicKey().Bytes(),
		CreatedAt: 1765800000, Signer: signerID,
	}
	if kind == device.KindRevoke {
		entry.SigningPub, entry.SealingPub, entry.Label, entry.DeviceKind = nil, nil, "", ""
	}
	if len(c.records) > 0 {
		hash := device.EntryHash(c.records[len(c.records)-1].Entry)
		entry.PrevHash = hash[:]
	}
	rec, err := device.Sign(entry, signerKey)
	if err != nil {
		c.t.Fatalf("sign %s: %v", kind, err)
	}
	c.records = append(c.records, rec)
	return id
}

func (c *resetChain) verify(pinned *device.Head) *device.Roster {
	c.t.Helper()
	roster, err := device.Verify("member", c.records, pinned)
	if err != nil {
		c.t.Fatalf("verify: %v", err)
	}
	return roster
}

func (c *resetChain) snapshot(upTo int) domain.DeviceRosterSnapshot {
	var out domain.DeviceRosterSnapshot
	for i, rec := range c.records[:upTo] {
		out.Entries = append(out.Entries, domain.DeviceRosterEntry{Seq: uint64(i), Entry: rec.Entry, Signature: rec.Signature, EntryHash: device.EntryHash(rec.Entry)})
	}
	last := out.Entries[len(out.Entries)-1]
	out.Head = &domain.DeviceRosterHead{Seq: last.Seq, EntryHash: last.EntryHash}
	return out
}

func TestEpochDaemonMintsAfterABrowserFoundedReset_DeviceRoster_AC302004(t *testing.T) {
	reset := &resetChain{t: t}
	oldDaemon := reset.append(device.KindGenesis, 1, device.DeviceKindDaemon, 1)
	reset.append(device.KindAdd, 2, device.DeviceKindDaemon, 1)
	reset.append(device.KindReset, 9, device.DeviceKindBrowser, 9)
	epochDaemon := reset.append(device.KindAdd, 3, device.DeviceKindDaemon, 9)
	trusted := reset.verify(nil)

	epoch := &ContentKeyRoster{SealingKey: resetChainSealing(3)}
	if !epoch.userScope(trusted, "member", epochDaemon).CanMint {
		t.Fatal("a daemon of the new epoch cannot mint the personal key a browser-founded reset left missing")
	}
	revoked := &ContentKeyRoster{SealingKey: resetChainSealing(1)}
	if revoked.userScope(trusted, "member", oldDaemon).CanMint {
		t.Fatal("a daemon the reset revoked may still mint")
	}
	// A daemon pinned below the reset sees every epoch device pending, so nothing on its view can mint.
	pinnedBelow := reset.verify(&device.Head{Seq: 1, Hash: device.EntryHash(reset.records[1].Entry)})
	if epoch.userScope(pinnedBelow, "member", epochDaemon).CanMint {
		t.Fatal("a pending epoch daemon may mint")
	}
}

func TestMemberRosterResetBeyondPinFailsClosed_DeviceRoster_AC302004(t *testing.T) {
	chain := &resetChain{t: t}
	chain.append(device.KindGenesis, 1, device.DeviceKindDaemon, 1)
	chain.append(device.KindAdd, 2, device.DeviceKindBrowser, 1)
	chain.append(device.KindReset, 9, device.DeviceKindBrowser, 9)

	previous := chain.snapshot(2)
	next := chain.snapshot(3)
	if _, err := verifyMemberRoster("member", next, previous); !errors.Is(err, device.ErrUntrustedReset) {
		t.Fatalf("member reset beyond pin = %v, want ErrUntrustedReset", err)
	}
	// A first sight of the member (no pin) trusts the chain, as with genesis.
	if _, err := verifyMemberRoster("member", next, domain.DeviceRosterSnapshot{}); err != nil {
		t.Fatalf("first sight of a reset member roster: %v", err)
	}
}

func makeUnknownDeviceEntry(userScope string, seq uint64, prevHash [32]byte, kind, signerID string, signerKey ed25519.PrivateKey) device.Record {
	var raw bytes.Buffer
	raw.WriteString(device.DomainEntry)
	writeField := func(b []byte) {
		_ = binary.Write(&raw, binary.BigEndian, uint32(len(b)))
		raw.Write(b)
	}
	var seqRaw, createdRaw [8]byte
	binary.BigEndian.PutUint64(seqRaw[:], seq)
	binary.BigEndian.PutUint64(createdRaw[:], 1765800000+seq)
	for _, field := range [][]byte{
		{device.EntryVersion}, []byte(userScope), seqRaw[:], prevHash[:],
		[]byte(kind), []byte(signerID), nil, nil, nil, nil, nil, nil,
		createdRaw[:], []byte(signerID),
	} {
		writeField(field)
	}
	entry := raw.Bytes()
	return device.Record{Entry: entry, Signature: ed25519.Sign(signerKey, entry)}
}

func makeUnknownOrgEntry(orgID string, seq uint64, prevHash [32]byte, kind, signerUser, signerDev string, signerKey ed25519.PrivateKey) orgroster.Record {
	var raw bytes.Buffer
	raw.WriteString(orgroster.DomainEntry)
	writeField := func(b []byte) {
		_ = binary.Write(&raw, binary.BigEndian, uint32(len(b)))
		raw.Write(b)
	}
	var seqRaw, createdRaw [8]byte
	binary.BigEndian.PutUint64(seqRaw[:], seq)
	binary.BigEndian.PutUint64(createdRaw[:], 1765800000+seq)
	for _, field := range [][]byte{
		{orgroster.EntryVersion}, []byte(orgID), seqRaw[:], prevHash[:],
		[]byte(kind), []byte(signerUser), nil, nil,
		createdRaw[:], []byte(signerUser), []byte(signerDev),
	} {
		writeField(field)
	}
	entry := raw.Bytes()
	return orgroster.Record{Entry: entry, Signature: ed25519.Sign(signerKey, entry)}
}

func wireFromRecords(records []device.Record) *pb.OrganizationMemberRoster {
	entries := make([]*pb.DeviceRosterEntry, 0, len(records))
	for i, rec := range records {
		h := device.EntryHash(rec.Entry)
		entries = append(entries, &pb.DeviceRosterEntry{
			Seq:       uint64(i),
			Entry:     rec.Entry,
			Signature: rec.Signature,
			EntryHash: h[:],
		})
	}
	last := entries[len(entries)-1]
	return &pb.OrganizationMemberRoster{
		UserId:  "teammate",
		Entries: entries,
		Head:    &pb.DeviceRosterHead{Seq: last.Seq, EntryHash: last.EntryHash},
	}
}

func TestContentKeyRosterUnpinnedTeammateResetCannotSpoofUnknownKind(t *testing.T) {
	ownerKey, ownerPub, ownerDev := resetChainKey(11)
	ownerSeal := resetChainSealing(11)
	ownerGen, err := device.Sign(device.Entry{
		UserScope: "owner", Kind: device.KindGenesis, DeviceID: ownerDev, DeviceKind: device.DeviceKindDaemon,
		SigningPub: ownerPub, SealingPub: ownerSeal.PublicKey().Bytes(), Signer: ownerDev, CreatedAt: 1,
	}, ownerKey)
	if err != nil {
		t.Fatal(err)
	}
	ownerRoster, ownerWire := memberWireRoster(t, "owner", []device.Record{ownerGen})
	ownerRoot := ownerRoster.GenesisHash()

	teamKey, teamPub, teamDev := resetChainKey(21)
	teamGen, err := device.Sign(device.Entry{
		UserScope: "teammate", Kind: device.KindGenesis, DeviceID: teamDev, DeviceKind: device.DeviceKindDaemon,
		SigningPub: teamPub, SealingPub: resetChainSealing(21).PublicKey().Bytes(), Signer: teamDev, CreatedAt: 1,
	}, teamKey)
	if err != nil {
		t.Fatal(err)
	}
	teamGenHash := device.EntryHash(teamGen.Entry)
	attackerKey, attackerPub, attackerDev := resetChainKey(99)
	forgedReset, err := device.Sign(device.Entry{
		UserScope: "teammate", Seq: 1, PrevHash: teamGenHash[:], Kind: device.KindReset, DeviceID: attackerDev,
		DeviceKind: device.DeviceKindDaemon, SigningPub: attackerPub, SealingPub: resetChainSealing(99).PublicKey().Bytes(),
		Signer: attackerDev, CreatedAt: 2,
	}, attackerKey)
	if err != nil {
		t.Fatal(err)
	}
	forgedResetHash := device.EntryHash(forgedReset.Entry)
	forgedDeviceUnknown := makeUnknownDeviceEntry("teammate", 2, forgedResetHash, "future_device_op", attackerDev, attackerKey)
	genuineDeviceUnknown := makeUnknownDeviceEntry("teammate", 1, teamGenHash, "future_device_op", teamDev, teamKey)

	foundOrg, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-shared", Kind: orgroster.KindFound,
		Subject:   orgroster.Subject{UserID: "owner", Role: orgroster.RoleAdmin, RosterRoot: ownerRoot[:]},
		CreatedAt: 1, SignerUserID: "owner", SignerDeviceID: ownerDev,
	}, ownerKey)
	if err != nil {
		t.Fatal(err)
	}
	foundHash := orgroster.EntryHash(foundOrg.Entry)
	addTeam, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org-shared", Seq: 1, PrevHash: foundHash[:], Kind: orgroster.KindAddMember,
		Subject:   orgroster.Subject{UserID: "teammate", Role: orgroster.RoleAdmin, RosterRoot: teamGenHash[:]},
		CreatedAt: 2, SignerUserID: "owner", SignerDeviceID: ownerDev,
	}, ownerKey)
	if err != nil {
		t.Fatal(err)
	}
	addHash := orgroster.EntryHash(addTeam.Entry)
	forgedOrgUnknown := makeUnknownOrgEntry("org-shared", 2, addHash, "future_org_op", "teammate", attackerDev, attackerKey)

	newSource := func(orgRecs []orgroster.Record, teamWire *pb.OrganizationMemberRoster) *ContentKeyRoster {
		return &ContentKeyRoster{
			Roster:     &staticOwnerRoster{roster: ownerRoster, scope: deviceroster.Scope{UserID: "owner", AccountScope: "owner"}},
			Client:     &sharedGatewayOrgRPC{orgRecords: orgRecs, members: []*pb.OrganizationMemberRoster{ownerWire, teamWire}},
			Token:      func() string { return "token" },
			UserToken:  func() string { return "user-token" },
			SigningKey: ownerKey,
			SealingKey: ownerSeal,
			heads:      make(map[string]orgroster.Head),
			userHeads:  make(map[string]device.Head),
		}
	}

	// 1. Self-signed reset + unknown device entry kind on first sync must not spoof ErrUnknownEntryKind.
	src := newSource([]orgroster.Record{foundOrg, addTeam}, wireFromRecords([]device.Record{teamGen, forgedReset, forgedDeviceUnknown}))
	if _, err := src.organization(t.Context(), "org-shared", "owner", ownerRoster); !errors.Is(err, device.ErrUnauthorizedSigner) || errors.Is(err, device.ErrUnknownEntryKind) {
		t.Fatalf("forged reset + unknown device kind err = %v, want ErrUnauthorizedSigner (not ErrUnknownEntryKind)", err)
	}

	// 2. Self-signed reset + unknown org entry kind on first sync must not spoof orgroster.ErrUnknownEntryKind.
	src = newSource([]orgroster.Record{foundOrg, addTeam, forgedOrgUnknown}, wireFromRecords([]device.Record{teamGen, forgedReset}))
	if _, err := src.organization(t.Context(), "org-shared", "owner", ownerRoster); !errors.Is(err, device.ErrUntrustedReset) || errors.Is(err, orgroster.ErrUnknownEntryKind) {
		t.Fatalf("forged reset + unknown org kind err = %v, want ErrUntrustedReset (not orgroster.ErrUnknownEntryKind)", err)
	}

	// 3. Genuine unknown device entry kind without a reset still reports device.ErrUnknownEntryKind.
	src = newSource([]orgroster.Record{foundOrg, addTeam}, wireFromRecords([]device.Record{teamGen, genuineDeviceUnknown}))
	if _, err := src.organization(t.Context(), "org-shared", "owner", ownerRoster); !errors.Is(err, device.ErrUnknownEntryKind) {
		t.Fatalf("genuine unknown device kind err = %v, want device.ErrUnknownEntryKind", err)
	}

	// 4. First sync of a teammate with a historical reset and all known kinds still succeeds.
	src = newSource([]orgroster.Record{foundOrg, addTeam}, wireFromRecords([]device.Record{teamGen, forgedReset}))
	if _, err := src.organization(t.Context(), "org-shared", "owner", ownerRoster); err != nil {
		t.Fatalf("first sync of reset teammate with all known kinds failed: %v", err)
	}
}
