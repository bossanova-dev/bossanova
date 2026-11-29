package deviceroster

import (
	"regexp"
	"testing"
)

var fingerprintPattern = regexp.MustCompile(`^[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}$`)

func TestFingerprint(t *testing.T) {
	_, signingPub := testSigningKey(0x11)
	sealingPub := testSealingKey(0x33)

	fpSigningOnly, err := Fingerprint(signingPub, nil)
	if err != nil {
		t.Fatalf("Fingerprint(signing only) error = %v", err)
	}
	fpSealingOnly, err := Fingerprint(nil, sealingPub)
	if err != nil {
		t.Fatalf("Fingerprint(sealing only) error = %v", err)
	}
	fpBoth, err := Fingerprint(signingPub, sealingPub)
	if err != nil {
		t.Fatalf("Fingerprint(both) error = %v", err)
	}

	for name, fp := range map[string]string{
		"signingOnly": fpSigningOnly,
		"sealingOnly": fpSealingOnly,
		"both":        fpBoth,
	} {
		if !fingerprintPattern.MatchString(fp) {
			t.Errorf("%s fingerprint %q does not match XXXX-XXXX-XXXX-XXXX base32", name, fp)
		}
	}

	fpSigningEmptySealing, err := Fingerprint(signingPub, []byte{})
	if err != nil || fpSigningEmptySealing != fpSigningOnly {
		t.Fatalf("nil vs empty sealingPub differed: %q vs %q (err=%v)", fpSigningOnly, fpSigningEmptySealing, err)
	}

	fpSignSame, err := Fingerprint(sealingPub, nil)
	if err != nil {
		t.Fatalf("Fingerprint(sealingPub, nil) error = %v", err)
	}
	if fpSignSame == fpSealingOnly {
		t.Fatalf("signing-only and sealing-only collided for identical key bytes: %q", fpSignSame)
	}
	if fpSigningOnly == fpBoth || fpSealingOnly == fpBoth {
		t.Fatalf("fingerprints should differ across key combinations: %q %q %q", fpSigningOnly, fpSealingOnly, fpBoth)
	}
}

func TestFingerprintRejectsInvalidKeys(t *testing.T) {
	_, goodSign := testSigningKey(0x11)
	goodSeal := testSealingKey(0x22)
	short := make([]byte, 31)
	long := make([]byte, 33)

	cases := []struct {
		name string
		sign []byte
		seal []byte
	}{
		{"both nil", nil, nil},
		{"both empty", []byte{}, []byte{}},
		{"short signing", short, nil},
		{"long signing", long, goodSeal},
		{"short sealing", goodSign, short},
		{"long sealing", nil, long},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Fingerprint(tc.sign, tc.seal); err == nil {
				t.Fatalf("Fingerprint(%s) succeeded, want error", tc.name)
			}
		})
	}
}
