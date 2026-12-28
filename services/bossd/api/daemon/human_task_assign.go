package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/recurser/bossalib/attention"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
)

const teamLookupTimeout = 10 * time.Second

// TeamDirectory reads who a repository's sessions are shared with.
type TeamDirectory interface {
	Team(ctx context.Context, repoOriginURL string) (domain.Team, error)
}

// SetTeamDirectory lets a human task be handed to a member of the organization.
// Call it before the server handles requests.
func (s *Server) SetTeamDirectory(teams TeamDirectory) { s.teams = teams }

// AssignHumanTask hands an open task to another member of the organization, or
// back to the machine's owner.
func (s *Server) AssignHumanTask(ctx context.Context, req *connect.Request[pb.AssignHumanTaskRequest]) (*connect.Response[pb.AssignHumanTaskResponse], error) {
	task, caller, err := s.humanTaskToChange(ctx, req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := domain.CanAssignHumanTask(caller, task); err != nil {
		return nil, humanTaskError(err)
	}
	if err := task.CheckOpen(req.Msg.GetAgentSessionId()); err != nil {
		return nil, humanTaskError(err)
	}
	member, err := s.humanTaskAssignee(ctx, task.RepoID, req.Msg.GetAssignee())
	if err != nil {
		return nil, err
	}
	task, err = s.humanTasks.UpdateAssignee(ctx, domain.HumanTaskAssignment{ID: task.ID, Member: member, AgentSessionID: req.Msg.GetAgentSessionId()})
	if err != nil {
		return nil, humanTaskError(err)
	}
	s.humanTaskChanged(ctx, task, "human task assigned")
	return connect.NewResponse(&pb.AssignHumanTaskResponse{HumanTask: humanTaskToProto(task)}), nil
}

// humanTaskAssigneeForChat is humanTaskAssignee for a chat's own repository.
func (s *Server) humanTaskAssigneeForChat(ctx context.Context, chatID, who string) (domain.TeamMember, error) {
	if strings.TrimSpace(who) == "" {
		return domain.TeamMember{}, nil
	}
	chat, err := s.agentChats.GetByAgentSessionID(ctx, chatID)
	if err != nil {
		return domain.TeamMember{}, connect.NewError(connect.CodeNotFound, fmt.Errorf("chat not found: %s", chatID))
	}
	sess, err := s.sessions.Get(ctx, chat.SessionID)
	if err != nil {
		return domain.TeamMember{}, connect.NewError(connect.CodeInternal, fmt.Errorf("read the chat's session: %w", err))
	}
	return s.humanTaskAssignee(ctx, sess.RepoID, who)
}

// humanTaskAssignee finds the member who names; nobody named is the machine's
// owner, which needs no lookup.
func (s *Server) humanTaskAssignee(ctx context.Context, repoID, who string) (domain.TeamMember, error) {
	if strings.TrimSpace(who) == "" {
		return domain.TeamMember{}, nil
	}
	if s.teams == nil {
		return domain.TeamMember{}, humanTaskError(fmt.Errorf("%w: this machine is not signed in to Bossanova Cloud", domain.ErrNotTeamMember))
	}
	repo, err := s.repos.Get(ctx, repoID)
	if err != nil {
		return domain.TeamMember{}, connect.NewError(connect.CodeInternal, fmt.Errorf("read the task's repository: %w", err))
	}
	ctx, cancel := context.WithTimeout(ctx, teamLookupTimeout)
	defer cancel()
	team, err := s.teams.Team(ctx, repo.OriginURL)
	if err != nil {
		s.logger.Warn().Err(err).Str("repo_id", repoID).Msg("look up the organization's members")
		return domain.TeamMember{}, humanTaskError(domain.ErrTeamUnavailable)
	}
	member, err := team.Assignee(who)
	if err != nil {
		return domain.TeamMember{}, humanTaskError(err)
	}
	return member, nil
}

// ReturnStrandedHumanTasks gives open tasks back to the machine's owner once the
// member they were handed to has left the organization, or can no longer see the
// session. An organization that cannot be read now changes nothing.
func (s *Server) ReturnStrandedHumanTasks(ctx context.Context) {
	if s.humanTasks == nil || s.teams == nil {
		return
	}
	tasks, err := s.humanTasks.List(ctx, "", false)
	if err != nil {
		s.logger.Warn().Err(err).Msg("list open human tasks")
		return
	}
	for _, task := range tasks {
		if task.Assignee.UserID == "" {
			continue
		}
		_, err := s.humanTaskAssignee(ctx, task.RepoID, task.Assignee.UserID)
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			continue
		}
		back, err := s.humanTasks.UpdateAssignee(ctx, domain.HumanTaskAssignment{ID: task.ID, AgentSessionID: task.AgentSessionID})
		if err != nil {
			s.logger.Warn().Err(err).Str("human_task_id", task.ID).Msg("give a human task back")
			continue
		}
		s.humanTaskChanged(ctx, back, "human task given back")
	}
}

// humanTasksWaitingFor splits a session's open tasks, oldest first, by who they
// wait for: the oldest one for the machine's owner, and the oldest one for each
// member the others went to.
func humanTasksWaitingFor(tasks []domain.HumanTask) (*attention.TaskFact, []*pb.HumanTaskAsk) {
	var owners *attention.TaskFact
	var asks []*pb.HumanTaskAsk
	for _, task := range tasks {
		member := task.Assignee.UserID
		switch {
		case member == "" && owners == nil:
			owners = &attention.TaskFact{ID: task.ID, ChatID: task.AgentSessionID, Title: task.Title, At: task.CreatedAt}
		case member != "" && !slices.ContainsFunc(asks, func(ask *pb.HumanTaskAsk) bool { return ask.GetUserId() == member }):
			asks = append(asks, humanTaskAsk(task))
		}
	}
	return owners, asks
}

func openHumanTaskAsks(tasks []domain.HumanTask) []*pb.HumanTaskAsk {
	asks := make([]*pb.HumanTaskAsk, 0, len(tasks))
	for _, task := range tasks {
		asks = append(asks, humanTaskAsk(task))
	}
	return asks
}

func humanTaskAsk(task domain.HumanTask) *pb.HumanTaskAsk {
	return &pb.HumanTaskAsk{UserId: task.Assignee.UserID, HumanTaskId: task.ID, AgentSessionId: task.AgentSessionID, AskedAt: timestamppb.New(task.CreatedAt)}
}
