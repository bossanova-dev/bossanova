---
title: Broadcasts
description: Send one message to a group of chats at once, or to a chat when a session finishes.
slug: /guides/broadcasts
---

A broadcast sends one message to many chats and wakes their agents. Use it when something changes that all of them should know.

<CommandTabs
chat="tell every chat in storefront that the database was moved, and to pull main before they go on"
cli={`boss broadcast send --to repo:<repo-id> \\
  --message "The database moved. Pull main before you go on."`}
mcp="send_broadcast"
mcpArgs={`{
  "to": "repo:<repo-id>",
  "message": "The database moved. Pull main before you go on."
}`}
/>

The chat that sends it doesn't get it, unless you add `--include-origin`.

## Choose who gets it {#to}

| `--to`         | Reaches                         |
| -------------- | ------------------------------- |
| `repo:<id>`    | Every chat in a project         |
| `session:<id>` | Every chat in a session         |
| `chat:<id>`    | One chat                        |
| `agent:claude` | Every Claude chat               |
| `account:<id>` | Every chat that uses an account |

- A comma narrows it down: `repo:<id>,agent:claude` is the Claude chats in one project.
- The same word twice means either: `agent:claude,agent:codex`.
- A plus adds a second group: `repo:<id>+session:<id>`.

Every chat you reach wakes an agent, and that uses tokens. Choose as few as you need. If nobody matches, nothing is sent, and that isn't an error.

## Chats on your other computers {#computers}

Add `--cross-daemon`. It reaches computers that are on right now, up to 32 of them. It isn't kept for the others.

## Hear when a session finishes {#subscribe}

A session that started others often wants to know when they are done:

<CommandTabs
chat="tell me here when that session is done"
cli={`boss broadcast subscribe --session <session-id> --on settled \\
  --to chat:<chat-id> --message "The search session is done. Look at its pull request."`}
mcp="register_broadcast_subscription"
/>

`--on` is `completed`, `errored`, or `settled` for either. It works once, and ends after 24 hours unless you give `--expires-in`.

## Manage them {#manage}

```bash
boss broadcast list
boss broadcast subscriptions
boss broadcast unsubscribe <id>
```

If a chat can't be reached, Bossanova keeps trying for 24 hours. `--expires-in` changes that.

## For agents that receive one {#receive}

Treat a broadcast as a hint. If it says that something was merged or deployed, check before you act on it.

The lists never show the text of a message. To keep it out of your shell's history too, use `--message -` and send the text on standard input.
