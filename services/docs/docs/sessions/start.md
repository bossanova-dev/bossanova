---
title: Start a session
description: Start work on a new pull request, an existing one, a ticket, a Sentry error or a quick question, from any app or the command line.
---

A session is one piece of work. It has its own copy of your project, one or more chats with an agent, and usually a pull request. Start as many as you like, because they can't get in each other's way.

<CommandTabs
app="Press **⌘N**, or **New session** at the top of the list. Choose the project, write what you want and click **Create session**."
chat="start a session on storefront to add gift cards to the checkout"
cli={`boss new --repo storefront --prompt "Add gift cards to the checkout" --detach`}
mcp="create_session"
mcpArgs={`{
  "repo_id": "<repo-id>",
  "prompt": "Add gift cards to the checkout"
}`}
/>

Without options, `boss new` asks you step by step.

<Screenshot src="new-session" alt="The new session card, with the project, the kind of work, the computer, the agent, its model and a box for the first message." />

## What kind of work {#kind}

| Choose                    | When                                                                                                               |
| ------------------------- | ------------------------------------------------------------------------------------------------------------------ |
| **New pull request**      | You want something changed. The agent works on its own branch and opens a pull request                             |
| **Existing pull request** | Someone already started, and an agent should finish or fix it                                                      |
| **Linear ticket**         | The work is described in Linear. The session gets the ticket's text, and the ticket follows its progress           |
| **Sentry issue**          | You have an error to fix. The agent gets the stack trace and how often it happens                                  |
| **Quick chat**            | You have a question about the code. There is no branch and no pull request, and the agent works in your own folder |

Linear and Sentry appear once you [connect them](/repositories/trackers).

## The other choices {#choices}

- **Computer.** Where the agent runs, if the project is on more than one.
- **Agent, model and effort.** It starts on what you used last in this project. [Compare the agents](/guides/agent-runners).
- **Base branch.** What the work starts from. It is your main branch unless you change it.
- **Create more** keeps the card open, to start several in a row.

You can leave the message empty and open the session to talk it through first.

## Write a good first message {#message}

Say what should be different when it is done, and how you will know. Include what the agent can't find in the code.

> Customers can pay with a gift card at the checkout. If the card doesn't cover the total, the rest goes on their credit card. Look at how discount codes work, and add tests for a card with too little money on it.

It helps to say when it should ask you: "Ask me before you change the database."

## What happens next {#next}

1. Bossanova makes a [copy of the project](/concepts/worktrees) from the newest version of your main branch.
2. It runs your [setup command](/guides/setup-scripts), if you have one.
3. The agent starts, and you see it under **Working**.
4. It moves to **Needs you** when it has a question or when the pull request is ready.

## Several at once {#several}

Two sessions on the same project work in different folders, on different branches. If both change the same lines, the second pull request gets a conflict when the first is merged, and [automatic repair](/sessions/repair) usually sorts it out. To avoid that, split the work so that each session has its own part of the code.

One session can also start others and keep track of them. See [Agents that run agents](/agents/run-other-agents).
