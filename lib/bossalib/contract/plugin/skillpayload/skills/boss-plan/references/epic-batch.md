# Epic batch (an epic's queued children, planned together)

Phase 1 sends a selected issue here when `plan-child-fanout.mjs route` says `epic-batch`: it is the
epic, `<ISSUE-ID>`, and it has children waiting in the planning queue. One session plans up to
`EPIC_BATCH_CAP` of them with one recon, one drafter and one review pass, then writes each child back
in turn. The epic itself is not planned as a ticket. Children past the cap stay queued for a later
sweep.

The planning claim this run took on the epic in Phase 1 is the lock. While it is live, selection
offers none of the epic's children and a run on a named child stops. The children are not claimed one
by one. A crashed run frees the epic when its claim forfeits, and loses only the children it had not
written.

**Renewal.** The claim lasts two hours from its newest comment, so a batch renews it as it goes.
`epic-child-gate`, and `dispatch-wait` when you add
`--claim-receipt <SCRATCH>/<ISSUE-ID>.claim-receipt.json` to it, check its age. Add that flag to every
`dispatch-wait` below unless Phase 1 continued unclaimed. Exit `5` means a renewal is due: post the
printed comment on the epic through `writeComment`, record its id with `plan-claim.mjs record-comment`,
then run the same call again. A claim not renewed within 1 h 55 min is lost for good. Never edit or
delete the earlier comment before the final release.

This file has two parts: the orchestrator's steps, then the brief for the drafter. Below, `<SCRATCH>`
is `.linear-plans/run-<RUN-SCRATCH-ID>` and `<LEDGER>` is `<SCRATCH>/<ISSUE-ID>.fanout-ledger.json`.

## Orchestrator

### 1. Confirm and initialise

Hold the epic's claim before this step: `init` reads the children's claims, and that order is what
stops two runs planning one child.

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh fanout-init --run-scratch <SCRATCH> --issue <ISSUE-ID> --children <id,id>
```

Pass `--children` only for an `epic` unit from the sweep, with that unit's child ids. The step prints
the planning order, every skipped child with its reason, and any warning. It then snapshots each
child and prints the sentinel context; copy `RUN_ID` and `RUN_DIR` literally into the calls below.
Print the skips and warnings.

Interactive: ask one `AskUserQuestion`, "plan these N children (M skipped) / plan the epic as one
ticket / cancel". "One ticket" returns to Phase 1 as a `single` route. Children are always planned
headless, so their forks become open questions.

With an empty order there is nothing to draft: go to step 5.

**Label the epic before any child is written**, so a run that stops part-way leaves an epic and not a
ticket the next sweep would plan beside its children. Follow step 5's read, `parent-flip` and claim
check, with `--start` added to `parent-flip`, and make its write the same way. When it asks for no
write, as for an epic that is not queued itself, go on to the children. A lost claim here
(`claim-renew` exit `3`) goes to step 6. Any other failure, exit `2` included, fails the run before a
child is written.

Headless, size each child in the order as SKILL.md Phase 1 sizes a ticket, from its
`<CHILD-ID>.snapshot-source.md`, with `--issue <CHILD-ID>` and
`--issue-json <SCRATCH>/<CHILD-ID>.precheck.json`. A child whose work depends on a sibling still
waiting to be planned is `--clear no`. Write each `direct` child per
[`direct-route.md`](direct-route.md), gated and recorded as in step 4. If none is left `queued`, go to
step 5.

### 2. Dispatch one drafter for the set

Dispatch and hold one `general-purpose` subagent as SKILL.md Phase 2 step 3 does (role
`planDrafter`, `dispatch-mark`, `dispatch-wait`, the epic's heartbeat), but send it to the
[drafter's brief](#drafters-brief) in `<PIN-DIR>/references/epic-batch.md` with the epic's id, the
ledger path, `PIN_DIR`, `RUN_SCRATCH`, `RECON_REF`, `team`, `RUN_SENTINEL`/`RUN_DIR`/`RUN_ID` and, when
`operations --require createIssue,appendDependency` exits 0, `allowSiblingSplit: true`. Follow the
[exit table](headless-dispatch.md#hold-the-dispatch-in-turn-with-wait).

However the dispatch ended, collect what it finished:

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh fanout-drafts --run-scratch <SCRATCH> --issue <ISSUE-ID> --run-dir <RUN_DIR> --run-id <RUN_ID>
```

It checks each child's draft on disk, adopts its metadata, shares the drafter's open-PR snapshot,
records an unusable draft as failed and prints the summary. Do not redispatch: a failed child keeps
its queue label and a later sweep plans it. When any child failed here, run `notes-record.mjs add` as
Phase 2 step 4 does.

### 3. Review the set once

Review only the children whose `plan-draft-tier.mjs show` prints `planReviewers: true` (none ⇒ skip
this step), following [`extension-reviewers.md`](extension-reviewers.md) with these differences:

- Each extension gets **one** subagent for the whole set. Run `ext-paths` with `--issue <CHILD-ID>`
  for every queued child, and give the subagent one ordinary envelope per child to answer in ledger
  order. The envelope contract is unchanged.
- The heartbeat path comes from `ext-paths --issue <ISSUE-ID>`. The subagent writes its one sentinel
  after its last envelope.
- Leave `--extension` and `--leg-deadline` off `dispatch-wait`; that deadline is sized for one plan.
- Settle and fold each child's `outPath` into that child's plan and description. A missing envelope
  is a recorded skip for that child only.

### 4. Write each child

Take the children the summary lists as `queued`, in ledger order, and finish one before starting the
next. For each:

1. Run the gate. It checks the epic's claim, renews its lease and re-reads the child:

   ```bash
   bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh epic-child-gate --run-scratch <SCRATCH> --issue <ISSUE-ID> --child <CHILD-ID>
   ```

   | Exit | Meaning                                                     | Next                  |
   | ---- | ----------------------------------------------------------- | --------------------- |
   | `0`  | the claim is ours and the child is unchanged                | write this child      |
   | `3`  | the epic's claim is lost                                    | write no more; step 6 |
   | `4`  | a peer or a person changed the child; it is recorded failed | next child            |
   | `5`  | the claim is due for renewal                                | renew it, run again   |
   | `2`  | could not evaluate                                          | write no more; step 6 |

   Add `--unclaimed` only when Phase 1 continued unclaimed.

2. Run SKILL.md Phase 4 with `<CHILD-ID>` as `<ISSUE-ID>` in this same scratch and the ledger's
   `planPath`. The issue UUID Phase 4 asks for is this child's `uuid` in the ledger. This gate
   replaces every fresh planning recheck Phase 4 asks for, so run it again immediately before the
   attachment prepare. Do not run it after that. It would read this run's own writes as another run's
   and record a planned child as failed. In Phase 4 step 4 pass each of the ledger's `siblingIds`
   to `fetch-candidates` as `--id`.
3. Record the result. `planned` needs a verified write-back. Anything else is `failed --reason
<reason>`, and the run goes on to the next child:

   ```bash
   bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh node plan/plan-child-fanout.mjs record <LEDGER> <CHILD-ID> planned
   ```

   After a write-back `drift`, keep this run's scratch and name it in the report.

### 5. Finish the epic

Skip this step when a child filed siblings in this run: they are queued under the epic and the ledger
predates them. Otherwise read the epic fresh:

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh node tracker/cli.mjs read-issue --id <ISSUE-ID> --out-file <SCRATCH>/<ISSUE-ID>.precheck.json
```

Then ask for the one write it may need:

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh node plan/plan-child-fanout.mjs parent-flip <LEDGER> <SCRATCH>/<ISSUE-ID>.precheck.json
```

Unless Phase 1 continued unclaimed, check the claim right before that write:

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh claim-renew --claim-receipt <SCRATCH>/<ISSUE-ID>.claim-receipt.json
```

On exit `0` or `4`, make the write `parent-flip` asked for, if any. `5` renews and runs it again, and
`3` or `2` skips the write.

`read-issue` exit 2 uses the [snapshot fallback](planning-claims.md#claim-before-drafting), which must
carry `labels`. `write: true` means one `moveState` with exactly `labels` and, when non-null, `state`,
whatever `flip` says. Never send the description, estimate or attachments. Read it back; a mismatch
fails the run. Without `write: true` make no write. Print its `reasons`.

### 6. Report and clean up

Print `plan-child-fanout.mjs summary <LEDGER>` as a table (id, title, outcome) with the result of step
5, then follow SKILL.md Phases 5 to 7. The outcome is `planned` when the summary says `ok: true` and
any epic write verified. A lost claim is a clean stop: name the unwritten children, and end `planned`
if any child was written or `noop` if none was. Everything else is `failed`, with a non-zero exit.

## Drafter's brief

You plan every `queued` child in the ledger, unattended, in this one context. Never call
`AskUserQuestion`. You make no tracker writes. [`headless-drafting-brief.md`](headless-drafting-brief.md)
is your brief for each child; read it once. These differences apply:

- **Names.** `<CHILD-ID>` stands wherever it says `<ISSUE-ID>`, in the same `<RUN-SCRATCH-ID>`.
  `PLAN_PATH` is the child's `planPath` in the ledger. The heartbeat is the exception: always beat
  `<SCRATCH>/<ISSUE-ID>.dispatch-heartbeat.json`, with the epic's id.
- **`allowEpic: false`.** `allowSiblingSplit` is as you were given it.
- **One recon.** Do Step 2 once for the set, before the first plan: read every child's snapshot, then
  the code they share. Run `open-prs` and `fetch-candidates` once with the epic's id as `--issue` and
  output name, passing every child as `--id`. After that, read only what a single child still needs.
- **Consistent plans.** Decide shared interfaces, names and file ownership once. When a
  plan needs another child to land first, say so in its risks and name the shared files. Do not list
  that child as a premise: this run changes its state.
- **One child at a time.** In ledger order, do Steps 1 and 3 to 8 for a child before starting the
  next, so a crash costs only the unfinished ones. Pass `--name draft-<CHILD-ID>` to `draft-verify`.
  Write the child's Step 9 object to `<SCRATCH>/<CHILD-ID>.draft-returned.json` before that call.
- **A child you cannot plan** gets no sentinel. Go on to the next.

When the last child is done, write the run's own sentinel and return only the ids you finished:

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh node bs-run-sentinel.mjs write <RUN_DIR> <RUN_ID> draft ok
```
