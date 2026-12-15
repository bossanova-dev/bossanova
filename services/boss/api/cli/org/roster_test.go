package org

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"

	"github.com/recurser/boss/internal/domain/rpcerr"
	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/spf13/cobra"
)

type rosterCommandRelay struct {
	key                    ed25519.PrivateKey
	ownID                  string
	ownerUser              string
	users                  []*pb.OrganizationMemberRoster
	entries                []orgroster.Record
	conflicts              int
	signCalls, appendCalls int
	corrupt                bool
	pins                   map[string][][]byte
	daemonTrust            [][32]byte
	daemonTrustErr         error
	local                  *pb.ListRosterDevicesResponse
}

func newRosterCommandRelay(t *testing.T) *rosterCommandRelay {
	t.Helper()
	r := &rosterCommandRelay{pins: make(map[string][][]byte), ownerUser: "owner"}
	for i, user := range []string{"owner", "member"} {
		key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{byte(i + 1)}, 32))
		pub := key.Public().(ed25519.PublicKey)
		id, err := device.DeviceID(pub)
		if err != nil {
			t.Fatal(err)
		}
		record, err := device.Sign(device.Entry{UserScope: user, Kind: device.KindGenesis, DeviceID: id, DeviceKind: device.DeviceKindDaemon, SigningPub: pub, Signer: id}, key)
		if err != nil {
			t.Fatal(err)
		}
		hash := device.EntryHash(record.Entry)
		r.users = append(r.users, &pb.OrganizationMemberRoster{UserId: user, Head: &pb.DeviceRosterHead{EntryHash: hash[:]}, Entries: []*pb.DeviceRosterEntry{{Entry: record.Entry, Signature: record.Signature, EntryHash: hash[:]}}})
		if i == 0 {
			r.key = key
			r.ownID = id
		}
	}
	r.local = &pb.ListRosterDevicesResponse{OwnDeviceId: r.ownID, HeadHash: append([]byte(nil), r.users[0].Head.EntryHash...)}
	return r
}

func (r *rosterCommandRelay) ListRosterDevices(context.Context) (*pb.ListRosterDevicesResponse, error) {
	return r.local, nil
}
func (r *rosterCommandRelay) ListOrganizationRosterPins(_ context.Context, scope string) ([][]byte, error) {
	return r.pins[scope], nil
}
func (r *rosterCommandRelay) AppendOrganizationRosterPin(_ context.Context, scope string, raw []byte) error {
	r.pins[scope] = append(r.pins[scope], append([]byte(nil), raw...))
	return nil
}
func (r *rosterCommandRelay) TrustOrganizationRosterHead(_ context.Context, _ string, head [32]byte) (uint64, error) {
	if r.daemonTrustErr != nil {
		return 0, r.daemonTrustErr
	}
	r.daemonTrust = append(r.daemonTrust, head)
	return 0, nil
}
func (r *rosterCommandRelay) ListOrganizations(context.Context) ([]*pb.Organization, error) {
	return []*pb.Organization{{Id: "org"}}, nil
}
func (r *rosterCommandRelay) ListOrganizationRosterEntries(context.Context, string) (*pb.ListOrganizationRosterEntriesResponse, error) {
	out := &pb.ListOrganizationRosterEntriesResponse{}
	for _, record := range r.entries {
		out.Entries = append(out.Entries, &pb.OrganizationRosterEntry{Entry: record.Entry, Signature: record.Signature})
	}
	if len(r.entries) > 0 {
		hash := orgroster.EntryHash(r.entries[len(r.entries)-1].Entry)
		out.Head = &pb.OrganizationRosterHead{OrganizationId: "org", Seq: uint64(len(r.entries) - 1), EntryHash: hash[:]}
	}
	return out, nil
}
func (r *rosterCommandRelay) ListOrganizationMemberRosters(context.Context, string) (*pb.ListOrganizationMemberRostersResponse, error) {
	return &pb.ListOrganizationMemberRostersResponse{Rosters: r.users}, nil
}
func (r *rosterCommandRelay) SignOrganizationRosterEntry(_ context.Context, raw []byte) (orgroster.Record, error) {
	r.signCalls++
	e, err := orgroster.Decode(raw)
	if err != nil {
		return orgroster.Record{}, err
	}
	e.SignerUserID = r.ownerUser
	e.SignerDeviceID = r.ownID
	if e.Kind == orgroster.KindFound {
		root := device.EntryHash(r.users[0].Entries[0].Entry)
		e.Subject = orgroster.Subject{UserID: "owner", Role: orgroster.RoleAdmin, RosterRoot: root[:]}
	}
	record, err := orgroster.Sign(e, r.key)
	if r.corrupt && err == nil {
		record.Signature[0] ^= 1
	}
	return record, err
}
func (r *rosterCommandRelay) AppendOrganizationRosterEntry(_ context.Context, req *pb.AppendOrganizationRosterEntryRequest) error {
	r.appendCalls++
	if r.conflicts > 0 {
		r.conflicts--
		return rpcerr.New(rpcerr.FailedPrecondition, errors.New("organization roster head mismatch"))
	}
	if len(r.entries) > 0 {
		hash := orgroster.EntryHash(r.entries[len(r.entries)-1].Entry)
		if !bytes.Equal(hash[:], req.ExpectedPrevHash) {
			return errors.New("stale head")
		}
	}
	r.entries = append(r.entries, orgroster.Record{Entry: req.Entry, Signature: req.Signature})
	return nil
}
func runRoster(t *testing.T, r *rosterCommandRelay, args ...string) (string, error) {
	t.Helper()
	cmd := New(func(*cobra.Command) (Client, error) { return r, nil }, func(*cobra.Command) (Signer, error) { return r, nil })
	buf := &bytes.Buffer{}
	cmd.SetOut(buf)
	cmd.SetErr(buf)
	cmd.SetArgs(append([]string{"roster"}, args...))
	err := cmd.Execute()
	return buf.String(), err
}
func TestOrgRosterChainAndFingerprint_Organizations_AC286401(t *testing.T) {
	r := newRosterCommandRelay(t)
	if _, err := runRoster(t, r, "found"); err != nil {
		t.Fatal(err)
	}
	genesis, err := device.Decode(r.users[1].Entries[0].Entry)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := device.Fingerprint(genesis.SigningPub, genesis.SealingPub)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "AAAA-BBBB-CCCC-DDDD"} {
		before := r.signCalls
		_, err := runRoster(t, r, "add", "member", "--fingerprint", bad)
		if err == nil || r.signCalls != before || len(r.entries) != 1 {
			t.Fatalf("mismatch signed or appended: %v", err)
		}
	}
	for _, args := range [][]string{{"add", "member", "--fingerprint", fp}, {"role", "member", "admin"}} {
		if _, err := runRoster(t, r, args...); err != nil {
			t.Fatal(err)
		}
	}
	out, err := runRoster(t, r, "list")
	if err != nil || !strings.Contains(out, fp) || !strings.Contains(out, "member") {
		t.Fatalf("list: %q %v", out, err)
	}
	if _, err := runRoster(t, r, "remove", "member"); err != nil {
		t.Fatal(err)
	}
	g := &group{signer: func(*cobra.Command) (Signer, error) { return r, nil }}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	state, err := g.load(cmd, r, "org")
	if err != nil {
		t.Fatal(err)
	}
	if len(state.roster.Members()) != 1 || len(state.records) != 4 {
		t.Fatalf("chain not replayed: %+v", state)
	}
}

func TestOrgRosterTrustedHeadSurvivesDeviceRevocation(t *testing.T) {
	r := newRosterCommandRelay(t)
	if _, err := runRoster(t, r, "found"); err != nil {
		t.Fatal(err)
	}
	oldID := r.ownID
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32))
	pub := key.Public().(ed25519.PublicKey)
	id, err := device.DeviceID(pub)
	if err != nil {
		t.Fatal(err)
	}
	appendDeviceRecord(t, r, device.Entry{Kind: device.KindAdd, DeviceID: id, DeviceKind: device.DeviceKindDaemon, SigningPub: pub}, r.key, oldID)
	appendDeviceRecord(t, r, device.Entry{Kind: device.KindRevoke, DeviceID: oldID}, key, id)
	r.key, r.ownID = key, id
	r.local = &pb.ListRosterDevicesResponse{OwnDeviceId: id, HeadSeq: r.users[0].Head.Seq, HeadHash: r.users[0].Head.EntryHash}
	if _, err := runRoster(t, r, "list"); err != nil {
		t.Fatalf("trusted history rejected after rotation: %v", err)
	}
	if _, err := runRoster(t, r, "role", "owner", "admin"); err != nil {
		t.Fatalf("new active device could not extend history: %v", err)
	}
}

func appendDeviceRecord(t *testing.T, r *rosterCommandRelay, entry device.Entry, key ed25519.PrivateKey, signer string) {
	t.Helper()
	member := r.users[0]
	entry.UserScope, entry.Seq, entry.PrevHash, entry.Signer = "owner", member.Head.Seq+1, member.Head.EntryHash, signer
	record, err := device.Sign(entry, key)
	if err != nil {
		t.Fatal(err)
	}
	hash := device.EntryHash(record.Entry)
	member.Entries = append(member.Entries, &pb.DeviceRosterEntry{Entry: record.Entry, Signature: record.Signature, Seq: entry.Seq, EntryHash: hash[:]})
	member.Head = &pb.DeviceRosterHead{Seq: entry.Seq, EntryHash: hash[:]}
}

func TestOrgRosterRejectsRollbackAcrossInvocations(t *testing.T) {
	r := newRosterCommandRelay(t)
	if _, err := runRoster(t, r, "found"); err != nil {
		t.Fatal(err)
	}
	if _, err := runRoster(t, r, "role", "owner", "admin"); err != nil {
		t.Fatal(err)
	}
	r.entries = r.entries[:1]
	if _, err := runRoster(t, r, "list"); !errors.Is(err, orgroster.ErrRollback) {
		t.Fatalf("rollback accepted: %v", err)
	}
}

func TestOrgRosterRejectsUnendorsedCloudSubstitution(t *testing.T) {
	r := newRosterCommandRelay(t)
	attacker := r.users[1]
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{2}, 32))
	pub := key.Public().(ed25519.PublicKey)
	deviceID, err := device.DeviceID(pub)
	if err != nil {
		t.Fatal(err)
	}
	attackerRoot := device.EntryHash(attacker.Entries[0].Entry)
	ownerRoot := device.EntryHash(r.users[0].Entries[0].Entry)
	found := orgroster.Entry{OrganizationID: "org", Kind: orgroster.KindFound, Subject: orgroster.Subject{UserID: "member", Role: orgroster.RoleAdmin, RosterRoot: attackerRoot[:]}, SignerUserID: "member", SignerDeviceID: deviceID}
	genesis, err := orgroster.Sign(found, key)
	if err != nil {
		t.Fatal(err)
	}
	hash := orgroster.EntryHash(genesis.Entry)
	add := orgroster.Entry{OrganizationID: "org", Seq: 1, PrevHash: hash[:], Kind: orgroster.KindAddMember, Subject: orgroster.Subject{UserID: "owner", Role: orgroster.RoleAdmin, RosterRoot: ownerRoot[:]}, SignerUserID: "member", SignerDeviceID: deviceID}
	addition, err := orgroster.Sign(add, key)
	if err != nil {
		t.Fatal(err)
	}
	r.entries = []orgroster.Record{genesis, addition}
	for _, args := range [][]string{{"list"}, {"role", "member", "member"}, {"remove", "member"}} {
		if _, err = runRoster(t, r, args...); err == nil {
			t.Fatalf("unendorsed attacker organization accepted by %v", args)
		}
	}
	if r.signCalls != 0 || r.appendCalls != 0 || len(r.pins) != 0 {
		t.Fatal("unendorsed roster was signed, appended or trusted")
	}
}

func TestOrgRosterRejectsCloudOwnerRosterSubstitution(t *testing.T) {
	r := newRosterCommandRelay(t)
	r.users[0] = r.users[1]
	if _, err := runRoster(t, r, "found"); err == nil || r.signCalls != 0 {
		t.Fatalf("cloud owner substitution reached signing: %v", err)
	}
}

func TestOrgRosterRemovesDepartedNonsigningMember(t *testing.T) {
	r := newRosterCommandRelay(t)
	if _, err := runRoster(t, r, "found"); err != nil {
		t.Fatal(err)
	}
	genesis, err := device.Decode(r.users[1].Entries[0].Entry)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := device.Fingerprint(genesis.SigningPub, genesis.SealingPub)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runRoster(t, r, "add", "member", "--fingerprint", fingerprint); err != nil {
		t.Fatal(err)
	}
	r.users = r.users[:1]
	if _, err = runRoster(t, r, "list"); err != nil {
		t.Fatalf("departed nonsigner blocked authenticated roster: %v", err)
	}
	if _, err = runRoster(t, r, "remove", "member"); err != nil {
		t.Fatalf("departed nonsigner could not be removed: %v", err)
	}
	entry, err := orgroster.Decode(r.entries[len(r.entries)-1].Entry)
	if err != nil || entry.Kind != orgroster.KindRemoveMember || entry.Subject.UserID != "member" {
		t.Fatalf("removal not appended: %+v %v", entry, err)
	}
}
func TestOrgRosterHeadConflictRetry(t *testing.T) {
	r := newRosterCommandRelay(t)
	r.conflicts = 1
	if _, err := runRoster(t, r, "found"); err != nil {
		t.Fatal(err)
	}
	if r.appendCalls != 2 || len(r.entries) != 1 {
		t.Fatalf("retry calls %d entries %d", r.appendCalls, len(r.entries))
	}
	r = newRosterCommandRelay(t)
	r.conflicts = 2
	if _, err := runRoster(t, r, "found"); err == nil || r.appendCalls != 2 {
		t.Fatalf("unbounded retry: %v %d", err, r.appendCalls)
	}
}
func TestOrgRosterRejectsTampering(t *testing.T) {
	r := newRosterCommandRelay(t)
	r.corrupt = true
	if _, err := runRoster(t, r, "found"); err == nil || len(r.entries) != 0 {
		t.Fatal("invalid signature appended")
	}
	r.corrupt = false
	if _, err := runRoster(t, r, "found"); err != nil {
		t.Fatal(err)
	}
	r.entries[0].Entry[0] ^= 1
	if _, err := runRoster(t, r, "list"); err == nil {
		t.Fatal("unverified roster displayed")
	}
}

func TestOrgRosterErrorsNeutraliseCloudControlCharacters(t *testing.T) {
	hostile := "member\r\x1b[2KRoster head: 0 " + strings.Repeat("ab", 32) + "\u009b31m\u202e\u2028"
	r := newRosterCommandRelay(t)
	if _, err := runRoster(t, r, "found"); err != nil {
		t.Fatal(err)
	}
	r.users[1].UserId = hostile
	prev := orgroster.EntryHash(r.entries[0].Entry)
	root := device.EntryHash(r.users[1].Entries[0].Entry)
	addHostile, err := orgroster.Sign(orgroster.Entry{
		OrganizationID: "org",
		Seq:            1,
		PrevHash:       prev[:],
		Kind:           orgroster.KindAddMember,
		Subject:        orgroster.Subject{UserID: hostile, Role: orgroster.RoleMember, RosterRoot: root[:]},
		SignerUserID:   "owner",
		SignerDeviceID: r.ownID,
	}, r.key)
	if err != nil {
		t.Fatal(err)
	}
	r.entries = append(r.entries, addHostile)
	out, err := runRoster(t, r, "list")
	if err == nil {
		t.Fatal("malformed member roster accepted")
	}
	for _, text := range []string{err.Error(), out} {
		if strings.ContainsAny(text, "\r\x1b\u009b\u202e\u2028") {
			t.Fatalf("control characters reached the terminal: %q", text)
		}
	}
	if !strings.Contains(err.Error(), "Roster head: 0") || strings.HasPrefix(err.Error(), "Roster head") {
		t.Fatalf("hostile member ID not shown inert inside the error: %q", err.Error())
	}
}
