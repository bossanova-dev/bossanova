package deviceroster

import (
	"crypto/ed25519"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/orgroster"
)

func TestSignOrganizationEntryUsesLocalIdentity_DeviceRoster_AC286401(t *testing.T) {
	key := rosterKey(1)
	service := newRosterTestService(t, key, &rosterRelay{}, &rosterMemoryStore{})
	raw, err := orgroster.Encode(orgroster.Entry{OrganizationID: "org", Kind: orgroster.KindFound, Subject: orgroster.Subject{UserID: "substituted", Role: orgroster.RoleAdmin, RosterRoot: make([]byte, 32)}, SignerUserID: "substituted", SignerDeviceID: "substituted"})
	if err != nil {
		t.Fatal(err)
	}
	record, err := service.SignOrganizationEntry(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := orgroster.Decode(record.Entry)
	if err != nil {
		t.Fatal(err)
	}
	roster, _, err := service.SyncVerifiedRoster(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	root := roster.GenesisHash()
	if entry.SignerUserID != "user" || entry.Subject.UserID != "user" || entry.SignerDeviceID != service.id || string(entry.Subject.RosterRoot) != string(root[:]) {
		t.Fatalf("cloud identity trusted: %+v", entry)
	}
	if !ed25519.Verify(key.Public().(ed25519.PublicKey), record.Entry, record.Signature) {
		t.Fatal("signature invalid")
	}
	if _, err = orgroster.Verify("org", []orgroster.Record{record}, nil, orgroster.UserRostersFunc(func(string, [32]byte) (*core.Roster, error) { return roster, nil })); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SignOrganizationEntry(t.Context(), []byte("malformed")); err == nil {
		t.Fatal("malformed entry signed")
	}
}
