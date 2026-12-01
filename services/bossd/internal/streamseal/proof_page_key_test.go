package streamseal

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

type proofPageKeyVectorContext struct {
	DaemonID       string `json:"daemonId"`
	ViewerDeviceID string `json:"viewerDeviceId"`
	SessionID      string `json:"sessionId"`
	PRNumber       int    `json:"prNumber"`
	HeadSHA        string `json:"headSha"`
	RequestNonce   string `json:"requestNonce"`
}

type proofPageKeyVectors struct {
	Version                 int                       `json:"version"`
	Encoding                string                    `json:"encoding"`
	Context                 proofPageKeyVectorContext `json:"context"`
	ViewerPrivateKey        string                    `json:"viewerPrivateKey"`
	ViewerPublicKey         string                    `json:"viewerPublicKey"`
	DaemonIdentityPublicKey string                    `json:"daemonIdentityPublicKey"`
	PageKey                 string                    `json:"pageKey"`
	Fragment                string                    `json:"fragment"`
	Info                    string                    `json:"info"`
	Statement               string                    `json:"statement"`
	Box                     string                    `json:"box"`
	Signature               string                    `json:"signature"`
}

func (c proofPageKeyVectorContext) context(t *testing.T) ProofPageKeyContext {
	t.Helper()
	return ProofPageKeyContext{c.DaemonID, c.ViewerDeviceID, c.SessionID, c.PRNumber, c.HeadSHA, unhex(t, c.RequestNonce)}
}

func newProofKeyParties(t *testing.T) (*ecdh.PrivateKey, ed25519.PrivateKey) {
	t.Helper()
	viewer, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, identity, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return viewer, identity
}

func proofContext() ProofPageKeyContext {
	return ProofPageKeyContext{"daemon", "viewer", "session", 12, "abc123", bytes.Repeat([]byte{7}, ViewerCommandNonceSize)}
}

func TestProofPageKeyOpensOnlyForItsViewerSignerAndContext(t *testing.T) {
	viewer, identity := newProofKeyParties(t)
	pageKey := bytes.Repeat([]byte{9}, 32)
	pc := proofContext()
	sealed, err := SealProofPageKey(viewer.PublicKey().Bytes(), pageKey, pc, identity)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed.Box, pageKey) {
		t.Fatal("sealed box carries the plaintext page key")
	}
	daemonPub := identity.Public().(ed25519.PublicKey)
	if got, err := OpenProofPageKey(viewer, daemonPub, pc, sealed); err != nil || !bytes.Equal(got, pageKey) {
		t.Fatalf("round trip = %x, %v", got, err)
	}

	otherViewer, otherIdentity := newProofKeyParties(t)
	changes := map[string]func(*ProofPageKeyContext){
		"daemon":  func(c *ProofPageKeyContext) { c.DaemonID = "other" },
		"viewer":  func(c *ProofPageKeyContext) { c.ViewerDeviceID = "other" },
		"session": func(c *ProofPageKeyContext) { c.SessionID = "other" },
		"pr":      func(c *ProofPageKeyContext) { c.PRNumber = 13 },
		"head":    func(c *ProofPageKeyContext) { c.HeadSHA = "def456" },
		"nonce":   func(c *ProofPageKeyContext) { c.RequestNonce = bytes.Repeat([]byte{8}, ViewerCommandNonceSize) },
	}
	for name, change := range changes {
		changed := proofContext()
		change(&changed)
		if _, err := OpenProofPageKey(viewer, daemonPub, changed, sealed); err == nil {
			t.Errorf("changed %s accepted", name)
		}
	}
	if _, err := OpenProofPageKey(otherViewer, daemonPub, pc, sealed); err == nil {
		t.Error("another viewer opened the box")
	}
	if _, err := OpenProofPageKey(viewer, otherIdentity.Public().(ed25519.PublicKey), pc, sealed); err == nil {
		t.Error("another daemon identity verified the box")
	}
	tampered := SealedProofPageKey{bytes.Clone(sealed.Box), sealed.Signature}
	tampered.Box[len(tampered.Box)-1] ^= 1
	if _, err := OpenProofPageKey(viewer, daemonPub, pc, tampered); err == nil {
		t.Error("tampered box accepted")
	}
}

func TestProofPageKeyIsDomainSeparatedFromAttachKeys(t *testing.T) {
	viewer, identity := newProofKeyParties(t)
	pageKey := bytes.Repeat([]byte{9}, 32)
	ac := AttachContext{"daemon", "viewer", "session", "12"}
	attach, err := SealAttachKey(viewer.PublicKey().Bytes(), pageKey, ac, identity)
	if err != nil {
		t.Fatal(err)
	}
	pc := ProofPageKeyContext{"daemon", "viewer", "session", 12, "abc123", bytes.Repeat([]byte{7}, ViewerCommandNonceSize)}
	if _, err := OpenProofPageKey(viewer, identity.Public().(ed25519.PublicKey), pc, SealedProofPageKey(attach)); err == nil {
		t.Fatal("an attach key box opened as a proof page key")
	}
}

func TestSealProofPageKeyRefusesIncompleteContext(t *testing.T) {
	viewer, identity := newProofKeyParties(t)
	for name, pc := range map[string]ProofPageKeyContext{
		"no pr":       {"d", "v", "s", 0, "h", bytes.Repeat([]byte{1}, ViewerCommandNonceSize)},
		"no head":     {"d", "v", "s", 1, "", bytes.Repeat([]byte{1}, ViewerCommandNonceSize)},
		"short nonce": {"d", "v", "s", 1, "h", []byte{1}},
	} {
		if _, err := SealProofPageKey(viewer.PublicKey().Bytes(), bytes.Repeat([]byte{9}, 32), pc, identity); err == nil {
			t.Errorf("%s: sealed", name)
		}
	}
}

func TestProofPageKeyVectors(t *testing.T) {
	const path = "testdata/proof_page_key_vectors.json"
	if *updateVectors {
		data, err := json.MarshalIndent(generateProofPageKeyVectors(t), "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v proofPageKeyVectors
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	viewer, err := ecdh.X25519().NewPrivateKey(unhex(t, v.ViewerPrivateKey))
	if err != nil || !bytes.Equal(viewer.PublicKey().Bytes(), unhex(t, v.ViewerPublicKey)) {
		t.Fatalf("viewer key: %v", err)
	}
	pc := v.Context.context(t)
	box := unhex(t, v.Box)
	if !bytes.Equal(pc.info(), unhex(t, v.Info)) || !bytes.Equal(pc.statement(viewer.PublicKey().Bytes(), box), unhex(t, v.Statement)) {
		t.Fatal("proof page key context encoding differs")
	}
	got, err := OpenProofPageKey(viewer, unhex(t, v.DaemonIdentityPublicKey), pc, SealedProofPageKey{box, unhex(t, v.Signature)})
	if err != nil || !bytes.Equal(got, unhex(t, v.PageKey)) {
		t.Fatalf("proof page key vector: %x %v", got, err)
	}
	if v.Fragment != "#k="+base64.RawURLEncoding.EncodeToString(got) {
		t.Fatalf("fragment %q does not encode the page key", v.Fragment)
	}
}

func generateProofPageKeyVectors(t *testing.T) proofPageKeyVectors {
	t.Helper()
	viewer, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x24}, 32))
	if err != nil {
		t.Fatal(err)
	}
	identity := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x42}, 32))
	h := hex.EncodeToString
	nonce := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	vc := proofPageKeyVectorContext{"daemon-vector", "viewer-vector", "session-vector", 4242, "0123456789abcdef0123456789abcdef01234567", h(nonce)}
	pc := vc.context(t)
	pageKey := bytes.Repeat([]byte{0xfb, 0xff, 0xbf}, 11)[:32]
	sealed, err := SealProofPageKey(viewer.PublicKey().Bytes(), pageKey, pc, identity)
	if err != nil {
		t.Fatal(err)
	}
	return proofPageKeyVectors{
		Version:                 1,
		Encoding:                "All byte fields are lowercase hex. Each context field is a uint32 big-endian length then its bytes, in order daemonId, viewerDeviceId, sessionId, prNumber (decimal), headSha, requestNonce. HPKE box = enc (32 bytes) || ciphertext.",
		Context:                 vc,
		ViewerPrivateKey:        h(viewer.Bytes()),
		ViewerPublicKey:         h(viewer.PublicKey().Bytes()),
		DaemonIdentityPublicKey: h(identity.Public().(ed25519.PublicKey)),
		PageKey:                 h(pageKey),
		Fragment:                "#k=" + base64.RawURLEncoding.EncodeToString(pageKey),
		Info:                    h(pc.info()),
		Statement:               h(pc.statement(viewer.PublicKey().Bytes(), sealed.Box)),
		Box:                     h(sealed.Box),
		Signature:               h(sealed.Signature),
	}
}
