package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/gen/bossanova/v1/bossanovav1connect"
	"github.com/recurser/bossd/internal/domain"
)

type memoryProofPageLinks struct {
	links     map[string]domain.ProofPageLink
	upsertErr error
}

func (m *memoryProofPageLinks) Upsert(_ context.Context, link domain.ProofPageLink) error {
	if m.upsertErr != nil {
		return m.upsertErr
	}
	if m.links == nil {
		m.links = map[string]domain.ProofPageLink{}
	}
	m.links[proofLinkKey(link.RepoID, link.PRNumber)] = link
	return nil
}

func (m *memoryProofPageLinks) GetNewest(_ context.Context, repoID string, prNumber int) (domain.ProofPageLink, error) {
	link, ok := m.links[proofLinkKey(repoID, prNumber)]
	if !ok {
		return domain.ProofPageLink{}, domain.ErrNotFound
	}
	return link, nil
}

// GetByHead finds the PR's newest link only when it is for headSHA, which is
// all a test that records one link per PR needs.
func (m *memoryProofPageLinks) GetByHead(ctx context.Context, repoID string, prNumber int, headSHA string) (domain.ProofPageLink, error) {
	link, err := m.GetNewest(ctx, repoID, prNumber)
	if err != nil || link.HeadSHA != headSHA {
		return domain.ProofPageLink{}, domain.ErrNotFound
	}
	return link, nil
}

func (m *memoryProofPageLinks) ListByHeads(ctx context.Context, keys []domain.ProofPageLinkKey) (map[domain.ProofPageLinkKey]domain.ProofPageLink, error) {
	out := map[domain.ProofPageLinkKey]domain.ProofPageLink{}
	for _, k := range keys {
		if link, err := m.GetByHead(ctx, k.RepoID, k.PRNumber, k.HeadSHA); err == nil {
			out[k] = link
		}
	}
	return out, nil
}

func getProofPageLink(t *testing.T, s *Server, req *pb.GetProofPageLinkRequest) (*pb.GetProofPageLinkResponse, error) {
	t.Helper()
	route, handler := bossanovav1connect.NewDaemonServiceHandler(s)
	mux := http.NewServeMux()
	mux.Handle(route, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	resp, err := bossanovav1connect.NewDaemonServiceClient(srv.Client(), srv.URL).GetProofPageLink(context.Background(), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return resp.Msg, nil
}

func TestGetProofPageLink_Sessions_AC279001_ReturnsThePublishedKeyedURL(t *testing.T) {
	s, dir := evidenceServer(t, "http://unused.invalid")
	s.sealHostedProof = true
	s.evidenceBucketOpener = &fakeHostedOpener{}
	links := &memoryProofPageLinks{}
	s.proofPageLinks = links
	objects := hostedPage(t, dir, hostedContents, "index.html", "manifest.json")
	published, rpcErr := callEvidence(t, s, &pb.UploadEvidenceRequest{EvidenceDir: dir, PrNumber: 42, HeadSha: evidenceTestSHA, Objects: objects, Destination: pb.EvidenceDestination_EVIDENCE_DESTINATION_HOSTED})
	if rpcErr != nil {
		t.Fatal(rpcErr)
	}
	if !strings.Contains(published.PageUrl, "#k=") {
		t.Fatalf("sealed publish returned %q without a key fragment", published.PageUrl)
	}
	var repoID string
	for _, link := range links.links {
		repoID = link.RepoID
	}
	got, err := getProofPageLink(t, s, &pb.GetProofPageLinkRequest{RepoId: repoID, PrNumber: 42})
	if err != nil {
		t.Fatal(err)
	}
	if got.GetPageUrl() != published.PageUrl || got.GetHeadSha() != evidenceTestSHA {
		t.Fatalf("GetProofPageLink = %v, want page %q at head %s", got, published.PageUrl, evidenceTestSHA)
	}
}

func TestGetProofPageLink_NotFoundAndInvalid(t *testing.T) {
	s, _ := evidenceServer(t, "http://unused.invalid")
	s.proofPageLinks = &memoryProofPageLinks{}
	for _, tc := range []struct {
		name string
		req  *pb.GetProofPageLinkRequest
		code connect.Code
	}{
		{"unpublished", &pb.GetProofPageLinkRequest{RepoId: "repo-1", PrNumber: 7}, connect.CodeNotFound},
		{"no repo", &pb.GetProofPageLinkRequest{PrNumber: 7}, connect.CodeInvalidArgument},
		{"no pr", &pb.GetProofPageLinkRequest{RepoId: "repo-1"}, connect.CodeInvalidArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := getProofPageLink(t, s, tc.req)
			if connect.CodeOf(err) != tc.code {
				t.Fatalf("error = %v, want %v", err, tc.code)
			}
		})
	}
}

func TestUploadEvidenceHostedSurvivesALinkWriteFailure(t *testing.T) {
	s, dir := evidenceServer(t, "http://unused.invalid")
	s.evidenceBucketOpener = &fakeHostedOpener{}
	s.proofPageLinks = &memoryProofPageLinks{upsertErr: errors.New("disk full")}
	objects := hostedPage(t, dir, hostedContents, "index.html")
	got, rpcErr := callEvidence(t, s, &pb.UploadEvidenceRequest{EvidenceDir: dir, PrNumber: 42, HeadSha: evidenceTestSHA, Objects: objects, Destination: pb.EvidenceDestination_EVIDENCE_DESTINATION_HOSTED})
	if rpcErr != nil || got.GetPageUrl() == "" {
		t.Fatalf("publish = %v, %v; want the page despite the link write failure", got, rpcErr)
	}
}

func proofLinkKey(repoID string, prNumber int) string { return fmt.Sprintf("%s#%d", repoID, prNumber) }
