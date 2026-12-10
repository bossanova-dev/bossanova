package notesync

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossalib/notetag"
	"github.com/recurser/bossd/internal/contentkeys"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/domain"
	"google.golang.org/protobuf/proto"
)

type testContentKeys struct {
	mu          sync.Mutex
	scopes      map[string]contentkeys.SessionScope
	defaultOrg  string
	keys        map[contentkey.KeyRef][]byte
	sealingRefs map[string]contentkey.KeyRef
	legacyOrgs  map[string]bool
	unreadyOrgs map[string]bool
	noScope     bool
}

func newTestContentKeys(t *testing.T) *testContentKeys {
	t.Helper()
	v1Key, err := contentkey.NewKey()
	if err != nil {
		t.Fatalf("new test key: %v", err)
	}
	v1Ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 1}
	return &testContentKeys{
		scopes:     map[string]contentkeys.SessionScope{},
		defaultOrg: "org-1",
		keys: map[contentkey.KeyRef][]byte{
			v1Ref: v1Key,
		},
		sealingRefs: map[string]contentkey.KeyRef{
			"org-1": v1Ref,
		},
		legacyOrgs:  map[string]bool{},
		unreadyOrgs: map[string]bool{},
	}
}

func (k *testContentKeys) SessionScope(organizationID, origin string) (contentkeys.SessionScope, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.noScope {
		return contentkeys.SessionScope{}, false
	}
	if scope, ok := k.scopes[origin]; ok {
		return scope, true
	}
	orgID := organizationID
	if orgID == "" {
		orgID = k.defaultOrg
	}
	if orgID == "" {
		return contentkeys.SessionScope{}, false
	}
	ref := k.sealingRefs[orgID]
	scopeKind := ref.ScopeKind
	scopeID := ref.ScopeID
	if scopeID == "" {
		scopeKind = contentkey.ScopeOrganization
		scopeID = orgID
	}
	return contentkeys.SessionScope{
		OrganizationID: orgID,
		Scope:          contentkeys.Scope{Kind: scopeKind, ID: scopeID},
	}, true
}

func (k *testContentKeys) OrganizationSealingKey(organizationID string) ([]byte, contentkey.KeyRef, bool, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.legacyOrgs[organizationID] {
		return nil, contentkey.KeyRef{}, true, false
	}
	if k.unreadyOrgs[organizationID] {
		return nil, contentkey.KeyRef{}, false, false
	}
	ref, ok := k.sealingRefs[organizationID]
	if !ok {
		return nil, contentkey.KeyRef{}, false, false
	}
	key, ok := k.keys[ref]
	if !ok {
		return nil, contentkey.KeyRef{}, false, false
	}
	return bytes.Clone(key), ref, false, true
}

func (k *testContentKeys) Key(ref contentkey.KeyRef) ([]byte, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	key, ok := k.keys[ref]
	if !ok {
		return nil, false
	}
	return bytes.Clone(key), true
}

func (k *testContentKeys) Open(body *pb.SealedBody, aad []byte) ([]byte, error) {
	ref := body.GetKeyRef()
	keyRef := contentkey.KeyRef{
		ScopeKind: contentkey.ScopeKind(ref.GetScopeKind()),
		ScopeID:   ref.GetScopeId(),
		Version:   ref.GetKeyVersion(),
	}
	key, ok := k.Key(keyRef)
	if !ok {
		return nil, errors.New("content key not found")
	}
	return contentkey.Open(key, contentkey.Sealed{
		Ref:        keyRef,
		Salt:       body.GetSalt(),
		Ciphertext: body.GetCiphertext(),
	}, aad)
}

func openSyncedNote(t *testing.T, keys *testContentKeys, orgID string, sealed *pb.SealedBody) *pb.OrganizationNote {
	t.Helper()
	if sealed == nil {
		t.Fatal("sealed_body is nil")
	}
	opened, err := envelope.Open(&pb.OrganizationNote{
		OrganizationId: orgID,
		SealedBody:     sealed,
	}, []string{"organization_id"}, keys)
	if err != nil {
		t.Fatalf("envelope.Open: %v", err)
	}
	return opened
}

func marshalSealedBody(t *testing.T, body *pb.SealedBody) []byte {
	t.Helper()
	raw, err := (proto.MarshalOptions{Deterministic: true}).Marshal(body)
	if err != nil {
		t.Fatalf("marshal sealed body: %v", err)
	}
	return raw
}

func TestSyncSealsNotes(t *testing.T) {
	t.Run("seals body and tags, caches unchanged content, re-seals on change and rotation", func(t *testing.T) {
		e := newEnv(t)
		ctx := context.Background()
		v1Ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 1}
		v1Key, _ := e.keys.Key(v1Ref)

		note := e.mustNote(e.repoID, "secret note body", "Gotcha", "db")
		res := e.worker().Drain(ctx)
		if res.Sent != 1 || res.States[domain.NoteSyncSynced] != 1 {
			t.Fatalf("initial drain = %+v, want 1 sent and synced", res)
		}

		req1, _ := e.client.call(0)
		it1 := req1.GetItems()[0]
		if it1.GetBody() != "" || len(it1.GetTags()) != 0 {
			t.Fatalf("initial item leaked plaintext: body=%q tags=%v", it1.GetBody(), it1.GetTags())
		}
		if it1.GetSealedBody() == nil || it1.GetSealedBody().GetSealedType() != "bossanova.v1.OrganizationNote" {
			t.Fatalf("sealed_body = %+v, want OrganizationNote sealed_body", it1.GetSealedBody())
		}
		opened1 := openSyncedNote(t, e.keys, "org-1", it1.GetSealedBody())
		if opened1.GetBody() != "secret note body" || !slices.Equal(opened1.GetTags(), []string{"db", "gotcha"}) {
			t.Fatalf("opened note = (body=%q, tags=%v), want (secret note body, [db gotcha])", opened1.GetBody(), opened1.GetTags())
		}
		wantHashes1, err := notetag.HashAll(v1Key, []string{"Gotcha", "db"})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(it1.GetTagHashes(), wantHashes1) {
			t.Fatalf("tag_hashes = %v, want %v", it1.GetTagHashes(), wantHashes1)
		}
		raw1 := marshalSealedBody(t, it1.GetSealedBody())

		sameBody := "secret note body"
		if _, err := e.notes.Update(ctx, db.UpdateNoteParams{ID: note.ID, Body: &sameBody}); err != nil {
			t.Fatalf("no-change update: %v", err)
		}
		res = e.worker().Drain(ctx)
		if res.Sent != 1 || res.States[domain.NoteSyncSynced] != 1 {
			t.Fatalf("unchanged drain = %+v, want 1 sent and synced", res)
		}
		req2, _ := e.client.call(1)
		it2 := req2.GetItems()[0]
		raw2 := marshalSealedBody(t, it2.GetSealedBody())
		if it2.GetSourceVersion() != 2 || !bytes.Equal(raw1, raw2) || !slices.Equal(it2.GetTagHashes(), it1.GetTagHashes()) {
			t.Fatalf("unchanged v2 did not reuse cached sealed payload: v=%d sameBytes=%v sameHashes=%v",
				it2.GetSourceVersion(), bytes.Equal(raw1, raw2), slices.Equal(it2.GetTagHashes(), it1.GetTagHashes()))
		}

		editedBody := "updated secret body"
		if _, err := e.notes.Update(ctx, db.UpdateNoteParams{ID: note.ID, Body: &editedBody}); err != nil {
			t.Fatalf("body edit: %v", err)
		}
		e.worker().Drain(ctx)
		req3, _ := e.client.call(2)
		it3 := req3.GetItems()[0]
		raw3 := marshalSealedBody(t, it3.GetSealedBody())
		if bytes.Equal(raw2, raw3) {
			t.Fatal("changed body reused previous ciphertext")
		}
		if got := openSyncedNote(t, e.keys, "org-1", it3.GetSealedBody()).GetBody(); got != editedBody {
			t.Fatalf("opened v3 body = %q, want %q", got, editedBody)
		}

		if _, err := e.notes.Update(ctx, db.UpdateNoteParams{ID: note.ID, Tags: []string{"perf"}}); err != nil {
			t.Fatalf("tag edit: %v", err)
		}
		e.worker().Drain(ctx)
		req4, _ := e.client.call(3)
		it4 := req4.GetItems()[0]
		raw4 := marshalSealedBody(t, it4.GetSealedBody())
		if bytes.Equal(raw3, raw4) {
			t.Fatal("changed tags reused previous ciphertext")
		}
		wantHashes4, err := notetag.HashAll(v1Key, []string{"perf"})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(it4.GetTagHashes(), wantHashes4) {
			t.Fatalf("v4 tag_hashes = %v, want %v", it4.GetTagHashes(), wantHashes4)
		}
		if got := openSyncedNote(t, e.keys, "org-1", it4.GetSealedBody()).GetTags(); !slices.Equal(got, []string{"perf"}) {
			t.Fatalf("opened v4 tags = %v, want [perf]", got)
		}

		v2Key, err := contentkey.NewKey()
		if err != nil {
			t.Fatal(err)
		}
		v2Ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 2}
		e.keys.mu.Lock()
		e.keys.keys[v2Ref] = v2Key
		e.keys.sealingRefs["org-1"] = v2Ref
		e.keys.mu.Unlock()

		if _, err := e.notes.Update(ctx, db.UpdateNoteParams{ID: note.ID, Body: &editedBody}); err != nil {
			t.Fatalf("post-rotation update: %v", err)
		}
		e.worker().Drain(ctx)
		req5, _ := e.client.call(4)
		it5 := req5.GetItems()[0]
		if gotVer := it5.GetSealedBody().GetKeyRef().GetKeyVersion(); gotVer != 2 {
			t.Fatalf("post-rotation key_version = %d, want 2", gotVer)
		}
		if bytes.Equal(raw4, marshalSealedBody(t, it5.GetSealedBody())) {
			t.Fatal("post-rotation sync reused v1 ciphertext")
		}
		if !slices.Equal(it5.GetTagHashes(), wantHashes4) {
			t.Fatalf("post-rotation tag_hashes = %v, want v1 hashes %v", it5.GetTagHashes(), wantHashes4)
		}
		opened5 := openSyncedNote(t, e.keys, "org-1", it5.GetSealedBody())
		if opened5.GetBody() != editedBody || !slices.Equal(opened5.GetTags(), []string{"perf"}) {
			t.Fatalf("opened v5 = (%q, %v), want (%q, [perf])", opened5.GetBody(), opened5.GetTags(), editedBody)
		}
	})

	t.Run("unready keys back off without sending plaintext", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			setup func(e *env)
		}{
			{
				name:  "nil ContentKeys",
				setup: func(e *env) { e.cfg.ContentKeys = nil },
			},
			{
				name:  "missing repo scope",
				setup: func(e *env) { e.keys.noScope = true },
			},
			{
				name:  "org key unavailable",
				setup: func(e *env) { e.keys.unreadyOrgs["org-1"] = true },
			},
			{
				name:  "legacy org without content key",
				setup: func(e *env) { e.keys.legacyOrgs["org-1"] = true },
			},
			{
				name: "missing v1 key for tag hashing",
				setup: func(e *env) {
					v2Key, err := contentkey.NewKey()
					if err != nil {
						t.Fatal(err)
					}
					v2Ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 2}
					e.keys.keys = map[contentkey.KeyRef][]byte{v2Ref: v2Key}
					e.keys.sealingRefs["org-1"] = v2Ref
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				e := newEnv(t)
				tc.setup(e)
				n := e.mustNote(e.repoID, "never send plaintext", "secret")

				res := e.worker().Drain(context.Background())

				if e.client.callCount() != 0 || res.Sent != 0 {
					t.Fatalf("sent %d items over %d calls when keys were unready", res.Sent, e.client.callCount())
				}
				st := e.state(n.ID)
				if st.State != domain.NoteSyncFailed || st.NextAttemptAt == nil || !st.NextAttemptAt.After(e.clock.Now()) {
					t.Fatalf("sync state = %+v, want retryable failed with backoff", st)
				}
			})
		}

		e := newEnv(t)
		e.keys.unreadyOrgs["org-1"] = true
		n := e.mustNote(e.repoID, "delayed secret")
		e.worker().Drain(context.Background())
		if e.client.callCount() != 0 {
			t.Fatal("sent before key became ready")
		}
		e.keys.unreadyOrgs["org-1"] = false
		e.clock.advance(time.Minute)
		res := e.worker().Drain(context.Background())
		if res.Sent != 1 || res.States[domain.NoteSyncSynced] != 1 {
			t.Fatalf("retry after key ready = %+v, want synced", res)
		}
		if st := e.state(n.ID); st.State != domain.NoteSyncSynced || st.SyncedVersion != 1 {
			t.Fatalf("note state after key ready = %+v, want synced v1", st)
		}
		req, _ := e.client.call(0)
		if got := openSyncedNote(t, e.keys, "org-1", req.GetItems()[0].GetSealedBody()).GetBody(); got != "delayed secret" {
			t.Fatalf("opened body = %q, want delayed secret", got)
		}
	})

	t.Run("personal organization seals under user key", func(t *testing.T) {
		e := newEnv(t)
		userKey, err := contentkey.NewKey()
		if err != nil {
			t.Fatal(err)
		}
		userRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeUser, ScopeID: "user-1", Version: 1}
		e.keys.scopes["https://github.com/acme/widgets"] = contentkeys.SessionScope{
			OrganizationID: "org-personal",
			OwnerUserID:    "user-1",
			Scope:          contentkeys.Scope{Kind: contentkey.ScopeUser, ID: "user-1"},
		}
		e.keys.keys[userRef] = userKey
		e.keys.sealingRefs["org-personal"] = userRef

		e.mustNote(e.repoID, "personal secret", "todo")
		res := e.worker().Drain(context.Background())
		if res.Sent != 1 || res.States[domain.NoteSyncSynced] != 1 {
			t.Fatalf("personal org drain = %+v, want 1 synced", res)
		}
		req, _ := e.client.call(0)
		it := req.GetItems()[0]
		gotRef := it.GetSealedBody().GetKeyRef()
		if gotRef.GetScopeKind() != pb.ContentKeyScope_CONTENT_KEY_SCOPE_USER || gotRef.GetScopeId() != "user-1" {
			t.Fatalf("personal org key_ref = %v, want user-1", gotRef)
		}
		opened := openSyncedNote(t, e.keys, "org-personal", it.GetSealedBody())
		if opened.GetBody() != "personal secret" || !slices.Equal(opened.GetTags(), []string{"todo"}) {
			t.Fatalf("opened personal note = (%q, %v), want (personal secret, [todo])", opened.GetBody(), opened.GetTags())
		}
	})

	t.Run("tagless note syncs under rotated key without v1 key", func(t *testing.T) {
		e := newEnv(t)
		v2Key, err := contentkey.NewKey()
		if err != nil {
			t.Fatal(err)
		}
		v2Ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 2}
		e.keys.keys = map[contentkey.KeyRef][]byte{v2Ref: v2Key}
		e.keys.sealingRefs["org-1"] = v2Ref

		n := e.mustNote(e.repoID, "tagless secret under v2")
		res := e.worker().Drain(context.Background())
		if res.Sent != 1 || res.States[domain.NoteSyncSynced] != 1 {
			t.Fatalf("tagless v2-only drain = %+v, want 1 sent and synced", res)
		}
		if st := e.state(n.ID); st.State != domain.NoteSyncSynced || st.SyncedVersion != 1 {
			t.Fatalf("note state = %+v, want synced v1", st)
		}
		req, _ := e.client.call(0)
		it := req.GetItems()[0]
		if gotVer := it.GetSealedBody().GetKeyRef().GetKeyVersion(); gotVer != 2 {
			t.Fatalf("key_version = %d, want 2", gotVer)
		}
		if len(it.GetTagHashes()) != 0 {
			t.Fatalf("tag_hashes = %v, want empty", it.GetTagHashes())
		}
		opened := openSyncedNote(t, e.keys, "org-1", it.GetSealedBody())
		if opened.GetBody() != "tagless secret under v2" || len(opened.GetTags()) != 0 {
			t.Fatalf("opened note = (%q, %v), want (tagless secret under v2, [])", opened.GetBody(), opened.GetTags())
		}
	})
}
