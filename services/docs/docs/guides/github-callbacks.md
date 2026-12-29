---
title: GitHub callbacks
description: Wake a chat when a pull request is merged or closed, when its checks pass or fail, or when it is ready for review.
slug: /guides/github-callbacks
---

An agent that has to wait for a pull request doesn't have to keep looking. It sets up a **callback** and sleeps. When the time comes, Bossanova sends the chat a message and the agent carries on.

<CommandTabs
chat="when PR 128 is merged, pull main and start on the next part"
cli={`boss callback add 128 merged \\
  --message "PR 128 is merged. Pull main and start on the next part."`}
mcp="register_github_callback"
mcpArgs={`{
  "pr": "128",
  "repo": "acme/storefront",
  "trigger": "merged",
  "target_chat_id": "<chat-id>",
  "message": "PR 128 is merged. Pull main and start on the next part."
}`}
/>

You usually only say it, and the agent does the rest. A callback works once. In a terminal, the chat is the one you are in, or the one you give with `--chat`.

## What you can wait for {#triggers}

| Trigger               | When                                                        |
| --------------------- | ----------------------------------------------------------- |
| `merged`              | It was merged                                               |
| `closed`              | It was closed without a merge                               |
| `checks_passed`       | It has checks, and all of them passed                       |
| `checks_failed`       | At least one check failed, even if others are still running |
| `ready_for_review`    | It is open and not a draft                                  |
| `checks_passed_ready` | Both: its checks passed, and it isn't a draft               |

If it is already true, the callback comes within about five minutes. To wait for the next time instead, for example for the checks of a commit you have just pushed, add `--on-transition`.

`checks_passed` doesn't say that the pull request can be merged. An approval may still be missing. And a pull request without any checks never gets there.

## Merged or closed, whichever comes first {#group}

Put both in one group. When one arrives, the other is dropped.

```bash
boss callback add 128 merged --group pr-128 --message "PR 128 was merged."
boss callback add 128 closed --group pr-128 --message "PR 128 was closed without a merge."
```

Only group triggers that can't both happen, like these two. If you group `checks_passed` and `merged`, the first one to come drops the other, and the chat never hears about it.

Use a new group name for each thing you wait for.

## If the pull request gets stuck {#blocked}

A chat that waits for `merged` also hears when a check fails or the pull request is closed. It gets that message once for each commit, and keeps waiting for the merge. So the agent can fix the problem and doesn't sleep through it.

## Look before you act {#check}

By the time the message arrives, things may have changed. Someone may have pushed again. An agent should look at the pull request before it does something that matters. In rare cases the same message comes twice, and its ID shows that.

## See and remove callbacks {#manage}

<CommandTabs
chat="which callbacks are waiting?"
cli={`boss callback list
boss callback list --state active --trigger merged
boss callback remove <callback-id>`}
mcp="list_github_callbacks"
/>

| State       | Meaning                                                |
| ----------- | ------------------------------------------------------ |
| `active`    | It is waiting                                          |
| `triggered` | It happened, and the message is on its way             |
| `delivered` | It was sent. This doesn't prove that the agent read it |
| `canceled`  | Another one in the group came first                    |
| `expired`   | Its time ran out                                       |

A callback ends after 24 hours. Use `--expires-in 7d` for longer, up to 30 days.

If you have typed something in the chat but not sent it, Bossanova waits, so it never writes into your message. The list says why.

The text of your message isn't shown in any list.

## Use the list in a script {#json}

`boss callback list --json` prints one object for each callback. The field names don't change between versions. Times look like `2026-11-12T09:30:00Z`, and are empty when it hasn't happened yet.

| Field                                                      | What it holds                                               |
| ---------------------------------------------------------- | ----------------------------------------------------------- |
| `id`                                                       | The callback                                                |
| `group_id`                                                 | What you gave as `--group`                                  |
| `target_chat_id`                                           | The chat that gets the message                              |
| `repo_owner`, `repo_name`, `pr_number`                     | The pull request                                            |
| `trigger`, `state`                                         | See the tables above                                        |
| `attempt_count`, `last_error`                              | How often it tried to send the message, and what went wrong |
| `last_event`                                               | What it last saw on GitHub                                  |
| `created_at`, `updated_at`, `triggered_at`, `delivered_at` | When it was made, changed, happened and was sent            |
| `expires_at`                                               | When it stops waiting                                       |

## How quickly it comes {#speed}

With a Bossanova account and [the GitHub App](/guides/organizations#github), GitHub tells us right away. Otherwise your computer asks GitHub: within a minute for the pull request of an open session, and about every five minutes for any other. A check that failed and was then fixed in between can be missed that way.
