package status

import (
	"context"
	"sync"

	"github.com/recurser/bossd/internal/adapter/tmux"
	"github.com/recurser/bossd/internal/domain"
)

// paneStates asks tmux once for the active-pane state of every session, so the
// per-chat liveness check below costs no process. It returns nil when no chat
// has a tmux session to ask about or when tmux could not answer; a nil map
// makes paneLiveness fall back to per-session probes, so an unreadable tmux is
// never read as a fleet of missing sessions.
func (p *TmuxStatusPoller) paneStates(ctx context.Context, chats []*domain.AgentChat) map[string]tmux.PaneState {
	for _, chat := range chats {
		if chat.TmuxSessionName == nil || *chat.TmuxSessionName == "" {
			continue
		}
		states, err := p.tmux.ListPaneStates(ctx)
		if err != nil {
			p.logger.Debug().Err(err).Msg("pollOnce: list-panes failed; probing sessions one by one")
			return nil
		}
		return states
	}
	return nil
}

// paneLiveness reports whether the named session exists and, if so, whether
// its active pane is a remain-on-exit zombie. states is the snapshot from
// paneStates, and only its healthy answer is taken as it is. A session it calls
// missing or exited, or a nil snapshot, is asked about again on its own: the
// caller then drops the chat's pane name or kills the pane, and an account
// switch opens a pane of the same name moments after closing the old one.
func (p *TmuxStatusPoller) paneLiveness(ctx context.Context, states map[string]tmux.PaneState, name string) (alive, dead bool) {
	if st, ok := states[name]; ok && !st.Dead {
		return true, false
	}
	if !p.tmux.HasSession(ctx, name) {
		return false, false
	}
	dead, _ = p.tmux.PaneDead(ctx, name)
	return true, dead
}

// chatSession loads one chat's session row at most once per use, however many
// of the tick's steps (title refresh, question reconcile, stall probe) ask for
// it, and not at all when none does. A nil result means no usable row.
type chatSession struct {
	p    *TmuxStatusPoller
	chat *domain.AgentChat
	once sync.Once
	sess *domain.Session
}

func (p *TmuxStatusPoller) sessionOf(chat *domain.AgentChat) *chatSession {
	return &chatSession{p: p, chat: chat}
}

// get returns the session, or nil when there is no store, no row, or no
// worktree path: every caller treats those the same way.
func (c *chatSession) get(ctx context.Context) *domain.Session {
	c.once.Do(func() {
		if c.chat == nil || c.p.sessions == nil {
			return
		}
		sess, err := c.p.sessions.Get(ctx, c.chat.SessionID)
		if err != nil || sess == nil || sess.WorktreePath == "" {
			return
		}
		c.sess = sess
	})
	return c.sess
}

// paneVerdicts carries the plugin answers that are pure functions of the
// captured pane bytes, so an unchanged pane reuses them instead of paying one
// RPC each per chat per tick. Only answers that cannot differ for identical
// bytes are kept:
//
//   - DetectUsageLimit is cached only when it answered "not limited". A limited
//     answer carries a reset time parsed relative to the wall clock, so it is
//     re-asked every tick.
//   - HasQuestionPrompt and HasWorkingIndicator take nothing but the pane.
//
// Failed RPCs are never cached. LastTurnIsUser and ProbeProgressLiveness read
// the transcript, not the pane, and are never cached here.
//
// An entry belongs to the poll goroutine and is valid only for the capture it
// was stored beside.
type paneVerdicts struct {
	notLimited    bool
	questionKnown bool
	hasPrompt     bool
	workingKnown  bool
	isWorking     bool
}

// verdictsFor returns the cached verdicts when content is byte-identical to the
// chat's previous capture, and a fresh empty set otherwise.
func (p *TmuxStatusPoller) verdictsFor(agentSessionID, content string) *paneVerdicts {
	p.mu.Lock()
	defer p.mu.Unlock()
	if prev, ok := p.prevCaptures[agentSessionID]; ok && prev.verdicts != nil && prev.content == content {
		return prev.verdicts
	}
	return &paneVerdicts{}
}
