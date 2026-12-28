---
title: What a session costs
description: See how long sessions ran and how many tokens they used, by agent, model, project or schedule.
---

Bossanova records each run on your computer: how long it took, how many tokens it used, and how many steps and subagents.

<CommandTabs
chat="which of my schedules used the most tokens this week?"
cli={`boss cost
boss cost <session-id>
boss cost --since 2026-12-01 --by cron
boss cost --repo storefront --by model`}
mcp="get_run_cost"
mcpArgs={`{
  "since": "2026-12-01",
  "group_by": ["cron"]
}`}
/>

You can split by `agent`, `model`, `stage` and `cron`, and use several at once. What an agent did itself and what its subagents did are always shown apart.

The numbers come from the agents' own logs. They are tokens, not money, because most plans have a fixed price. To see how much of a plan is left, look at [your accounts](/guides/account-rotation#usage).

Each computer only knows its own numbers, so run this on the computer that did the work. The [hosted MCP server](/guides/mcp#hosted) doesn't have `get_run_cost`.

## Use less {#less}

- **Give a gate to schedules** that often have nothing to do. A [gate](/guides/cron-jobs#gate-command) looks first, without an agent.
- **Send subagents to a cheaper model** with [a pool](/agents/pools#subagents).
- **Choose a smaller model** for schedules that do simple work. Each one has its own.
- **Start a new chat** for a new subject. A long chat costs more with every message.
