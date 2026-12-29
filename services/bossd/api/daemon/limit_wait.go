package server

import (
	"context"
	"errors"
	"slices"
	"time"

	"connectrpc.com/connect"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

const (
	// limitSlack is how long after its end a limit is taken to be over.
	limitSlack = time.Minute
	limitEnded = "Your usage limit has ended. Go on from where you stopped."
)

// limitWaitStore keeps the chats that go on once their usage limit ends.
type limitWaitStore interface {
	Upsert(ctx context.Context, w domain.ChatLimitWait) error
	List(ctx context.Context) ([]domain.ChatLimitWait, error)
	Delete(ctx context.Context, agentSessionID string) error
}

// waitForLimit lets a chat at its limit go on by itself once the limit ends.
func (s *Server) waitForLimit(ctx context.Context, chat *domain.AgentChat) (*connect.Response[pb.SwitchSessionAgentAccountResponse], error) {
	name := agentTitle(accountAgentName(chat.AgentName))
	_, limit := s.agentsFor(ctx, chat)
	if limit.GetResetsAt() == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New(name+" is not at a limit that ends at a known time"))
	}
	if err := s.limitWaits.Upsert(ctx, domain.ChatLimitWait{
		AgentSessionID: chat.AgentSessionID, SessionID: chat.SessionID, ResumeAt: limit.GetResetsAt().AsTime(),
	}); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&pb.SwitchSessionAgentAccountResponse{TargetLabel: name, NoticeText: name + " goes on by itself when its limit ends"}), nil
}

func (s *Server) isWaitingForLimit(ctx context.Context, agentSessionID string) bool {
	waits, err := s.limitWaits.List(ctx)
	if err != nil {
		s.logger.Warn().Err(err).Msg("read chats that wait for a limit failed")
	}
	return slices.ContainsFunc(waits, func(w domain.ChatLimitWait) bool { return w.AgentSessionID == agentSessionID })
}

// GoOnAfterLimits starts the chats whose usage limit has ended, and reports how
// many did. The waits are stored, so one that ended while the daemon was down
// is found at its next start.
func (s *Server) GoOnAfterLimits(ctx context.Context, now time.Time) int {
	if s.limitWaits == nil {
		return 0
	}
	waits, err := s.limitWaits.List(ctx)
	if err != nil {
		s.logger.Warn().Err(err).Msg("read chats that wait for a limit failed")
		return 0
	}
	started := 0
	for _, w := range waits {
		if now.Before(w.ResumeAt.Add(limitSlack)) {
			break
		}
		// Taken off first: a chat that cannot start is not tried every minute.
		if err := s.limitWaits.Delete(ctx, w.AgentSessionID); err != nil {
			s.logger.Warn().Err(err).Str("agent_session_id", w.AgentSessionID).Msg("chat that waits for a limit could not be taken off the list")
			continue
		}
		if s.hasMovedOn(w.AgentSessionID) {
			continue
		}
		goOn := s.goOnAfterLimit
		if goOn == nil {
			goOn = s.restartAfterLimit
		}
		if err := goOn(ctx, w); err != nil {
			s.logger.Warn().Err(err).Str("agent_session_id", w.AgentSessionID).Msg("chat could not go on after its limit")
			continue
		}
		started++
	}
	return started
}

// hasMovedOn reports a chat somebody has used since it reached its limit. One
// with no status is asleep, as after a restart.
func (s *Server) hasMovedOn(agentSessionID string) bool {
	if s.chatStatus == nil {
		return false
	}
	entry := s.chatStatus.Get(agentSessionID)
	return entry != nil && entry.Status != pb.ChatStatus_CHAT_STATUS_LIMITED && entry.Status != pb.ChatStatus_CHAT_STATUS_STOPPED
}

// restartAfterLimit starts the chat's agent anew, since a terminal at its limit
// may show a menu that takes no words, on whichever account can run now.
func (s *Server) restartAfterLimit(ctx context.Context, w domain.ChatLimitWait) error {
	chat, err := s.agentChats.GetByAgentSessionID(ctx, w.AgentSessionID)
	if err != nil {
		return err
	}
	accountID, err := s.resolveSessionAccount(ctx, nil, accountAgentName(chat.AgentName), chat.Model)
	if err != nil {
		return err
	}
	if accountID != "" && accountID != derefAccountID(chat.AccountID) {
		// The switch tells the agent, which goes on by that.
		_, err := s.executeAccountSwitch(ctx, w.SessionID, w.AgentSessionID, accountID, true)
		return err
	}
	if err := s.StopChat(ctx, &pb.StopChatCommand{SessionId: w.SessionID, AgentSessionId: w.AgentSessionID}); err != nil {
		return err
	}
	if !s.typeToAgent(ctx, w.AgentSessionID, limitEnded) {
		return errors.New("the message to go on was not delivered")
	}
	return nil
}
