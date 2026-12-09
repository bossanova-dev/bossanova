# One-shot CI/PR callback watches

Read this when a step blocks on a PR's CI checks or merge/close state (Step 8's green gate, Step 9's
re-inject wait).

After a terminal line, the previous pin has been removed. First use the callback continuation in
the core's **Preflight** section: unset the old `BLI_RUNID`, set `BOSS_BUILD_CONTINUE=1`, and run
Preflight and Step 1. Only then resolve this reference and its helpers from the new pin. Preserve
the existing review and ready route; this is a fresh reconciliation pass, not another ticket claim.

**First decide whether callbacks are usable at all.** `callbacksAvailable(env)`
(`toolbox/callback/adapter.mjs`) is the single "callbacks usable" gate, and it is a **conjunction of
two checks — both must hold**:

1. the run is daemon-managed (`BOSS_SESSION_ID` is set), so something is behind the `boss callback`
   interface to answer; and
2. **the `boss` executable that issues the commands actually resolves here** —
   `resolveBossBinary(env)` (`toolbox/boss-binary.mjs`) tries `$BOSS_BIN`, then `boss` on `PATH`,
   then the repo build `./bin/boss`, and accepts a candidate only when it is an existing executable
   file. Executability is decided by a **stat, never by running the binary**, so a slow or wedged
   `boss` cannot hang the gate.

**Run the executable the gate resolved, not a bare `boss`.** `resolveBossBinary(env)` returns the
winning candidate as `path`. Bind that `path` once and use `"$BOSS"` in place of the literal `boss`
at every call site below; the snippets spell `boss` only because that is the common case.

```bash
# Each fenced block is a FRESH shell, so re-resolve the toolbox rather than assuming
# the startup block's export survived.
BOSS_BUILD_PIN="$(git rev-parse --absolute-git-dir)/boss-skill-pins/boss-build/${BOSS_AGENT_SESSION_ID:-local}"
BOSS_BUILD_TOOLBOX="$BOSS_BUILD_PIN/toolbox"
[ -f "$BOSS_BUILD_PIN/.boss-skill-pin.json" ] || { echo "BLOCKED: boss-build skill pin missing - re-run Preflight"; exit 1; }
export BOSS_BUILD_TOOLBOX
BOSS="$(
  node --input-type=module -e '
    import{pathToFileURL as u}from"node:url"
    const { resolveBossBinary } = await import(u(process.env.BOSS_BUILD_TOOLBOX+"/boss-binary.mjs").href)
    process.stdout.write(resolveBossBinary().path ?? "")
  '
)"
# Empty means the gate is false OR this bridge failed — never read one as the other.
# Under a true gate an empty result is a bug worth logging, with the resolver's `reason`.
[ -n "$BOSS" ] || BOSS=boss
```

**The gate is deliberately CLI-only.** A host that exposes the callback capabilities only over an
MCP tool surface, and not over the `boss callback` CLI, is treated as callbacks-unavailable and
polls.

When the gate is **false**, **skip `registerWatch` entirely and use `fallbackPoll`** — the clean,
documented no-op below, run as Protocol step 5's bounded wait and never as a bare `--watch`, never a
failed wait — and **report why**: `callbacksUnavailableReason(env)` returns the failing conjunct
(`BOSS_SESSION_ID is unset`, or the binary rejection naming `BOSS_BIN`/`PATH`/`./bin/boss`). When it
is **true**, arm the per-trigger watches as described.

The capability contract is the callback-notifier adapter (`toolbox/callback/adapter.mjs`, default
`CALLBACK=boss`). The boss reference (`toolbox/callback/boss.mjs`) maps three capabilities onto the
generic `boss callback` CLI and carries the watch policy:

| Capability      | `boss callback` command | Purpose                                                                       |
| --------------- | ----------------------- | ----------------------------------------------------------------------------- |
| `registerWatch` | `boss callback add`     | Arm a one-shot watch for one trigger; group only mutually exclusive triggers. |
| `listWatches`   | `boss callback list`    | Reconciliation read: enumerate live watches, dedup by id.                     |
| `removeWatch`   | `boss callback remove`  | Tear a stale/duplicate watch down by id when the wait ends.                   |

`policy.availableTriggers` is the CLI vocabulary: `merged`, `closed`, `checks_passed`,
`checks_failed`, `ready_for_review`, `checks_passed_ready`. `policy.watchTriggers` is the default
wait set: `checks_passed`, `checks_failed`, `merged`. `policy.defaultExpiresIn` = `24h`.
`policy.fallbackPoll` = `gh pr checks --watch --fail-fast`. That value names the **command** the
adapter reports, not the wait protocol, and the raw form has **no timeout of its own** — so never
run it unwrapped. Run the fallback poll as the bounded wait in Protocol step 5, which is the only
form this reference sanctions; every `fallbackPoll` mention below means that wait.

## Protocol

1. **Arm on wait entry.** When a step begins waiting on CI/PR state, register the three triggers with
   separate per-trigger groups. Group two triggers only when at most one of them can ever be
   satisfied for a given PR, such as `merged` versus `closed`; triggers that can be satisfied at
   different times or re-satisfied after a push each need their own group. The `--message` is the
   wake payload (a secret — never echoed by `list`); `--expires-in` bounds the watch so an abandoned
   run's watch self-expires. Record the returned callback/group ids in your working notes for re-arm
   and cleanup.

   ```bash
   PR="$PR_NUMBER"
   MSG="boss-build: CI/PR state changed for PR #$PR — reconcile and continue."
   BOSS_BUILD_PIN="$(git rev-parse --absolute-git-dir)/boss-skill-pins/boss-build/${BOSS_AGENT_SESSION_ID:-local}"
   BOSS_BUILD_TOOLBOX="$BOSS_BUILD_PIN/toolbox"
   [ -f "$BOSS_BUILD_PIN/.boss-skill-pin.json" ] || { echo "BLOCKED: boss-build skill pin missing - re-run Preflight"; exit 1; }
   export BOSS_BUILD_TOOLBOX
   WATCH_TRIGGERS="$(
     node --input-type=module -e '
       import{pathToFileURL as u}from"node:url"
       const {resolveCallbackAdapter}=await import(u(process.env.BOSS_BUILD_TOOLBOX+"/callback/adapter.mjs").href)
       process.stdout.write(resolveCallbackAdapter(process.env).policy.watchTriggers.join("\n"))
     '
   )"
   # Read the expiry from the SAME policy the triggers come from. Never hardcode a duration
   # here: a literal is what gets edited down.
   WATCH_EXPIRY="$(
     node --input-type=module -e '
       import{pathToFileURL as u}from"node:url"
       const {resolveCallbackAdapter}=await import(u(process.env.BOSS_BUILD_TOOLBOX+"/callback/adapter.mjs").href)
       process.stdout.write(resolveCallbackAdapter(process.env).policy.defaultExpiresIn)
     '
   )"
   # Newline-delimited, read one line at a time. A bare `for T in $WATCH_TRIGGERS` iterates ONCE
   # under zsh — which does not word-split an unquoted parameter expansion — registering a single
   # watch whose trigger name is the whole space-joined string, and no real trigger at all.
   printf '%s\n' "$WATCH_TRIGGERS" | while IFS= read -r T; do
     [ -n "$T" ] || continue
     boss callback add "$PR" "$T" --group "buildwait-$PR-$T" --independent-watch --message "$MSG" --expires-in "$WATCH_EXPIRY" --json </dev/null
   done
   ```

   **`--independent-watch` on every leg is deliberate, not decoration.** A per-trigger group means these watches never cancel each other, which is what a non-exclusive fan-out needs — but it is byte-identical, from the daemon's side, to the mistake of splitting a mutually exclusive pass/fail pair across two groups and stranding the losing leg until it expires. The daemon warns on that shape at registration. The flag records the intent so this fan-out stays silent and the warning keeps meaning something when it does fire. It changes nothing about when a watch fires.

   **A watch must outlast the wait it backs.** `policy.defaultExpiresIn` is sized for that; the
   bounded poll's own budget is not. Never harmonise the expiry down to the poll bound — they are
   independent mechanisms, and matching them means both lapse together and nothing is left
   holding the wait.

   When `callbacksAvailable(env)` is false, **skip registration and fall through to the bounded
   poll** — never fail the wait because callbacks are missing. If a `registerWatch` call nonetheless
   errors at runtime under a **true** gate (e.g. an older host that lacks the `boss callback`
   subcommand), treat it exactly like the gate-false path — skip and rely on the bounded poll below,
   never a failed wait.

2. **Reconcile on wake — a callback is a nudge, not a verdict.** A wake (or a poll return) means
   _look_, not _act_. Query real state before changing course:

   ```bash
   node "$BOSS_BUILD_TOOLBOX/pr-state.mjs" view --pr "$PR"   # state, isDraft, mergeStateStatus, rollup
   ```

   Decide from that real state, not from the trigger name, and record which conjunct declined:

   - `ready` — the rollup was read successfully, is non-empty, every entry is terminal, none failed,
     the PR is open and not a draft, and `mergeStateStatus == "CLEAN"`.
   - `not-yet` — the read succeeded, but one of the `ready` conjuncts is false. Keep waiting unless
     the PR is red or left this workflow's hands.
   - `could-not-evaluate` — the rollup could not be read, the rollup was empty, or
     `mergeStateStatus` is `UNKNOWN`/unreadable. Report this outcome by name; never fold it into
     `not-yet`, and never let it reach `ready`.

   Decide the check half of those conjuncts with
   `$BOSS_BUILD_TOOLBOX/pr-check-state.mjs classify` rather than by reading the rollup by eye: it is
   the same verdict the bounded poll below uses, it reconciles a null-shaped node against the named
   context before that node can contribute `unknown`, and its `green` / `failing` / `pending` /
   `unknown` map onto `ready` / red / `not-yet` / `could-not-evaluate` respectively. Read its inputs
   with `node "$BOSS_BUILD_TOOLBOX/pr-state.mjs" read --pr "$PR" > "$STATE_FILE"` (the daemon's
   cached `boss pr state`; labelled `gh` only when no daemon answers) and pass that file as
   `--pr-state`: it supplies the head SHA, the checks and the head's workflow runs, so a head run
   still queued or running holds the verdict at `pending`, and a prior context whose workflow has no
   run on the head is `notTriggered`, not absent. Pass the prior head's `pr-state.mjs view` output
   (its `statusCheckRollup`, saved only from a read that exited 0) as `--prior` whenever the run has it (a bare array of names still works): a path-filtered follow-up push shrinks the check set, and the
   reason `absent-gate` is what separates a gate that vanished from one that is merely queued.
   Decide the merge-state half with the same helper's `merge-state` subcommand. That one reading
   never settles green: only the bounded poll below (two fresh greens of one head) does.

   To detect advisory reviewers that concluded `NEUTRAL` because their quota is spent (the
   `--pr-state` envelope carries no check-run titles), run a separate advisory side call after the
   gating `--pr-state` call — never pass `--check-runs` into the gating call. Fetch the head's
   check runs with `gh api "repos/{owner}/{repo}/commits/$HEAD_SHA/check-runs?per_page=100" --paginate --slurp > "$RUNS_FILE"`,
   where `$HEAD_SHA` is the envelope's `head_sha` so both reads describe one head. Only when that
   fetch exited 0 and wrote a non-empty file, run
   `node "$BOSS_BUILD_TOOLBOX/pr-check-state.mjs" classify --check-runs "$RUNS_FILE"` and read
   **only** its `advisoryUnavailable` field; ignore that call's `state` and `reason` (REST check
   runs carry no workflow attribution and can include a replaced cancelled run). Otherwise treat
   `advisoryUnavailable` as unknown (`[]`) — do not pass an empty or missing file to `--check-runs`,
   which makes `classify` report `unreadable` (`payload is empty or missing`). A failed side fetch
   or side call never changes or holds the settle: the gating verdict comes from the `--pr-state`
   call alone.

   A check count of zero is not a pass. An empty commit that skips CI can produce a head SHA with no
   merge workflow runs; a rollup containing only third-party checks can satisfy a bare non-empty
   check test while nothing required to merge has run. `ready` therefore needs both the non-empty
   all-terminal rollup and GitHub's `CLEAN` merge-state signal. Red routes back to **Step 8
   (boss-repair)**; `merged`/`closed` means the PR left this workflow's hands, so stop via
   **Stop cleanly** without re-opening or re-pushing.

3. **Dedup — delivery is at-least-once.** Callbacks may deliver more than once. Guard every state
   change on real PR state (step 2) and on the callback id: a wake whose reconciliation shows the
   action already happened (PR already ready, already merged, checks already green) is a **no-op**.
   Never take an irreversible action (ready, comment, status move) purely because a wake arrived.

4. **Re-arm while still waiting.** A one-shot watch is consumed when it fires. Re-arm a trigger only
   when the reconcile in step 2 just read that trigger's condition as **false**. Re-arming a trigger
   whose condition still holds fires it immediately and burns the watch. When a trigger is skipped
   for this reason, record the skip by name, and state that the bounded `policy.fallbackPoll` is the
   sole wait mechanism for that trigger until a later reconcile reads its condition as false; arm it
   on that later reconcile. On `could-not-evaluate`, arm nothing and keep polling.
   Use `boss callback list` to see which triggers are still live and only re-arm the
   missing, safe-to-arm ones (avoids duplicate watches).
   State-matching is the default. When a consumer needs a new unsatisfied → satisfied edge instead,
   pass the CLI's `--on-transition` flag through the adapter's `onTransition` argument.

5. **Bounded fallback poll — and `--watch` is not the bound.** Whether or not a watch is armed, back
   the wait with the bounded poll below. When callbacks are available it is a safety net for a
   missed/expired delivery; when they are not, it is the sole wait mechanism.

   Do **not** reach for `gh pr checks "$PR" --watch --fail-fast` here. It has **no timeout of its
   own**, and a shell `sleep` loop cannot supply one either: its budget outlives one tool call, it
   keeps nothing between calls, and a harness can neuter its delay. The bound is
   `$BOSS_BUILD_TOOLBOX/ci-wait.mjs run`, one foreground tool call per chunk:

   ```bash
   PR="$PR_NUMBER"
   BOSS_BUILD_PIN="$(git rev-parse --absolute-git-dir)/boss-skill-pins/boss-build/${BOSS_AGENT_SESSION_ID:-local}"
   BOSS_BUILD_TOOLBOX="$BOSS_BUILD_PIN/toolbox"
   [ -f "$BOSS_BUILD_PIN/.boss-skill-pin.json" ] || { echo "BLOCKED: boss-build skill pin missing - re-run Preflight"; exit 1; }
   node "$BOSS_BUILD_TOOLBOX/ci-wait.mjs" run --pr "$PR"
   ```

   - **Daemon first.** Each reading is `boss pr state` and each delay `boss pr wait --until
checks-settled`, which webhooks wake; it reads with `gh` (under a fallback usage label) only when
     no daemon answers. Relay the verdict's `source` (`daemon` or `gh-fallback`).
   - **`continue` means call again.** Each `run` reads before any delay, takes its own delay
     in-process and proves it elapsed, bounds every read, and returns inside one tool call (it
     refuses, exit 2, any `--chunk-ms` plus `--read-timeout-ms` over 570000). `state: continue` is
     the only non-terminal verdict: issue the same command in a **new** tool call, and never assign
     it to `CI_WAIT_STATE`. Never loop over `run` inside one call or background it. Any other
     `state` is the verdict — `CI_WAIT_STATE=<state>`.
   - **The budget lives on disk.** The helper keys a wall-clock budget (default 60 minutes,
     `--budget-ms`) to the PR and the head SHA it reads itself, so carry nothing between calls; a
     new head is a fresh wait (`headChanged: true`). Relay its stderr lines — the first read names
     the red signal or the pending count.
   - **No verdict line is no reading.** A call killed or timed out before printing its JSON line is
     neither `timeout` nor `unknown`: issue `run` again. The next `run` counts the interrupted chunk
     and ends the wait as `unknown` (`repeated-interruption`) after three in a row.
   - **The state file is a latch of the last read, not the current condition.** The `status` verb
     (`--pr "$PR" --head-sha "$SHA"`) returns that reading with `fresh: false` and its `ageMs`; only
     `run` probes.

   The verdict is `classifyChecks` from `$BOSS_BUILD_TOOLBOX/pr-check-state.mjs`, and the helper
   restates none of its rules: a null-shaped rollup node is reconciled against the named contexts
   of `gh pr checks` before it may terminate the wait; `green` is `settled`, `failing` is `failed`,
   pending and an empty or unreadable rollup keep waiting, and every other shape — `absent-gate`
   (the verdict carries its `absentGateRemedy`), no gate ran, a delay that did not elapse
   (`delay-inert`) — is `unknown`. It settles only once every head workflow run has completed and
   green has held for two reads; a failed workflow-runs read never settles. A pending verify claim
   or `waiting:` hold on the head is verify-stage work, so the wait excludes it and reports it in
   `verifyHold`, while a terminal verify status still counts.

   On `CI_WAIT_STATE=timeout` the wait expired with the checks still unsettled; on
   `CI_WAIT_STATE=unknown` a read landed on a rollup this wait will not call green. **Both are
   unknown, never green, and both route identically**: do not ready the PR, do not report green, and
   do not silently loop again. Route them the way the caller's step routes an unreadable check set —
   Step 8 to `policy.repairCap`, Step 10 to `policy.settleCap`, and a cap reached with the state
   still unknown to BLOCKED naming the PR and the elapsed allowance. Only `settled` is green and only
   `failed` is red; treating either unknown state as a third, softer outcome is how a fail-open green
   re-enters through the consumer after the poll itself was made fail-closed.

6. **Clean up on wait exit.** When the wait phase ends (green + readied, or routed to BLOCKED/Stop),
   run `boss callback remove --all --pr "$PR" --repo "$(gh repo view --json nameWithOwner -q .nameWithOwner)" --json`
   (`--repo` keeps a same-numbered PR in another repo out of scope). It removes every live
   (`active`/`leased`/`triggered`) watch this chat owns on the PR, re-lists the same scope, and exits non-zero with the survivors in
   `remaining_active`; treat that as a failed cleanup to report, never as done. A run that matched
   nothing still prints `Removed 0 …; 0 active remain.`, so silence is never the success signal. Do
   not leave cleanup to `--expires-in`: repeated re-pushes and Step 10 settle arms accumulate one
   watch each, and every one left armed fires into a chat whose run is over. A re-push after Step 12
   (a post-terminal follow-up in the same chat) re-opens the wait, so it ends with the same Step 12
   cleanup. On `REVIEW_READY`/`PARTIAL`, Step 12's `ci-watch.mjs classify` runs after the cleanup,
   sees zero live watches, and re-arms exactly the `missingTriggers` the handoff still owes, once —
   unless a verify hand-off took (`handed-off`), which re-arms nothing.

## Invariants

- **Reconcile before act, always** (`policy.reconcileBeforeAct`). No terminal action is driven by a
  callback trigger name alone.
- **Idempotent under duplicate/late delivery** (`policy.dedupById`). Re-delivery is a no-op.
- **Group only mutually exclusive triggers.** Sharing a group across triggers that can both hold
  makes the first fire cancel a still-needed watch.
- **Graceful degradation gated on `callbacksAvailable`.** Gate false ⇒ skip `registerWatch`, use
  `fallbackPoll` — an explicit no-op, never a failed wait. The gate, not a runtime CLI failure,
  decides, and a false gate **reports its reason** (`callbacksUnavailableReason(env)`) so a fallback
  poll is always explained.
- **A cron job is never a monitor.** `boss cron` starts a **new session** per fire, overlaps itself,
  and outlives the run it was pointed at — nothing about finished work retires a schedule. It is for
  starting work on a schedule, never for waiting on work already in flight. Wait with a callback or
  the bounded in-turn `fallbackPoll`; observe with `boss chats` / `boss show` / `boss tail` /
  `boss session checks`.
- **Project-agnostic.** Only the generic `boss callback` interface and `gh` are named; no host- or
  tracker-specific identifiers appear here.
