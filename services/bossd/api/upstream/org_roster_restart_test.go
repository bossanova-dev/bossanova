package upstream

import (
	"testing"

	device "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossd/internal/domain"
)

func TestOrgRosterSyncRestartAfterSignerRevocation(t *testing.T) {
	roster, cloud, store, _, teammate := organizationSyncFixture(t)
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The owner device that signed every org entry is rotated out and revoked.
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
		t.Fatal(err)
	}

	// A restarted daemon loads the persisted snapshot, whose historical signer is now revoked.
	restarted := &OrganizationRosterSync{
		Client:        roster.Client,
		Token:         roster.Token,
		UserToken:     roster.UserToken,
		Owner:         roster.Owner,
		OwnerRoster:   organizationSyncOwner{rotated},
		StoreForScope: func(string) OrganizationRosterStore { return store },
	}
	if err := restarted.Sync(t.Context()); err != nil {
		t.Fatalf("restart could not load the persisted roster after signer revocation: %v", err)
	}
	if _, err := restarted.Get(t.Context(), teammate.Devices()[0].ID); err != nil {
		t.Fatalf("teammate lookup after restart: %v", err)
	}
}
