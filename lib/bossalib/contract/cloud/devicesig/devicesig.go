// Package devicesig defines the origin-bound Ed25519 request signature shared
// across Bossanova clients and bosso (BOS-2853).
//
// Clients sign each HTTP request over the cloud's canonical origin, HTTP
// method, procedure (path plus raw query), optional unary body SHA-256 digest,
// device identifier, signing timestamp, and 16-byte nonce. Binding the request
// to the cloud's own origin prevents a credential or signed request captured at
// one cloud from being replayed at another.
package devicesig

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// Domain separates this signature from any other use of the same key.
	Domain = "bossanova.cloud-request.v1"

	// MaxAge is how far in the past a signing timestamp may sit before Verify
	// refuses the request as ErrStale.
	MaxAge = 2 * time.Minute

	// MaxFuture is how far ahead of the verifier's clock a signing timestamp
	// may sit before Verify refuses the request as ErrStale.
	MaxFuture = 1 * time.Minute

	// NonceSize is the exact byte length required for Request.Nonce.
	NonceSize = 16

	// MaxDeviceIDLen is the maximum byte length of Request.DeviceID.
	MaxDeviceIDLen = 64

	// HeaderDeviceID carries the opaque signing device identifier.
	HeaderDeviceID = "Bossanova-Device-Id"
	// HeaderSignedAt carries the decimal Unix seconds signing timestamp.
	HeaderSignedAt = "Bossanova-Device-Signed-At"
	// HeaderNonce carries the unpadded base64url-encoded 16-byte nonce.
	HeaderNonce = "Bossanova-Device-Nonce"
	// HeaderSignature carries the unpadded base64url-encoded 64-byte signature.
	HeaderSignature = "Bossanova-Device-Signature"
)

var (
	// ErrInvalidPublicKey reports a public key that is not an Ed25519 key.
	ErrInvalidPublicKey = errors.New("devicesig: public key is not a valid ed25519 key")
	// ErrMalformed reports a request or header set that fails structural validation.
	ErrMalformed = errors.New("devicesig: malformed request or headers")
	// ErrStale reports a signing time outside [now-MaxAge, now+MaxFuture].
	ErrStale = errors.New("devicesig: signing time is outside the allowed window")
	// ErrBadSignature reports a signature that does not verify.
	ErrBadSignature = errors.New("devicesig: signature does not verify")
)

// Request carries the request attributes bound by a device signature.
//
// Procedure is the request path, plus "?" and the raw query when there is one
// (Connect GET requests carry the message in the query).
//
// BodySHA256 is the 32-byte SHA-256 digest of the exact request body for unary
// calls and empty for streaming procedures. The verifier, not the client,
// decides which applies so a client cannot leave a unary body unbound.
type Request struct {
	Origin     string
	Method     string
	Procedure  string
	BodySHA256 []byte
	DeviceID   string
	SignedAt   int64
	Nonce      []byte
}

// CanonicalOrigin normalizes raw to a lower-cased ASCII scheme://host[:port]
// origin with default ports elided (443 for https, 80 for http).
//
// Only http and https origins with printable ASCII characters are accepted;
// internationalized hostnames must be passed in punycode (A-label) form so Go
// and browser clients canonicalize identically. Any missing host, userinfo,
// path (including "/"), query (including bare "?"), fragment (including bare
// "#"), whitespace, control character, non-ASCII character, or invalid port
// returns an error wrapping ErrMalformed.
func CanonicalOrigin(raw string) (string, error) {
	if raw == "" || hasDisallowedOriginByte(raw) {
		return "", fmt.Errorf("%w: empty or invalid origin characters", ErrMalformed)
	}
	rawScheme, rest, ok := strings.Cut(raw, "://")
	if !ok {
		return "", fmt.Errorf("%w: origin missing scheme separator", ErrMalformed)
	}
	scheme := strings.ToLower(rawScheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%w: unsupported origin scheme %q", ErrMalformed, rawScheme)
	}
	if rest == "" || strings.ContainsAny(rest, "/?#@\\") {
		return "", fmt.Errorf("%w: origin must not contain userinfo, path, query, or fragment", ErrMalformed)
	}

	var host, port string
	var err error
	if strings.HasPrefix(rest, "[") {
		host, port, err = parseIPv6Authority(rest)
	} else {
		host, port, err = parseHostAuthority(scheme, rest)
	}
	if err != nil {
		return "", err
	}

	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" {
		return scheme + "://" + host + ":" + port, nil
	}
	return scheme + "://" + host, nil
}

// Message returns the exact domain-separated byte sequence signed for r:
//
//	Domain 0x00 || field(Origin) || field(Method) || field(Procedure) ||
//	field(BodySHA256) || field(DeviceID) || field(decimal(SignedAt)) || field(Nonce)
//
// Each field is encoded as a big-endian uint32 byte length followed by its raw
// bytes so no two field boundaries can alias.
//
// If CanonicalOrigin(r.Origin) succeeds, the canonicalized origin is encoded so
// equivalent spellings such as https://X:443 and https://x produce identical
// bytes. Otherwise r.Origin is encoded verbatim so Message remains pure and
// never panics.
func Message(r Request) []byte {
	origin := r.Origin
	if canon, err := CanonicalOrigin(r.Origin); err == nil {
		origin = canon
	}
	var signedAtBuf [24]byte
	signedAtBytes := strconv.AppendInt(signedAtBuf[:0], r.SignedAt, 10)

	total := len(Domain) + 1 +
		7*4 +
		len(origin) +
		len(r.Method) +
		len(r.Procedure) +
		len(r.BodySHA256) +
		len(r.DeviceID) +
		len(signedAtBytes) +
		len(r.Nonce)

	buf := make([]byte, 0, total)
	buf = append(buf, Domain...)
	buf = append(buf, 0x00)
	buf = appendFieldString(buf, origin)
	buf = appendFieldString(buf, r.Method)
	buf = appendFieldString(buf, r.Procedure)
	buf = appendFieldBytes(buf, r.BodySHA256)
	buf = appendFieldString(buf, r.DeviceID)
	buf = appendFieldBytes(buf, signedAtBytes)
	buf = appendFieldBytes(buf, r.Nonce)
	return buf
}

// Sign returns the Ed25519 signature of Message(r) under key.
func Sign(key ed25519.PrivateKey, r Request) []byte {
	return ed25519.Sign(key, Message(r))
}

// Verify checks publicKey, the structural validity of r, the signing time
// window [now-MaxAge, now+MaxFuture], and signature over Message(r).
//
// The verifier MUST always build Request.Origin from its own configured origin
// and Method, Procedure, and BodySHA256 from the request it received; a
// signature made for another origin therefore fails as ErrBadSignature.
//
// Checks run in strict order: ErrInvalidPublicKey, ErrMalformed, ErrStale,
// then ErrBadSignature.
func Verify(publicKey []byte, r Request, signature []byte, now time.Time) error {
	if len(publicKey) != ed25519.PublicKeySize {
		return ErrInvalidPublicKey
	}
	origin, err := CanonicalOrigin(r.Origin)
	if err != nil {
		return ErrMalformed
	}
	if !validRequestFields(r) {
		return ErrMalformed
	}

	age := now.Sub(time.Unix(r.SignedAt, 0))
	if age > MaxAge || age < -MaxFuture {
		return ErrStale
	}

	canonReq := r
	canonReq.Origin = origin
	if len(signature) != ed25519.SignatureSize || !ed25519.Verify(ed25519.PublicKey(publicKey), Message(canonReq), signature) {
		return ErrBadSignature
	}
	return nil
}

// Headers builds the HTTP headers carrying a signed request's device id,
// signing timestamp, unpadded base64url nonce, and unpadded base64url
// signature.
func Headers(r Request, signature []byte) http.Header {
	h := make(http.Header, 4)
	h.Set(HeaderDeviceID, r.DeviceID)
	h.Set(HeaderSignedAt, strconv.FormatInt(r.SignedAt, 10))
	h.Set(HeaderNonce, base64.RawURLEncoding.EncodeToString(r.Nonce))
	h.Set(HeaderSignature, base64.RawURLEncoding.EncodeToString(signature))
	return h
}

// ParseHeaders extracts and validates the four device signature headers from h.
//
// Missing, empty, duplicate, non-canonical, or wrong-length values fail with
// ErrMalformed.
func ParseHeaders(h http.Header) (deviceID string, signedAt int64, nonce, signature []byte, err error) {
	if h == nil {
		return "", 0, nil, nil, ErrMalformed
	}
	rawDeviceID, ok := singleHeader(h, HeaderDeviceID)
	if !ok || !validDeviceID(rawDeviceID) {
		return "", 0, nil, nil, ErrMalformed
	}
	rawSignedAt, ok := singleHeader(h, HeaderSignedAt)
	if !ok {
		return "", 0, nil, nil, ErrMalformed
	}
	parsedSignedAt, err := strconv.ParseInt(rawSignedAt, 10, 64)
	if err != nil || strconv.FormatInt(parsedSignedAt, 10) != rawSignedAt {
		return "", 0, nil, nil, ErrMalformed
	}
	rawNonce, ok := singleHeader(h, HeaderNonce)
	if !ok {
		return "", 0, nil, nil, ErrMalformed
	}
	parsedNonce, ok := decodeCanonicalBase64URL(rawNonce, NonceSize)
	if !ok {
		return "", 0, nil, nil, ErrMalformed
	}
	rawSig, ok := singleHeader(h, HeaderSignature)
	if !ok {
		return "", 0, nil, nil, ErrMalformed
	}
	parsedSig, ok := decodeCanonicalBase64URL(rawSig, ed25519.SignatureSize)
	if !ok {
		return "", 0, nil, nil, ErrMalformed
	}
	return rawDeviceID, parsedSignedAt, parsedNonce, parsedSig, nil
}

func validRequestFields(r Request) bool {
	if r.Method == "" || r.Procedure == "" {
		return false
	}
	if len(r.BodySHA256) != 0 && len(r.BodySHA256) != sha256.Size {
		return false
	}
	if len(r.Nonce) != NonceSize {
		return false
	}
	return validDeviceID(r.DeviceID)
}

func validDeviceID(id string) bool {
	if len(id) == 0 || len(id) > MaxDeviceIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x21 || id[i] > 0x7e {
			return false
		}
	}
	return true
}

func hasDisallowedOriginByte(raw string) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] <= 0x20 || raw[i] >= 0x7f {
			return true
		}
	}
	return false
}

func parseIPv6Authority(rest string) (string, string, error) {
	idx := strings.IndexByte(rest, ']')
	if idx <= 1 {
		return "", "", fmt.Errorf("%w: malformed IPv6 host", ErrMalformed)
	}
	inner := rest[1:idx]
	if strings.Contains(inner, "%") {
		return "", "", fmt.Errorf("%w: IPv6 zone identifier not allowed", ErrMalformed)
	}
	addr, err := netip.ParseAddr(inner)
	if err != nil || !addr.Is6() {
		return "", "", fmt.Errorf("%w: invalid IPv6 address", ErrMalformed)
	}
	after := rest[idx+1:]
	var port string
	if after != "" {
		if !strings.HasPrefix(after, ":") {
			return "", "", fmt.Errorf("%w: unexpected suffix after IPv6 host", ErrMalformed)
		}
		port, err = parsePort(after[1:])
		if err != nil {
			return "", "", err
		}
	}
	formatted := addr.String()
	if addr.Is4In6() {
		// Match WHATWG URL IPv6 serialization so browsers and Go agree on
		// IPv4-mapped IPv6 origins (e.g. [::ffff:127.0.0.1] -> [::ffff:7f00:1]).
		raw16 := addr.As16()
		formatted = fmt.Sprintf(
			"::ffff:%x:%x",
			binary.BigEndian.Uint16(raw16[12:14]),
			binary.BigEndian.Uint16(raw16[14:16]),
		)
	}
	return "[" + formatted + "]", port, nil
}

func parseHostAuthority(scheme, rest string) (string, string, error) {
	if strings.ContainsAny(rest, "[]") || strings.Count(rest, ":") > 1 {
		return "", "", fmt.Errorf("%w: malformed host authority", ErrMalformed)
	}
	hostPart, portPart, hasColon := strings.Cut(rest, ":")
	if hostPart == "" {
		return "", "", fmt.Errorf("%w: missing host", ErrMalformed)
	}
	if strings.ContainsAny(hostPart, "%<>^|\"'`") {
		return "", "", fmt.Errorf("%w: invalid host characters", ErrMalformed)
	}
	var port string
	var err error
	if hasColon {
		port, err = parsePort(portPart)
		if err != nil {
			return "", "", err
		}
	}
	u, err := url.Parse(scheme + "://" + rest)
	if err != nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" ||
		u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", "", fmt.Errorf("%w: invalid origin URL", ErrMalformed)
	}
	return strings.ToLower(hostPart), port, nil
}

func parsePort(raw string) (string, error) {
	if raw == "" || raw[0] == '0' {
		return "", fmt.Errorf("%w: invalid port %q", ErrMalformed, raw)
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return "", fmt.Errorf("%w: non-numeric port %q", ErrMalformed, raw)
		}
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("%w: port out of range %q", ErrMalformed, raw)
	}
	return raw, nil
}

func appendFieldBytes(buf, b []byte) []byte {
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(b)))
	return append(buf, b...)
}

func appendFieldString(buf []byte, s string) []byte {
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(s)))
	return append(buf, s...)
}

func singleHeader(h http.Header, name string) (string, bool) {
	vals := h.Values(name)
	if len(vals) != 1 || vals[0] == "" {
		return "", false
	}
	return vals[0], true
}

func decodeCanonicalBase64URL(raw string, wantLen int) ([]byte, bool) {
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil || len(decoded) != wantLen {
		return nil, false
	}
	if base64.RawURLEncoding.EncodeToString(decoded) != raw {
		return nil, false
	}
	return decoded, true
}
