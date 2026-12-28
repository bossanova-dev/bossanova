---
title: Logs
description: Find out what Bossanova and your agents did, with boss tail.
slug: /guides/logging
---

When something doesn't work, the log usually says why.

```bash
boss tail
```

That shows the last ten lines of the background service. To see more, or only the errors:

```bash
boss tail -n 200
boss tail -n 2000 --level error
boss tail -f
```

`-f` keeps going and shows new lines as they come.

:::note
`-n` counts lines before they are filtered. `boss tail --level error` looks at only ten lines and may show nothing. Give it a large `-n`.
:::

It reads the logs of the computer you are on. For another one, run it there: `ssh workstation boss tail`.

## What an agent did {#agent-logs}

The log of the service doesn't include what the agents wrote. Give the ID of a chat to see that:

```bash
boss chats <session-id>
boss tail <chat-id> -f
```

To see both together, in order of time:

```bash
boss tail bossd <chat-id>
```

For how long it took and how much it used, see [`boss cost`](/agents/cost).

## Which logs there are {#sources}

| Name             | What is in it                                                 |
| ---------------- | ------------------------------------------------------------- |
| `bossd`          | The background service. This is what you get if you name none |
| `boss`           | The terminal app and the `boss` command                       |
| `bosso`          | The server, only if you run your own                          |
| The ID of a chat | What that agent wrote                                         |

`--all` shows the first three together.

## Filter {#filter}

| Option             | Shows only                                   |
| ------------------ | -------------------------------------------- |
| `--level error`    | This level: `debug`, `info`, `warn`, `error` |
| `--repo <repo-id>` | One project                                  |
| `--plugin repair`  | One plugin                                   |

`--json` gives you one JSON object for each line. This counts errors by plugin:

```bash
boss tail -n 20000 --json \
  | jq -r 'select(.level == "error") | .plugin // "core"' | sort | uniq -c
```

## Where they are {#files}

| What                             | Where                                       |
| -------------------------------- | ------------------------------------------- |
| The service and the terminal app | `~/.local/state/bossanova/logs`             |
| Agents                           | `~/.bossanova/agent-logs`                   |
| Crashes on a Mac                 | `~/Library/Logs/bossanova/bossd.stderr.log` |
| Crashes on Linux                 | `journalctl --user -u bossd`                |

The service and the terminal app each keep about the newest 100 MB. If you need something for longer, save it:

```bash
boss tail --all -n 20000 --json > bossanova-logs.ndjson
```

Logs can hold names of branches, paths and messages of errors. Read through them before you send them to somebody.
