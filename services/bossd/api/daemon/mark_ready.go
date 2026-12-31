package server

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

// MarkDraftReady takes the session's draft PR out of draft on GitHub. The
// next poll reads the change, and its review starts from there.
func (s *Server) MarkDraftReady(ctx context.Context, req *connect.Request[pb.MarkDraftReadyRequest]) (*connect.Response[pb.MarkDraftReadyResponse], error) {
	id := strings.TrimSpace(req.Msg.GetSessionId())
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("session_id is required"))
	}
	row, err := s.sessions.Get(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("session %s not found", id))
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("read session: %w", err))
	}
	if row.PRNumber == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the session has no pull request"))
	}
	repo, err := s.repos.Get(ctx, row.RepoID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("read repository: %w", err))
	}
	if err := s.provider.MarkReadyForReview(ctx, repo.OriginURL, *row.PRNumber); err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("mark the pull request ready: %w", err))
	}
	s.logger.Info().Str("session", id).Int("pr", *row.PRNumber).Msg("operator marked the pull request ready")
	return connect.NewResponse(&pb.MarkDraftReadyResponse{}), nil
}
