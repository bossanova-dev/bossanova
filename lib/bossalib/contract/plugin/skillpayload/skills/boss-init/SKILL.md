---
name: boss-init
description: Walk a repository and this machine through Bossanova setup one finding at a time. Examines the setup check registry with `boss init check`, applies deterministic fixes with `boss init apply`, records declines, drafts and proves agent tasks before offering them, and collects every repository change into the one setup pull request. Re-runnable; a set-up repository gets one "all set" line. Use when asked to set up a repository for boss, run boss-init, or check what setup is missing.
---

# boss-init

Guide a person through this repository's and this machine's setup. The `boss init` registry owns
the checks, their order, what is new, remembered decisions and how each fix applies. This skill
walks those findings with the person. It never re-sorts, re-derives or re-words them.

Exact syntax for every `boss init` verb and flag is in the `boss` skill's command reference for
skills. Read it rather than guessing a flag. Run every command from the repository checkout.

## Rules

- Change setup through the CLI. A check whose fix is a command is applied with
  `boss init apply <check-id>`. Never hand-edit `.boss-project.json`, `.boss-skills.json`, settings
  or harness files to satisfy it.
- Record a decline with `boss init decline <check-id> --reason "<the person's reason>"`. Keep no
  decline list of your own.
- Repository changes reach the base branch only through `boss init --setup-pr`. Never create a
  branch, commit or pull request of your own.
- Each offer needs the person's answer. With no person to answer, examine and report, then stop
  without changing anything.

## 1. Examine

Run `boss init check --json`. If the daemon is unreachable, the report says so with its fix. Offer
that fix first, then examine again.

The report is **all set** when no check needs action (every status is ok or declined) and no check
is marked `is_new`. Then print one line, `All set: nothing to do.`, and stop. Do not touch git.

Otherwise summarise the report briefly: counts by status, and which checks are new since the last
review. Quote each check's title as the registry words it.

## 2. Walk the findings

Take the checks that need action one at a time, in the order the report lists them. For each,
show its title, evidence and recommendation, then offer: **fix**, **decline** or **skip**. When a
check sets `is_answer_required`, its recommendation is the question to ask. Ask it and use the
answer.

- **fix**, when the fix kind is a command: run `boss init apply <check-id> --json` and act on its
  `outcome`:
  - Applied or already ok: say so and move on.
  - Written to checkout: note its `file_paths` as repository changes for the setup pull request.
  - Refused, run command: show the command. Run it only if the person agrees.
  - Refused, needs human: say exactly what the person must do, then move on.
  - Refused, blocked: report the detail and move on.
  - Refused, agent task: follow the agent-task flow below.
- **fix**, when the fix kind is an agent task: follow [references/agent-tasks.md](references/agent-tasks.md).
- **decline**: ask for a reason in the person's words, then record it. A declined check is not
  offered again on later runs.
- **skip**: change nothing. The check is offered again next run.

## 3. Close

1. If this run changed anything in the checkout, open or update the setup pull request:
   `boss init --setup-pr --json`, plus one `--include <path>` for every agent-task file accepted in
   this run. `.boss-project.json` and `.boss-skills.json` are carried automatically; never pass them
   to `--include`.
   If the outcome is needs-includes, nothing was pushed: the pull request already carries files an
   earlier run added, listed in `carried_paths`. Show each one and ask whether to keep it. Add every
   kept path to `--include` and call again. Drop a file the person does not want: delete a new file
   with `git clean -f -- <path>`, or restore a file the base branch already has with
   `git restore -- <path>` and keep passing it to `--include`, so the pull request carries no change
   to it.
   If the command exits non-zero naming files it did not commit, those files are not in the pull
   request: show the error to the person, list them as not carried, and report the pull request only
   from the outcome the command printed.
2. Record the review with `boss init check --mark-reviewed`, so the next run marks only checks added
   after it as new.
3. Report in a few lines: what was applied on this machine, what is in the setup pull request (its
   URL from the response), what was declined and what was skipped.

Re-running the skill picks up where an interrupted run stopped, because every step reads current
state from the registry and the checkout.
