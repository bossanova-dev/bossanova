---
title: Plugins
description: The programs that connect Bossanova to agents, ticket systems and GitHub, and how to turn them on and off.
slug: /plugins
---

Bossanova runs each agent and each ticket system through a small program of its own, a plugin. If one crashes, the rest keeps going. They all come with Bossanova, so there is nothing to install.

| Plugin        | What it does                                                   |
| ------------- | -------------------------------------------------------------- |
| `claude`      | Runs Claude Code                                               |
| `codex`       | Runs Codex                                                     |
| `antigravity` | Runs Antigravity                                               |
| `grok`        | Runs Grok                                                      |
| `opencode`    | Runs OpenCode. Experimental, and turned off at first           |
| `acp`         | Runs [agents you add yourself](/agents/more-agents)            |
| `linear`      | Lists your tickets when you [start a session](/sessions/start) |
| `sentry`      | Lists open errors from Sentry                                  |
| `repair`      | [Fixes](/sessions/repair) failed checks and conflicts          |
| `dependabot`  | Looks after pull requests from Dependabot                      |

## Turn one on or off {#toggle}

The plugins that come with Bossanova are on, except for OpenCode. `boss agents` lists your agents.

To turn on OpenCode, add this to [the settings file](/reference/settings#plugins) and run `boss daemon restart`:

```json
{
  "experimental_plugins": ["opencode"]
}
```

## If one is missing {#missing}

The service looks for them next to its own program. If sessions fail with `no AgentRunner plugin loaded`, the files are not where they should be. Install Bossanova again, and then:

```bash
boss daemon restart
boss agents
```

## Build your own {#build}

To connect another agent, you don't need a plugin. Most speak the [Agent Client Protocol](/agents/more-agents), and you only tell Bossanova how to start them.
