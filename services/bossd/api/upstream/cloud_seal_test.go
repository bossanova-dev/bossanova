package upstream

import (
	"bytes"
	"context"
	"testing"

	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossd/internal/contentkeys"
	"google.golang.org/protobuf/proto"
)

type egressKeys struct {
	key          []byte
	userID       string
	held, closed bool
}

func (k egressKeys) SessionScope(org, origin string) (contentkeys.SessionScope, bool) {
	if org == "" && origin != "https://github.com/acme/repo" {
		return contentkeys.SessionScope{}, false
	}
	if org == "" {
		org = "org"
	}
	return contentkeys.SessionScope{OrganizationID: org, OwnerUserID: "owner", Scope: contentkeys.Scope{Kind: contentkey.ScopeOrganization, ID: org}}, true
}
func (k egressKeys) UserScope() (contentkeys.Scope, bool) {
	if k.userID == "" {
		return contentkeys.Scope{}, false
	}
	return contentkeys.Scope{Kind: contentkey.ScopeUser, ID: k.userID}, true
}
func (k egressKeys) SealingKey(s contentkeys.Scope) ([]byte, contentkey.KeyRef, bool) {
	return k.key, contentkey.KeyRef{ScopeKind: s.Kind, ScopeID: s.ID, Version: 1}, !k.closed && len(k.key) > 0
}
func (k egressKeys) Key(ref contentkey.KeyRef) ([]byte, bool) {
	return k.key, len(k.key) > 0 && ref.Version == 1
}
func (k egressKeys) AllowsPlaintext(contentkeys.Scope) bool {
	return !k.held && !k.closed && len(k.key) == 0
}
func (k egressKeys) AllowsUnscopedPlaintext() bool { return false }
func (k egressKeys) Reopened() uint64              { return 0 }

type unownedRoster struct{}

func (unownedRoster) Snapshot(context.Context) (contentkeys.Snapshot, error) {
	return contentkeys.Snapshot{}, contentkeys.ErrUnowned
}

func sealedClient(keys egressKeys) *StreamClient {
	c := newTestClient(StreamStores{})
	c.contentKeys = keys
	c.cloudControl = fixedCloudControl("full")
	c.targetObjects = &targetFixture{objects: map[targetKey]CommandTargetObject{{"repo", "repo"}: {RepoID: "repo", OriginURL: "https://github.com/acme/repo"}, {"session", "session"}: {RepoID: "repo"}}}
	return c
}
func openEgress(t *testing.T, msg proto.Message, body *pb.SealedBody, fields []string, key []byte) {
	t.Helper()
	if body == nil {
		t.Fatal("body was not sealed")
	}
	aad, err := envelope.HeaderAAD(msg, fields)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := contentkey.Open(key, contentkey.Sealed{Ref: contentkey.KeyRef{ScopeKind: contentkey.ScopeKind(body.KeyRef.ScopeKind), ScopeID: body.KeyRef.ScopeId, Version: body.KeyRef.KeyVersion}, Salt: body.Salt, Ciphertext: body.Ciphertext}, aad)
	if err != nil {
		t.Fatal(err)
	}
	if err := envelope.Merge(msg, plain); err != nil {
		t.Fatal(err)
	}
}
func TestSealsSessionBodyWithOrgKey(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	c := sealedClient(egressKeys{key: key, held: true})
	original := &pb.Session{Id: "session", RepoId: "repo", Title: "marker-title", Plan: "marker-plan"}
	c.stores.Sessions = &fakeSessionReader{sessions: []*pb.Session{original}}
	snap, err := c.buildSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := snap.Sessions[0]
	if got.Title != "" || got.Plan != "" {
		t.Fatal("plaintext body on wire")
	}
	openEgress(t, got, got.SealedBody, sessionIdentityFields, key)
	if got.Title != original.Title || got.Plan != original.Plan || original.SealedBody != nil {
		t.Fatal("body changed or local state mutated")
	}
	result := &pb.ProxyGetSessionResponse{Session: proto.CloneOf(original)}
	c.newCloudRedactor().redactForCloud(t.Context(), result)
	if result.Session.SealedBody == nil || result.Session.Title != "" {
		t.Fatal("nested session not sealed")
	}
	out := make(chan *pb.DaemonEvent, 1)
	c.forwardEvent(context.Background(), StreamEvent{Session: &SessionEvent{Session: original}}, out, nil)
	if (<-out).GetSession().GetSession().GetSealedBody() == nil {
		t.Fatal("delta not sealed")
	}
	snap, err = BuildCloudSnapshot(t.Context(), c.stores, c.cloudControl, c.targetObjects, c.contentKeys)
	if err != nil || snap.Sessions[0].SealedBody == nil {
		t.Fatalf("reconciliation not sealed: %v", err)
	}
}
func TestSealsChatMetadataBody(t *testing.T) {
	key := bytes.Repeat([]byte{8}, 32)
	c := sealedClient(egressKeys{key: key, held: true})
	original := &pb.AgentChatMetadata{Id: "chat", SessionId: "session", Title: "title", LastMessagePreview: "preview"}
	got := c.newCloudRedactor().chat(t.Context(), original)
	if got.Title != "" || got.LastMessagePreview != "" {
		t.Fatal("plaintext chat body on wire")
	}
	openEgress(t, got, got.SealedBody, chatIdentityFields, key)
	if got.Title != original.Title || got.LastMessagePreview != original.LastMessagePreview || original.SealedBody != nil {
		t.Fatal("chat body changed")
	}
}
func TestSessionSealingLegacyAndFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name                string
		keys                egressKeys
		private             bool
		wantTitle, wantPlan string
	}{
		{name: "legacy", wantTitle: "title", wantPlan: "plan"},
		{name: "private legacy", private: true, wantTitle: "title"},
		{name: "rotation", keys: egressKeys{held: true, closed: true}},
		{name: "seal failure", keys: egressKeys{held: true, key: []byte{1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := sealedClient(tc.keys)
			if tc.private {
				c.cloudControl = fixedCloudControl("private")
			}
			got := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", Title: "title", Plan: "plan"})
			if got.Title != tc.wantTitle || got.Plan != tc.wantPlan || got.SealedBody != nil {
				t.Fatal("unexpected legacy/fail-closed body")
			}
		})
	}
	c := sealedClient(egressKeys{key: bytes.Repeat([]byte{2}, 32), held: true})
	c.cloudControl = fixedCloudControl("private")
	got := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", Title: "title", Plan: "private-plan"})
	openEgress(t, got, got.SealedBody, sessionIdentityFields, bytes.Repeat([]byte{2}, 32))
	if got.Plan != "" || got.Title != "title" {
		t.Fatal("private redaction did not precede seal")
	}
}

func TestSessionSealingUnknownKeyState(t *testing.T) {
	c := sealedClient(egressKeys{})
	manager := contentkeys.New(contentkeys.Config{})
	c.contentKeys = manager
	for _, stage := range []string{"startup", "failed sync", "reset"} {
		if stage == "failed sync" && manager.Sync(t.Context()) == nil {
			t.Fatal("missing dependencies unexpectedly synchronized")
		}
		if stage == "reset" {
			manager.Reset()
		}
		session := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", Title: "secret", Plan: "secret"})
		chat := c.newCloudRedactor().chat(t.Context(), &pb.AgentChatMetadata{Id: "chat", SessionId: "session", Title: "secret", LastMessagePreview: "secret"})
		if session.Title != "" || session.Plan != "" || chat.Title != "" || chat.LastMessagePreview != "" {
			t.Fatalf("%s sent plaintext", stage)
		}
	}
}

func TestSessionSealingKeepsPlaintextWhileUnowned(t *testing.T) {
	c := sealedClient(egressKeys{})
	manager := contentkeys.New(contentkeys.Config{Roster: unownedRoster{}, Remote: &ContentKeyRemote{}})
	c.contentKeys = manager
	if manager.Sync(t.Context()) == nil {
		t.Fatal("unowned device unexpectedly synchronized")
	}
	for _, org := range []string{"", "org"} {
		session := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", OrganizationId: org, Title: "title", Plan: "plan"})
		if session.Title != "title" || session.Plan != "plan" || session.SealedBody != nil {
			t.Fatalf("organization %q: keyless daemon dropped its session body", org)
		}
	}
	chat := c.newCloudRedactor().chat(t.Context(), &pb.AgentChatMetadata{Id: "chat", SessionId: "session", Title: "title", LastMessagePreview: "preview"})
	if chat.Title != "title" || chat.LastMessagePreview != "preview" || chat.SealedBody != nil {
		t.Fatal("keyless daemon dropped its chat body")
	}
	manager.Invalidate()
	if got := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", Title: "secret"}); got.Title != "" {
		t.Fatal("stale account check sent plaintext")
	}
}

func TestSessionSealingRepeatedRedaction(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	c := sealedClient(egressKeys{key: key, held: true})
	original := &pb.Session{Id: "session", RepoId: "repo", Title: "title", Plan: "plan"}
	c.stores.Sessions = &fakeSessionReader{sessions: []*pb.Session{original}}
	snapshot, err := c.buildSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan *pb.DaemonEvent, 2)
	c.forwardEvent(t.Context(), StreamEvent{Session: &SessionEvent{Session: original}}, out, nil)
	delta := <-out
	chat := &pb.AgentChatMetadata{Id: "chat", SessionId: "session", Title: "chat-title", LastMessagePreview: "preview"}
	for _, event := range []*pb.DaemonEvent{delta, {Event: &pb.DaemonEvent_Snapshot{Snapshot: snapshot}}} {
		c.newCloudRedactor().redactForCloud(t.Context(), event)
		var got *pb.Session
		if event.GetSnapshot() != nil {
			got = event.GetSnapshot().Sessions[0]
		} else {
			got = event.GetSession().Session
		}
		openEgress(t, got, got.SealedBody, sessionIdentityFields, key)
		if got.Title != "title" || got.Plan != "plan" {
			t.Fatal("second redaction lost session body")
		}
	}
	sealed := c.newCloudRedactor().chat(t.Context(), chat)
	prior := proto.CloneOf(sealed.SealedBody)
	sealed.Title = "stray plaintext"
	c.newCloudRedactor().redactForCloud(t.Context(), sealed)
	if sealed.Title != "" || !proto.Equal(prior, sealed.SealedBody) {
		t.Fatal("second chat redaction did not preserve envelope and clear plaintext")
	}
	openEgress(t, sealed, sealed.SealedBody, chatIdentityFields, key)
	if sealed.Title != chat.Title || sealed.LastMessagePreview != chat.LastMessagePreview {
		t.Fatal("second redaction lost chat body")
	}
}

func TestSessionSealingRepeatedPolicyChange(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	c := sealedClient(egressKeys{key: key, held: true})
	got := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", Title: "title", Plan: "private-plan"})
	c.cloudControl = fixedCloudControl("private")
	c.newCloudRedactor().redactForCloud(t.Context(), got)
	openEgress(t, got, got.SealedBody, sessionIdentityFields, key)
	if got.Plan != "" {
		t.Fatal("policy change retained sealed private plan")
	}
	sealed := c.newCloudRedactor().session(t.Context(), &pb.Session{Id: "session", RepoId: "repo", Title: "secret"})
	c.contentKeys = egressKeys{held: true, closed: true}
	c.newCloudRedactor().redactForCloud(t.Context(), sealed)
	if sealed.SealedBody != nil || sealed.Title != "" {
		t.Fatal("rotation retained queued ciphertext")
	}
}

func TestChatSealingRepeatedPrivatePolicy(t *testing.T) {
	key := bytes.Repeat([]byte{6}, 32)
	for _, initialPrivate := range []bool{false, true} {
		c := sealedClient(egressKeys{key: key, held: true})
		if initialPrivate {
			c.cloudControl = fixedCloudControl("private")
		}
		got := c.newCloudRedactor().chat(t.Context(), &pb.AgentChatMetadata{Id: "chat", SessionId: "session", Title: "title", LastMessagePreview: "private-preview"})
		c.cloudControl = fixedCloudControl("private")
		c.newCloudRedactor().redactForCloud(t.Context(), got)
		openEgress(t, got, got.SealedBody, chatIdentityFields, key)
		if got.Title != "title" || got.LastMessagePreview != "" {
			t.Fatal("repeated private chat redaction lost title or retained preview")
		}
	}
}
