---
title: Automatic repair
description: How Bossanova fixes failing checks, conflicts and review comments on its own, when it stops, and how to turn it off.
---

A pull request often needs a little more work after it is opened. A check fails, the main branch moves on, or a reviewer asks for a change. Bossanova sees it and starts an agent in the same session to fix it.

Repair is on for every repository until you turn it off.

## What it fixes {#what}

- **Failing checks.** The agent reads the log, fixes the cause and pushes.
- **Conflicts** with the branch the pull request goes into.
- **Requested changes.** The agent makes them, answers each comment and resolves the thread.

It works on draft pull requests too. It leaves a session alone while its own agent is busy.

## When it stops {#stops}

After five tries on the same commit, repair stops and the session moves to **Needs you** with the reason. A new commit starts the count again. On one computer, at most three repairs run at a time, and the others wait their turn.

## Turn it off {#off}

For one session:

<CommandTabs
app="Choose **Pause automatic repair** in the session's **⋯** menu. In the web app, **B** does it too."
chat="pause automatic repair on this session"
cli={`boss session pause <session-id>
boss session resume <session-id>`}
mcp="pause_session"
/>

A repair that has started finishes first.

For a repository:

<CommandTabs
app="**Settings**, **Repositories**, your project, **Repair automatically**."
chat="turn off automatic repair for storefront"
cli="boss repo update <repo-id> --no-auto-repair"
mcp="update_repo"
/>

## Ask for a repair yourself {#ask}

Choose **Send back** on the session, with a note if you have one. This also works while automatic repair is off.

## If it doesn't work {#trouble}

<CommandTabs
chat="why isn't repair running?"
cli="boss repair doctor"
mcp="repair_doctor"
/>

The doctor checks the repair plugin, your agents and their sign-ins.

- **A check fails now and then.** Each failure starts a repair that has nothing to fix. Make the check reliable, or stop requiring it on GitHub.
- **You disagree with a reviewer.** Pause repair on the session, and answer the reviewer yourself.

You can change how often repair looks, how long it waits between tries and which skill it uses in [`settings.json`](/reference/settings#repair).
