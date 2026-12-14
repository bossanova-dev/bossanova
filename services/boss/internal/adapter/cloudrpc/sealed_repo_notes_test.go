package cloudrpc

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
)

var (
	repoNoteKeyA = bytes.Repeat([]byte{0x3a}, contentkey.KeySize)
	repoNoteKeyB = bytes.Repeat([]byte{0x3b}, contentkey.KeySize)
	repoNoteKeys = map[string][]byte{"org-A": repoNoteKeyA, "org-B": repoNoteKeyB}
	repoNoteOrgs = map[string]string{"repo-a": "org-A", "repo-b": "org-B"}
)

type sealedRepoNoteOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler

	mu      sync.Mutex
	notes   map[string]*pb.Note
	creates []*pb.ProxyCreateNoteRequest
	updates []*pb.ProxyUpdateNoteRequest
}

func (s *sealedRepoNoteOrchestrator) sealed(id string) *pb.Note {
	note := s.notes[id]
	org := repoNoteOrgs[note.GetRepoId()]
	ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: org, KeyVersion: 1}
	sealed, err := envelope.Seal(note, ref, []string{"id", "repo_id"}, bodyKeySealer{key: repoNoteKeys[org]})
	if err != nil {
		panic(err)
	}
	return sealed
}

func (s *sealedRepoNoteOrchestrator) ProxyListReposAggregated(context.Context, *connect.Request[pb.ProxyListReposAggregatedRequest]) (*connect.Response[pb.ProxyListReposAggregatedResponse], error) {
	return connect.NewResponse(&pb.ProxyListReposAggregatedResponse{Repos: []*pb.AggregatedRepo{
		{OrganizationId: "org-A", Daemons: []*pb.DaemonRepoRef{{DaemonId: "d-1", RepoId: "repo-a"}}},
		{OrganizationId: "org-B", Daemons: []*pb.DaemonRepoRef{{DaemonId: "d-1", RepoId: "repo-b"}}},
	}}), nil
}

func (s *sealedRepoNoteOrchestrator) ProxyCreateNote(_ context.Context, req *connect.Request[pb.ProxyCreateNoteRequest]) (*connect.Response[pb.ProxyCreateNoteResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.creates = append(s.creates, proto.CloneOf(req.Msg))
	s.notes["new"] = &pb.Note{Id: "new", RepoId: req.Msg.GetRepoId(), Body: "created body"}
	return connect.NewResponse(&pb.ProxyCreateNoteResponse{Note: s.sealed("new")}), nil
}

func (s *sealedRepoNoteOrchestrator) ProxyGetNote(_ context.Context, req *connect.Request[pb.ProxyGetNoteRequest]) (*connect.Response[pb.ProxyGetNoteResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return connect.NewResponse(&pb.ProxyGetNoteResponse{Note: s.sealed(req.Msg.GetId())}), nil
}

func (s *sealedRepoNoteOrchestrator) ProxyListNotes(context.Context, *connect.Request[pb.ProxyListNotesRequest]) (*connect.Response[pb.ProxyListNotesResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return connect.NewResponse(&pb.ProxyListNotesResponse{Notes: []*pb.Note{s.sealed("na"), s.sealed("nb")}}), nil
}

func (s *sealedRepoNoteOrchestrator) ProxyUpdateNote(_ context.Context, req *connect.Request[pb.ProxyUpdateNoteRequest]) (*connect.Response[pb.ProxyUpdateNoteResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updates = append(s.updates, proto.CloneOf(req.Msg))
	return connect.NewResponse(&pb.ProxyUpdateNoteResponse{Note: s.sealed(req.Msg.GetId())}), nil
}

func newSealedRepoNoteClient(t *testing.T, orgs ...string) (*RemoteClient, *sealedRepoNoteOrchestrator) {
	t.Helper()
	server := &sealedRepoNoteOrchestrator{notes: map[string]*pb.Note{
		"na": {Id: "na", RepoId: "repo-a", Body: "note a body"},
		"nb": {Id: "nb", RepoId: "repo-b", Body: "note b body"},
	}}
	path, h := bossanovav1connect.NewOrchestratorServiceHandler(server)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	client := NewRemote(srv.URL, "token", nil)
	results := map[string]sealingKeyResult{}
	for _, org := range orgs {
		results[org] = sealingKeyResult{status: sealingKeyReady, key: repoNoteKeys[org], ref: contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: org, Version: 1}}
	}
	client.useSealedKeys(stubSealingKeys{results: results})
	return client, server
}

func openWireBody[T any, M envelope.Message[T]](t *testing.T, msg M, fields []string, key []byte) *T {
	t.Helper()
	opened, err := envelope.Open(msg, fields, testKeyOpener{key: key})
	if err != nil {
		t.Fatalf("open %T: %v", msg, err)
	}
	return opened
}

func TestRemoteSealsRepositoryNotes_Notes_AC297404(t *testing.T) {
	t.Run("add sends the body sealed and reads the created note", func(t *testing.T) {
		client, server := newSealedRepoNoteClient(t, "org-A", "org-B")
		note, err := client.CreateNote(t.Context(), &pb.CreateNoteRequest{RepoId: "repo-a", Body: "secret note", Tags: []string{"lesson"}})
		if err != nil {
			t.Fatal(err)
		}
		if note.GetBody() != "created body" {
			t.Fatalf("created note = %v, want its opened body", note)
		}
		wire := server.creates[0]
		if wire.GetBody() != "" || wire.GetSealedBody() == nil || wire.GetOrganizationId() != "org-A" || len(wire.GetTags()) != 1 {
			t.Fatalf("create wire = %v, want body only inside sealed_body under org-A", wire)
		}
		if got := openWireBody(t, wire, []string{"repo_id"}, repoNoteKeyA); got.GetBody() != "secret note" {
			t.Fatalf("opened create body = %q", got.GetBody())
		}
	})
	t.Run("edit seals under the organization of the note's own repository", func(t *testing.T) {
		client, server := newSealedRepoNoteClient(t, "org-A", "org-B")
		if _, err := client.UpdateNote(t.Context(), "repo-a", &pb.UpdateNoteRequest{Id: "nb", Body: proto.String("edited")}); err != nil {
			t.Fatal(err)
		}
		wire := server.updates[0]
		if wire.Body != nil || wire.GetSealedBody() == nil || wire.GetOrganizationId() != "org-B" || wire.GetRepoId() != "repo-b" {
			t.Fatalf("update wire = %v, want body only inside sealed_body under org-B, routed by the note's repository", wire)
		}
		if got := openWireBody(t, wire, []string{"id"}, repoNoteKeyB); got.GetBody() != "edited" {
			t.Fatalf("opened update body = %q", got.GetBody())
		}
	})
	t.Run("show and ls read sealed notes with the key", func(t *testing.T) {
		client, _ := newSealedRepoNoteClient(t, "org-A", "org-B")
		got, err := client.GetNote(t.Context(), "repo-b", "nb")
		if err != nil || got.GetBody() != "note b body" || got.GetSealedBody() != nil {
			t.Fatalf("GetNote = %v, %v; want the opened body", got, err)
		}
		list, err := client.ListNotes(t.Context(), &pb.ListNotesRequest{})
		if err != nil || len(list) != 2 || list[0].GetBody() != "note a body" || list[1].GetBody() != "note b body" {
			t.Fatalf("ListNotes = %v, %v; want both bodies opened", list, err)
		}
	})
	t.Run("show and ls fail without the key", func(t *testing.T) {
		client, _ := newSealedRepoNoteClient(t, "org-A")
		const want = "note nb is end-to-end encrypted; verify this device in Security settings to read it"
		if _, err := client.GetNote(t.Context(), "repo-b", "nb"); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("GetNote err = %v, want %q", err, want)
		}
		if _, err := client.ListNotes(t.Context(), &pb.ListNotesRequest{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("ListNotes err = %v, want %q", err, want)
		}
	})
	t.Run("a write without the key of the note's organization refuses before sending", func(t *testing.T) {
		client, server := newSealedRepoNoteClient(t, "org-A")
		created, err := client.CreateNote(t.Context(), &pb.CreateNoteRequest{RepoId: "repo-b", Body: "body"})
		if created != nil {
			t.Fatalf("CreateNote = %v, want a refusal", created)
		}
		assertCannotSeal(t, err, errLegacyOrganization)
		updated, err := client.UpdateNote(t.Context(), "repo-a", &pb.UpdateNoteRequest{Id: "nb", Tags: &pb.NoteTagSet{Tags: []string{"t"}}})
		if updated != nil {
			t.Fatalf("UpdateNote = %v, want a refusal", updated)
		}
		assertCannotSeal(t, err, errLegacyOrganization)
		if len(server.creates) != 0 || len(server.updates) != 0 {
			t.Fatalf("orchestrator received %d creates and %d updates, want none", len(server.creates), len(server.updates))
		}
	})
	t.Run("a committed write never reports failure when its result cannot be opened", func(t *testing.T) {
		client, server := newSealedRepoNoteClient(t, "org-A", "org-B")
		client.useSealedKeys(stubSealingKeys{
			results: map[string]sealingKeyResult{"org-B": {status: sealingKeyReady, key: repoNoteKeyB, ref: contentkey.KeyRef{ScopeKind: contentkey.ScopeOrganization, ScopeID: "org-B", Version: 1}}},
			openKey: repoNoteKeyA,
		})
		created, err := client.CreateNote(t.Context(), &pb.CreateNoteRequest{RepoId: "repo-b", Body: "body"})
		if err != nil || created.GetId() != "new" || created.GetBody() != "" || created.GetSealedBody() != nil {
			t.Fatalf("CreateNote = %v, %v; want the header-only note", created, err)
		}
		updated, err := client.UpdateNote(t.Context(), "repo-b", &pb.UpdateNoteRequest{Id: "nb", Tags: &pb.NoteTagSet{Tags: []string{"t"}}})
		if err != nil || updated.GetId() != "nb" || updated.GetBody() != "" || updated.GetSealedBody() != nil {
			t.Fatalf("UpdateNote = %v, %v; want the header-only note", updated, err)
		}
		if len(server.creates) != 1 || server.creates[0].GetSealedBody() == nil || len(server.updates) != 1 || server.updates[0].GetSealedBody() == nil {
			t.Fatalf("orchestrator received creates %v and updates %v, want one sealed write each", server.creates, server.updates)
		}
	})
}
