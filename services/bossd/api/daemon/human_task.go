package server

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

type humanTaskStore interface {
	Create(context.Context, domain.CreateHumanTaskParams) (task domain.HumanTask, isNew bool, err error)
	Get(ctx context.Context, id string) (domain.HumanTask, error)
	List(ctx context.Context, sessionID string, shouldIncludeClosed bool) ([]domain.HumanTask, error)
	MarkClosed(context.Context, domain.HumanTaskClose) (domain.HumanTask, error)
	UpdateAssignee(context.Context, domain.HumanTaskAssignment) (domain.HumanTask, error)
}

// SetHumanTasks turns human tasks on. Call it before the server handles requests.
func (s *Server) SetHumanTasks(store humanTaskStore) { s.humanTasks = store }

func humanTaskError(err error) error {
	code := connect.CodeInternal
	switch {
	case errors.Is(err, domain.ErrHumanTaskInvalid), errors.Is(err, domain.ErrNotTeamMember):
		code = connect.CodeInvalidArgument
	case errors.Is(err, domain.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, errors.New("no such task, or its chat is gone"))
	case errors.Is(err, domain.ErrHumanTaskClosed), errors.Is(err, domain.ErrTooManyHumanTasks):
		code = connect.CodeFailedPrecondition
	case errors.Is(err, domain.ErrHumanTaskAuthority), errors.Is(err, domain.ErrCloudTarget):
		code = connect.CodePermissionDenied
	case errors.Is(err, domain.ErrTeamUnavailable):
		code = connect.CodeUnavailable
	}
	return connect.NewError(code, err)
}

func (s *Server) requireHumanTasks() error {
	if s.humanTasks == nil {
		return connect.NewError(connect.CodeUnavailable, errors.New("human task store not configured"))
	}
	return nil
}

// CreateHumanTask records what a chat needs a person for. An agent chat asks as
// itself: the id it sends is not read.
func (s *Server) CreateHumanTask(ctx context.Context, req *connect.Request[pb.CreateHumanTaskRequest]) (*connect.Response[pb.CreateHumanTaskResponse], error) {
	if err := s.requireHumanTasks(); err != nil {
		return nil, err
	}
	msg := req.Msg
	chatID := strings.TrimSpace(msg.GetAgentSessionId())
	if caller, ok := callerFrom(ctx); ok && caller.Kind == domain.CallerAgentChat {
		chatID = caller.AgentSessionID
	}
	if chatID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("agent_session_id is required: name the chat that asks"))
	}
	if err := s.checkPRStillOpen(ctx, chatID, msg.GetTitle()); err != nil {
		return nil, humanTaskError(err)
	}
	assignee, err := s.humanTaskAssigneeForChat(ctx, chatID, msg.GetAssignee())
	if err != nil {
		return nil, err
	}
	task, isNew, err := s.humanTasks.Create(ctx, domain.CreateHumanTaskParams{
		AgentSessionID: chatID, Title: msg.GetTitle(), Body: msg.GetBody(), Options: msg.GetOptions(), IdempotencyKey: msg.GetIdempotencyKey(),
		Assignee: assignee,
	})
	if errors.Is(err, domain.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("chat not found: %s", chatID))
	}
	if err != nil {
		return nil, humanTaskError(err)
	}
	if isNew {
		s.humanTaskChanged(ctx, task, "human task created")
	}
	return connect.NewResponse(&pb.CreateHumanTaskResponse{HumanTask: humanTaskToProto(task)}), nil
}

// GetHumanTask returns one task, open or closed.
func (s *Server) GetHumanTask(ctx context.Context, req *connect.Request[pb.GetHumanTaskRequest]) (*connect.Response[pb.GetHumanTaskResponse], error) {
	if err := s.requireHumanTasks(); err != nil {
		return nil, err
	}
	task, err := s.humanTasks.Get(ctx, strings.TrimSpace(req.Msg.GetId()))
	if err != nil {
		return nil, humanTaskError(err)
	}
	return connect.NewResponse(&pb.GetHumanTaskResponse{HumanTask: humanTaskToProto(task)}), nil
}

// ListHumanTasks returns the machine's tasks, or one session's, oldest first.
func (s *Server) ListHumanTasks(ctx context.Context, req *connect.Request[pb.ListHumanTasksRequest]) (*connect.Response[pb.ListHumanTasksResponse], error) {
	if err := s.requireHumanTasks(); err != nil {
		return nil, err
	}
	tasks, err := s.humanTasks.List(ctx, strings.TrimSpace(req.Msg.GetSessionId()), req.Msg.GetShouldIncludeClosed())
	if err != nil {
		return nil, humanTaskError(err)
	}
	return connect.NewResponse(&pb.ListHumanTasksResponse{HumanTasks: humanTasksToProto(tasks)}), nil
}

// AnswerHumanTask stores an answer and queues it for the chat that asked.
func (s *Server) AnswerHumanTask(ctx context.Context, req *connect.Request[pb.AnswerHumanTaskRequest]) (*connect.Response[pb.AnswerHumanTaskResponse], error) {
	msg := req.Msg
	task, err := s.closeHumanTask(ctx, msg.GetId(), msg.GetAgentSessionId(), func(caller *domain.CallerPrincipal, task domain.HumanTask) (domain.HumanTaskClose, error) {
		return domain.AnswerHumanTask(caller, task, msg.GetAnswer(), msg.GetConfidenceReason())
	})
	if err != nil {
		return nil, err
	}
	s.recordPersonReply(ctx, task.SessionID, task.AnsweredBy)
	return connect.NewResponse(&pb.AnswerHumanTaskResponse{HumanTask: humanTaskToProto(task)}), nil
}

// CancelHumanTask ends a task without an answer.
func (s *Server) CancelHumanTask(ctx context.Context, req *connect.Request[pb.CancelHumanTaskRequest]) (*connect.Response[pb.CancelHumanTaskResponse], error) {
	task, err := s.closeHumanTask(ctx, req.Msg.GetId(), req.Msg.GetAgentSessionId(), domain.CancelHumanTask)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.CancelHumanTaskResponse{HumanTask: humanTaskToProto(task)}), nil
}

// humanTaskToChange reads a task the request may change, and who asks.
func (s *Server) humanTaskToChange(ctx context.Context, id string) (domain.HumanTask, *domain.CallerPrincipal, error) {
	if err := s.requireHumanTasks(); err != nil {
		return domain.HumanTask{}, nil, err
	}
	task, err := s.humanTasks.Get(ctx, strings.TrimSpace(id))
	if err != nil {
		return domain.HumanTask{}, nil, humanTaskError(err)
	}
	if !domain.CloudRepoAllowed(ctx, task.RepoID) {
		return domain.HumanTask{}, nil, humanTaskError(domain.ErrCloudTarget)
	}
	// A cloud command has no local principal: its signature was checked already.
	if p, ok := callerFrom(ctx); ok {
		return task, &p, nil
	}
	return task, nil, nil
}

func (s *Server) closeHumanTask(ctx context.Context, id, chatID string, decide func(*domain.CallerPrincipal, domain.HumanTask) (domain.HumanTaskClose, error)) (domain.HumanTask, error) {
	task, caller, err := s.humanTaskToChange(ctx, id)
	if err != nil {
		return domain.HumanTask{}, err
	}
	closing, err := decide(caller, task)
	if err != nil {
		return domain.HumanTask{}, humanTaskError(err)
	}
	closing.AgentSessionID, closing.IsFromCloud = chatID, domain.IsCloudCommand(ctx)
	task, err = s.humanTasks.MarkClosed(ctx, closing)
	if err != nil {
		return domain.HumanTask{}, humanTaskError(err)
	}
	if s.heldReplies.wake != nil {
		s.heldReplies.wake.Wake()
	}
	s.humanTaskChanged(ctx, task, "human task closed")
	return task, nil
}

// humanTaskChanged republishes the task's session, whose attention it changes.
// The change is stored, so a failure here only delays what clients see.
func (s *Server) humanTaskChanged(ctx context.Context, task domain.HumanTask, event string) {
	s.logger.Info().Str("human_task_id", task.ID).Str("session_id", task.SessionID).Str("agent_session_id", task.AgentSessionID).
		Str("state", string(task.State)).Str("answered_by", task.AnsweredBy).Str("assignee_user_id", task.Assignee.UserID).Msg(event)
	if s.onSessionUpdated == nil && s.onHumanTaskAsked == nil {
		return
	}
	sess, err := s.sessions.Get(ctx, task.SessionID)
	if err != nil {
		s.logger.Warn().Err(err).Str("session_id", task.SessionID).Msg("reload the session of a human task")
		return
	}
	updated := s.sessionProtoWithRepo(ctx, sess)
	switch {
	case task.State == domain.HumanTaskOpen && s.onHumanTaskAsked != nil:
		s.onHumanTaskAsked(ctx, updated, noticeHumanTask(task))
	case s.onSessionUpdated != nil:
		s.onSessionUpdated(ctx, updated)
	}
}

// openHumanTasks reads one session's open tasks. A failed read is logged and
// shows none, as any other attention fact that cannot be read.
func (s *Server) openHumanTasks(ctx context.Context, sessionID string) []domain.HumanTask {
	if s.humanTasks == nil {
		return nil
	}
	tasks, err := s.humanTasks.List(ctx, sessionID, false)
	if err != nil {
		s.logger.Warn().Err(err).Str("session_id", sessionID).Msg("list open human tasks")
	}
	return tasks
}

var (
	humanTaskStates = map[domain.HumanTaskState]pb.HumanTaskState{
		domain.HumanTaskOpen:     pb.HumanTaskState_HUMAN_TASK_STATE_OPEN,
		domain.HumanTaskAnswered: pb.HumanTaskState_HUMAN_TASK_STATE_ANSWERED,
		domain.HumanTaskCanceled: pb.HumanTaskState_HUMAN_TASK_STATE_CANCELED,
	}
	humanTaskDeliveryStates = map[domain.HeldReplyState]pb.HumanTaskDeliveryState{
		domain.HeldReplyWaiting:     pb.HumanTaskDeliveryState_HUMAN_TASK_DELIVERY_STATE_WAITING,
		domain.HeldReplyDelivering:  pb.HumanTaskDeliveryState_HUMAN_TASK_DELIVERY_STATE_WAITING,
		domain.HumanTaskDelivered:   pb.HumanTaskDeliveryState_HUMAN_TASK_DELIVERY_STATE_DELIVERED,
		domain.HeldReplyFailed:      pb.HumanTaskDeliveryState_HUMAN_TASK_DELIVERY_STATE_FAILED,
		domain.HeldReplyUnconfirmed: pb.HumanTaskDeliveryState_HUMAN_TASK_DELIVERY_STATE_UNCONFIRMED,
	}
)

func humanTasksToProto(tasks []domain.HumanTask) []*pb.HumanTask {
	out := make([]*pb.HumanTask, 0, len(tasks))
	for _, task := range tasks {
		out = append(out, humanTaskToProto(task))
	}
	return out
}

func humanTaskToProto(t domain.HumanTask) *pb.HumanTask {
	out := &pb.HumanTask{
		Id: t.ID, RepoId: t.RepoID, SessionId: t.SessionID, AgentSessionId: t.AgentSessionID,
		Title: t.Title, Body: t.Body, Options: t.Options, State: humanTaskStates[t.State], CreatedAt: timestamppb.New(t.CreatedAt),
		Answer: t.Answer, AnsweredByAgentSessionId: t.AnsweredBy, ConfidenceReason: t.ConfidenceReason,
		DeliveryState: humanTaskDeliveryStates[t.Delivery], DeliveryReason: t.DeliveryReason,
		AssigneeUserId: t.Assignee.UserID, AssigneeName: t.Assignee.Name,
	}
	if t.State == domain.HumanTaskAnswered && t.ClosedAt != nil {
		out.AnsweredAt = timestamppb.New(*t.ClosedAt)
	}
	return out
}
