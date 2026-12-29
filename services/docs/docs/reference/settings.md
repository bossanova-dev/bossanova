---
title: Settings file
description: Every field of settings.json, with its default. Most of them are in the apps too.
slug: /reference/settings
---

You can change most settings in the apps. This page is for the rest, and for setting up computers with a script.

| System | The file                                                |
| ------ | ------------------------------------------------------- |
| macOS  | `~/Library/Application Support/bossanova/settings.json` |
| Linux  | `~/.config/bossanova/settings.json`                     |

If a field is missing, its default counts. The file itself may be missing too. After you have changed it by hand, run `boss daemon restart`.

```json
{
  "worktree_base_dir": "/Users/sam/worktrees",
  "default_agent": "claude",
  "daemon_name": "Studio",
  "repair": { "max_concurrent_repairs": 2 }
}
```

Many fields have a command, which also checks the value:

<CommandTabs
chat="make Codex the default agent"
cli={`boss settings
boss settings --default-agent codex`}
mcp="update_settings"
mcpArgs={`{ "default_agent": "codex" }`}
api="ProxyGetDaemonSettings"
/>

## General {#general}

| Field                   | Default                  | What it does                                                                              |
| ----------------------- | ------------------------ | ----------------------------------------------------------------------------------------- |
| `worktree_base_dir`     | `~/.bossanova/worktrees` | Where sessions get their copy of a project                                                |
| `default_agent`         | `claude`                 | The agent for a new session                                                               |
| `daemon_name`           | The computer's own name  | How this computer is called in the apps                                                   |
| `poll_interval_seconds` | `120`                    | How often to ask GitHub about pull requests                                               |
| `notifications_enabled` | On                       | Whether the terminal app notifies you when an agent asks something                        |
| `display_open_ports`    | `false`                  | Shows the ports that a session has open in the terminal app                               |
| `home_group_by`         | `status`                 | How the terminal app groups sessions: `status`, `machine`, `none`, `parent`, `repository` |
| `home_sub_sessions`     | `nested`                 | Sessions started by a session: `nested`, `flat`, `hidden`                                 |
| `skills_declined`       | `false`                  | Stops asking whether to install [the skills](/skills)                                     |

## What the cloud may do {#cloud-control}

When you use the web app or your phone, commands reach this computer through our server. This limits them. You can only change it on the computer itself.

| `cloud_control` | From afar you can                                                                                      |
| --------------- | ------------------------------------------------------------------------------------------------------ |
| `full`          | See everything and work with it. The default                                                           |
| `read-only`     | See everything, but change nothing and type nothing                                                    |
| `private`       | See which sessions there are. Chats and notes stay here. An approved device can still watch a terminal |

```bash
boss settings --cloud-control read-only
boss settings --cloud-control-repo acme/storefront=private
boss settings --cloud-control-owner github.com/acme=read-only
```

A project can be stricter than the computer or less strict. `default` removes a choice. In the apps, this is **Cloud access** in the settings of the computer.

`encryption_required` is on. This computer then only listens to [devices you approved](/computers/devices). If you turn it off with `boss settings --no-encryption-required`, our server can read what this computer sends. You only need that to use the API without an approved device.

## Plugins {#plugins}

Bossanova finds [its plugins](/plugins) by itself, so you only need this to change one.

```json
{
  "plugins": [
    {
      "name": "claude",
      "path": "/opt/homebrew/libexec/plugins/bossd-plugin-claude",
      "enabled": true,
      "config": { "dangerously_skip_permissions": "true" }
    }
  ],
  "experimental_plugins": ["opencode"]
}
```

`experimental_plugins` turns on plugins that aren't finished yet. For those, `enabled` has no effect.

All values under `config` are text, so write `"true"` with quotes.

| Agent                                         | Key                                        | What it does                                                                                                             |
| --------------------------------------------- | ------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------ |
| All except Codex                              | `dangerously_skip_permissions`             | The agent never asks before it does something. Read [Permissions](/reference/security-and-permissions#permissions) first |
| Codex                                         | `dangerously_bypass_approvals_and_sandbox` | The same for Codex. It also turns off its sandbox                                                                        |
| Codex                                         | `sandbox`                                  | `read-only`, `workspace-write` or `danger-full-access`                                                                   |
| Codex                                         | `approval`                                 | `on-request` or `never`                                                                                                  |
| Antigravity                                   | `mode`                                     | `accept-edits`, `auto` or `plan`                                                                                         |
| Grok                                          | `permission_mode`                          | `default`, `acceptEdits`, `auto` or `plan`                                                                               |
| Agents you added                              | `mode`                                     | The mode a chat starts in, in the agent's own words                                                                      |
| All                                           | `model`                                    | The model, if a session doesn't name one                                                                                 |
| Claude Code, Codex, Grok and agents you added | `effort`                                   | How hard it thinks, if a session doesn't say                                                                             |

## Repair {#repair}

Settings for [automatic repair](/sessions/repair), under `repair`.

| Field                           | Default       | What it does                                              |
| ------------------------------- | ------------- | --------------------------------------------------------- |
| `max_concurrent_repairs`        | `3`           | How many repairs run at a time on this computer           |
| `cooldown_minutes`              | `1`           | The wait between two tries on a session                   |
| `idle_repair_threshold_minutes` | `5`           | How long the agent has to be quiet before repair steps in |
| `sweep_interval_minutes`        | `1`           | How often to look for work                                |
| `poll_interval_seconds`         | `5`           | How often to look at a repair that is running             |
| `skills.repair`                 | `boss-repair` | The skill it uses                                         |

## Accounts {#managed_accounts}

Settings for [several accounts](/guides/account-rotation), under `managed_accounts`. Older files call it `rotation`.

| Field                              | Default | What it does                                                                                                                  |
| ---------------------------------- | ------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `enabled`                          | `true`  | Bossanova chooses the account and changes it when one runs out. If `false`, agents use the login of your terminal             |
| `auto_rotate_chats`                | `true`  | Also change the account of open chats                                                                                         |
| `auto_rotate_chats_per_repo`       |         | The same for single projects, by ID                                                                                           |
| `chat_rotate_min_interval_minutes` | `10`    | The shortest time between two changes in a chat                                                                               |
| `proactive_rotation_enabled`       | `false` | Change before an account runs out                                                                                             |
| `proactive_5h_threshold_percent`   | `90`    | From this usage on, an account isn't chosen for new work                                                                      |
| `proactive_sweep_interval_seconds` | `300`   | How often to look at the usage                                                                                                |
| `usage_staleness_window_minutes`   | `30`    | How old a number may be to still count                                                                                        |
| `failover_proxy_enabled`           | `true`  | Change a Claude account in the middle of a chat, through [a small server on this computer](/reference/privacy#failover-proxy) |
| `failover_proxy_port`              | `44127` | The port of that server. Each user of a computer needs their own                                                              |
| `proxy_drain_timeout_seconds`      | `15`    | How long a restart waits for an answer that is on its way                                                                     |
| `auto_resume_dropped_runs`         | `true`  | Try a scheduled run again if it broke off                                                                                     |
| `auto_resume_orphans`              | `false` | Go on with runs that a restart interrupted                                                                                    |

## What's left of a week {#plan_left}

When to ask whether [planned tickets should use up a weekly limit](/guides/account-rotation#left), under `plan_left`.

| Field             | Default | What it does                                                  |
| ----------------- | ------- | ------------------------------------------------------------- |
| `offer`           | `true`  | Ask at all                                                    |
| `keep_percent`    | `15`    | How much of the week stays for you                            |
| `start_hours`     | `12`    | How long before the limit starts again to ask                 |
| `max_waiting_prs` | `10`    | Start nothing while more pull requests than this wait for you |

## Notes {#notes}

Under `notes`. Old [notes](/guides/notes) are removed when a new one is written.

| Field            | Default | What it does                                        |
| ---------------- | ------- | --------------------------------------------------- |
| `retention_days` | `180`   | Delete notes that are older. `0` keeps them forever |
| `max_per_repo`   | `10000` | Keep only the newest. `0` keeps all                 |

## Terminals {#terminals}

Each chat runs in a terminal of its own, in tmux. Bossanova closes those that nobody uses, to save memory. The chat stays, and its terminal opens again when you do.

| Field                                                | Default | What it does                                                                         |
| ---------------------------------------------------- | ------- | ------------------------------------------------------------------------------------ |
| `tmux_idle_reap.enabled`                             | `true`  | Close terminals that nobody uses                                                     |
| `tmux_idle_reap.idle_threshold_seconds`              | `28800` | How long nothing has to happen. Eight hours                                          |
| `tmux_idle_reap.finished_grace_seconds`              | `180`   | How long to wait after an agent has finished                                         |
| `tmux_idle_reap.terminal_grace_seconds`              | `30`    | How long to wait after a plain terminal has finished                                 |
| `tmux_delivery.session_start_ready_deadline_seconds` | `45`    | How long a new agent may take to start. Raise it if sessions fail on a slow computer |
| `tmux_delivery.send_ready_deadline_seconds`          | `5`     | How long to wait before a message is typed. At most `20`                             |
| `tmux_reaper.enabled`                                | `false` | Also close terminals that belong to no chat                                          |
| `tmux_reaper.dry_run`                                | `true`  | Only write into the log what it would close                                          |
| `tmux_reaper.reap_unstamped`                         | `false` | Include terminals that Bossanova may not have opened                                 |
| `tmux_reaper.grace_period_seconds`                   | `600`   | How old such a terminal has to be                                                    |
| `tmux_reaper.sweep_interval_seconds`                 | `60`    | How often to look                                                                    |

A session tries twice to start its agent, so one that can't start gives up after about 94 seconds at the default of 45.

## Stuck agents {#stall_detection}

Bossanova warns you when an agent says that it is working but nothing happens.

| Field                                    | Default | What it does                       |
| ---------------------------------------- | ------- | ---------------------------------- |
| `stall_detection.awaiting_model_minutes` | `5`     | How long it may wait for the model |
| `stall_detection.executing_tool_minutes` | `45`    | How long a command may run         |

## Start of the service {#daemon}

| Field                     | Default                       | What it does                                                              |
| ------------------------- | ----------------------------- | ------------------------------------------------------------------------- |
| `daemon_path_extra`       | `[]`                          | More folders where the service looks for programs                         |
| `login_shell`             | Your shell                    | The shell that starts agents. Filled in by itself                         |
| `daemon_supervision_mode` | `launch-agent`                | On a Mac with [several users](/computers/server#unattended): `unattended` |
| `app_data_dir`            | [See Files](/reference/files) | Where the database is                                                     |
| `socket_path`             | In that folder                | The address of the service on this computer                               |

### If a program isn't found {#daemon-path}

The service doesn't read the setup of your shell. So it may not find `node` or `claude` although your terminal does. Add the folder:

```json
{
  "daemon_path_extra": ["~/.asdf/shims", "/opt/custom/bin"]
}
```

Give full paths, or start with `~/`. Then run `boss daemon restart`. `boss daemon doctor` shows where the service looks.

### Pass variables to agents {#child_env}

Agents and plugins only get the variables they usually need: those of your shell and language, of proxies and certificates, of GitHub and of their own provider. To pass more, name them:

```json
{
  "child_env_passthrough": ["CUSTOM_API_KEY", "MY_PROVIDER_*"]
}
```

The values have to be set where the service is started, not in this file.

## Agents that start agents {#subagent_dispatch_grant}

Skills such as `boss-review` start several helpers. Claude Code and others tell their model not to do that unless you asked. So Bossanova tells the agent that a skill which needs helpers may start them.

`subagent_dispatch_grant` is normally `always`. With `unattended`, only runs without you get this.

## Your own storage for review pages {#proof_upload-fields}

Normally [review pages](/sessions/review-pages) are stored with us, encrypted. To keep them in your own Cloudflare R2 bucket, fill in `proof_upload`, and set `publishConfig.proof` in the project's [`.boss-skills.json`](/skills/config).

| Field             | What it is                                                      |
| ----------------- | --------------------------------------------------------------- |
| `account_id`      | Your Cloudflare account                                         |
| `bucket`          | The name of the bucket                                          |
| `public_base_url` | The address where it can be read, starting with `https://`      |
| `pages_enabled`   | `false` uploads the pictures but not the pages. Normally `true` |

The first three are required. Save the key with `boss proof set-secret`. The pages quote your code, so put a login in front of the address.

## GitHub {#github_pacing}

GitHub limits how much you can ask. Bossanova stays well below that, because your own tools use the same limit.

| Field                                     | Default | At most |
| ----------------------------------------- | ------- | ------- |
| `github_pacing.core_points_per_minute`    | `300`   | `900`   |
| `github_pacing.graphql_points_per_minute` | `600`   | `2000`  |

## Statistics and crash reports {#telemetry}

Both are off. [Privacy](/reference/privacy#telemetry) says what they send.

| Field                                   | What it does                                  |
| --------------------------------------- | --------------------------------------------- |
| `event_tracing_enabled`                 | Sends what you use in `boss`                  |
| `error_tracking_enabled`                | Sends crashes of `boss` and the service       |
| `posthog_project_token`, `posthog_host` | Sends the statistics to a PostHog of your own |

## Two setups on one computer {#profiles}

`BOSS_SETTINGS_PATH` selects another settings file. With a data folder of its own in that file, it is a second Bossanova that knows nothing of the first.

```json
{
  "app_data_dir": "/Users/sam/bossanova-test/data",
  "socket_path": "/Users/sam/bossanova-test/bossd.sock"
}
```

```bash
export BOSS_SETTINGS_PATH=/Users/sam/bossanova-test/settings.json
boss
```

If `BOSS_SOCKET` is set in your shell, remove it, or `boss` still talks to the first one.
