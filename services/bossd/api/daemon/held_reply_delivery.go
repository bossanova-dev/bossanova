package server

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/recurser/bossalib/kit/safego"
	"github.com/recurser/bossd/internal/domain"
)

const (
	// heldReplyPoll is how often a waiting reply is tried again. Clearing a
	// draft changes no chat status, so nothing nudges for it.
	heldReplyPoll = 3 * time.Second
	// maxHeldReplyWakes stops a chat that dies on every start from being started
	// for ever.
	maxHeldReplyWakes = 3
	// heldReplyRecordBudget bounds recording what became of a reply, which must
	// happen even when the daemon is stopping.
	heldReplyRecordBudget = 5 * time.Second
)

var errReplyWithdrawn = errors.New("the held reply was withdrawn")

// RunHeldReplies delivers held replies until ctx ends: on every nudge, and by
// a slow poll while any reply waits. The returned channel closes once no
// delivery is running.
func (s *Server) RunHeldReplies(ctx context.Context) <-chan struct{} {
	return safego.Go(s.logger, func() {
		if s.heldReplies.store == nil {
			return
		}
		var running sync.WaitGroup
		defer running.Wait()
		isRecovered := false
		for {
			if !isRecovered {
				isRecovered = s.settleInterruptedReplies(ctx)
			}
			var poll <-chan time.Time
			if !isRecovered || s.startHeldDeliveries(ctx, &running) {
				poll = time.After(heldReplyPoll)
			}
			select {
			case <-ctx.Done():
				return
			case <-s.heldReplies.wake.C():
			case <-poll:
			}
		}
	})
}

// settleInterruptedReplies marks what the previous daemon was typing when it
// stopped. Nothing is delivered before it succeeds: this daemon's own
// deliveries would look the same.
func (s *Server) settleInterruptedReplies(ctx context.Context) bool {
	if err := s.heldReplies.store.MarkInterrupted(ctx, unconfirmedByStop); err != nil {
		s.logger.Warn().Err(err).Msg("held replies: could not settle the ones a restart interrupted")
		return false
	}
	return true
}

// startHeldDeliveries starts emptying the queue of every chat with a waiting
// reply and reports whether there is any. A chat already being served is left
// to its goroutine, so a chat that takes long to wake delays only itself.
func (s *Server) startHeldDeliveries(ctx context.Context, running *sync.WaitGroup) bool {
	chatIDs, err := s.heldReplies.store.ListWaitingChats(ctx)
	if err != nil {
		s.logger.Warn().Err(err).Msg("held replies: could not list the queue")
		return true
	}
	for _, chatID := range chatIDs {
		if !s.heldReplies.startServing(chatID) {
			continue
		}
		running.Add(1)
		safego.Go(s.logger, func() {
			defer running.Done()
			defer s.heldReplies.stopServing(chatID)
			for ctx.Err() == nil && s.deliverNextHeldReply(ctx, chatID) {
			}
		})
	}
	return len(chatIDs) > 0
}

func (d *heldReplyDesk) startServing(agentSessionID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.delivering[agentSessionID] {
		return false
	}
	if d.delivering == nil {
		d.delivering = make(map[string]bool)
	}
	d.delivering[agentSessionID] = true
	return true
}

func (d *heldReplyDesk) stopServing(agentSessionID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.delivering, agentSessionID)
}

// hasSpentWakes counts one more try at waking a chat for a reply that ended
// with nothing typed.
func (d *heldReplyDesk) hasSpentWakes(replyID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.wakes == nil {
		d.wakes = make(map[string]int)
	}
	d.wakes[replyID]++
	return d.wakes[replyID] >= maxHeldReplyWakes
}

func (d *heldReplyDesk) forgetWakes(replyID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.wakes, replyID)
}

// heldAttempt is what one try at a chat's queue came to, for the reply it
// names. A zero state leaves that reply waiting.
type heldAttempt struct {
	replyID     string
	isDelivered bool
	// isTyped says the reply was claimed, so its row must not stay as it is.
	isTyped bool
	// isWithdrawn says the reply left the queue before it was typed.
	isWithdrawn bool
	state       domain.HeldReplyState
	reason      string
}

func waitingFor(replyID, reason string) heldAttempt {
	return heldAttempt{replyID: replyID, reason: reason}
}

func failedWith(replyID, reason string) heldAttempt {
	return heldAttempt{replyID: replyID, state: domain.HeldReplyFailed, reason: reason}
}

// deliverNextHeldReply tries the chat's oldest waiting reply and reports
// whether the next one may be tried now.
func (s *Server) deliverNextHeldReply(ctx context.Context, agentSessionID string) bool {
	attempt, err := func() (heldAttempt, error) {
		release, err := acquireChatPane(ctx, s.chatTurn(agentSessionID))
		if err != nil {
			return heldAttempt{}, err
		}
		defer release()
		return s.attemptNextHeldReply(ctx, agentSessionID), nil
	}()
	if err != nil || attempt.replyID == "" {
		return false
	}
	return attempt.isWithdrawn || s.recordHeldAttempt(ctx, attempt)
}

// recordHeldAttempt writes down what became of a reply and reports whether it
// has left the queue. The outcome of a reply that was typed is written until it
// is stored: its row would otherwise say it is being sent until a restart.
func (s *Server) recordHeldAttempt(ctx context.Context, attempt heldAttempt) bool {
	log := s.logger.With().Str("held_reply_id", attempt.replyID).Logger()
	for {
		err := s.storeHeldAttempt(ctx, attempt)
		if err == nil {
			break
		}
		log.Error().Err(err).Msg("held replies: could not record a delivery's outcome")
		if !attempt.isTyped || ctx.Err() != nil {
			return false
		}
		select {
		case <-ctx.Done():
		case <-time.After(heldReplyPoll):
		}
	}
	if !attempt.isDelivered && attempt.state == "" {
		return false
	}
	s.heldReplies.forgetWakes(attempt.replyID)
	log.Info().Bool("is_delivered", attempt.isDelivered).Str("state", string(attempt.state)).Str("reason", attempt.reason).Msg("held chat reply settled")
	return true
}

func (s *Server) storeHeldAttempt(ctx context.Context, attempt heldAttempt) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), heldReplyRecordBudget)
	defer cancel()
	switch {
	case attempt.isDelivered:
		return s.heldReplies.store.Delete(ctx, attempt.replyID)
	case attempt.state != "":
		return s.heldReplies.store.MarkUndelivered(ctx, attempt.replyID, attempt.state, attempt.reason)
	default:
		return s.heldReplies.store.UpdateWaitingReason(ctx, attempt.replyID, attempt.reason)
	}
}

// attemptNextHeldReply tries the chat's oldest waiting reply. The caller holds
// the chat's pane, so a pane that is missing means the chat is asleep, never
// that it is being switched. Any waiting reply that asked to wake the chat
// wakes it for all of them. A zero attempt changes nothing.
func (s *Server) attemptNextHeldReply(ctx context.Context, agentSessionID string) heldAttempt {
	turns, err := s.heldReplies.store.ListTurns(ctx, agentSessionID)
	if err != nil {
		s.logger.Warn().Err(err).Str("agent_session_id", agentSessionID).Msg("held replies: could not read a chat's queue")
		return heldAttempt{}
	}
	if len(turns) == 0 {
		return heldAttempt{}
	}
	chat, sess, err := s.chatMessageTarget(ctx, agentSessionID)
	if err != nil {
		// Trashed or deleted since the queue was read; its rows go with it.
		return heldAttempt{}
	}
	// An archive removes the worktree before it drops the queue. Waking the
	// chat meanwhile would start an agent in a folder that is being deleted.
	if sess.ArchivedAt != nil || s.isBeingArchived(sess.ID) {
		return heldAttempt{}
	}
	next, waker := turns[0], turns[0]
	pane, paneName := s.chatSpawnDeps().Tmux, chatTmuxName(chat, sess.RepoID)
	isAsleep := pane == nil || !pane.HasSession(ctx, paneName)
	if isAsleep {
		i := slices.IndexFunc(turns, func(t domain.HeldReplyTurn) bool { return t.ShouldWakeIfAsleep })
		if i < 0 {
			return waitingFor(next.ID, domain.HeldReplyAsleep)
		}
		waker = turns[i]
	} else if err := pane.CheckFreeComposer(ctx, paneName, chatReadyMarker(chat.AgentName), s.heldModalDetectorFor(chat.AgentName)); err != nil {
		if ctx.Err() != nil {
			return heldAttempt{}
		}
		return waitingFor(next.ID, waitReason(err))
	}
	if waker.ID != next.ID {
		if _, refused := s.heldReplyContext(ctx, agentSessionID, waker); refused != nil {
			return *refused
		}
	}
	ctx, refused := s.heldReplyContext(ctx, agentSessionID, next)
	if refused != nil {
		return *refused
	}
	reply, err := s.heldReplies.store.Get(ctx, next.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return heldAttempt{replyID: next.ID, isWithdrawn: true}
	}
	if err != nil {
		s.logger.Warn().Err(err).Str("held_reply_id", next.ID).Msg("held replies: could not read a reply")
		return heldAttempt{}
	}
	return s.typeHeldReply(ctx, reply, waker.ID, paneSend{chat: chat, sess: sess, text: reply.Message, submit: true, shouldWakeIfAsleep: isAsleep})
}

// heldReplyContext is ctx with the authority of whoever sent a reply, or what
// the reply comes to without it. Only a decision that this repository takes no
// messages from the web fails the reply; a check that could not be made leaves
// it waiting.
func (s *Server) heldReplyContext(ctx context.Context, agentSessionID string, turn domain.HeldReplyTurn) (context.Context, *heldAttempt) {
	if !turn.IsFromCloud {
		return ctx, nil
	}
	cloudCtx, err := s.heldReplies.cloudContext(ctx, agentSessionID)
	var refused heldAttempt
	switch {
	case err == nil:
		return cloudCtx, nil
	case ctx.Err() != nil:
	case errors.Is(err, domain.ErrCloudTarget):
		refused = failedWith(turn.ID, failedCloud)
	default:
		s.logger.Debug().Err(err).Str("agent_session_id", agentSessionID).Msg("held replies: cloud control could not be checked")
		refused = waitingFor(turn.ID, heldForCloudCheck)
	}
	return ctx, &refused
}

// typeHeldReply types reply into its chat's pane, waking the chat for wakerID
// first when send says so.
func (s *Server) typeHeldReply(ctx context.Context, reply domain.HeldReply, wakerID string, send paneSend) heldAttempt {
	if len(reply.Attachments) > 0 {
		if s.chatAttachments == nil || s.chatAttachments.RefreshHeld(reply.Attachments) != nil {
			return failedWith(reply.ID, failedFiles)
		}
		for _, file := range reply.Attachments {
			send.attachmentPaths = append(send.attachmentPaths, file.Path)
		}
	}
	isTyped := false
	send.claim = func() error {
		isStillHeld, err := s.heldReplies.store.MarkDelivering(ctx, reply.ID)
		if err == nil && !isStillHeld {
			err = errReplyWithdrawn
		}
		isTyped = err == nil
		return err
	}
	delivery, err := s.deliverToPane(ctx, send)
	switch {
	case isTyped:
		s.heldReplies.forgetWakes(wakerID)
		return typedHeldAttempt(reply.ID, delivery.err)
	case errors.Is(delivery.err, errReplyWithdrawn):
		return heldAttempt{replyID: reply.ID, isWithdrawn: true}
	case ctx.Err() != nil:
		return heldAttempt{}
	case err != nil:
		return s.refusedHeldAttempt(reply.ID, wakerID, err)
	case delivery.hasWoken && blockedReason(delivery.err) == "" && s.heldReplies.hasSpentWakes(wakerID):
		return failedWith(wakerID, failedStops)
	default:
		return waitingFor(reply.ID, waitReason(delivery.err))
	}
}

func (s *Server) isBeingArchived(sessionID string) bool {
	if s.displayTracker == nil {
		return false
	}
	entry := s.displayTracker.Get(sessionID)
	return entry != nil && entry.Archiving
}

// refusedHeldAttempt reads a send refused before it reached the pane.
func (s *Server) refusedHeldAttempt(replyID, wakerID string, err error) heldAttempt {
	var asleep chatAsleepError
	switch {
	case errors.As(err, &asleep):
		return waitingFor(replyID, domain.HeldReplyAsleep)
	case errors.Is(err, ErrHeadlessRunActive):
		return waitingFor(replyID, heldForRun)
	case errors.Is(err, domain.ErrCloudTarget):
		// The check just before typing cannot tell a refusal from a failed read.
		// The next try decides.
		return waitingFor(replyID, heldForCloudCheck)
	case errors.Is(err, ErrWorktreeMissing):
		return failedWith(wakerID, failedWorktree)
	case s.heldReplies.hasSpentWakes(wakerID):
		return failedWith(wakerID, failedWake)
	default:
		return waitingFor(replyID, heldForStart)
	}
}

// typedHeldAttempt reads a send that began typing. Only a confirmed
// non-delivery says so; anything unclear may have reached the agent.
func typedHeldAttempt(replyID string, sendErr error) heldAttempt {
	attempt := heldAttempt{replyID: replyID, isTyped: true}
	switch domain.OutcomeOf(sendErr) {
	case domain.OutcomeSubmitted, domain.OutcomeQueued:
		attempt.isDelivered = true
	case domain.OutcomeNotSubmitted:
		attempt.state, attempt.reason = domain.HeldReplyFailed, failedToSubmit
	default:
		attempt.state, attempt.reason = domain.HeldReplyUnconfirmed, unconfirmedSend
	}
	return attempt
}

// waitReason says what a reply waits for when its pane cannot take it.
func waitReason(paneErr error) string {
	if reason := blockedReason(paneErr); reason != "" {
		return reason
	}
	return heldUntilReady
}
