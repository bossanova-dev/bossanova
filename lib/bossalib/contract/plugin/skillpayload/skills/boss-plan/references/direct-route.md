# Direct route (a small ticket goes straight to build)

Phase 1 sends a ticket here when `plan-draft-tier.mjs route` prints `direct`: it is small, it
touches nothing sensitive, and it already says what to change and how to tell it is done. There is no
drafter, no plan attachment, no reviewer and **no description write**. The build stage works from the
title and description. An [epic batch](epic-batch.md) runs these steps for each `direct` child, with
`<CHILD-ID>` as `<ISSUE-ID>`.

1. **Recheck** with the [fresh recheck](planning-claims.md#recheck-at-write-boundaries): exit 3 releases
   the claim and ends `noop` with no planning writes, exit 2 aborts closed. An epic child uses
   `epic-child-gate` instead.
2. **Dependencies.** Run SKILL.md Phase 4 step 4(a–e) as on a `writePlan` tracker: no description
   write, so dependency notes go in the run report. There is no open-PR scan and no
   premises file.
3. **Labels.** Write `{"labels": [<content labels that apply>], "agentBuild": true, "openQuestions": [<each dependency question>]}`
   to `.linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.draft-metadata.json`, then run Phase 4 step 2.
   A question there adds `agent-question`.
4. **Save.** Repeat step 1, then make one tracker write: the labels, the `estimate` that `route` printed, priority (keep a
   reporter-set one, else rank it against the planned backlog) and the planned state. A rejected
   estimate: retry without it and warn.
5. **Comment** once, through `writeComment`: `Skipped planning (direct route): <the route's reason>.`
   Add each question from step 3 to it, since no plan carries them.
6. **Verify** by reading the ticket back into a new file:

   ```bash
   bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh node tracker/cli.mjs read-issue --id <ISSUE-ID> --out-file .linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.writeback.json
   ```

   Exit 2 uses the [snapshot fallback](planning-claims.md#claim-before-drafting), saving the same
   file with its `labels`.

   ```bash
   bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh node plan/plan-run-guards.mjs idempotence .linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.writeback.json --selected-id <ISSUE-ID>
   ```

   Anything but `noop` with `skippedPlanning` is a failed write: keep the scratch and report it.

A single ticket then finishes with Phases 5 to 7, outcome `planned`; an epic child is recorded and
the batch goes on.
