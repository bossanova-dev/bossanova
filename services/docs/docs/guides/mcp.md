---
title: Connect over MCP
description: Give Claude Code, Codex, Claude Desktop, Cursor or your own agent the tools to run Bossanova. On this computer, or on all of yours through the hosted server.
slug: /guides/mcp
---

Through the [Model Context Protocol](https://modelcontextprotocol.io/), an agent can start sessions, read chats, answer, review and merge. There are two servers with nearly the same tools:

|          | Local                       | Hosted                                          |
| -------- | --------------------------- | ----------------------------------------------- |
| Reaches  | This computer               | Every computer signed in to your account        |
| Address  | The program `boss-mcp`      | `https://mcp.bossanova.dev/mcp`                 |
| Needs    | Bossanova on this computer  | A Bossanova account                             |
| Good for | Agents on your own computer | Claude.ai, bots, agents that run somewhere else |

Agents that Bossanova starts don't need either. They have the `boss` command, which does the same. [Work inside a session](/agents/inside-a-session).

## On this computer {#local}

`boss-mcp` comes with Bossanova. Your agent starts it when it needs it.

<Tabs groupId="mcp-client">
<TabItem value="claude" label="Claude Code">

```bash
claude mcp add --scope user bossanova -- "$(command -v boss-mcp)"
```

Then type `/mcp` in Claude Code to see it.

</TabItem>
<TabItem value="codex" label="Codex">

```bash
codex mcp add bossanova -- "$(command -v boss-mcp)"
```

</TabItem>
<TabItem value="desktop" label="Claude Desktop">

Open **Settings**, **Developer**, **Edit Config**, add this and restart Claude Desktop:

```json
{
  "mcpServers": {
    "bossanova": { "command": "/opt/homebrew/bin/boss-mcp" }
  }
}
```

It needs the whole path. `command -v boss-mcp` prints yours.

</TabItem>
<TabItem value="cursor" label="Cursor and others">

Most programs read the same JSON. For Cursor it goes into `~/.cursor/mcp.json`:

```json
{
  "mcpServers": {
    "bossanova": { "command": "/opt/homebrew/bin/boss-mcp" }
  }
}
```

</TabItem>
</Tabs>

Try it: "List my Bossanova sessions."

### Fewer tools {#fewer}

The local server has 103 tools, and they take up room in an agent's context. Pass one of these to `boss-mcp` to offer less:

| Argument                                             | What the agent gets  |
| ---------------------------------------------------- | -------------------- |
| `--read-only`                                        | Only tools that read |
| `--only list_sessions,get_session,send_chat_message` | Only these           |

```bash
claude mcp add --scope user bossanova -- "$(command -v boss-mcp)" --read-only
```

## From anywhere {#hosted}

The hosted server reaches your computers over the internet. [Sign in](/guides/login) on them first.

<Tabs groupId="mcp-client">
<TabItem value="claude" label="Claude Code">

```bash
claude mcp add --transport http bossanova https://mcp.bossanova.dev/mcp
```

Then type `/mcp` in Claude Code and log in.

</TabItem>
<TabItem value="claude-ai" label="Claude.ai">

Open **Settings**, **Connectors**, add a custom connector and enter `https://mcp.bossanova.dev/mcp`.

</TabItem>
<TabItem value="codex" label="Codex">

```bash
codex mcp add bossanova --url https://mcp.bossanova.dev/mcp
codex mcp login bossanova
```

</TabItem>
<TabItem value="cursor" label="Cursor and others">

```json
{
  "mcpServers": {
    "bossanova": { "url": "https://mcp.bossanova.dev/mcp" }
  }
}
```

</TabItem>
</Tabs>

A browser opens to sign in. If you are in several organizations, choose the one to work in. To change it later, connect again.

### Approve it once {#approve}

Your chats and notes are encrypted, and your computers only take orders from devices you approved. The hosted server is such a device. The first time, one of your apps asks about **Bossanova hosted MCP gateway**. Approve it, and it can read what you ask it to read and act for you. Without that, it only sees names and statuses.

You can remove it at any time under [your devices](/computers/devices#remove). [What it can read](/reference/privacy).

### Use a token {#token}

A bot can't open a browser. Create a token under **Settings**, **Security & access**, with only the permissions the bot needs, and send it with every request:

```json
{
  "mcpServers": {
    "bossanova": {
      "type": "http",
      "url": "https://mcp.bossanova.dev/mcp",
      "headers": { "Authorization": "Bearer boss_pat_…" }
    }
  }
}
```

The agent only sees the tools that the token allows. If you change the permissions, it can take 30 seconds until the list is right.

### What is different {#hosted-differences}

Triggers, webhooks and `remove_daemon` are only on the hosted server, because they live in the cloud. Some tools are only on the local one: adding repositories, accounts and their keys, settings of the computer, broadcasts and costs. Each tool in [the reference](/reference/mcp) says where it is.

## Over HTTP on this computer {#http}

If your program can't start `boss-mcp` itself, run it as a service:

```bash
boss mcp install
boss mcp token
```

It answers at `http://127.0.0.1:8765/mcp`, only on this computer, and only with the token:

```json
{
  "mcpServers": {
    "bossanova": {
      "type": "http",
      "url": "http://127.0.0.1:8765/mcp",
      "headers": { "Authorization": "Bearer <token>" }
    }
  }
}
```

| Command                   | What it does                                              |
| ------------------------- | --------------------------------------------------------- |
| `boss mcp status`         | Shows whether it runs                                     |
| `boss mcp start`          | Starts it, or starts it again                             |
| `boss mcp stop`           | Stops it, and cleans up servers whose agent is gone       |
| `boss mcp token --rotate` | Makes a new token. Programs with the old one stop working |
| `boss mcp uninstall`      | Removes it                                                |

`--port` with `boss mcp install` uses another port.

## Tools that change things {#safety}

Tools that merge, delete or can't be undone refuse to run without `"confirm": true`. This stops an agent from doing it by accident. It doesn't stop an agent that means to. If you want to be sure, use `--read-only`, or a token without those permissions.

`archive_session`, `remove_session` and `remove_repo` also stop when work would be lost, such as uncommitted changes or new files that git doesn't ignore. They name what they found. `"discard_files": true` deletes it, and an agent should ask you first. Files that git ignores are [deleted without asking](/concepts/worktrees#ignored).

`merge_session` wants to know which commit was looked at. See [Merge what they made](/agents/run-other-agents#merge).

## Give your agents other servers {#other-servers}

To let the agents in your sessions use another MCP server, such as Linear's, add it the way your agent expects. For Claude Code, that is `.mcp.json` in the repository:

```json
{
  "mcpServers": {
    "linear": { "type": "http", "url": "https://mcp.linear.app/mcp" }
  }
}
```

`${NAME}` in that file is filled in from the session's environment, and Bossanova loads [the `.env` in the session's folder](/guides/setup-scripts#agent-variables) into it. So a key can stay in `.env`.

Agents only load a repository's own servers if [you trust the repository](/reference/repository-settings).

## If it doesn't work {#problems}

- **No tools appear.** Run `boss daemon status`. The local server needs the service. Then restart your agent.
- **`401` from the local server.** The token is missing or old. `boss mcp token` prints the right one.
- **`401` from the hosted server.** Log in again, or check that the token wasn't revoked.
- **"Verify this device in Security settings".** [Approve the hosted server](#approve).
- **`unavailable`.** The computer you want is asleep or offline.
