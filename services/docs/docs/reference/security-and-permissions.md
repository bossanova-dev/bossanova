---
title: Security
description: What an agent can do on your computer, how to limit it, what trusting a project means, and how access from other devices is protected.
slug: /reference/security-and-permissions
---

**An agent can do what you can do.** It runs as your user, on your computer, with your files and your logins. That is what lets it run your tests and open pull requests. There is no wall around it.

So the important questions are when it asks you, which projects you trust, and who can reach the computer.

## When an agent asks {#permissions}

In a chat, the agent asks before it runs something that could matter. Bossanova doesn't change that. You decide in its own settings what it may do without asking. For Claude Code, see [their guide](https://code.claude.com/docs/en/permissions).

### Never ask {#skip-permissions}

You can turn the questions off for an agent. Then it does everything right away, also what can't be undone.

<CommandTabs
app="**Settings**, **Computers**, your computer, the agent, **Skip permissions**. For Codex it is called **Bypass approvals and sandbox**."
chat="turn off permission questions for Claude"
cli={`boss settings --skip-permissions
boss settings --no-skip-permissions`}
mcp="update_settings"
/>

The command is only for Claude Code. For the others, use the app or [the settings file](/reference/settings#plugins).

It is off at first. Only do it on a computer where the worst case doesn't hurt, or for work that you check anyway.

### When nobody is there {#unattended}

A scheduled job can't ask. So Bossanova allows it what most work needs and nothing else:

| Agent                                   | What it may do without asking                                                                                                                                                                       |
| --------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Claude Code                             | Change files in its own worktree, and run `git`, `gh`, `boss`, `node`, `make` and your package manager. In a trusted project, also the commands from [`.boss-skills.json`](/skills/config#commands) |
| Codex                                   | Change files in its own worktree, and use the network                                                                                                                                               |
| Antigravity                             | What its `auto` mode allows                                                                                                                                                                         |
| Grok                                    | What its own checker allows, and the commands listed for Claude. Only in a trusted project                                                                                                          |
| OpenCode                                | What its `--auto` mode allows. Versions before 1.18 have no such mode and may do everything                                                                                                         |
| [Agents you added](/agents/more-agents) | The same as Claude, if they ask at all                                                                                                                                                              |

What you forbid in the settings of an agent stays forbidden.

## Trust a project {#trust}

A repository can bring settings, tools and hooks for agents. They can run programs as soon as an agent starts. If a stranger can change the repository, a stranger can run something on your computer.

A new project isn't trusted. Then:

- Claude Code doesn't load the project's MCP servers, settings and hooks.
- Codex doesn't read the project's `.codex/config.toml`.
- Antigravity, Grok and [agents you added](/agents/more-agents) don't start.
- OpenCode leaves out the project's settings and plugins. Versions before 1.18.4 can't do that, so they don't start.
- Scheduled jobs of the [software factory](/guides/software-factory) aren't set up by themselves.

Trust it when it is yours, or when you would run its code anyway.

```bash
boss repo update <repo-id> --trusted
boss repo update <repo-id> --trusted=false
```

Trust can only be given on the computer itself, never from the web, a phone or an agent. The setup command isn't covered by it, because you chose that yourself.

## Setup commands and scripts {#scripts}

[A setup command](/guides/setup-scripts), a [gate](/guides/cron-jobs#gate-command) and a [serve command](/sessions/services) run as you, with everything you can do. Before you paste one from somebody else, read it.

## What an agent can reach on GitHub {#github}

It uses your `gh` login. If that can write to twenty repositories, so can the agent, in every session. To limit it, sign in `gh` with a token that can only reach what it should.

## Text from outside {#injection}

Tickets, comments and web pages can hold instructions for your agent. An agent may follow them. What helps:

- Keep the questions on where an agent reads what strangers write.
- Let a person merge. That is [how it is at first](/guides/software-factory#merge).
- For [triggers](/guides/inbound-triggers#untrusted), filter by who caused the event.

## From other devices {#devices}

Chats and terminals are encrypted between your devices. Our server passes them on and doesn't have the key.

A new device gets in as soon as you sign in on it, and you get an email about it. So whoever can sign in as you can read your sessions and type in them. To prevent that, [turn it off](/computers/devices#ask-first). Then a new device can do nothing before you approve it, even if somebody has your password.

On the computer itself you decide [what the cloud may do](/reference/settings#cloud-control): everything, only look, or almost nothing. That can't be changed from afar.

### API tokens {#tokens}

A token can do what you chose when you made it. Give it only what it needs, and an end date. If one gets out, delete it under **Settings**, **Security & access**. A token alone can't read your chats, and it can't add a device by itself. That takes an approved device too.

## Logins and keys {#secrets}

They are in the Keychain on a Mac, in the keyring on Linux, or in an encrypted file if there is none. Agents get the key of the account they run with. Bossanova doesn't write keys to its logs.

## Turn things off {#off}

| To stop                       | Do this                                                                                                                |
| ----------------------------- | ---------------------------------------------------------------------------------------------------------------------- |
| Any contact with our server   | `boss logout`. To make sure for good, set [`BOSSD_ORCHESTRATOR_URL`](/reference/environment#service) to an empty value |
| Repairs                       | Turn off **Repair automatically** in [the project's settings](/reference/repository-settings)                          |
| Scheduled jobs                | `boss cron disable <cron-id>`                                                                                          |
| An agent right now            | **Stop** in the chat                                                                                                   |
| Everything                    | `boss daemon stop`. Open chats go on in tmux until you end them                                                        |
| A computer you no longer have | [Remove it](/computers/devices#remove)                                                                                 |

## If you need a real wall {#isolation}

Run Bossanova as a separate user, on a separate computer or in a virtual machine, with a GitHub login that can only reach the repositories it needs. [Run it on a server](/computers/server) is a good start. A worktree is only a separate folder. It keeps sessions apart but doesn't lock an agent in.

## Report a problem {#report}

Found a hole? Write to us as described in [SECURITY.md](https://github.com/bossanova-dev/bossanova/blob/main/SECURITY.md). Please don't open a public issue.
