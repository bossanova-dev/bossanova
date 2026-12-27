---
title: Skills
description: The boss-* skill suite that automates the ticket-to-merged-PR lifecycle, and the adapter model that ports it to any repo.
slug: /skills
---

# Skills

The `boss-*` skills are a suite of portable, config-driven Claude Code and Codex
skills that automate the software delivery lifecycle: planning a backlog ticket,
implementing it to a review-ready pull request, reviewing the branch, orchestrating
a whole epic, repairing a red PR, and landing the work. Each
skill is a self-contained workflow you invoke by name (for example `/boss-build`),
and together they take a ticket from **Unplanned → planned Todo → PR → review →
merge** with minimal hand-holding.

`boss skills install` extracts the suite into the global skill directory of every
supported agent whose CLI is on `PATH`: Claude Code (`~/.claude/skills`), Codex
(`~/.codex/skills`), Antigravity (`~/.gemini/config/skills`), Grok (`~/.grok/skills`) and Hermes Agent
(`~/.hermes/skills`, or `$HERMES_HOME/skills` when `HERMES_HOME` is set).

Every skill is built as a **project-agnostic core** plus a few pluggable seams, so
the same suite runs in any repository. The Bossanova-specific coupling (the issue
tracker, verification-evidence publishing, the session runner, and the PR-finalize policy)
lives behind adapters that default to the Bossanova reference implementation. A repo
adopting these skills configures them with a single `.boss-skills.json` file, and can
extend a core skill's behaviour with repo-local add-ons without editing the skill
body (see [Extension System](/skills/extensions)).

## The skill suite

Each skill runs on its own, but they also compose: `boss-plan` emits a plan that
`boss-build` consumes, `boss-build` dispatches `boss-review` inside its flow, and `boss-epic` orchestrates many `boss-build` runs and drives
`boss-repair` on failures.

| Skill           | What it does                                                                                                                                                                                                                                          |
| --------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `boss-plan`     | Plans a backlog ticket: recon, a plan-review pass, finalizes the rendered plan as a native tracker attachment, and writes a summary, labels, estimate, and priority back to the tracker. Moves the ticket Unplanned → Todo.                           |
| `boss-build`    | Implements one planned ticket to a review-ready PR via subagent-driven TDD, a bounded review stack, and a clear terminal state (`REVIEW_READY` / `PARTIAL` / `BLOCKED` / `NO_CHANGE`), where `PARTIAL` opens a do-not-merge PR for a certified slice. |
| `boss-review`   | Find-then-verify code review of a branch: parallel finders and a second model propose issues, a verifier confirms each, and only verified serious issues the change introduced block. Invoked by `boss-build` or run by hand.                         |
| `boss-epic`     | Orchestrates a whole epic of planned tickets to merged PRs: dependency-ordered schedule, parallel implement sessions, serialized merges, and progress reported on the parent ticket.                                                                  |
| `boss-repair`   | Automated PR repair — fixes merge conflicts, failing checks, and review feedback.                                                                                                                                                                     |
| `boss-finalize` | End-of-session workflow ensuring all work is committed and pushed ("land the plane").                                                                                                                                                                 |
| `boss-init`     | Walks a repository and this machine through Bossanova setup one finding at a time: applies setup fixes, records declines, and collects repository changes into one setup pull request. Run it again any time.                                         |

## Run the pipeline unattended

The [ticket pipeline setup guide](https://github.com/recurser/bossanova/blob/main/docs/skills/factory.md)
walks through an unattended plan → build → verify and merge pipeline with one cron
job per stage. It covers prerequisites, labels and commit statuses, human approvals,
selection filters, extensions, and troubleshooting.

## Choose the model for each role

On Claude Code each role has a built-in model:

- Plan drafting (`planDrafter`) runs on `opus`.
- The routine implementer (`buildImplementer`) and every review and verify role run on `sonnet`.
  The verify judge is one of them.
- The hard implementer (`buildImplementerHard`) runs on the build session's own model.
- Each child session that `boss-epic` starts (`epicChild`) runs on `opus[1m]`.

These models apply even when `CLAUDE_CODE_SUBAGENT_MODEL` names another Anthropic model. To change
one, use the `models` block below.

Codex and Antigravity have no built-in models. There, the judgement roles run on the running
agent's own model: plan drafting, child planning, each review run, the correctness and security
finders, the hard implementer, the verify judge and the resolution lens. Other subagents take the
agent's subagent default.

On Claude Code each dispatch also names a reasoning effort: `high` for Sonnet and `medium` for
Opus, except the verify judge, which always runs at `high`. A subagent on another model than the
session's does not inherit the session's effort, so the skills name it. Leave
`CLAUDE_CODE_EFFORT_LEVEL` unset: it overrides every effort a dispatch names.

`boss-build` runs each task's implementer on a ladder. A task starts on the routine implementer
(`buildImplementer`). It starts on the hard implementer (`buildImplementerHard`) when it touches a
security or database review area, or when the build raises it for a listed reason. When an
implementer asks to escalate, fails its checks or lands nothing, the next attempt runs on the hard
implementer, then on the hard implementer at `high` effort. A step that would run the same model
at the same effort as the attempt that just failed is skipped. A task's first failure always gets
one retry, even when every later step would repeat it (a Sonnet session runs each step on Sonnet at
`high`). After that the build stops `BLOCKED`. Codex and Antigravity subagents run on the
session's model unless the dispatch names one, and Codex subagents also run at the session's
effort. With no `buildImplementer` configured there, the routine implementer already runs the hard
implementer's model. Codex then goes on to `high` effort, unless the session already runs at
`high`. That session, and Antigravity, which takes no effort, get the one retry. When a Codex
config sets `default_subagent_model` or `default_subagent_reasoning_effort`, the ladder no longer
assumes a subagent inherits the session's model or effort.
The pull request lists every task's attempts under `## Implementer routing`.

On Codex, every subagent a boss skill dispatches starts without the dispatching session's history
(`spawn_agent` with `fork_turns: "none"`), as Claude and Antigravity subagents already do. Reviewers,
the verify judge and implementers see only their brief, never the orchestrator's reasoning.

To pick a model per role, and per agent, add a `models` block to `.boss-skills.json`. A role it
names overrides its default, including the second-model and second-judge CLIs:

```json
{
  "models": {
    "reviewVerifier": { "claude": "sonnet" },
    "verifyJudge": { "claude": "opus", "codex": "gpt-5.5" },
    "reviewSecondModel": { "codex": "gpt-5.5", "antigravity": "gemini-4-neon-high" }
  }
}
```

Key each role by agent. A plain string such as `"sonnet"` applies to every agent, so a Codex or
Antigravity host would receive `sonnet` too. Subagent roles take the names the host's dispatch call
accepts. On Claude Code those are the Agent-tool aliases such as `sonnet`, `opus` and `haiku`.
On Antigravity they are `inherit`, `pro`, `flash` and `flash_lite`. Antigravity has no subagent
default like `CLAUDE_CODE_SUBAGENT_MODEL`, so a routine role runs on a cheaper tier only when the
block names one for it.
`reviewSecondModel` and `verifySecondJudge` go to a CLI as `--model`, so they take CLI ids such as
`opus[1m]`, `gpt-5.5` or `gemini-4-neon-high` (`agy models` lists them). A Claude second model or
second judge runs in plan mode, where Claude Code does not go below Sonnet, so `haiku` there runs
Sonnet. `epicChild` is the session model `boss-epic` starts each child on, a session model id such
as `opus[1m]` (the default). Verify reads the block from its trusted base
tree, so a pull request cannot choose the models that judge it.

When a vendor subagent pool is active (`CLAUDE_CODE_SUBAGENT_MODEL` names a non-Anthropic model),
only the roles listed in `subagentPoolRoles` run on it; the default is
`["buildImplementer"]`. Every other role keeps its built-in model, and a role set in `models` keeps
the model set there.

The [config reference](config.md) lists every role.

## The adapter model

The suite keeps its Bossanova coupling confined to **four seams**. Each seam is an
adapter selected by configuration and defaulting to the Bossanova reference
implementation, so omitting the configuration reproduces the built-in behaviour. To
port the skills to a different stack, a repo ships a small module that conforms to
the seam's capability contract and points the adapter at it; the skill bodies never
change.

| Seam            | What it abstracts                                                                      | Default implementation |
| --------------- | -------------------------------------------------------------------------------------- | ---------------------- |
| `tracker`       | Selecting, claiming, moving, and commenting on issues in the tracker.                  | `linear`               |
| `finalize`      | The tag-injection → draft-to-ready → repair policy when finalizing a PR.               | `boss-finalize`        |
| `publish`       | Publishing verification evidence; implementation plans use native tracker attachments. | `proof`                |
| `sessionRunner` | Session choreography plus implement / repair sub-skill dispatch.                       | `bossd`                |

### The `.boss-skills.json` config

A consuming repo selects its adapters in a single `.boss-skills.json` file at its
root. Bossanova's own selection reads:

```json
{
  "adapters": {
    "tracker": "linear",
    "finalize": "boss-finalize",
    "publish": "proof",
    "sessionRunner": "bossd"
  }
}
```

Changing an adapter value swaps a seam. The same file carries the review choice,
the build commands, the tracker identity, and the plan contract, and the loader
validates all of it before a skill acts on it.

## Learn more

- [Ticket Pipeline](../guides/software-factory.md) shows the skills working
  together: tickets go from plan to build, verification and merge on a schedule.
- [Skill Configuration](/skills/config) covers every section of
  `.boss-skills.json`, the smallest config that switches the tracker-driven skills
  on, and what happens when a section is absent or wrong.
- [Extension System](/skills/extensions) covers extending a core skill's behaviour
  with repo-local add-ons (plan reviewers, verify judges, and
  pre-review polish passes) without editing the skill body.
