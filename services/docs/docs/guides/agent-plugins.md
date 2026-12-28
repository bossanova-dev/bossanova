---
title: Compare the agents
description: Which coding agents work with Bossanova, what each one can do there, and how to choose a default, a model and permissions.
slug: /guides/agent-runners
---

Bossanova doesn't have an agent of its own. It runs the ones you know, side by side.

|                                                       | Claude Code | Codex                | Antigravity          | Grok                 | OpenCode   | [Others](/agents/more-agents) |
| ----------------------------------------------------- | ----------- | -------------------- | -------------------- | -------------------- | ---------- | ----------------------------- |
| Name in Bossanova                                     | `claude`    | `codex`              | `antigravity`        | `grok`               | `opencode` | You choose                    |
| Program                                               | `claude`    | `codex`              | `agy`                | `grok`               | `opencode` | Any that speaks ACP           |
| Several accounts, with automatic switching            | Yes         | Yes                  | Yes                  | Yes                  | No         | No                            |
| Sign in from the apps                                 | Yes         | Yes                  | Yes                  | Yes                  | No         | In its first chat             |
| [Bossanova's skills](/skills)                         | Yes         | Yes                  | Yes                  | Yes                  | No         | No                            |
| Subagents on [another model](/agents/pools)           | Yes         | Its Claude subagents | Its Claude subagents | Its Claude subagents | No         | No                            |
| Only in [projects you trust](/repositories/add#trust) | No          | No                   | Yes                  | Yes                  | No         | Yes                           |

OpenCode support is experimental. You turn it on yourself, [as shown below](#opencode).

## Choose an agent {#choose}

You pick the agent when you start a session or a chat. Bossanova starts on the one you used last in that project. To set the one for everything else, such as schedules:

<CommandTabs
app="**Settings**, **Computers**, your computer, **Default agent**."
chat="make codex my default agent"
cli="boss settings --default-agent codex"
mcp="update_settings"
mcpArgs={`{
  "default_agent": "codex"
}`}
/>

One session can have chats with different agents. A common use is to let one build and another review.

## Model and effort {#model}

Choose both on the new session card. On the command line:

```bash
boss new --repo storefront --agent claude --model opus --effort high --prompt "…"
```

`boss agents` lists the agents on this computer.

## Permissions {#permissions}

How much an agent may do without asking is the agent's own setting. Bossanova starts it with your settings and shows its questions wherever you are.

For work that runs while you sleep, you can let an agent do everything without asking. Open **Settings**, **Computers**, your computer, and choose **Skip permissions** for the agent. For Codex it is called **Bypass approvals and sandbox**. In `settings.json`:

```json
{
  "plugins": [
    {
      "name": "codex",
      "config": { "dangerously_skip_permissions": "true" }
    }
  ]
}
```

The agent can then run any command as you. Do this only on a computer where that is all right, and read [what agents can reach](/reference/security-and-permissions) first.

The other settings of each agent are in the [settings reference](/reference/settings#plugins).

## Good to know about each {#each}

**Claude Code** also runs with models from other companies, such as GLM, Kimi and DeepSeek. See [Pools](/agents/pools).

**Codex** gets its own sign-in when you add an account in Bossanova, so it doesn't sign you out of Codex in your terminal. Don't copy `auth.json` between the two, because then they do.

**Antigravity** is Google's agent, and its program is called `agy`. It has a free tier. `agy models` lists the models.

**Grok** and **Antigravity** run only in projects you trust, because they load tools from the project.

### OpenCode {#opencode}

Add it to `settings.json` and restart the background service with `boss daemon restart`:

```json
{
  "experimental_plugins": ["opencode"]
}
```

## If an agent is missing {#trouble}

<CommandTabs
chat="run the repair doctor"
cli="boss daemon doctor"
mcp="repair_doctor"
/>

- **The program isn't installed**, or it is somewhere the background service doesn't look. Install it, then run `boss daemon restart`.
- **It isn't signed in.** Open **Settings**, **Agent accounts**, or start the program once in a terminal.
