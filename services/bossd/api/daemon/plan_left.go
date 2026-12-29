package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/planleft"
)

// PlanLeft offers planned tickets for the part of a weekly limit that would
// expire.
type PlanLeft interface {
	Offer(accountID string) (planleft.Offer, bool)
	Answer(ctx context.Context, accountID string, chosen func(domain.PlanLeftTicket) bool) error
}

// SetPlanLeft is called before the server serves anything.
func (s *Server) SetPlanLeft(left PlanLeft) { s.planLeft = left }

var planLeftStates = map[domain.PlanLeftTicketState]pb.PlanLeftTicketState{
	domain.PlanLeftFits:     pb.PlanLeftTicketState_PLAN_LEFT_TICKET_STATE_FITS,
	domain.PlanLeftTooBig:   pb.PlanLeftTicketState_PLAN_LEFT_TICKET_STATE_TOO_BIG,
	domain.PlanLeftWaiting:  pb.PlanLeftTicketState_PLAN_LEFT_TICKET_STATE_WAITING,
	domain.PlanLeftBuilding: pb.PlanLeftTicketState_PLAN_LEFT_TICKET_STATE_BUILDING,
	domain.PlanLeftPaused:   pb.PlanLeftTicketState_PLAN_LEFT_TICKET_STATE_PAUSED,
	domain.PlanLeftBuilt:    pb.PlanLeftTicketState_PLAN_LEFT_TICKET_STATE_BUILT,
	domain.PlanLeftFailed:   pb.PlanLeftTicketState_PLAN_LEFT_TICKET_STATE_FAILED,
}

func (s *Server) planLeftProto(accountID string) *pb.PlanLeft {
	if s.planLeft == nil {
		return nil
	}
	offer, ok := s.planLeft.Offer(accountID)
	if !ok {
		return nil
	}
	out := &pb.PlanLeft{
		ResetsAt: timestamppb.New(offer.ResetsAt), UsedShare: offer.Used, KeptShare: offer.Kept, IsAccepted: offer.IsAccepted,
	}
	for _, ticket := range offer.Tickets {
		out.Tickets = append(out.Tickets, &pb.PlanLeftTicket{
			TicketId: ticket.ID, RepoId: ticket.RepoID, RepoName: ticket.RepoName, Title: ticket.Title, Url: ticket.URL,
			Share: ticket.Share, State: planLeftStates[ticket.State], SessionId: ticket.SessionID,
		})
	}
	return out
}

// answerPlanLeft passes the person's answer on; nil is an update without one.
func (s *Server) answerPlanLeft(ctx context.Context, accountID string, answer *pb.PlanLeftAnswer) error {
	if answer == nil {
		return nil
	}
	if s.planLeft == nil {
		return connect.NewError(connect.CodeFailedPrecondition, planleft.ErrNoOffer)
	}
	err := s.planLeft.Answer(ctx, accountID, func(ticket domain.PlanLeftTicket) bool {
		return slices.ContainsFunc(answer.GetTickets(), func(ref *pb.PlanLeftTicketRef) bool {
			return ref.GetTicketId() == ticket.ID && ref.GetRepoId() == ticket.RepoID
		})
	})
	if errors.Is(err, planleft.ErrNoOffer) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	if err != nil {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("answer what is left of the plan: %w", err))
	}
	return nil
}

// CountWaitingPRs returns how many pull requests wait for the person.
func (s *Server) CountWaitingPRs(ctx context.Context) (int, error) {
	repos, err := s.repos.List(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, repo := range repos {
		sessions, err := s.sessions.ListActive(ctx, repo.ID)
		if err != nil {
			return 0, err
		}
		for _, sess := range sessions {
			if sess.PRNumber == nil {
				continue
			}
			got, err := s.GetSession(ctx, connect.NewRequest(&pb.GetSessionRequest{Id: sess.ID}))
			if err != nil {
				continue // it went away
			}
			switch got.Msg.GetSession().GetAttention().GetKind() {
			case pb.AttentionKind_ATTENTION_KIND_FIX, pb.AttentionKind_ATTENTION_KIND_QUESTION,
				pb.AttentionKind_ATTENTION_KIND_REVIEW, pb.AttentionKind_ATTENTION_KIND_MERGE:
				count++
			default:
			}
		}
	}
	return count, nil
}

// PauseSessionUntil stops the session's working agents, which go on by
// themselves at until.
func (s *Server) PauseSessionUntil(ctx context.Context, sessionID string, until time.Time) error {
	chats, err := s.agentChats.ListBySession(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("list the chats to pause: %w", err)
	}
	for _, chat := range chats {
		entry := s.chatStatus.Get(chat.AgentSessionID)
		if entry == nil || entry.Status != pb.ChatStatus_CHAT_STATUS_WORKING {
			continue
		}
		// Noted first, so that an agent that was stopped always goes on.
		if err := s.limitWaits.Upsert(ctx, domain.ChatLimitWait{AgentSessionID: chat.AgentSessionID, SessionID: sessionID, ResumeAt: until}); err != nil {
			return err
		}
		if err := s.StopChat(ctx, &pb.StopChatCommand{SessionId: sessionID, AgentSessionId: chat.AgentSessionID}); err != nil {
			return errors.Join(err, s.limitWaits.Delete(ctx, chat.AgentSessionID))
		}
	}
	return nil
}

// ReadAgentAccountLimit reads an account's limits from its provider.
func (s *Server) ReadAgentAccountLimit(ctx context.Context, accountID string) error {
	if s.usageProbe == nil {
		return errors.New("limits cannot be read here")
	}
	return s.usageProbe.RecordUsageProbe(ctx, accountID)
}
