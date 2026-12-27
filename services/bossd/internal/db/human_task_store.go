package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"

	"github.com/recurser/bossd/internal/db/sqlcgen"
	"github.com/recurser/bossd/internal/domain"
)

// goneReason explains an answer whose held reply was withdrawn, or went when its
// chat was put away.
const goneReason = "The answer was taken back, or its chat put away, before the agent got it"

// SQLiteHumanTaskStore keeps what agent chats asked a person for.
type SQLiteHumanTaskStore struct {
	db *sql.DB
}

// NewHumanTaskStore creates a SQLite-backed human task store.
func NewHumanTaskStore(db *sql.DB) *SQLiteHumanTaskStore { return &SQLiteHumanTaskStore{db: db} }

// Create records an open task and reports whether it is new: a repeated
// idempotency key gives back the first one. A chat that is gone, trashed or in
// an archived session is ErrNotFound.
func (s *SQLiteHumanTaskStore) Create(ctx context.Context, p domain.CreateHumanTaskParams) (domain.HumanTask, bool, error) {
	p, err := p.Normalized()
	if err != nil {
		return domain.HumanTask{}, false, err
	}
	id, err := sqlutil.NewID()
	if err != nil {
		return domain.HumanTask{}, false, fmt.Errorf("new human task id: %w", err)
	}
	options, err := json.Marshal(p.Options)
	if err != nil {
		return domain.HumanTask{}, false, fmt.Errorf("encode human task options: %w", err)
	}
	isNew := true
	task, err := s.inTx(ctx, func(q *sqlcgen.Queries) (string, error) {
		if p.IdempotencyKey != "" {
			first, err := q.GetHumanTaskIDByIdempotencyKey(ctx, sqlcgen.GetHumanTaskIDByIdempotencyKeyParams{AgentSessionID: p.AgentSessionID, IdempotencyKey: p.IdempotencyKey})
			if err == nil {
				isNew = false
				return first, nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return "", fmt.Errorf("find human task by idempotency key: %w", err)
			}
		}
		open, err := q.CountHumanTasksOpen(ctx, p.AgentSessionID)
		if err != nil {
			return "", fmt.Errorf("count open human tasks: %w", err)
		}
		if open >= domain.MaxOpenHumanTasks {
			return "", domain.ErrTooManyHumanTasks
		}
		n, err := q.CreateHumanTask(ctx, sqlcgen.CreateHumanTaskParams{
			ID: id, AgentSessionID: p.AgentSessionID, Title: p.Title, Body: p.Body, OptionsJson: string(options),
			IdempotencyKey: p.IdempotencyKey, AssigneeUserID: p.Assignee.UserID, AssigneeName: p.Assignee.Name, CreatedAt: sqlutil.TimeNow(),
		})
		if err != nil {
			return "", fmt.Errorf("create human task: %w", err)
		}
		if n == 0 {
			return "", notFound(sql.ErrNoRows)
		}
		return id, nil
	})
	return task, isNew && err == nil, err
}

// Get returns one task of a live chat, or ErrNotFound.
func (s *SQLiteHumanTaskStore) Get(ctx context.Context, id string) (domain.HumanTask, error) {
	return getHumanTask(ctx, sqlcgen.New(s.db), id)
}

func getHumanTask(ctx context.Context, q *sqlcgen.Queries, id string) (domain.HumanTask, error) {
	row, err := q.GetHumanTask(ctx, id)
	if err != nil {
		return domain.HumanTask{}, fmt.Errorf("get human task: %w", notFound(err))
	}
	return humanTaskFromRow(sqlcgen.ListHumanTasksRow(row)), nil
}

// List returns the tasks of one session, or of every session when sessionID is
// empty, oldest first.
func (s *SQLiteHumanTaskStore) List(ctx context.Context, sessionID string, shouldIncludeClosed bool) ([]domain.HumanTask, error) {
	rows, err := sqlcgen.New(s.db).ListHumanTasks(ctx, sqlcgen.ListHumanTasksParams{SessionID: sessionID, ShouldIncludeClosed: shouldIncludeClosed})
	if err != nil {
		return nil, fmt.Errorf("list human tasks: %w", err)
	}
	return mapRows(rows, humanTaskFromRow), nil
}

// MarkClosed answers or cancels an open task and, in the same transaction,
// queues what its chat is told, so neither happens without the other. A task
// that is not open is ErrHumanTaskClosed.
func (s *SQLiteHumanTaskStore) MarkClosed(ctx context.Context, c domain.HumanTaskClose) (domain.HumanTask, error) {
	c, err := c.Normalized()
	if err != nil {
		return domain.HumanTask{}, err
	}
	replyID, err := sqlutil.NewID()
	if err != nil {
		return domain.HumanTask{}, fmt.Errorf("new held reply id: %w", err)
	}
	return s.inTx(ctx, func(q *sqlcgen.Queries) (string, error) {
		task, err := getOpenHumanTask(ctx, q, c.ID, c.AgentSessionID)
		if err != nil {
			return "", err
		}
		now := sqlutil.TimeNow()
		if c.Message == nil {
			replyID = ""
		} else {
			n, err := q.CreateHeldReply(ctx, sqlcgen.CreateHeldReplyParams{
				ID: replyID, AgentSessionID: task.AgentSessionID, Message: c.Message(task), AttachmentsJson: "[]",
				ShouldWakeIfAsleep: true, IsFromCloud: c.IsFromCloud, CreatedAt: now,
			})
			if err != nil {
				return "", fmt.Errorf("queue human task answer: %w", err)
			}
			if n == 0 {
				return "", notFound(sql.ErrNoRows)
			}
		}
		if _, err := q.MarkHumanTaskClosed(ctx, sqlcgen.MarkHumanTaskClosedParams{
			ID: c.ID, State: string(c.State), Answer: c.Answer, AnsweredByAgentSessionID: c.AnsweredBy,
			ConfidenceReason: c.ConfidenceReason, HeldReplyID: replyID, ClosedAt: &now,
		}); err != nil {
			return "", fmt.Errorf("close human task: %w", err)
		}
		return c.ID, nil
	})
}

// UpdateAssignee hands an open task to a member, or back to the machine's owner.
// A task that is not open is ErrHumanTaskClosed.
func (s *SQLiteHumanTaskStore) UpdateAssignee(ctx context.Context, a domain.HumanTaskAssignment) (domain.HumanTask, error) {
	return s.inTx(ctx, func(q *sqlcgen.Queries) (string, error) {
		if _, err := getOpenHumanTask(ctx, q, a.ID, a.AgentSessionID); err != nil {
			return "", err
		}
		if _, err := q.UpdateHumanTaskAssignee(ctx, sqlcgen.UpdateHumanTaskAssigneeParams{ID: a.ID, AssigneeUserID: a.Member.UserID, AssigneeName: a.Member.Name}); err != nil {
			return "", fmt.Errorf("assign human task: %w", err)
		}
		return a.ID, nil
	})
}

// getOpenHumanTask reads a task that may still change, as CheckOpen has it.
func getOpenHumanTask(ctx context.Context, q *sqlcgen.Queries, id, chatID string) (domain.HumanTask, error) {
	task, err := getHumanTask(ctx, q, id)
	if err != nil {
		return domain.HumanTask{}, err
	}
	if err := task.CheckOpen(chatID); err != nil {
		return domain.HumanTask{}, err
	}
	return task, nil
}

// inTx runs do and reads back the task it returns the id of. It reads before it
// commits, so a change that was stored is never reported as failed.
func (s *SQLiteHumanTaskStore) inTx(ctx context.Context, do func(*sqlcgen.Queries) (id string, err error)) (domain.HumanTask, error) {
	conn, err := beginImmediate(ctx, s.db, "human_task")
	if err != nil {
		return domain.HumanTask{}, err
	}
	committed := false
	defer closeImmediate(ctx, conn, &committed)
	q := sqlcgen.New(conn)
	id, err := do(q)
	if err != nil {
		return domain.HumanTask{}, err
	}
	task, err := getHumanTask(ctx, q, id)
	if err != nil {
		return domain.HumanTask{}, err
	}
	if err := execCommit(ctx, conn); err != nil {
		return domain.HumanTask{}, fmt.Errorf("commit human task: %w", err)
	}
	committed = true
	return task, nil
}

func humanTaskFromRow(row sqlcgen.ListHumanTasksRow) domain.HumanTask {
	t := row.HumanTask
	task := domain.HumanTask{
		ID: t.ID, RepoID: row.RepoID, SessionID: row.SessionID, AgentSessionID: row.AgentSessionID,
		Title: t.Title, Body: t.Body, State: domain.HumanTaskState(t.State), CreatedAt: textTime(t.CreatedAt),
		Answer: t.Answer, AnsweredBy: t.AnsweredByAgentSessionID, ConfidenceReason: t.ConfidenceReason,
		Assignee: domain.TeamMember{UserID: t.AssigneeUserID, Name: t.AssigneeName},
	}
	// Only Create writes the column, so a decode failure means a damaged row;
	// the task can still be answered in words.
	_ = json.Unmarshal([]byte(t.OptionsJson), &task.Options)
	if t.ClosedAt != nil {
		at := textTime(*t.ClosedAt)
		task.ClosedAt = &at
	}
	switch {
	case t.HeldReplyID == "":
	case t.DeliveredAt != nil:
		task.Delivery = domain.HumanTaskDelivered
	case row.HeldState != "":
		task.Delivery, task.DeliveryReason = domain.HeldReplyState(row.HeldState), row.HeldReason
	default:
		task.Delivery, task.DeliveryReason = domain.HeldReplyFailed, goneReason
	}
	return task
}
