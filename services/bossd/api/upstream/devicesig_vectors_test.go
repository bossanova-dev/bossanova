package upstream

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/cloud/devicesig"
)

const deviceSigVectorsPath = "../../../../lib/bossalib/contract/cloud/devicesig/testdata/vectors.json"

type deviceSigVectorFile struct {
	Version int                   `json:"version"`
	Domain  string                `json:"domain"`
	Now     int64                 `json:"now"`
	Key     deviceSigVectorKey    `json:"key"`
	Cases   []deviceSigVectorCase `json:"cases"`
}

type deviceSigVectorKey struct {
	SeedHex      string `json:"seedHex"`
	PublicKeyHex string `json:"publicKeyHex"`
}

type deviceSigVectorRequest struct {
	Origin        string `json:"origin"`
	Method        string `json:"method"`
	Procedure     string `json:"procedure"`
	BodySHA256Hex string `json:"bodySha256Hex"`
	DeviceID      string `json:"deviceId"`
	SignedAt      int64  `json:"signedAt"`
	NonceHex      string `json:"nonceHex"`
}

type deviceSigVectorCase struct {
	Name          string                 `json:"name"`
	SigningDomain string                 `json:"signingDomain"`
	SignRequest   deviceSigVectorRequest `json:"signRequest"`
	VerifyRequest deviceSigVectorRequest `json:"verifyRequest"`
	MessageHex    string                 `json:"messageHex"`
	SignatureHex  string                 `json:"signatureHex"`
	Headers       map[string]string      `json:"headers"`
	ExpectedError string                 `json:"expectedError"`
}

func (vr deviceSigVectorRequest) toRequest(t *testing.T) devicesig.Request {
	t.Helper()
	var bodyHash []byte
	if vr.BodySHA256Hex != "" {
		bodyHash = mustDecodeDeviceSigHex(t, vr.BodySHA256Hex)
	}
	return devicesig.Request{
		Origin:     vr.Origin,
		Method:     vr.Method,
		Procedure:  vr.Procedure,
		BodySHA256: bodyHash,
		DeviceID:   vr.DeviceID,
		SignedAt:   vr.SignedAt,
		Nonce:      mustDecodeDeviceSigHex(t, vr.NonceHex),
	}
}

func mustDecodeDeviceSigHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("decode hex %q: %v", s, err)
	}
	return b
}

func loadDeviceSigVectors(t *testing.T) deviceSigVectorFile {
	t.Helper()
	raw, err := os.ReadFile(deviceSigVectorsPath)
	if err != nil {
		t.Fatalf("read %s: %v", deviceSigVectorsPath, err)
	}
	var vf deviceSigVectorFile
	if err := json.Unmarshal(raw, &vf); err != nil {
		t.Fatalf("unmarshal %s: %v", deviceSigVectorsPath, err)
	}
	if vf.Version != 1 {
		t.Fatalf("unsupported vector version %d", vf.Version)
	}
	if vf.Domain != devicesig.Domain {
		t.Fatalf("vector domain = %q, want %q", vf.Domain, devicesig.Domain)
	}
	if len(vf.Cases) == 0 {
		t.Fatal("shared devicesig vectors contain no cases")
	}
	return vf
}

func expectedDeviceSigError(t *testing.T, code string) error {
	t.Helper()
	switch code {
	case "":
		return nil
	case "malformed":
		return devicesig.ErrMalformed
	case "stale":
		return devicesig.ErrStale
	case "bad_signature":
		return devicesig.ErrBadSignature
	case "invalid_public_key":
		return devicesig.ErrInvalidPublicKey
	default:
		t.Fatalf("unknown expectedError %q", code)
		return nil
	}
}

func TestDeviceSignatureVectors(t *testing.T) {
	t.Parallel()

	vf := loadDeviceSigVectors(t)
	seed := mustDecodeDeviceSigHex(t, vf.Key.SeedHex)
	if len(seed) != ed25519.SeedSize {
		t.Fatalf("seed len = %d, want %d", len(seed), ed25519.SeedSize)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	if wantPub := mustDecodeDeviceSigHex(t, vf.Key.PublicKeyHex); !bytes.Equal(pub, wantPub) {
		t.Fatalf("derived public key = %x, want %x", pub, wantPub)
	}

	now := time.Unix(vf.Now, 0)
	seen := make(map[string]bool, len(vf.Cases))
	for _, tc := range vf.Cases {
		seen[tc.Name] = true
		t.Run(tc.Name, func(t *testing.T) {
			checkDeviceSigVectorCase(t, priv, pub, now, tc)
		})
	}

	for _, name := range []string{
		"valid_unary",
		"valid_streaming",
		"signed_for_other_origin",
		"default_port_explicit",
		"uppercase_host",
		"altered_body",
		"altered_procedure",
		"stale",
		"future_beyond_skew",
		"short_nonce",
		"wrong_domain",
	} {
		if !seen[name] {
			t.Errorf("missing required vector case %q", name)
		}
	}
}

func checkDeviceSigVectorCase(t *testing.T, priv ed25519.PrivateKey, pub ed25519.PublicKey, now time.Time, tc deviceSigVectorCase) {
	t.Helper()

	signReq := tc.SignRequest.toRequest(t)
	verifyReq := tc.VerifyRequest.toRequest(t)
	wantMsg := mustDecodeDeviceSigHex(t, tc.MessageHex)
	wantSig := mustDecodeDeviceSigHex(t, tc.SignatureHex)
	wantErr := expectedDeviceSigError(t, tc.ExpectedError)

	canonSign, err := devicesig.CanonicalOrigin(signReq.Origin)
	if err != nil {
		t.Fatalf("CanonicalOrigin(%q): %v", signReq.Origin, err)
	}
	if _, err := devicesig.CanonicalOrigin(verifyReq.Origin); err != nil {
		t.Fatalf("CanonicalOrigin(%q): %v", verifyReq.Origin, err)
	}

	if tc.SigningDomain == "" {
		if gotMsg := devicesig.Message(signReq); !bytes.Equal(gotMsg, wantMsg) {
			t.Fatalf("Message = %x, want %x", gotMsg, wantMsg)
		}
		if gotSig := devicesig.Sign(priv, signReq); !bytes.Equal(gotSig, wantSig) {
			t.Fatalf("Sign = %x, want %x", gotSig, wantSig)
		}
	} else {
		if bytes.Equal(devicesig.Message(signReq), wantMsg) {
			t.Fatal("wrong-domain message unexpectedly matched default Domain")
		}
		if !ed25519.Verify(pub, wantMsg, wantSig) {
			t.Fatal("wrong-domain signature did not verify against its own message")
		}
	}

	if tc.Name == "default_port_explicit" || tc.Name == "uppercase_host" {
		if canonSign != verifyReq.Origin {
			t.Fatalf("CanonicalOrigin(%q) = %q, want %q", signReq.Origin, canonSign, verifyReq.Origin)
		}
		if !bytes.Equal(devicesig.Message(signReq), devicesig.Message(verifyReq)) {
			t.Fatalf("canonicalized Message mismatch between %q and %q", signReq.Origin, verifyReq.Origin)
		}
	}

	gotHeaders := devicesig.Headers(signReq, wantSig)
	if len(gotHeaders) != len(tc.Headers) {
		t.Fatalf("Headers count = %d, want %d", len(gotHeaders), len(tc.Headers))
	}
	for k, wantVal := range tc.Headers {
		if gotVal := gotHeaders.Get(k); gotVal != wantVal {
			t.Fatalf("header %q = %q, want %q", k, gotVal, wantVal)
		}
	}

	verifyErr := devicesig.Verify(pub, verifyReq, wantSig, now)
	if wantErr != nil {
		if !errors.Is(verifyErr, wantErr) {
			t.Fatalf("Verify = %v, want %v", verifyErr, wantErr)
		}
		if errors.Is(wantErr, devicesig.ErrMalformed) {
			if _, _, _, _, parseErr := devicesig.ParseHeaders(gotHeaders); !errors.Is(parseErr, devicesig.ErrMalformed) {
				t.Fatalf("ParseHeaders = %v, want ErrMalformed", parseErr)
			}
		}
		return
	}

	if verifyErr != nil {
		t.Fatalf("Verify = %v, want nil", verifyErr)
	}
	devID, signedAt, nonce, sig, err := devicesig.ParseHeaders(gotHeaders)
	if err != nil {
		t.Fatalf("ParseHeaders = %v, want nil", err)
	}
	parsedReq := verifyReq
	parsedReq.DeviceID = devID
	parsedReq.SignedAt = signedAt
	parsedReq.Nonce = nonce
	if err := devicesig.Verify(pub, parsedReq, sig, now); err != nil {
		t.Fatalf("Verify after ParseHeaders = %v, want nil", err)
	}
}
