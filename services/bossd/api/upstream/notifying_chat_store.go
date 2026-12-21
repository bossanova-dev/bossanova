package upstream

import (
	"context"
	"errors"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// AgentChatStore is the persistence contract forwarded by the chat notifier.
type AgentChatStore interface {
	Create(ctx context.Context, params domain.CreateAgentChatParams) (*domain.AgentChat, error)
	GetByAgentSessionID(ctx context.Context, agentSessionID string) (*domain.AgentChat, error)
	ListBySession(ctx context.Context, sessionID string) ([]*domain.AgentChat, error)
	ListBySessions(ctx context.Context, sessionIDs []string) (map[string][]*domain.AgentChat, error)
	UpdateTitle(ctx context.Context, id string, title string) error
	UpdateTitleByAgentSessionID(ctx context.Context, agentSessionID string, title string) error
	UpdateTmuxSessionName(ctx context.Context, agentSessionID string, name *string) error
	UpdateProviderSessionID(ctx context.Context, agentSessionID string, providerSessionID *string) error
	UpdateAgentAccountIDByAgentSessionID(ctx context.Context, agentSessionID string, accountID *string) error
	UpdateResumedChat(ctx context.Context, agentSessionID string, params domain.UpdateResumedChatParams) error
	MarkStartFailed(ctx context.Context, agentSessionID, reason string) error
	MarkReclaimed(ctx context.Context, agentSessionID, reason string) error
	DeleteByAgentSessionID(ctx context.Context, agentSessionID string) error
	ListWithTmuxSession(ctx context.Context) ([]*domain.AgentChat, error)
	ListRoutableChats(ctx context.Context) ([]*domain.AgentChat, error)
}

// chatSubagentStore is the chat store's subagent-pool writes. It sits beside
// AgentChatStore, which stays within its method budget: the SQLite chat store
// implements both, and the notifier forwards them when its inner store does.
type chatSubagentStore interface {
	SetSubagentBinding(ctx context.Context, agentSessionID string, b *models.SubagentBinding) error
	SetSubagentAgentAccountID(ctx context.Context, agentSessionID, pool, accountID string) (bool, error)
}

var errNoSubagentStore = errors.New("the chat store cannot hold a subagent binding")

// ChatChangeKind classifies a chat-store mutation for downstream consumers.
type ChatChangeKind int

const (
	ChatChangeUnspecified ChatChangeKind = iota
	ChatChangeCreated
	ChatChangeUpdated
	ChatChangeDeleted
)

// NotifyingAgentChatStore wraps a AgentChatStore so every successful
// mutation invokes OnChange with the affected chat. bossd uses it to fan
// ChatDelta events out on the upstream stream — without this, the
// orchestrator only ever sees chats from the initial DaemonSnapshot and
// the web UI's per-session chat list goes stale the moment a new chat
// is created.
//
// Notifications fire synchronously on the goroutine that performed the
// mutation, immediately after the inner store reports success. Hooks must
// be cheap; holding one up blocks the chat write path. Callers needing
// async behaviour should fan out inside the hook.
//
// UpdateTitle (by primary id) is intentionally not notified: the inner
// store has no GetByID accessor, and every production caller uses the
// claude-id variants. Adding a real caller later means extending the
// inner store with a GetByID and notifying here.
type NotifyingAgentChatStore struct {
	inner AgentChatStore

	// OnChange is invoked synchronously on the calling goroutine after a
	// successful mutation. May be nil; the wrapper no-ops in that case,
	// matching the construct-then-wire pattern used elsewhere in main.go
	// (display computer, status tracker).
	OnChange func(kind ChatChangeKind, chat *domain.AgentChat)
}

var (
	_ AgentChatStore    = (*NotifyingAgentChatStore)(nil)
	_ chatSubagentStore = (*NotifyingAgentChatStore)(nil)
)

// NewNotifyingAgentChatStore wraps inner. OnChange is unset by default;
// callers wire it after constructing dependent subsystems (e.g. the
// upstream stream bus) so the hook closure can capture them.
func NewNotifyingAgentChatStore(inner AgentChatStore) *NotifyingAgentChatStore {
	return &NotifyingAgentChatStore{inner: inner}
}

func (s *NotifyingAgentChatStore) Create(ctx context.Context, params domain.CreateAgentChatParams) (*domain.AgentChat, error) {
	chat, err := s.inner.Create(ctx, params)
	if err != nil {
		return chat, err
	}
	s.notify(ChatChangeCreated, chat)
	return chat, nil
}

func (s *NotifyingAgentChatStore) GetByAgentSessionID(ctx context.Context, agentSessionID string) (*domain.AgentChat, error) {
	return s.inner.GetByAgentSessionID(ctx, agentSessionID)
}

func (s *NotifyingAgentChatStore) ListBySession(ctx context.Context, sessionID string) ([]*domain.AgentChat, error) {
	return s.inner.ListBySession(ctx, sessionID)
}

func (s *NotifyingAgentChatStore) ListBySessions(ctx context.Context, sessionIDs []string) (map[string][]*domain.AgentChat, error) {
	return s.inner.ListBySessions(ctx, sessionIDs)
}

func (s *NotifyingAgentChatStore) UpdateTitle(ctx context.Context, id string, title string) error {
	return s.inner.UpdateTitle(ctx, id, title)
}

func (s *NotifyingAgentChatStore) UpdateTitleByAgentSessionID(ctx context.Context, agentSessionID string, title string) error {
	if err := s.inner.UpdateTitleByAgentSessionID(ctx, agentSessionID, title); err != nil {
		return err
	}
	s.notifyAfterUpdate(ctx, agentSessionID)
	return nil
}

func (s *NotifyingAgentChatStore) UpdateTmuxSessionName(ctx context.Context, agentSessionID string, name *string) error {
	if err := s.inner.UpdateTmuxSessionName(ctx, agentSessionID, name); err != nil {
		return err
	}
	s.notifyAfterUpdate(ctx, agentSessionID)
	return nil
}

func (s *NotifyingAgentChatStore) SetTmuxSessionNameClearedIf(ctx context.Context, agentSessionID, tmuxSessionName string) error {
	clearer, ok := s.inner.(interface {
		SetTmuxSessionNameClearedIf(context.Context, string, string) error
	})
	if !ok {
		return nil
	}
	if err := clearer.SetTmuxSessionNameClearedIf(ctx, agentSessionID, tmuxSessionName); err != nil {
		return err
	}
	s.notifyAfterUpdate(ctx, agentSessionID)
	return nil
}

func (s *NotifyingAgentChatStore) UpdateProviderSessionID(ctx context.Context, agentSessionID string, providerSessionID *string) error {
	if err := s.inner.UpdateProviderSessionID(ctx, agentSessionID, providerSessionID); err != nil {
		return err
	}
	s.notifyAfterUpdate(ctx, agentSessionID)
	return nil
}

func (s *NotifyingAgentChatStore) UpdateAgentAccountIDByAgentSessionID(ctx context.Context, agentSessionID string, accountID *string) error {
	if err := s.inner.UpdateAgentAccountIDByAgentSessionID(ctx, agentSessionID, accountID); err != nil {
		return err
	}
	s.notifyAfterUpdate(ctx, agentSessionID)
	return nil
}

// SetSubagentBinding forwards the chat's own subagent binding and notifies, so
// a listing shows the new pool without waiting for the next snapshot.
func (s *NotifyingAgentChatStore) SetSubagentBinding(ctx context.Context, agentSessionID string, b *models.SubagentBinding) error {
	inner, ok := s.inner.(chatSubagentStore)
	if !ok {
		return errNoSubagentStore
	}
	if err := inner.SetSubagentBinding(ctx, agentSessionID, b); err != nil {
		return err
	}
	s.notifyAfterUpdate(ctx, agentSessionID)
	return nil
}

// SetSubagentAgentAccountID forwards a pool-scoped account move and notifies
// only when a row changed.
func (s *NotifyingAgentChatStore) SetSubagentAgentAccountID(ctx context.Context, agentSessionID, pool, accountID string) (bool, error) {
	inner, ok := s.inner.(chatSubagentStore)
	if !ok {
		return false, errNoSubagentStore
	}
	wrote, err := inner.SetSubagentAgentAccountID(ctx, agentSessionID, pool, accountID)
	if err != nil || !wrote {
		return wrote, err
	}
	s.notifyAfterUpdate(ctx, agentSessionID)
	return true, nil
}

// UpdateResumedChat forwards the in-place resume rebind and then notifies with
// the row's post-update state. The notify key is the row's new identity when
// the rebind re-keyed it, since that is the id the refreshed row now answers to.
func (s *NotifyingAgentChatStore) UpdateResumedChat(ctx context.Context, agentSessionID string, params domain.UpdateResumedChatParams) error {
	if err := s.inner.UpdateResumedChat(ctx, agentSessionID, params); err != nil {
		return err
	}
	notifyID := agentSessionID
	if params.NewAgentSessionID != nil {
		notifyID = *params.NewAgentSessionID
	}
	s.notifyAfterUpdate(ctx, notifyID)
	return nil
}

func (s *NotifyingAgentChatStore) MarkStartFailed(ctx context.Context, agentSessionID, reason string) error {
	if err := s.inner.MarkStartFailed(ctx, agentSessionID, reason); err != nil {
		return err
	}
	s.notifyAfterUpdate(ctx, agentSessionID)
	return nil
}

func (s *NotifyingAgentChatStore) MarkReclaimed(ctx context.Context, agentSessionID, reason string) error {
	if err := s.inner.MarkReclaimed(ctx, agentSessionID, reason); err != nil {
		return err
	}
	s.notifyAfterUpdate(ctx, agentSessionID)
	return nil
}

func (s *NotifyingAgentChatStore) DeleteByAgentSessionID(ctx context.Context, agentSessionID string) error {
	// Fetch first so the notification carries the chat that is about to
	// disappear — subscribers need session_id to scope the delete to a
	// per-session chat list.
	chat, getErr := s.inner.GetByAgentSessionID(ctx, agentSessionID)
	if err := s.inner.DeleteByAgentSessionID(ctx, agentSessionID); err != nil {
		return err
	}
	if getErr == nil {
		s.notify(ChatChangeDeleted, chat)
	}
	return nil
}

// AgentChatTrashStore moves chats in and out of their session's trash. The
// SQLite chat store implements it; it is kept off AgentChatStore so the many
// stores that never trash a chat need not.
type AgentChatTrashStore interface {
	MarkTrashed(ctx context.Context, agentSessionID string) error
	MarkRestored(ctx context.Context, sessionID, agentSessionID string) error
	ListTrashedBySession(ctx context.Context, sessionID string) ([]*domain.AgentChat, error)
}

var _ AgentChatTrashStore = (*NotifyingAgentChatStore)(nil)

var errChatTrashUnsupported = errors.New("chat store does not support the trash")

// MarkTrashed notifies a delete: to every subscriber a trashed chat is gone from
// the session's chat list until Restore brings it back.
func (s *NotifyingAgentChatStore) MarkTrashed(ctx context.Context, agentSessionID string) error {
	trash, ok := s.inner.(AgentChatTrashStore)
	if !ok {
		return errChatTrashUnsupported
	}
	chat, getErr := s.inner.GetByAgentSessionID(ctx, agentSessionID)
	if err := trash.MarkTrashed(ctx, agentSessionID); err != nil {
		return err
	}
	if getErr == nil {
		s.notify(ChatChangeDeleted, chat)
	}
	return nil
}

// MarkRestored notifies a create: the chat rejoins the session's chat list.
func (s *NotifyingAgentChatStore) MarkRestored(ctx context.Context, sessionID, agentSessionID string) error {
	trash, ok := s.inner.(AgentChatTrashStore)
	if !ok {
		return errChatTrashUnsupported
	}
	if err := trash.MarkRestored(ctx, sessionID, agentSessionID); err != nil {
		return err
	}
	if chat, err := s.inner.GetByAgentSessionID(ctx, agentSessionID); err == nil {
		s.notify(ChatChangeCreated, chat)
	}
	return nil
}

func (s *NotifyingAgentChatStore) ListTrashedBySession(ctx context.Context, sessionID string) ([]*domain.AgentChat, error) {
	trash, ok := s.inner.(AgentChatTrashStore)
	if !ok {
		return nil, errChatTrashUnsupported
	}
	return trash.ListTrashedBySession(ctx, sessionID)
}

func (s *NotifyingAgentChatStore) ListWithTmuxSession(ctx context.Context) ([]*domain.AgentChat, error) {
	return s.inner.ListWithTmuxSession(ctx)
}

func (s *NotifyingAgentChatStore) ListRoutableChats(ctx context.Context) ([]*domain.AgentChat, error) {
	return s.inner.ListRoutableChats(ctx)
}

func (s *NotifyingAgentChatStore) notify(kind ChatChangeKind, chat *domain.AgentChat) {
	if s.OnChange == nil || chat == nil {
		return
	}
	s.OnChange(kind, chat)
}

// notifyAfterUpdate re-reads the chat post-mutation so the hook receives
// current state. A read failure silently skips the notification — the
// underlying write already succeeded, and surfacing a read error here
// would mask that.
func (s *NotifyingAgentChatStore) notifyAfterUpdate(ctx context.Context, agentSessionID string) {
	if s.OnChange == nil {
		return
	}
	chat, err := s.inner.GetByAgentSessionID(ctx, agentSessionID)
	if err != nil || chat == nil {
		return
	}
	s.OnChange(ChatChangeUpdated, chat)
}
