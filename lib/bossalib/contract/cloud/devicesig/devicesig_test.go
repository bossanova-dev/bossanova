package devicesig

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/quick"
	"time"
)

type vectorFile struct {
	Version     int                `json:"version"`
	Domain      string             `json:"domain"`
	Encoding    string             `json:"encoding"`
	Now         int64              `json:"now"`
	Key         vectorKey          `json:"key"`
	OriginCases []vectorOriginCase `json:"originCases"`
	Cases       []vectorCase       `json:"cases"`
}

type vectorOriginCase struct {
	Input     string  `json:"input"`
	Canonical *string `json:"canonical"`
}

type vectorKey struct {
	SeedHex      string `json:"seedHex"`
	PublicKeyHex string `json:"publicKeyHex"`
	PKCS8Base64  string `json:"pkcs8Base64"`
}

type vectorRequest struct {
	Origin        string `json:"origin"`
	Method        string `json:"method"`
	Procedure     string `json:"procedure"`
	BodySHA256Hex string `json:"bodySha256Hex"`
	DeviceID      string `json:"deviceId"`
	SignedAt      int64  `json:"signedAt"`
	NonceHex      string `json:"nonceHex"`
}

type vectorCase struct {
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	SigningDomain string            `json:"signingDomain"`
	SignRequest   vectorRequest     `json:"signRequest"`
	VerifyRequest vectorRequest     `json:"verifyRequest"`
	MessageHex    string            `json:"messageHex"`
	SignatureHex  string            `json:"signatureHex"`
	Headers       map[string]string `json:"headers"`
	ExpectedError string            `json:"expectedError"`
}

func (vr vectorRequest) toRequest(t *testing.T) Request {
	t.Helper()
	var bodyHash []byte
	if vr.BodySHA256Hex != "" {
		bodyHash = mustDecodeHex(t, vr.BodySHA256Hex)
	}
	nonce := mustDecodeHex(t, vr.NonceHex)
	return Request{
		Origin:     vr.Origin,
		Method:     vr.Method,
		Procedure:  vr.Procedure,
		BodySHA256: bodyHash,
		DeviceID:   vr.DeviceID,
		SignedAt:   vr.SignedAt,
		Nonce:      nonce,
	}
}

func mustDecodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("decode hex %q: %v", s, err)
	}
	return b
}

func loadVectors(t *testing.T) vectorFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "vectors.json"))
	if err != nil {
		t.Fatalf("read vectors.json: %v", err)
	}
	var vf vectorFile
	if err := json.Unmarshal(raw, &vf); err != nil {
		t.Fatalf("unmarshal vectors.json: %v", err)
	}
	return vf
}

func expectedVectorError(t *testing.T, name string) error {
	t.Helper()
	switch name {
	case "":
		return nil
	case "malformed":
		return ErrMalformed
	case "stale":
		return ErrStale
	case "bad_signature":
		return ErrBadSignature
	case "invalid_public_key":
		return ErrInvalidPublicKey
	default:
		t.Fatalf("unknown expectedError %q", name)
		return nil
	}
}

func newTestKey(t *testing.T, seedByte byte) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	seed := bytes.Repeat([]byte{seedByte}, ed25519.SeedSize)
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	return pub, priv
}

func validSampleRequest() Request {
	sum := sha256.Sum256([]byte(`{"session_id":"ses_01"}`))
	return Request{
		Origin:     "https://cloud.bossanova.dev",
		Method:     "POST",
		Procedure:  "/bossanova.orchestrator.v1.OrchestratorService/GetSession",
		BodySHA256: sum[:],
		DeviceID:   "dev_01testdevice",
		SignedAt:   1700000000,
		Nonce:      []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
	}
}

func TestRequestSignatureVectors(t *testing.T) {
	vf := loadVectors(t)
	if vf.Domain != Domain {
		t.Fatalf("vector domain = %q, want %q", vf.Domain, Domain)
	}

	seed := mustDecodeHex(t, vf.Key.SeedHex)
	if len(seed) != ed25519.SeedSize {
		t.Fatalf("seed len = %d, want %d", len(seed), ed25519.SeedSize)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)

	wantPub := mustDecodeHex(t, vf.Key.PublicKeyHex)
	if !bytes.Equal(pub, wantPub) {
		t.Fatalf("derived public key = %x, want %x", pub, wantPub)
	}

	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal pkcs8: %v", err)
	}
	if got := base64.StdEncoding.EncodeToString(pkcs8DER); got != vf.Key.PKCS8Base64 {
		t.Fatalf("pkcs8Base64 = %q, want %q", got, vf.Key.PKCS8Base64)
	}

	seen := make(map[string]bool, len(vf.Cases))
	now := time.Unix(vf.Now, 0)

	for _, tc := range vf.Cases {
		seen[tc.Name] = true
		t.Run(tc.Name, func(t *testing.T) {
			signReq := tc.SignRequest.toRequest(t)
			verifyReq := tc.VerifyRequest.toRequest(t)
			wantMsg := mustDecodeHex(t, tc.MessageHex)
			wantSig := mustDecodeHex(t, tc.SignatureHex)
			wantErr := expectedVectorError(t, tc.ExpectedError)

			if tc.SigningDomain == "" {
				gotMsg := Message(signReq)
				if !bytes.Equal(gotMsg, wantMsg) {
					t.Fatalf("Message =\n%x\nwant\n%x", gotMsg, wantMsg)
				}
				gotSig := Sign(priv, signReq)
				if !bytes.Equal(gotSig, wantSig) {
					t.Fatalf("Sign =\n%x\nwant\n%x", gotSig, wantSig)
				}
			} else {
				defaultMsg := Message(signReq)
				if bytes.Equal(defaultMsg, wantMsg) {
					t.Fatalf("wrong_domain message unexpectedly matched default Domain")
				}
				suffix := bytes.TrimPrefix(defaultMsg, append([]byte(Domain), 0x00))
				rebuilt := append(append([]byte(tc.SigningDomain), 0x00), suffix...)
				if !bytes.Equal(rebuilt, wantMsg) {
					t.Fatalf("wrong_domain rebuilt message =\n%x\nwant\n%x", rebuilt, wantMsg)
				}
				if gotSig := ed25519.Sign(priv, rebuilt); !bytes.Equal(gotSig, wantSig) {
					t.Fatalf("wrong_domain sig =\n%x\nwant\n%x", gotSig, wantSig)
				}
			}

			gotHeaders := Headers(signReq, wantSig)
			for k, wantVal := range tc.Headers {
				if gotVal := gotHeaders.Get(k); gotVal != wantVal {
					t.Fatalf("header %q = %q, want %q", k, gotVal, wantVal)
				}
			}

			if tc.Name == "default_port_explicit" || tc.Name == "uppercase_host" {
				canon, err := CanonicalOrigin(signReq.Origin)
				if err != nil {
					t.Fatalf("CanonicalOrigin(%q): %v", signReq.Origin, err)
				}
				if canon != verifyReq.Origin {
					t.Fatalf("CanonicalOrigin(%q) = %q, want %q", signReq.Origin, canon, verifyReq.Origin)
				}
				if !bytes.Equal(Message(signReq), Message(verifyReq)) {
					t.Fatalf("canonicalized Message mismatch between %q and %q", signReq.Origin, verifyReq.Origin)
				}
			}

			err := Verify(pub, verifyReq, wantSig, now)
			if wantErr == nil {
				if err != nil {
					t.Fatalf("Verify = %v, want nil", err)
				}
				devID, signedAt, nonce, sig, err := ParseHeaders(gotHeaders)
				if err != nil {
					t.Fatalf("ParseHeaders = %v, want nil", err)
				}
				parsedReq := verifyReq
				parsedReq.DeviceID = devID
				parsedReq.SignedAt = signedAt
				parsedReq.Nonce = nonce
				if err := Verify(pub, parsedReq, sig, now); err != nil {
					t.Fatalf("Verify after ParseHeaders = %v, want nil", err)
				}
			} else if !errors.Is(err, wantErr) {
				t.Fatalf("Verify = %v, want %v", err, wantErr)
			}
		})
	}

	required := []string{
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
	}
	for _, name := range required {
		if !seen[name] {
			t.Errorf("missing required vector case %q", name)
		}
	}
}

func TestRequestSignatureMessageLayout(t *testing.T) {
	req := validSampleRequest()
	got := Message(req)

	var want []byte
	want = append(want, Domain...)
	want = append(want, 0x00)
	appendLP := func(b []byte) {
		want = binary.BigEndian.AppendUint32(want, uint32(len(b)))
		want = append(want, b...)
	}
	appendLP([]byte("https://cloud.bossanova.dev"))
	appendLP([]byte("POST"))
	appendLP([]byte("/bossanova.orchestrator.v1.OrchestratorService/GetSession"))
	appendLP(req.BodySHA256)
	appendLP([]byte("dev_01testdevice"))
	appendLP([]byte("1700000000"))
	appendLP(req.Nonce)

	if !bytes.Equal(got, want) {
		t.Fatalf("Message =\n%x\nwant\n%x", got, want)
	}

	a := req
	a.Method = "POST/"
	a.Procedure = "x"
	b := req
	b.Method = "POST"
	b.Procedure = "/x"
	if bytes.Equal(Message(a), Message(b)) {
		t.Fatal("adjacent fields aliased in Message")
	}

	bad := req
	bad.Origin = "not a valid origin"
	msg := Message(bad)
	if !bytes.Contains(msg, []byte(bad.Origin)) {
		t.Fatalf("Message with unparseable origin should include raw origin")
	}
}

func TestRequestSignatureCanonicalOrigin(t *testing.T) {
	vf := loadVectors(t)
	var validCount, invalidCount int
	for _, tc := range vf.OriginCases {
		if tc.Canonical != nil {
			validCount++
			want := *tc.Canonical
			t.Run("valid/"+tc.Input, func(t *testing.T) {
				got, err := CanonicalOrigin(tc.Input)
				if err != nil {
					t.Fatalf("CanonicalOrigin(%q) unexpected error: %v", tc.Input, err)
				}
				if got != want {
					t.Fatalf("CanonicalOrigin(%q) = %q, want %q", tc.Input, got, want)
				}
			})
			continue
		}
		invalidCount++
		t.Run("invalid/"+fmt.Sprintf("%q", tc.Input), func(t *testing.T) {
			got, err := CanonicalOrigin(tc.Input)
			if err == nil {
				t.Fatalf("CanonicalOrigin(%q) = %q, want error", tc.Input, got)
			}
			if !errors.Is(err, ErrMalformed) {
				t.Fatalf("CanonicalOrigin(%q) error = %v, want ErrMalformed", tc.Input, err)
			}
		})
	}
	if validCount == 0 || invalidCount == 0 {
		t.Fatalf("originCases must cover both valid (%d) and invalid (%d) inputs", validCount, invalidCount)
	}
}

func TestRequestSignatureOriginProperty(t *testing.T) {
	pub, priv := newTestKey(t, 0x2a)
	now := time.Unix(1700000000, 0)
	base := validSampleRequest()

	schemes := []string{"http", "https"}
	hosts := []string{
		"cloud.bossanova.dev",
		"staging.bossanova.dev",
		"example.com",
		"localhost",
		"127.0.0.1",
		"[::1]",
		"[2001:db8::1]",
		"[::ffff:127.0.0.1]",
		"[::ffff:7f00:1]",
	}
	ports := []string{"", "80", "443", "8080", "8443"}

	buildOrigin := func(si, hi, pi uint8, upper bool) string {
		s := schemes[int(si)%len(schemes)]
		h := hosts[int(hi)%len(hosts)]
		p := ports[int(pi)%len(ports)]
		raw := s + "://" + h
		if p != "" {
			raw += ":" + p
		}
		if upper {
			raw = strings.ToUpper(raw)
		}
		return raw
	}

	prop := func(s1, h1, p1, s2, h2, p2 uint8, upper1, upper2 bool) bool {
		o1 := buildOrigin(s1, h1, p1, upper1)
		o2 := buildOrigin(s2, h2, p2, upper2)
		c1, err1 := CanonicalOrigin(o1)
		c2, err2 := CanonicalOrigin(o2)
		if err1 != nil || err2 != nil {
			return false
		}

		signReq := base
		signReq.Origin = o1
		sig := Sign(priv, signReq)

		sameReq := base
		sameReq.Origin = c1
		if err := Verify(pub, sameReq, sig, now); err != nil {
			return false
		}

		otherReq := base
		otherReq.Origin = o2
		err := Verify(pub, otherReq, sig, now)
		if c1 == c2 {
			return err == nil
		}
		return errors.Is(err, ErrBadSignature)
	}

	cfg := &quick.Config{
		MaxCount: 250,
		Rand:     rand.New(rand.NewSource(42)),
	}
	if err := quick.Check(prop, cfg); err != nil {
		t.Fatalf("origin binding property failed: %v", err)
	}
}

func TestRequestSignatureMalformedFields(t *testing.T) {
	pub, priv := newTestKey(t, 0x3b)
	now := time.Unix(1700000000, 0)

	maxID := strings.Repeat("a", MaxDeviceIDLen)
	for _, id := range []string{"x", maxID, "!~#$%&'*+-.^_`|09AZaz"} {
		req := validSampleRequest()
		req.DeviceID = id
		sig := Sign(priv, req)
		if err := Verify(pub, req, sig, now); err != nil {
			t.Fatalf("Verify with valid DeviceID %q: %v", id, err)
		}
	}

	malformedCases := []struct {
		name   string
		mutate func(*Request)
	}{
		{"empty origin", func(r *Request) { r.Origin = "" }},
		{"origin with path", func(r *Request) { r.Origin = "https://cloud.bossanova.dev/rpc" }},
		{"origin with query", func(r *Request) { r.Origin = "https://cloud.bossanova.dev?x=1" }},
		{"origin with fragment", func(r *Request) { r.Origin = "https://cloud.bossanova.dev#top" }},
		{"origin with userinfo", func(r *Request) { r.Origin = "https://u@cloud.bossanova.dev" }},
		{"origin with bad scheme", func(r *Request) { r.Origin = "wss://cloud.bossanova.dev" }},
		{"origin with non-ascii host", func(r *Request) { r.Origin = "https://\u0130.example" }},
		{"empty method", func(r *Request) { r.Method = "" }},
		{"empty procedure", func(r *Request) { r.Procedure = "" }},
		{"body hash 1 byte", func(r *Request) { r.BodySHA256 = []byte{0x01} }},
		{"body hash 31 bytes", func(r *Request) { r.BodySHA256 = make([]byte, sha256.Size-1) }},
		{"body hash 33 bytes", func(r *Request) { r.BodySHA256 = make([]byte, sha256.Size+1) }},
		{"nil nonce", func(r *Request) { r.Nonce = nil }},
		{"empty nonce", func(r *Request) { r.Nonce = []byte{} }},
		{"short nonce", func(r *Request) { r.Nonce = make([]byte, NonceSize-1) }},
		{"long nonce", func(r *Request) { r.Nonce = make([]byte, NonceSize+1) }},
		{"empty device id", func(r *Request) { r.DeviceID = "" }},
		{"device id 65 bytes", func(r *Request) { r.DeviceID = strings.Repeat("a", MaxDeviceIDLen+1) }},
		{"device id with space", func(r *Request) { r.DeviceID = "dev 01" }},
		{"device id with tab", func(r *Request) { r.DeviceID = "dev\t01" }},
		{"device id with newline", func(r *Request) { r.DeviceID = "dev\n01" }},
		{"device id with nul", func(r *Request) { r.DeviceID = "dev\x0001" }},
		{"device id with del", func(r *Request) { r.DeviceID = "dev\x7f01" }},
		{"device id with non-ascii", func(r *Request) { r.DeviceID = "dev_é" }},
	}

	for _, tc := range malformedCases {
		t.Run(tc.name, func(t *testing.T) {
			req := validSampleRequest()
			tc.mutate(&req)
			sig := Sign(priv, req)
			err := Verify(pub, req, sig, now)
			if !errors.Is(err, ErrMalformed) {
				t.Fatalf("Verify = %v, want ErrMalformed", err)
			}
		})
	}

	badKeyCases := [][]byte{nil, {}, make([]byte, ed25519.PublicKeySize-1), make([]byte, ed25519.PublicKeySize+1)}
	for _, k := range badKeyCases {
		if err := Verify(k, Request{}, nil, now); !errors.Is(err, ErrInvalidPublicKey) {
			t.Fatalf("Verify(len(pub)=%d) = %v, want ErrInvalidPublicKey", len(k), err)
		}
	}
}

func TestRequestSignatureTimeWindowEdges(t *testing.T) {
	pub, priv := newTestKey(t, 0x4c)
	now := time.Unix(1700000000, 0)

	cases := []struct {
		name     string
		signedAt int64
		want     error
	}{
		{"at exact -MaxAge", now.Add(-MaxAge).Unix(), nil},
		{"1s older than -MaxAge", now.Add(-MaxAge - time.Second).Unix(), ErrStale},
		{"at now", now.Unix(), nil},
		{"at exact +MaxFuture", now.Add(MaxFuture).Unix(), nil},
		{"1s ahead of +MaxFuture", now.Add(MaxFuture + time.Second).Unix(), ErrStale},
		{"min int64", math.MinInt64, ErrStale},
		{"max int64", math.MaxInt64, ErrStale},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := validSampleRequest()
			req.SignedAt = tc.signedAt
			sig := Sign(priv, req)
			err := Verify(pub, req, sig, now)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("Verify = %v, want nil", err)
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatalf("Verify = %v, want %v", err, tc.want)
			}
		})
	}

	staleMalformed := validSampleRequest()
	staleMalformed.SignedAt = now.Add(-MaxAge - time.Minute).Unix()
	staleMalformed.Nonce = []byte{1, 2, 3}
	if err := Verify(pub, staleMalformed, Sign(priv, staleMalformed), now); !errors.Is(err, ErrMalformed) {
		t.Fatalf("Verify(stale+malformed) = %v, want ErrMalformed", err)
	}

	staleBadSig := validSampleRequest()
	staleBadSig.SignedAt = now.Add(-MaxAge - time.Minute).Unix()
	if err := Verify(pub, staleBadSig, make([]byte, ed25519.SignatureSize), now); !errors.Is(err, ErrStale) {
		t.Fatalf("Verify(stale+badSig) = %v, want ErrStale", err)
	}
}

func TestRequestSignatureBadSignatures(t *testing.T) {
	pub, priv := newTestKey(t, 0x5d)
	otherPub, _ := newTestKey(t, 0x6e)
	now := time.Unix(1700000000, 0)

	req := validSampleRequest()
	sig := Sign(priv, req)
	flipped := append([]byte(nil), sig...)
	flipped[0] ^= 0x01

	cases := []struct {
		name string
		pub  []byte
		req  Request
		sig  []byte
	}{
		{"wrong key", otherPub, req, sig},
		{"flipped bit", pub, req, flipped},
		{"nil signature", pub, req, nil},
		{"short signature", pub, req, sig[:ed25519.SignatureSize-1]},
		{"long signature", pub, req, append(append([]byte(nil), sig...), 0)},
		{"altered method", pub, func() Request { r := req; r.Method = "GET"; return r }(), sig},
		{"altered device id", pub, func() Request { r := req; r.DeviceID = "dev_other"; return r }(), sig},
		{"altered signedAt", pub, func() Request { r := req; r.SignedAt++; return r }(), sig},
		{"altered nonce", pub, func() Request {
			r := req
			r.Nonce = append([]byte(nil), req.Nonce...)
			r.Nonce[0] ^= 0xff
			return r
		}(), sig},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := Verify(tc.pub, tc.req, tc.sig, now); !errors.Is(err, ErrBadSignature) {
				t.Fatalf("Verify = %v, want ErrBadSignature", err)
			}
		})
	}
}

func TestRequestSignatureHeaders(t *testing.T) {
	_, priv := newTestKey(t, 0x7f)
	req := validSampleRequest()
	sig := Sign(priv, req)

	h := Headers(req, sig)
	devID, signedAt, nonce, gotSig, err := ParseHeaders(h)
	if err != nil {
		t.Fatalf("ParseHeaders round trip: %v", err)
	}
	if devID != req.DeviceID || signedAt != req.SignedAt || !bytes.Equal(nonce, req.Nonce) || !bytes.Equal(gotSig, sig) {
		t.Fatalf("ParseHeaders mismatch: got (%q, %d, %x, %x)", devID, signedAt, nonce, gotSig)
	}

	clone := func() http.Header {
		return h.Clone()
	}

	nonCanonicalNonce := h.Get(HeaderNonce)
	lastIdx := len(nonCanonicalNonce) - 1
	nonCanonicalNonce = nonCanonicalNonce[:lastIdx] + "x"

	badHeaders := []struct {
		name string
		make func() http.Header
	}{
		{"nil headers", func() http.Header { return nil }},
		{"missing device id", func() http.Header { c := clone(); c.Del(HeaderDeviceID); return c }},
		{"missing signed at", func() http.Header { c := clone(); c.Del(HeaderSignedAt); return c }},
		{"missing nonce", func() http.Header { c := clone(); c.Del(HeaderNonce); return c }},
		{"missing signature", func() http.Header { c := clone(); c.Del(HeaderSignature); return c }},
		{"empty device id", func() http.Header { c := clone(); c.Set(HeaderDeviceID, ""); return c }},
		{"empty signed at", func() http.Header { c := clone(); c.Set(HeaderSignedAt, ""); return c }},
		{"empty nonce", func() http.Header { c := clone(); c.Set(HeaderNonce, ""); return c }},
		{"empty signature", func() http.Header { c := clone(); c.Set(HeaderSignature, ""); return c }},
		{"duplicate device id", func() http.Header { c := clone(); c.Add(HeaderDeviceID, req.DeviceID); return c }},
		{"duplicate signed at", func() http.Header { c := clone(); c.Add(HeaderSignedAt, "1700000000"); return c }},
		{"duplicate nonce", func() http.Header { c := clone(); c.Add(HeaderNonce, h.Get(HeaderNonce)); return c }},
		{"duplicate signature", func() http.Header { c := clone(); c.Add(HeaderSignature, h.Get(HeaderSignature)); return c }},
		{"invalid device id space", func() http.Header { c := clone(); c.Set(HeaderDeviceID, "bad id"); return c }},
		{"invalid device id too long", func() http.Header {
			c := clone()
			c.Set(HeaderDeviceID, strings.Repeat("a", MaxDeviceIDLen+1))
			return c
		}},
		{"non-integer signed at", func() http.Header { c := clone(); c.Set(HeaderSignedAt, "not-a-number"); return c }},
		{"signed at with plus", func() http.Header { c := clone(); c.Set(HeaderSignedAt, "+1700000000"); return c }},
		{"signed at with leading zero", func() http.Header { c := clone(); c.Set(HeaderSignedAt, "01700000000"); return c }},
		{"signed at with space", func() http.Header { c := clone(); c.Set(HeaderSignedAt, " 1700000000"); return c }},
		{"padded base64url nonce", func() http.Header {
			c := clone()
			c.Set(HeaderNonce, base64.URLEncoding.EncodeToString(req.Nonce))
			return c
		}},
		{"padded base64url signature", func() http.Header {
			c := clone()
			c.Set(HeaderSignature, base64.URLEncoding.EncodeToString(sig))
			return c
		}},
		{"standard base64 signature", func() http.Header {
			std := base64.RawStdEncoding.EncodeToString(bytes.Repeat([]byte{0xff}, ed25519.SignatureSize))
			c := clone()
			c.Set(HeaderSignature, std)
			return c
		}},
		{"non-canonical trailing bits nonce", func() http.Header { c := clone(); c.Set(HeaderNonce, nonCanonicalNonce); return c }},
		{"newline in nonce", func() http.Header {
			c := clone()
			c.Set(HeaderNonce, h.Get(HeaderNonce)[:10]+"\n"+h.Get(HeaderNonce)[10:])
			return c
		}},
		{"short decoded nonce", func() http.Header {
			c := clone()
			c.Set(HeaderNonce, base64.RawURLEncoding.EncodeToString(req.Nonce[:NonceSize-1]))
			return c
		}},
		{"long decoded nonce", func() http.Header {
			c := clone()
			c.Set(HeaderNonce, base64.RawURLEncoding.EncodeToString(append(append([]byte(nil), req.Nonce...), 0)))
			return c
		}},
		{"short decoded signature", func() http.Header {
			c := clone()
			c.Set(HeaderSignature, base64.RawURLEncoding.EncodeToString(sig[:ed25519.SignatureSize-1]))
			return c
		}},
		{"long decoded signature", func() http.Header {
			c := clone()
			c.Set(HeaderSignature, base64.RawURLEncoding.EncodeToString(append(append([]byte(nil), sig...), 0)))
			return c
		}},
	}

	for _, tc := range badHeaders {
		t.Run(tc.name, func(t *testing.T) {
			_, _, _, _, err := ParseHeaders(tc.make())
			if !errors.Is(err, ErrMalformed) {
				t.Fatalf("ParseHeaders = %v, want ErrMalformed", err)
			}
		})
	}
}
