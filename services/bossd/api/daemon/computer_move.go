package server

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/api/sessionmove"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/plugin"
	"github.com/recurser/bossd/internal/session"
)

// sessionMover moves sessions between this computer and the person's others.
type sessionMover interface {
	Check(ctx context.Context, to string, sessions []*models.Session) (computer string, refusals []string, err error)
	Start(ctx context.Context, sess *models.Session, to string) error
	Move(ctx context.Context, sessionID string) *domain.SessionMove
	IsLeaving(ctx context.Context, sessionID string) bool
	Answer(ctx context.Context, msg *pb.PeerMessage) (*pb.PeerMessage, error)
	Sleep(ctx context.Context) int
	Wake(ctx context.Context)
}

// SetSessionMover lets sessions move to the person's other computers. Call it
// before serving.
func (s *Server) SetSessionMover(m sessionMover) { s.sessionMover = m }

// CheckSessionMoves implements DaemonService.CheckSessionMoves.
func (s *Server) CheckSessionMoves(ctx context.Context, req *connect.Request[pb.CheckSessionMovesRequest]) (*connect.Response[pb.CheckSessionMovesResponse], error) {
	if err := s.checkMover(req.Msg.GetTargetDaemonId()); err != nil {
		return nil, err
	}
	sessions, err := s.sessionsToMove(ctx, req.Msg.GetSessionIds())
	if err != nil {
		return nil, err
	}
	computer, refusals, err := s.sessionMover.Check(ctx, req.Msg.GetTargetDaemonId(), sessions)
	if err != nil {
		return nil, moveError(err)
	}
	resp := &pb.CheckSessionMovesResponse{ComputerName: computer}
	for i, sess := range sessions {
		resp.Checks = append(resp.Checks, &pb.SessionMoveCheck{SessionId: sess.ID, Refusal: refusals[i]})
	}
	return connect.NewResponse(resp), nil
}

// MoveSessionToComputer implements DaemonService.MoveSessionToComputer.
func (s *Server) MoveSessionToComputer(ctx context.Context, req *connect.Request[pb.MoveSessionToComputerRequest]) (*connect.Response[pb.MoveSessionToComputerResponse], error) {
	if err := s.checkMover(req.Msg.GetTargetDaemonId()); err != nil {
		return nil, err
	}
	if req.Msg.GetSessionId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("session_id is required"))
	}
	sessions, err := s.sessionsToMove(ctx, []string{req.Msg.GetSessionId()})
	if err != nil {
		return nil, err
	}
	if err := s.sessionMover.Start(ctx, sessions[0], req.Msg.GetTargetDaemonId()); err != nil {
		return nil, moveError(err)
	}
	p := s.sessionProtoWithRepo(ctx, sessions[0])
	p.Move = s.sessionMoveProto(ctx, sessions[0].ID)
	return connect.NewResponse(&pb.MoveSessionToComputerResponse{Session: p}), nil
}

// ReportSleep implements DaemonService.ReportSleep.
func (s *Server) ReportSleep(ctx context.Context, req *connect.Request[pb.ReportSleepRequest]) (*connect.Response[pb.ReportSleepResponse], error) {
	resp := &pb.ReportSleepResponse{}
	switch {
	case s.sessionMover == nil:
	case req.Msg.GetIsGoingToSleep():
		resp.MovedCount = clampInt32(s.sessionMover.Sleep(ctx))
	default:
		s.sessionMover.Wake(ctx)
	}
	return connect.NewResponse(resp), nil
}

// AnswerPeer answers a sealed message from another of the person's computers.
func (s *Server) AnswerPeer(ctx context.Context, msg *pb.PeerMessage) (*pb.PeerMessage, error) {
	if s.sessionMover == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("this computer can't take sessions"))
	}
	answer, err := s.sessionMover.Answer(ctx, msg)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return answer, nil
}

func (s *Server) checkMover(target string) error {
	if s.sessionMover == nil {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("sign in to Bossanova Cloud on this computer to move sessions to another one"))
	}
	if target == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("target_daemon_id is required"))
	}
	return nil
}

func (s *Server) sessionsToMove(ctx context.Context, ids []string) ([]*models.Session, error) {
	if len(ids) == 0 {
		all, err := s.sessions.ListActive(ctx, "")
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		return slices.DeleteFunc(all, func(sess *models.Session) bool { return !domain.CloudRepoAllowed(ctx, sess.RepoID) }), nil
	}
	var out []*models.Session
	for _, id := range ids {
		sess, err := s.sessions.Get(ctx, id)
		if err != nil {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("the session is not on this computer"))
		}
		if !domain.CloudRepoAllowed(ctx, sess.RepoID) {
			return nil, connect.NewError(connect.CodePermissionDenied, domain.ErrCloudTarget)
		}
		out = append(out, sess)
	}
	return out, nil
}

func moveError(err error) error {
	var refusal *sessionmove.Refusal
	if errors.As(err, &refusal) || errors.Is(err, sessionmove.ErrNoKey) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	switch connect.CodeOf(err) {
	case connect.CodePermissionDenied:
		return connect.NewError(connect.CodePermissionDenied, errors.New("moving sessions between computers needs Bossanova Cloud"))
	case connect.CodeUnimplemented:
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("the other computer needs the newest version of Bossanova"))
	case connect.CodeFailedPrecondition:
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("the other computer can't take sessions yet; check that it is signed in to the same account"))
	default:
		return connect.NewError(connect.CodeUnavailable, errors.New("the other computer can't be reached; check that it is on and online"))
	}
}

// sessionMoveProto is what clients see of a session's last move.
func (s *Server) sessionMoveProto(ctx context.Context, sessionID string) *pb.SessionMove {
	if s.sessionMover == nil {
		return nil
	}
	move := s.sessionMover.Move(ctx, sessionID)
	if move == nil {
		return nil
	}
	state := map[domain.SessionMoveState]pb.SessionMoveState{
		domain.SessionMoving:      pb.SessionMoveState_SESSION_MOVE_STATE_MOVING,
		domain.SessionHandingOver: pb.SessionMoveState_SESSION_MOVE_STATE_MOVING,
		domain.SessionGone:        pb.SessionMoveState_SESSION_MOVE_STATE_GONE,
		domain.SessionMoveFailed:  pb.SessionMoveState_SESSION_MOVE_STATE_FAILED,
		domain.SessionArrived:     pb.SessionMoveState_SESSION_MOVE_STATE_ARRIVED,
	}[move.State]
	if state == pb.SessionMoveState_SESSION_MOVE_STATE_UNSPECIFIED {
		return nil
	}
	return &pb.SessionMove{
		State: state, DaemonId: move.PeerDaemonID, ComputerName: move.PeerName, ChangedAt: timestamppb.New(move.UpdatedAt), Error: move.Error,
		IsBySleep: move.IsBySleep,
	}
}

// refuseWhileMoving keeps an agent from starting in a session on its way out.
func (s *Server) refuseWhileMoving(ctx context.Context, sessionID string) error {
	if s.sessionMover != nil && s.sessionMover.IsLeaving(ctx, sessionID) {
		return connect.NewError(connect.CodeFailedPrecondition, session.ErrSessionMoving)
	}
	return nil
}

// MoveHost lets a sessionmove.Mover work with this server's sessions.
type MoveHost struct{ Server *Server }

// Refusal implements sessionmove.Host.
func (h MoveHost) Refusal(ctx context.Context, sess *models.Session) string {
	s := h.Server
	switch {
	case sess.IsOrchestrator:
		return "It runs other sessions on this computer."
	case sess.IsVerifyOnly:
		return "It only checks a pull request."
	case sess.IsOpenedOutside, sess.HasOwnClone:
		return "Its branch is also checked out by another tool on this computer."
	case sess.CronJobID != nil:
		return "It belongs to a schedule of this computer."
	case sess.ParentSessionID != nil:
		return "It works for another session on this computer."
	case sess.State < machine.ImplementingPlan:
		return "It is still being set up."
	case slices.Contains([]machine.State{machine.Merged, machine.Closed, machine.Finalizing, machine.Orphaned}, sess.State):
		return "Its work is finished."
	}
	if _, ok := s.bootstrapRunner.Lookup(sess.ID); ok {
		return "It is still being set up."
	}
	if s.displayTracker != nil {
		if entry := s.displayTracker.Get(sess.ID); entry != nil && (entry.Archiving || entry.Merging) {
			return "It is being merged or archived."
		}
	}
	others, err := s.sessions.ListActive(ctx, sess.RepoID)
	if err != nil {
		return "It could not be read."
	}
	if slices.ContainsFunc(others, func(other *models.Session) bool {
		return other.ParentSessionID != nil && *other.ParentSessionID == sess.ID
	}) {
		return "It runs other sessions on this computer."
	}
	return h.chatRefusal(ctx, sess)
}

func (h MoveHost) chatRefusal(ctx context.Context, sess *models.Session) string {
	s := h.Server
	if len(s.openHumanTasks(ctx, sess.ID)) > 0 {
		return "It waits for your answer."
	}
	chats, err := s.agentChats.ListBySession(ctx, sess.ID)
	if err != nil {
		return "It could not be read."
	}
	for _, chat := range chats {
		if s.runsHeadless(ctx, chat, sess.RepoID) {
			return "Its agent runs without a terminal."
		}
		if entry := s.chatStatus.Get(chat.AgentSessionID); entry != nil && entry.Status == pb.ChatStatus_CHAT_STATUS_QUESTION {
			return "It waits for your answer."
		}
		if s.heldReplies.store == nil {
			continue
		}
		if held, err := s.heldReplies.store.ListByAgentSessionID(ctx, chat.AgentSessionID); err != nil || len(held) > 0 {
			return "A message still waits for its agent."
		}
	}
	return ""
}

// WorkingChats implements sessionmove.Host.
func (h MoveHost) WorkingChats(ctx context.Context, sessionID string) []string {
	chats, err := h.Server.agentChats.ListBySession(ctx, sessionID)
	if err != nil {
		h.Server.logger.Warn().Err(err).Str("session", sessionID).Msg("list the chats of a moving session failed")
	}
	var out []string
	for _, chat := range chats {
		if entry := h.Server.chatStatus.Get(chat.AgentSessionID); entry != nil && entry.Status == pb.ChatStatus_CHAT_STATUS_WORKING {
			out = append(out, chat.AgentSessionID)
		}
	}
	return out
}

// Stop implements sessionmove.Host.
func (h MoveHost) Stop(ctx context.Context, sess *models.Session) error {
	s := h.Server
	chats, err := s.agentChats.ListBySession(ctx, sess.ID)
	if err != nil {
		return err
	}
	for _, chat := range chats {
		if err := s.lifecycle.StopChat(ctx, sess.ID, chat.AgentSessionID); err != nil {
			return err
		}
		s.chatStatus.Remove(chat.AgentSessionID)
	}
	if err := s.lifecycle.StopServeSession(ctx, sess.ID); err != nil {
		return err
	}
	s.lifecycle.StopBackgroundDraftPR(ctx, sess.ID)
	return nil
}

// Remove implements sessionmove.Host.
func (h MoveHost) Remove(ctx context.Context, sess *models.Session) error {
	if err := h.Server.lifecycle.RemoveMoved(ctx, sess); err != nil {
		return err
	}
	if h.Server.onSessionDeleted != nil {
		h.Server.onSessionDeleted(ctx, sess.ID)
	}
	return nil
}

// Changed implements sessionmove.Host.
func (h MoveHost) Changed(ctx context.Context, sessionID string) {
	s := h.Server
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		s.logger.Warn().Err(err).Str("session", sessionID).Msg("read a moving session failed")
		return
	}
	if s.statusRecomputer != nil {
		if err := s.statusRecomputer.Recompute(ctx, sessionID); err != nil {
			s.logger.Warn().Err(err).Str("session", sessionID).Msg("recompute the status of a moving session failed")
		}
	}
	if s.onSessionUpdated != nil {
		s.onSessionUpdated(ctx, s.sessionProtoWithRepo(ctx, sess))
	}
}

// Tell implements sessionmove.Host.
func (h MoveHost) Tell(ctx context.Context, chatID, text string) bool {
	return h.Server.typeToAgent(ctx, chatID, text)
}

// MoveAgents reads and writes the agents' records of their chats.
type MoveAgents struct{ Server *Server }

var _ sessionmove.Agents = MoveAgents{}

func unsupportedMove(err error) error {
	if grpcstatus.Code(err) == codes.Unimplemented {
		return sessionmove.ErrUnsupported
	}
	return err
}

// Export implements sessionmove.Agents.
func (a MoveAgents) Export(ctx context.Context, agentName string, req *pb.ExportConversationRequest) ([]*pb.ConversationFile, error) {
	client, _ := a.Server.agentClients.Lookup(agentName)
	mover, ok := client.(plugin.ConversationMover)
	if !ok {
		return nil, sessionmove.ErrUnsupported
	}
	resp, err := mover.ExportConversation(ctx, req)
	return resp.GetFiles(), unsupportedMove(err)
}

// Import implements sessionmove.Agents.
func (a MoveAgents) Import(ctx context.Context, agentName string, req *pb.ImportConversationRequest) (bool, error) {
	client, _ := a.Server.agentClients.Lookup(agentName)
	mover, ok := client.(plugin.ConversationMover)
	if !ok {
		return false, sessionmove.ErrUnsupported
	}
	resp, err := mover.ImportConversation(ctx, req)
	return resp.GetIsImported(), unsupportedMove(err)
}

// Refusal implements sessionmove.Agents.
func (a MoveAgents) Refusal(ctx context.Context, agentName string) string {
	name := agentTitle(cmp.Or(agentName, defaultLegacyAgent))
	if _, ok := a.Server.agentClients.Lookup(agentName); !ok {
		return "doesn't have " + name
	}
	for _, login := range a.Server.agentLogins(ctx) {
		if login.Agent == agentName && login.State == agentLoginLoggedOut {
			return "isn't signed in to " + name
		}
	}
	return ""
}
