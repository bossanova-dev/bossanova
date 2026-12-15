package deviceroster

import (
	"errors"
	"testing"
	"time"
)

type resetChain struct {
	records      []Record
	preResetHead Head
	resetHead    Head
	daemonID     string
	browserID    string
	newID        string
	epochID      string
	fingerprint  string
}

func buildResetChain(t *testing.T) resetChain {
	t.Helper()
	daemonPriv, daemonPub := testSigningKey(0x01)
	daemonID, _ := DeviceID(daemonPub)
	_, browserPub := testSigningKey(0x02)
	browserID, _ := DeviceID(browserPub)
	_, recoveryPub := testSigningKey(0x09)
	newPriv, newPub := testSigningKey(0x21)
	newID, _ := DeviceID(newPub)
	newSeal := testSealingKey(0x22)
	_, epochPub := testSigningKey(0x23)
	epochID, _ := DeviceID(epochPub)

	cb := newChainBuilder(t, "user_reset")
	cb.appendSigned(Entry{Kind: KindGenesis, DeviceID: daemonID, DeviceKind: DeviceKindDaemon, SigningPub: daemonPub, CloudID: "dmn_1", Signer: daemonID}, daemonPriv)
	cb.appendSigned(Entry{Kind: KindAdd, DeviceID: browserID, DeviceKind: DeviceKindBrowser, SigningPub: browserPub, CloudID: "vwr_1", Signer: daemonID}, daemonPriv)
	cb.appendSigned(Entry{Kind: KindSetRecovery, RecoveryPub: recoveryPub, Signer: daemonID}, daemonPriv)
	pre := *cb.head
	cb.appendSigned(Entry{Kind: KindReset, DeviceID: newID, DeviceKind: DeviceKindBrowser, Label: "After reset", SigningPub: newPub, SealingPub: newSeal, CloudID: "vwr_2", CreatedAt: 1765800000, Signer: newID}, newPriv)
	resetHead := *cb.head
	cb.appendSigned(Entry{Kind: KindAdd, DeviceID: epochID, DeviceKind: DeviceKindDaemon, SigningPub: epochPub, CloudID: "dmn_2", Signer: newID}, newPriv)
	fp, err := Fingerprint(newPub, newSeal)
	if err != nil {
		t.Fatalf("Fingerprint: %v", err)
	}
	return resetChain{
		records: cb.records, preResetHead: pre, resetHead: resetHead,
		daemonID: daemonID, browserID: browserID, newID: newID, epochID: epochID, fingerprint: fp,
	}
}

func TestVerifyResetWithoutPin_DeviceRoster_AC302001(t *testing.T) {
	c := buildResetChain(t)
	roster, err := Verify("user_reset", c.records, nil)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if _, ok := roster.Active(c.daemonID); ok {
		t.Fatal("pre-reset daemon still active")
	}
	if _, ok := roster.Active(c.browserID); ok {
		t.Fatal("pre-reset browser still active")
	}
	dev, ok := roster.Active(c.newID)
	if !ok || !dev.CanSign() {
		t.Fatalf("reset device not active signer: %+v ok=%v", dev, ok)
	}
	if _, ok := roster.ByCloudID("vwr_2"); !ok {
		t.Fatal("reset device cloud id not bound")
	}
	if key := roster.RecoveryKey(); len(key) != 0 {
		t.Fatalf("recovery key survived reset: %x", key)
	}
	if _, ok := roster.PendingReset(); ok {
		t.Fatal("reset pending without a pin")
	}
	if err := roster.RequireTrusted(); err != nil {
		t.Fatalf("RequireTrusted: %v", err)
	}
	if got := roster.TrustedHead(); got != roster.Head() {
		t.Fatalf("TrustedHead = %+v, want head %+v", got, roster.Head())
	}
	if got := roster.EpochStart(); got != c.resetHead.Seq {
		t.Fatalf("EpochStart = %d, want %d", got, c.resetHead.Seq)
	}
}

func TestVerifyResetPendingBelowPin_DeviceRoster_AC302001(t *testing.T) {
	c := buildResetChain(t)
	roster, err := Verify("user_reset", c.records, &c.preResetHead)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	for _, id := range []string{c.daemonID, c.browserID, c.newID, c.epochID} {
		if dev, ok := roster.Active(id); ok || dev.CanSign() {
			t.Fatalf("device %s active under a pending reset", id)
		}
	}
	if _, ok := roster.ByCloudID("vwr_2"); ok {
		t.Fatal("pending device resolvable by cloud id")
	}
	pending, ok := roster.PendingReset()
	if !ok {
		t.Fatal("no pending reset")
	}
	if pending.Head() != c.resetHead || pending.DeviceID != c.newID || pending.DeviceKind != DeviceKindBrowser || pending.Fingerprint != c.fingerprint {
		t.Fatalf("pending reset = %+v", pending)
	}
	if want := time.Unix(1765800000, 0).UTC(); !pending.CreatedTime().Equal(want) {
		t.Fatalf("CreatedTime = %v, want %v", pending.CreatedTime(), want)
	}
	if got := roster.TrustedHead(); got != c.preResetHead {
		t.Fatalf("TrustedHead = %+v, want pre-reset %+v", got, c.preResetHead)
	}
	if err := roster.RequireTrusted(); !errors.Is(err, ErrUntrustedReset) {
		t.Fatalf("RequireTrusted = %v, want ErrUntrustedReset", err)
	}
	if got := roster.EpochStart(); got != 0 {
		t.Fatalf("EpochStart = %d, want 0 while pending", got)
	}
	var pendingIDs []string
	for _, d := range roster.Devices() {
		if d.Pending {
			pendingIDs = append(pendingIDs, d.ID)
		}
	}
	if len(pendingIDs) != 2 || pendingIDs[0] != c.newID || pendingIDs[1] != c.epochID {
		t.Fatalf("pending devices = %v", pendingIDs)
	}

	// Persisting only the trusted head keeps the reset pending on the next refresh.
	trusted := roster.TrustedHead()
	again, err := Verify("user_reset", c.records, &trusted)
	if err != nil {
		t.Fatalf("re-verify: %v", err)
	}
	if _, ok := again.PendingReset(); !ok {
		t.Fatal("reset trusted after persisting the trusted head")
	}
}

func TestVerifyResetTrustedAtResetPin_DeviceRoster_AC302001(t *testing.T) {
	c := buildResetChain(t)
	roster, err := Verify("user_reset", c.records, &c.resetHead)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if _, ok := roster.Active(c.newID); !ok {
		t.Fatal("reset device not active after re-trust")
	}
	if _, ok := roster.Active(c.epochID); !ok {
		t.Fatal("epoch daemon not active after re-trust")
	}
	if _, ok := roster.PendingReset(); ok {
		t.Fatal("reset still pending at its own pin")
	}
	if roster.EpochStart() != c.resetHead.Seq {
		t.Fatalf("EpochStart = %d", roster.EpochStart())
	}
}

func TestResetEntryValidation_DeviceRoster_AC302001(t *testing.T) {
	_, newPub := testSigningKey(0x21)
	newID, _ := DeviceID(newPub)
	_, otherPub := testSigningKey(0x22)
	otherID, _ := DeviceID(otherPub)
	base := Entry{
		Version: EntryVersion, UserScope: "user_reset", Seq: 3, PrevHash: make([]byte, 32),
		Kind: KindReset, DeviceID: newID, DeviceKind: DeviceKindBrowser, SigningPub: newPub, Signer: newID,
	}
	if _, err := Encode(base); err != nil {
		t.Fatalf("valid reset rejected: %v", err)
	}
	cases := map[string]func(e *Entry){
		"recovery key": func(e *Entry) { e.RecoveryPub = otherPub },
		"other signer": func(e *Entry) { e.Signer = otherID },
		"seq zero":     func(e *Entry) { e.Seq = 0; e.PrevHash = nil },
		"no signing":   func(e *Entry) { e.SigningPub = nil },
		"hosted":       func(e *Entry) { e.DeviceKind = DeviceKindHostedService },
	}
	for name, mutate := range cases {
		e := base
		mutate(&e)
		if _, err := Encode(e); !errors.Is(err, ErrInvalidEntry) {
			t.Fatalf("%s: Encode err = %v, want ErrInvalidEntry", name, err)
		}
	}
}
