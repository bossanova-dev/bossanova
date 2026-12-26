# Cron gate — full detail

Read this when scheduling `boss-build` as an unattended implementation cron (a setup-time concern,
not part of a run). Register this **gate command** on the job (scheduler UI, `GateCommand` — see
PR #870) so the run only fires when there is a candidate, spending **zero** agent tokens otherwise:

<!-- pre-pin: scheduler-time cron gate, before any run exists -->

```
BOSS_BUILD_TOOLBOX="${BOSS_SKILLS_HOME:-$HOME/.claude/skills}/boss-build/toolbox"
if [ ! -d "$BOSS_BUILD_TOOLBOX" ]; then BOSS_BUILD_TOOLBOX="$HOME/.codex/skills/boss-build/toolbox"; fi
node "$BOSS_BUILD_TOOLBOX/cron-gates/boss-build.mjs"
```

Append any shared selection flags (`--label`, `--exclude-label`, `--assignee`, `--creator`,
`--project` and their `--exclude-` forms) to narrow the scan, and pass the **same** flags in the
job's `/boss-build` prompt so the worker's `list-planned` scans identically; any other argument
makes the gate exit non-zero.

Opt-in open-PR limit: `--max-open-prs N` (also `--max-open-prs=N`, a positive integer) exits `1`
while the repository already has `N` or more open PRs, drafts included, naming the count, the
limit and the PR numbers. It is checked through `gh` before the tracker scan; an unreadable count
or an invalid `N` exits `69`. Without the flag `gh` is never called for it. Pass the same flag in
the job's prompt (`/boss-build headless --max-open-prs N`) so the worker stops identically.

It exits `0` (run) iff at least one tracker issue is in the configured team
(`trackerConfig.<tracker>.team`, when set), is in the **planned** state, carries the
**`agent-build`** label but not `needs-human`, matches the effective selection (config
`trackerConfig.<tracker>.selection`, then the flags), **and is not blocked by an uncleared
blocker** (neither completed/canceled, linked to a merged GitHub PR, nor confirmed review-clearable), and `1` (`gated`) when there is no work. This
keeps the cron from waking to a fully-blocked backlog and burning a run that only exits
`NO_CHANGE`. It is still a deliberately **loose superset** of Step 2's exact selection: it reads
descriptions only when confirming soft-cleared candidates, so a ticket with nothing to build from
(no readable plan attachment and no title or description text) can occasionally let a run fire that
then exits `NO_CHANGE` — a rare false-positive in exchange for cheap filtering, never a
false-negative. Step 2's filter remains the source of truth. The gate is **fail-closed**: Linear
uses `LINEAR_API_KEY` (each team's `apiKeyEnv` when several are listed), injected by bossd; GitHub uses the host's own `gh` login, with `gh` on the
daemon's `PATH`. Missing credentials, an unresolvable selection value, network failure or API error
exits `69` (`gate_failed`) with a one-line reason on stderr, captured in the scheduler's
`gate_output` log. The adapter's `hasUnblockedWork` answers whether a candidate's blockers are
cleared; this entry is a thin I/O wrapper.

Several listed Linear teams are each scanned with their own names and key, and work in any of them
opens the gate. A team that cannot be read is named on stderr, and exits `69` only when no other
team has work.

The Linear gate first checks all candidates from state alone; an already-unblocked candidate costs
no PR reads or confirmation calls. Otherwise it memoizes linked PR lookups, stops at the first
eligible candidate and caps lookups at 25 per run. PR failures or the cap leave blockers uncleared.
As a cheap prefilter, a blocker in the configured in-review state with at least one open linked PR
where every open PR is non-draft and green qualifies for soft clearance; the gate then confirms each
soft-cleared candidate with Step 2's selection-mode blocker verdict (`evaluateBlockerRows` in
`selection` mode: Key changes paths read from the candidate's description, file-disjointness
against the blocker PR's files, failing closed on missing paths or unknown facts). Because the gate
runs the same selection test on the same inputs, it still never skips a candidate selection would
clear. If a confirmation cannot be read and no other candidate is admitted, the gate exits `69`
(`gate_failed`) rather than reporting no work. Unknown PR/check facts fail closed. Epic scheduling
and merge ordering retain strict clearance and never use the selection-only class.
