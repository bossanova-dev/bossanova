package server

import (
	"context"

	"github.com/recurser/bossalib/kit/vcs"
	"github.com/recurser/bossalib/machine"
	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
	"github.com/recurser/bossd/internal/status"
)

const prMerged = "merged"

// prEnd is how sess's pull request ended, for a sentence; "" while it is open.
// machine.Closed does not say: a session somebody stopped is Closed too, with
// its pull request still open.
func (s *Server) prEnd(sess *models.Session) string {
	if sess.PRNumber == nil {
		return ""
	}
	shown := vcs.DisplayStatusUnspecified
	if s.displayTracker != nil {
		if e := s.displayTracker.Get(sess.ID); e != nil {
			shown = e.Status
		}
	}
	switch {
	case sess.State == machine.Merged, shown == vcs.DisplayStatusMerged:
		return prMerged
	case shown == vcs.DisplayStatusClosed:
		return "closed"
	}
	return ""
}

// HandleDisplayChanged closes the open tasks of a session that only mattered
// while its pull request was open. Every way to learn of the end sets the
// display, also in a session that was stopped before. The chat that asked is not
// woken for it.
func (s *Server) HandleDisplayChanged(ctx context.Context, sessionID string, entry *status.DisplayEntry) {
	if s.humanTasks == nil || entry == nil || (entry.Status != vcs.DisplayStatusMerged && entry.Status != vcs.DisplayStatusClosed) {
		return
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		s.logger.Warn().Err(err).Str("session_id", sessionID).Msg("close the tasks of an ended pull request: read the session")
		return
	}
	s.closeEndedPRTasks(ctx, sess)
}

func (s *Server) closeEndedPRTasks(ctx context.Context, sess *models.Session) {
	if s.prEnd(sess) == "" {
		return
	}
	for _, task := range s.openHumanTasks(ctx, sess.ID) {
		if !domain.NeedsOpenPR(task.Title, *sess.PRNumber) {
			continue
		}
		closed, err := s.humanTasks.MarkClosed(ctx, domain.HumanTaskClose{ID: task.ID, State: domain.HumanTaskCanceled})
		if err != nil {
			s.logger.Warn().Err(err).Str("human_task_id", task.ID).Msg("close the task of an ended pull request")
			continue
		}
		s.humanTaskChanged(ctx, closed, "human task closed with its pull request")
	}
}

// checkPRStillOpen refuses a chat's new task about its session's pull request
// when that is merged: the agent may not have seen it. A closed one can be open
// again without the daemon having read so.
func (s *Server) checkPRStillOpen(ctx context.Context, chatID, title string) error {
	chat, err := s.agentChats.GetByAgentSessionID(ctx, chatID)
	if err != nil {
		// The store says it better when the chat is not there.
		return nil //nolint:nilerr // see above
	}
	sess, err := s.sessions.Get(ctx, chat.SessionID)
	if err != nil {
		return nil //nolint:nilerr // see above
	}
	if s.prEnd(sess) == prMerged && domain.NeedsOpenPR(title, *sess.PRNumber) {
		return domain.ErrPRMerged(*sess.PRNumber)
	}
	return nil
}
