package deviceroster

import (
	"bytes"
	"crypto/ed25519"
	"strings"
	"testing"
)

func testSigningKey(seedByte byte) (ed25519.PrivateKey, ed25519.PublicKey) {
	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seedByte}, ed25519.SeedSize))
	return priv, priv.Public().(ed25519.PublicKey)
}

func testSealingKey(fill byte) []byte {
	return bytes.Repeat([]byte{fill}, SealingKeySize)
}

func TestDeviceID(t *testing.T) {
	_, pub1 := testSigningKey(0x11)
	_, pub2 := testSigningKey(0x22)

	id1, err := DeviceID(pub1)
	if err != nil {
		t.Fatalf("DeviceID(pub1) error = %v", err)
	}
	if !strings.HasPrefix(id1, "dev_") {
		t.Fatalf("DeviceID = %q, want dev_ prefix", id1)
	}
	if len(id1) != 30 {
		t.Fatalf("len(DeviceID) = %d, want 30 (%q)", len(id1), id1)
	}
	if id1 != strings.ToLower(id1) {
		t.Fatalf("DeviceID = %q, want lowercase", id1)
	}

	id1Again, err := DeviceID(pub1)
	if err != nil || id1Again != id1 {
		t.Fatalf("DeviceID not deterministic: %q vs %q (err=%v)", id1, id1Again, err)
	}

	id2, err := DeviceID(pub2)
	if err != nil {
		t.Fatalf("DeviceID(pub2) error = %v", err)
	}
	if id1 == id2 {
		t.Fatalf("distinct keys produced identical DeviceID %q", id1)
	}

	legacySameBytes, err := LegacyDeviceID(pub1)
	if err != nil {
		t.Fatalf("LegacyDeviceID(pub1) error = %v", err)
	}
	if legacySameBytes == id1 {
		t.Fatalf("DeviceID and LegacyDeviceID collided on same key bytes: %q", id1)
	}
}

func TestDeviceIDRejectsBadKeyLengths(t *testing.T) {
	for _, bad := range [][]byte{nil, {}, make([]byte, 31), make([]byte, 33)} {
		if _, err := DeviceID(bad); err == nil {
			t.Errorf("DeviceID(len=%d) succeeded, want error", len(bad))
		}
		if _, err := LegacyDeviceID(bad); err == nil {
			t.Errorf("LegacyDeviceID(len=%d) succeeded, want error", len(bad))
		}
	}
}
