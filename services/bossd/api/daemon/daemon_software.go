package server

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/software"
)

var errSoftwareNotWired = connect.NewError(connect.CodeUnimplemented, errors.New("this daemon cannot update itself"))

// GetDaemonSoftware implements DaemonService.GetDaemonSoftware.
func (s *Server) GetDaemonSoftware(ctx context.Context, _ *connect.Request[pb.GetDaemonSoftwareRequest]) (*connect.Response[pb.GetDaemonSoftwareResponse], error) {
	if s.software == nil {
		return nil, errSoftwareNotWired
	}
	return connect.NewResponse(&pb.GetDaemonSoftwareResponse{Software: softwareToProto(s.software.Status(ctx))}), nil
}

// UpdateDaemonSoftware implements DaemonService.UpdateDaemonSoftware.
func (s *Server) UpdateDaemonSoftware(ctx context.Context, _ *connect.Request[pb.UpdateDaemonSoftwareRequest]) (*connect.Response[pb.UpdateDaemonSoftwareResponse], error) {
	if s.software == nil {
		return nil, errSoftwareNotWired
	}
	status, err := s.software.Update(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewResponse(&pb.UpdateDaemonSoftwareResponse{Software: softwareToProto(status)}), nil
}

// RestartDaemon implements DaemonService.RestartDaemon.
func (s *Server) RestartDaemon(ctx context.Context, _ *connect.Request[pb.RestartDaemonRequest]) (*connect.Response[pb.RestartDaemonResponse], error) {
	if s.software == nil {
		return nil, errSoftwareNotWired
	}
	status, err := s.software.Restart(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewResponse(&pb.RestartDaemonResponse{Software: softwareToProto(status)}), nil
}

func softwareToProto(s software.Status) *pb.DaemonSoftware {
	return &pb.DaemonSoftware{
		Version: s.Version, LatestVersion: s.Latest, State: softwareStates[s.State],
		InterruptedRunCount: clampInt32(s.InterruptedRuns), Failure: s.Failure,
	}
}

var softwareStates = map[software.State]pb.DaemonSoftwareState{
	software.Unknown:          pb.DaemonSoftwareState_DAEMON_SOFTWARE_STATE_UNSPECIFIED,
	software.Current:          pb.DaemonSoftwareState_DAEMON_SOFTWARE_STATE_CURRENT,
	software.UpdateAvailable:  pb.DaemonSoftwareState_DAEMON_SOFTWARE_STATE_UPDATE_AVAILABLE,
	software.Updating:         pb.DaemonSoftwareState_DAEMON_SOFTWARE_STATE_UPDATING,
	software.Restarting:       pb.DaemonSoftwareState_DAEMON_SOFTWARE_STATE_RESTARTING,
	software.Failed:           pb.DaemonSoftwareState_DAEMON_SOFTWARE_STATE_FAILED,
	software.ManagedElsewhere: pb.DaemonSoftwareState_DAEMON_SOFTWARE_STATE_MANAGED_ELSEWHERE,
}
