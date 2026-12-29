package credsync

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"testing"

	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	roster "github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/domain"
	"github.com/rs/zerolog"
)

type credentialUpgradeStore struct{ snapshot domain.DeviceRosterSnapshot }

func (s *credentialUpgradeStore) Get(context.Context) (domain.DeviceRosterSnapshot, error) {
	return s.snapshot, nil
}
func (s *credentialUpgradeStore) Set(_ context.Context, snapshot domain.DeviceRosterSnapshot) error {
	s.snapshot = snapshot
	return nil
}

type credentialUpgradeRelay struct{ records []core.Record }

func (r *credentialUpgradeRelay) List(_ context.Context, since uint64) (roster.Listing, error) {
	if len(r.records) == 0 {
		return roster.Listing{}, nil
	}
	head := &core.Head{Seq: uint64(len(r.records) - 1), Hash: core.EntryHash(r.records[len(r.records)-1].Entry)}
	return roster.Listing{Records: append([]core.Record(nil), r.records[since:]...), Head: head}, nil
}
func (r *credentialUpgradeRelay) Append(_ context.Context, record core.Record, previous *core.Head) error {
	if len(r.records) > 0 && (previous == nil || previous.Seq != uint64(len(r.records)-1) || previous.Hash != core.EntryHash(r.records[len(r.records)-1].Entry)) {
		return roster.ErrHeadMismatch
	}
	r.records = append(r.records, record)
	return nil
}

func TestRosterUpgradeCarriesVerifiedEnrollments_DeviceRoster_AC285202_AC285203(t *testing.T) {
	ctx := context.Background()
	f, _ := rosterSyncFixture(t)
	f.a.config.Roster = nil
	f.b.config.Roster = nil
	relay := &credentialUpgradeRelay{}
	browserPub := bytes.Repeat([]byte{7}, 32)
	browserID, _ := core.LegacyDeviceID(browserPub)
	source := func(engine *Engine) func(context.Context) ([]core.Device, error) {
		return func(ctx context.Context) ([]core.Device, error) {
			devices, err := engine.VerifiedDevices(ctx)
			if err != nil {
				return nil, err
			}
			subjects := []core.Device{{ID: browserID, Kind: core.DeviceKindBrowser, CloudID: "old-browser", SealingPub: browserPub}}
			for _, d := range devices {
				id, err := core.DeviceID(d.IdentityPublicKey)
				if err != nil {
					return nil, err
				}
				subjects = append(subjects, core.Device{ID: id, Kind: core.DeviceKindDaemon, SigningPub: d.IdentityPublicKey, CloudID: d.DaemonID})
			}
			return subjects, nil
		}
	}
	build := func(id string, key ed25519.PrivateKey, e *Engine) *roster.Service {
		s, err := roster.New(roster.Config{UserScope: "u", DaemonID: id, IdentityKey: key, Remote: relay, Store: &credentialUpgradeStore{}, CarryOver: source(e), Logger: zerolog.Nop()})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	a := build("a", f.a.config.IdentityKey, f.a)
	b := build("b", f.b.config.IdentityKey, f.b)
	if err := a.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if a.Status().State != roster.Member || b.Status().State != roster.Member || len(relay.records) != 3 {
		t.Fatal("existing trust did not converge on two roster members and one browser")
	}
	for _, s := range []*roster.Service{a, b} {
		approval, err := s.Get(ctx, "old-browser")
		if err != nil || !bytes.Equal(approval.PublicKey, browserPub) {
			t.Fatal("existing browser lost sealing key")
		}
	}
	f.a.config.Roster = a
	f.b.config.Roster = b
	f.cloud.caller = "a"
	if err := f.a.Publish(ctx, "account", "original"); err != nil {
		t.Fatal(err)
	}
	f.cloud.caller = "b"
	if err := f.b.Receive(ctx, "account"); err != nil {
		t.Fatal(err)
	}
	if string(f.lb.secrets["received-account"]) != "oauth-secret" {
		t.Fatal("upgraded peer did not decrypt credentials")
	}
	peerID, _ := core.DeviceID(f.cloud.devices[1].IdentityPublicKey)
	if err := a.SignRevoke(ctx, peerID); err != nil {
		t.Fatal(err)
	}
	f.cloud.caller = "a"
	if err := f.a.EnsureCredentialKey(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.cloud.seals["b"]) != 0 || f.cloud.generation != 2 {
		t.Fatal("roster revocation did not stop new credential keys")
	}
}
