package server

import (
	"bytes"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/domain"
)

type heldSealedBodyKeys struct {
	keys        map[contentkey.KeyRef][]byte
	sealingOrg  map[string]contentkey.KeyRef
	legacyOrgs  map[string]bool
	userRef     contentkey.KeyRef
	legacyUser  bool
	pendingUser bool
	calls       int
}

func (h *heldSealedBodyKeys) Key(ref contentkey.KeyRef) ([]byte, bool) {
	h.calls++
	key, ok := h.keys[ref]
	return bytes.Clone(key), ok
}

func (h *heldSealedBodyKeys) UserSealingKey() ([]byte, contentkey.KeyRef, bool, bool) {
	h.calls++
	if h.legacyUser {
		return nil, contentkey.KeyRef{}, true, false
	}
	if h.pendingUser || !h.userRef.Valid() {
		return nil, contentkey.KeyRef{}, false, false
	}
	key, ok := h.keys[h.userRef]
	if !ok {
		return nil, contentkey.KeyRef{}, false, false
	}
	return bytes.Clone(key), h.userRef, false, true
}

func (h *heldSealedBodyKeys) OrganizationSealingKey(organizationID string) ([]byte, contentkey.KeyRef, bool, bool) {
	h.calls++
	if h.legacyOrgs[organizationID] {
		return nil, contentkey.KeyRef{}, true, false
	}
	ref, ok := h.sealingOrg[organizationID]
	if !ok {
		return nil, contentkey.KeyRef{}, false, false
	}
	key, ok := h.keys[ref]
	if !ok {
		return nil, contentkey.KeyRef{}, false, false
	}
	return bytes.Clone(key), ref, false, true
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
	return &heldSealedBodyKeys{
		keys:       map[contentkey.KeyRef][]byte{ref: key},
		sealingOrg: map[string]contentkey.KeyRef{"org-1": ref},
		legacyOrgs: map[string]bool{"org-legacy": true},
	}, body, aad, plaintext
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

func TestSealBody(t *testing.T) {
	keys, _, aad, plaintext := sealedBodyFixture(t)
	srv := New(Config{SealedBodyKeys: keys})

	resp, err := srv.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
		OrganizationId: "org-1",
		HeaderAad:      aad,
		Plaintext:      plaintext,
	}))
	if err != nil || resp.Msg.GetIsLegacy() || resp.Msg.GetBody() == nil {
		t.Fatalf("SealBody active org = (%v, %v)", resp, err)
	}
	opened, err := srv.OpenSealedBody(t.Context(), connect.NewRequest(&pb.OpenSealedBodyRequest{
		Body:      resp.Msg.GetBody(),
		HeaderAad: aad,
	}))
	if err != nil || !bytes.Equal(opened.Msg.GetPlaintext(), plaintext) {
		t.Fatalf("round-trip OpenSealedBody = (%q, %v), want %q", opened.Msg.GetPlaintext(), err, plaintext)
	}

	legacyResp, err := srv.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
		OrganizationId: "org-legacy",
		HeaderAad:      aad,
		Plaintext:      plaintext,
	}))
	if err != nil || !legacyResp.Msg.GetIsLegacy() || legacyResp.Msg.GetBody() != nil {
		t.Fatalf("SealBody legacy org = (%v, %v)", legacyResp, err)
	}

	if _, err := srv.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
		OrganizationId: "org-pending",
		HeaderAad:      aad,
		Plaintext:      plaintext,
	})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("SealBody pending org err = %v, want FailedPrecondition", err)
	}

	if _, err := srv.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
		OrganizationId: "",
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("SealBody empty org err = %v, want InvalidArgument", err)
	}

	unconfigured := New(Config{})
	if _, err := unconfigured.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
		OrganizationId: "org-1",
	})); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("SealBody unconfigured err = %v, want Unavailable", err)
	}
}

func TestSealBodyIsOperatorOnly(t *testing.T) {
	for _, kind := range []domain.CallerKind{domain.CallerOperator, domain.CallerAgentChat, domain.CallerDaemonChild, domain.CallerUnattested} {
		t.Run(string(kind), func(t *testing.T) {
			keys, _, aad, plaintext := sealedBodyFixture(t)
			h := newOperatorMergeHarness(t, headPin)
			h.srv.sealedBodyKeys = keys
			c := serveGated(t, h, domain.CallerPrincipal{Kind: kind, AgentSessionID: "agent", Role: domain.AgentChatRoleCoordinator}, nil)
			resp, err := c.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
				OrganizationId: "org-1",
				HeaderAad:      aad,
				Plaintext:      plaintext,
			}))
			if kind != domain.CallerOperator {
				if connect.CodeOf(err) != connect.CodePermissionDenied || keys.calls != 0 {
					t.Fatalf("refused caller reached the content keys: %v calls %d", err, keys.calls)
				}
				return
			}
			if err != nil || resp.Msg.GetBody() == nil {
				t.Fatalf("operator seal: %v", err)
			}
		})
	}
}

func TestSealBodyUserScope(t *testing.T) {
	userKey, err := contentkey.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	userRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user-1", Version: 2}
	keys := &heldSealedBodyKeys{
		keys:    map[contentkey.KeyRef][]byte{userRef: userKey},
		userRef: userRef,
	}
	srv := New(Config{SealedBodyKeys: keys})

	userAAD, err := envelope.HeaderAAD(&pb.CreateSavedViewRequest{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	plaintext := []byte("sealed saved view body")

	resp, err := srv.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
		HeaderAad: userAAD,
		Plaintext: plaintext,
	}))
	if err != nil || resp.Msg.GetIsLegacy() || resp.Msg.GetBody() == nil {
		t.Fatalf("SealBody user scope = (%v, %v)", resp, err)
	}
	if gotRef := resp.Msg.GetBody().GetKeyRef(); gotRef.GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER || gotRef.GetScopeId() != "user-1" || gotRef.GetKeyVersion() != 2 {
		t.Fatalf("key_ref = %v, want user-1 v2", gotRef)
	}
	opened, err := srv.OpenSealedBody(t.Context(), connect.NewRequest(&pb.OpenSealedBodyRequest{
		Body:      resp.Msg.GetBody(),
		HeaderAad: userAAD,
	}))
	if err != nil || !bytes.Equal(opened.Msg.GetPlaintext(), plaintext) {
		t.Fatalf("round-trip OpenSealedBody = (%q, %v), want %q", opened.Msg.GetPlaintext(), err, plaintext)
	}

	orgAAD, err := envelope.HeaderAAD(&pb.ProxyCreateSessionRequest{RepoId: "r-1"}, []string{"repo_id"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
		HeaderAad: orgAAD,
		Plaintext: plaintext,
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("SealBody org-scoped AAD with empty org err = %v, want InvalidArgument", err)
	}

	keys.legacyUser = true
	legacyResp, err := srv.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
		HeaderAad: userAAD,
		Plaintext: plaintext,
	}))
	if err != nil || !legacyResp.Msg.GetIsLegacy() || legacyResp.Msg.GetBody() != nil {
		t.Fatalf("SealBody legacy user = (%v, %v)", legacyResp, err)
	}

	keys.legacyUser = false
	keys.pendingUser = true
	if _, err := srv.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
		HeaderAad: userAAD,
		Plaintext: plaintext,
	})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("SealBody pending user err = %v, want FailedPrecondition", err)
	}
}
