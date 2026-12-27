<!-- GENERATED from the boss CLI by `make gen-skill` — do not edit by hand. Index: ../SKILL.md -->

## Human Tasks

### `boss task`

Ask a person for something, and answer what agents ask

### `boss task add <title> [flags]`

Ask a person for something

**Flags:**

- `--body` — What the person needs to decide without opening the chat (at most 2000 characters)
- `--chat` — The chat that asks (default: $BOSS_AGENT_SESSION_ID)
- `--for` — Ask this member of the organization, by email address, name or user id (default: whoever started the chat)
- `--idempotency-key` — Return the chat's existing task with this key instead of asking twice
- `--json` — Emit a stable JSON schema
- `--option` — A suggested answer; repeat for up to 8

### `boss task answer <task-id> <answer> [flags]`

Answer a task and send the answer to the chat that asked

**Flags:**

- `--confidence-reason` — For an agent that answers for the person: how it knows what they want
- `--json` — Emit a stable JSON schema
- `--option` — Answer with this option of the task, counted from 1 (default: 0)

### `boss task assign <task-id> [person] [flags]`

Hand a task to another member of the organization

**Flags:**

- `--json` — Emit a stable JSON schema

### `boss task cancel <task-id> [flags]`

Close a task without an answer

**Flags:**

- `--json` — Emit a stable JSON schema

### `boss task ls [flags]`

List open tasks, oldest first

**Flags:**

- `--all` — Answered and canceled tasks too
- `--json` — Emit a stable JSON schema
- `--session` — Only this session's tasks

### `boss task show <task-id> [flags]`

Show one task in full

**Flags:**

- `--json` — Emit a stable JSON schema
