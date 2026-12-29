<!-- GENERATED from the boss CLI by `make gen-skill` — do not edit by hand. Index: ../SKILL.md -->

## Session Management

### `boss archive <session-id> [flags]`

Archive a session (keep branch, remove worktree)

**Flags:**

- `--discard-files` — Archive even though it permanently deletes files that exist nowhere else
- `--force` — Archive now even if a chat in the session is still working
- `--json` — Emit a stable JSON envelope instead of human-readable text

```bash
boss archive abc123
```

### `boss attach <session-id>`

Attach to a running session

Attaches to a running session's terminal.

```bash
boss attach abc123
```

### `boss chats <session-id> [flags]`

List chats in a session with their status and last output time

Lists a session's chats with ID, TITLE, CREATED, STATUS and LAST OUTPUT (`boss show` prints the same table). STATUS is the bare chat-status name (IDLE, WORKING, QUESTION, STOPPED, LIMITED, WAITING, UNSPECIFIED); a WAITING chat also shows its reason. A chat with no cached status reads UNSPECIFIED, which means unknown, not settled; so does a status a newer daemon reports that this build has no name for, so the value is never a bare number. Use --json for one object per chat carrying agent_session_id, title, created_at, status, last_output_at and waiting_reason, with timestamps in RFC3339. No settled/not-settled boolean is emitted -- the threshold belongs to the caller. Mind what last_output_at means: while a chat is WORKING it is the fetch time, so every working chat in one read shares it, and it only freezes at the true last output once the chat is IDLE. Gate on IDLE together with a stale last_output_at; staleness alone proves nothing. If the status read fails -- a daemon too old to serve the call -- table mode prints rows with `?` plus one stderr line and exits 0, while --json exits 1 with {error:{code: CHAT_STATUS_UNAVAILABLE, ...}} and no chats array, so an unavailable status can never be misread as a settled one. (Both --remote and --host return real statuses: --remote proxies the read to the session's owning daemon, --host tunnels to a local one.)

**Flags:**

- `--json` — Emit a stable JSON envelope instead of human-readable text

```bash
boss chats abc123
# Machine-readable rows for a settled-green merge gate
boss chats abc123 --json
```

### `boss label`

Manage colored session labels

### `boss label create <name> [flags]`

Create a new session label

**Flags:**

- `--color` — Hex color (#rrggbb) or preset name (red, orange, yellow, green, teal, blue, indigo, purple, pink, gray)
- `--description` — Optional description
- `--json` — Emit a stable JSON schema instead of text

### `boss label delete <id-or-name> [flags]`

Alias: `boss label rm`

Delete a session label

**Flags:**

- `--json` — Emit a stable JSON schema instead of text

### `boss label ls [flags]`

Alias: `boss label list`

List session labels

**Flags:**

- `--json` — Emit a stable JSON schema instead of a table

### `boss label update <id-or-name> [flags]`

Update a session label

**Flags:**

- `--color` — New hex color (#rrggbb) or preset name
- `--description` — New description
- `--json` — Emit a stable JSON schema instead of text
- `--name` — New label name

### `boss ls [flags]`

List sessions (non-interactive)

An extra `AGENT` column appears only when at least one listed session uses an agent that differs from the user's `Settings.DefaultAgent`. In the common single-agent case the column is hidden so the table stays compact.

`--json` emits `{"sessions": [...]}` — never `null`, and never the human "No sessions found." line, so a driver decodes one shape whether or not anything matched. Each row carries `id`, `title`, `state`, `repo_id`, `agent`, `pr_number`, `pr_url`, `branch`, `created_at` and `updated_at`. `state` is the enum NAME with its `SESSION_STATE_` prefix trimmed (`RUNNING`, `READY_FOR_REVIEW`, …), never the numeric value, so a caller is not coupled to proto field ordering; it is the same vocabulary `--state` accepts. `pr_number` is `null` rather than 0 for a session with no PR. Timestamps are RFC3339 in UTC. `--repo`, `--state` and `--archived` filter identically with and without `--json` — the flag changes rendering only, never the query.

**Flags:**

- `--all-daemons` — List live sessions from every daemon reachable through the orchestrator
- `--archived` — Include archived sessions
- `--json` — Emit a stable JSON schema instead of a table
- `--label` — Filter by label name or ID
- `--repo` — Filter by repo ID
- `--state` — Filter by state(s)
- `--tree` — Nest sub-sessions under their parent, with a rollup for each parent

```bash
boss ls
boss ls --repo my-repo --state running,paused
boss ls --archived
boss ls --json | jq -r '.sessions[] | select(.state=="READY_FOR_REVIEW") | .pr_url'
```

### `boss merge <session-id> [flags]`

Merge a session's pull request (or its local-only branch)

Merges the session's pull request through the daemon, which owns the merge gate, the per-repo merge serialization, and the merge-strategy resolution. A session with no PR takes the local-only-branch merge path. Prompts for confirmation unless -y/--yes is given; when the gate refuses, the command exits non-zero with the daemon's `merge blocked: gate=<slug>` message naming the gate that stopped it. Use --json for a machine-readable envelope: success prints {session, pr, detail}, failure prints {error:{code, connect_code, message}} on stdout with a stable `code` such as MERGE_STRATEGY_INCOMPATIBLE, FAILED_PRECONDITION or NOT_FOUND, so a driver can branch on the outcome without matching message text. Every failure still exits 1; the code, not the exit status, is the discriminator. Local PR merges pin the session's displayed head automatically and require boss/verify to have passed that head. --match-head <sha> overrides the pin with a 40-hex commit; HEAD_MISMATCH refuses a moved head. A PR whose latest commit is not known yet cannot merge without --match-head. NO_VERDICT means run verify or use --approve to record a head-pinned operator approval and merge. STACKED_BELOW names the open pull requests under this one in its GitHub stack; merge those first. Plain --remote merges remain unpinned until the stream supports head pins; --remote --approve uses the pinned operator merge path.

**Flags:**

- `--approve` — Record a head-pinned operator approval before merging
- `--json` — Emit a stable JSON envelope instead of human-readable text (requires --yes)
- `--match-head` — Refuse the merge unless the PR head is exactly this commit SHA (40 hex)
- `--yes`, `-y` — Skip confirmation prompt

```bash
boss merge abc123
# Skip the confirmation prompt (unattended callers)
boss merge abc123 --yes
# Machine-readable envelope; --json requires --yes
boss merge abc123 --yes --json
# Merge only if the PR head is still the commit you verified
boss merge abc123 --yes --json --match-head <sha>
```

### `boss new [flags]`

Create a new coding session

Launches the interactive session creation flow. When both --repo and --prompt are provided the command runs non-interactively: it creates the session, prints the session-id to stdout as soon as the session exists, prints chat-id later if the daemon provides one, streams setup progress to stderr until setup settles, then exits. Combine with --detach (implicit when both flags are set) for scripting. Use --agent to override the default agent plugin.

Base branch: --base-branch names the origin branch to cut the worktree from and target with its draft PR. Omit it to use the repo's default base. It requires --repo and --prompt and cannot be combined with --pr or --quick-chat. The daemon refuses a base missing from origin before creating a session or worktree.

Launching a session to run work unattended: supplying a prompt launches the agent headlessly so the work actually runs — that is the path's own behaviour, not something --detach causes. The CLI and the MCP `create_session` tool now share this default. `create_session` applies the same rule: a prompt-carrying call defaults to headless and reports agent_launched=true, while attended:true creates the session idle awaiting a human `boss attach` (agent_launched=false). Prefer the default for programmatic/unattended launches. Such a run is unattended: bossd sets BOSS_UNATTENDED=true (and its legacy spelling BOSS_CRON=true) in the agent's environment, so skills that branch on it (boss-plan, boss-epic) take their headless branch and never wait on a human. No flag or env override is needed, and writing "headless" into the prompt changes nothing.

--detach vs --tmux-unattended: they are NOT alternatives. The non-interactive --repo + --prompt path always detaches, so --detach is a no-op there and only affects flag parsing; it governs whether this command attaches a chat pane before it exits, never how or where the session is hosted. --tmux-unattended is the distinct durable-pane option: it hosts the session in a tmux pane that survives a daemon restart and is attach-safe, which is what a child session that must outlive the daemon needs. Both can be set at once, and the daemon carries them as independent fields.

Tracker binding: --tracker-id, --tracker-source (linear or sentry) and --tracker-url bind the session to an external issue, which is what the daemon's tracker-id dedup keys on — more robust than the `[<TICKET>] <title>` title convention, which silently duplicates a session when the title drifts. Each flag is independent and an omitted one leaves its field unset; an unrecognised --tracker-source is rejected before any session is created.

Trial verify policy: --pr <n> --verify-only --policy-ref <branch> creates a verify-only session whose boss-verify reads verify policy, .boss-skills.json and every verify extension from origin/<branch> instead of the PR's base tip, so a team can trial a configuration change on real PRs before merging it. The MCP `create_session` tool takes pr_number and policy_ref; policy_ref alone makes the session verify-only. A trial for a PR whose branch already has an active session judging without that ref is refused, not attached. Only these operator entry points set it; nothing in a PR can. Each verify run resolves the branch to one commit and refuses a branch that is not on origin. Every verdict parks as `trial-policy` with the branch and commit in its label, and never merges.

Use --json on the non-interactive path for a machine-readable envelope instead of the two-line output: success prints {session:{id, title, chat_id}} on stdout, failure prints {error:{code, connect_code, message}} with a stable `code` such as INVALID_ARGUMENT or NOT_FOUND, and every failure still exits 1. Setup output goes to stderr either way, so stdout carries exactly one JSON object. Without --json the two-line `session-id:` / `chat-id:` output is unchanged; session-id appears as soon as the session exists, and chat-id appears later if the daemon provides one.

**Flags:**

- `--account` — Account id or label to run this session under (empty = system default)
- `--agent` — Override default agent plugin for this session (e.g. claude, codex, antigravity, grok)
- `--base-branch` — Branch to cut the session's worktree from and open its draft PR against (empty = the repo's default base branch). Must exist on origin. Mutually exclusive with --pr and --quick-chat. Non-interactive --repo + --prompt path only
- `--defer-pr` — Open no draft PR up front; a PR is opened at finalize only if the run produced commits. For runs not expected to change the repository. Pair with --tmux-unattended so a restart cannot strand commits before finalize. Non-interactive --repo + --prompt path only
- `--detach` — A no-op on the non-interactive --repo + --prompt path, which always runs unattended (BOSS_UNATTENDED=true; skills take their headless branch), prints session-id as soon as the session exists, prints chat-id later if the daemon provides one, and streams setup progress on stderr; --tmux-unattended is the distinct durable-pane option
- `--effort` — Agent reasoning effort to run this session under; empty = agent default
- `--force` — Create the session even if the ticket already shipped via a tagged PR or another active session already owns it (bypasses the already-shipped and duplicate-session guards). Non-interactive --repo + --prompt path only
- `--json` — Emit the created session as a stable JSON schema instead of the two-line output
- `--model` — Agent model id to run this session under (e.g. an Opus id); empty = agent default, except that a Claude --prompt of /boss-plan, /boss-verify or /boss-repair runs sonnet unless a plugin model is pinned
- `--no-attach` — Alias for --detach
- `--parent-ticket` — Epic ticket this session is being launched under (e.g. PROJ-40): `boss ls` and the apps nest it there. An epic run passes it; nobody else needs to. Non-interactive --repo + --prompt path only
- `--policy-ref` — Trial verify policy for a --verify-only session: boss-verify judges with the .boss-skills.json and verify extensions on origin/<ref> instead of the PR base, and every verdict parks without merging. Requires --verify-only
- `--pool` — Run the main agent on the best usable key of this pool (a third-party pool name, or anthropic). Claude only; mutually exclusive with --account. Non-interactive --repo + --prompt path only
- `--pr` — Create the session on an existing pull request's head branch, bound to that PR, instead of a fresh branch. Mutually exclusive with --quick-chat and --defer-pr. Non-interactive --repo + --prompt path only (default: 0)
- `--prompt` — Initial prompt / plan for the session (enables non-interactive mode when combined with --repo)
- `--quick-chat` — Create a session with no worktree, branch, or PR, in the repository checkout. The agent starts when you attach; unattended runs want --defer-pr. Mutually exclusive with --defer-pr. Non-interactive --repo + --prompt path only
- `--repo` — Repository id, name, or local path (enables non-interactive mode when combined with --prompt)
- `--subagent-pool` — Where the session's subagents run: a third-party pool name, or anthropic. Claude session: its no-model subagents run on this pool while the main agent keeps its own; must differ from the main pool; explicit-tier, inherit, Explore and Plan subagents stay on the main pool. Codex, antigravity or grok session: every Claude child it starts runs on this pool, on keys of that pool only. Omitted: the repo's default subagent pool, if it has one; --subagent-pool= (empty): none, even then. Non-interactive --repo + --prompt path only
- `--title` — Session title (optional, auto-derived from prompt when absent)
- `--tmux-unattended` — Host the session in a durable tmux pane that survives a daemon restart and is attach-safe (independent of --detach, which only governs whether this command attaches a chat pane before it exits). Not needed for unattended mode: every --repo + --prompt run already gets BOSS_UNATTENDED=true
- `--tracker-id` — External issue id to bind this session to (e.g. PROJ-42)
- `--tracker-source` — External issue tracker: linear or sentry
- `--tracker-url` — URL of the external issue this session is bound to
- `--verify-only` — Mark a --pr session as verify-only: automatic repair never acts on it. Requires --pr

```bash
boss new
boss new --agent opencode
# Create a session non-interactively and print its ids
boss new --repo my-repo --prompt "refactor the auth module" --detach
# Ask Codex for a second opinion; capture ids for boss chat wait
boss new --agent codex --repo my-repo --prompt "review this PR for security issues" --detach
# Launch a durable tracker-bound child and parse {session:{id, chat_id}}
boss new --repo my-repo --prompt "/boss-build PROJ-42" --tmux-unattended --tracker-id PROJ-42 --tracker-source linear --json
# Capture the chat id without parsing the human two-line output
CHAT=$(boss new --repo my-repo --prompt "/boss-build PROJ-42" --json | jq -r .session.chat_id)
```

### `boss pr`

Read or wait on PR state, list sign-offs, approve PR verification, accept blockers, or file note follow-ups

### `boss pr accept <pr-number> <blocker-id> [flags]`

Accept a review finding and record a follow-up ticket for verify

**Flags:**

- `--dry-run` — Show planned writes without writing anything
- `--json` — Emit a stable JSON envelope instead of human-readable text
- `--reason` — Why this review finding is accepted for a follow-up
- `--repo` — Repository as owner/repo, when sessions in two repos share the PR number

### `boss pr approve <pr-number> [flags]`

Approve the PR's needs-human verify park so verify re-checks and merges it

**Flags:**

- `--dry-run` — Show what would be written without writing anything
- `--json` — Emit a stable JSON envelope instead of human-readable text
- `--repo` — Repository as owner/repo, when sessions in two repos share the PR number

### `boss pr follow-up <pr-number> [flags]`

File selected verify notes as follow-up tickets on the daemon host

**Flags:**

- `--all` — Follow up every note in the verify notes comment
- `--dry-run` — Show what would be written without writing anything
- `--json` — Emit a stable JSON envelope instead of human-readable text
- `--note` — Verify note id to follow up (repeatable)
- `--repo` — Repository as owner/repo, when sessions in two repos share the PR number

### `boss pr sign-offs [flags]`

List PRs waiting for your sign-off

Lists every non-archived session whose attention kind is REVIEW (verify parks waiting for your sign-off), oldest park first. Each row shows the PR number, title, park label or asks, how long it has waited, and the `boss pr approve <n>` command to approve it. An empty list prints "No PRs wait for your sign-off." and exits 0. `--json` emits `{"sign_offs": […]}` — always an array, never `null`.

**Flags:**

- `--json` — Emit a stable JSON envelope instead of human-readable text
- `--repo` — Repository as owner/repo, to filter to one repository

```bash
boss pr sign-offs
boss pr sign-offs --repo acme/app
boss pr sign-offs --json
```

### `boss pr state <pr> [flags]`

Read a PR's state through the daemon's GitHub read cache

**Flags:**

- `--fresh` — Bypass the daemon's read cache and read GitHub directly
- `--json` — Emit a stable JSON envelope instead of human-readable text
- `--repo` — Repository as owner/name (default: the PR URL's, else the working directory's)
- `--with-review-comments` — Also read the PR's review comments (the expensive read)
- `--with-workflow-runs` — Read the head's workflow runs whatever the check verdict

### `boss pr wait <pr> [flags]`

Wait for a PR condition, woken by the daemon's webhooks instead of polling

Blocks until a PR meets `--until checks-settled`, `mergeable` or `head-changed`, the condition becomes unreachable (the PR closed or merged, or a mergeable wait saw a conflict), or `--timeout` passes (default 5m, capped at 8m; a larger value fails `INVALID_ARGUMENT`). The daemon re-reads the PR only when a webhook announces a change, so a wait costs GitHub reads per event; a condition that already holds answers at once. checks-settled means failing, or green with every head workflow run settled; a green head where no gate ran waits unless `--accept-no-gate`. `--json` emits `{outcome, condition, timeout_seconds, snapshot}`, with outcome `met`, `unreachable` or `timed_out` and snapshot the `boss pr state --json` envelope. Exit 0 means answered, whatever the outcome; branch on `outcome`.

**Flags:**

- `--accept-no-gate` — Let checks-settled meet on a green head where every check skipped
- `--fresh` — Bypass the daemon's read cache and read GitHub directly
- `--json` — Emit a stable JSON envelope instead of human-readable text
- `--repo` — Repository as owner/name (default: the PR URL's, else the working directory's)
- `--since-head` — Head SHA a head-changed wait compares against (default: the first read's head)
- `--timeout` — How long to wait, at most 8m0s (default: 5m0s)
- `--until` — Condition to wait for: checks-settled, head-changed, mergeable (required)

```bash
boss pr wait 123 --until checks-settled --json | jq -r .outcome
```

### `boss rename <session-id> <new-title...>`

Rename a session (updates its title; syncs the linked PR title if any)

### `boss show <session-id> [flags]`

Show session details

Shows one session's details, then its chats in the same table `boss chats` prints -- ID, TITLE, CREATED, STATUS and LAST OUTPUT, with the same reading of UNSPECIFIED and of last_output_at. If the status read fails the rows still print, STATUS and LAST OUTPUT read `?`, one stderr line explains why, and the command exits 0.

`--json` emits `{"session": {...}}`: every field of a `boss ls --json` row, plus the detail the text rendering prints — `repo_display_name`, `repo_should_archive_sessions_after_merge`, `base_branch`, `worktree_path`, `account_id`, `account_label`, `display_status`, `display_label`, `last_check_state`, `pr_mergeable`, `merge_block`, `attention_status`, `archived_at`, `setup_error`, `last_repair` (an object, or `null` when the repair plugin has never run for this session), `repair_active` and `repair_queued_at` (RFC3339 timestamp when waiting for a repair slot, empty when absent). `repo_should_archive_sessions_after_merge` is a boolean, or `null` when repository hydration failed. `display_status` uses the same vocabulary as the TUI and `boss session checks` (`idle`, `checking`, `passing`, `failing`, …), and `display_label` carries the daemon's formatted status label verbatim (empty when absent). `pr_mergeable` is a boolean, or `null` when mergeability is unknown. `merge_block` is `{gate, detail, blocking_reviewers, display_status}` with `gate` as the trimmed enum name (`CONFLICT`, `NONE`, …) and `blocking_reviewers` always an array, or `null` when absent. `attention_status` is `{needs_attention, reason, summary, since}` with `reason` as the trimmed enum name (`AGENT_AUTH_FAILED`, …) and `since` in RFC3339, or `null` when absent. The chats table the text rendering prints below the header is deliberately NOT in this envelope — `boss chats` owns that shape, because it has to join in per-chat status, so drive a machine gate off `boss chats --json`. An unknown session id exits 1 with the shared JSON error envelope on stdout.

**Flags:**

- `--json` — Emit a stable JSON schema instead of text

```bash
boss show abc123
boss show abc123 --json
```
