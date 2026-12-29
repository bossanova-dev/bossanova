<!-- GENERATED from the boss CLI by `make gen-skill` — do not edit by hand. Index: ../SKILL.md -->

## Chat Control

### `boss chat`

Interact with session chats headlessly

### `boss chat continue <session-id> [flags]`

Let another agent go on with a chat

Stops the chat's agent and lets another one go on in the same chat, for example when the first is at its usage limit. The new agent is given the ticket, the changed files, the last test run, what people decided and the end of the conversation, and can read the rest with `boss chat show`. The chat keeps its id and its history. An agent that is still working is only stopped with --force.

**Flags:**

- `--account` — Account id or label for the new agent (empty picks its best one)
- `--chat` — One of the session's chats (empty is its main one)
- `--force` — Stop the present agent in the middle of a turn
- `--with` — Agent that takes over, such as codex (required) (required)

```bash
boss chat continue <session-id> --with codex
# Stop the present agent in the middle of a turn
boss chat continue <session-id> --with codex --force
```

### `boss chat delete <chat-id> [flags]`

Delete a chat: stop its agent pane and move it to its session's trash

Deletes one chat by its agent_session_id (the chat-id printed by `boss chat new --json`): the daemon stops the chat's agent pane and removes the chat from its session. The session, its worktree and its other chats are untouched. Unlike the other chat commands it refuses a session id, so a mistyped id cannot stop a session's primary agent; list a session's chats with `boss chats <session-id>`. Deleting a chat that is already gone succeeds. --json prints {agent_session_id, deleted}.

**Flags:**

- `--json` — Emit the outcome as a machine-readable JSON envelope

```bash
boss chat delete <chat-id>
# Close a chat on another machine's daemon
boss --host build-host chat delete <chat-id> --json
```

### `boss chat new <session-id> [flags]`

Start a new live chat inside an existing session

Starts a brand-new live chat inside an existing session, reusing that session's worktree, branch and PR with a clean context. This is the CLI counterpart of the MCP start_chat tool. `boss new` is not a substitute: on a session that is already live the daemon attaches to it instead, and the supplied prompt is never run. The agent_session_id is minted for you; the command fails rather than reporting success if the daemon could not spawn a live agent behind the chat. An omitted --agent inherits the session's own agent; --title names the chat. Print the id with --json and feed it straight to `boss chat send`.

**Flags:**

- `--agent` — Agent plugin to run (empty inherits the session's agent)
- `--effort` — Agent reasoning effort, such as low or high (empty inherits like --model)
- `--json` — Emit the new chat as a machine-readable JSON envelope
- `--model` — Agent model id (empty inherits the session's model when the chat runs the session's agent, else the agent's default; a Claude verify or repair chat never inherits it and runs the pinned plugin model, else sonnet)
- `--pool` — Run this chat's main agent on the best usable key of this pool (a third-party pool name, or anthropic). Claude only
- `--role` — Purpose of the new chat: operator, coordinator, build, repair or verify. Automation may replace an idle build, repair or verify chat, never an operator or coordinator one (default: operator)
- `--subagent-pool` — Run this chat's no-model subagents on this pool (a third-party pool name, or anthropic). Claude only; must differ from the main pool. --subagent-pool= (empty) keeps subagents on the main pool even when the session sets one
- `--title` — Title for the new chat

```bash
boss chat new <session-id>
# Capture chat.agent_session_id, then `boss chat send <chat-id> ... --submit`
boss chat new <session-id> --title "repair round" --json
```

### `boss chat rename <session-id|chat-id> <new-title...>`

Rename a chat (updates its title)

Renames a chat identified by a session id or agent_session_id (the chat-id printed by `boss new --detach` or `boss chat new --json`). When given a session id, boss renames that session's primary chat — use `boss rename` to retitle the session itself. The new title is the trailing arguments joined with single spaces, so a multi-word title needs no quoting; a title that is empty or only whitespace is rejected before anything is sent. Note that renaming a chat id that does not exist reports success: the daemon's update matches no rows and does not fail.

```bash
boss chat rename <session-id|chat-id> "repair round 2"
# Trailing words are joined, so the quotes are optional
boss chat rename <chat-id> second opinion on PR 42
```

### `boss chat send <session-id|chat-id> <message> [flags]`

Send a message to a chat

Delivers a follow-up message to a running chat identified by a session id or agent_session_id (the chat-id printed by `boss new --detach` or `boss chat new --json`). When given a session id, boss targets that session's primary chat. The daemon wakes a sleeping chat before pasting the message; --wake-if-asleep defaults to true and exists so a caller can pass --wake-if-asleep=false to leave a deliberately stopped chat stopped.

**Flags:**

- `--json` — Emit the delivery outcome as a machine-readable JSON envelope
- `--submit` — Submit the message (press Enter and verify); false prefills the composer without submitting (default: true)
- `--wake-if-asleep` — Wake a sleeping chat before delivering; false leaves a stopped chat stopped (default: true)

```bash
boss chat send <session-id|chat-id> "please also add tests"
# Do not wake a stopped chat just to deliver this message
boss chat send <chat-id> "status?" --wake-if-asleep=false
```

### `boss chat show <session-id|chat-id> [flags]`

Print a chat transcript

Prints the full conversation transcript for a chat or session's primary chat. Use --result-only to print just the final assistant response text (suitable for scripting). Use --limit to cap the number of messages.

**Flags:**

- `--limit` — Maximum number of messages to show (0 = all) (default: 0)
- `--result-only` — Print only the final assistant result text

```bash
boss chat show <session-id|chat-id>
boss chat show <session-id|chat-id> --result-only
boss chat show <session-id|chat-id> --limit 10
```

### `boss chat trash`

List and restore a session's deleted chats

### `boss chat trash ls <session-id> [flags]`

List a session's trashed chats

**Flags:**

- `--json` — Emit the trashed chats as JSON

### `boss chat trash restore <session-id> <chat-id> [flags]`

Put a trashed chat back into its session

**Flags:**

- `--json` — Emit the restored chat as JSON

### `boss chat wait <session-id|chat-id> [flags]`

Wait for a chat to become idle, then print the result

Blocks until the chat identified by a session id or agent_session_id becomes idle or is waiting for input, then prints the final assistant result. Polls chat status every few seconds. Use --timeout to limit wait time. Typical recipe: `boss new --agent codex --repo R --prompt P --detach` then `boss chat wait <session-id|chat-id>` to collect the result.

**Flags:**

- `--json` — Emit the outcome as a stable JSON schema, including the chat's liveness discriminators on a timeout, instead of the plain result text
- `--timeout` — Maximum time to wait (e.g. 5m, 1h) (default: 30m0s)

```bash
boss chat wait <session-id|chat-id>
boss chat wait <session-id|chat-id> --timeout 10m
# Full cross-agent second-opinion recipe
CHAT=$(boss new --agent codex --repo my-repo --prompt "second opinion on PR #42" --detach | sed -n 's/^chat-id:[[:space:]]*//p') && boss chat wait $CHAT
```
