<!-- GENERATED from the boss CLI by `make gen-skill` — do not edit by hand. Index: ../SKILL.md -->

## Settings & Auth

### `boss auth-status`

Show authentication status

```bash
boss auth-status
```

### `boss login`

Log in to Bossanova cloud (WorkOS)

```bash
boss login
```

### `boss logout`

Log out and remove stored credentials

```bash
boss logout
```

### `boss settings [flags]`

View or update global settings

**Flags:**

- `--cloud-control` — Cloud control: full (Full access), signed (Approved devices only), read-only (View only), private (Status only); default removes the explicit setting (takes effect immediately; no restart needed)
- `--cloud-control-owner` — Set each registered repo under <host/owner>=<default|private|read-only|signed|full> (repeatable)
- `--cloud-control-repo` — Set a registered repo grant: <origin, display name or checkout>=<default|private|read-only|signed|full> (repeatable)
- `--daemon-name` — Set the daemon display name (blank resets to the machine hostname; restart the daemon to apply)
- `--default-agent` — Set the default agent plugin (e.g. claude, codex, antigravity)
- `--encryption-required` — Require encryption keys for cloud access to this computer (default)
- `--managed-accounts` — Enable managed accounts (bossd credential rotation)
- `--no-encryption-required` — Allow cloud clients without encryption keys to access this computer
- `--no-managed-accounts` — Disable managed accounts (use the terminal's own login)
- `--no-skip-permissions` — Disable Claude --dangerously-skip-permissions
- `--owner` — Limit public-repo restriction to <host/owner>
- `--poll-interval` — Set poll interval in seconds (0 = default) (default: 0)
- `--restrict-public-repos` — Suggest public repos and restrict them to View only after confirmation
- `--skip-permissions` — Enable Claude --dangerously-skip-permissions
- `--worktree-dir` — Set worktree base directory
- `--yes` — Confirm public-repo restriction without prompting

```bash
boss settings
boss settings --worktree-dir ~/work/bossanova/worktrees
boss settings --skip-permissions
```
