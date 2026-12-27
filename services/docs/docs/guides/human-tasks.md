---
title: Tasks for a person
description: Agents register what they need you for, you answer from any app, and the answer goes back to the chat that asked.
slug: /guides/human-tasks
---

import CommandTabs from '@site/src/components/CommandTabs';

# Tasks for a person

With many chats running, a question an agent asked an hour ago is easy to miss.
When an agent needs you, it registers a task: a decision, an answer, or
something only you are able to do, such as signing in or testing on a phone.

Open tasks are not a separate list. A session with one shows under **Needs you**
in every app, **Catch up** brings you its tasks one by one, and you get the same
notification as for any other question. The answer goes back to the chat that
asked as a message, and wakes it if it is asleep.

Agents that Bossanova starts are told to do this. Or ask for one yourself:

<CommandTabs
chat='"ask me which region to use as a task, and suggest eu-west-1 and us-east-1"'
cli={`boss task add "Which region should the bucket use?" \\
  --body "The app runs in eu-west-1. us-east-1 costs a little less." \\
  --option eu-west-1 \\
  --option us-east-1`}
mcp="create_human_task"
/>

A task has a title of one line, a body with what you need to decide without
opening the chat, and up to eight suggested answers. Only the title is required. It remembers its
machine, session and chat. Do not put secrets in a task or in an answer.

## Answer

Pick a suggested answer or write your own in **Catch up**, or answer from a
shell:

<CommandTabs
cli={`boss task ls
boss task show <task-id>
boss task answer <task-id> --option 1
boss task answer <task-id> "Use eu-west-1, and turn on versioning."`}
/>

If a task no longer matters, dismiss it, or run `boss task cancel <task-id>`.
The chat is told, so that it does not wait for you.

`boss task ls` lists open tasks, oldest first. `--all` adds the answered and
canceled ones, and `--json` prints a stable schema.

## Agents answer too

An agent answers another chat's task only when it is sure what you want, for
example because you said so elsewhere. It has to say how it knows. The chat that
asked is told that an agent answered and why, and the task keeps both.

An agent never answers a task from its own chat, and it cancels only its own
session's tasks. No answer, yours or an agent's, counts as approval to merge, to
sign off a verification, to trust a device or to pass a permission prompt.

## How long a task lives

A task belongs to its chat. It is hidden while the session is archived or the
chat is in the trash, comes back when you restore it, and is deleted with it.
Bossanova does not archive a session automatically while it has an open task. A
chat holds up to ten open tasks.

## Other machines and the cloud

With Bossanova Cloud, open tasks from every machine show in the web, Mac and
iPhone apps. Their text is sealed on your machine and opened on your device, as
chat questions are. `boss --remote task ls` and the hosted MCP endpoint list and
answer open tasks; asking, and reading closed tasks, happens on the machine
itself.

## MCP reference

| Tool                | What it does                                                       |
| ------------------- | ------------------------------------------------------------------ |
| `list_human_tasks`  | List open tasks, for one session with `session_id`, or one by `id` |
| `create_human_task` | Ask from the calling chat (local server only)                      |
| `answer_human_task` | Answer for the person; `confidence_reason` is required             |
| `cancel_human_task` | Withdraw a task that no longer needs a person                      |
