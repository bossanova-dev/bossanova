<!-- GENERATED from the boss CLI by `make gen-skill` — do not edit by hand. Index: ../SKILL.md -->

## Cron Jobs

### `boss cron`

Manage scheduled cron jobs

A cron job is a recurring schedule that starts a NEW SESSION on every fire. Use it to BEGIN work on a schedule — a nightly sweep, a backlog run, a weekly report — where each run is independent and there is nothing in flight to attend to.

The one exception is a job created with `--chat`: it starts no session, and each fire posts the prompt into that orchestrator chat as a new turn.

A cron job is NOT a monitoring tool, and must never be registered to watch a session, chat, pull request or epic that is already running. Three things go wrong: fires OVERLAP, so a slow run is still going when the next one starts; each fire is a fresh session that begins with no memory of what the last one saw; and the job keeps firing long after the work it was watching finished, because nothing about that work can retire a schedule.

To observe work that is already running, address it directly. `boss chats <session-id>` reports whether each chat is still working. `boss chat wait <session-id|chat-id>` blocks in the foreground until one goes idle, bounded by `--timeout`. `boss tail <agent-session-id>` shows what it last said. `boss show <session-id>` and `boss session checks` give session and PR state. To be woken instead of polling, `boss callback add <pr> <trigger> --message <prompt>` fires once when a pull request reaches a chosen state (the PR and trigger are positional; it has no `--on` flag), and `boss broadcast subscribe --on settled` fires when a session reaches an outcome.

### `boss cron add [flags]`

Create a cron job

Create a recurring job. Every fire starts a new session running `--prompt` against `--repo`, so write the prompt as a complete standing instruction: it is read by a fresh agent that cannot see what any previous fire did. Pass `--zero-output` for a job that changes nothing in the repository (a sweep or a report), so no worktree, branch or PR is created for it. A `--gate` command runs before each fire and skips it when it exits non-zero — use one to avoid waking an agent that would find no work to do. `--concurrency` decides what a fire does while the job's previous run is still working: `skip` (the default) skips the fire, `cancel-in-progress` stops the previous run and starts a new one, and `allow-concurrent` starts a new run alongside it — the right choice for a job whose runs each claim their own work, like boss-build. Cap those runs with `--max-concurrent-runs`: a fire is skipped while that many are working, and a run whose PR is in review does not count. `--respect-system-load` makes a scheduled fire wait while the computer is short of processor or memory, checking every minute until the next fire is due. The limits come from its cores and memory.

Pass `--chat <chat-id>` to wake an existing chat instead. The chat must be a coordinator or operator chat in a session on this daemon that is not archived. A fire then creates no session: the prompt arrives in that chat as a new turn, and the worktree, branch and PR settings are ignored. While the chat is working, `skip` skips the fire and `allow-concurrent` queues the turn behind the current one; `cancel-in-progress` is refused. Archiving or deleting the chat's session disables the job.

Do not use this to wait for or monitor something already in flight; see `boss cron` above for why, and for the commands that do that job.

**Flags:**

- `--agent` — Agent runner plugin name (empty = claude)
- `--chat` — Chat ID to post the prompt into on each run, instead of starting a session (a coordinator or operator chat)
- `--concurrency` — What a fire does while the previous run is still working: skip (default), cancel-in-progress, or allow-concurrent
- `--effort` — Agent reasoning effort each fire runs under, such as low or high (empty = plugin default)
- `--enabled` — Whether the job is enabled (default: true)
- `--gate` — Gate command run before each fire (empty = no gate)
- `--max-concurrent-runs` — With --concurrency allow-concurrent, how many runs may work at once; a run in review is not working (0 = no limit) (default: 0)
- `--model` — Agent model id (empty = pinned plugin model, else sonnet for a Claude /boss-plan, /boss-verify or /boss-repair prompt, else the agent's default)
- `--name` — Job name (required)
- `--prompt` — Prompt / plan for each run
- `--prompt-file` — Read the prompt from a file (or '-' for stdin)
- `--repo` — Repository ID (required, unless --chat names a chat on this machine)
- `--respect-system-load` — Wait to start a scheduled run while this computer is short of processor or memory
- `--run-setup` — Run the repo setup script before the agent (default: true)
- `--schedule` — 5-field cron expression or @daily/@hourly/etc (required)
- `--tz` — IANA timezone name (empty = daemon-local)
- `--zero-output` — Run with no worktree, branch, or PR (for jobs that change nothing in this repo)

```bash
# "update dependencies every night" (offset off the herd minute)
boss cron add --repo <repo-id> --name "nightly deps" --schedule "17 3 * * *" --prompt "Review and update outdated dependencies."
# a job that changes nothing in the repo — no worktree, branch or PR
boss cron add --repo <repo-id> --name "backlog triage" --schedule "@weekly" --zero-output --prompt "Triage the open backlog and report."
# a job whose runs claim their own work, so a fire need not wait for the previous run
boss cron add --repo <repo-id> --name "build next ticket" --schedule "@hourly" --concurrency allow-concurrent --prompt "Run /boss-build."
# wake an existing orchestrator chat every weekday morning; no new session
boss cron add --name "morning" --schedule "0 8 * * 1-5" --chat <chat-id> --prompt "Check the open work and report what needs a decision."
```

### `boss cron disable <cron-id>`

Disable a cron job

### `boss cron enable <cron-id>`

Enable a cron job

### `boss cron ls [flags]`

List cron jobs

**Flags:**

- `--json` — Emit a stable JSON schema instead of a table
- `--repo` — Filter by repo ID

### `boss cron remove <cron-id>`

Remove a cron job

### `boss cron run-now <cron-id>`

Fire a cron job immediately

### `boss cron show <cron-id> [flags]`

Show cron job details

**Flags:**

- `--json` — Emit a stable JSON schema instead of text

### `boss cron update <cron-id> [flags]`

Update cron job settings

**Flags:**

- `--agent` — Set the agent runner plugin name
- `--chat` — Set the chat each run posts into (empty string starts a new session on each run again)
- `--concurrency` — Set what a fire does while the previous run is still working: skip, cancel-in-progress, or allow-concurrent (unset preserves current)
- `--effort` — Set the agent reasoning effort (empty string clears it)
- `--enabled` — Enable or disable the job (unset preserves current)
- `--gate` — Set the gate command (empty string clears it)
- `--max-concurrent-runs` — Set how many runs may work at once under allow-concurrent (0 removes the limit; unset preserves current) (default: 0)
- `--model` — Set the agent model id (empty string clears it)
- `--name` — Set job name
- `--prompt` — Set the prompt / plan
- `--prompt-file` — Read a new prompt from a file (or '-' for stdin)
- `--respect-system-load` — Wait to start a scheduled run while this computer is short of processor or memory (unset preserves current)
- `--run-setup` — Run the repo setup script before the agent (unset preserves current)
- `--schedule` — Set the cron schedule
- `--tz` — Set the IANA timezone (empty string clears it)
- `--zero-output` — Run with no worktree, branch, or PR (unset preserves current)
