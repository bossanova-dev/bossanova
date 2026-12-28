---
title: Tasks for you
description: Agents can hand you a decision, a question or something only you can do. Answer it anywhere, and the answer goes back to the chat.
slug: /guides/human-tasks
---

Sometimes an agent needs a person: to make a decision, to sign in somewhere, to try something on a real phone. It then makes a **task**. You get a notification, and the session moves to **Needs you** until you answer. Your answer goes back to the chat as a message, and wakes the agent if it is asleep.

Agents that Bossanova starts know how to do this. You can also ask:

<CommandTabs
chat="ask me which region to use, as a task. Suggest eu-west-1 and us-east-1"
cli={`boss task add "Which region should the bucket use?" \\
  --body "The app runs in eu-west-1. us-east-1 costs a little less." \\
  --option eu-west-1 \\
  --option us-east-1`}
mcp="create_human_task"
mcpArgs={`{
  "title": "Which region should the bucket use?",
  "body": "The app runs in eu-west-1. us-east-1 costs a little less.",
  "options": ["eu-west-1", "us-east-1"]
}`}
/>

A task has a title, and can have a longer text and up to eight suggested answers. A chat can have ten open tasks. Leave out passwords and keys, in tasks and in answers.

## Answer {#answer}

<CommandTabs
app="Open **Catch up**, or answer from the notification on your iPhone."
cli={`boss task ls
boss task show <task-id>
boss task answer <task-id> --option 1
boss task answer <task-id> "Use eu-west-1, and turn on versioning."`}
/>

If it no longer matters, dismiss it, or run `boss task cancel <task-id>`. The agent is told, so it doesn't keep waiting.

## Give it to someone else {#assign}

In an organization, use **Assign** on the card:

<CommandTabs
app="Click **Assign** on the card and pick a person."
chat="give that task to Sam"
cli="boss task assign <task-id> sam@example.com"
mcp="assign_human_task"
/>

It then shows under **Needs you** for Sam only. Leave out the person to take it back. The other person has to be able to see the session, so an owner needs to have [turned on sharing](/guides/organizations#share). If they leave the organization, the task comes back to you within an hour.

## Agents that answer {#agents}

An agent can answer another chat's task if it knows what you want, for example because you said so somewhere else. It has to say how it knows, and you can see that on the task.

An agent can't answer a task from its own chat. And no answer to a task, yours or an agent's, counts as a yes to a merge, a sign-off, a new device or a command that asks for permission.

## How long tasks stay {#lifetime}

A task belongs to its chat. It is hidden when the session is archived and comes back when you restore it. Bossanova doesn't archive a session by itself while it has an open task.

`boss task ls --all` also shows the answered ones.
