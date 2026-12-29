---
title: How it works
description: The parts of Bossanova, what runs on your computer, what goes through the cloud, and what happens in a session.
---

Bossanova has two halves. A background service on your computer does the work. The apps are windows onto it.

```mermaid
flowchart LR
  subgraph apps [What you use]
    Mac[Mac app]
    Terminal[Terminal app and commands]
    Phone[iPhone and Watch]
    Web[Web app]
    Agents[Other agents, through MCP]
  end
  subgraph computer [Your computer]
    Service[Background service]
    A[Session: Claude Code]
    B[Session: Codex]
  end
  Mac --> Service
  Terminal --> Service
  Agents --> Service
  Phone --> Cloud[Bossanova Cloud]
  Web --> Cloud
  Cloud --> Service
  Service --> A
  Service --> B
```

## The background service {#daemon}

The service is a program called `bossd`. It starts agents, keeps them running, watches your pull requests and runs schedules. The Mac app and the terminal app both start it for you, and it carries on when you close them.

Agents run on your computer, with your files and your agent accounts. **So the computer has to be on, awake and online while they work.** Close the lid of a laptop and its agents stop until you open it again. If you want them to run through the night, use a computer that stays on, or [set up a server](/computers/server).

## Sessions {#sessions}

A session is one task. It has:

- **its own copy of the project**, made with a git feature called a [worktree](/concepts/worktrees). Ten agents can edit the same project without touching each other's files.
- **its own branch**, and usually a pull request.
- **one or more chats.** Each chat is one agent. You can have Claude Code build something and Codex review it in the same session.

## What happens when you start one {#lifecycle}

1. Bossanova makes the copy and a new branch.
2. It runs your project's [setup script](/guides/setup-scripts), if you have one.
3. It starts the agent with your task.
4. It watches the pull request. If checks fail or a conflict appears, it can [ask the agent to fix it](/sessions/repair).
5. When something needs a person, the session moves to **Needs you**.
6. After you merge, the session goes to the archive and the copy is removed. The branch stays.

## Bossanova Cloud {#cloud}

You don't need an account to use Bossanova on one computer. When you sign in, your computers connect out to Bossanova Cloud, and it passes messages between them and your phone or browser. Nothing on your network has to be opened up.

Chats, terminals, notes and tasks are encrypted on your devices. Bossanova's servers pass them along and don't have the key. A new device gets it from one of your computers once you sign in. [You can require your approval instead](/computers/devices#ask-first). [Privacy](/reference/privacy) lists exactly what the servers do see, such as repository and branch names.

## Agents and plugins {#plugins}

Each kind of agent has a small plugin that knows how to start it, read its state and pass on your messages. Bossanova comes with plugins for Claude Code, Codex, Antigravity, Grok and OpenCode, and one that runs [any agent that speaks the Agent Client Protocol](/agents/more-agents). Other plugins fetch issues from Linear and Sentry, repair pull requests and handle Dependabot. [Plugins](/plugins) lists them.
