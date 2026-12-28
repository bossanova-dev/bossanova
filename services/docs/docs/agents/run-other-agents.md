---
title: Run other agents
description: Start agents from an agent or a script, wait for them, read their answer and send them the next message.
---

An agent can start others, give each a branch of its own, and collect what they find. It is also how you use Bossanova from a script.

## Start one and wait {#start}

<CommandTabs
chat="start a codex session in storefront that fixes the flaky login test, and tell me what it found"
cli={`boss new --repo storefront --agent codex \\
  --prompt "Find out why the login test is flaky, and fix it" --json
boss chat wait <chat-id> --timeout 30m`}
mcp="create_session"
mcpArgs={`{
  "repo_id": "<repo-id>",
  "agent": "codex",
  "prompt": "Find out why the login test is flaky, and fix it"
}`}
/>

Keep the two IDs from the answer:

| ID          | From `boss new --json` | From `create_session` |
| ----------- | ---------------------- | --------------------- |
| The session | `session.id`           | `id`                  |
| The chat    | `session.chat_id`      | `agent_session_id`    |

`boss chat wait` prints the agent's last message when it is done or has a question. MCP has no tool that waits. Call `get_chat_transcript` every few seconds instead, and set a limit. `final_assistant_text` is the last answer.

The agent runs **unattended**: it is told that nobody will answer. Write a prompt that needs no questions.

## Send the next message {#send}

<CommandTabs
chat="tell the login session to add a test for it as well"
cli={`boss chat send <chat-id> "Add a test for it as well." --json
boss chat wait <chat-id>`}
mcp="send_chat_message"
mcpArgs={`{
  "agent_session_id": "<chat-id>",
  "message": "Add a test for it as well."
}`}
/>

This also wakes an agent that is asleep. When you wait for the second answer, make sure you aren't reading the first one again.

## A second agent on the same branch {#second}

Use `start_chat`, or `boss chat new`, to have another agent look at the same files with a fresh mind:

```bash
boss chat new <session-id> --agent codex --title "Second opinion" --json
```

`boss new` is the wrong command for this. If a session already owns the branch or the pull request, you are connected to that one, `attached_existing` is `true`, and **your prompt isn't run**. Send it with `boss chat send`.

## Is it working, waiting or stuck? {#check}

`get_chat_statuses` tells you about each chat.

| Look at                      | It tells you                                              |
| ---------------------------- | --------------------------------------------------------- |
| `status`                     | Working, idle, stopped, or waiting for an answer          |
| `spinner_present`            | `true` means that it is busy right now                    |
| `last_substantive_output_at` | When it last wrote something that wasn't only its spinner |

Take a chat as finished when it is idle or stopped two times in a row, with `spinner_present` false.

Some fields look like an answer and aren't:

- **`last_output_at`** moves with every tick of a spinner. It doesn't say that work is getting done.
- **`agent_launched`** says that the program started, not that it read your prompt.
- **`delivered`** says that the message was handed over. `turn_start_state_name` says whether the agent began. If it says `TURN_START_STATE_NOT_OBSERVED`, look at the chat before you send again. The agent would get the message twice.
- **`last_check_state`** is about checks Bossanova has seen. To know whether something was pushed, ask Git:

  ```bash
  git fetch --quiet origin
  git rev-list --count origin/main..origin/<branch> 2>/dev/null || echo 0
  ```

## Merge what they made {#merge}

Only if you were asked to. Say which commit you looked at:

<CommandTabs
cli={`gh pr view 128 --json headRefOid --jq .headRefOid
boss merge <session-id> --match-head <commit> --yes`}
mcp="merge_session"
mcpArgs={`{
  "id": "<session-id>",
  "match_head": "0123456789abcdef0123456789abcdef01234567",
  "confirm": true
}`}
/>

If somebody pushed after that, nothing is merged.

| The error says                | What to do                                                                                                                      |
| ----------------------------- | ------------------------------------------------------------------------------------------------------------------------------- |
| `EXPECTED_HEAD_REQUIRED`      | Add `match_head`                                                                                                                |
| `HEAD_MISMATCH`               | There is a new commit. Look at it, then try again. Right after a push, wait a few seconds                                       |
| `NO_VERDICT`                  | [Verify](/guides/software-factory#merge) hasn't passed this commit. Run `/boss-verify`, or ask a person to approve it           |
| `MERGE_STRATEGY_INCOMPATIBLE` | The project merges with rebase, and this branch has merge commits. Rebase the branch, or ask the user to allow squash on GitHub |

The local server adds `detail` if it had to merge in another way than the project asks for, such as a squash instead of a rebase.

## Several at once {#many}

- Give each agent a part that doesn't touch the others' files.
- Start with two or three. Each one uses your subscription, and your computer.
- Run an epic with [`boss-epic`](/skills), which knows the order and merges one after the other.
- Let agents wait with [callbacks](/guides/github-callbacks), not in loops.
- Archive what is finished, if you were asked to clean up. If files would be lost, the tool refuses and names them. Only add `discard_files` when the user said yes.
