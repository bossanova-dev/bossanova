---
title: Hermes Agent
description: Let Hermes Agent start, watch and merge your Bossanova sessions.
slug: /guides/hermes
---

[Hermes Agent](https://github.com/NousResearch/hermes-agent) can run your sessions for you. You tell it what you want, and it uses Bossanova to do it.

## Set it up {#install}

```bash
boss daemon install
boss hermes install
```

The second command adds a plugin to Hermes, tells it where your Bossanova is and installs [the skills](/skills). Start a new session in Hermes and check:

```text
/bossanova status
```

Then ask for something:

- "List my sessions."
- "Start a session in storefront that fixes the search."
- "What is that session waiting for?"

Hermes has every [MCP tool](/reference/mcp) of Bossanova, each with `bossanova_` in front of its name.

## Keep it up to date {#update}

After an update of Bossanova, look whether the plugin is still current:

```bash
boss hermes status
```

If it says `stale`, run `boss hermes install` again.

## Options {#options}

| Option                         | What it does                                           |
| ------------------------------ | ------------------------------------------------------ |
| `--dry-run`                    | Shows what it would do                                 |
| `--hermes-home ~/.hermes-work` | Installs into another Hermes profile                   |
| `--settings`, `--socket`       | Uses another Bossanova on this computer                |
| `--no-enable`                  | Installs the plugin without turning it on              |
| `--force`                      | Replaces a plugin of the same name that it didn't make |

To turn it off, run `hermes plugins disable bossanova`.

## Several users on one computer {#users}

Each user runs both commands for themselves, and gets their own sessions and settings. Give each one a different `failover_proxy_port` in [the settings](/reference/settings). If you also use the MCP server over HTTP, give each a different `boss mcp install --port`.

If nobody is in front of the Mac, see [Several people on one Mac](/computers/server#unattended).
