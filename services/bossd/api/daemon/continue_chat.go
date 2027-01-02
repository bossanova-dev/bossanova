package server

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/session"
)

const (
	// spareWeek is how much of its week an agent must have left to be given an
	// unattended run nobody can move back.
	spareWeek = 0.1
	// maxAutomaticHandovers stops a run from going round and round.
	maxAutomaticHandovers = 3
)

// changedFileReader lists what a branch has changed.
type changedFileReader interface {
	ChangedFiles(ctx context.Context, worktreePath, branch, base string) (changed, uncommitted []string, err error)
}

// chatHandoverReader lists a chat's handovers, oldest first.
type chatHandoverReader interface {
	List(ctx context.Context, chatID string) ([]domain.ChatHandover, error)
}

// handoverState lets another agent go on with a chat.
type handoverState struct {
	chatHandovers chatHandoverReader
	// earlierTurns holds a turnsOf for each handover; see sendersBefore.
	earlierTurns sync.Map
	changedFiles changedFileReader
	agentOptions agentOptionCache
	limitWaits   limitWaitStore
	// goOnAfterLimit replaces restartAfterLimit in tests.
	goOnAfterLimit func(context.Context, domain.ChatLimitWait) error
}

// SetChatHandovers turns on continuing a chat with another agent. Call it before
// serving.
func (s *Server) SetChatHandovers(handovers chatHandoverReader, files changedFileReader, waits limitWaitStore) {
	s.chatHandovers, s.changedFiles, s.limitWaits = handovers, files, waits
}

// continueChatOnRequest hands a chat to the agent somebody chose.
func (s *Server) continueChatOnRequest(ctx context.Context, msg *pb.SwitchSessionAgentAccountRequest, agentSessionID string) (*connect.Response[pb.SwitchSessionAgentAccountResponse], error) {
	agentName := strings.TrimSpace(msg.GetContinueWithAgent())
	if _, isLoaded := s.agentClients.Lookup(agentName); !isLoaded {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("agent %q is not set up on this computer", agentName))
	}
	chat, err := s.agentChats.GetByAgentSessionID(ctx, agentSessionID)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("get chat: %w", err))
	}
	if agentName == accountAgentName(chat.AgentName) {
		return s.waitForLimit(ctx, chat)
	}
	var requested *string
	if msg.GetAccountId() != "" {
		requested = &msg.AccountId
	}
	accountID, err := s.resolveSessionAccount(ctx, requested, agentName, "")
	if err != nil {
		return nil, err
	}
	params := session.ContinueChatParams{
		SessionID: msg.GetSessionId(), AgentSessionID: agentSessionID,
		AgentName: agentName, AccountID: accountID, Force: msg.GetForce(),
	}
	if err := s.continueChat(ctx, params); err != nil {
		return nil, err
	}
	name := agentTitle(agentName)
	return connect.NewResponse(&pb.SwitchSessionAgentAccountResponse{TargetLabel: name, NoticeText: name + " took over"}), nil
}

func (s *Server) continueChat(ctx context.Context, params session.ContinueChatParams) error {
	isAtRest := s.isChatAtRest(params.AgentSessionID)
	params.Brief = func(ctx context.Context) (string, []domain.HandoverFact) {
		return s.briefing(ctx, params, isAtRest)
	}
	_, err := s.replacePane(ctx, params.SessionID, params.AgentSessionID, func(ctx context.Context) (session.SwitchAgentAccountResult, error) {
		return session.SwitchAgentAccountResult{}, s.lifecycle.ContinueChat(ctx, params)
	})
	if err == nil {
		if waitErr := s.limitWaits.Delete(ctx, params.AgentSessionID); waitErr != nil {
			s.logger.Warn().Err(waitErr).Str("agent_session_id", params.AgentSessionID).Msg("continue chat: forget the wait for a limit failed")
		}
	}
	return err
}

// isChatAtRest reports whether the chat's agent had finished its turn, so there
// is nothing to carry on with until somebody writes.
func (s *Server) isChatAtRest(agentSessionID string) bool {
	if s.chatStatus == nil {
		return false
	}
	entry := s.chatStatus.Get(agentSessionID)
	return entry != nil && (entry.Status == pb.ChatStatus_CHAT_STATUS_IDLE || entry.Status == pb.ChatStatus_CHAT_STATUS_STOPPED)
}

// ContinueAtLimit hands an unattended run whose agent is at its limit to the
// agent with the most left of its week, and reports whether one took it. A chat
// a person uses is left alone: there the apps offer it.
func (s *Server) ContinueAtLimit(ctx context.Context, sessionID, agentSessionID string) bool {
	log := s.logger.With().Str("session", sessionID).Str("agent_session_id", agentSessionID).Logger()
	if s.chatHandovers == nil {
		return false
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil || !session.IsUnattendedSession(sess) {
		return false
	}
	chat, err := s.agentChats.GetByAgentSessionID(ctx, agentSessionID)
	if err != nil || chat.Role != domain.AgentChatRoleBuild {
		return false
	}
	past, err := s.chatHandovers.List(ctx, chat.ID)
	if err != nil || len(past) >= maxAutomaticHandovers {
		return false
	}
	options, _ := s.agentsFor(ctx, chat)
	best := mostSpare(options)
	if best == nil {
		log.Info().Msg("agent at its limit: no other agent has enough left")
		return false
	}
	accountID, err := s.resolveSessionAccount(ctx, nil, best.GetAgentName(), "")
	if err == nil {
		err = s.continueChat(ctx, session.ContinueChatParams{
			SessionID: sessionID, AgentSessionID: agentSessionID,
			AgentName: best.GetAgentName(), AccountID: accountID, IsAutomatic: true,
		})
	}
	if err != nil {
		log.Warn().Err(err).Str("agent", best.GetAgentName()).Msg("agent at its limit: another agent could not take over")
		return false
	}
	log.Info().Str("agent", best.GetAgentName()).Msg("agent at its limit: another agent took over")
	return true
}

// mostSpare is the agent known to have the most left of its week, nil when none
// has enough to spare.
func mostSpare(options []*pb.ChatAgentOption) *pb.ChatAgentOption {
	var best *pb.ChatAgentOption
	for _, option := range options {
		if option.WeeklyLeft != nil && option.GetWeeklyLeft() >= spareWeek && (best == nil || option.GetWeeklyLeft() > best.GetWeeklyLeft()) {
			best = option
		}
	}
	return best
}

// agentOptionsFor is how long what every account has left is taken as read. A
// waiting transcript read asks several times a second.
const agentOptionsFor = 10 * time.Second
