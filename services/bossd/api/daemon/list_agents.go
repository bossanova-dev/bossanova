package server

import (
	"context"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
)

// ListAgents returns the names + GetInfo metadata of every AgentRunner
// plugin currently wired into the daemon. The boss TUI uses this to
// drive the agent picker in `boss session new` and to surface plugin
// versions in /diagnose. A plugin whose GetInfo errors is included with
// only Name populated rather than dropped silently — operators see the
// failure and can still pick the plugin.
//
// Sourced from s.agentClients (the same registry the orchestrator and
// status poller use) rather than the plugin host, so a future test can
// inject fakes without spinning up a real go-plugin subprocess. Returns
// agents in lexicographic order so callers don't see jitter run-to-run.
func (s *Server) ListAgents(ctx context.Context, _ *connect.Request[pb.ListAgentsRequest]) (*connect.Response[pb.ListAgentsResponse], error) {
	out := &pb.ListAgentsResponse{}
	for _, name := range s.agentClients.Names() {
		client, ok := s.agentClients.Lookup(name)
		if !ok {
			continue // removed since Names
		}
		info, err := client.GetInfo(ctx)
		if err != nil || info == nil {
			s.logger.Warn().Err(err).Str("agent", name).Msg("ListAgents: GetInfo failed; including bare name only")
			out.Agents = append(out.Agents, &pb.AgentInfo{Name: name})
			continue
		}
		out.Agents = append(out.Agents, &pb.AgentInfo{
			Name:         info.GetName(),
			Version:      info.GetVersion(),
			UserSettings: info.GetUserSettings(),
		})
	}
	return connect.NewResponse(out), nil
}
