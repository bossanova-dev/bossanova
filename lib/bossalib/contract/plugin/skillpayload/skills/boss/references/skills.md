<!-- GENERATED from the boss CLI by `make gen-skill` — do not edit by hand. Index: ../SKILL.md -->

## Skills

### `boss init [flags]`

Write a detected .boss-skills.json for this repository

**Flags:**

- `--agent` — Agent for the pipeline cron jobs: claude, codex, antigravity (agy) or grok (default: the first that qualifies, in that order)
- `--allow-branch` — Apply .boss-project.json from a checkout that is not on the repo's default branch
- `--assignee-me` — Include only my tickets when no shared assignee filter exists
- `--create-labels` — Create missing required tracker labels
- `--cron` — Create or converge the pipeline cron jobs for these stages (plan,build,verify,retro)
- `--dir` — Repository directory to inspect and write into (default: the working directory)
- `--force` — Overwrite an existing .boss-skills.json instead of refusing
- `--github-repo` — GitHub repository: [HOST/]OWNER/REPO
- `--include` — With --setup-pr, also commit this repository-relative checkout file (repeatable; the setup branch is rebuilt each run, so pass every extra file each time; leaving out one the setup branch carries pushes nothing and lists it, and removing it from the checkout drops it; exits non-zero when a named file was not committed)
- `--json` — Emit --show output as JSON
- `--label` — Tracker label override role=name (repeatable)
- `--linear-key-stdin` — Read the Linear API key from stdin
- `--merge` — Merge into an existing .boss-skills.json
- `--no-register` — Require an existing repository registration
- `--register` — Find or register this repository with local bossd
- `--sentry-org` — Sentry organization slug (requires a token)
- `--sentry-token-stdin` — Read the Sentry token from stdin
- `--setup-pr` — Open or update a pull request with this repository’s live setup
- `--show` — Print the repository's effective setup projection without writing anything
- `--state` — Tracker state override role=name (repeatable)
- `--store-env-keys` — Store environment keys: LINEAR_API_KEY and SENTRY_AUTH_TOKEN on Linear; SENTRY_AUTH_TOKEN only on GitHub
- `--team` — Linear team name to pin as trackerConfig.linear.team (a key or id resolves to the name only when LINEAR_API_KEY lists it)
- `--tracker` — Issue tracker: linear or github (default: existing tracker on --merge, otherwise detected: Linear with a key or Linear MCP server, else GitHub for a GitHub origin)
- `--trusted` — Register the repository as trusted (Codex project trust and proof secrets for its sessions)
- `--update-crons` — Update an existing pipeline job's prompt, gate and agent when they differ
- `--yes` — Apply .boss-project.json cron prompt and gate changes without asking

### `boss init apply <check-id> [flags]`

Apply one deterministic setup fix or report its required action

**Flags:**

- `--dir` — Repository directory (default: the working directory)
- `--json` — Emit the apply response as JSON matching apply_setup_check

### `boss init check [flags]`

Inspect Bossanova setup checks without changing anything

**Flags:**

- `--dir` — Repository directory to inspect (default: the working directory)
- `--json` — Emit setup checks as JSON matching the MCP list_setup_checks tool
- `--mark-reviewed` — Record the current setup checks as reviewed after printing the report

### `boss init decline <check-id> [flags]`

Decline a setup check recommendation or clear an existing decline

**Flags:**

- `--dir` — Repository directory (default: the working directory)
- `--reason` — Why this setup check is being declined (required unless --undo is set)
- `--undo` — Clear an existing decline for this setup check

### `boss init plugins [flags]`

Initialize bossd plugin settings in settings.json from a plugin directory

**Flags:**

- `--plugin-dir` — Directory containing plugin binaries (auto-detected if omitted)

```bash
boss init plugins
boss init plugins --plugin-dir ./plugins
```

### `boss skills`

Manage installed boss skills

### `boss skills check [flags]`

Check installed boss skills against this binary and checkout sources

**Flags:**

- `--agent` — Restrict to one agent: claude, codex, hermes, agy or grok (default: all on PATH)
- `--gate` — Fail only when installed skills drift from checkout source for paths not edited by this branch
- `--heal` — With gate, repair unedited lossless or behind drift from authenticated default-branch bytes

### `boss skills install [flags]`

Install or refresh boss skills (fresh-installs missing trees); --force reinstalls even when current

**Flags:**

- `--agent` — Restrict to one agent: claude, codex, hermes, agy or grok (default: all on PATH)
- `--force` — Reinstall (Extract) unconditionally, even when current
- `--set-aside` — Preserve installed drift in skill-backups before reinstalling (implies force)

### `boss skills sync [flags]`

Refresh installed boss skills from the selected checkout or embedded payload (update-only, no prompt)

**Flags:**

- `--agent` — Restrict to one agent: claude, codex, hermes, agy or grok (default: all on PATH)
