package server

import (
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// AuthNotifier is the narrow interface the NotifyAuthChange RPC
// delegates to. Under the legacy heartbeat Manager this was the full
// upstream.Manager; under the new StreamClient wiring it's satisfied by
// a small adapter in cmd/main.go that toggles the stream's
// reconnect-with-new-token path. Defined here rather than in the
// upstream package so the server doesn't need to import upstream just
// to depend on this one interface.
type AuthNotifier interface {
	NotifyLogin(ctx context.Context, repoIDs []string) (LoginVerdict, error)
	// NotifyLogout signs out and reports whether the session token it held is
	// still usable because it could not be revoked.
	NotifyLogout(ctx context.Context) (hasUnrevokedSessionToken bool)
	// TakeFreePlace connects this machine in place of the one that holds the
	// free plan's place. It answers ErrNotSignedIn when signed out.
	TakeFreePlace(ctx context.Context) error
}

// ErrNotSignedIn means a cloud request needs a login first.
var ErrNotSignedIn = errors.New("this machine is not signed in to Bossanova")

func (s *Server) NotifyAuthChange(ctx context.Context, req *connect.Request[pb.NotifyAuthChangeRequest]) (*connect.Response[pb.NotifyAuthChangeResponse], error) {
	action := req.Msg.Action
	if action != "login" && action != "logout" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("action must be \"login\" or \"logout\""))
	}

	if s.authNotifier == nil {
		// No orchestrator configured — nothing to do.
		return connect.NewResponse(&pb.NotifyAuthChangeResponse{}), nil
	}

	switch action {
	case "login":
		repos, err := s.repos.List(ctx)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("list repos: %w", err))
		}
		repoIDs := make([]string, len(repos))
		for i, r := range repos {
			repoIDs[i] = r.ID
		}
		verdict, err := s.authNotifier.NotifyLogin(ctx, repoIDs)
		if err != nil {
			s.logger.Warn().Err(err).Msg("upstream connect after login failed")
			// Non-fatal for the RPC: the daemon still works in local mode, and
			// the caller is `boss login`, which must not fail because a
			// separate process is unhappy. The failure is no longer silent
			// though — it rides back in the verdict below so the operator's
			// terminal can say so.
		}
		return connect.NewResponse(loginVerdictToProto(verdict)), nil
	}

	// Logout evaluated no credentials, so it has no verdict to report.
	return connect.NewResponse(&pb.NotifyAuthChangeResponse{
		HasUnrevokedSessionToken: s.authNotifier.NotifyLogout(ctx),
	}), nil
}

// TakeFreePlace connects this machine to the cloud in place of the one that
// holds the free plan's place.
func (s *Server) TakeFreePlace(ctx context.Context, _ *connect.Request[pb.TakeFreePlaceRequest]) (*connect.Response[pb.TakeFreePlaceResponse], error) {
	if s.authNotifier == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, ErrNotSignedIn)
	}
	err := s.authNotifier.TakeFreePlace(ctx)
	if errors.Is(err, ErrNotSignedIn) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not take the free plan's place")
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("bossanova could not be reached; try again"))
	}
	return connect.NewResponse(&pb.TakeFreePlaceResponse{}), nil
}
