# Claim And Eligibility

## Issue Lease Before Comment Arbitration

After Step 3 generates `TOKEN`, acquire the selected ticket's lease before `readComments`, posting
`$BODY` or moving tracker state:

```bash
LEASE_STATUS=0
LEASE_JSON="$(node "$BOSS_BUILD_TOOLBOX/issue-lease.mjs" acquire --scope build --issue '<TICKET-ID>' --token "$TOKEN")" || LEASE_STATUS=$?
```

Substitute the selected ticket id. Exit `0` (`acquired`) proceeds to the existing comment claim.
Exit `3` (`held`) means a live peer is starting it: post nothing, move no state and take the next
candidate as for `LOST`, with no comment to delete. A named ticket, including one handed over by
an epic run, stops `NO_CHANGE`, quoting the peer's `expiresAt` from `LEASE_JSON`; disclose when no
expiry is available. Exit `4` (`unavailable`) records `LEASE_JSON.reason` in the run report and
continues with the comment claim unchanged, including on hosts without a daemon, older installs
and service outages. Any other exit stops `BLOCKED: issue lease`.

The lease is the first claim signal, before the local worktree and comment probes are evaluated
for arbitration below. It adds protection across machines; it does not replace either comment
claim path or change their waits, re-reads or liveness evidence. Keep the default 7200 s TTL with
no renewal: once the ticket moves to `.inProgress`, planned selection no longer sees it.

Whenever giving the ticket back, release only this run's token, best-effort and never fatal:

```bash
node "$BOSS_BUILD_TOOLBOX/issue-lease.mjs" release --scope build --issue '<TICKET-ID>' --token "$TOKEN" || true
```

Release on claim `LOST`, before every `NO_WINNER` retry, and on every Step 12 terminal path,
including the Step 6 `clean` nothing-built route and success. Skip release if Step 3 never generated a token
for a selected ticket. Releasing a peer-held or unavailable lease with this run's token is safe;
never release the peer's token.

## Probe-First Contract

Contention is pay-as-you-go: probe for it before paying for arbitration ceremony. Two probes have
already run by the time a claim is posted.

1. **Lock probe** — Step 1's `worktree-lock.sh acquire` returned a fresh `ACQUIRED`, not
   `TOOK_OVER_STALE` and not `HELD_BY_PEER`.
2. **Claim probe** — Step 3's pre-post `readComments` scan found zero peer claim comments on this
   ticket.

Route on the two probes **before** posting, because the contended path's first act — gathering
liveness evidence — has to happen before the claim goes up, not after. The claim probe also stops
being a probe once this run's own comment is in the set: posted first, "zero peer claims" and "only
my claim" are hard to tell apart without token filtering.

**Uncontended fast path** — both probes clear. Assert it with `UNCONTENDED=1`, exported in the same
shell that runs `claim-verdict`. The flag is stated affirmatively and only here, so the default —
including a separate shell that lost the variable — is the contended path, whose missing-evidence
guard then hard-errors. Do not invert this into a `CONTENDED` flag: that spelling fails open, and a
contended run that loses the variable would arbitrate with no liveness evidence at all. Post the
claim, **re-read the comments** with `read-claim-comments --id <issue-uuid> --until-claim "$TOKEN" --out-file <run-scratch-comments-file>`, run
`claim-verdict` once on that post-post set, and skip the liveness-evidence snippet below along with
both timed waits (the 20s inline wait that otherwise sits between the post and the verdict, and the
post-`WON` ~10s re-confirm). The fast path drops the waits, never the re-read. `--liveness` is
optional on `claim-verdict`; there is nothing the fast path could have seen for liveness to forfeit,
and a peer claim that lands inside the window is by construction fresh, so first-writer-wins over
the post-post set is the safe answer either way: a stale claim that slipped past the probe on read
lag is yielded to, never overridden.

The re-read is not ceremony and is not skippable. `claim-verdict` over the pre-post set has no
claims in it at all and answers `NO_WINNER` (exit 4) — the fast path would never reach `WON`. Worse,
a run that "reads" its own claim into the pre-post set has each of two concurrent runs adjudicating
a set of exactly one comment, its own, and both conclude `WON`.

Why dropping the _waits_ is safe, stated as an ordering argument rather than a race-freedom claim.
Every run posts before it re-reads. So each run's post-post set contains every claim that was posted
before its own post, and arbitration is first-writer-wins in the adapter's claim order (`createdAt` on Linear, comment id on GitHub): the later poster sees the
earlier claim and loses; the earlier poster wins whether or not it sees the later claim. Two
concurrent first claims therefore agree on the winner unless **both** re-reads land inside the
tracker's read-after-write lag for the other's comment. The timed waits bought tolerance for exactly
that lag — that is the whole trade, and it is a bounded window, not a proof of absence. Reject the
fast path if you reject the trade.

The settle proves only this run's own claim is visible, never that peer claims are visible;
the fast-path trade is unchanged.

Two things bound the residual. An own claim invisible for the whole settle budget yields exit 4, whose
handling is delete-and-retry-once, then stop `NO_CHANGE` — the visibility-lag case that touches our
own comment fails closed. And the fast path is only ever entered from a clean `ACQUIRED` on the
worktree mutex, so a same-worktree peer is already excluded before the claim is written.

**Contended path** — any peer claim comment, or `TOOK_OVER_STALE`, or `HELD_BY_PEER`. Run the full
ceremony unchanged, in this order: the pre-post `readComments`, liveness evidence
gathered **before** the post, the pre-post `claim-verdict --liveness`, the post, the 20s inline wait
after the post, the re-read, `claim-verdict --liveness`, the post-`WON` ~10s timed confirm with a
fresh liveness snapshot and another `read-claim-comments --until-claim "$TOKEN"` read, and stale-claim cleanup — with malformed evidence a hard error throughout.
The pre-post verdict is evidenced too: unevidenced it forfeits nothing, so a crashed prior run's
older claim wins it and the run stops `NO_CHANGE` — losing exactly the `TOOK_OVER_STALE` resume the
contended path exists to serve. Do not weaken the contended
path in any way. `TOOK_OVER_STALE` stays on it deliberately — a crashed prior run is exactly when
arbitration evidence matters most.

**Heartbeat cadence follows the same split.** Under contention, refresh the worktree lock at each
step boundary as before. On the uncontended fast path, refresh at long-phase boundaries only — Step
5 implement, Step 6 review, Step 8 repair. That cadence stays inside `worktree-lock.sh`'s staleness
tolerance, and the arithmetic is what makes it safe rather than lucky: a lock becomes
takeover-eligible once `now - eff_heartbeat` reaches `STALE_SECS` (18000 s — 5 h — compared strictly
with `-lt`), while the phase cap bounds any single long-phase interval at ~4 h, so the worst gap is
14400 s. 14400 < 18000 leaves a margin of 3600 s. Relaxing the cadence further, or raising the phase
cap past 5 h, breaks that inequality and has to raise `STALE_SECS` in the same change.

## Selection-Time Eligibility

Step 2's ranked walk is a side-effect-free eligibility pass: it skips blocked tickets, tickets with
nothing to build from (no readable plan attachment and no title or description text), `needs-human` tickets and epic
parents, and runs before workspace classification, claim
comments, or tracker state moves.

Accept an `unblocked` candidate for the blocker check. For every other verdict (including
`blocked`), run `node "$BOSS_BUILD_TOOLBOX/build/blocker-verdict.mjs" --mode selection --stack --id <id>`.
The helper reads hydrated blockers through the adapter. Completed/canceled states and merged PRs
clear in all modes. Selection additionally admits `review-clearable` blockers: configured in-review
state, at least one open PR, every open PR non-draft and green, and all PR files disjoint from the
dependent's backticked Key changes paths. Directory paths cover their descendants. Missing paths,
unreadable checks or files, and truncated file pages fail closed. Strict mode and epic scheduling
retain merged-only PR clearance. Carry each selected candidate's `softCleared: [{id, pr}]` to Step
7.3 as an autonomous decision: built ahead of the blocker on the base; planned files are disjoint;
merge after it.

With `--stack`, a ticket whose open blockers are all in the in-review state, each with one non-draft,
green PR in this repository, gets `stackOn: {id, pr, number, also}`: the PR that already contains the
others, which the work then starts on. It is preferred over building beside a disjoint PR. Blockers
side by side, or a line that already has four PRs, give none, and the ticket waits as before.
For an exhausted walk, use `--mode selection`, repeat `--id` for each walked candidate and add `--summary`; quote the top
`gating` entries (id, state, PR URLs, `dependentsHeld`) in the NO_CHANGE reason. The command prints
one candidate JSON line, plus a final summary JSON line when requested, and exits 2 on an adapter
or blocker-read failure. Never treat that failure as a clear queue. For each candidate
that is not blocked, read its full `getIssue` payload (reuse the fallback read when available) to
check for an epic parent and run `build-source`. Continue in rank order until both checks pass.

Epic parents are coordination containers, not buildable implementation targets. In the motivating
parent/child failure shape, a run resolved the parent epic, then claimed a child issue and starved
the child's own session. A run may select a buildable child, or stop when no eligible child exists,
but it must not claim the parent as if the parent's work were directly implementable.

A claim comment is an ownership signal for exactly one issue: the one Step 2 selected, or the one a
human explicitly named. Do not post it on a related child, parent, dependency, or umbrella issue.

## Filtered Selection

Read this from Step 2's auto-queue branch when a selection is in effect — that is, when
`trackerConfigFor(config).selection` is **present** or the run was given any selection flag
(`--label`, `--exclude-label`, `--assignee`, `--exclude-assignee`, `--creator`,
`--exclude-creator`, `--project`, `--exclude-project`). Presence decides the route, not what the
selection resolves to.

**Classifying arguments.** A selection flag is a filter, never a ticket id:

```bash
node "$BOSS_BUILD_TOOLBOX/selection.mjs" split-args -- <skill arguments>
# -> {"tickets":[...],"selectionArgs":[...],"other":[...]}  (exit 2 + "error" on a malformed flag)
```

A ticket in `tickets` takes the named-ticket branch and bypasses the selection guards (verify admission still applies); any `selectionArgs`
beside it are ignored with one warning line. Otherwise `selectionArgs` is forwarded verbatim.

**Why the executable read comes first.** Step 2 always tries `list-planned`, which returns
`blockerVerdict` and `openBlockers` alongside each candidate. The adapter's `selectPlanned` operation descriptor names a tracker tool
that can filter by team, state and one label, and nothing else: no exclusion, no creator or project
filter, no OR. Its result set is a strict **superset** of what a narrowed cron gate scanned, so a
worker ranking it would pick a ticket the gate excluded. A selection in effect makes the executable
route mandatory. Without a selection in effect, a non-zero `list-planned` exit may fall back to
the descriptor when one team is resolved (several teams with none chosen stop instead); its missing
verdicts take the `unknown` path above.

**The rule.** With a selection in effect, the candidate list comes **only** from:

```bash
BOSS_BUILD_PIN="$(git rev-parse --absolute-git-dir)/boss-skill-pins/boss-build/${BOSS_AGENT_SESSION_ID:-local}"
BOSS_BUILD_TOOLBOX="$BOSS_BUILD_PIN/toolbox"
[ -f "$BOSS_BUILD_PIN/.boss-skill-pin.json" ] || { echo "BLOCKED: boss-build skill pin missing - re-run Preflight"; exit 1; }
# Pass --team "<team>" when the Tracker preflight resolved one team (never a null one) or the
# operator passed it, then the split-args selectionArgs verbatim.
if CANDIDATES="$(node "$BOSS_BUILD_TOOLBOX/tracker/cli.mjs" list-planned <selectionArgs>)"; then
  printf '%s\n' "$CANDIDATES"
else
  echo "NO_CHANGE: filtered selection unavailable (list-planned stderr above)"
fi
```

A non-zero exit stops the run `NO_CHANGE`, routed through **Stop cleanly** (Step 12) like every exit
after Step 1's lock, with the verb's one-line stderr quoted as the reason. That line names what
failed: an adapter without the executable `selectPlanned` capability, a config or flag the verb
could not derive the selection from, a user/label/project that did not resolve, or a tracker read it
could not evaluate. **With a selection in effect, there is no fallback.** Do not re-run the selection through the operation
descriptor or drop a filter that "did not work": each reproduces the superset read this route
exists to prevent. An exit-0 empty array `[]` is a real answer — zero candidates — and ends in the
ranked walk's clean `NO_CHANGE`, not in this stop.

**What `list-planned` applies.** Its query comes from `stageSelectionQuery(config, 'build', flags)`
in `toolbox/skill-config.mjs` — the one derivation the cron gate filters on too, so a gate and a
worker given the same flags scan identically: the planned state, AND the `agentBuild` label, AND NOT
`needs-human`, AND every non-empty selection slot (labels, assignees, creators, projects; include
and exclude; flag over `stages.build` over the shared block, per slot), ANDed with the configured
team (else `--team`); window 250. An exclude keeps a ticket with no assignee, creator or project.
Several configured teams are each read with their own names and key. Each team's rows stay together,
the team served least recently first, so the walk reaches another team only past its last row.
Candidates come in build order, ranked in code (`toolbox/rank-work.mjs`) from tracker facts only:
tier (the most urgent of the ticket's priority, every ancestor epic's, its project's, and every open
ticket or project it transitively blocks), then deadline (the earliest of the same sources' due and
target dates, and a blocked project's start), then whether its project has started, then how much
open work it unblocks, then the tracker's manual order, then age. Estimate and predicted parks are
never keys. Each candidate carries `identifier`, `title`, `priority`, `estimate`, `createdAt`,
`state`, `labels` as plain names, `attachments` as a plain array and `rank` (`tier`, `tierFrom`,
`deadline`, `deadlineFrom`, `scheduled`, `leverage`), plus `blockerVerdict` (`blocked`,
`unblocked`, or `unknown`) and `openBlockers` (open blocker identifiers, populated only for
`blocked`). Raw `relations` and `inverseRelations` are omitted.

The verdict-based blocker check, something-to-build-from check and epic-parent skip
apply on both filtered and unfiltered routes. An exit-0 empty list never triggers descriptor fallback.

## Claim Signals

Read this from Step 2.5 when classifying an existing workspace, and from Step 3 before deciding the
tracker claim. It narrows bootstrap and residue signals; it does not replace the Step 3
claim-verdict / liveness rules.

## Bootstrap Artifacts Carry No Claim Weight

In a bossd-managed session, the run's own bootstrap can produce both of these artifacts before
implementation begins:

- an in-progress tracker state;
- a draft PR on the session branch.

Those bootstrap artifacts carry no claim weight. After the issue-lease gate, the comment claim decision is based on the claim comment
set plus peer-liveness evidence. The worktree lock corroborates local ownership only; it is not the
cross-worktree arbiter. General rule: in-progress with no claim comment is a dead run's residue, not
a live peer.

Apply this rule before treating a PR number, an in-progress state, or a branch as evidence of a
claimed ticket. A bootstrap-only draft PR is adoptable under Step 2.5's fresh/reuse route, and
bootstrap artifacts by themselves are never a reason to declare another runner has the claim.

## Closed-PR Salvage Probe

When no open PR exists for the session branch, or when the tracker read shows multiple PR
attachments with zero claim comments, also probe for a recently closed PR on the same session
branch and list its commits. This salvage probe is diagnostic; neither finding constitutes a claim.

Use the closed PR's `closedAt` value plus its commit count as the discriminator:

- `closedAt` is recent and the commit set is bootstrap-only: there is nothing to resume.
- `closedAt` is recent and the commit set includes non-bootstrap commits: report the salvageable
  commits instead of silently discarding them.

Salvageable commits are evidence to report and assess, not claim ownership. The Step 3 claim
decision still depends on the claim comment set plus peer-liveness evidence.

## Lock Signal

A plain `ACQUIRED` rather than `TOOK_OVER_STALE` is consistent with a fresh worktree behind a dead
prior run. Treat that as corroborating a dead prior run, never as decisive. The decisive inputs stay
the claim comment set and peer-liveness evidence.

Keep the two readings apart. A fresh `ACQUIRED` is the first probe of the Probe-First Contract: it
establishes that no live peer holds _this_ worktree, which is all the fast path asks of it. It is
still not evidence about whether a prior run in this worktree died or finished — that question is
settled by the claim comment set and peer-liveness evidence, never by the lock outcome alone.

## Liveness Evidence Before Claim Verdict

This section states the contended path's requirement. Run it before `claim-verdict` whenever either probe in the Probe-First Contract shows contention; skip it in full on the uncontended fast path.

Before running `claim-verdict`, gather claim-owner liveness evidence from activity timestamps; this is an activity scan, not a lock check and not a `tracker_id` filter.

The worktree lock is per-worktree, so `ACQUIRED` says nothing about a peer in another worktree. A `tracker_id`-filtered session list also is not a detector: it misses a peer that linked itself to a different issue, such as the epic parent instead of this child ticket.

Scan recent sessions in this repository for claim owners with activity inside the staleness window. On the CLI transport, use `boss ls --json` and read `last_agent_activity_at` with `tracker_id` only as context for explaining mismatches, never as the filter that decides whether a peer exists.

A session-level timestamp alone cannot separate a working peer from a frozen one: every session working at the moment of the fetch reports the same `last_agent_activity_at`, so one sample is not evidence of progress. The per-chat discriminators are `spinner_present`, `last_substantive_output_at` and `last_output_seeded`. `last_output_at` is NOT one of them — a spinner redraw advances it. A claim owner is provably inactive only when its substantive timestamp falls outside the window; a chat still carrying `last_output_seeded` has never been observed producing output at all, which is unknown, not inactive, and an unknown owner survives arbitration.

Both transports carry those three fields under the same names: `boss chats --json <session-id>` on the CLI transport, `get_chat_statuses` on the MCP transport. Neither transport is the weaker one for this check, so a CLI-transport run consults the per-chat signal rather than proceeding on the session scan alone.

On the CLI transport, build the evidence before the verdict in the same shell as the `claim-verdict` block; a separate shell loses `BOSS_CLAIM_LIVENESS_JSON` and has not run the check. `BOSS_CLAIM_INACTIVE_AFTER_MS` is the staleness window; the default is 20 minutes. Resolve `BOSS` through `toolbox/boss-binary.mjs`, then resolve `REPO_ID` from `BOSS_REPO_ID`, falling back to `"$BOSS" env --json`'s `session.repo_id`, and block if neither is available:

```bash
BOSS="$(
node --input-type=module <<'NODE'
import { pathToFileURL as u } from 'node:url'
const { resolveBossBinary } = await import(u(process.env.BOSS_BUILD_TOOLBOX + '/boss-binary.mjs').href)
process.stdout.write(resolveBossBinary().path ?? '')
NODE
)"
test -n "$BOSS" || { echo "BLOCKED: boss binary unavailable"; exit 1; }
REPO_ID="${BOSS_REPO_ID:-$("$BOSS" env --json | node --input-type=module -e 'let s=""; process.stdin.on("data", c => s += c); process.stdin.on("end", () => { const env = JSON.parse(s); process.stdout.write(env?.session?.repo_id ?? env?.repo?.id ?? "") })')}"
test -n "$REPO_ID" || { echo "BLOCKED: claim liveness repo id"; exit 1; }
RECENT_SESSIONS_JSON="$("$BOSS" ls --repo "$REPO_ID" --json)" || { echo "BLOCKED: claim liveness session scan"; exit 1; }
BOSS_CLAIM_LIVENESS_JSON="$(node --input-type=module - "$RECENT_SESSIONS_JSON" "${BOSS_CLAIM_INACTIVE_AFTER_MS:-1200000}" <<'NODE'
const input = JSON.parse(process.argv[2])
const inactiveAfterMs = Number(process.argv[3])
if (!Number.isFinite(inactiveAfterMs) || inactiveAfterMs <= 0) throw new Error('inactiveAfterMs must be positive')
const sessions = {}
for (const session of input.sessions ?? []) {
  const id = session.id ?? session.session_id
  if (!id) continue
  const lastAgentActivityAt = session.last_agent_activity_at
  if (!lastAgentActivityAt) continue
  sessions[id] = {
    lastAgentActivityAt,
    tracker_id: session.tracker_id ?? null,
  }
}
process.stdout.write(JSON.stringify({ now: new Date().toISOString(), inactiveAfterMs, sessions }))
NODE
)" || { echo "BLOCKED: claim liveness evidence"; exit 1; }
```

On the MCP transport, build the same payload shape from `list_sessions`: each known owner row in `sessions` carries `lastAgentActivityAt`. Merge the per-chat signal into that row on EITHER transport — `get_chat_statuses`, or `boss chats --json <session-id>` — taking `last_substantive_output_at` when it is newer than `last_agent_activity_at`. Merge `last_substantive_output_at`, never `last_output_at`: the latter moves on a spinner redraw, so merging it would date a frozen pane as live. A chat whose `last_output_seeded` is still true contributes nothing; keep unknown claim owners absent from `sessions` so they survive arbitration.

Feed the gathered evidence to `claim-verdict` in the tracker CLI's documented form:

```bash
node "$BOSS_BUILD_TOOLBOX/tracker/cli.mjs" claim-verdict --me "$TOKEN" --comments "$COMMENTS_FILE" --liveness "$BOSS_CLAIM_LIVENESS_JSON"
```

The liveness object is adapter-owned claim evidence, normally including `now`, `inactiveAfterMs`, and a `sessions` map keyed by claim owner session id with each known owner's `last_agent_activity_at` / `lastAgentActivityAt`. Malformed evidence is a hard error on the contended path: stop the run rather than falling back to first-writer-wins without liveness.

A claim whose owner is provably inactive beyond the window is forfeit. A claim whose owner the run could not identify is never forfeited on that basis; unknown owner means the claim survives liveness arbitration.

An explicitly named ticket may override a claim it can prove stale, matching the existing explicit-ID override for `blockedBy` (and, with `--approve`, `needs-human`). It must delete the stale claim comment it overrides, then post its own claim before proceeding. An explicit ID may not override a claim whose owner is live or unknown; that path still stops `NO_CHANGE`.

After an explicit-ID run wins because liveness forfeited an older claim, delete each overridden stale claim comment before proceeding. Use the re-read array in `COMMENTS_FILE`: parse claim comments with their comment ids, match only comments whose `owner:<sessionId>` has a known `sessions[sessionId].lastAgentActivityAt` where `Date.parse(now) - Date.parse(lastAgentActivityAt) > inactiveAfterMs`, and delete only stale claims that would otherwise sort ahead of this run's token. If a stale override candidate lacks a comment id, stop `BLOCKED` rather than leaving a superseded claim behind. After deletion, re-read comments with `read-claim-comments --until-claim "$TOKEN"`, adding `--until-absent <deleted-id>` for every deleted id, rebuild `BOSS_CLAIM_LIVENESS_JSON`, and rerun `claim-verdict`. Never delete live or unknown-owner claims.

After the contended 20 s wait, use `read-claim-comments --id <issue-uuid> --until-claim "$TOKEN" --out-file <run-scratch-comments-file>` before arbitration; the post-`WON` ~10 s re-confirm uses the same settled read. On exit 2, use one `readComments` operation and save its array to that scratch file. Retain `ownClaimId` from the read, never from the write echo. Feed that file to `claim-verdict --comments`. On exit-4 retries, both the pre-post probe and post-post read also pass `--until-absent <deleted-id>` for each deleted prior claim.

Keep the double-confirm pass and the existing `LOST` behavior intact on the contended path. This changes which claims survive arbitration, not what happens after the verdict.
