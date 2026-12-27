package session

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/detach"
	"github.com/recurser/bossd/internal/domain/keyedgate"
)

// ErrChatBusy refuses to replace a chat's pane while a message is being typed
// into it.
var ErrChatBusy = errors.New("a message to this chat is still being sent; try again in a moment")

// ErrChatReplaced refuses whoever was waiting for a chat's pane when an account
// switch or a run resume started a new chat in the chat's place.
var ErrChatReplaced = errors.New("this chat moved to a new chat")

// chatPaneWait bounds how long replacing a pane waits for a message being typed.
const chatPaneWait = 10 * time.Second

// ChatPanes gates each chat's pane, by agent_session_id. Whoever types into a
// chat's pane, wakes the chat or replaces its pane holds the gate, so a pane
// that is missing behind it means the chat is asleep and not being switched.
// The zero value is ready to use.
type ChatPanes struct {
	gates keyedgate.Registry

	// mu also orders keeping a reply for a chat against replacing that chat.
	mu           sync.Mutex
	replacements map[string]chatReplacements
}

// chatReplacements is what became of one chat since the daemon started.
type chatReplacements struct {
	// count is how often a new chat took the chat's place.
	count int
	// isStarting says a new chat has its row and may still fail to start.
	isStarting bool
}

// ChatTurn is one caller's turn at a chat's pane. It is lost when the chat is
// replaced before the caller is done waiting. A turn taken later is a new one.
type ChatTurn struct {
	panes          *ChatPanes
	agentSessionID string
	count          int
}

// Turn asks for a turn at a chat's pane.
func (p *ChatPanes) Turn(agentSessionID string) ChatTurn {
	p.mu.Lock()
	defer p.mu.Unlock()
	return ChatTurn{panes: p, agentSessionID: agentSessionID, count: p.replacements[agentSessionID].count}
}

// Acquire waits for the pane. It answers ErrChatReplaced when the turn is lost,
// ErrChatBusy when the pane stays busy, and ctx's error when the caller has gone.
func (t ChatTurn) Acquire(ctx context.Context, wait time.Duration) (release func(), err error) {
	release, _, err = t.panes.gates.Acquire(ctx, t.agentSessionID, wait)
	if err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		err = ErrChatBusy
	}
	if lost := t.IfKept(func() error { return nil }); lost != nil {
		if release != nil {
			release()
		}
		return nil, lost
	}
	return release, err
}

// IfKept runs do unless the turn is lost, and lets no chat be replaced
// meanwhile. What do writes for the chat therefore moves along with it.
func (t ChatTurn) IfKept(do func() error) error {
	t.panes.mu.Lock()
	defer t.panes.mu.Unlock()
	if now := t.panes.replacements[t.agentSessionID]; now.isStarting || now.count != t.count {
		return ErrChatReplaced
	}
	return do()
}

// startReplacement runs create, which writes the row of the chat that takes
// the place of agentSessionID. The caller holds the pane of agentSessionID and
// calls endReplacement once the new chat has started or failed.
func (p *ChatPanes) startReplacement(agentSessionID string, create func() error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := create(); err != nil {
		return err
	}
	if p.replacements == nil {
		p.replacements = make(map[string]chatReplacements)
	}
	now := p.replacements[agentSessionID]
	now.isStarting = true
	p.replacements[agentSessionID] = now
	return nil
}

func (p *ChatPanes) endReplacement(agentSessionID string, isReplaced bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now, isKnown := p.replacements[agentSessionID]
	if !isKnown {
		return
	}
	now.isStarting = false
	if isReplaced {
		now.count++
	}
	p.replacements[agentSessionID] = now
}

// ChatPanes returns the gates that every user of a chat's pane shares.
func (l *Lifecycle) ChatPanes() *ChatPanes { return &l.chatPanes }

func (l *Lifecycle) lockChatPane(ctx context.Context, agentSessionID string) (release func(), err error) {
	return l.chatPanes.Turn(agentSessionID).Acquire(ctx, chatPaneWait)
}

type heldReplyQueue interface {
	MarkAsleep(ctx context.Context, agentSessionID string) error
	UpdateChat(ctx context.Context, oldAgentSessionID, newAgentSessionID string) error
}

// SetHeldReplies names the queue of replies that wait for a chat's pane.
func (l *Lifecycle) SetHeldReplies(replies heldReplyQueue) { l.heldReplies = replies }

// createChatRow writes a new chat's row, which may take another chat's place.
func (l *Lifecycle) createChatRow(ctx context.Context, params db.CreateAgentChatParams) error {
	create := func() error {
		_, err := l.agentChats.Create(ctx, params)
		return err
	}
	if params.ReplacesAgentSessionID == "" {
		return create()
	}
	return l.chatPanes.startReplacement(params.ReplacesAgentSessionID, create)
}

// replaceChat runs start, which puts the chat newID in the place of the chat
// oldID, whose pane the caller holds. Nobody else reaches the new chat's pane
// meanwhile. When start fails, the old chat stays the real one, so the held
// replies that came with the new chat's row go back to it.
func (l *Lifecycle) replaceChat(ctx context.Context, oldID, newID string, start func() error) error {
	release, err := l.lockChatPane(ctx, newID)
	if err != nil {
		return err
	}
	defer release()
	isReplaced := false
	defer func() {
		if !isReplaced && oldID != "" && l.heldReplies != nil {
			detach.Cleanup(ctx, detach.CleanupBudget, func(ctx context.Context) {
				if err := l.heldReplies.UpdateChat(ctx, newID, oldID); err != nil {
					l.logger.Error().Err(err).Str("agent_session_id", oldID).Str("failed_agent_session_id", newID).Msg("could not give held replies back to the chat that was not replaced")
				}
			})
		}
		l.chatPanes.endReplacement(oldID, isReplaced)
	}()
	if err := start(); err != nil {
		return err
	}
	isReplaced = true
	return nil
}

// sleepHeldReplies holds a chat's pane until release and takes from the replies
// waiting for the chat the right to wake it. A pane that is still busy after
// wait does not hold up the stop. A chat that moved meanwhile is ErrChatReplaced.
func (l *Lifecycle) sleepHeldReplies(ctx context.Context, agentSessionID string, wait time.Duration) (release func(), err error) {
	release, err = l.chatPanes.Turn(agentSessionID).Acquire(ctx, wait)
	if errors.Is(err, ErrChatReplaced) {
		return nil, err
	}
	if err != nil {
		release = func() {}
	}
	if l.heldReplies == nil {
		return release, nil
	}
	if err := l.heldReplies.MarkAsleep(ctx, agentSessionID); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// sleepSessionHeldReplies is sleepHeldReplies for every chat of a session,
// including one that took another's place while this waited.
func (l *Lifecycle) sleepSessionHeldReplies(ctx context.Context, sessionID string) (release func(), err error) {
	releases := make(map[string]func())
	release = func() {
		for _, releasePane := range releases {
			releasePane()
		}
	}
	deadline := time.Now().Add(chatPaneWait)
	for hasMoved := l.agentChats != nil; hasMoved; {
		hasMoved = false
		chats, err := l.agentChats.ListBySession(ctx, sessionID)
		if err != nil {
			release()
			return nil, fmt.Errorf("list session chats: %w", err)
		}
		for _, chat := range chats {
			if releases[chat.AgentSessionID] != nil {
				continue
			}
			releasePane, err := l.sleepHeldReplies(ctx, chat.AgentSessionID, time.Until(deadline))
			if errors.Is(err, ErrChatReplaced) {
				hasMoved, releasePane = true, func() {}
			} else if err != nil {
				release()
				return nil, err
			}
			releases[chat.AgentSessionID] = releasePane
		}
	}
	return release, nil
}
