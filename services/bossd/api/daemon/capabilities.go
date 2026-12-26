package server

import (
	"context"
	"slices"

	"connectrpc.com/connect"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/kit/daemoncaps"
)

var daemonCapabilities = []string{daemoncaps.MergeExpectedHeadSHA, daemoncaps.CreateSessionPolicyRef, daemoncaps.SealedCommandBodies, daemoncaps.SealedUserCommands, daemoncaps.AgentAccountUpstreamProfile, daemoncaps.AgentAccountUpstreamPool, daemoncaps.SessionPools, daemoncaps.CronTargetChat}

// GetDaemonCapabilities advertises optional request features this bossd honours.
// This is a local daemon RPC, outside the versioned orchestrator surface.
func (s *Server) GetDaemonCapabilities(context.Context, *connect.Request[pb.GetDaemonCapabilitiesRequest]) (*connect.Response[pb.GetDaemonCapabilitiesResponse], error) {
	return connect.NewResponse(&pb.GetDaemonCapabilitiesResponse{Capabilities: slices.Clone(daemonCapabilities)}), nil
}
