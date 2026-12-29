package session

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/agent"
	"github.com/recurser/bossd/internal/db"
	"github.com/recurser/bossd/internal/detach"
	"github.com/recurser/bossd/internal/domain"
)

// ErrSameAgent refuses to hand a chat to the agent it already runs on.
var ErrSameAgent = errors.New("the chat already runs on this agent")

// chatHandoverStore keeps which agents a chat ran on before its present one.
type chatHandoverStore interface {
	Create(ctx context.Context, h domain.ChatHandover) (domain.ChatHandover, error)
	List(ctx context.Context, chatID string) ([]domain.ChatHandover, error)
	Delete(ctx context.Context, id int64) error
}

// SetChatHandovers wires what ContinueChat records.
func (l *Lifecycle) SetChatHandovers(store chatHandoverStore) { l.chatHandovers = store }

// ContinueChatParams names a chat and the agent that takes it over.
type ContinueChatParams struct {
	SessionID, AgentSessionID string
	AgentName                 string
	// AccountID is the new agent's account; "" is the system default.
	AccountID string
	// Force stops the present agent in the middle of a turn.
	Force bool
	// IsAutomatic means nobody asked for it.
	IsAutomatic bool
	// Brief says what the new agent is told first, and the lines a person sees
	// of it. It runs once the present agent has stopped, so nothing is missing.
	Brief func(ctx context.Context) (string, []domain.HandoverFact)
}

// ContinueChat stops a chat's agent and lets another one go on in the same chat.
// The chat keeps its id, so whatever points at it (schedules, held replies,
// tasks, an open window) still does. An agent that ran in the chat before comes
// back to its own conversation. When the new agent cannot start, the chat is
// left asleep on the one it had.
func (l *Lifecycle) ContinueChat(ctx context.Context, p ContinueChatParams) error {
	if l.sessions == nil || l.agentChats == nil || l.chatHandovers == nil {
		return errors.New("continue chat: stores not configured")
	}
	sess, err := l.sessions.Get(ctx, p.SessionID)
	if err != nil {
		return fmt.Errorf("get session %s: %w", p.SessionID, err)
	}
	chat, err := l.agentChats.GetByAgentSessionID(ctx, p.AgentSessionID)
	if err != nil {
		return fmt.Errorf("get chat %s: %w", p.AgentSessionID, err)
	}
	before := *chat
	from := l.resolveAgentName(chat.AgentName)
	if from == l.resolveAgentName(p.AgentName) {
		return ErrSameAgent
	}
	client, err := l.clientForAgentName(p.AgentName)
	if err != nil {
		return fmt.Errorf("agent %s: %w", p.AgentName, err)
	}
	releasePane, err := l.lockChatPane(ctx, p.AgentSessionID)
	if err != nil {
		return err
	}
	defer releasePane()
	hasPane := chat.TmuxSessionName != nil && *chat.TmuxSessionName != ""
	isWorking := l.accountSwitchWorking != nil && l.accountSwitchWorking.IsWorking(p.AgentSessionID)
	// A run without a pane cannot be stopped from here.
	if isWorking && (!p.Force || !hasPane) {
		return ErrChatMidTurn
	}
	if err := l.KillChatTmuxSession(ctx, p.SessionID, p.AgentSessionID); err != nil {
		return fmt.Errorf("stop %s: %w", from, err)
	}
	prompt, facts := p.Brief(ctx)
	prior, canResume := l.earlierConversation(ctx, sess, chat, p.AgentName)
	handover, err := l.chatHandovers.Create(ctx, domain.ChatHandover{
		ChatID: chat.ID, FromAgentName: from, FromProviderSessionID: chat.ProviderSessionID,
		FromAccountID: chat.AccountID, FromModel: chat.Model, FromEffort: chat.Effort,
		ToAgentName: p.AgentName, IsAutomatic: p.IsAutomatic, Facts: facts,
	})
	if err != nil {
		return err
	}
	accountID := &p.AccountID
	next := db.UpdateResumedChatParams{
		AgentName: &p.AgentName, Model: &prior.FromModel, Effort: &prior.FromEffort, AccountID: &accountID,
		ProviderSessionID: &prior.FromProviderSessionID, ClearStartError: true,
	}
	err = l.agentChats.UpdateResumedChat(ctx, p.AgentSessionID, next)
	if err == nil {
		err = l.startContinuedChat(ctx, sess, chat, client, ChatInput{
			Prompt: prompt, Delivery: DeliverySubmit, ResumeAgentSessionID: p.AgentSessionID, IsNewConversation: !canResume,
		}, p.AgentName)
	}
	if err != nil {
		l.undoHandover(ctx, before, handover)
		return fmt.Errorf("start %s: %w", p.AgentName, err)
	}
	return nil
}

// earlierConversation finds what the chat ran on when agentName last had it, and
// whether that agent can still open the conversation. It is the zero value for
// an agent that is new to the chat.
func (l *Lifecycle) earlierConversation(ctx context.Context, sess *models.Session, chat *domain.AgentChat, agentName string) (domain.ChatHandover, bool) {
	past, err := l.chatHandovers.List(ctx, chat.ID)
	if err != nil {
		l.logger.Warn().Err(err).Str("agent_session_id", chat.AgentSessionID).Msg("continue chat: read earlier agents failed")
		return domain.ChatHandover{}, false
	}
	for _, h := range slices.Backward(past) {
		if h.FromAgentName != agentName {
			continue
		}
		id := chat.AgentSessionID
		if h.FromProviderSessionID != nil && *h.FromProviderSessionID != "" {
			id = *h.FromProviderSessionID
		}
		if l.switchTranscriptExists(ctx, agentName, sess.WorktreePath, id) {
			return h, true
		}
		return domain.ChatHandover{FromModel: h.FromModel, FromEffort: h.FromEffort}, false
	}
	return domain.ChatHandover{}, false
}

func (l *Lifecycle) startContinuedChat(ctx context.Context, sess *models.Session, chat *domain.AgentChat, client agent.RunnerClient, input ChatInput, agentName string) error {
	l.forgetProxyBearer(sess.ID)
	isHookless := false
	if sess.HookToken != nil && *sess.HookToken != "" && l.hookPort != 0 {
		// An unattended run ends through its agent's own finish hook, which the
		// new agent does not have yet.
		hasHook, err := l.configureFinalizeHookForTmuxChat(ctx, client, sess.WorktreePath, sess.ID, "", HookOpts{Token: *sess.HookToken})
		if err != nil {
			return err
		}
		isHookless = !hasHook
	}
	repo := RepoForSessionEnv(ctx, l.repos, sess.RepoID, sess.ID, "continue chat", l.logger)
	profile := headlessCapabilityProfileFor(l.resolveAgentName(agentName), l.trackerAdapterForSession(sess, repo),
		StartSessionOpts{IsTmuxUnattended: isUnattendedSession(sess)})
	if _, err := l.StartTmuxChat(ctx, sess.ID, input, chat.Title, HookOpts{
		AllowSiblingChat: true, HeadlessCapabilityProfile: profile,
		AutonomousRun: chat.Role == domain.AgentChatRoleRepair,
	}); err != nil {
		return err
	}
	if isHookless {
		l.armTmuxCompletionForHooklessRun(sess.ID, chat.AgentSessionID, sess.RepoID)
	}
	return nil
}

// undoHandover gives the chat back to the agent it had.
func (l *Lifecycle) undoHandover(ctx context.Context, was domain.AgentChat, h domain.ChatHandover) {
	detach.Cleanup(ctx, detach.CleanupBudget, func(ctx context.Context) {
		if err := l.KillChatTmuxSession(ctx, was.SessionID, was.AgentSessionID); err != nil {
			l.logger.Warn().Err(err).Str("agent_session_id", was.AgentSessionID).Msg("continue chat: stop the agent that did not start failed")
		}
		err := l.agentChats.UpdateResumedChat(ctx, was.AgentSessionID, db.UpdateResumedChatParams{
			AgentName: &was.AgentName, Model: &was.Model, Effort: &was.Effort, AccountID: &was.AccountID,
			ProviderSessionID: &was.ProviderSessionID, ClearStartError: true,
		})
		if err == nil {
			err = l.chatHandovers.Delete(ctx, h.ID)
		}
		if err != nil {
			l.logger.Error().Err(err).Str("agent_session_id", was.AgentSessionID).Msg("continue chat: could not give the chat back")
		}
	})
}
