package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"

	"github.com/recurser/bossd/internal/db/sqlcgen"
	"github.com/recurser/bossd/internal/domain"
)

// SQLiteHeldReplyStore keeps the replies the daemon holds for chats whose
// terminal cannot take them, so a restart loses none.
type SQLiteHeldReplyStore struct {
	db *sql.DB
}

// NewHeldReplyStore creates a SQLite-backed held reply store.
func NewHeldReplyStore(db *sql.DB) *SQLiteHeldReplyStore { return &SQLiteHeldReplyStore{db: db} }

// Create queues a waiting reply behind every earlier one and returns its id.
// A chat that is gone, trashed or in an archived session is ErrNotFound.
func (s *SQLiteHeldReplyStore) Create(ctx context.Context, r domain.HeldReply) (string, error) {
	id, err := sqlutil.NewID()
	if err != nil {
		return "", fmt.Errorf("new held reply id: %w", err)
	}
	attachments := "[]"
	if len(r.Attachments) > 0 {
		encoded, err := json.Marshal(r.Attachments)
		if err != nil {
			return "", fmt.Errorf("encode held reply attachments: %w", err)
		}
		attachments = string(encoded)
	}
	n, err := sqlcgen.New(s.db).CreateHeldReply(ctx, sqlcgen.CreateHeldReplyParams{
		ID: id, AgentSessionID: r.AgentSessionID, Reason: r.Reason, Message: r.Message, AttachmentsJson: attachments,
		UploaderID: r.UploaderID, ShouldWakeIfAsleep: r.ShouldWakeIfAsleep, IsFromCloud: r.IsFromCloud, CreatedAt: sqlutil.TimeNow(),
	})
	if err != nil {
		return "", fmt.Errorf("create held reply: %w", err)
	}
	if n == 0 {
		return "", notFound(sql.ErrNoRows)
	}
	return id, nil
}

// Get returns one held reply, or ErrNotFound.
func (s *SQLiteHeldReplyStore) Get(ctx context.Context, id string) (domain.HeldReply, error) {
	row, err := sqlcgen.New(s.db).GetHeldReply(ctx, id)
	if err != nil {
		return domain.HeldReply{}, fmt.Errorf("get held reply: %w", notFound(err))
	}
	return heldReplyFromRow(row.HeldReply, row.AgentSessionID), nil
}

// ListWaitingChats returns the agent session id of every chat with a waiting
// reply.
func (s *SQLiteHeldReplyStore) ListWaitingChats(ctx context.Context) ([]string, error) {
	ids, err := sqlcgen.New(s.db).ListHeldReplyWaitingChats(ctx)
	if err != nil {
		return nil, fmt.Errorf("list chats with waiting replies: %w", err)
	}
	return ids, nil
}

// ListTurns returns one chat's waiting replies in delivery order, without
// their text.
func (s *SQLiteHeldReplyStore) ListTurns(ctx context.Context, agentSessionID string) ([]domain.HeldReplyTurn, error) {
	rows, err := sqlcgen.New(s.db).ListHeldReplyTurns(ctx, agentSessionID)
	if err != nil {
		return nil, fmt.Errorf("list waiting replies of chat: %w", err)
	}
	return mapRows(rows, func(row sqlcgen.ListHeldReplyTurnsRow) domain.HeldReplyTurn { return domain.HeldReplyTurn(row) }), nil
}

// CountUnsettled counts one chat's replies that wait or are being typed.
func (s *SQLiteHeldReplyStore) CountUnsettled(ctx context.Context, agentSessionID string) (int, error) {
	n, err := sqlcgen.New(s.db).CountHeldRepliesUnsettled(ctx, agentSessionID)
	if err != nil {
		return 0, fmt.Errorf("count held replies of chat: %w", err)
	}
	return int(n), nil
}

// ListFilePaths returns the path of every file a held reply still has.
func (s *SQLiteHeldReplyStore) ListFilePaths(ctx context.Context) ([]string, error) {
	rows, err := sqlcgen.New(s.db).ListHeldReplyAttachments(ctx)
	if err != nil {
		return nil, fmt.Errorf("list held reply files: %w", err)
	}
	var paths []string
	for _, encoded := range rows {
		for _, file := range heldAttachments(encoded) {
			paths = append(paths, file.Path)
		}
	}
	return paths, nil
}

// ListByAgentSessionID returns one chat's held replies in delivery order.
func (s *SQLiteHeldReplyStore) ListByAgentSessionID(ctx context.Context, agentSessionID string) ([]domain.HeldReply, error) {
	rows, err := sqlcgen.New(s.db).ListHeldRepliesByAgentSessionID(ctx, agentSessionID)
	if err != nil {
		return nil, fmt.Errorf("list held replies of chat: %w", err)
	}
	return mapRows(rows, func(row sqlcgen.ListHeldRepliesByAgentSessionIDRow) domain.HeldReply {
		return heldReplyFromRow(row.HeldReply, row.AgentSessionID)
	}), nil
}

// MarkDelivering claims a waiting reply for typing. It answers false when the
// reply is no longer waiting, because someone withdrew it.
func (s *SQLiteHeldReplyStore) MarkDelivering(ctx context.Context, id string) (bool, error) {
	n, err := sqlcgen.New(s.db).MarkHeldReplyDelivering(ctx, sqlcgen.MarkHeldReplyDeliveringParams{ID: id, UpdatedAt: sqlutil.TimeNow()})
	if err != nil {
		return false, fmt.Errorf("claim held reply: %w", err)
	}
	return n > 0, nil
}

// UpdateWaitingReason records what a still-waiting reply waits for.
func (s *SQLiteHeldReplyStore) UpdateWaitingReason(ctx context.Context, id, reason string) error {
	err := sqlcgen.New(s.db).UpdateHeldReplyWaitingReason(ctx, sqlcgen.UpdateHeldReplyWaitingReasonParams{ID: id, Reason: reason, UpdatedAt: sqlutil.TimeNow()})
	if err != nil {
		return fmt.Errorf("update held reply reason: %w", err)
	}
	return nil
}

// MarkAsleep takes the right to wake its chat from every waiting reply of one
// chat, because a person stopped it.
func (s *SQLiteHeldReplyStore) MarkAsleep(ctx context.Context, agentSessionID string) error {
	err := sqlcgen.New(s.db).MarkHeldRepliesAsleep(ctx, sqlcgen.MarkHeldRepliesAsleepParams{AgentSessionID: agentSessionID, Reason: domain.HeldReplyAsleep, UpdatedAt: sqlutil.TimeNow()})
	if err != nil {
		return fmt.Errorf("mark held replies asleep: %w", err)
	}
	return nil
}

// UpdateChat moves every held reply of one chat, in order, and its human tasks
// to the chat that replaces it.
func (s *SQLiteHeldReplyStore) UpdateChat(ctx context.Context, oldAgentSessionID, newAgentSessionID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := sqlcgen.New(tx)
	if err := q.UpdateHeldRepliesChat(ctx, sqlcgen.UpdateHeldRepliesChatParams{OldAgentSessionID: oldAgentSessionID, NewAgentSessionID: newAgentSessionID}); err != nil {
		return fmt.Errorf("move held replies to another chat: %w", err)
	}
	if err := q.UpdateHumanTasksChat(ctx, sqlcgen.UpdateHumanTasksChatParams{OldAgentSessionID: oldAgentSessionID, NewAgentSessionID: newAgentSessionID}); err != nil {
		return fmt.Errorf("move human tasks to another chat: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// MarkFilesExpired takes the files from every reply that was settled before a
// time without being delivered, and adds notice to its reason.
func (s *SQLiteHeldReplyStore) MarkFilesExpired(ctx context.Context, settledBefore time.Time, notice string) error {
	err := sqlcgen.New(s.db).MarkHeldReplyFilesExpired(ctx, sqlcgen.MarkHeldReplyFilesExpiredParams{SettledBefore: sqlutil.FormatTime(settledBefore), Notice: notice})
	if err != nil {
		return fmt.Errorf("mark held reply files expired: %w", err)
	}
	return nil
}

// MarkUndelivered settles a reply as failed or unconfirmed. Neither is retried.
func (s *SQLiteHeldReplyStore) MarkUndelivered(ctx context.Context, id string, state domain.HeldReplyState, reason string) error {
	err := sqlcgen.New(s.db).MarkHeldReplyUndelivered(ctx, sqlcgen.MarkHeldReplyUndeliveredParams{ID: id, State: string(state), Reason: reason, UpdatedAt: sqlutil.TimeNow()})
	if err != nil {
		return fmt.Errorf("mark held reply undelivered: %w", err)
	}
	return nil
}

// MarkInterrupted settles the replies a previous daemon was typing when it
// stopped: they may have reached the agent.
func (s *SQLiteHeldReplyStore) MarkInterrupted(ctx context.Context, reason string) error {
	err := sqlcgen.New(s.db).MarkHeldRepliesInterrupted(ctx, sqlcgen.MarkHeldRepliesInterruptedParams{Reason: reason, UpdatedAt: sqlutil.TimeNow()})
	if err != nil {
		return fmt.Errorf("mark held replies interrupted: %w", err)
	}
	return nil
}

// Delete drops a delivered reply and, when it answered a human task, records on
// the task that the agent has it. Deleting a missing one is not an error.
func (s *SQLiteHeldReplyStore) Delete(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q, now := sqlcgen.New(tx), sqlutil.TimeNow()
	if err := q.MarkHumanTaskDelivered(ctx, sqlcgen.MarkHumanTaskDeliveredParams{DeliveredAt: &now, HeldReplyID: id}); err != nil {
		return fmt.Errorf("mark human task delivered: %w", err)
	}
	if err := q.DeleteHeldReply(ctx, id); err != nil {
		return fmt.Errorf("delete held reply: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// DeleteWithdrawn takes a reply back from whichever chat of a session has it,
// and returns it without its chat. A reply that is being typed is
// ErrHeldReplyDelivering; one that is gone is ErrNotFound.
func (s *SQLiteHeldReplyStore) DeleteWithdrawn(ctx context.Context, sessionID, id string) (domain.HeldReply, error) {
	q := sqlcgen.New(s.db)
	row, err := q.DeleteHeldReplyWithdrawn(ctx, sqlcgen.DeleteHeldReplyWithdrawnParams{ID: id, SessionID: sessionID})
	if err == nil {
		return heldReplyFromRow(row, ""), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.HeldReply{}, fmt.Errorf("withdraw held reply: %w", err)
	}
	if _, err := q.GetHeldReplyIDInSession(ctx, sqlcgen.GetHeldReplyIDInSessionParams{ID: id, SessionID: sessionID}); err != nil {
		return domain.HeldReply{}, fmt.Errorf("find held reply to withdraw: %w", notFound(err))
	}
	return domain.HeldReply{}, domain.ErrHeldReplyDelivering
}

func heldReplyFromRow(row sqlcgen.HeldReply, agentSessionID string) domain.HeldReply {
	return domain.HeldReply{
		ID: row.ID, AgentSessionID: agentSessionID, State: domain.HeldReplyState(row.State), Reason: row.Reason,
		Message: row.Message, Attachments: heldAttachments(row.AttachmentsJson), UploaderID: row.UploaderID,
		ShouldWakeIfAsleep: row.ShouldWakeIfAsleep, IsFromCloud: row.IsFromCloud, CreatedAt: textTime(row.CreatedAt),
	}
}

func heldAttachments(encoded string) []domain.HeldAttachment {
	var attachments []domain.HeldAttachment
	// The column is only ever written by Create, so a decode failure means a
	// damaged row; its text is still worth giving back.
	_ = json.Unmarshal([]byte(encoded), &attachments)
	if len(attachments) == 0 {
		return nil
	}
	return attachments
}
