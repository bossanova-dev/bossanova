package upstream

import (
	"testing"
)

func TestOrgRosterRefreshHoldsTeammateSubscribersUntilSettled(t *testing.T) {
	roster, _, _, _, teammate := organizationSyncFixture(t)
	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	revoked, unsubscribe := roster.Subscribe(teammate.Devices()[0].ID)
	defer unsubscribe()

	if err := roster.Sync(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-revoked:
		t.Fatal("a refresh of an unchanged roster revoked the teammate subscriber")
	default:
	}

	// A refresh that cannot re-verify the roster fails closed.
	roster.Client = nil
	if err := roster.Sync(t.Context()); err == nil {
		t.Fatal("refresh without a remote succeeded")
	}
	select {
	case <-revoked:
	default:
		t.Fatal("a failed refresh left the held teammate subscriber authorized")
	}
}
