---
title: Files and folders
description: Where Bossanova keeps its settings, database, logs, worktrees and secrets on macOS and Linux.
---

| What                             | macOS                                                   | Linux                                  |
| -------------------------------- | ------------------------------------------------------- | -------------------------------------- |
| [Settings](/reference/settings)  | `~/Library/Application Support/bossanova/settings.json` | `~/.config/bossanova/settings.json`    |
| Sessions, chats and projects     | `~/Library/Application Support/bossanova/bossd.db`      | `~/.config/bossanova/bossd.db`         |
| The address of the service       | `~/Library/Application Support/bossanova/bossd.sock`    | `~/.config/bossanova/bossd.sock`       |
| The service itself               | `~/Library/LaunchAgents/com.bossanova.bossd.plist`      | `~/.config/systemd/user/bossd.service` |
| [Worktrees](/concepts/worktrees) | `~/.bossanova/worktrees`                                | the same                               |
| [Logs](/guides/logging)          | `~/.local/state/bossanova/logs`                         | the same                               |
| Logs of agents                   | `~/.bossanova/agent-logs`                               | the same                               |
| Crashes of the service           | `~/Library/Logs/bossanova/bossd.stderr.log`             | `journalctl --user -u bossd`           |
| Logins and keys                  | The Keychain                                            | The keyring, or an encrypted file      |

`boss env --json` shows the ones that are in use.

## In your repository {#repository}

| File                    | What it is for                                     |
| ----------------------- | -------------------------------------------------- |
| `.boss-project.json`    | [The setup of the project](/guides/project-config) |
| `.boss-skills.json`     | [Settings for the skills](/skills/config)          |
| `.claude/skills/boss-…` | [Your own extensions](/skills/extensions)          |

All of them are optional, and you commit them like code.

## The skills {#skills}

| Agent       | Folder                    |
| ----------- | ------------------------- |
| Claude Code | `~/.claude/skills`        |
| Codex       | `~/.codex/skills`         |
| Antigravity | `~/.gemini/config/skills` |
| Grok        | `~/.grok/skills`          |
| Hermes      | `~/.hermes/skills`        |

Bossanova's own start with `boss`.

## Make a backup {#backup}

Stop the service first, so the database is complete:

```bash
boss daemon stop
```

Then copy the folder with the settings and the database, and start it again with `boss daemon start`. Agents in open chats carry on while it is stopped.

Logins aren't in that folder. On a new computer you sign in again. Your code is safe once it is pushed.

To delete everything, see [Uninstall](/help/uninstall).
