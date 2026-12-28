---
title: Cron Jobs
description: 'Use cron jobs to spawn agent sessions on a schedule: every Monday morning, every night, every weekday at 09:00.'
---

import CommandTabs from '@site/src/components/CommandTabs';

# Cron Jobs

A **cron job** in Bossanova is a pre-configured session-creation
trigger that fires on a schedule. When the cron tick arrives, the
daemon spawns a session as if you had pressed `n` from the home view:
same prompt, same worktree machinery, same plugin pipeline, except
no human is sitting there to type the prompt. Useful for the kind of
work that wants to happen on a predictable cadence: weekly
dependency scans, nightly stale-issue triage, periodic docs sweeps.

## Open the cron list

From the home view, press `s` to open Settings, then `c` (or press `?` from any
screen for the keymap). The list shows every job the daemon knows about,
one row per job, sorted by next fire time. The columns are:

| Column     | Meaning                                                           |
| ---------- | ----------------------------------------------------------------- |
| `CRON`     | The schedule expression (e.g. `0 9 * * 1-5`).                     |
| `NAME`     | Human-readable name you set on creation.                          |
| `REPO`     | Which repo the spawned session targets.                           |
| `ENABLED`  | `yes` / `no`; disabled rows are dimmed and don't fire.            |
| `LAST RUN` | Relative time of the last fire (`5m ago`, `2h ago`, `never`).     |
| `NEXT RUN` | Relative time until the next scheduled fire.                      |
| `STATUS`   | `Running` (with spinner), `gating`, `gated`, `failed`, or `idle`. |

The `gating` and `gated` statuses come from the optional **gate command**
(see [Gate command](#gate-command) below): `gating` shows while the gate is
running, and `gated` is remembered when the last tick was blocked because the
gate **ran** and said no. A gate that could not run at all reads `failed`
instead; see [Outcome](#outcome).

The action bar shows the available keys: `[n]ew`, `[e/enter]dit`,
`[d]elete`, `[space] toggle`, `[r]un now`. `esc` returns to Settings.
Both `e` and `Enter` open the highlighted job in the edit form.

## The web Scheduler

The web app lists the same jobs on its **Scheduler** page (`/scheduler`),
across all your daemons. Old `/settings/cron` links land there.
Jobs that will run sit under **Scheduled**, and both sections list jobs by name. Jobs
that are turned off sit under **Paused**, which starts folded; while
folded, its heading counts the jobs and shows a pill for each that is
running, gating, failed or gated. The page remembers whether you opened
or folded each section in that browser.

Each row shows the repo, the job's name with its schedule in plain words
(`every 10 minutes`, `weekdays at 09:00`; an expression with no plain
reading stays as written), the daemon, the next run (`in 4m`, or `paused`),
the last run with its result (`no changes`, a link to the session that
opened a PR, or the failure), and a status pill when the job is not idle.
The row's buttons run the job now and pause or resume it; clicking the row
opens its edit page, which is where you delete a job. On a phone, a row's
`⋯` button opens the same actions, Delete included, in a sheet.

Filter the list by daemon or organization from the filter button; the
filters live in the URL, so a filtered link opens the same view.

## Add a cron job

Press `n` from the cron list. The form's fields all come from
`services/boss/api/tui/cron/cron_form.go`:

| Field                 | Required? | Notes                                                                                                                                                                 |
| --------------------- | --------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Name`                | yes       | Letters, digits, spaces, hyphens, underscores. Up to 80 chars.                                                                                                        |
| `Repo`                | yes       | Pick from a select of all configured repos.                                                                                                                           |
| `Prompt`              | yes       | Single-turn prompt the agent runs. Must be self-contained; see the warning below.                                                                                     |
| `Schedule`            | yes       | 5-field cron expression or one of `@daily` / `@hourly` / `@weekly` / `@monthly`.                                                                                      |
| `Timezone`            | no        | IANA name (e.g. `America/New_York`). Empty = the daemon's local zone.                                                                                                 |
| `Gate command`        | no        | Optional command run before each fire; a non-zero exit skips the run. See [Gate command](#gate-command).                                                              |
| `Concurrency`         | yes       | Defaults to **Skip while previous run is active**. What a fire does while the previous run is still working. See [Overlap and concurrency](#overlap-and-concurrency). |
| `Max concurrent runs` | no        | For **Allow concurrent**: how many runs work at once. Blank = no limit. See [Limit the runs that work at once](#limit-the-runs-that-work-at-once).                    |
| `Respect system load` | yes       | Defaults to off. Scheduled runs wait while the computer is short of processor or memory. See [Respect system load](#respect-system-load).                             |
| `Run setup command`   | yes       | Defaults to **on**. Turn off to skip the repo [setup script](setup-scripts.md) for light jobs. See [Run setup command](#run-setup-command).                           |
| `Zero output`         | yes       | Defaults to **off**. Turn on for jobs that change nothing in the repo — no worktree, branch, or PR. See [Zero output](#zero-output).                                  |
| `Enabled`             | yes       | Defaults to on. Disabled rows persist but don't fire.                                                                                                                 |

When agent runners are available, the form includes an **Agent** selector.
New jobs default to **Daemon default**; choose a runner to pin the job to it.
If the runner list is unavailable, the daemon resolves the agent at launch.

The form renders a live **next-fire preview** under the schedule
field. As you type a valid expression, it shows the literal next
wall-clock time the job would fire in the chosen timezone. Invalid
expressions show a red error inline.

:::warning Single-turn prompts

Hook-capable agents notify the daemon through the main agent's completion
hook; hookless agents use a completion poll. Subagent completion alone
does not finish the run, and there is no interactive follow-up loop. Whatever the prompt
does in one shot is the run. Keep the prompt self-contained: don't
write it as "ask me first" or "if X, ping me." If you need
interaction, start a regular session instead.

:::

### Schedule format

The schedule field accepts either of:

- **Standard 5-field cron.** Minute, hour, day-of-month, month,
  day-of-week. Examples:
  - `0 9 * * 1-5`: every weekday at 09:00.
  - `*/15 * * * *`: every 15 minutes.
  - `0 3 1 * *`: 03:00 on the first of every month.
- **Predefined macros.** `@hourly`, `@daily`, `@weekly`, `@monthly`,
  `@yearly`. (Source: `bossalib/kit/cronutil` parser used by both the form
  validator and the scheduler.)

Cron's smallest granularity is one minute, so `*/30 * * * * *` and
similar second-level expressions are rejected.

### Timezone and daylight saving time

Leave Timezone empty to use the daemon host's local zone, or enter an
IANA name such as `America/New_York` or `Europe/London`.

- **Spring forward:** times inside the missing hour are skipped. A daily
  `30 2 * * *` job in New York next fires at 02:30 the following day.
- **Fall back:** a time inside the repeated hour fires twice, once
  at each UTC offset.

## Wake an existing chat

A job does not have to start a session. It posts into a chat you already have.
Use it for an orchestrator chat that plans the day or checks on other work:
the chat keeps its history, so each run builds on the last one.

```sh
boss cron add --name morning --schedule "0 8 * * 1-5" \
  --chat <chat-id> --prompt "Report what needs a decision today."
```

Get the chat ID from `boss chats <session-id>`. In the web Scheduler or the Mac
app's Scheduler settings, choose "Wake an existing chat" under "What each run
does". The MCP cron tools take `target_chat_id`.

On the web and the Mac, open your orchestrator session and its Details panel to
see the schedule that wakes it. Run it, pause or resume it, or open it for
editing there. When no schedule wakes the chat, **New schedule** starts one
with the chat already chosen.

The chat must be a coordinator chat, or one a person opened, in a session on the
same daemon that is not archived. Chats that automation replaces, such as build
and repair chats, cannot be targets.

On each fire the daemon posts the prompt as a new turn, under a line such as
`Scheduled run · Mon 4 Jan 2027, 08:00 JST · morning`. A prompt that starts with
a command stays first, with that line after it. No session, worktree, branch or
PR is created, so the setup command and zero output settings do nothing. The
gate command, login check and quota reserve still apply.

| Chat state               | `skip` (default)             | `allow-concurrent`             |
| ------------------------ | ---------------------------- | ------------------------------ |
| Idle or asleep           | Posts                        | Posts                          |
| Working or rate limited  | Skips (`chat_busy`)          | Posts; the turn waits its turn |
| Waiting on your answer   | Skips (`chat_busy`)          | Skips (`chat_busy`)            |
| Unsent text in its input | Skips (`chat_draft_pending`) | Skips (`chat_draft_pending`)   |

`cancel-in-progress` is refused for these jobs, because it would cut off a
conversation.

Archiving or deleting the chat's session disables the job. `boss cron show` and
the web page say why. Point the job at another chat, or restore the session,
then enable it again.

Jobs that wake a chat are left out of `boss project export`, because a chat
exists on one daemon only. An older daemon refuses these jobs with a message to
upgrade it.

## Gate command

Some cron jobs run often and carry heavy, token-expensive prompts, but
only actually need to run when a cheap mechanical condition holds: for
example, "there is an open PR with label `needs-triage`." The **gate
command** is that cheap check. It runs _before_ the job fires; a zero
exit lets the run proceed, and a non-zero exit blocks it. Because the
gate runs before any worktree is created, a blocked tick costs nothing
beyond the gate command itself: no worktree, no setup script, no agent
session, no tokens.

Leave the field empty for no gate (the default; every tick fires).

### Command vs. path

The command is interpreted one of two ways:

- **Path to an executable** when it starts with `/`, `./`, or `../`. The
  command is split on whitespace and run **directly**, without a shell.
  Relative paths resolve against the repo clone (the working directory).
- **Shell command** otherwise: run as `sh -c "<command>"`, so pipes,
  `&&`, environment expansion, and other shell features work.

### Outcome

Anything other than exit `0` blocks the fire; the gate contract deliberately
fails closed, because an unverifiable condition should skip the run rather than
burn tokens. But **blocking is not one thing**, and the two ways of blocking are
recorded differently:

| Gate result                                                        | Outcome       | `STATUS` | Meaning                                                                                                           |
| ------------------------------------------------------------------ | ------------- | -------- | ----------------------------------------------------------------------------------------------------------------- |
| Exit `0`                                                           | —             | —        | The job fires normally (worktree, setup, agent session).                                                          |
| Exit `1` (or any other non-zero code except `69`, `126` and `127`) | `gated`       | `gated`  | The gate **ran** and decided there is no work. Healthy.                                                           |
| Exit `69` — the gate could not evaluate                            | `gate_failed` | `failed` | The gate ran but could not check its condition (for example, a tracker it could not reach). Its output names why. |
| Exit `127` — command not found                                     | `gate_failed` | `failed` | The gate could not be found. Nothing was evaluated.                                                               |
| Exit `126` — found but not executable                              | `gate_failed` | `failed` | The gate could not be executed. Nothing was evaluated.                                                            |
| Timeout (default **60s**)                                          | `gate_failed` | `failed` | The gate never finished. The slot is released so a hung gate can't wedge the runner.                              |
| Launch error (binary missing, bad cwd, …)                          | `gate_failed` | `failed` | The gate process never started.                                                                                   |
| Killed by a signal (OOM, `kill`, crash)                            | `gate_failed` | `failed` | The gate died before it exited, so it never chose anything.                                                       |
| Empty gate command reaching the runner                             | `gate_failed` | `failed` | Misconfiguration; nothing to evaluate.                                                                            |

Both outcomes block the fire, create no session, and still advance
`next_run_at`. What differs is what an operator sees. `gated` is a warning-styled
"waiting, healthy" row: the gate is doing its job. `gate_failed` is a red
`failed` row: the gate is **broken** and nothing is being checked.

That split exists because collapsing the two hid a real outage. When a daemon
host lost its `node` from `PATH`, every `node …/gate.mjs` gate exited `127`,
every tick recorded `gated`, and the cron list looked like a quiet, healthy
backlog sweep while eighteen pull requests piled up behind it. A `failed` row and
a `warn`-level daemon log line (carrying the gate's own output, its classified
failure, and its exit code) now name the problem instead.

:::tip Signal "no work" with exit 1

Exit `126` and `127` are the shell's own convention for "could not run what you
asked", so a gate that exits with either is reported as broken rather than as a
skip. If your gate wants to say _"there is nothing to do right now"_, **exit
`1`**, which is also what a bare `grep`, `test`, or `[ … ]` already does, and
what the shipped example gates below use. Any non-zero code other than `69`, `126` and
`127` is treated the same way. To report "I could not check", exit `69`.

:::

Both are **remembered**: the outcome is written to `last_run_outcome`, so it
survives a daemon restart and stays visible in the list until a later fire
supersedes it. A manual [Run now](#run-a-job-ad-hoc) reports them distinctly too:
`blocked by gate command` for a real gate decision, and
`the gate command could not run; check the daemon log` when the gate never ran.

The gate runs inside the shared cron concurrency slot (see [Overlap and
concurrency](#overlap-and-concurrency)), so keep gate commands fast: a gate
that runs near the 60s timeout holds one of the (default 3) slots for that
whole time. This is why the gate should be a cheap mechanical check, not
heavy work.

### Environment

The gate runs on the **daemon host** (not in a worktree; none exists
yet), with its working directory set to the repo's main clone. The
following environment variables are provided so a gate script can talk to
the repo's services without hard-coding anything:

| Variable            | Value                                | Why it's provided                                                                                                                         |
| ------------------- | ------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------- |
| `REPO_DIR`          | The repo's main clone path           | Lets the gate inspect the checkout (run `git`, read files, etc.).                                                                         |
| `WORKTREE_DIR`      | Same as `REPO_DIR`                   | The standard variable [setup scripts](setup-scripts.md) receive. No per-run worktree exists at gate time, so it points at the repo clone. |
| `BOSS_WORKTREE_DIR` | Same as `REPO_DIR`                   | Alias of `WORKTREE_DIR` for gate scripts that expect the `BOSS_`-prefixed name.                                                           |
| `LINEAR_API_KEY`    | The repo's Linear API key (or blank) | So a gate can query Linear (e.g. "is there an issue labelled X?") without storing the key itself. Blank when the repo has none.           |
| `SENTRY_API_KEY`    | The repo's Sentry API key (or blank) | So a gate can query Sentry. Blank when unset.                                                                                             |
| `SENTRY_ORG`        | The repo's Sentry org (or blank)     | Companion to `SENTRY_API_KEY` for Sentry API calls. Blank when unset.                                                                     |

A trusted repository's gate also receives `PROOF_ANTHROPIC_API_KEY`
when it is provisioned in the proof keyring. This injected value overrides
the daemon's ambient value. Untrusted repositories receive no proof key,
and proof upload credentials are removed from every gate's environment.

Gates inherit the daemon's ambient environment, with the overrides and
removals above. They do not select an agent account or receive a managed
session's proxy or rotation credentials.

These keys come from the repo's settings (the same trust boundary as the
setup script). The gate's combined stdout+stderr is captured and logged
by the daemon; **don't print secret values** from your gate script.

:::note Worktree variables point at the repo clone

The gate deliberately runs before a per-run worktree exists, so
`WORKTREE_DIR` / `BOSS_WORKTREE_DIR` both point at the repo's main clone
rather than an isolated worktree. Write gate scripts that only read from
the checkout; don't expect a clean per-run worktree.

:::

### Example

A gate that only lets a triage job run when there's at least one open PR
labelled `needs-triage` (exits non-zero, gating the job, when there is
nothing to do):

```sh
test -n "$(gh pr list --label needs-triage --state open --json number -q '.[].number')"
```

## Run setup command

Before the agent starts, a cron fire normally runs the repo's
[setup script](setup-scripts.md) in the fresh worktree to install
dependencies, generate code, etc. Some jobs failed in the past because
setup hadn't run; others are light enough that paying the full setup cost
on every tick is wasteful.

**Run setup command** is the per-job toggle for this. It defaults to
**on** (so the safe default is preserved; setup always runs unless you
opt out). Turn it **off** to keep a light job fast: the fire skips the
setup script entirely and starts the agent in the bare worktree.

Internally this maps to the session's `SkipSetupScript` option
(`run_setup_command` off ⇒ `SkipSetupScript` true).

## Zero output

Some jobs only ever report somewhere else (they post to Slack, probe a
health endpoint, or file a ticket) and are never expected to change a
line of this repository. Provisioning a worktree, a branch and a draft PR
for those is pure overhead.

**Zero output** is the per-job toggle for that shape. It defaults to
**off** — the only toggle on this form that does, because running with no
worktree is never a safe default. Turn it **on** and the fire runs with
no worktree, no branch and no PR: the agent runs in the repository
checkout itself, the setup script is skipped regardless of
[Run setup command](#run-setup-command), and the run finalizes as a
benign no-op recorded with the `zero_output` outcome.

Because the agent runs in your real checkout rather than an isolated
worktree, a zero-output job that does write files leaves them there;
nothing cleans them up and no PR is opened. Keep the prompt to jobs that
genuinely produce no repository changes.

It is settable from every surface: the TUI and web cron forms, `boss cron
add --zero-output` / `boss cron update <id> --zero-output=false`, and the
`create_cron_job` / `update_cron_job` MCP tools' `zero_output` argument.

## Tmux and attaching to a run

The daemon needs `tmux` on its `PATH` to launch cron sessions. Install it
with your package manager, for example `brew install tmux` or
`apt install tmux`, and restart the daemon if its environment needs to
pick up the installation. Cron sessions have no fallback without tmux;
a launch failure records `fire_failed`.

Open the spawned session from the home view and select its main chat,
titled `Run "<job name>"`, to attach to the live agent. Watch its
work and detach with tmux's detach keys without interrupting the run.
Archiving the session tears down its chat's tmux session.

## What happens at fire time

When the schedule's next tick arrives, the daemon's scheduler
([`services/bossd/internal/cron/scheduler.go`](https://github.com/bossanova-dev/bossanova/blob/main/services/bossd/internal/cron/scheduler.go))
runs `fire()`:

1. **System load.** If the job [respects system load](#respect-system-load)
   and the computer is busy, the fire waits for room before anything else.
2. **Re-fetch the job.** A job that was disabled or deleted between
   the tick scheduling and the actual fire is skipped (skip reasons
   `disabled` and `db_fetch_error` are logged but not surfaced).
3. **Overlap check.** If the job's last spawned session is still
   active and not archived, the fire is skipped with
   `overlap_prev_active`. An `Allow concurrent` job at its
   [limit of working runs](#limit-the-runs-that-work-at-once) is skipped
   with `max_concurrent_runs`. See
   [Overlap and concurrency](#overlap-and-concurrency).
4. **Concurrency cap.** A counting semaphore limits simultaneous
   fires across **all** cron jobs to 3 by default
   (`DefaultMaxConcurrent` in `scheduler.go`). Extra fires block
   until a slot frees up.
5. **Gate command.** If a [gate command](#gate-command) is set, it runs
   now, _before_ any worktree exists. A zero exit lets the fire
   proceed; anything else blocks it, with `next_run_at` still advancing
   and no session created. A non-zero exit records `gated` (`STATUS`
   `gated`); a gate that could not run at all (timeout, launch error,
   shell exit `126`/`127`) records `gate_failed` (`STATUS` `failed`).
   See [Outcome](#outcome). The gate runs on **every** fire (scheduled
   and manual [Run now](#run-a-job-ad-hoc) alike), so a manual run is
   also blocked when the gate fails.
6. **Spawn.** A worktree is created on a fresh branch; your repo's
   [setup script](setup-scripts.md) runs **unless [Run setup
   command](#run-setup-command) is off**; and the agent plugin starts
   the agent inside it with the cron job's prompt as the first turn.
   When [Zero output](#zero-output) is on, none of that provisioning
   happens: the agent starts in the repository checkout with no
   worktree, branch or PR.
7. **Persist.** `last_run_session_id`, `last_run_at`, and
   `next_run_at` are written to the cron job row, so the list view's
   `LAST RUN` and `NEXT RUN` columns update on the next poll.

### Branch naming

Every fire produces a unique branch named:

```
cron-<name-slug>-<unix-timestamp>
```

The slug is the job's name lower-cased with non-`[a-z0-9]` characters
replaced by hyphens, truncated to 40 chars. The unix timestamp suffix
guarantees consecutive fires (which are at least one minute apart by
cron's minimum granularity) don't collide on a previously-merged or
SIGTERM'd branch. (Source: `cronBranchName` in
[`scheduler.go:510`](https://github.com/bossanova-dev/bossanova/blob/main/services/bossd/internal/cron/scheduler.go#L510).)

## Model and reasoning effort

Set a job's model and reasoning effort to run each fire's session at lower
effort or on a cheaper model than your interactive sessions. Without an
effort, the job runs at the agent's own default. Without a model, a Claude job
whose prompt is `/boss-plan`, `/boss-verify` or `/boss-repair` runs on
`sonnet`, unless the daemon's Claude plugin settings pin a model. Every other
job runs on the agent's own default model.

<CommandTabs
chat='"run the nightly dependency sweep at low effort"'
cli="boss cron update <cron-id> --effort low"
mcp="update_cron_job"
/>

Set them with `--model` and `--effort` on `boss cron add` and
`boss cron update` (an empty value clears either), the `model` and `effort`
arguments of the `create_cron_job` and `update_cron_job` MCP tools, or the
`model` and `effort` keys of a cron in
[`.boss-project.json`](project-config.md). The daemon refuses an effort
the job's agent does not list, such as `turbo` for Claude, whose levels are
`low`, `medium`, `high`, `xhigh` and `max`. An agent that lists no levels
takes any value and its CLI decides at launch. A repair round in a cron
session runs at the session's effort.

## Overlap and concurrency

Cron fires interact with parallel sessions in two places:

- **Per-job overlap.** Each job's **Concurrency** setting decides what
  a fire does while that job's previous run is still in progress. The
  wording follows GitHub Actions' `cancel-in-progress` and Kestra's
  `allowConcurrent`:

  | Form label                          | Stored value         | CLI value            | What the fire does                                                 |
  | ----------------------------------- | -------------------- | -------------------- | ------------------------------------------------------------------ |
  | `Skip while previous run is active` | `skip`               | `skip`               | Skipped with `overlap_prev_active`. The default.                   |
  | `Cancel in progress`                | `cancel_in_progress` | `cancel-in-progress` | Stops the previous run, then starts a new one.                     |
  | `Allow concurrent`                  | `allow_concurrent`   | `allow-concurrent`   | Starts a new run alongside the previous one without looking at it. |

  _In progress_ means the previous run's agent is actively working:
  its session is implementing and its agent has produced output in the
  last 15 minutes, or it is still bootstrapping (creating its worktree
  or starting its agent). A run idling with an open PR awaiting review
  or checks never blocks the next fire, and neither does one that has
  reached `Merged` or `Closed` or been archived.

  Under `Cancel in progress`, the [gate command](#gate-command) runs
  first: a gated fire cancels nothing. Only when the gate passes is the
  previous run stopped. The cancelled run ends `Closed` with its
  worktree and branch kept, so its partial work is still there to
  inspect. A previous run that is still bootstrapping is **skipped
  rather than cancelled**, as is one the daemon fails to stop; in both
  cases the fire records `overlap_prev_active` and no new run starts.

  Only the job's most recent run is tracked. Under `Allow concurrent`
  that means an older run still going is never inspected or cancelled
  by a later fire.

  Pick `Allow concurrent` for jobs that claim their own work, such as
  a `boss-build` job that locks in one ticket per run: there is no
  reason for the next fire to wait. `Cancel in progress` is the wrong
  choice there, because it abandons a ticket the previous run already
  claimed. Keep the default `Skip` for jobs where two runs would
  duplicate each other, such as a slow weekly sweep.

  Set it from any surface: the TUI and web cron forms, the
  `--concurrency` flag on `boss cron add` and `boss cron update`
  (for example `--concurrency allow-concurrent`), and the
  `create_cron_job` / `update_cron_job` MCP tools'
  `concurrency_policy` argument.

- **Cross-job concurrency.** All cron fires share a global semaphore
  capped at 3. If you have a dozen jobs that all happen to fire at
  09:00, three start immediately and the rest queue until a slot
  frees up. Tune by setting `MaxConcurrent` on the scheduler (today
  this is wired internally, not exposed in `settings.json`).

### Limit the runs that work at once

An `Allow concurrent` job starts a new run every time it fires, so a slow
builder on a short schedule piles up. **Max concurrent runs** (`Most runs at
once` on the web, the Mac and the iPhone) caps it: with a limit of 3, a fire
that finds 3 of the job's runs working is skipped with `max_concurrent_runs`.

Only runs whose agent is still working count, by the same test as _in
progress_ above. A build that opened its pull request and waits on checks or
review does not, so finished work never holds up the next build. The limit also
applies to [Run now](#run-a-job-ad-hoc). It has no use under the other two
policies, which already keep a job to one run, so the daemon refuses it there.

### Respect system load

Turn on **Respect system load** and the job's scheduled runs wait while the
computer is busy, instead of adding to the pile. `STATUS` shows
`waiting (busy)` in the meantime. A waiting run looks again every minute and
starts once there is room. If the job's next scheduled time arrives first, that
fire takes its place, so waiting runs never build up. [Run
now](#run-a-job-ad-hoc) does not wait.

There is no number to choose. The daemon works out what the computer has room
for from its hardware, and calls it busy when either is true:

- **Processor.** The one-minute load average is at or above 85% of the cores, or
  leaves fewer than 2 cores free. A 10-core computer is busy at a load of 8, and
  a 32-core one at 27.2.
- **Memory.** Less than a tenth of the memory is available, with a floor of
  2 GB. On a computer with less than 8 GB the floor is a quarter.

A run started in the last minute counts as 2 cores and 2 GB, because the load
average takes that long to show it. Jobs due at the same minute therefore start
a few at a time. Where the daemon has no way to read the load, no run waits.

Set both from the TUI, web, Mac and iPhone forms, with `--max-concurrent-runs` and
`--respect-system-load` on `boss cron add` and `boss cron update`, with the
`max_concurrent_runs` and `respect_system_load` arguments of the
`create_cron_job` and `update_cron_job` MCP tools, or with the
`maxConcurrentRuns` and `respectSystemLoad` keys of a cron in
[`.boss-project.json`](project-config.md):

```sh
boss cron update <cron-id> --concurrency allow-concurrent --max-concurrent-runs 3 --respect-system-load
```

For broader patterns on running many sessions at once, see
[Worktrees → Multiple sessions](../concepts/worktrees.md#multiple-sessions).

## Inspecting cron history

The cron list is the dashboard. It refreshes every 2 seconds while
open, so `LAST RUN` and `STATUS` stay live without manual refresh.
Specifically:

- **`LAST RUN`** shows when the most recent fire actually spawned a
  session. A skipped fire (overlap, disabled-between-tick-and-fire)
  does not update this column.
- **`NEXT RUN`** is computed from the parsed schedule and the
  job's timezone, so it reflects the runner's current decision:
  not a snapshot from when you last edited the row.
- **`STATUS`** reflects the spawned session's state: `Running` while
  the agent is active, `waiting (busy)` while a due run waits for a
  [calm computer](#respect-system-load), `gating` while a
  [gate command](#gate-command) is running, `gated` if the last tick was blocked because the gate ran and
  said no, `failed` when session launch failed (`fire_failed`) or the
  gate **could not run at all** (`gate_failed`), `idle` otherwise.
  Both gate outcomes are remembered across restarts; a later successful
  fire supersedes them. A `failed` row on a job that has a gate command is
  worth checking first; see [Outcome](#outcome).

There is no separate "history view". Every fire produces a normal
session, so to drill into a specific run, find its session in the
home view (it will have a `cron-…` branch name) or via `boss ls`.

## Run a job ad-hoc

Press `r` on the highlighted row in the cron list. This calls
`RunCronJobNow` and spawns a session immediately, regardless of
schedule. The same overlap, concurrency, and **gate** rules apply. If
the previous fire is still running, you'll see a `Skipped: previous run
still active` toast at the bottom of the list.

Run now honors the **[gate command](#gate-command)**. A manual run is
gated exactly like a scheduled fire: if the gate exits non-zero the run
is blocked and you'll see a `Skipped: blocked by gate command` toast,
so pressing `r` is the way to test a gated job on demand.

Use this when you want to manually re-trigger a cron job without
waiting for the next scheduled fire (handy when you've just edited
the prompt and want to see how the new version behaves).

## Failure handling

If `CreateSession` itself returns an error (out of disk, repo gone,
worktree dir not writable), the job's `last_run_outcome` is set to
`fire_failed` and `next_run_at` still advances to the next scheduled time.
The cron runner keeps its schedule. A single failed spawn
does not disable the job.

A gate that could not be evaluated records `gate_failed` and also shows
`failed` (see [Outcome](#outcome)); the daemon log carries the gate's captured
output, the classified failure, and the exit code at `warn` level, which is
where to look first.

After the agent runs, PR or cleanup problems surface on the session
itself; they do not turn the cron job's `STATUS` red. Inspect that session
and its recorded outcome. Repair plugin behaviour applies to cron sessions
as it does to manual sessions. See [PR Lifecycle](./pr-lifecycle.md).

## Completion outcomes

Completion hooks and the poll for hookless agents both request a check
that the run is finished. A hook alone does not finalize an active run.
The daemon then examines the worktree: no meaningful changes means
cleanup; committed work is pushed and attached to a PR. Cron
finalization runs inside the daemon without opening a second chat.

A run's worktree and session stay, and the session says why, when removing the
worktree would
[delete work that exists nowhere else](../concepts/worktrees.md#removals-nobody-asked-for).

The job records its latest outcome, including gate decisions before any
session exists:

| Outcome                | What happened                                                                                                                             | Worktree kept?             |
| ---------------------- | ----------------------------------------------------------------------------------------------------------------------------------------- | -------------------------- |
| `deleted_no_changes`   | No meaningful changes; session and worktree removed.                                                                                      | No                         |
| `kept_unsaved_work`    | No commit or tracked change, but the worktree holds work that exists nowhere else, or could not be checked.                               | Yes                        |
| `pr_created`           | A PR was created or an existing PR attached.                                                                                              | Yes                        |
| `pr_skipped_no_github` | Changes exist but the origin is not GitHub. Cron sessions are removed unless the worktree holds work; interactive sessions are preserved. | Interactive, or holds work |
| `pr_failed`            | Pushing, creating or attaching a PR failed. Inspect the preserved session.                                                                | Yes                        |
| `chat_spawn_failed`    | A finalize chat could not be started; retained as a recorded failure outcome.                                                             | Yes                        |
| `cleanup_failed`       | Cleanup failed; inspect the session and worktree.                                                                                         | Yes                        |
| `failed_recovered`     | A daemon restart recovered an interrupted finalization as Blocked.                                                                        | Yes                        |
| `fire_failed`          | Session launch failed; inspect the daemon log.                                                                                            | No new worktree guaranteed |
| `gated`                | The gate ran and said there was no work.                                                                                                  | No                         |
| `gate_failed`          | The gate could not be evaluated. Inspect its error in the daemon log.                                                                     | No                         |
| `pr_no_changes`        | The branch has no real diff; its PR is not made ready, and the session is Blocked.                                                        | Yes                        |
| `worktree_gone`        | The worktree was already removed; late finalization is a benign no-op.                                                                    | Already gone               |
| `zero_output`          | A successful run configured without a worktree.                                                                                           | None created               |
| `run_blocked`          | The run reported a blocker; its session is Blocked and any PR stays draft.                                                                | Yes, when present          |

### Recovery after a lost completion signal

The daemon checks for stranded runs at startup and every two minutes.
For a tmux run with a known output log, recovery requires at least
15 minutes without new output. Recent output defers recovery even when
other liveness checks say the agent has gone.

A missing log alone does not prove completion: recovery needs direct
evidence that the session's saved tmux panes have disappeared or exited.
If that evidence is unavailable or a pane is still alive, the run waits
for another check. Runs without tmux are recovered when the agent is
confirmed gone. Startup also checks sessions stranded before agent launch.
A run showing an authentication failure is blocked for attention instead
of being finalized as completed work.

## See also

- [Ticket Pipeline](./software-factory.md): the stage jobs and gates that run
  tickets from plan to merged PR.
- [Ticket pipeline setup](https://github.com/recurser/bossanova/blob/main/docs/skills/factory.md):
  enable the unattended plan → build → verify and merge pipeline.
- [Worktrees: Multiple sessions](../concepts/worktrees.md#multiple-sessions): the
  cross-job concurrency cap and how cron fits into the bigger
  parallelism story.
- [Setup scripts](setup-scripts.md): what runs in the worktree
  before the cron prompt does.
- your repo's settings (open Settings with `s` from home, then `r`
  for the Repos screen, then `enter` on the repo): per-repo
  automation flags that apply
  to cron-spawned PRs same as manual ones.
