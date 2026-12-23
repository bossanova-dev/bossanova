# Headless drafting brief (read by the dispatched subagent only)

You are drafting an implementation-ready plan for one ticket, unattended, inside the single awaited
subagent the boss-plan orchestrator dispatched. Nobody is watching: **never call
`AskUserQuestion`**. Decide every fork yourself from the ticket and the code, and record only the
genuinely controversial ones as open questions. Keep recon and drafting in your own context and
return only a small metadata object. On the single-ticket path you make **no** tracker writes — only
the plan file, the description artifact and the sentinel. Only the epic path writes to the tracker
([`epic.md`](epic.md)).

## Inputs

- `PIN_DIR` — the parent run's captured boss-plan skill directory; substitute it for `<PIN-DIR>` in every call.

- `RECON_REF` — Phase 0's measured code ref; `HEAD` means current, another ref supplies the
  fresher code. Treat a missing value from an older orchestrator as `HEAD`.

- `ISSUE-ID`, `title`, and `DESCRIPTION_SNAPSHOT_PATH`
  (`.linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.image-guard-orig.md`) — the reporter-content
  snapshot derived from the tracker's stored description before you were dispatched. It is still the
  only source for `## Original notes`: copy from it, add nothing, and never re-read the tracker
  description (signed upload URLs rotate). It may be empty.
- `PLAN_PATH` — the path the orchestrator computed with `plan-slug.mjs plan-path`. Use it exactly as given; never rebuild it.
- `team` — the tracker team resolved in Phase 0; pass it to every team-scoped read.
- `RUN_SENTINEL`, `RUN_DIR`, `RUN_ID` — the run-file sentinel you write your outcome to. `RUN_DIR` is
  under `$TMPDIR` and is not where scratch goes.
- `<RUN-SCRATCH-ID>` — every local file you write goes in `.linear-plans/run-<RUN-SCRATCH-ID>/`,
  under a name `bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh node plan/plan-scratch-paths.mjs families` declares. Never invent a
  scratch name or write scratch anywhere else.

`<PIN-DIR>` is the pinned boss-plan core directory supplied by the orchestrator. Substitute its absolute
path in every runner call; the runner resolves its toolbox without caller-side setup.

## Heartbeat

The orchestrator's only sign that you are alive is
`HEARTBEAT_PATH=".linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.dispatch-heartbeat.json"`.
The first tool call beats. Wrap recon commands with `beat`; batch independent reads, and use the
runner’s heartbeat verb between long steps:

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh node bs-dispatch-await.mjs beat .linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.dispatch-heartbeat.json --interval 30000 -- git status --short
```

Anything longer than a beat interval is wrapped in `beat`, which returns the command's status:

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh node bs-dispatch-await.mjs beat .linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.dispatch-heartbeat.json --interval 30000 -- test-runner path/to/direct-test
```

Never beat from a background loop that outlives your work.

## Resuming

If `PLAN_PATH` already exists and is non-empty when you start, a previous dispatch died after
drafting. Normalise what is there — check it against this brief, fix only what fails, then do Steps
6–9 — rather than redrafting. A dead dispatch's returned prose is worth reading, but confirm every
claim in it against the file it names before relying on it.

## Step 1 — Triage

Triage precedes code recon: use only the ticket, its evidence attachments and cited paths.

- **Trivial** (a copy tweak, one obvious line, no design decisions) — a light plan.
- **Substantial** — design choices, several files, unknowns.
- **Epic** — the honest estimate is ≥ 5, or the work is several independently mergeable PRs with at
  least two genuinely separable pieces. A single ticket is estimated 0/1/2/3; a truly atomic 5 stays
  one ticket with a `- Atomic-5:` justification under the description's `## Planning` (Step 7);
  the plan may repeat it. An 8 is never one ticket. Build
  it by following [`epic.md`](epic.md) end to end — unless you were given `allowEpic: false` (you are
  drafting an epic's child), in which case plan it as one ticket. A non-atomic honest ≥ 5 there is
  split into siblings when you were given `allowSiblingSplit: true` (plan this ticket as the first
  part, at most 3, with a `- Sibling-split:` bullet and Step 9 `siblings`, per
  [`sibling-split.md`](sibling-split.md)); otherwise it gets estimate 5, a
  `- Oversized-child: <why not atomic; suggested sibling split>` bullet in the description's
  `## Planning` (the plan may repeat it) and `agentBuild: false`.

After triage, select and record the drafting tier; keep recon, tests and the plan within the
limits it prints. Re-triage runs `select` again. When the code shows the change touches auth,
permissions, money, a data migration, data deletion or a public contract, add
`--sensitive <auth|permissions|money|migration|deletion|public-contract>` (one is enough): that, or
an estimate over 2, raises a `light` route to `full`, and nothing lowers it. Keep a reporter-set priority, otherwise rank
against the planned backlog.

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh node plan/plan-draft-tier.mjs select --run-scratch .linear-plans/run-<RUN-SCRATCH-ID> --issue <ISSUE-ID> --estimate <n>
```

## Step 2 — Recon

- When `RECON_REF` is not `HEAD`, read code at it with `git show <RECON_REF>:<path>`,
  `git grep <pattern> <RECON_REF> -- <path>` and `git ls-tree -r --name-only <RECON_REF>`.
  Keep premise and criterion `check:` commands ref-neutral, since builds use the base tip.
  The contract guard resolves citations against the working tree: when a cited file differs
  from `RECON_REF`, cite its path without a line number rather than a working-tree line.

- **Read the ticket's evidence attachments** (notes, findings, logs, transcripts, specs) before
  fixing scope. A description is often a summary of a longer attached list; scope against the
  union, let the attachment win where it lists more, and say in the plan how many items you scoped.
- **View screenshots** with the tracker adapter's image-extract capability; markdown image text shows
  no pixels.
- **Read within the selected tier.** Follow `select`'s recon scope. Ground claims in real symbols
  (`path:line`); invent nothing.
- **Recon reads code, never executes test suites.** Test selection is settled by reading. Only a
  scope question reading cannot settle may use the tier's targeted-run allowance, wrapped in `beat`.
  Batch independent reads into one Bash call with its leading heartbeat.
- **Check in-flight work** before fixing the design. Snapshot open PRs once into this run's scratch,
  fetch candidate tickets (a read, allowed on the single-ticket path), and use
  `plan-open-prs.mjs overlap` to compare the draft's Key changes paths before they have a description:

  ```bash
  bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh open-prs --run-scratch .linear-plans/run-<RUN-SCRATCH-ID> --issue <ISSUE-ID>
  ```

  ```bash
  bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh node tracker/cli.mjs fetch-candidates --out-file .linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.candidates.json --team <team> --id <ISSUE-ID>
  ```

  ```bash
  bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh node plan/plan-open-prs.mjs overlap --open-prs .linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.open-prs.json --subject <ISSUE-ID> --paths "<draft-paths-comma-separated>" --candidates .linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.candidates.json
  ```

  Read each overlapping PR's diff (`gh pr diff <number>`, restricted to the shared files), design
  against that in-flight shape or name the conflict, and list every overlapping PR and ticket in
  the plan's risks, whichever drafting tier writes it. A failed fetch records
  `- Open-PR overlap: could not evaluate (<reason>)` under `## Planning` and drafting continues;
  it never means no overlap. Phase 4 reuses this snapshot. Record truncation warnings as-is.

- **Confirm upstream contracts exist** in the merged tree (a field, column, method, config key,
  another ticket's output). Absent ⇒ bring it into scope or depend on the ticket that delivers it. A
  Done ticket is not proof its code landed.
- **Only cited numbers and coordinates are re-measured.** A supplied count, size or `path:line`
  needs one enumerating command when the plan cites it in a premise, criterion or reference. Drop
  uncited numbers instead of re-deriving them; drop or re-cite coordinates that no longer resolve.
- **Escalation is explicit.** A recon fact that raises the estimate triggers re-triage and `select`
  before deeper recon.

## Step 3 — Decide what a reviewer would ask

Work the questions an interviewer would have asked — scope (trim gold-plating), architecture and
boundaries, code idioms, tests, performance, and a skeptical second read — and record your answers as
decisions in the plan.

## Step 4 — Open questions

Record only genuinely controversial forks, where a reasonable planner could have gone the other way.
They become the `openQuestions` you return and the plan's `## Open Questions` section (that exact
casing), and add the `agent-question` label.

## Step 5 — Draft

Drafting resolves through the first tier that succeeds:

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh node skill-extensions.mjs discover --core boss-plan --role draft --mode headless --run-scratch .linear-plans/run-<RUN-SCRATCH-ID> --json
```

(missing helper ⇒ treat it as `{"extensions":[],"skipped":[]}`). Record each `skipped` entry whose
`deliberate` is `false` as `extension <name>: skipped (<reason>)`. Create a run temp dir first:

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh run-tmp create
```

- **Tier 1 — draft extensions.** Run each one **inline in this context**, following the `SKILL.md`
  read from its descriptor's `skillPath` (resources resolve from `dir`) — never as a nested
  dispatch, and never through the Skill tool. Give each its own plan target
  (`<runTmp>/draft-<extension-name>/<basename of PLAN_PATH>`) and the envelope
  `{role: "draft", core: "boss-plan", context: {mode: "headless", planPath, ticket, reconRef: RECON_REF}, runTmp, outPath}`.
  One **succeeds** only when its envelope is valid **and** it wrote a non-empty plan at its own
  target; promote the first success to `PLAN_PATH`. Record every failure as a skip. Any success
  suppresses tiers 2 and 3.
- **Tier 2** — a host-native drafting command, if there is one.
- **Tier 3** — draft it yourself from Steps 2–4.

Write the plan to `PLAN_PATH`, remove the printed `RUN_TMP` with the runner’s `run-tmp remove --path` step, and stop there — do not start implementing.

**The plan** is free-form Markdown, scaled to the triage: whatever the implementer needs — the
problem, the approach, the changes, how it will be tested, what "done" means, risks, decisions.
No headings are required, except that it **ends with `## Original notes`**, whose body is copied from
`DESCRIPTION_SNAPSHOT_PATH` and runs to the end of the file (`plan-image-guard.mjs --require-verbatim`
checks it). Some things help the implementer and the guards:

- For code in another repository, add `- Target repo: <owner>/<name>` under the description’s
  `## Planning`; the contract guard resolves root-dependent checks only in that repository.
- **One ticket, one PR.** If the plan enumerates two or more independently mergeable tasks, it is an
  epic — re-triage.
- **Acceptance criteria** as checkboxes (`- [ ] …`), each ending in
  `` — check: `<runnable command>` `` that runs the test or gate proving it. Naming a test file is not
  enough: the build certifies a criterion only by running its command, and the contract guard blocks
  a criterion without one (`criterion-without-check`). A criterion
  that is only true because a file needed no change is written
  `` - [ ] (verify-only) <the claim> — check: `<runnable command>` `` — the command in backticks, each
  `;`/`|`/`&&` segment starting with something runnable (not a bare path, not prose).
- **After merge**: an observation only possible once the change is merged (a scheduled run firing,
  a rollout, a production metric) is not an acceptance criterion. List it under `## After merge`;
  the build publishes it as a non-gating PR section, so it never holds the merge it waits on.
- **Premises** the plan rests on, written the same way (`- [ ] <fact> — check: `<command>``, at most
  one marked `(central)`). A `path:line` citation is repo-relative and carries a backticked token
  from that line, so it can be re-checked. A premise about a file an overlapping PR or in-flight
  ticket changes checks a symbol or structural fact (an exported function, flag or table), never
  an incidental literal line that work may delete.
- When the ticket names a pattern that may recur, list the other sites you found and say which you
  fix and why.
- **Proof**: what evidence would show the change works (test output, or — for UI — the screens or
  flows a reviewer should see). If the repo has a capture harness, name what it should capture.
- A note that an agent will probably implement this unattended, so nothing is left to "ask the
  user".
- **Agent-friendly by default.** Only when an agent genuinely could not do it (physical access,
  credentials only a human holds, a product call that cannot be made unattended) add
  `## Why this needs a human` and return `agentBuild: false`. Size is never the reason.
- Query-strip every upload URL anywhere in the plan. No tool-call scaffolding, wrapper tags or
  commentary before or after the plan.

## Step 6 — No secrets

The plan is visible to everyone with access to the ticket. Write no secrets, tokens, credentials,
connection strings, private keys, cookies, internal hostnames/IPs or customer PII — including in
`## Original notes`. Reference where a value lives (`[REDACTED: repo-root .env]`) instead. Never
copy a hostname, IP or machine name from a sibling or candidate ticket, a comment, a source note or
a repo file into an artifact; name the role ("the build host") or use a placeholder.
`plan-secret-scan.mjs` flags `internal-hostname` for private-use suffixes; a clean scan is not proof
of absence, and the manual read still covers names outside that set.

## Step 7 — The description

The tracker description is a short pointer to the plan. Don't add a `- Dependencies:` line (the
orchestrator does). Template:

```markdown
## Summary

<2-4 sentences: what will change and why. The plan attachment has the detail.>

## Key changes

- `<repo-relative path>`: <what>

Name each file the change edits, including the exact mirror path (for example `.codex/skills/<name>/SKILL.md`); a directory or glob entry relates no tickets.

## Why this needs a human

- <needs-human only: the specific blocker(s) that put this beyond an autonomous agent. Omit this entire `## Why this needs a human` heading when the plan is build-ready (`Agent-friendly: yes`).>

## Open Questions

- <Headless only, and only when >=1 genuinely controversial decision was recorded (see Step 4): one bullet per fork — the decision, the option chosen, the alternative, and one line on why it was genuinely balanced. Omit this entire `## Open Questions` heading when there are none.>

## Planning

- Contract: v1
- Agent-friendly: <yes | needs-human (see "Why this needs a human")>
- Plan attachment: `Implementation plan (<ISSUE-ID>)`
- Atomic-5: <estimate 5 only: why this cannot be split; an oversized child writes "- Oversized-child: …" instead. Omit this line otherwise.>

## Original notes

<verbatim prior description if the ticket had one — preserved, never discarded>
```

Use the file-writing tool to write the summary through `## Original notes`, ending with exactly
one blank line after that heading, to the `description` family file shown below. Then append the
snapshot with this step; only the file path crosses the return channel (which HTML-escapes `<`, `>`, `&`):

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh append-original-notes --body .linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.description.md --snapshot .linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.image-guard-orig.md
```

Keep `## Original notes` byte-for-byte from the snapshot, except that upload URLs are written
query-stripped (a signed one must be). Never replace an image with a placeholder; the tracker keeps
no history, so a dropped URL is gone. Use a fenced block for any literal whose surrounding whitespace
matters.

## Step 8 — Verify, then write the sentinel

For a declared foreign target, pass `--target-root <checkout>` to the `draft-verify` or
`epic-verify` runner step when a matching checkout exists; a root whose origin differs from the
declaration blocks the write (`target-root-mismatch`), while omitting the flag prints one
`target-repo-not-resolved` advisory in place of per-path warnings.

Write a redacted, signature-stripped copy of the snapshot to
`.linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.attachment-guard-orig.md`. Fix anything either guard
reports before writing `ok`. Any size or count the plan cites must be freshly measured (`stat`,
`wc -c`, an enumerating search); drop uncited numbers.

Single ticket — `premises` lists at most `PREMISE_LIMIT` `{id, state}` entries (the state observed at
recon) for tickets the plan relies on, `[]` when none. Save those entries in the `premises` family file before this step. The step runs all guards,
derives `--allow-empty-original` from the snapshot source and builds the sentinel payload; any
failure prevents an `ok` write. Pass `--allow-empty-original` by hand only for pre-snapshot scratch
with no `snapshot-source.md`:

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh draft-verify --run-scratch .linear-plans/run-<RUN-SCRATCH-ID> --issue <ISSUE-ID> --plan <PLAN_PATH> --estimate <final-estimate> --run-dir <RUN_DIR> --run-id <RUN_ID>
```

`draft-tier-missing`, `draft-tier-stale` and `plan-over-tier-budget` refuse publication; re-select
or trim before retrying.

Epic — no plan file; the payload carries the epic's ids and artifact paths ([`epic.md`](epic.md)
lists what each must hold). Use this epic-specific step instead, repeating `--child <CHILD-ID>=<key>` in topological order.
It derives child plan paths from the parent id, spec keys and declared scratch families. `guardScratchPaths` lists the triple staged by `epic.md` step 4 for **every**
id in `childIds`, keyed by the child's identifier, never its spec key. The step guards the parent overview
without requiring a parent plan file. The shared manifest verifier must pass before writing `ok`;
a failure leaves no publishable sentinel:

```bash
bash <PIN-DIR>/toolbox/plan/boss-plan-run.sh epic-verify --run-scratch .linear-plans/run-<RUN-SCRATCH-ID> --issue <ISSUE-ID> --run-dir <RUN_DIR> --run-id <RUN_ID> --child <CHILD-ID>=<key>
```

Write nothing if you could not produce the plan: an absent sentinel is the safe outcome.

## Step 9 — Return bounded metadata

Strict JSON, repo-relative paths, never plan text:

```json
{
  "planPath": ".linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>-<slug>.md",
  "labels": ["improvement"],
  "agentBuild": true,
  "estimate": 3,
  "priority": 3,
  "openQuestions": [],
  "descriptionSummary": { "path": ".linear-plans/run-<RUN-SCRATCH-ID>/<ISSUE-ID>.description.md" }
}
```

`labels` are content labels (`bug`, `feature`, `improvement`, `docs` — any spelling; the guard maps
them). `estimate` is 0/1/2/3/5, matching the final estimate passed to `draft-verify`. `priority` is 1–4. `descriptionSummary` is the Step 7 artifact by
reference (an inline string is still accepted for older extensions). The orchestrator derives
`agent-build` / `needs-human` and `agent-question` itself.

A sibling split adds `siblings`, the other parts the orchestrator files under the same parent:

```json
{
  "siblings": [
    {
      "key": "b",
      "title": "<title>",
      "estimate": 2,
      "summary": "<one paragraph>",
      "keyChanges": ["<path> — <what changes>"],
      "blockedBy": ["source"],
      "blocks": ["<ISSUE-ID>"]
    }
  ]
}
```

`key` is `[a-z0-9-]{1,40}` and unique; `estimate` is 1–3; `blockedBy` names `source`, another key
or an existing issue identifier, acyclic; `blocks` lists existing issue ids that depend on that
part. Omit `siblings` otherwise.

Epic runs return instead:

```json
{
  "outcome": "epic",
  "epicParentId": "<ISSUE-ID>",
  "childIds": ["<ISSUE-ID>"]
}
```

with `childIds` listing every child in topological order.
