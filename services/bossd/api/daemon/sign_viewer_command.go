package server

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	core "github.com/recurser/bossalib/contract/cloud/deviceroster"
	"github.com/recurser/bossalib/contract/cloud/devicesig"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
	"github.com/recurser/bossd/internal/deviceroster"
	"github.com/recurser/bossd/internal/streamseal"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type ViewerCommandSigner interface {
	SignViewerStatement(ctx context.Context, build func(deviceID string) ([]byte, error)) (statement, signature []byte, err error)
}

type RosterSigner interface {
	OrganizationRosterSigner
	ViewerCommandSigner
}

func (s *Server) SignViewerCommand(
	ctx context.Context,
	req *connect.Request[pb.SignViewerCommandRequest],
) (*connect.Response[pb.SignViewerCommandResponse], error) {
	daemonID := req.Msg.GetDaemonId()
	if strings.TrimSpace(daemonID) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("daemon_id is required"))
	}
	rawCmd := req.Msg.GetCommand()
	if len(rawCmd) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("command is required"))
	}
	cmd := &pb.OrchestratorCommand{}
	if err := proto.Unmarshal(rawCmd, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid orchestrator command"))
	}
	if cmd.Cmd == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("command arm is required"))
	}
	cmd.CommandId = ""
	cmd.ViewerSignature = nil
	if err := s.checkViewerCommandOrigin(req.Msg.GetCloudOrigin()); err != nil {
		return nil, err
	}

	if s.rosterSigner == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("device roster signing unavailable"))
	}
	statement, signature, err := s.rosterSigner.SignViewerStatement(ctx, func(deviceID string) ([]byte, error) {
		nonce := make([]byte, streamseal.ViewerCommandNonceSize)
		if _, err := rand.Read(nonce); err != nil {
			return nil, fmt.Errorf("create viewer command nonce: %w", err)
		}
		return proto.Marshal(&pb.ViewerCommandStatement{
			DaemonId:       daemonID,
			ViewerDeviceId: deviceID,
			Nonce:          nonce,
			IssuedAt:       timestamppb.New(time.Now().UTC()),
			Command:        cmd,
		})
	})
	if err != nil {
		if errors.Is(err, deviceroster.ErrNotMember) || errors.Is(err, core.ErrWrongUserScope) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		return nil, deviceError(err)
	}
	return connect.NewResponse(&pb.SignViewerCommandResponse{
		Statement: statement,
		Signature: signature,
	}), nil
}

// checkViewerCommandOrigin binds viewer signing to the daemon's configured
// cloud, as SignCloudRequest does, so a CLI pointed at another origin never
// receives a signature that origin could replay.
func (s *Server) checkViewerCommandOrigin(requested string) error {
	origin, err := devicesig.CanonicalOrigin(requested)
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("cloud_origin is required"))
	}
	if s.cloudRequestSigner == nil {
		return connect.NewError(connect.CodeUnavailable, errors.New("cloud request signing is not configured"))
	}
	if origin == s.cloudRequestSigner.origin {
		return nil
	}
	refusal := connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("this daemon signs viewer commands only for %s", s.cloudRequestSigner.origin))
	if detail, detailErr := connect.NewErrorDetail(&errdetails.ErrorInfo{
		Reason: daemoncaps.ViewerCommandOriginMismatchReason,
		Domain: daemoncaps.ErrorInfoDomain,
	}); detailErr == nil {
		refusal.AddDetail(detail)
	}
	return refusal
}
