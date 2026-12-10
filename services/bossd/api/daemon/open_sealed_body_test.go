package server

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossalib/notetag"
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

func TestSealBodyDeterministicWithIdempotencyKey(t *testing.T) {
	keys, _, aad, plaintext := sealedBodyFixture(t)
	srv := New(Config{SealedBodyKeys: keys})

	first, err := srv.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
		OrganizationId: "org-1",
		HeaderAad:      aad,
		Plaintext:      plaintext,
		IdempotencyKey: "idem-1",
	}))
	if err != nil {
		t.Fatalf("first SealBody: %v", err)
	}
	second, err := srv.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
		OrganizationId: "org-1",
		HeaderAad:      aad,
		Plaintext:      plaintext,
		IdempotencyKey: " idem-1 ",
	}))
	if err != nil {
		t.Fatalf("second SealBody: %v", err)
	}
	if !bytes.Equal(first.Msg.GetBody().GetSalt(), second.Msg.GetBody().GetSalt()) ||
		!bytes.Equal(first.Msg.GetBody().GetCiphertext(), second.Msg.GetBody().GetCiphertext()) {
		t.Fatal("identical idempotent SealBody requests produced different sealed bytes")
	}

	diffPlaintext, err := srv.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
		OrganizationId: "org-1",
		HeaderAad:      aad,
		Plaintext:      []byte("different plaintext"),
		IdempotencyKey: "idem-1",
	}))
	if err != nil {
		t.Fatalf("diffPlaintext SealBody: %v", err)
	}
	if bytes.Equal(first.Msg.GetBody().GetSalt(), diffPlaintext.Msg.GetBody().GetSalt()) {
		t.Fatal("different plaintext with same idempotency key must not reuse salt")
	}

	diffKey, err := srv.SealBody(t.Context(), connect.NewRequest(&pb.SealBodyRequest{
		OrganizationId: "org-1",
		HeaderAad:      aad,
		Plaintext:      plaintext,
		IdempotencyKey: "idem-2",
	}))
	if err != nil {
		t.Fatalf("diffKey SealBody: %v", err)
	}
	if bytes.Equal(first.Msg.GetBody().GetSalt(), diffKey.Msg.GetBody().GetSalt()) {
		t.Fatal("different idempotency key must not reuse salt")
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

func TestHashOrganizationNoteTags(t *testing.T) {
	v1Key, err := contentkey.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	v2Key, err := contentkey.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	v1Ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 1}
	v2Ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 2}
	v2OnlyRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-no-v1", Version: 2}
	keys := &heldSealedBodyKeys{
		keys: map[contentkey.KeyRef][]byte{
			v1Ref:     v1Key,
			v2Ref:     v2Key,
			v2OnlyRef: v2Key,
		},
		sealingOrg: map[string]contentkey.KeyRef{
			"org-1":     v1Ref,
			"org-no-v1": v2OnlyRef,
		},
		legacyOrgs: map[string]bool{"org-legacy": true},
	}
	srv := New(Config{SealedBodyKeys: keys})

	wantWrite, err := notetag.HashAll(v1Key, []string{"Gotcha", "  db "})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.HashOrganizationNoteTags(t.Context(), connect.NewRequest(&pb.HashOrganizationNoteTagsRequest{
		OrganizationId: "org-1",
		Tags:           []string{"Gotcha", "  db ", "gotcha"},
	}))
	if err != nil || resp.Msg.GetIsLegacy() || !slices.Equal(resp.Msg.GetTagHashes(), wantWrite) {
		t.Fatalf("HashOrganizationNoteTags v1 = (%v, %v), want %v", resp, err, wantWrite)
	}

	keys.sealingOrg["org-1"] = v2Ref
	rotatedResp, err := srv.HashOrganizationNoteTags(t.Context(), connect.NewRequest(&pb.HashOrganizationNoteTagsRequest{
		OrganizationId: "org-1",
		Tags:           []string{"Gotcha", "db"},
	}))
	if err != nil || !slices.Equal(rotatedResp.Msg.GetTagHashes(), wantWrite) {
		t.Fatalf("HashOrganizationNoteTags after v2 rotation = (%v, %v), want v1 hashes %v", rotatedResp, err, wantWrite)
	}
	v2Hashes, err := notetag.HashAll(v2Key, []string{"Gotcha", "db"})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Equal(rotatedResp.Msg.GetTagHashes(), v2Hashes) {
		t.Fatal("HashOrganizationNoteTags hashed with v2 key instead of v1 key")
	}

	wantFilter, err := notetag.HashFilter(v1Key, []string{" ", "db", ""})
	if err != nil {
		t.Fatal(err)
	}
	filterResp, err := srv.HashOrganizationNoteTags(t.Context(), connect.NewRequest(&pb.HashOrganizationNoteTagsRequest{
		OrganizationId: "org-1",
		Tags:           []string{" ", "db", ""},
		IsFilter:       true,
	}))
	if err != nil || !slices.Equal(filterResp.Msg.GetTagHashes(), wantFilter) {
		t.Fatalf("HashOrganizationNoteTags filter = (%v, %v), want %v", filterResp, err, wantFilter)
	}
	if _, err := srv.HashOrganizationNoteTags(t.Context(), connect.NewRequest(&pb.HashOrganizationNoteTagsRequest{
		OrganizationId: "org-1",
		Tags:           []string{" ", "db"},
		IsFilter:       false,
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("HashOrganizationNoteTags blank write tag err = %v, want InvalidArgument", err)
	}
	if _, err := srv.HashOrganizationNoteTags(t.Context(), connect.NewRequest(&pb.HashOrganizationNoteTagsRequest{
		OrganizationId: "org-1",
		Tags:           []string{strings.Repeat("a", models.NoteMaxTagLength+1)},
		IsFilter:       true,
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("HashOrganizationNoteTags oversized tag err = %v, want InvalidArgument", err)
	}

	if _, err := srv.HashOrganizationNoteTags(t.Context(), connect.NewRequest(&pb.HashOrganizationNoteTagsRequest{
		OrganizationId: "org-no-v1",
		Tags:           []string{"db"},
	})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("HashOrganizationNoteTags missing v1 err = %v, want FailedPrecondition", err)
	}

	legacyResp, err := srv.HashOrganizationNoteTags(t.Context(), connect.NewRequest(&pb.HashOrganizationNoteTagsRequest{
		OrganizationId: "org-legacy",
		Tags:           []string{"db"},
	}))
	if err != nil || !legacyResp.Msg.GetIsLegacy() || len(legacyResp.Msg.GetTagHashes()) != 0 {
		t.Fatalf("HashOrganizationNoteTags legacy = (%v, %v)", legacyResp, err)
	}

	if _, err := srv.HashOrganizationNoteTags(t.Context(), connect.NewRequest(&pb.HashOrganizationNoteTagsRequest{
		OrganizationId: "org-pending",
		Tags:           []string{"db"},
	})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("HashOrganizationNoteTags pending err = %v, want FailedPrecondition", err)
	}

	if _, err := srv.HashOrganizationNoteTags(t.Context(), connect.NewRequest(&pb.HashOrganizationNoteTagsRequest{
		OrganizationId: "",
		Tags:           []string{"db"},
	})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("HashOrganizationNoteTags empty org err = %v, want InvalidArgument", err)
	}

	unconfigured := New(Config{})
	if _, err := unconfigured.HashOrganizationNoteTags(t.Context(), connect.NewRequest(&pb.HashOrganizationNoteTagsRequest{
		OrganizationId: "org-1",
		Tags:           []string{"db"},
	})); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("HashOrganizationNoteTags unconfigured err = %v, want Unavailable", err)
	}
}

func TestHashOrganizationNoteTagsIsOperatorOnly(t *testing.T) {
	v1Key, err := contentkey.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	v1Ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 1}
	for _, kind := range []domain.CallerKind{domain.CallerOperator, domain.CallerAgentChat, domain.CallerDaemonChild, domain.CallerUnattested} {
		t.Run(string(kind), func(t *testing.T) {
			keys := &heldSealedBodyKeys{
				keys:       map[contentkey.KeyRef][]byte{v1Ref: v1Key},
				sealingOrg: map[string]contentkey.KeyRef{"org-1": v1Ref},
			}
			h := newOperatorMergeHarness(t, headPin)
			h.srv.sealedBodyKeys = keys
			c := serveGated(t, h, domain.CallerPrincipal{Kind: kind, AgentSessionID: "agent", Role: domain.AgentChatRoleCoordinator}, nil)
			resp, err := c.HashOrganizationNoteTags(t.Context(), connect.NewRequest(&pb.HashOrganizationNoteTagsRequest{
				OrganizationId: "org-1",
				Tags:           []string{"db"},
			}))
			if kind != domain.CallerOperator {
				if connect.CodeOf(err) != connect.CodePermissionDenied || keys.calls != 0 {
					t.Fatalf("refused caller reached the content keys: %v calls %d", err, keys.calls)
				}
				return
			}
			if err != nil || len(resp.Msg.GetTagHashes()) != 1 {
				t.Fatalf("operator hash: (%v, %v)", resp, err)
			}
		})
	}
}
