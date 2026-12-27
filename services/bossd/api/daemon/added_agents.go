package server

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/acpagents"
)

var errAddedAgentsNotWired = connect.NewError(connect.CodeUnimplemented, errors.New("this daemon cannot add agents"))

// ListAddableAgents implements DaemonService.ListAddableAgents.
func (s *Server) ListAddableAgents(ctx context.Context, _ *connect.Request[pb.ListAddableAgentsRequest]) (*connect.Response[pb.ListAddableAgentsResponse], error) {
	if s.addedAgents == nil {
		return nil, errAddedAgentsNotWired
	}
	items, err := s.addedAgents.Items(ctx)
	if err != nil {
		return nil, s.addedAgentError(err)
	}
	out := &pb.ListAddableAgentsResponse{Agents: make([]*pb.AddableAgent, 0, len(items))}
	for _, i := range items {
		out.Agents = append(out.Agents, &pb.AddableAgent{
			Name: i.Name, DisplayName: i.DisplayName, Description: i.Description, Version: i.Version,
			State: installStateToProto(i.State), DownloadPercent: clampInt32(i.Percent), Failure: i.Failure,
		})
	}
	return connect.NewResponse(out), nil
}

// SaveAgent implements DaemonService.SaveAgent.
func (s *Server) SaveAgent(ctx context.Context, req *connect.Request[pb.SaveAgentRequest]) (*connect.Response[pb.SaveAgentResponse], error) {
	if s.addedAgents == nil {
		return nil, errAddedAgentsNotWired
	}
	name, state, err := s.addedAgents.Save(ctx, acpagents.Request{
		Name: req.Msg.GetName(), FromRegistry: req.Msg.GetIsFromRegistry(), Command: req.Msg.GetCommand(),
		VariableName: req.Msg.GetVariableName(), VariableValue: req.Msg.GetVariableValue(),
	})
	if err != nil {
		return nil, s.addedAgentError(err)
	}
	return connect.NewResponse(&pb.SaveAgentResponse{Name: name, State: installStateToProto(state)}), nil
}

// RemoveAgent implements DaemonService.RemoveAgent.
func (s *Server) RemoveAgent(ctx context.Context, req *connect.Request[pb.RemoveAgentRequest]) (*connect.Response[pb.RemoveAgentResponse], error) {
	if s.addedAgents == nil {
		return nil, errAddedAgentsNotWired
	}
	if err := s.addedAgents.Remove(ctx, req.Msg.GetName(), s.fallbackAgent); err != nil {
		return nil, s.addedAgentError(err)
	}
	return connect.NewResponse(&pb.RemoveAgentResponse{}), nil
}

// fallbackAgent is the default once removed, the added agent that was it, is gone.
func (s *Server) fallbackAgent(removed string) string {
	names := slices.DeleteFunc(s.loadedAgentNames(), func(name string) bool { return name == removed })
	if len(names) == 0 || slices.Contains(names, defaultFallbackAgent) {
		return defaultFallbackAgent
	}
	return names[0]
}

const defaultFallbackAgent = "claude"

// addedAgentError passes on words meant for the person, and only logs the rest,
// which can hold a path.
func (s *Server) addedAgentError(err error) error {
	var refusal *acpagents.Refusal
	if errors.As(err, &refusal) {
		return connect.NewError(connect.CodeFailedPrecondition, refusal)
	}
	s.logger.Error().Err(err).Msg("an added agent could not be changed")
	return connect.NewError(connect.CodeInternal, errors.New("the change couldn’t be saved; the machine’s log says why"))
}

func installStateToProto(state acpagents.State) pb.AgentInstallState {
	switch state {
	case acpagents.Available:
		return pb.AgentInstallState_AGENT_INSTALL_STATE_AVAILABLE
	case acpagents.Installing:
		return pb.AgentInstallState_AGENT_INSTALL_STATE_INSTALLING
	case acpagents.Added:
		return pb.AgentInstallState_AGENT_INSTALL_STATE_ADDED
	case acpagents.Failed:
		return pb.AgentInstallState_AGENT_INSTALL_STATE_FAILED
	case acpagents.CommandOnly:
		return pb.AgentInstallState_AGENT_INSTALL_STATE_COMMAND_ONLY
	}
	return pb.AgentInstallState_AGENT_INSTALL_STATE_UNSPECIFIED
}
