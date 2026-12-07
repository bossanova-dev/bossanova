package deviceroster

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestRecoveryPhrase(t *testing.T) {
	seed := bytes.Repeat([]byte{0}, ed25519.SeedSize)
	phrase, err := EncodeRecoveryPhrase(seed)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeRecoveryPhrase(strings.ToLower(phrase))
	if err != nil || !bytes.Equal(decoded, seed) {
		t.Fatal("phrase did not round trip")
	}
	for _, invalid := range []string{"", phrase + " A", "B" + phrase[1:], phrase[:len(phrase)-1] + "Z"} {
		if _, err := DecodeRecoveryPhrase(invalid); err == nil {
			t.Fatal("invalid recovery phrase accepted")
		}
	}
	if _, err := EncodeRecoveryPhrase(seed[:31]); err == nil {
		t.Fatal("short seed accepted")
	}
}

func TestRecoveryPhraseVector(t *testing.T) {
	raw, err := os.ReadFile("testdata/recovery-phrase.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		SeedHex string
		Phrase  string
	}
	if err = json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	seed, err := hex.DecodeString(v.SeedHex)
	if err != nil {
		t.Fatal(err)
	}
	got, err := EncodeRecoveryPhrase(seed)
	if err != nil || got != v.Phrase {
		t.Fatal("recovery phrase interoperability vector mismatch")
	}
}
