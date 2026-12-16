<!-- GENERATED from the boss CLI by `make gen-skill` — do not edit by hand. Index: ../SKILL.md -->

## Account Management

### `boss account`

Manage agent accounts (credential registry)

### `boss account add [provider] [flags]`

Register an agent account

**Flags:**

- `--auth-scheme` — --upstream only: how the key is sent (bearer|x_api_key) (default: bearer)
- `--base-url` — --upstream only: the endpoint's https base URL, e.g. https://api.deepseek.com/anthropic
- `--codex-bin` — codex only: path to the codex CLI; default: this shell’s PATH, then the daemon’s service PATH
- `--credential-file` — Read the credential from a file (or '-' for stdin); preferred over --token
- `--label` — Human label, unique per provider (required for the non-interactive flag path)
- `--model-map` — --upstream only: endpoint model ids, e.g. default=deepseek-v4-flash,opus=deepseek-v4-pro (default is required)
- `--priority` — Sort order; lower = preferred (default: 0)
- `--provider` — Account provider (antigravity|claude|codex) (or pass as a positional arg)
- `--timeout` — Deadline for an interactive registration walkthrough (default: 10m0s)
- `--token` — Credential token (prefer --credential-file - or stdin to keep it out of shell history)
- `--token-stdin` — claude only: read the setup token from stdin instead of running the walkthrough
- `--upstream` — claude only: add a third-party Anthropic-compatible account in this pool (e.g. deepseek); its key comes from --token-stdin, --credential-file or --token

### `boss account devices`

Deprecated; use boss devices

### `boss account devices approve [flags]`

**Flags:**

- `--fingerprint` — Deprecated
- `--json` — Deprecated

### `boss account devices list [flags]`

**Flags:**

- `--json` — Emit JSON instead of a table

### `boss account devices ls [flags]`

**Flags:**

- `--json` — Emit JSON instead of a table

### `boss account devices pin [daemon-id] [flags]`

Confirm a roster member’s credential key; no argument shows this daemon’s fingerprint

**Flags:**

- `--fingerprint` — Fingerprint checked on the target daemon with boss account devices pin
- `--renew` — Renew this roster member’s expired credential enrollment window

### `boss account devices request [flags]`

**Flags:**

- `--json` — Deprecated

### `boss account devices revoke <daemon-id> [flags]`

Revoke a legacy credential device and its roster entry, if present

**Flags:**

- `--fingerprint` — Deprecated
- `--json` — Deprecated

### `boss account devices status [flags]`

**Flags:**

- `--json` — Emit JSON instead of a table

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

### `boss account remove <account-id> [flags]`

Remove an account and its stored credential

**Flags:**

- `--everywhere` — For a synced account, delete it from Bossanova Cloud and every daemon
- `--this-machine` — For a synced account, remove it from this machine only (stops syncing here)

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
