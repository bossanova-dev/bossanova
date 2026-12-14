package cloudrpc

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/apiversion"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/envelope"
	"github.com/recurser/bossalib/notetag"
	"google.golang.org/protobuf/proto"
)

// fakeOrgNotesOrchestrator records each organization-note RPC in its OWN field
// so a RemoteClient method wired to a sibling RPC fails its own assertion.
type fakeOrgNotesOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler

	gotAuth    string
	gotVersion string
	createReq  *pb.CreateOrganizationNoteRequest
	getReq     *pb.GetOrganizationNoteRequest
	listReq    *pb.ListOrganizationNotesRequest
	updateReq  *pb.UpdateOrganizationNoteRequest
	deleteReq  *pb.DeleteOrganizationNoteRequest
	quotaReq   *pb.GetOrganizationNoteQuotaRequest

	storedNote *pb.OrganizationNote
	listNotes  []*pb.OrganizationNote
	deleteErr  error
}

func (f *fakeOrgNotesOrchestrator) CreateOrganizationNote(_ context.Context, req *connect.Request[pb.CreateOrganizationNoteRequest]) (*connect.Response[pb.CreateOrganizationNoteResponse], error) {
	f.gotAuth = req.Header().Get("Authorization")
	f.gotVersion = req.Header().Get(apiversion.HeaderName)
	f.createReq = proto.CloneOf(req.Msg)
	note := &pb.OrganizationNote{
		Id:             "on-created",
		OrganizationId: req.Msg.GetOrganizationId(),
		RepoOriginUrl:  req.Msg.GetRepoOriginUrl(),
		SessionId:      req.Msg.GetSessionId(),
		ChatId:         req.Msg.GetChatId(),
		Body:           req.Msg.GetBody(),
		Tags:           slices.Clone(req.Msg.GetTags()),
		SealedBody:     proto.CloneOf(req.Msg.GetSealedBody()),
		TagHashes:      slices.Clone(req.Msg.GetTagHashes()),
	}
	f.storedNote = proto.CloneOf(note)
	return connect.NewResponse(&pb.CreateOrganizationNoteResponse{Note: note}), nil
}

func (f *fakeOrgNotesOrchestrator) GetOrganizationNote(_ context.Context, req *connect.Request[pb.GetOrganizationNoteRequest]) (*connect.Response[pb.GetOrganizationNoteResponse], error) {
	f.getReq = proto.CloneOf(req.Msg)
	if f.storedNote != nil {
		return connect.NewResponse(&pb.GetOrganizationNoteResponse{Note: proto.CloneOf(f.storedNote)}), nil
	}
	return connect.NewResponse(&pb.GetOrganizationNoteResponse{Note: &pb.OrganizationNote{Id: req.Msg.GetId(), OrganizationId: req.Msg.GetOrganizationId()}}), nil
}

func (f *fakeOrgNotesOrchestrator) ListOrganizationNotes(_ context.Context, req *connect.Request[pb.ListOrganizationNotesRequest]) (*connect.Response[pb.ListOrganizationNotesResponse], error) {
	f.gotVersion = req.Header().Get(apiversion.HeaderName)
	f.listReq = proto.CloneOf(req.Msg)
	notes := f.listNotes
	if notes == nil {
		if f.storedNote != nil {
			notes = []*pb.OrganizationNote{proto.CloneOf(f.storedNote)}
		} else {
			notes = []*pb.OrganizationNote{{Id: "on-1", OrganizationId: req.Msg.GetOrganizationId()}}
		}
	} else {
		cloned := make([]*pb.OrganizationNote, len(notes))
		for i, n := range notes {
			cloned[i] = proto.CloneOf(n)
		}
		notes = cloned
	}
	return connect.NewResponse(&pb.ListOrganizationNotesResponse{
		Notes:         notes,
		NextPageToken: "tok-next",
	}), nil
}

func (f *fakeOrgNotesOrchestrator) UpdateOrganizationNote(_ context.Context, req *connect.Request[pb.UpdateOrganizationNoteRequest]) (*connect.Response[pb.UpdateOrganizationNoteResponse], error) {
	f.updateReq = proto.CloneOf(req.Msg)
	note := &pb.OrganizationNote{
		Id:             req.Msg.GetId(),
		OrganizationId: req.Msg.GetOrganizationId(),
		Body:           req.Msg.GetBody(),
		Tags:           slices.Clone(req.Msg.GetTags().GetTags()),
		SealedBody:     proto.CloneOf(req.Msg.GetSealedBody()),
		TagHashes:      slices.Clone(req.Msg.GetTagHashes()),
	}
	f.storedNote = proto.CloneOf(note)
	return connect.NewResponse(&pb.UpdateOrganizationNoteResponse{Note: note}), nil
}

func (f *fakeOrgNotesOrchestrator) DeleteOrganizationNote(_ context.Context, req *connect.Request[pb.DeleteOrganizationNoteRequest]) (*connect.Response[pb.DeleteOrganizationNoteResponse], error) {
	f.deleteReq = proto.CloneOf(req.Msg)
	if f.deleteErr != nil {
		return nil, f.deleteErr
	}
	return connect.NewResponse(&pb.DeleteOrganizationNoteResponse{}), nil
}

func (f *fakeOrgNotesOrchestrator) GetOrganizationNoteQuota(_ context.Context, req *connect.Request[pb.GetOrganizationNoteQuotaRequest]) (*connect.Response[pb.GetOrganizationNoteQuotaResponse], error) {
	f.quotaReq = proto.CloneOf(req.Msg)
	return connect.NewResponse(&pb.GetOrganizationNoteQuotaResponse{Quota: &pb.OrganizationNoteQuota{HourlyLimit: 100, UsedCount: 4}}), nil
}

func newTestOrgNotesRemote(t *testing.T, fake *fakeOrgNotesOrchestrator) *RemoteClient {
	t.Helper()
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(fake)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := NewRemote(srv.URL, "tok", nil)
	readySealing{}.install(c)
	return c
}

type versionedOrgKeys struct {
	keys    map[contentkey.KeyRef][]byte
	sealing map[string]sealingKeyResult
}

func (v versionedOrgKeys) Get(ref contentkey.KeyRef) ([]byte, bool) {
	k, ok := v.keys[ref]
	if !ok {
		return nil, false
	}
	return bytes.Clone(k), true
}

func (v versionedOrgKeys) SealingKey(_ context.Context, orgID string) (sealingKeyResult, error) {
	res, ok := v.sealing[orgID]
	if !ok {
		return sealingKeyResult{status: sealingKeyLegacy}, nil
	}
	res.key = bytes.Clone(res.key)
	return res, nil
}

func (v versionedOrgKeys) UserSealingKey(context.Context) (sealingKeyResult, error) {
	return sealingKeyResult{status: sealingKeyLegacy}, nil
}

// TestRemoteClient_OrganizationNotes proves each method calls its own RPC with
// the organization and id it was given, the bearer token attached, and the
// list's page token returned.
func TestRemoteClient_OrganizationNotes(t *testing.T) {
	t.Parallel()
	fake := &fakeOrgNotesOrchestrator{}
	c := newTestOrgNotesRemote(t, fake)
	ctx := context.Background()

	note, err := c.CreateOrganizationNote(ctx, &pb.CreateOrganizationNoteRequest{OrganizationId: "org-1", Body: "body"})
	if err != nil {
		t.Fatalf("CreateOrganizationNote: %v", err)
	}
	sealedBody := openedSealed(&pb.OrganizationNote{OrganizationId: "org-1", SealedBody: fake.createReq.GetSealedBody()}).GetBody()
	if fake.gotAuth != "Bearer tok" || fake.createReq.GetOrganizationId() != "org-1" || sealedBody != "body" || note.GetId() != "on-created" {
		t.Errorf("create: auth=%q req=%v sealed body=%q note=%v", fake.gotAuth, fake.createReq, sealedBody, note)
	}

	if _, err := c.GetOrganizationNote(ctx, "org-1", "on-7"); err != nil {
		t.Fatalf("GetOrganizationNote: %v", err)
	}
	if fake.getReq.GetOrganizationId() != "org-1" || fake.getReq.GetId() != "on-7" {
		t.Errorf("get request = %v", fake.getReq)
	}

	page, err := c.ListOrganizationNotes(ctx, &pb.ListOrganizationNotesRequest{OrganizationId: "org-1", PageToken: "tok-prev", PageSize: 5})
	if err != nil {
		t.Fatalf("ListOrganizationNotes: %v", err)
	}
	if fake.listReq.GetPageToken() != "tok-prev" || fake.listReq.GetPageSize() != 5 || page.GetNextPageToken() != "tok-next" {
		t.Errorf("list request = %v, page = %v", fake.listReq, page)
	}

	if _, err := c.UpdateOrganizationNote(ctx, &pb.UpdateOrganizationNoteRequest{OrganizationId: "org-1", Id: "on-7", Body: proto.String("edited"), Tags: &pb.NoteTagSet{}}); err != nil {
		t.Fatalf("UpdateOrganizationNote: %v", err)
	}
	updated := openedSealed(&pb.OrganizationNote{OrganizationId: "org-1", SealedBody: fake.updateReq.GetSealedBody()})
	if fake.updateReq.GetId() != "on-7" || updated.GetSealedBody() != nil || updated.GetBody() != "edited" || len(updated.GetTags()) != 0 || len(fake.updateReq.GetTagHashes()) != 0 {
		t.Errorf("update request = %v, want a sealed update that clears every tag", fake.updateReq)
	}

	if err := c.DeleteOrganizationNote(ctx, "org-1", "on-7"); err != nil {
		t.Fatalf("DeleteOrganizationNote: %v", err)
	}
	if fake.deleteReq.GetOrganizationId() != "org-1" || fake.deleteReq.GetId() != "on-7" {
		t.Errorf("delete request = %v", fake.deleteReq)
	}

	quota, err := c.GetOrganizationNoteQuota(ctx, "org-2")
	if err != nil {
		t.Fatalf("GetOrganizationNoteQuota: %v", err)
	}
	if fake.quotaReq.GetOrganizationId() != "org-2" || quota.GetUsedCount() != 4 {
		t.Errorf("quota request = %v, quota = %v", fake.quotaReq, quota)
	}
}

// TestRemoteClient_OrganizationNoteErrorPassesThrough proves an API refusal
// reaches the caller with its code intact.
func TestRemoteClient_OrganizationNoteErrorPassesThrough(t *testing.T) {
	t.Parallel()
	fake := &fakeOrgNotesOrchestrator{deleteErr: connect.NewError(connect.CodePermissionDenied, errors.New("only the author or an owner may delete"))}
	c := newTestOrgNotesRemote(t, fake)

	err := c.DeleteOrganizationNote(context.Background(), "org-1", "on-7")
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v (%v), want PermissionDenied", connect.CodeOf(err), err)
	}
}

func TestRemoteClient_OrganizationNotesUsesCurrentVersionAndSealsWithKeyCache(t *testing.T) {
	t.Parallel()
	v1Key := bytes.Repeat([]byte{0x11}, contentkey.KeySize)
	v2Key := bytes.Repeat([]byte{0x22}, contentkey.KeySize)
	v1Ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 1}
	v2Ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 2}

	fake := &fakeOrgNotesOrchestrator{}
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(
		fake,
		connect.WithInterceptors(apiversion.Interceptor(apiversion.DefaultRegistry(), apiversion.ProductionChanges())),
	)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := NewRemote(srv.URL, "tok", nil)
	c.useSealedKeys(versionedOrgKeys{
		keys: map[contentkey.KeyRef][]byte{v1Ref: v1Key, v2Ref: v2Key},
		sealing: map[string]sealingKeyResult{
			"org-1": {status: sealingKeyReady, key: v2Key, ref: v2Ref},
		},
	})

	ctx := context.Background()
	wantHashes, err := notetag.HashAll(v1Key, []string{"CI", "infra"})
	if err != nil {
		t.Fatalf("HashAll: %v", err)
	}

	created, err := c.CreateOrganizationNote(ctx, &pb.CreateOrganizationNoteRequest{
		OrganizationId: "org-1",
		Body:           "secret note body",
		Tags:           []string{" Infra ", "CI"},
		RepoOriginUrl:  proto.String("https://github.com/acme/widgets"),
		SessionId:      proto.String("sess-1"),
		ChatId:         proto.String("chat-1"),
		IdempotencyKey: proto.String("idem-1"),
	})
	if err != nil {
		t.Fatalf("CreateOrganizationNote: %v", err)
	}
	if fake.gotVersion != apiversion.DefaultRegistry().Current().String() {
		t.Fatalf("Bossanova-Version = %q, want %q", fake.gotVersion, apiversion.DefaultRegistry().Current())
	}
	if fake.createReq.GetBody() != "" || len(fake.createReq.GetTags()) != 0 {
		t.Fatalf("create leaked plaintext: body=%q tags=%v", fake.createReq.GetBody(), fake.createReq.GetTags())
	}
	if fake.createReq.GetSealedBody().GetSealedType() != "bossanova.v1.OrganizationNote" ||
		fake.createReq.GetSealedBody().GetKeyRef().GetKeyVersion() != 2 {
		t.Fatalf("create sealed_body = %v", fake.createReq.GetSealedBody())
	}
	if !slices.Equal(fake.createReq.GetTagHashes(), wantHashes) {
		t.Fatalf("create tag_hashes = %v, want v1 hashes %v", fake.createReq.GetTagHashes(), wantHashes)
	}
	if fake.createReq.GetRepoOriginUrl() != "https://github.com/acme/widgets" || fake.createReq.GetSessionId() != "sess-1" ||
		fake.createReq.GetChatId() != "chat-1" || fake.createReq.GetIdempotencyKey() != "idem-1" {
		t.Fatalf("create headers lost: %v", fake.createReq)
	}
	if created.GetBody() != "secret note body" || !slices.Equal(created.GetTags(), []string{"ci", "infra"}) || created.GetSealedBody() != nil {
		t.Fatalf("opened created note = %v", created)
	}

	page, err := c.ListOrganizationNotes(ctx, &pb.ListOrganizationNotesRequest{
		OrganizationId: "org-1",
		Tags:           []string{"INFRA", " "},
	})
	if err != nil {
		t.Fatalf("ListOrganizationNotes: %v", err)
	}
	wantFilterHash, err := notetag.HashFilter(v1Key, []string{"infra"})
	if err != nil {
		t.Fatalf("HashFilter: %v", err)
	}
	if !slices.Equal(fake.listReq.GetTags(), wantFilterHash) {
		t.Fatalf("list wire tags = %v, want v1 hash %v", fake.listReq.GetTags(), wantFilterHash)
	}
	if len(page.GetNotes()) != 1 || page.GetNotes()[0].GetBody() != "secret note body" || !slices.Equal(page.GetNotes()[0].GetTags(), []string{"ci", "infra"}) {
		t.Fatalf("opened list notes = %v", page.GetNotes())
	}

	if _, err := c.ListOrganizationNotes(ctx, &pb.ListOrganizationNotesRequest{
		OrganizationId: "org-1",
		Tags:           []string{"  "},
	}); err != nil {
		t.Fatalf("ListOrganizationNotes blank tags: %v", err)
	}
	if !slices.Equal(fake.listReq.GetTags(), []string{""}) {
		t.Fatalf("blank-only list wire tags = %v, want [\"\"]", fake.listReq.GetTags())
	}

	updated, err := c.UpdateOrganizationNote(ctx, &pb.UpdateOrganizationNoteRequest{
		OrganizationId: "org-1",
		Id:             "on-created",
		Body:           proto.String("updated body"),
	})
	if err != nil {
		t.Fatalf("UpdateOrganizationNote body-only: %v", err)
	}
	if fake.updateReq.Body != nil || fake.updateReq.Tags != nil || fake.updateReq.GetSealedBody() == nil {
		t.Fatalf("update wire leaked plaintext: %v", fake.updateReq)
	}
	if !slices.Equal(fake.updateReq.GetTagHashes(), wantHashes) {
		t.Fatalf("body-only update dropped tag_hashes: got %v, want %v", fake.updateReq.GetTagHashes(), wantHashes)
	}
	if updated.GetBody() != "updated body" || !slices.Equal(updated.GetTags(), []string{"ci", "infra"}) {
		t.Fatalf("opened body-only updated note = %v", updated)
	}

	cleared, err := c.UpdateOrganizationNote(ctx, &pb.UpdateOrganizationNoteRequest{
		OrganizationId: "org-1",
		Id:             "on-created",
		Tags:           &pb.NoteTagSet{},
	})
	if err != nil {
		t.Fatalf("UpdateOrganizationNote clear tags: %v", err)
	}
	if len(fake.updateReq.GetTagHashes()) != 0 {
		t.Fatalf("clear-tags update tag_hashes = %v, want empty", fake.updateReq.GetTagHashes())
	}
	if cleared.GetBody() != "updated body" || len(cleared.GetTags()) != 0 {
		t.Fatalf("opened clear-tags note = %v", cleared)
	}
}

func TestRemoteClient_OrganizationNotesSealsAndHashesThroughDaemon(t *testing.T) {
	t.Parallel()
	v1Key := bytes.Repeat([]byte{0x31}, contentkey.KeySize)
	v2Key := bytes.Repeat([]byte{0x32}, contentkey.KeySize)
	fake := &fakeOrgNotesOrchestrator{}
	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(fake)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	daemon := &keyHoldingDaemon{
		key:   v2Key,
		v1Key: v1Key,
		ref:   contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 2},
	}
	client, _ := remoteWithDaemon(srv.URL, daemon)

	ctx := context.Background()
	wantHashes, err := notetag.HashAll(v1Key, []string{"ops"})
	if err != nil {
		t.Fatalf("HashAll: %v", err)
	}
	created, err := client.CreateOrganizationNote(ctx, &pb.CreateOrganizationNoteRequest{
		OrganizationId: "org-1",
		Body:           "daemon sealed body",
		Tags:           []string{"Ops"},
	})
	if err != nil {
		t.Fatalf("CreateOrganizationNote through daemon: %v", err)
	}
	if fake.createReq.GetBody() != "" || !slices.Equal(fake.createReq.GetTagHashes(), wantHashes) {
		t.Fatalf("daemon create wire = %v", fake.createReq)
	}
	if created.GetBody() != "daemon sealed body" || !slices.Equal(created.GetTags(), []string{"ops"}) {
		t.Fatalf("daemon opened note = %v", created)
	}

	got, err := client.GetOrganizationNote(ctx, "org-1", "on-created")
	if err != nil {
		t.Fatalf("GetOrganizationNote through daemon: %v", err)
	}
	if got.GetBody() != "daemon sealed body" || !slices.Equal(got.GetTags(), []string{"ops"}) {
		t.Fatalf("daemon get note = %v", got)
	}

	if _, err := client.ListOrganizationNotes(ctx, &pb.ListOrganizationNotesRequest{
		OrganizationId: "org-1",
		Tags:           []string{"ops"},
	}); err != nil {
		t.Fatalf("ListOrganizationNotes through daemon: %v", err)
	}
	if !slices.Equal(fake.listReq.GetTags(), wantHashes) {
		t.Fatalf("daemon list wire tags = %v, want %v", fake.listReq.GetTags(), wantHashes)
	}

	wrongKeyDaemon := &keyHoldingDaemon{
		key:   bytes.Repeat([]byte{0x99}, contentkey.KeySize),
		v1Key: v1Key,
		ref:   contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 2},
	}
	unreadableClient, _ := remoteWithDaemon(srv.URL, wrongKeyDaemon)
	_, err = unreadableClient.UpdateOrganizationNote(ctx, &pb.UpdateOrganizationNoteRequest{
		OrganizationId: "org-1",
		Id:             "on-created",
		Body:           proto.String("should fail"),
	})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("unreadable partial update code = %v (%v), want FailedPrecondition", connect.CodeOf(err), err)
	}
}

func TestRemoteClient_CreateOrganizationNoteIdempotentRetry(t *testing.T) {
	t.Parallel()
	v1Key := bytes.Repeat([]byte{0x41}, contentkey.KeySize)
	v2Key := bytes.Repeat([]byte{0x42}, contentkey.KeySize)
	v1Ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 1}
	v2Ref := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-1", Version: 2}

	cases := []struct {
		name      string
		newClient func(url string) *RemoteClient
	}{
		{
			name: "key cache",
			newClient: func(url string) *RemoteClient {
				c := NewRemote(url, "tok", nil)
				c.useSealedKeys(versionedOrgKeys{
					keys: map[contentkey.KeyRef][]byte{v1Ref: v1Key, v2Ref: v2Key},
					sealing: map[string]sealingKeyResult{
						"org-1": {status: sealingKeyReady, key: v2Key, ref: v2Ref},
					},
				})
				return c
			},
		},
		{
			name: "daemon sealer",
			newClient: func(url string) *RemoteClient {
				c, _ := remoteWithDaemon(url, &keyHoldingDaemon{key: v2Key, v1Key: v1Key, ref: v2Ref})
				return c
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeOrgNotesOrchestrator{}
			path, handler := bossanovav1connect.NewOrchestratorServiceHandler(fake)
			mux := http.NewServeMux()
			mux.Handle(path, handler)
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)

			c := tc.newClient(srv.URL)
			ctx := context.Background()

			if _, err := c.CreateOrganizationNote(ctx, &pb.CreateOrganizationNoteRequest{
				OrganizationId: "org-1",
				Body:           "retryable body",
				Tags:           []string{"Ops", "ci"},
				IdempotencyKey: proto.String("retry-key-1"),
			}); err != nil {
				t.Fatalf("first create: %v", err)
			}
			firstWire := proto.CloneOf(fake.createReq)

			if _, err := c.CreateOrganizationNote(ctx, &pb.CreateOrganizationNoteRequest{
				OrganizationId: "org-1",
				Body:           "retryable body",
				Tags:           []string{"CI", " ops "},
				IdempotencyKey: proto.String(" retry-key-1 "),
			}); err != nil {
				t.Fatalf("retry create: %v", err)
			}
			retryWire := proto.CloneOf(fake.createReq)

			if !proto.Equal(firstWire.GetSealedBody(), retryWire.GetSealedBody()) {
				t.Fatalf("idempotent retry produced different SealedBody bytes")
			}
			if !slices.Equal(firstWire.GetTagHashes(), retryWire.GetTagHashes()) {
				t.Fatalf("idempotent retry produced different tag hashes")
			}

			if _, err := c.CreateOrganizationNote(ctx, &pb.CreateOrganizationNoteRequest{
				OrganizationId: "org-1",
				Body:           "changed body",
				Tags:           []string{"ops", "ci"},
				IdempotencyKey: proto.String("retry-key-1"),
			}); err != nil {
				t.Fatalf("changed body create: %v", err)
			}
			changedWire := proto.CloneOf(fake.createReq)
			if bytes.Equal(firstWire.GetSealedBody().GetSalt(), changedWire.GetSealedBody().GetSalt()) ||
				bytes.Equal(firstWire.GetSealedBody().GetCiphertext(), changedWire.GetSealedBody().GetCiphertext()) {
				t.Fatalf("reusing idempotency key with different body must produce a fresh salt and ciphertext")
			}

			if _, err := c.CreateOrganizationNote(ctx, &pb.CreateOrganizationNoteRequest{
				OrganizationId: "org-1",
				Body:           "retryable body",
				Tags:           []string{"ops", "ci"},
				IdempotencyKey: proto.String("retry-key-2"),
			}); err != nil {
				t.Fatalf("distinct key create: %v", err)
			}
			distinctWire := proto.CloneOf(fake.createReq)
			if bytes.Equal(firstWire.GetSealedBody().GetSalt(), distinctWire.GetSealedBody().GetSalt()) {
				t.Fatalf("distinct idempotency key must produce an independent salt")
			}
		})
	}
}

func TestRemoteClient_PartialUpdateRejectsMismatchedNoteIdentity(t *testing.T) {
	t.Parallel()
	secretKey := bytes.Repeat([]byte{0x51}, contentkey.KeySize)
	publicKey := bytes.Repeat([]byte{0x52}, contentkey.KeySize)
	secretRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-secret", Version: 1}
	publicRef := contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-public", Version: 1}

	sealNote := func(orgID, id, body string, key []byte, ref contentkey.KeyRef) *pb.OrganizationNote {
		t.Helper()
		sealed, err := envelope.Seal(
			&pb.OrganizationNote{Id: id, OrganizationId: orgID, Body: body, Tags: []string{"confidential"}},
			&pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope(ref.ScopeKind), ScopeId: ref.ScopeID, KeyVersion: ref.Version},
			[]string{"organization_id"},
			bodyKeySealer{key: key},
		)
		if err != nil {
			t.Fatalf("envelope.Seal: %v", err)
		}
		return sealed
	}

	cases := []struct {
		name     string
		returned *pb.OrganizationNote
	}{
		{
			name:     "different organization with matching id",
			returned: sealNote("org-secret", "note-public", "top secret body", secretKey, secretRef),
		},
		{
			name:     "same organization with different id",
			returned: sealNote("org-public", "note-other", "other note body", publicKey, publicRef),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeOrgNotesOrchestrator{storedNote: tc.returned}
			path, handler := bossanovav1connect.NewOrchestratorServiceHandler(fake)
			mux := http.NewServeMux()
			mux.Handle(path, handler)
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)

			c := NewRemote(srv.URL, "tok", nil)
			c.useSealedKeys(versionedOrgKeys{
				keys: map[contentkey.KeyRef][]byte{secretRef: secretKey, publicRef: publicKey},
				sealing: map[string]sealingKeyResult{
					"org-public": {status: sealingKeyReady, key: publicKey, ref: publicRef},
				},
			})

			_, err := c.UpdateOrganizationNote(context.Background(), &pb.UpdateOrganizationNoteRequest{
				OrganizationId: "org-public",
				Id:             "note-public",
				Tags:           &pb.NoteTagSet{Tags: []string{"retagged"}},
			})
			if connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("code = %v (%v), want FailedPrecondition", connect.CodeOf(err), err)
			}
			if fake.updateReq != nil {
				t.Fatalf("UpdateOrganizationNote sent to server despite mismatched lookup: %v", fake.updateReq)
			}
		})
	}
}

func TestRemoteClient_ListOrganizationNotesTagsFailClosedOnLegacy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		newClient func(url string) *RemoteClient
	}{
		{
			name: "key cache legacy",
			newClient: func(url string) *RemoteClient {
				c := NewRemote(url, "tok", nil)
				c.useSealedKeys(versionedOrgKeys{
					sealing: map[string]sealingKeyResult{
						"org-legacy": {status: sealingKeyLegacy},
					},
				})
				return c
			},
		},
		{
			name: "daemon legacy",
			newClient: func(url string) *RemoteClient {
				c, _ := remoteWithDaemon(url, &keyHoldingDaemon{
					legacyOrgs: map[string]bool{"org-legacy": true},
				})
				return c
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeOrgNotesOrchestrator{}
			path, handler := bossanovav1connect.NewOrchestratorServiceHandler(fake)
			mux := http.NewServeMux()
			mux.Handle(path, handler)
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)

			c := tc.newClient(srv.URL)
			_, err := c.ListOrganizationNotes(context.Background(), &pb.ListOrganizationNotesRequest{
				OrganizationId: "org-legacy",
				Tags:           []string{"secret-tag"},
			})
			if connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("code = %v (%v), want FailedPrecondition", connect.CodeOf(err), err)
			}
			if fake.listReq != nil {
				t.Fatalf("ListOrganizationNotes leaked plaintext tags to server: %v", fake.listReq.GetTags())
			}

			if _, err := c.ListOrganizationNotes(context.Background(), &pb.ListOrganizationNotesRequest{
				OrganizationId: "org-legacy",
			}); err != nil {
				t.Fatalf("tagless ListOrganizationNotes on legacy org failed: %v", err)
			}
		})
	}
}

func TestRemoteClient_OrganizationNoteWritesFailClosedOnLegacy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		newClient func(url string) *RemoteClient
	}{
		{
			name: "key cache legacy",
			newClient: func(url string) *RemoteClient {
				c := NewRemote(url, "tok", nil)
				c.useSealedKeys(versionedOrgKeys{
					sealing: map[string]sealingKeyResult{
						"org-legacy": {status: sealingKeyLegacy},
					},
				})
				return c
			},
		},
		{
			name: "daemon legacy",
			newClient: func(url string) *RemoteClient {
				c, _ := remoteWithDaemon(url, &keyHoldingDaemon{
					legacyOrgs: map[string]bool{"org-legacy": true},
				})
				return c
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeOrgNotesOrchestrator{
				storedNote: &pb.OrganizationNote{
					Id:             "on-1",
					OrganizationId: "org-legacy",
					Body:           "existing",
					Tags:           []string{"ops"},
				},
			}
			path, handler := bossanovav1connect.NewOrchestratorServiceHandler(fake)
			mux := http.NewServeMux()
			mux.Handle(path, handler)
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)

			c := tc.newClient(srv.URL)
			ctx := context.Background()

			_, err := c.CreateOrganizationNote(ctx, &pb.CreateOrganizationNoteRequest{
				OrganizationId: "org-legacy",
				Body:           "secret note body",
				Tags:           []string{"secret-tag"},
			})
			if connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("create code = %v (%v), want FailedPrecondition", connect.CodeOf(err), err)
			}
			if fake.createReq != nil {
				t.Fatalf("CreateOrganizationNote leaked plaintext to server: %v", fake.createReq)
			}

			_, err = c.UpdateOrganizationNote(ctx, &pb.UpdateOrganizationNoteRequest{
				OrganizationId: "org-legacy",
				Id:             "on-1",
				Body:           proto.String("secret updated body"),
				Tags:           &pb.NoteTagSet{Tags: []string{"secret-tag"}},
			})
			if connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("full update code = %v (%v), want FailedPrecondition", connect.CodeOf(err), err)
			}
			if fake.updateReq != nil {
				t.Fatalf("UpdateOrganizationNote leaked plaintext to server: %v", fake.updateReq)
			}

			_, err = c.UpdateOrganizationNote(ctx, &pb.UpdateOrganizationNoteRequest{
				OrganizationId: "org-legacy",
				Id:             "on-1",
				Body:           proto.String("secret partial update"),
			})
			if connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("partial update code = %v (%v), want FailedPrecondition", connect.CodeOf(err), err)
			}
			if fake.updateReq != nil {
				t.Fatalf("partial UpdateOrganizationNote leaked plaintext to server: %v", fake.updateReq)
			}
		})
	}
}
