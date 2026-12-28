-- name: CreateCronJob :one
INSERT INTO cron_jobs (id, repo_id, name, prompt, schedule, timezone, agent_name, model, effort, is_enabled, gate_command, should_run_setup_command, is_zero_output, concurrency_policy, managed_by, target_chat_id, max_concurrent_run_count, should_respect_system_load, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING *;

-- name: GetCronJob :one
SELECT * FROM cron_jobs WHERE id = ?;

-- name: ListCronJobs :many
SELECT * FROM cron_jobs ORDER BY name COLLATE NOCASE ASC, created_at DESC;

-- name: ListCronJobsByRepo :many
SELECT * FROM cron_jobs WHERE repo_id = ? ORDER BY name COLLATE NOCASE ASC, created_at DESC;

-- name: ListCronJobsByEnabled :many
SELECT * FROM cron_jobs WHERE is_enabled = 1 ORDER BY created_at ASC;

-- name: UpdateCronJob :one
UPDATE cron_jobs SET
 name = COALESCE(sqlc.narg(name), name),
 prompt = COALESCE(sqlc.narg(prompt), prompt),
 schedule = COALESCE(sqlc.narg(schedule), schedule),
 timezone = CASE WHEN CAST(sqlc.arg(set_timezone) AS BOOLEAN) THEN sqlc.narg(timezone) ELSE timezone END,
 agent_name = COALESCE(sqlc.narg(agent_name), agent_name),
 model = COALESCE(sqlc.narg(model), model),
 effort = COALESCE(sqlc.narg(effort), effort),
 is_enabled = COALESCE(CAST(sqlc.narg(is_enabled) AS BOOLEAN), is_enabled),
 next_run_at = CASE WHEN CAST(sqlc.arg(set_next_run_at) AS BOOLEAN) THEN sqlc.narg(next_run_at) ELSE next_run_at END,
 gate_command = COALESCE(sqlc.narg(gate_command), gate_command),
 should_run_setup_command = COALESCE(CAST(sqlc.narg(should_run_setup_command) AS BOOLEAN), should_run_setup_command),
 is_zero_output = COALESCE(CAST(sqlc.narg(is_zero_output) AS BOOLEAN), is_zero_output),
 concurrency_policy = COALESCE(sqlc.narg(concurrency_policy), concurrency_policy),
 managed_by = COALESCE(sqlc.narg(managed_by), managed_by),
 target_chat_id = COALESCE(sqlc.narg(target_chat_id), target_chat_id),
 max_concurrent_run_count = COALESCE(sqlc.narg(max_concurrent_run_count), max_concurrent_run_count),
 should_respect_system_load = COALESCE(CAST(sqlc.narg(should_respect_system_load) AS BOOLEAN), should_respect_system_load),
 disabled_reason = COALESCE(sqlc.narg(disabled_reason), disabled_reason),
 updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) RETURNING *;

-- name: MarkCronJobFireStarted :execrows
UPDATE cron_jobs SET last_run_session_id = ?, last_run_agent_name = ?, last_run_at = ?, last_run_outcome = NULL, consecutive_failed_fire_count = 0, updated_at = ?, next_run_at = ? WHERE id = ?;

-- name: UpdateCronJobLastRun :execrows
UPDATE cron_jobs SET last_run_at = sqlc.arg(last_run_at), last_run_outcome = sqlc.arg(last_run_outcome), updated_at = sqlc.arg(updated_at),
 last_run_session_id = CASE WHEN CAST(sqlc.narg(last_run_chat_id) AS TEXT) IS NULL THEN COALESCE(sqlc.narg(last_run_session_id), last_run_session_id) END,
 last_run_chat_id = COALESCE(sqlc.narg(last_run_chat_id), last_run_chat_id),
 consecutive_failed_fire_count = CASE WHEN CAST(sqlc.narg(last_run_chat_id) AS TEXT) IS NULL THEN consecutive_failed_fire_count ELSE 0 END,
 next_run_at = CASE WHEN CAST(sqlc.arg(set_next_run_at) AS BOOLEAN) THEN sqlc.narg(next_run_at) ELSE next_run_at END
WHERE id = sqlc.arg(id)
 AND (CAST(sqlc.narg(expected_session_id) AS TEXT) IS NULL OR last_run_session_id = sqlc.narg(expected_session_id) OR (CAST(sqlc.arg(allow_cleared_expected_session_id) AS BOOLEAN) AND last_run_session_id IS NULL));

-- name: RecordCronJobFireFailure :one
UPDATE cron_jobs SET consecutive_failed_fire_count = consecutive_failed_fire_count + 1,
 last_fire_error = sqlc.arg(last_fire_error), last_fire_failed_at = sqlc.arg(last_fire_failed_at), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) RETURNING consecutive_failed_fire_count;

-- name: DeleteCronJob :execrows
DELETE FROM cron_jobs WHERE id = ?;

-- name: UpdateCronJobsDisabledByTargetSession :exec
UPDATE cron_jobs SET is_enabled = 0, next_run_at = NULL, disabled_reason = sqlc.arg(disabled_reason), updated_at = sqlc.arg(updated_at)
WHERE target_chat_id != '' AND target_chat_id IN (SELECT agent_session_id FROM agent_chats WHERE session_id = sqlc.arg(session_id));
