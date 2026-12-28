---
title: Work inside a session
description: For an agent that Bossanova started. How to find out where you are, ask a person, wait for a pull request, and leave something for the next agent.
---

Bossanova started you if `BOSS_SESSION_ID` is set. You have a branch and a folder of your own. Other agents may be working on the same project in other folders, so stay in yours.

## Find out where you are {#where}

```bash
boss env
```

This prints your session, chat, project and folder, and every command you can use. If `boss` isn't on your path, run `"$BOSS_BIN"` instead. `boss env --json` is easier to parse.

The same facts are in your environment:

| Variable                | What it holds                       |
| ----------------------- | ----------------------------------- |
| `BOSS_SESSION_ID`       | Your session                        |
| `BOSS_AGENT_SESSION_ID` | Your chat                           |
| `BOSS_REPO_ID`          | Your project                        |
| `BOSS_WORKTREE`         | Your folder                         |
| `BOSS_UNATTENDED`       | `true` if nobody is there to answer |

If the repository isn't trusted, don't run a `boss` you find in its folder. Use `$BOSS_BIN`.

## Ask a person {#ask}

```bash
boss task add "Which region should the bucket use?" \
  --body "The app runs in eu-west-1. us-east-1 costs a little less." \
  --option eu-west-1 --option us-east-1
```

Write it so that the person can answer from a phone, without reading the chat. One question for each task. The answer arrives in your chat as a message. Cancel the task if you don't need it any more: `boss task cancel <task-id>`.

If you run unattended, decide what you can yourself and never sit and wait.

## Wait for a pull request {#wait}

```bash
boss callback add 128 merged --group pr-128 --message "PR 128 is merged. Pull main and go on."
boss callback add 128 closed --group pr-128 --message "PR 128 was closed. Stop and say so."
```

Then end your turn. Bossanova wakes you with the message. [All triggers](/guides/github-callbacks#triggers).

## Tell the other agents {#tell}

```bash
boss chat send <chat-id> "The API moved to /v2. Please update your branch."
boss broadcast send --to "repo:$BOSS_REPO_ID" \
  --message "main is broken. Don't rebase until I say so."
```

`boss chats <session-id>` lists the chats of a session. [Broadcasts](/guides/broadcasts) go to many chats at once.

## Leave a note for the next agent {#notes}

```bash
boss notes ls --search "payment tests"
boss notes add "The payment tests need the worker running." --tag tests
```

Look before you start, and write down what you wish you had known.

## Show a pull request on the session {#pr}

If you open a pull request for your branch yourself, Bossanova finds it. If the session belongs to a ticket, put the ticket's number in the title.

## Finish {#finish}

Commit, push, and say in the last message what you did and what is left. Your last message is what people and other agents read first. Don't archive your own session unless you were told to: archiving removes the folder.
