package server

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ProofPageLinks keeps the page URL, key fragment included, of each hosted
// proof page this daemon published.
type ProofPageLinks interface {
	Upsert(ctx context.Context, link domain.ProofPageLink) error
	GetNewest(ctx context.Context, repoID string, prNumber int) (domain.ProofPageLink, error)
	GetByHead(ctx context.Context, repoID string, prNumber int, headSHA string) (domain.ProofPageLink, error)
	ListByHeads(ctx context.Context, keys []domain.ProofPageLinkKey) (map[domain.ProofPageLinkKey]domain.ProofPageLink, error)
}

const noProofPageLink = "this daemon has published no hosted review page for that pull request"

// GetProofPageLink returns the newest hosted proof page this daemon published
// for the repository's pull request, with the key fragment that only this
// machine holds.
func (s *Server) GetProofPageLink(ctx context.Context, req *connect.Request[pb.GetProofPageLinkRequest]) (*connect.Response[pb.GetProofPageLinkResponse], error) {
	switch {
	case req.Msg.GetRepoId() == "":
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("repo_id is required"))
	case req.Msg.GetPrNumber() <= 0:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("pr_number must be positive"))
	}
	if s.proofPageLinks == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New(noProofPageLink))
	}
	link, err := s.proofPageLinks.GetNewest(ctx, req.Msg.GetRepoId(), int(req.Msg.GetPrNumber()))
	if errors.Is(err, domain.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New(noProofPageLink))
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&pb.GetProofPageLinkResponse{PageUrl: link.PageURL, HeadSha: link.HeadSHA, PublishedAt: timestamppb.New(link.PublishedAt)}), nil
}

func (s *Server) recordProofPageLink(ctx context.Context, repo *domain.Repo, msg *pb.UploadEvidenceRequest, pageURL string) {
	if s.proofPageLinks == nil {
		return
	}
	link := domain.ProofPageLink{RepoID: repo.ID, PRNumber: int(msg.PrNumber), HeadSHA: msg.HeadSha, PageURL: pageURL}
	if err := s.proofPageLinks.Upsert(ctx, link); err != nil {
		s.logger.Warn().Err(err).Str("repo_id", repo.ID).Int32("pr_number", msg.PrNumber).Msg("record hosted proof page link failed")
	}
}
