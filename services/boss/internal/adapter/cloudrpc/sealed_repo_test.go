package cloudrpc

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/recurser/bossalib/contract/cloud/contentkey"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossalib/kit/envelope"
	"google.golang.org/protobuf/proto"
)

type sealedRepoOrchestrator struct {
	bossanovav1connect.UnimplementedOrchestratorServiceHandler
	settings *pb.RepoSettings
}

func (s sealedRepoOrchestrator) ProxyListReposAggregated(context.Context, *connect.Request[pb.ProxyListReposAggregatedRequest]) (*connect.Response[pb.ProxyListReposAggregatedResponse], error) {
	return connect.NewResponse(&pb.ProxyListReposAggregatedResponse{Repos: []*pb.AggregatedRepo{{
		OriginUrl: "https://github.com/acme/web",
		Daemons:   []*pb.DaemonRepoRef{{DaemonId: "daemon-1", RepoId: "repo-1"}},
	}}}), nil
}

func (s sealedRepoOrchestrator) ProxyUpdateRepo(context.Context, *connect.Request[pb.ProxyUpdateRepoRequest]) (*connect.Response[pb.ProxyUpdateRepoResponse], error) {
	return connect.NewResponse(&pb.ProxyUpdateRepoResponse{Settings: proto.CloneOf(s.settings)}), nil
}

func TestOpensSealedRepoSettings(t *testing.T) {
	key := bytes.Repeat([]byte{0x5e}, contentkey.KeySize)
	ref := &pb.ContentKeyRef{ScopeKind: pb.ContentKeyScope_CONTENT_KEY_SCOPE_ORGANIZATION, ScopeId: "org-team", KeyVersion: 1}
	sealer := bodyKeySealer{key: key}

	sealedRepo, err := envelope.Seal(&pb.Repo{
		Id: "repo-1", DisplayName: "web", LocalPath: "/Users/someone/web",
		SetupScript: proto.String("make setup"), ServeScript: proto.String("make serve"),
	}, ref, []string{"id"}, sealer)
	if err != nil {
		t.Fatal(err)
	}
	updatedRepo, err := envelope.Seal(&pb.Repo{Id: "repo-1", SetupScript: proto.String("make setup")}, ref, []string{"id"}, sealer)
	if err != nil {
		t.Fatal(err)
	}
	relayed := &pb.RepoSettings{Id: "repo-1", DisplayName: "web", SealedBody: updatedRepo.GetSealedBody()}
	sealedField, err := envelope.Seal(&pb.RepoSetupField{Key: "setup_script", Value: "make setup", Source: pb.RepoSetupSource_REPO_SETUP_SOURCE_REPO_SETTINGS}, ref, []string{"key"}, sealer)
	if err != nil {
		t.Fatal(err)
	}

	path, handler := bossanovav1connect.NewOrchestratorServiceHandler(sealedRepoOrchestrator{settings: relayed})
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := NewRemote(server.URL, "token", nil)
	client.useSealedKeys(stubSealingKeys{openKey: key})

	updated, err := client.UpdateRepo(t.Context(), &pb.UpdateRepoRequest{Id: "repo-1", SetupScript: proto.String("make setup")})
	if err != nil {
		t.Fatalf("UpdateRepo: %v", err)
	}
	if updated.GetSetupScript() != "make setup" || updated.GetDisplayName() != "web" {
		t.Fatalf("relayed settings opened to %v, want the sealed setup script", updated)
	}

	repos := &pb.ListReposResponse{Repos: []*pb.Repo{proto.CloneOf(sealedRepo)}}
	client.sealed.open(t.Context(), repos)
	repo := repos.GetRepos()[0]
	if repo.GetSetupScript() != "make setup" || repo.GetServeScript() != "make serve" || repo.GetLocalPath() != "/Users/someone/web" || repo.GetSealedBody() != nil {
		t.Fatalf("opened repo = %v", repo)
	}

	setup := &pb.ProxyGetRepoSetupResponse{Fields: []*pb.RepoSetupField{proto.CloneOf(sealedField)}}
	client.sealed.open(t.Context(), setup)
	if field := setup.GetFields()[0]; field.GetValue() != "make setup" || field.GetSealedBody() != nil {
		t.Fatalf("opened setup field = %v", field)
	}

	locked := &pb.ProxyUpdateRepoResponse{Settings: proto.CloneOf(relayed)}
	client.useSealedKeys(stubSealingKeys{})
	client.sealed.open(t.Context(), locked)
	if locked.GetSettings().SetupScript != nil || locked.GetSettings().GetSealedBody() == nil {
		t.Fatalf("unopenable settings = %v, want the sealed body kept and no scripts", locked.GetSettings())
	}
}
