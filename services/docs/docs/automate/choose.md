---
title: Which one do I need?
description: Schedules, triggers, callbacks, broadcasts and webhooks compared, so that you pick the right one the first time.
---

Bossanova can start work, wake a chat or tell another program, without you. Pick by what should happen.

| You want                                                                  | Use                                             |
| ------------------------------------------------------------------------- | ----------------------------------------------- |
| An agent to start every night, or every Monday                            | [A schedule](/guides/cron-jobs)                 |
| An agent to start when something happens, on GitHub or in your own system | [A trigger](/guides/inbound-triggers)           |
| A chat to continue when a pull request is merged or its checks finish     | [A callback](/guides/github-callbacks)          |
| To tell many chats the same thing at once                                 | [A broadcast](/guides/broadcasts)               |
| Slack or your own server to know when a session changes                   | [A webhook](/guides/webhooks)                   |
| Tickets to become pull requests without you                               | [The ticket pipeline](/guides/software-factory) |

Schedules, callbacks and broadcasts work on your computer for free, without an account. Triggers and webhooks need [a Cloud plan](/computers/plans).

## If two seem to fit {#compare}

**Schedule or trigger?** A schedule looks every so often. A trigger reacts right away. If nothing can send you an event, use a schedule with [a gate](/guides/cron-jobs#gate-command): a small check that runs first and costs no tokens.

**Trigger or callback?** A trigger starts a new session each time. A callback wakes a chat that already exists, once.

**Callback or broadcast?** A callback waits for a pull request. A broadcast goes out now.

## Before you leave agents alone {#unattended}

- Write the message so that it needs no answers. Nobody is there to give them.
- Decide what the agent [may do without asking](/guides/agent-runners#permissions).
- Try it once with **Run now**, and read what it did.
