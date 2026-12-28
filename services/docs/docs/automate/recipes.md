---
title: Recipes
description: Schedules, triggers and prompts you can copy. Update packages, fix failing builds, sort issues, write release notes and learn from past runs.
---

Copy one, change the names and try it with **Run now** before you leave it alone. `boss repo ls` shows the ID of your project.

## Update packages every Monday {#dependencies}

```bash
boss cron add --name "weekly-updates" --repo <repo-id> \
  --schedule "0 6 * * 1" \
  --prompt "Update our packages to their newest minor versions. Run the tests. If one breaks something, leave it at its old version and say so in the pull request."
```

## Fix the main branch when it breaks {#main-red}

A gate looks first, so this costs nothing while the build is green:

```bash
boss cron add --name "main-is-red" --repo <repo-id> \
  --schedule "*/15 * * * *" \
  --gate "test \"\$(gh run list --branch main --limit 1 --json conclusion -q '.[0].conclusion')\" = failure" \
  --prompt "The last run on main failed. Read its log, find the cause and fix it."
```

## Sort new issues {#triage}

This one changes no code, so it doesn't need its own copy of the project:

```bash
boss cron add --name "sort-issues" --repo <repo-id> \
  --schedule "0 8 * * 1-5" --zero-output \
  --gate "test -n \"\$(gh issue list --search 'no:label' --json number -q '.[].number')\"" \
  --prompt "Read every open issue without a label. Add the label that fits. If something is missing to act on it, ask for it in a comment."
```

## A morning report in one chat {#morning}

Open a chat that you keep for this, copy its ID with `boss chats <session-id>`, and wake it every morning. It remembers yesterday.

```bash
boss cron add --name "morning" --repo <repo-id> \
  --schedule "0 8 * * 1-5" --chat <chat-id> \
  --prompt "What was merged since yesterday, what is stuck, and what needs a decision from me today? Five lines at most."
```

## Review every new pull request {#review}

With [a trigger](/guides/inbound-triggers#github):

```bash
boss trigger add --name "review-prs" --type github \
  --repo-url https://github.com/acme/storefront --first-available \
  --event pull_request.ready_for_review \
  --prompt "Review pull request {{event.pr_number}}. Comment on real problems only, with the line and a way to fix it."
```

## Learn from past runs {#retro}

Have your schedules [write notes](/guides/notes), then read them once a week:

```bash
boss cron add --name "weekly-look-back" --repo <repo-id> \
  --schedule "0 7 * * 5" --zero-output \
  --prompt "Read this week's notes with boss notes ls. Find the one problem that cost the most time. Make a task for me with what you suggest."
```

## Continue when something is merged {#after-merge}

Say this in any chat. The agent sets up [a callback](/guides/github-callbacks) and sleeps until then.

> When PR 128 is merged, pull main, delete the old checkout code and open a pull request for it.

## Three agents, one question {#opinions}

```bash
for agent in claude codex antigravity; do
  boss new --repo storefront --agent "$agent" --defer-pr --detach \
    --prompt "Why is the product search slow? Find the cause. Don't change anything."
done
```

## Split a big job {#split}

Say this in a session, and it runs the others for you. See [Agents that run agents](/agents/run-other-agents).

> Split the move to the new payment API into parts that can be done at the same time. Start a session for each, check on them, and tell me when all of them are merged.
