package server

import (
	"context"
	"time"

	"github.com/recurser/bossalib/models"
	"github.com/recurser/bossd/internal/domain"
)

// agentChatStore contains the chat operations consumed by the daemon door.
type agentChatStore interface {
	Create(context.Context, domain.CreateAgentChatParams) (*domain.AgentChat, error)
	GetByAgentSessionID(context.Context, string) (*domain.AgentChat, error)
	ListBySession(context.Context, string) ([]*domain.AgentChat, error)
	ListBySessions(context.Context, []string) (map[string][]*domain.AgentChat, error)
	UpdateTitleByAgentSessionID(context.Context, string, string) error
	UpdateTmuxSessionName(context.Context, string, *string) error
	UpdateProviderSessionID(context.Context, string, *string) error
	UpdateAgentAccountIDByAgentSessionID(context.Context, string, *string) error
	SetSubagentBinding(context.Context, string, *models.SubagentBinding) error
	DeleteByAgentSessionID(context.Context, string) error
}

// chatTrashStore moves chats in and out of their session's trash. It is kept
// apart from agentChatStore so only the trash handlers depend on it.
type chatTrashStore interface {
	MarkTrashed(context.Context, string) error
	MarkRestored(ctx context.Context, sessionID, agentSessionID string) error
	ListTrashedBySession(context.Context, string) ([]*domain.AgentChat, error)
}

// agentRunStore records interactive launches and supplies the run-cost projection.
type agentRunReader interface {
	List(context.Context, domain.AgentRunFilter) ([]domain.AgentRun, error)
}

type agentRunStore interface {
	agentRunReader
	Create(context.Context, domain.AgentRun) (domain.AgentRun, error)
	MarkStopped(context.Context, string, string, time.Time) error
	RecordTelemetry(context.Context, string, domain.AgentRunTelemetry) error
	CreateBackfilled(context.Context, domain.AgentRunBackfillParams) (domain.AgentRunBackfillSummary, error)
}

type taskMappingFailureReader interface {
	ListByRecentFailure(context.Context, int) ([]*domain.TaskMapping, error)
}

type resumeAttemptReader interface {
	ListByBudget(context.Context, string, string) ([]*domain.ResumeAttempt, error)
}

type pendingTrackerMergeStore interface {
	Upsert(context.Context, domain.PendingTrackerMerge) error
	ListByDueAt(context.Context, time.Time) ([]domain.PendingTrackerMerge, error)
	Delete(context.Context, string) error
}

// heldReplyStore keeps the replies the daemon holds for chats whose terminal
// cannot take them.
type heldReplyStore interface {
	heldReplyOutcomes
	Create(context.Context, domain.HeldReply) (id string, err error)
	Get(ctx context.Context, id string) (domain.HeldReply, error)
	ListWaitingChats(context.Context) ([]string, error)
	ListTurns(ctx context.Context, agentSessionID string) ([]domain.HeldReplyTurn, error)
	ListByAgentSessionID(context.Context, string) ([]domain.HeldReply, error)
	CountUnsettled(ctx context.Context, agentSessionID string) (int, error)
	MarkDelivering(ctx context.Context, id string) (bool, error)
	DeleteWithdrawn(ctx context.Context, sessionID, id string) (domain.HeldReply, error)
}

// heldReplyOutcomes records what became of a try at delivering a held reply.
type heldReplyOutcomes interface {
	UpdateWaitingReason(ctx context.Context, id, reason string) error
	MarkUndelivered(ctx context.Context, id string, state domain.HeldReplyState, reason string) error
	MarkInterrupted(ctx context.Context, reason string) error
	Delete(ctx context.Context, id string) error
}

// heldAttachmentKeeper keeps the files of a held reply until it is delivered.
type heldAttachmentKeeper interface {
	AttachmentsToHold(chatID, uploaderID string, uploadIDs []string) ([]domain.HeldAttachment, error)
	RefreshHeld(files []domain.HeldAttachment) error
	RestoreHeld(chatID, uploaderID string, files []domain.HeldAttachment) []domain.HeldAttachment
}
