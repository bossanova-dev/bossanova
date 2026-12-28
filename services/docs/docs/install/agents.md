---
title: Set up your agents
description: Install and sign in to Claude Code, Codex, Antigravity, Grok and OpenCode for use with Bossanova.
---

Bossanova runs the coding agents you already use, with your own accounts. You pay the agent's provider as usual, and Bossanova adds no charge of its own.

## In the Mac app {#mac}

Open **Settings**, then **Agent accounts**, and click **Add account**. Pick the agent and click **Sign in**. The agent has to be installed on that computer. During the first setup the app installs it for you. Later, use the commands below. Signing in works for your other computers too, once they are signed in to Bossanova.

## In a terminal {#terminal}

Install the agent, then start it once and sign in.

| Agent                   | Install                                                                                          | Start      |
| ----------------------- | ------------------------------------------------------------------------------------------------ | ---------- |
| Claude Code             | [claude.ai/download](https://claude.ai/download)                                                 | `claude`   |
| Codex                   | [Codex CLI guide](https://help.openai.com/en/articles/11096431-openai-codex-cli-getting-started) | `codex`    |
| Antigravity             | `curl -fsSL https://antigravity.google/cli/install.sh \| bash`                                   | `agy`      |
| Grok                    | `curl -fsSL https://x.ai/cli/install.sh \| bash`                                                 | `grok`     |
| OpenCode (experimental) | [opencode.ai](https://opencode.ai)                                                               | `opencode` |

Bossanova finds them when they are on your `PATH`. Check what it found:

<CommandTabs chat="which agents can you use here?" cli="boss agents" mcp="list_agents" />

If one is missing, run `boss daemon doctor`. The usual cause is an agent installed somewhere the background service doesn't look. `boss daemon restart` makes it look again.

## Several accounts {#accounts}

You can add more than one account for the same agent, and Bossanova moves to the next when one runs out of usage. See [Accounts](/guides/account-rotation).

## Other agents {#more}

Goose, Gemini CLI, Qwen Code and others work through the [Agent Client Protocol](/agents/more-agents). [Compare the agents](/guides/agent-runners) to see what each one does in Bossanova.
