---
title: Agent Plugins
description: Choose and configure the Claude Code, OpenAI Codex, Antigravity, Grok, or OpenCode agent plugin, or add any agent that speaks the Agent Client Protocol.
slug: /guides/agent-runners
---

import CommandTabs from '@site/src/components/CommandTabs';

# Agent Plugins

Bossanova starts coding-agent sessions through agent plugins. Each plugin owns
one CLI subprocess inside the session worktree, while `bossd` owns worktree
creation, repo setup, PR polling, and plugin dispatch.

## Bundled plugins

| Agent       | Plugin                     | CLI        | Status                |
| ----------- | -------------------------- | ---------- | --------------------- |
| Claude      | `bossd-plugin-claude`      | `claude`   | Available             |
| Codex       | `bossd-plugin-codex`       | `codex`    | Available             |
| Antigravity | `bossd-plugin-antigravity` | `agy`      | Available             |
| Grok        | `bossd-plugin-grok`        | `grok`     | Available             |
| OpenCode    | `bossd-plugin-opencode`    | `opencode` | Experimental (opt-in) |

Bossanova also runs any agent that speaks the
[Agent Client Protocol](https://agentclientprotocol.com): see [Other agents](#other-agents).

`bossd-plugin-opencode` is installed with bossanova but is not loaded by
default; it is still alpha. Opt in by adding it to `experimental_plugins` in
`settings.json` and restarting the daemon:

```json
{
  "experimental_plugins": ["opencode"]
}
```

Its `plugins[].enabled` field is ignored while it is experimental; see
[`experimental_plugins`](../reference/settings.md#experimental_plugins).

## Install the matching CLI

Install and authenticate the CLI for the agent you intend to use:

- Claude Code: install from [claude.ai/download](https://claude.ai/download),
  then confirm `claude` works in a terminal.
- OpenAI Codex CLI: install from the
  [OpenAI Codex CLI guide](https://help.openai.com/en/articles/11096431-openai-codex-cli-getting-started),
  then confirm `codex` works in a terminal.
- Antigravity CLI: install with
  `curl -fsSL https://antigravity.google/cli/install.sh | bash` (see the
  [Antigravity CLI quickstart](https://antigravity.google/docs/getting-started?tab=cli)),
  then confirm `agy` works in a terminal. The plugin is named `antigravity`;
  its CLI is `agy`.
- Grok Build CLI: install with `curl -fsSL https://x.ai/cli/install.sh | bash`
  (see [x.ai/cli](https://x.ai/cli)), then confirm `grok` works in a terminal.
- OpenCode: install from [opencode.ai](https://opencode.ai), then confirm
  `opencode` works in a terminal.

Bossanova does not log in to provider accounts for you. The plugin shells out to
the local CLI, so any provider authentication, approvals mode, model choice, or
account policy comes from that CLI's own configuration.

## Pick the default agent

Unattended sessions:

```json
{
  "default_agent": "codex"
}
```

Use `claude` to make Claude Code the default, `codex` to make OpenAI Codex
CLI the default, `antigravity` to make the Antigravity CLI the default, or `grok` to make the
Grok Build CLI the default. The daemon refuses to start sessions when no agent plugin is
loaded.

## Verify plugins are loaded

Run:

<CommandTabs
chat='"run repair doctor"'
cli="boss repair doctor"
mcp="repair_doctor"
/>

If session start fails with `no AgentRunner plugin loaded`, confirm the plugin
binary sits next to `bossd` or in the Homebrew plugin directory:

```bash
which bossd
which bossd-plugin-claude
which bossd-plugin-codex
which bossd-plugin-antigravity
which bossd-plugin-grok
which bossd-plugin-opencode
```

Then restart `bossd` and run the doctor again.

## Antigravity

The Antigravity plugin (`bossd-plugin-antigravity`) drives Google's
[Antigravity CLI](https://antigravity.google/docs/getting-started?tab=cli),
`agy`. Select it with the agent name `antigravity`.

Its settings, under `plugins[]` with `"name": "antigravity"`:

| Key                            | Effect                                                                                                        |
| ------------------------------ | ------------------------------------------------------------------------------------------------------------- |
| `dangerously_skip_permissions` | Passes `--dangerously-skip-permissions` to `agy`.                                                             |
| `mode`                         | Passes `--mode` (`accept-edits`, `auto` or `plan`).                                                           |
| `model`                        | Fallback `--model` for runs without their own, such as `gemini-4-neon-medium`. Run `agy models` for the list. |

`agy` keeps its default sign-in token in the operating system keyring. Sign in once by
running `agy` in a terminal on the machine that runs `bossd`, or register managed
Antigravity accounts for automatic rotation and cross-daemon syncing with
`boss account add antigravity`. A Gemini API key (`GEMINI_API_KEY`) or
Application Default Credentials (`AGY_ADC_AUTH`) also reach the CLI. Boss skills
for Antigravity install to `~/.gemini/config/skills`.

## Grok

The Grok plugin (`bossd-plugin-grok`) drives xAI's
[Grok Build CLI](https://x.ai/cli). Select it with the agent name `grok`. Chats
run Grok's own terminal interface in its minimal mode; unattended runs use its
headless mode.

Its settings, under `plugins[]` with `"name": "grok"`:

| Key                            | Effect                                                                   |
| ------------------------------ | ------------------------------------------------------------------------ |
| `dangerously_skip_permissions` | Passes `--always-approve` to `grok`.                                     |
| `permission_mode`              | Passes `--permission-mode` (`default`, `acceptEdits`, `auto` or `plan`). |
| `model`                        | Fallback `--model` for runs without their own.                           |
| `effort`                       | Fallback `--effort` for runs without their own.                          |

Sign in by starting a Grok chat and approving the link it shows, or register
managed Grok accounts for automatic rotation and cross-daemon syncing with
`boss account add grok`. An xAI API key (`XAI_API_KEY`) also reaches the CLI,
and a signed-in account wins over it.

Grok runs only in a repository you have trusted in Bossanova, because it loads
the repository's own hooks and MCP servers. Bossanova turns off two Grok
features in its chats: Claude Code hooks, which would report a Claude chat's
turns as finished, and suggested prompts, which read as text you typed. Boss
skills for Grok install to `~/.grok/skills`.

## Other agents

Bossanova runs any agent that speaks the
[Agent Client Protocol](https://agentclientprotocol.com) (ACP), such as Goose,
Gemini CLI, Qwen Code or Mistral Vibe.

Add one from any Bossanova app:

- On the web, the Mac and the iPhone, open the machine in Settings and choose
  "Add agent…" in its Agents section.
- In the terminal app, open Settings, then "Add agent".

Pick an agent from the protocol's public registry, and the machine downloads it.
It is ready as soon as the download ends, with nothing to restart. From then on
it is an agent like any other: pick it for a session, make it the default, or
give it to a schedule. Its chats show its questions, permission prompts and
plans in the chat view, to answer there.

To use an agent already on the machine, or one the registry lists without a
checksum, choose "Add one by its command…" and give the command that starts it.

If the agent needs an API key, name the variable it reads and paste the key. The
key is encrypted on your device for that machine and kept only there, in a file
that only you have access to. Add one later, or replace it, from the same
section. Removing an agent ends its open chats and deletes its keys; the chats'
history stays.

An agent that needs an account asks for it in its first chat. The question shows
the agent's own choices, then its link and code. Open the link on any device,
and paste the code or key it gives you into the answer. If the browser ends on
an address that does not open, paste that address instead. The answer is not
kept in the chat. "Use the terminal" shows the agent's own sign-in screen in the
session's terminal.

The `boss` command does the same:

```bash
boss plugin acp available
boss plugin acp add goose
```

And by its command:

```bash
boss plugin acp add --name my-agent -- my-agent acp
```

Bossanova downloads an agent's program only when the registry gives a checksum,
and refuses a download that does not match it. Agents published as npm or Python
packages run through `npx` or `uvx` at the registry's pinned version. Adding an
agent again updates it. The registry also lists agents Bossanova has its own
plugin for; use those, which do more than the protocol allows.

To give an agent an API key, set the variable in your shell and name it;
Bossanova keeps the value in a file that only you have access to, not in
`settings.json`:

```bash
boss plugin acp add gemini --env GEMINI_API_KEY
```

Its settings, under `plugins[]` with the agent's name:

| Key                            | Effect                                                     |
| ------------------------------ | ---------------------------------------------------------- |
| `dangerously_skip_permissions` | Answers yes to every permission request.                   |
| `mode`                         | The mode a chat starts in, by the agent's own name for it. |
| `model`                        | Fallback model for runs without their own.                 |
| `effort`                       | Fallback reasoning effort for runs without their own.      |

The features depend on the agent. Bossanova picks a stopped chat up again only
if the agent loads old sessions, and lists models and efforts
only if the agent offers them. Account rotation and Boss skills are for the
bundled agents only. Like Grok, these agents run only in a repository you have
trusted, because some load the repository's own settings.

## OpenCode

The OpenCode plugin (`bossd-plugin-opencode`) drives the
[OpenCode](https://opencode.ai) CLI. This slice targets **opencode v1.18.3**.

### Routing

`bossd` routes a session to the OpenCode plugin purely by the session's agent
name matching the plugin's `GetInfo` name, `opencode`. There is no per-agent
switch or hardcoded allow-list; the dispatcher resolves the free-form agent
name against the registry of loaded plugins keyed by their reported names. Set
`opencode` as the default:

```json
{
  "default_agent": "opencode"
}
```

or choose OpenCode per session; the dispatcher resolves it with no extra
configuration.

### Invocation

For unattended runs the plugin drives the CLI headlessly with
`opencode run --format json …`. The `--format json` flag makes OpenCode emit a
JSON event stream that the plugin parses.

Interactive chats launch the OpenCode TUI directly. A new chat lets OpenCode
create its own `ses_*` identifier; a resumed chat uses `opencode --session
<ses_id>`. Boss session context and any initial user input are delivered as the
first user turn through `--prompt`, which OpenCode submits on launch.

MCP servers are the repository's to declare, through whatever mechanism the
harness natively supports; bossd configures none of them for any agent, so
OpenCode is no different from claude or codex here. Its TUI status polling does
remain limited: question and working-state detection do not yet parse OpenCode's
pane grammar.

### Permission posture

The plugin uses **`--auto`** as its default permission posture. `--auto` grants
the autonomous approvals the orchestrator needs while retaining OpenCode's own
guardrails, so it is the documented default.

OpenCode also exposes `--dangerously-skip-permissions` as an undocumented
fuller-bypass alternative that removes those guardrails. It is intentionally
not the default and is mentioned here only so operators who explicitly want
it know it exists.

### Debugging session state

OpenCode persists session state in a SQLite store outside the worktree.
Operators can locate that database for debugging with:

```bash
opencode db path
```

### Upstream rename

The OpenCode project moved from `sst/opencode` to `anomalyco/opencode`. Its
documentation lives at [opencode.ai](https://opencode.ai).
