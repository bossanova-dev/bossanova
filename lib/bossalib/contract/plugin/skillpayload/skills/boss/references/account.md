<!-- GENERATED from the boss CLI by `make gen-skill` — do not edit by hand. Index: ../SKILL.md -->

## Account Management

### `boss account`

Manage agent accounts (credential registry)

### `boss account add [provider] [flags]`

Register an agent account

**Flags:**

- `--auth-scheme` — --upstream/--preset only: how the key is sent (bearer|x_api_key); default: the pool's, else the preset's, else bearer
- `--base-url` — --upstream/--preset only: the endpoint's https base URL (an existing pool must already use it)
- `--codex-bin` — codex only: path to the codex CLI; default: this shell’s PATH, then the daemon’s service PATH
- `--credential-file` — Read the credential from a file (or '-' for stdin); preferred over --token
- `--label` — Human label, unique per provider (required for the non-interactive flag path)
- `--model` — --upstream/--preset only: the one model every Claude tier uses; default: the preset's first model. Curated, first is the default; deepseek: deepseek-flash, deepseek-v4-pro; zai: glm-5.4; kimi: kimi-k3, kimi-k3.1-pro; openrouter: z-ai/glm-5.4, moonshotai/kimi-k3.1-pro, deepseek/deepseek-v4.1-flash, minimax/minimax-m4, qwen/qwen4-max. An id outside the list is allowed; the add-time check judges it. A custom pool needs --base-url and --model
- `--new-pool` — --upstream/--preset only: create the pool; required when other pools exist and the name is not one of them, so a typo cannot start a second pool
- `--preset` — claude only: fill a third-party pool's endpoint, auth scheme and model from a preset (deepseek|zai|kimi|openrouter|custom); the pool name defaults to the preset name, plus the model for a preset with several. The key comes from --token-stdin, --credential-file or --token
- `--priority` — Sort order; lower = preferred (default: 0)
- `--provider` — Account provider (antigravity|claude|codex|grok) (or pass as a positional arg)
- `--timeout` — Deadline for an interactive registration walkthrough (default: 10m0s)
- `--token` — Credential token (prefer --credential-file - or stdin to keep it out of shell history)
- `--token-stdin` — claude only: read the setup token from stdin instead of running the walkthrough
- `--upstream` — claude only: add a key to this third-party Anthropic-compatible pool (e.g. zai). An existing pool needs only its name and the key; a new pool needs --preset, or --base-url and --model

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
- `--provider` — Filter by provider (antigravity|claude|codex|grok)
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

### `boss account switch <session> [<account>] [flags]`

Stop a session's live chat, rebind it to the chosen account, and resume

**Flags:**

- `--chat` — Target a specific agent chat (agent session id); default: the session's primary live chat
- `--force` — Interrupt a mid-turn / WORKING chat
- `--subagent-pool` — Move the chat's no-model subagents to this pool (a pool name, "anthropic", or "same" for the main agent's own pool). Changes only the subagent pool, so no <account> is given; the chat restarts to apply it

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
