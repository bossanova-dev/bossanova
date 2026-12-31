package server

import (
	"context"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/recurser/bossalib/attention"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
)

const (
	// builderQuiet is how long the chat that opened a pull request must have been
	// quiet before its work there counts as finished. An agent often stops between
	// two steps, such as while the checks run.
	builderQuiet = 10 * time.Minute
	// builderReadFor is how long one read of a transcript's end is used.
	builderReadFor = time.Minute
)

// builderReads remembers when chats last wrote something, for those the pane
// says nothing about: right after a restart, or once they stopped.
type builderReads struct {
	mu    sync.Mutex
	reads map[string]builderRead
}

type builderRead struct{ wroteAt, readAt time.Time }

// IsPRBuilding reports whether the chat that opened the pull request sess looks
// after has not finished with it.
func (s *Server) IsPRBuilding(ctx context.Context, sess *models.Session) bool {
	b := s.prBuilder(ctx, sess)
	return b != nil && b.FinishedAt == nil
}

// prBuilder is nil when no chat here opened the pull request, or it is gone.
func (s *Server) prBuilder(ctx context.Context, row *models.Session) *pb.PRBuilder {
	if !row.IsOpenedOutside || row.BuilderAgentSessionID == "" || s.agentChats == nil {
		return nil
	}
	chat, err := s.agentChats.GetByAgentSessionID(ctx, row.BuilderAgentSessionID)
	if err != nil || chat == nil {
		return nil
	}
	sess, err := s.sessions.Get(ctx, chat.SessionID)
	if err != nil || sess == nil || sess.ArchivedAt != nil {
		return nil
	}
	b := &pb.PRBuilder{
		SessionId: sess.ID, AgentSessionId: chat.AgentSessionID,
		SessionTitle: protoString(sess.Title), ChatTitle: protoString(chat.Title),
	}
	if at := s.chatFinishedAt(ctx, sess, chat); !at.IsZero() {
		b.FinishedAt = timestamppb.New(at)
	}
	return b
}

// chatFinishedAt is when the chat last did something; zero while it works, asks,
// is out of usage or has only just gone quiet.
func (s *Server) chatFinishedAt(ctx context.Context, sess *models.Session, chat *domain.AgentChat) time.Time {
	if s.chatStatus != nil {
		if e := s.chatStatus.Get(chat.AgentSessionID); e != nil {
			// One that waits for a callback counts as quiet: it may wait for this
			// very pull request to be merged.
			switch st, _ := status.PromoteWaiting(e.Status, s.chatStatus.Waiting(chat.AgentSessionID)); st {
			case pb.ChatStatus_CHAT_STATUS_WORKING, pb.ChatStatus_CHAT_STATUS_QUESTION, pb.ChatStatus_CHAT_STATUS_LIMITED:
				return time.Time{}
			default:
			}
		}
	}
	at := s.chatLastActive(ctx, sess, chat)
	if time.Since(at) < builderQuiet {
		return time.Time{}
	}
	return at
}

// chatLastActive is when the chat last did something, whatever it does now.
func (s *Server) chatLastActive(ctx context.Context, sess *models.Session, chat *domain.AgentChat) time.Time {
	var at time.Time
	isSeeded := false
	if s.chatStatus != nil {
		_, at, isSeeded = s.chatStatus.Liveness(chat.AgentSessionID)
	}
	if at.IsZero() || isSeeded {
		at = s.chatWroteAt(ctx, sess, chat)
	}
	return at
}

func (s *Server) chatWroteAt(ctx context.Context, sess *models.Session, chat *domain.AgentChat) time.Time {
	c := &s.builderReads
	c.mu.Lock()
	defer c.mu.Unlock()
	if last, ok := c.reads[chat.AgentSessionID]; ok && time.Since(last.readAt) < builderReadFor {
		return last.wroteAt
	}
	readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	at := s.questionAskedAt(readCtx, sess, []*domain.AgentChat{chat}, chat.AgentSessionID)
	if at.IsZero() {
		at = chat.CreatedAt
	}
	if c.reads == nil {
		c.reads = make(map[string]builderRead)
	}
	c.reads[chat.AgentSessionID] = builderRead{at, time.Now()}
	return at
}

// hydratePRBuilder says which chat opened the pull request, and has the session
// read as in progress until that chat has finished or the pull request is over.
//
// No dated apiversion bump, and why: has_active_chat and attention keep their
// meaning, work going on, and a down-convert could only bring back "ready to
// merge" for a pull request an agent still changes. See
// docs/structure/contracts.md#skipping-a-bump-justify-it-in-the-diff.
func (s *Server) hydratePRBuilder(ctx context.Context, p *pb.Session, row *models.Session, in *attention.Input) {
	p.PrBuilder = s.prBuilder(ctx, row)
	if p.PrBuilder == nil {
		return
	}
	in.HasBuilder = true
	isOver := in.PRState == attention.PRStateMerged || in.PRState == attention.PRStateClosed
	if p.PrBuilder.FinishedAt == nil && !isOver {
		p.HasActiveChat = true
		in.ChatStatus, in.ChatAtWork = pb.ChatStatus_CHAT_STATUS_WORKING, true
	}
}
