<!-- GENERATED from the boss CLI by `make gen-skill` — do not edit by hand. Index: ../SKILL.md -->

## Diagnostics

### `boss cost [session-id] [flags]`

Report agent run cost telemetry

**Flags:**

- `--agent` — only include runs for this agent
- `--by` — split token usage by agent, stage, cron or model (repeat or comma-separate); parent and subagent usage are always split
- `--include-all` — include daemon_restart and unknown stop reasons
- `--include-backfilled` — include backfilled rows in aggregate medians
- `--include-open` — include runs without a recorded stop
- `--json` — emit JSON
- `--limit` — list at most this many of the newest runs (0 lists all) (default: 0)
- `--repo` — only include runs for this repo display name
- `--since` — only include runs starting at or after this RFC3339 time or YYYY-MM-DD date
- `--until` — only include runs starting before this RFC3339 time or YYYY-MM-DD date

### `boss env [flags]`

Report this session's boss context and the full CLI + MCP capability inventory

**Flags:**

- `--json` — Emit a stable JSON schema instead of human-readable text

### `boss fix-terminal`

Clear stranded terminal mouse- and focus-reporting modes

### `boss github-usage [flags]`

Report the GitHub calls each cron, stage and daemon subsystem made

**Flags:**

- `--json` — emit JSON
- `--window` — report window ending now, at most 2h (default: 1h0m0s)

### `boss proof`

Hosted review pages and the verification evidence publisher's credentials

### `boss proof hosting`

Show or change whether your organization hosts review pages

### `boss proof hosting off [flags]`

Turn proof hosting off for your organization (owner only)

**Flags:**

- `--org` — Organization id (default: your only organization; required when you belong to several)

### `boss proof hosting on [flags]`

Turn proof hosting on for your organization (owner only)

**Flags:**

- `--org` — Organization id (default: your only organization; required when you belong to several)

### `boss proof hosting status [flags]`

Show whether proof hosting is on, who turned it off, and who can view

**Flags:**

- `--org` — Organization id (default: your only organization; required when you belong to several)

### `boss proof open <pr> [flags]`

Open a pull request's newest review page, key included, in the browser

**Flags:**

- `--print` — Print the URL instead of opening it
- `--repo` — Path to the repository checkout (default: .)

### `boss proof set-secret [proof-anthropic-api-key|proof-cloudflare-api-token] [flags]`

Store a proof secret in the keyring, read from stdin

**Flags:**

- `--check` — Report which proof secrets are set (never prints values) and exit

### `boss repair`

Auto-repair plugin operations

### `boss repair doctor`

Health-check the auto-repair pipeline (plugin loaded, claude on PATH, recent logs, etc.)

Health-checks the auto-repair pipeline. Calls the daemon's `RepairDoctor` RPC and renders a checklist (plugin loaded, `claude` on PATH, recent log files, etc.) plus a recent-logs table — answers "is auto-repair healthy?" without having to grep daemon stderr.

```bash
boss repair doctor
```

### `boss repair start`

(Re-)arm the auto-repair workflow (e.g. after the repair plugin was stopped or restarted)

(Re-)arms the auto-repair workflow. Calls the daemon's `StartRepairWorkflow` RPC, which declares the repair plugin's desired-started state from current settings and ensures the workflow is running. A RUNNING workflow is left untouched (never restarted); a PAUSED one is left for the operator to resume. Use after the repair plugin was stopped or restarted and auto-repair is sitting disarmed — no bossd restart needed.

```bash
boss repair start
```

### `boss session`

Session diagnostics

### `boss session checks <session-id> [flags]`

Show what bossd's display poller saw for this session's CI checks

Shows bossd's persisted view of a session's CI check snapshots, alongside the `DisplayStatus` the daemon computed for each one. Useful when reconciling "why did the TUI think this PR was passing when GitHub says failing?".

`--json` emits `{"snapshots": [...]}` (`[]`, never `null`, when none are recorded yet), newest first and truncated by `--limit` exactly as the text rendering is. Each entry carries `polled_at` (RFC3339 UTC), `head_sha` (the FULL sha — the text rendering abbreviates for width), `computed_status` (the same `DisplayStatus` vocabulary the text rendering prints) and `raw`. `raw` is the daemon's stored payload spliced in as a NESTED JSON value, not an escaped string, so `.snapshots[0].raw.state` reads directly without decoding twice. A payload that does not parse is preserved verbatim under `raw_invalid` (with `raw` null) rather than being dropped or corrupting the envelope.

**Flags:**

- `--json` — Emit a stable JSON schema instead of text
- `--limit` — Number of snapshots to show (newest first) (default: 5)

```bash
boss session checks abc123
boss session checks abc123 --limit 10
# raw is nested JSON, so it is queryable without a second decode
boss session checks abc123 --json | jq '.snapshots[0].raw.check_runs'
```

### `boss session finish [flags]`

Tell the daemon this unattended run is done

Tell the daemon an unattended run is done, so it is finalized now rather than after the idle sweep's long log-silence window. Run it from inside the session: the session defaults to `BOSS_SESSION_ID` and the requesting chat to `BOSS_AGENT_SESSION_ID`; `--session` and `--chat` override them, and both are required after defaulting. The requesting chat must be one of the session's chats. A Blocked run accepts a finish only from its own run chat, and only for the block it is in now.

The daemon records the request and runs the run's normal finalize (outcome recorded, session cleaned up) once every chat is idle, the requesting chat has settled, and every agent log of the session has been quiet for a minute. The quiet-log window is what protects background agents, which keep writing after the chat reads idle. The caller's own request is therefore always pending: the text form prints `finish pending (waiting on <chat>)` (or `finished`), and `--json` emits `{"outcome": "pending"|"finished", "blocking_agent_session_id": ...}`.

`--blocked` reports that the run ended blocked on a person, with an optional one-line `--reason`. Finalize then leaves the PR draft and moves the session to Blocked with that reason instead of marking the PR ready. For a run that has not finalized yet, the daemon writes the report to the session before deferring, so whichever finalize reaches the run (this finish, the Stop-hook gate, or the idle sweep, even after a daemon restart) uses it. A blocked report after finalize has already run is refused, except from a Blocked run's own chat.

From Blocked, a plain finish readies the PR and resets the repair budget, and `--blocked` blocks the run again with the new reason and keeps the PR draft. Nothing is written to the session until the finish runs.

Only unattended runs can be finished. A pending finish lives in daemon memory: a new chat in the session cancels it, and a daemon restart drops it. The idle sweep then reaps a run that is not Blocked. Nothing reaps a Blocked run, so after a dropped finish it stays Blocked with its old reason; run the finish again. This command requires a local daemon and returns a non-zero exit status on errors.

**Flags:**

- `--blocked` — The run ended blocked on a person: finalize leaves its PR draft and blocks the session
- `--chat` — Requesting chat id (default BOSS_AGENT_SESSION_ID)
- `--json` — Emit {"outcome","blocking_agent_session_id"} as JSON on stdout
- `--reason` — Why the run is blocked (with --blocked)
- `--session` — Session id (default BOSS_SESSION_ID)

```bash
boss session finish
boss session finish --json
boss session finish --blocked --reason "review left an unresolved P1" --json
```

### `boss session fold [session-id]`

Make one pull request of a session's parts again

Make one pull request again of the parts a session split its work into. Its commits go onto the lowest part that is still open, and the sessions of the parts in between are archived. Commit and push first. Local daemon only.

```bash
boss session fold abc123
```

### `boss session label <session-id> [flags]`

Attach, remove, or replace labels on a session

**Flags:**

- `--add` — Add label(s) by name or ID
- `--clear` — Remove all labels from the session
- `--json` — Emit a stable JSON schema instead of text
- `--remove` — Remove label(s) by name or ID
- `--set` — Replace all labels on the session with these names or IDs

### `boss session link-pr <session-id> <pr-number-or-url>`

Attach an existing pull request to a session

Attach an existing GitHub PR to a session. Use this to repair cron sessions where the agent already committed, pushed, and opened a PR before bossd finalized the run.

```bash
boss session link-pr abc123 477
boss session link-pr abc123 https://github.com/owner/repo/pull/477
```

### `boss session mcp <chat-id> [flags]`

Show which MCP servers this chat's agent actually resolved, with tools and source

**Flags:**

- `--json` — Emit a stable JSON schema instead of text
- `--tools` — Include each server's resolved tool names

### `boss session move <session-id> [flags]`

Move a session to another of your computers

Move a session to another of your computers, for example before this one sleeps. Its chats, its commits and its uncommitted files go along, end-to-end encrypted. Its agents stop here and go on there, in the same conversations. A quick chat works in the repository's own folder, so it moves without files: what it changed and did not push stays behind. Files git ignores go along only when nothing else has them; what a tool makes again is made again there. Both computers have to be online and signed in to the same account. A session that can't move stays as it is, and the command says why. Only Claude Code and Codex conversations can move. Local daemon only.

**Flags:**

- `--check` — only say whether it could move
- `--to` — the computer to move it to, by name or id

```bash
boss session move abc123 --to build-box
boss session move abc123 --to build-box --check
```

### `boss session pause <session-id> [flags]`

Pause automatic repair on a session

Pause automatic repair on one session until it is resumed. Manual repair still runs. A repair already running keeps going; Retry or run resume also releases the hold. Other sessions in the repository keep repairing. Repeating the command is safe.

**Flags:**

- `--json` — Emit the session as JSON instead of text

```bash
boss session pause abc123
boss session pause abc123 --json
```

### `boss session phase [<name>] [flags]`

Report the current working phase of a chat

Report what a working chat is doing. Supply exactly one phase name or `--clear`. The chat defaults to `BOSS_AGENT_SESSION_ID` and the session to `BOSS_SESSION_ID`; `--chat` and `--session` override them. Conventional phases are `planning`, `building`, `reviewing`, `verifying`, `repairing`, and `releasing`. Free text is allowed: at most 20 printable characters on one line, with surrounding whitespace trimmed.

Phases are stored in memory and shown only while the chat is working. The first idle or stopped heartbeat clears the phase, including when a turn ends while background agents continue. A daemon restart also loses it; report again at the next stage boundary. This command requires a local daemon and returns a non-zero exit status on errors.

**Flags:**

- `--chat` — Chat id (default BOSS_AGENT_SESSION_ID)
- `--clear` — Clear the current working phase
- `--session` — Session id (default BOSS_SESSION_ID)

```bash
boss session phase reviewing
boss session phase 'fixing ci' --session abc123 --chat chat123
boss session phase --clear
```

### `boss session refresh-pr [session-id] [flags]`

Refresh one session's cached pull request status

**Flags:**

- `--pr` — Pull request number to refresh (default: 0)

### `boss session resume <session-id> [flags]`

Resume automatic repair on a session

Resume automatic repair on a paused session. Repeating the command is safe. The repository automatic repair setting still applies.

**Flags:**

- `--json` — Emit the session as JSON instead of text

```bash
boss session resume abc123
boss session resume abc123 --json
```

### `boss session serve`

Run the repo serve command and report its service links

### `boss session serve start [session-id] [flags]`

Start the repo serve command

**Flags:**

- `--json` — Emit a stable JSON schema instead of text
- `--wait` — Wait for at least one service link (for example 30s) (default: 0s)

### `boss session serve status [session-id] [flags]`

Show serve state and service links

**Flags:**

- `--json` — Emit a stable JSON schema instead of text

### `boss session serve stop [session-id] [flags]`

Stop the repo serve command

**Flags:**

- `--json` — Emit a stable JSON schema instead of text

### `boss session set-parent <session-id> <epic-ticket-id>`

Record the epic an epic run adopted a session into

Nest a session under an epic's ticket. An epic run records this for a session it adopts instead of creating; sessions it creates carry it already. Nesting from an orchestrator, a tracker sub-issue or a stacked PR needs no command. Local daemon only.

```bash
boss session set-parent abc123 ENG-40
```

### `boss session set-rank <session-id> <issue-id> [flags]`

Store a linked ticket's tracker rank (local daemon only)

**Flags:**

- `--rank-json` — Rank JSON from list-planned, or - for stdin

### `boss session set-tracker <session-id> <issue-id>`

Link a session to a tracker issue (sets or corrects the link)

Link a session to a tracker issue, or correct a wrong link. The id must name an open issue the repo's tracker returns; the URL is the tracker's. bossd also links from a leading `[ID]` in the PR or session title or an id segment in the branch name. Local daemon only. GitHub-tracker repos accept GH-N, #N, N or the issue URL; quote #N in the shell.

```bash
boss session set-tracker abc123 ENG-42
boss session set-tracker abc123 GH-12
```

### `boss session split [session-id] [flags]`

End a session's pull request and go on in the next one

End a session's pull request where it is and go on in the next one, for work that is easier to review in parts. The pull request is named with --finished and put up for review, and a session of its own looks after it. This session, with its chat and worktree, moves to a new branch with a draft pull request stacked on it. Uncommitted files come along. Commit and push the finished part first. An agent stops at four parts by itself; --asked-for goes on when a person wants more. Local daemon only.

**Flags:**

- `--asked-for` — a person asked for this part (needed for a fifth and later)
- `--finished` — what the finished part does, as its pull request's title

```bash
boss session split --finished "Add a rounding helper"
boss session split abc123 --finished "Use it at checkout" --asked-for
```

### `boss session stack-on <session-id> <pr-number|default>`

Stack a session's pull request on another open one

Move a session's branch and pull request onto another open pull request, for work that needs code only that one has. The session's own commits are replayed there, so its pull request shows just its own change. bossd then keeps it in place: it follows the one below when that has changed and passed, and moves to the default branch when that merges. Pass default to take it off again. Commit and push first. Local daemon only.

```bash
boss session stack-on abc123 5512
boss session stack-on abc123 default
```

### `boss tail [source...] [flags]`

Tail daemon and agent logs

Prints recent logs without needing to locate them on disk. It defaults to bossd; pass boss or bosso to select another service, or --all to merge all three by timestamp. Pass an agent-session id to read that agent's log from the agent-logs directory instead — both formats are read, the raw tmux capture an interactive chat writes and the JSON lines a headless run writes. Naming several sources interleaves them by timestamp. Use -f to follow new output. Raw non-JSON diagnostics always remain visible, including when filtering, and agent output carries no level so it is never filtered out.

**Flags:**

- `--all` — merge every service log
- `--follow`, `-f` — keep reading as the log grows
- `--json` — emit one parseable JSON object per line
- `--level` — only records at this level
- `--lines`, `-n` — physical lines to read per source before filtering (default: 10)
- `--plugin` — only records from this plugin
- `--repo` — only records for this repo

```bash
boss tail
boss tail -f
boss tail --all -n 50
# Follow one agent session's log
boss tail 3f2a1b4c-5d6e-4f70-8a91-b2c3d4e5f607 -f
# Interleave daemon and agent output
boss tail bossd 3f2a1b4c-5d6e-4f70-8a91-b2c3d4e5f607
boss tail --plugin dependabot
boss tail --json | jq 'select(.level=="error")'
```
