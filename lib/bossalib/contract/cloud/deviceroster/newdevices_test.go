package deviceroster

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type newDevicePolicyVector struct {
	Name           string `json:"name"`
	SeedHex        string `json:"seed_hex"`
	UserScope      string `json:"user_scope"`
	Revision       uint64 `json:"revision"`
	LetsIn         bool   `json:"lets_in"`
	SetAt          uint64 `json:"set_at"`
	SignerDeviceID string `json:"signer_device_id"`
	StatementHex   string `json:"statement_hex"`
	SignatureHex   string `json:"signature_hex"`
}

// The browser and the apps sign the same bytes, and check this same file.
func TestNewDevicePolicyVectors(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("testdata", "new-device-policy.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Vectors []newDevicePolicyVector `json:"vectors"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Vectors) == 0 {
		t.Fatal("no vectors")
	}
	for _, v := range file.Vectors {
		policy := NewDevicePolicy{UserScope: v.UserScope, Revision: v.Revision, LetsIn: v.LetsIn, SetAt: v.SetAt, SignerDeviceID: v.SignerDeviceID}
		statement, err := EncodeNewDevicePolicy(policy)
		if err != nil || !bytes.Equal(statement, mustDecodeHex(t, v.StatementHex)) {
			t.Errorf("%s: statement = %x, %v", v.Name, statement, err)
		}
		signed, err := SignNewDevicePolicy(policy, ed25519.NewKeyFromSeed(mustDecodeHex(t, v.SeedHex)))
		if err != nil || !bytes.Equal(signed.Signature, mustDecodeHex(t, v.SignatureHex)) {
			t.Errorf("%s: signature = %x, %v", v.Name, signed.Signature, err)
		}
	}
}

func TestLetsNewDevicesIn_DeviceRoster_AC560801(t *testing.T) {
	t.Parallel()
	const user = "usr_1"
	keyOf := func(b byte) ed25519.PrivateKey {
		return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{b}, ed25519.SeedSize))
	}
	idOf := func(key ed25519.PrivateKey) string {
		id, err := DeviceID(ed25519.PublicKey(key[ed25519.SeedSize:]))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	trusted, removed, stranger := keyOf(1), keyOf(2), keyOf(3)
	chain := newChainBuilder(t, user)
	entry := func(kind EntryKind, key ed25519.PrivateKey, cloudID string) Entry {
		e := Entry{Kind: kind, DeviceID: idOf(key), Signer: idOf(trusted)}
		if kind != KindRevoke {
			e.DeviceKind, e.SigningPub, e.SealingPub, e.CloudID = DeviceKindDaemon, ed25519.PublicKey(key[ed25519.SeedSize:]), bytes.Repeat([]byte{9}, SealingKeySize), cloudID
		}
		return e
	}
	chain.appendSigned(entry(KindGenesis, trusted, "d1"), trusted)
	chain.appendSigned(entry(KindAdd, removed, "d2"), trusted)
	chain.appendSigned(entry(KindRevoke, removed, ""), trusted)
	roster, err := Verify(user, chain.records, nil)
	if err != nil {
		t.Fatal(err)
	}
	signed := func(key ed25519.PrivateKey, letsIn bool) *SignedNewDevicePolicy {
		p, err := SignNewDevicePolicy(NewDevicePolicy{UserScope: user, Revision: 1, LetsIn: letsIn, SetAt: 7, SignerDeviceID: idOf(key)}, key)
		if err != nil {
			t.Fatal(err)
		}
		return &p
	}
	turnedOnByTheCloud := signed(trusted, false)
	turnedOnByTheCloud.LetsIn = true
	for _, tc := range []struct {
		name    string
		policy  *SignedNewDevicePolicy
		want    bool
		wantErr error
	}{
		{"nobody changed it", nil, true, nil},
		{"turned off", signed(trusted, false), false, nil},
		{"turned on again", signed(trusted, true), true, nil},
		{"turned off by a device removed since", signed(removed, false), false, nil},
		{"turned on by a device removed since", signed(removed, true), false, nil},
		{"turned on by the cloud", turnedOnByTheCloud, false, ErrBadSignature},
		{"signed by a stranger", signed(stranger, true), false, ErrUnauthorizedSigner},
	} {
		if got, err := roster.LetsNewDevicesIn(tc.policy); got != tc.want || !errors.Is(err, tc.wantErr) {
			t.Errorf("%s: LetsNewDevicesIn = %v, %v; want %v, %v", tc.name, got, err, tc.want, tc.wantErr)
		}
	}
}
