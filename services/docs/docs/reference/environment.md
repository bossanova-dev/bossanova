---
title: Environment variables
description: The variables that Bossanova reads, those it sets for agents and scripts, and how to set one for the background service.
---

## In sessions {#session}

Every agent in a session has these, and so does each script it runs. A script can use them to find out where it is.

| Variable                                         | What it holds                                                                    |
| ------------------------------------------------ | -------------------------------------------------------------------------------- |
| `BOSS_SESSION_ID`                                | The session                                                                      |
| `BOSS_AGENT_SESSION_ID`                          | The chat                                                                         |
| `BOSS_REPO_ID`                                   | The project                                                                      |
| `BOSS_AGENT`                                     | The agent, such as `claude`                                                      |
| `BOSS_WORKTREE`                                  | The folder of the session                                                        |
| `BOSS_SOCKET`                                    | The address of the service on this computer                                      |
| `BOSS_SETTINGS_PATH`                             | The settings file                                                                |
| `BOSS_BIN`, `BOSS_MCP_BIN`                       | Where `boss` and its MCP server are                                              |
| `BOSS_UNATTENDED`                                | `true` when nobody is watching. `BOSS_CRON` is the older name for the same thing |
| `BOSS_CRON_JOB_ID`, `BOSS_CRON_NAME`             | The scheduled job, if one started the session                                    |
| `LINEAR_API_KEY`, `SENTRY_API_KEY`, `SENTRY_ORG` | The keys you saved for the project                                               |

`boss env` prints them, and what the agent can do with them.

Others are only set where they are used: [setup commands](/guides/setup-scripts#variables), [gates of scheduled jobs](/guides/cron-jobs#gate-command) and [gates of triggers](/guides/inbound-triggers#gate).

## For the service {#service}

The background service doesn't read the setup of your shell. This is how to give it a variable.

<Tabs groupId="os">
<TabItem value="macos" label="macOS">

```bash
launchctl setenv BOSSD_ORCHESTRATOR_URL ""
boss daemon restart
```

This lasts until you restart the Mac.

</TabItem>
<TabItem value="linux" label="Linux">

```bash
systemctl --user edit bossd
```

```ini
[Service]
Environment="BOSSD_ORCHESTRATOR_URL="
```

```bash
boss daemon restart
```

</TabItem>
</Tabs>

| Variable                 | What it does                                                    |
| ------------------------ | --------------------------------------------------------------- |
| `BOSSD_ORCHESTRATOR_URL` | Our server. Empty means that this computer never connects       |
| `BOSSD_DAEMON_ID`        | The ID of this computer. A new value makes it a new computer    |
| `BOSSD_USER_JWT`         | A token for a server other than ours                            |
| `BOSS_KEYRING_BACKEND`   | Where secrets are saved: `keychain`, `secret-service` or `file` |

## For `boss` {#boss}

| Variable                         | What it does                                               |
| -------------------------------- | ---------------------------------------------------------- |
| `BOSS_SETTINGS_PATH`             | Uses another [settings file](/reference/settings#profiles) |
| `BOSS_SOCKET`                    | Talks to the service at this address                       |
| `BOSS_CLOUD_URL`                 | Signs in to another server                                 |
| `BOSS_CLOUD_TOKEN`               | A token for that server                                    |
| `BOSS_WORKOS_CLIENT_ID`          | The sign-in of that server                                 |
| `BOSS_REPORT_URL`                | Sends bug reports somewhere else                           |
| `BOSS_SKIP_SKILLS`               | Doesn't ask whether to install the skills                  |
| `BOSS_NO_AUTO_DAEMON_INSTALL`    | Doesn't set up the service by itself on a Mac              |
| `BOSS_DAEMON_SKIP_STALE_WARNING` | Doesn't warn when the service is older than `boss`         |
| `BOSS_DAEMON_SKIP_LAUNCHCTL`     | Leaves `launchctl` alone when it installs the service      |

Your login is only ever sent to our own servers. For any other address you have to give a token.

Any value turns on the last four, also `0`.

## Folders {#folders}

| Variable          | What it does                                                      |
| ----------------- | ----------------------------------------------------------------- |
| `XDG_CONFIG_HOME` | Where the settings are on Linux. Normally `~/.config`             |
| `XDG_STATE_HOME`  | Where the logs are, on Linux and macOS. Normally `~/.local/state` |
| `HERMES_HOME`     | Where [Hermes](/guides/hermes) is. Normally `~/.hermes`           |
