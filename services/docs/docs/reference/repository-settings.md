---
title: Project settings
description: Every setting of a project, what it does, its default, and its name in the apps, the terminal and for agents.
---

Open **Settings**, **Repositories** and choose the project.

<Screenshot src="repository-settings" alt="The settings of a project" />

They belong to the project on one computer. If you have it on two, set both, or [keep them in a file](/guides/project-config).

<CommandTabs
chat="show me the settings of storefront"
cli={`boss repo show <repo-id>
boss repo update <repo-id> --merge-strategy squash`}
mcp="update_repo"
mcpArgs={`{
  "id": "<repo-id>",
  "merge_strategy": "squash"
}`}
/>

## Pull requests {#pull-requests}

| In the app                      | What it does                                                    | At first | `boss repo update`        | For agents                     |
| ------------------------------- | --------------------------------------------------------------- | -------- | ------------------------- | ------------------------------ |
| **Merge strategy**              | `merge`, `rebase` or `squash`                                   | `merge`  | `--merge-strategy`        | `merge_strategy`               |
| **Repair automatically**        | [Fixes](/sessions/repair) failed checks, conflicts and comments | On       | `--auto-repair`           | `can_auto_repair`              |
| **Mark ready when checks pass** | Ends the draft. It doesn't merge                                | Off      | `--auto-merge`            | `can_auto_merge`               |
| **Merge Dependabot updates**    | Merges them when their checks pass                              | On       | `--auto-merge-dependabot` | `can_auto_merge_dependabot`    |
| **Keep branches current**       | Rebases open branches when the main branch moves                | Off      | `--keep-branches-current` | `should_keep_branches_current` |

To turn one off in the terminal, put `no-` in front: `--no-auto-repair`.

## Cleaning up {#archive}

| In the app                              | What it does                        | At first            | `boss repo update`    | For agents                               |
| --------------------------------------- | ----------------------------------- | ------------------- | --------------------- | ---------------------------------------- |
| **Archive the session**                 | After its pull request was merged   | On                  |                       |                                          |
| **Delete its branches**                 | On your computer, after a merge     | Off                 | `--delete-branches`   |                                          |
| **Archive after a closed pull request** | If it was closed without a merge    | On for new projects | `--archive-closed-pr` | `should_archive_sessions_after_pr_close` |
| **Archive idle sessions**               | If nothing has happened for a while | On for new projects | `--archive-idle`      | `should_archive_idle_sessions`           |

Bossanova never archives a session that has [work which exists nowhere else](/concepts/worktrees#ask).

## New sessions {#sessions}

| In the app                | What it does                                   | At first                 | `boss repo update`    | For agents              |
| ------------------------- | ---------------------------------------------- | ------------------------ | --------------------- | ----------------------- |
| **Setup command**         | [Gets a new copy ready](/guides/setup-scripts) | What Bossanova suggested | `--setup-script`      | `setup_script`          |
| **Serve command**         | [Starts your app](/sessions/services)          | None                     | `--serve-script`      |                         |
| **Copy private settings** | Copies `.env` files into the new session       | Off                      | `--copy-env-files`    | `should_copy_env_files` |
| Folder for the copies     | Somewhere else than the other projects         | The computer's           | `--worktree-base-dir` | `worktree_base_dir`     |

## Agents and access {#agents}

| In the app                                  | What it does                                                                                      | At first          | `boss repo update`    | For agents                     |
| ------------------------------------------- | ------------------------------------------------------------------------------------------------- | ----------------- | --------------------- | ------------------------------ |
| **Trusted repository**                      | Lets agents use [the project's own tools and settings](/reference/security-and-permissions#trust) | Off               | `--trusted`           |                                |
| **Rotate accounts**                         | [Changes the account](/guides/account-rotation) when one runs out                                 | On                |                       |                                |
| **Default subagent pool**                   | [The accounts](/agents/pools) for helpers                                                         | None              | `--subagent-pool`     | `default_subagent_pool`        |
| **Linear API key**                          | For [your tickets](/repositories/trackers)                                                        | None              | `--tracker-key-stdin` | `linear_api_key`               |
| **Sentry API key**, **Sentry organization** | For your errors                                                                                   | None              |                       | `sentry_api_key`, `sentry_org` |
| **Organization**                            | [The team](/guides/organizations#repositories) it belongs to                                      | Your personal one |                       |                                |

`--tracker-key-stdin` takes the name of the key too. It is for projects with [several Linear teams](/skills/config#teams).

Trust can only be given on the computer itself.

## Name and place {#name}

```bash
boss repo update <repo-id> --name Storefront
boss repo update <repo-id> --path ~/code/storefront
```

Use `--path` after you have moved the folder. If it has a new address on GitHub, add `--refresh-origin`.
