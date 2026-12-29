-- name: GetPlanLeft :one
SELECT * FROM plan_left WHERE account_id = ?;

-- name: UpsertPlanLeft :exec
INSERT INTO plan_left (account_id, weekly_work, answered_reset_at, tickets) VALUES (?, ?, ?, ?)
ON CONFLICT (account_id) DO UPDATE SET
    weekly_work = excluded.weekly_work, answered_reset_at = excluded.answered_reset_at, tickets = excluded.tickets;

-- Work weighs each kind of token by its price against uncached input.
-- name: ListTicketBuilds :many
SELECT s.repo_id, CAST(COALESCE(s.tracker_id, '') AS TEXT) AS ticket_id,
       CAST(SUM(COALESCE(ar.input_token_count, 0) + 0.1 * COALESCE(ar.cache_read_token_count, 0)
         + 1.25 * COALESCE(ar.cache_creation_token_count, 0) + 5.0 * COALESCE(ar.output_token_count, 0)) AS REAL) AS work
  FROM agent_runs ar JOIN sessions s ON s.id = ar.session_id
 WHERE s.created_at >= ?
 GROUP BY s.id
HAVING MAX(ar.terminal_state IN ('REVIEW_READY', 'PARTIAL')) = 1 AND work > 0
 ORDER BY s.created_at DESC;

-- name: GetAccountWork :one
SELECT CAST(COALESCE(SUM(COALESCE(ar.input_token_count, 0) + 0.1 * COALESCE(ar.cache_read_token_count, 0)
         + 1.25 * COALESCE(ar.cache_creation_token_count, 0) + 5.0 * COALESCE(ar.output_token_count, 0)), 0) AS REAL) AS work
  FROM agent_runs ar JOIN sessions s ON s.id = ar.session_id
  LEFT JOIN agent_chats ac ON ac.agent_session_id = ar.agent_session_id
 WHERE COALESCE(ac.account_id, s.account_id) = sqlc.arg(account_id) AND ar.started_at >= sqlc.arg(since);
