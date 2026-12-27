package server

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/recurser/bossalib/contract/daemon/chatdelivery"
	pb "github.com/recurser/bossalib/gen/bossanova/v1"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/session"
	"github.com/recurser/bossd/internal/status"
)

// A send that sets should_hold_if_blocked is kept when the chat's terminal
// cannot take it: a menu is on screen, someone's draft is in the composer, or
// earlier replies are still waiting. This file is the door to that queue;
// held_reply_delivery.go empties it.

const (
	// chatPaneWait bounds how long a send waits for its chat's pane, which
	// another send or an account switch may hold. It is well below the 30 s that
	// bosso waits for the daemon, so a send never types because of a turn it got
	// after its sender was told it failed.
	chatPaneWait = 10 * time.Second
	// maxHeldReplies is how many replies one chat keeps waiting.
	maxHeldReplies = 50
)

// What a person reads about a held reply. None quotes the terminal.
const (
	heldForMenu       = "The agent is waiting on a prompt in its terminal"
	heldForDraft      = "There is unsent text in the agent's terminal"
	heldForEarlier    = "Earlier replies are still waiting"
	heldForRun        = "The agent is busy with a background run"
	heldForTurn       = "Another message is still being sent to the agent"
	heldForStart      = "The chat did not start; trying again"
	heldForCloudCheck = "This computer could not check whether it takes messages from the web for this repository; trying again"
	heldUntilReady    = "The agent's terminal is not ready"
	failedToSubmit    = "The agent's terminal did not take the reply"
	failedFiles       = "An attached file is no longer on this computer"
	failedWorktree    = "The chat's working folder is gone"
	failedCloud       = "This computer no longer takes messages from the web for this repository"
	failedWake        = "The chat could not be woken"
	failedStops       = "The chat keeps stopping before it can take the reply"
	unconfirmedSend   = "The agent may have received this. Check the chat before sending it again"
	unconfirmedByStop = "boss restarted while sending this, so the agent may have received it. Check the chat before sending it again"
)

// heldReplyDesk is the server's queue of held replies. Its zero value holds
// nothing: a flagged send is then refused as an unflagged one is.
type heldReplyDesk struct {
	store heldReplyStore
	// cloudContext marks ctx as a cloud command for a chat. It answers
	// domain.ErrCloudTarget only when the chat's repository no longer takes
	// them, and any other error when that could not be decided.
	cloudContext func(ctx context.Context, agentSessionID string) (context.Context, error)
	wake         *domain.Waker
	// panes gates each chat's pane when there is no lifecycle to ask.
	panes session.ChatPanes

	mu sync.Mutex
	// delivering names the chats whose queue a goroutine is emptying.
	delivering map[string]bool
	// wakes counts how often a chat was woken in vain, by the id of the reply
	// that asked for it.
	wakes map[string]int
}

// SetHeldReplies turns on holding. Call it before the server handles requests.
func (s *Server) SetHeldReplies(store heldReplyStore, cloudContext func(context.Context, string) (context.Context, error)) {
	s.heldReplies.store, s.heldReplies.cloudContext, s.heldReplies.wake = store, cloudContext, domain.NewWaker()
}

// NudgeHeldReplies asks for a delivery attempt now, because a chat changed.
func (s *Server) NudgeHeldReplies() { s.heldReplies.wake.Wake() }

type chatPaneWaitKey struct{}

// WithChatPaneWait changes how long a send waits for its chat's pane.
func WithChatPaneWait(ctx context.Context, wait time.Duration) context.Context {
	return context.WithValue(ctx, chatPaneWaitKey{}, wait)
}

// chatTurn asks for a turn at the chat's pane, from the gates that an account
// switch uses too.
func (s *Server) chatTurn(agentSessionID string) session.ChatTurn {
	if s.lifecycle != nil {
		return s.lifecycle.ChatPanes().Turn(agentSessionID)
	}
	return s.heldReplies.panes.Turn(agentSessionID)
}

// acquireChatPane waits for turn. An error is the refusal to give the caller,
// or ctx's error when the caller has gone.
func acquireChatPane(ctx context.Context, turn session.ChatTurn) (release func(), err error) {
	wait, isSet := ctx.Value(chatPaneWaitKey{}).(time.Duration)
	if !isSet {
		wait = chatPaneWait
	}
	release, err = turn.Acquire(ctx, wait)
	if errors.Is(err, session.ErrChatBusy) || errors.Is(err, session.ErrChatReplaced) {
		err = connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return release, err
}

// errMessageOvertaken refuses a message whose chat was replaced while it waited.
var errMessageOvertaken = fmt.Errorf("%w while your message waited, so it was not sent; send it there", session.ErrChatReplaced)

// sendOrHold sends a message to its chat's pane, or keeps it for later when
// the pane cannot take it and the caller asked for that. A chat that is replaced
// while the message waits gets neither: the caller keeps its words and files.
func (s *Server) sendOrHold(ctx context.Context, req *pb.SendChatMessageRequest, send paneSend) (*connect.Response[pb.SendChatMessageResponse], error) {
	send.turn = s.chatTurn(send.chat.AgentSessionID)
	resp, err := s.sendOrHoldInTurn(ctx, req, send)
	if errors.Is(err, session.ErrChatReplaced) {
		err = connect.NewError(connect.CodeFailedPrecondition, errMessageOvertaken)
	}
	return resp, err
}

func (s *Server) sendOrHoldInTurn(ctx context.Context, req *pb.SendChatMessageRequest, send paneSend) (*connect.Response[pb.SendChatMessageResponse], error) {
	canHold := req.GetShouldHoldIfBlocked() && s.heldReplies.store != nil && send.willSubmit()
	// Read before the gate as well as behind it: a queue being emptied holds
	// the gate, and a reply that goes to its end need not wait for that.
	if canHold {
		if held, err := s.holdBehindEarlier(ctx, req, send); held != nil || err != nil {
			return held, err
		}
	}
	release, err := acquireChatPane(ctx, send.turn)
	if canHold && errors.Is(err, session.ErrChatBusy) {
		return s.hold(ctx, req, send, heldForTurn)
	}
	if err != nil {
		return nil, err
	}
	defer release()
	if canHold {
		if held, err := s.holdBehindEarlier(ctx, req, send); held != nil || err != nil {
			return held, err
		}
	}
	delivery, err := s.deliverToPane(ctx, send)
	if err != nil {
		return nil, err
	}
	if reason := blockedReason(delivery.err); canHold && reason != "" {
		return s.hold(ctx, req, send, reason)
	}
	release()
	resp, err := s.chatMessageResponse(ctx, req, send.chat.AgentSessionID, delivery)
	if ids := req.GetAttachmentUploadIds(); err == nil && len(ids) > 0 && s.chatAttachments != nil {
		// Their paths may have been typed. A send that failed keeps them for the
		// retry, and a held one has taken them already.
		s.chatAttachments.ReleaseAttachments(send.chat.AgentSessionID, req.GetActingUserId(), ids)
	}
	return resp, err
}

// blockedReason says why a pane refused a send for a cause that a person may
// clear up. It is empty when the send met no such cause.
func blockedReason(sendErr error) string {
	switch domain.OutcomeOf(sendErr) {
	case domain.OutcomeBlockedByModal:
		return heldForMenu
	case domain.OutcomeComposerOccupied:
		return heldForDraft
	default:
		return ""
	}
}

// holdBehindEarlier holds send when the chat has replies that must go first.
// It answers nil when there are none.
func (s *Server) holdBehindEarlier(ctx context.Context, req *pb.SendChatMessageRequest, send paneSend) (*connect.Response[pb.SendChatMessageResponse], error) {
	earlier, err := s.heldReplies.store.CountUnsettled(ctx, send.chat.AgentSessionID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if earlier == 0 {
		return nil, nil
	}
	return s.hold(ctx, req, send, heldForEarlier)
}

func (s *Server) hold(ctx context.Context, req *pb.SendChatMessageRequest, send paneSend, reason string) (*connect.Response[pb.SendChatMessageResponse], error) {
	reply := domain.HeldReply{
		AgentSessionID: send.chat.AgentSessionID, Message: send.text, Reason: reason,
		UploaderID: req.GetActingUserId(), ShouldWakeIfAsleep: send.shouldWakeIfAsleep, IsFromCloud: domain.IsCloudCommand(ctx),
	}
	held, err := s.heldReplies.store.CountUnsettled(ctx, reply.AgentSessionID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if held >= maxHeldReplies {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("this chat already has %d replies waiting for the agent; take some back, or clear what the agent's terminal waits for", held))
	}
	if ids := req.GetAttachmentUploadIds(); len(ids) > 0 {
		files, err := s.chatAttachments.AttachmentsToHold(reply.AgentSessionID, reply.UploaderID, ids)
		if err != nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		reply.Attachments = files
	}
	var id string
	err = send.turn.IfKept(func() (err error) {
		id, err = s.heldReplies.store.Create(ctx, reply)
		return err
	})
	if err != nil && len(reply.Attachments) > 0 {
		s.chatAttachments.RestoreHeld(reply.AgentSessionID, reply.UploaderID, reply.Attachments)
	}
	if errors.Is(err, domain.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("chat not found: %s", reply.AgentSessionID))
	}
	if errors.Is(err, session.ErrChatReplaced) {
		return nil, err
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	s.heldReplies.wake.Wake()
	s.logger.Info().
		Str("held_reply_id", id).
		Str("agent_session_id", reply.AgentSessionID).
		Str("session_id", send.chat.SessionID).
		Str("reason", reason).
		Msg("chat reply held")
	resp := &pb.SendChatMessageResponse{
		DeliveryState: pb.SendChatMessageResponse_DELIVERY_STATE_HELD,
		HeldReplyId:   id,
		NoticeText:    reason + "; " + chatdelivery.HeldGuidance,
	}
	s.applyTurnStartVerdict(req, resp, status.TurnStartUnobservable)
	return connect.NewResponse(resp), nil
}

// WithdrawHeldReply takes back a reply the daemon holds, or clears one it could
// not deliver, and makes its files sendable again.
func (s *Server) WithdrawHeldReply(ctx context.Context, req *connect.Request[pb.WithdrawHeldReplyRequest]) (*connect.Response[pb.WithdrawHeldReplyResponse], error) {
	id := req.Msg.GetHeldReplyId()
	if req.Msg.GetAgentSessionId() == "" || id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("agent_session_id and held_reply_id are required"))
	}
	chat, sess, err := s.chatMessageTarget(ctx, req.Msg.GetAgentSessionId())
	if err != nil {
		return nil, err
	}
	if want := req.Msg.GetSessionId(); want != "" && chat.SessionID != want {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("chat %s not found in session %s", chat.AgentSessionID, want))
	}
	if !domain.CloudRepoAllowed(ctx, sess.RepoID) {
		return nil, connect.NewError(connect.CodePermissionDenied, domain.ErrCloudTarget)
	}
	if s.heldReplies.store == nil {
		return connect.NewResponse(&pb.WithdrawHeldReplyResponse{}), nil
	}
	// By session, because an account switch may just have moved the reply to a
	// new chat.
	reply, err := s.heldReplies.store.DeleteWithdrawn(ctx, chat.SessionID, id)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return connect.NewResponse(&pb.WithdrawHeldReplyResponse{}), nil
	case errors.Is(err, domain.ErrHeldReplyDelivering):
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	case err != nil:
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	reply.AgentSessionID = chat.AgentSessionID
	s.heldReplies.forgetWakes(id)
	if len(reply.Attachments) > 0 && s.chatAttachments != nil {
		reply.Attachments = s.chatAttachments.RestoreHeld(reply.AgentSessionID, reply.UploaderID, reply.Attachments)
	}
	s.logger.Info().Str("held_reply_id", id).Str("agent_session_id", reply.AgentSessionID).Str("state", string(reply.State)).Msg("held chat reply withdrawn")
	return connect.NewResponse(&pb.WithdrawHeldReplyResponse{IsWithdrawn: true, Reply: heldReplyToProto(reply)}), nil
}

// withHeldReplies puts a chat's held replies on its transcript. A queue that
// cannot be read costs the replies, never the transcript, which then does not
// say that replies can be held: that and an empty list would read as "none".
func (s *Server) withHeldReplies(ctx context.Context, resp *pb.GetChatTranscriptResponse, agentSessionID string) {
	if s.heldReplies.store == nil {
		return
	}
	held, err := s.heldReplies.store.ListByAgentSessionID(ctx, agentSessionID)
	if err != nil {
		s.logger.Warn().Err(err).Str("agent_session_id", agentSessionID).Msg("list held replies for a transcript")
		return
	}
	resp.CanHoldReplies = true
	for _, reply := range held {
		resp.HeldReplies = append(resp.HeldReplies, heldReplyToProto(reply))
	}
}

var heldReplyStates = map[domain.HeldReplyState]pb.HeldReplyState{
	domain.HeldReplyWaiting:     pb.HeldReplyState_HELD_REPLY_STATE_WAITING,
	domain.HeldReplyDelivering:  pb.HeldReplyState_HELD_REPLY_STATE_DELIVERING,
	domain.HeldReplyFailed:      pb.HeldReplyState_HELD_REPLY_STATE_FAILED,
	domain.HeldReplyUnconfirmed: pb.HeldReplyState_HELD_REPLY_STATE_UNCONFIRMED,
}

func heldReplyToProto(reply domain.HeldReply) *pb.HeldReply {
	out := &pb.HeldReply{
		Id: reply.ID, AgentSessionId: reply.AgentSessionID, State: heldReplyStates[reply.State],
		CreatedAt: timestamppb.New(reply.CreatedAt), Text: reply.Message, Reason: reply.Reason,
	}
	for _, file := range reply.Attachments {
		out.Attachments = append(out.Attachments, &pb.HeldReplyAttachment{UploadId: file.UploadID, Name: file.Name})
	}
	return out
}
