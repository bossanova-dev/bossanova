---
title: What a status means
description: Every word a session, a chat, a scheduled job or a trigger can show, what it means and what to do.
---

## Groups {#groups}

| Group         | Meaning                                     |
| ------------- | ------------------------------------------- |
| **Needs you** | Nothing goes on until you do something      |
| **Working**   | An agent is busy, or checks are running     |
| **Idle**      | Nobody is doing anything, and nobody has to |

## What needs you {#needs-you}

| It shows                      | What to do                                                                   |
| ----------------------------- | ---------------------------------------------------------------------------- |
| `? question`                  | The agent asked something. Answer it                                         |
| `✓ review`                    | Look at [the review page](/sessions/review-pages). The details say what for  |
| `✓ merge`                     | Verify passed it. Merge it                                                   |
| `? merge`                     | It can be merged, but verify hasn't checked this commit. Look at it first    |
| `⨯ failing`                   | Checks fail and repair couldn't fix them, or is paused                       |
| `⨯ conflict`                  | It can't be merged because of a conflict. Send it back, or solve it yourself |
| `⨯ findings`                  | A review found problems that are still there                                 |
| `⨯ repair failed`             | [Repair](/sessions/repair) gave up after five tries. Read what it tried      |
| `⨯ needs an answer`           | The ticket has the label `needs-human`                                       |
| `⨯ not assessed`              | Verify couldn't read something it needs. It tries again by itself            |
| `⨯ draft PR`                  | Checks can't pass while it is a draft. Mark it ready                         |
| `⨯ setup died`                | [The setup command](/guides/setup-scripts#trouble) failed                    |
| `⨯ agent lost`                | The agent ended without saying why. Open the chat and carry on               |
| `⨯ run halted`, `⨯ run stuck` | A run without you stopped. The details say why                               |
| `⨯ agent auth`                | An agent is signed out. [Sign it in](/guides/account-rotation)               |
| `⨯ rotation`                  | No account is left that could take over                                      |
| `⨯ disk full`                 | Make room on that computer                                                   |
| `⨯ fix`                       | Something else is wrong. Open the session                                    |

In a chat with a person's task for you, it shows [the task](/guides/human-tasks) instead.

## While it works {#working}

| It shows                                         | Meaning                                                                       |
| ------------------------------------------------ | ----------------------------------------------------------------------------- |
| `initializing`                                   | The new copy is being set up                                                  |
| `working`                                        | The agent is busy                                                             |
| `planning`, `building`, `reviewing`, `releasing` | The agent is at this step of [the software factory](/guides/software-factory) |
| `checking 3/8`                                   | Three of eight checks are done                                                |
| `verifying`                                      | Verify looks at the newest commit                                             |
| `queued`                                         | Verify will look at it soon                                                   |
| `repairing`                                      | Repair is fixing something                                                    |
| `rebasing`                                       | The branch is being brought up to date                                        |
| `merging`, `archiving`                           | Almost done                                                                   |
| `waiting`                                        | The agent waits for something and will go on by itself                        |
| `usage-limited`                                  | The account has run out. It goes on when there is usage again                 |

## At rest {#idle}

| It shows             | Meaning                                                   |
| -------------------- | --------------------------------------------------------- |
| `idle`               | The agent has nothing to do                               |
| `stopped`            | The agent isn't running. Write to it and it starts        |
| `draft`              | The pull request is a draft                               |
| `✓ passing`          | The checks passed                                         |
| `✓ approved`         | Somebody approved it on GitHub                            |
| `✓ ready`            | It is ready for review                                    |
| `✓ merged`, `closed` | It is done                                                |
| `orphaned`           | It ran in the background, and a restart stopped its agent |

## Confidence {#confidence}

Verify says how sure it is about a pull request: **High**, **Moderate** or **Low**. **Blocked** means that something has to be fixed first. [Merge rules](/guides/software-factory#merge) can use it.

## Scheduled jobs {#cron}

| Status    | Meaning                                                         |
| --------- | --------------------------------------------------------------- |
| `idle`    | It waits for the next time                                      |
| `gating`  | Its gate is running                                             |
| `gated`   | The gate found nothing to do. That is normal                    |
| `running` | An agent is at work                                             |
| `failed`  | It didn't work the last time. [Find out why](/guides/cron-jobs) |

## Triggers {#triggers}

| Status                  | Meaning                                    |
| ----------------------- | ------------------------------------------ |
| `accepted`              | The event counts, and a session will start |
| `launching`, `launched` | It is starting, or has started             |
| `filtered`              | It didn't match, or wasn't allowed         |
| `deduplicated`          | The same event came before                 |
| `skipped`               | It matched but there was nothing to do     |
| `failed`                | It couldn't start                          |

[The reasons](/guides/inbound-triggers#history) are next to them.

## In scripts {#scripts}

`boss ls --json` and `boss show <session-id> --json` have the same words in `display_label`. For decisions, use the fields that don't change with the wording: the state of the session, the number of the pull request, and `boss pr state <number> --json` for its checks.
