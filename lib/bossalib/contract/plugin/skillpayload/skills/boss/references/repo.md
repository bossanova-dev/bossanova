<!-- GENERATED from the boss CLI by `make gen-skill` — do not edit by hand. Index: ../SKILL.md -->

## Repository Management

### `boss project`

Work with the committed project config file (.boss-project.json)

### `boss project apply [flags]`

Converge this daemon onto .boss-project.json

**Flags:**

- `--allow-branch` — Apply from a checkout that is not on the repo's default branch
- `--cloud` — Also converge your cloud triggers and the organization's session webhooks (needs boss login)
- `--dir` — Checkout whose top-level .boss-project.json is applied (default: .)
- `--dry-run` — Print the plan and write nothing
- `--json` — Print the plan and the apply result as JSON
- `--org` — Organization id for --cloud (default: cloud.organization, else the repository's organization, else your only one)
- `--prune` — Delete managed crons (and, with --cloud, triggers and webhooks) the file dropped instead of disabling them
- `--rotate-secrets` — With --cloud, rotate the signing secrets of the project's HTTP triggers and webhooks
- `--yes` — Apply changes that need confirmation without asking

### `boss project diff [flags]`

Show what applying .boss-project.json would change on this daemon

**Flags:**

- `--cloud` — Also plan your cloud triggers and the organization's session webhooks (needs boss login)
- `--dir` — Checkout whose top-level .boss-project.json is read (default: .)
- `--exit-code` — Exit 1 when the plan is not converged, 2 on error
- `--json` — Print the plan as JSON
- `--org` — Organization id for --cloud (default: cloud.organization, else the repository's organization, else your only one)

### `boss project export [flags]`

Print this checkout's boss setup as a project config file

Reads the local daemon's registration of this checkout (repository settings, cron jobs and the daemon's own identity) and prints it as a canonical `.boss-project.json`. Pipeline cron jobs export symbolically (their stage, no prompt or gate), so the same job on two machines exports identically. With `--cloud` it also reads your inbound triggers on this repository and the organization's session webhooks. Secrets are never written: a repository credential that is set appears only as a reference to a `BOSS_*` environment variable. Warnings go to stderr, so stdout can be piped. `--write` writes the file to the main checkout and refuses to replace an existing one without `--force`.

**Flags:**

- `--cloud` — Include cloud triggers and session webhooks (needs boss login)
- `--dir` — Checkout to export (any worktree of the repository) (default: .)
- `--force` — With --write, overwrite an existing file
- `--org` — Organization id for --cloud (default: the repository's organization, else your only one)
- `--project` — Project slug (default: the existing file's, else the repository name)
- `--write` — Write the file to the main checkout instead of printing it

```bash
boss project export
boss project export --cloud --write
```

### `boss repo`

Manage repositories

### `boss repo add [path]`

Register a repository (opens the add wizard; with a path, starts from that checkout)

```bash
boss repo add
boss repo add ~/code/app
```

### `boss repo factory <repo-id> [flags]`

Show a repository's factory stages and defaults

**Flags:**

- `--json` — Print repository factory stages and defaults as JSON

### `boss repo ls`

List registered repositories

```bash
boss repo ls
```

### `boss repo merge-order <repo-id> [flags]`

Show, or merge in, the order that needs the fewest rebases

Show the order in which a repository's pull requests that are ready to merge need the fewest rebases. bossd tries the merges in memory, so nothing is changed. Pull requests that conflict with nothing come first, then each stack, then the ones that change the same code. --run merges them all in that order in the background. One that cannot merge is skipped with whatever is stacked on it, and the rest go on; run the command again to follow it, and --stop ends it after the merge it is making. Local daemon only.

**Flags:**

- `--json` — Print the order as JSON
- `--run` — Merge everything that is ready, in this order, in the background
- `--stop` — End the run after the merge it is making

```bash
boss repo merge-order abc123
boss repo merge-order abc123 --run
```

### `boss repo remove <repo-id> [flags]`

Remove a registered repository

**Flags:**

- `--discard-files` — Remove even though it permanently deletes files that exist nowhere else

```bash
boss repo remove my-repo
```

### `boss repo show <repo-id> [flags]`

Show repository settings

**Flags:**

- `--json` — Print repository settings as JSON (secrets redacted)

### `boss repo update <repo-id> [flags]`

Update repository settings

**Flags:**

- `--archive-closed-pr` — Archive sessions 24 hours after their PR closes unmerged; orchestrators and sessions replied to in the last 30 days are kept
- `--archive-idle` — Archive sessions with no PR after 7 idle days; to keep a chat, mark it as an orchestrator or reply to it at least every 30 days
- `--auto-merge` — Enable auto-merge
- `--auto-merge-dependabot` — Enable auto-merge for Dependabot PRs
- `--auto-repair` — Enable automatic repair (failing checks, conflicts, review feedback)
- `--clear-tracker-key` — Remove the stored Linear API key of this name (repeatable)
- `--copy-env-files` — Copy .env files that are not in git into each new session
- `--delete-branches` — Enable deleting safe local branches after archiving
- `--keep-branches-current` — Enable proactively rebasing in-flight session branches when the base advances
- `--look-after-prs` — Look after your open pull requests that no session made: all, none, or the numbers of some, comma separated (this computer only)
- `--look-after-steps` — What is done for them, comma separated: fix (failing checks and conflicts, pushed to their branches), review, drafts (drafts too), teammates (review other people's, never push); replaces the current list
- `--merge-strategy` — Set merge strategy (merge, rebase, squash)
- `--name` — Set display name
- `--no-archive-closed-pr` — Keep sessions whose PR closed unmerged
- `--no-archive-idle` — Keep idle sessions that have no PR
- `--no-auto-merge` — Disable auto-merge
- `--no-auto-merge-dependabot` — Disable auto-merge for Dependabot PRs
- `--no-auto-repair` — Disable automatic repair
- `--no-copy-env-files` — Leave .env files out of new sessions
- `--no-delete-branches` — Disable deleting local branches after archiving
- `--no-keep-branches-current` — Disable proactively rebasing in-flight session branches when the base advances
- `--no-stack-same-code` — Only say so when two sessions change the same function
- `--path` — Move the repository to the checkout of the same origin at this path and repair its worktrees' links (~ and relative paths are expanded)
- `--refresh-origin` — Re-read the checkout's origin remote and store it as the repository's origin (after a rename or transfer)
- `--serve-script` — Set serve script (empty string to clear)
- `--setup-script` — Set setup script (empty string to clear)
- `--stack-same-code` — Stack an agent-started session on an older one that changes the same function (on by default; reviewed PRs stay where they are)
- `--subagent-pool` — Set the vendor pool new sessions of this repository send their subagents to when none is chosen (empty string or anthropic to clear)
- `--tracker-key-stdin` — Store the Linear API key read from stdin under this environment variable name, such as ISSUES_LINEAR_API_KEY; sessions and gates of the repository receive it
- `--trusted` — Trust this repository's own configuration: Codex project trust, Claude project configuration and the tools in its .mcp.json, and proof secrets for its sessions (--trusted=false revokes)
- `--worktree-base-dir` — Set the absolute directory new session worktrees are created under (applies to new sessions)

```bash
boss repo update my-repo --name "My Repo" --merge-strategy squash
boss repo update my-repo --auto-merge-dependabot
```
