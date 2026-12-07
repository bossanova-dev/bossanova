package server

import (
	"bytes"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

type heldSealedBodyKeys struct {
	keys  map[contentkey.KeyRef][]byte
	calls int
}

func (h *heldSealedBodyKeys) Key(ref contentkey.KeyRef) ([]byte, bool) {
	h.calls++
	key, ok := h.keys[ref]
	return bytes.Clone(key), ok
}

func sealedBodyFixture(t *testing.T) (*heldSealedBodyKeys, *pb.SealedBody, []byte, []byte) {
	t.Helper()
	key, err := contentkey.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 2}
	aad, plaintext := []byte("identity header"), []byte("sealed plan")
	sealed, err := contentkey.Seal(key, ref, aad, plaintext)
	if err != nil {
		t.Fatal(err)
	}
	body := &pb.SealedBody{
		KeyRef:     &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: ref.ScopeID, KeyVersion: ref.Version},
		Salt:       sealed.Salt,
		Ciphertext: sealed.Ciphertext,
	}
	return &heldSealedBodyKeys{keys: map[contentkey.KeyRef][]byte{ref: key}}, body, aad, plaintext
}

func TestOpenSealedBody(t *testing.T) {
	keys, body, aad, plaintext := sealedBodyFixture(t)
	unknownVersion := &pb.SealedBody{KeyRef: &pb.ContentKeyRef{ScopeKind: body.KeyRef.ScopeKind, ScopeId: body.KeyRef.ScopeId, KeyVersion: 3}, Salt: body.Salt, Ciphertext: body.Ciphertext}
	badScope := &pb.SealedBody{KeyRef: &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope(258), ScopeId: body.KeyRef.ScopeId, KeyVersion: body.KeyRef.KeyVersion}, Salt: body.Salt, Ciphertext: body.Ciphertext}
	noScopeID := &pb.SealedBody{KeyRef: &pb.ContentKeyRef{ScopeKind: body.KeyRef.ScopeKind, KeyVersion: body.KeyRef.KeyVersion}, Salt: body.Salt, Ciphertext: body.Ciphertext}
	for _, tc := range []struct {
		name string
		keys SealedBodyKeys
		body *pb.SealedBody
		aad  []byte
		code connect.Code
	}{
		{"opens with the held key", keys, body, aad, 0},
		{"missing key", keys, unknownVersion, aad, connect.CodeNotFound},
		{"bad aad", keys, body, []byte("another header"), connect.CodeInvalidArgument},
		{"no body", keys, nil, aad, connect.CodeInvalidArgument},
		{"scope outside the enum", keys, badScope, aad, connect.CodeInvalidArgument},
		{"empty scope id", keys, noScopeID, aad, connect.CodeInvalidArgument},
		{"keys not configured", nil, body, aad, connect.CodeUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := New(Config{SealedBodyKeys: tc.keys})
			resp, err := srv.OpenSealedBody(t.Context(), connect.NewRequest(&pb.OpenSealedBodyRequest{Body: tc.body, HeaderAad: tc.aad}))
			if tc.code != 0 {
				if connect.CodeOf(err) != tc.code {
					t.Fatalf("error = %v, want %v", err, tc.code)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(resp.Msg.Plaintext, plaintext) {
				t.Fatalf("plaintext = %q", resp.Msg.Plaintext)
			}
		})
	}
}

func TestOpenSealedBodyIsOperatorOnly(t *testing.T) {
	for _, kind := range []domain.CallerKind{domain.CallerOperator, domain.CallerAgentChat, domain.CallerDaemonChild, domain.CallerUnattested} {
		t.Run(string(kind), func(t *testing.T) {
			keys, body, aad, plaintext := sealedBodyFixture(t)
			h := newOperatorMergeHarness(t, headPin)
			h.srv.sealedBodyKeys = keys
			c := serveGated(t, h, domain.CallerPrincipal{Kind: kind, AgentSessionID: "agent", Role: domain.AgentChatRoleCoordinator}, nil)
			resp, err := c.OpenSealedBody(t.Context(), connect.NewRequest(&pb.OpenSealedBodyRequest{Body: body, HeaderAad: aad}))
			if kind != domain.CallerOperator {
				if connect.CodeOf(err) != connect.CodePermissionDenied || keys.calls != 0 {
					t.Fatalf("refused caller reached the content keys: %v calls %d", err, keys.calls)
				}
				return
			}
			if err != nil || !bytes.Equal(resp.Msg.Plaintext, plaintext) {
				t.Fatalf("operator open: %v", err)
			}
		})
	}
}
