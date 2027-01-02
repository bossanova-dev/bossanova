package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/recurser/bossalib/contract/cloud/sqlutil"
	"github.com/recurser/bossd/internal/domain"
)

// SessionRowStore reads a session's rows as the database holds them, and puts
// them into the database of another computer. It bypasses sqlc because the two
// may run different versions: what counts is the columns both of them have.
type SessionRowStore struct {
	db *sql.DB
}

// NewSessionRowStore creates a SQLite-backed SessionRowStore.
func NewSessionRowStore(db *sql.DB) *SessionRowStore { return &SessionRowStore{db: db} }

type sessionRows struct {
	Tables map[string][]map[string]any `json:"tables"`
	// Labels are names, since each computer has its own label ids.
	Labels []string `json:"labels"`
	// Accounts maps the account ids in the rows to the ids that all of the
	// person's computers know a synced account by.
	Accounts map[string]string `json:"accounts"`
}

// movedTable is a table that goes along with a session.
type movedTable struct {
	name string
	// query selects the session's rows, in the order they were made.
	query string
	// local columns only mean something on the computer they were written on.
	local []string
	// accounts columns hold an account id.
	accounts []string
}

const chatsOfSession = "(SELECT agent_session_id FROM agent_chats WHERE session_id = ?)"

// movedTables is in the order the rows have to be made in.
var movedTables = []movedTable{
	{
		name: "sessions", query: "SELECT * FROM sessions WHERE id = ?",
		local: []string{
			"archived_at", "cron_job_id", "hook_token", "list_rank", "parent_session_id",
			"rotation_resume_at", "split_from_session_id", "tmux_session_name",
		},
		accounts: []string{"account_id", "subagent_account_id"},
	},
	{
		name: "agent_chats", query: "SELECT * FROM agent_chats WHERE session_id = ? ORDER BY rowid",
		local: []string{"tmux_session_name"}, accounts: []string{"account_id", "subagent_account_id"},
	},
	{
		name:  "chat_handovers",
		query: "SELECT * FROM chat_handovers WHERE chat_id IN (SELECT id FROM agent_chats WHERE session_id = ?) ORDER BY id",
		local: []string{"id"}, accounts: []string{"from_account_id"},
	},
	{name: "chat_limit_waits", query: "SELECT * FROM chat_limit_waits WHERE session_id = ?"},
	{
		// One that is being delivered is not a wait any more.
		name:  "github_callbacks",
		query: "SELECT * FROM github_callbacks WHERE state = 'active' AND target_chat_id IN " + chatsOfSession,
		local: []string{"lease_owner", "lease_deadline_at", "blocked_github_callback_id"},
	},
}

// Get returns the session's rows, encoded for Create on another computer, or
// domain.ErrNotFound.
func (s *SessionRowStore) Get(ctx context.Context, sessionID string) ([]byte, error) {
	out := sessionRows{Tables: map[string][]map[string]any{}, Accounts: map[string]string{}}
	for _, table := range movedTables {
		rows, err := s.selectRows(ctx, table.query, sessionID)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", table.name, err)
		}
		for _, row := range rows {
			for _, column := range table.accounts {
				if id, ok := row[column].(string); ok && id != "" {
					out.Accounts[id] = ""
				}
			}
			for _, column := range table.local {
				delete(row, column)
			}
		}
		out.Tables[table.name] = rows
	}
	if len(out.Tables["sessions"]) == 0 {
		return nil, domain.ErrNotFound
	}
	for id := range out.Accounts {
		var synced string
		err := s.db.QueryRowContext(ctx, "SELECT synced_agent_account_id FROM agent_accounts WHERE id = ?", id).Scan(&synced)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("read an account: %w", err)
		}
		out.Accounts[id] = synced
	}
	labels, err := s.selectRows(ctx, "SELECT l.name FROM session_label_assignments a JOIN session_labels l ON l.id = a.label_id WHERE a.session_id = ?", sessionID)
	if err != nil {
		return nil, fmt.Errorf("read labels: %w", err)
	}
	for _, label := range labels {
		if name, ok := label["name"].(string); ok {
			out.Labels = append(out.Labels, name)
		}
	}
	return json.Marshal(out)
}

func (s *SessionRowStore) selectRows(ctx context.Context, query, sessionID string) ([]map[string]any, error) {
	rows, err := s.db.QueryContext(ctx, query, sessionID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for rows.Next() {
		values := make([]any, len(columns))
		targets := make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(columns))
		for i, column := range columns {
			if raw, ok := values[i].([]byte); ok {
				values[i] = string(raw)
			}
			row[column] = values[i]
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// Create makes the session encoded by Get on this computer, where it is in
// place's repository and folder. A label or account this computer does
// not have is left out. The rows come from one of the person's own computers.
func (s *SessionRowStore) Create(ctx context.Context, sessionID string, encoded []byte, place domain.SessionPlace) error {
	var in sessionRows
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&in); err != nil {
		return fmt.Errorf("read the moved session: %w", err)
	}
	if sessions := in.Tables["sessions"]; len(sessions) != 1 || sessions[0]["id"] != sessionID {
		return errors.New("read the moved session: it is not the one that was asked for")
	}
	set := map[string]map[string]any{
		"sessions":    {"repo_id": place.RepoID, "worktree_path": place.WorktreePath, "setup_error": place.SetupError, "worktree_created_at": folderMadeAt(place)},
		"agent_chats": {"session_id": sessionID},
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	accounts, err := localAccounts(ctx, tx, in.Accounts)
	if err != nil {
		return err
	}
	for _, table := range movedTables {
		known, err := columnsOf(ctx, tx, table.name)
		if err != nil {
			return err
		}
		for _, row := range in.Tables[table.name] {
			for _, column := range table.local {
				delete(row, column)
			}
			for _, column := range table.accounts {
				id, _ := row[column].(string)
				if row[column] = nil; accounts[id] != "" {
					row[column] = accounts[id]
				}
			}
			for column, value := range set[table.name] {
				row[column] = value
			}
			if err := insertRow(ctx, tx, table.name, known, row); err != nil {
				return fmt.Errorf("add to %s: %w", table.name, err)
			}
		}
	}
	for _, name := range in.Labels {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO session_label_assignments (session_id, label_id)
			SELECT ?, id FROM session_labels WHERE name = ?`, sessionID, name); err != nil {
			return fmt.Errorf("add a label: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// folderMadeAt is when the session's folder was made for it, or nil when it
// works in the repository's own.
func folderMadeAt(place domain.SessionPlace) any {
	if place.IsRepoFolder {
		return nil
	}
	return sqlutil.FormatTime(time.Now())
}

// localAccounts finds this computer's own id of each synced account.
func localAccounts(ctx context.Context, tx *sql.Tx, synced map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for theirs, id := range synced {
		if id == "" {
			continue
		}
		var ours string
		err := tx.QueryRowContext(ctx, "SELECT id FROM agent_accounts WHERE synced_agent_account_id = ?", id).Scan(&ours)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("find an account: %w", err)
		}
		out[theirs] = ours
	}
	return out, nil
}

func columnsOf(ctx context.Context, tx *sql.Tx, table string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, fmt.Errorf("read the columns of %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// insertRow adds row's known columns to table. The statement is made of names
// this database gave; what came from outside goes in as values only.
func insertRow(ctx context.Context, tx *sql.Tx, table string, known []string, row map[string]any) error {
	var columns []string
	var values []any
	for _, column := range known {
		if value, ok := row[column]; ok {
			columns, values = append(columns, column), append(values, value)
		}
	}
	marks := strings.Join(slices.Repeat([]string{"?"}, len(values)), ", ")
	statement := "INSERT INTO " + table + " (" + strings.Join(columns, ", ") + ") VALUES (" + marks + ")" // #nosec G202 -- see above
	_, err := tx.ExecContext(ctx, statement, values...)
	return err
}
