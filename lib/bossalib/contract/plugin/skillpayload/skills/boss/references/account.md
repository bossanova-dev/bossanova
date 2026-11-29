<!-- GENERATED from the boss CLI by `make gen-skill` — do not edit by hand. Index: ../SKILL.md -->

## Account Management

### `boss account`

Manage agent accounts (credential registry)

### `boss account add [provider] [flags]`

Register an agent account

**Flags:**

- `--codex-bin` — codex only: path to the codex CLI; default: this shell’s PATH, then the daemon’s service PATH
- `--credential-file` — Read the credential from a file (or '-' for stdin); preferred over --token
- `--label` — Human label, unique per provider (required for the non-interactive flag path)
- `--priority` — Sort order; lower = preferred (default: 0)
- `--provider` — Account provider (antigravity|claude|codex) (or pass as a positional arg)
- `--timeout` — Deadline for an interactive registration walkthrough (default: 10m0s)
- `--token` — Credential token (prefer --credential-file - or stdin to keep it out of shell history)
- `--token-stdin` — claude only: read the setup token from stdin instead of running the walkthrough

### `boss account devices`

Manage credential-sharing device enrollment

### `boss account devices approve <daemon-id> [flags]`

Approve a device after checking its fingerprint out of band

**Flags:**

- `--fingerprint` — Fingerprint verified out of band on the target daemon

### `boss account devices ls [flags]`

List credential-sharing devices

**Flags:**

- `--json` — Emit stable JSON

### `boss account devices request [flags]`

Open a fresh credential device enrollment window

**Flags:**

- `--json` — Emit stable JSON

### `boss account devices revoke <daemon-id>`

Revoke a device's future credential access

### `boss account devices status [flags]`

Show this daemon's device fingerprint and enrollment status

**Flags:**

- `--json` — Emit stable JSON

### `boss account ls [flags]`

List accounts

**Flags:**

- `--json` — Emit a stable JSON schema instead of a table
- `--provider` — Filter by provider (antigravity|claude|codex)
- `--refresh` — Force a live usage probe of each account before listing

### `boss account reauth <account-id> [flags]`

Re-run the provider login for an account and replace its credential in place

**Flags:**

- `--codex-bin` — codex only: path to the codex CLI; default: this shell’s PATH, then the daemon’s service PATH
- `--timeout` — Deadline for the interactive device login (default: 10m0s)

### `boss account refresh <account-id> [flags]`

Replace an account's stored credential

**Flags:**

- `--credential-file` — Read the credential from a file (or '-' for stdin); preferred over --token
- `--json` — Emit a stable JSON schema instead of text
- `--test` — Validate the refreshed credential after saving
- `--token` — Credential token (prefer --credential-file - or stdin to keep it out of shell history)

### `boss account remove <account-id>`

Remove an account and its stored credential

### `boss account switch <session> <account> [flags]`

Stop a session's live chat, rebind it to the chosen account, and resume

**Flags:**

- `--chat` — Target a specific agent chat (agent session id); default: the session's primary live chat
- `--force` — Interrupt a mid-turn / WORKING chat

### `boss account test <account-id> [flags]`

Validate an account's credential and record the outcome

**Flags:**

- `--json` — Emit a stable JSON schema instead of text

### `boss account update <account-id> [flags]`

Update account metadata

**Flags:**

- `--allowed-models` — Replace the allowed-models set (comma-separated)
- `--label` — Set the label
- `--priority` — Set the priority (lower = preferred) (default: 0)
- `--status` — Set the status (active|disabled)
