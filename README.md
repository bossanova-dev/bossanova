# <img src="https://bossanova.dev/logo.png" height="25" width="25" /> bossanova

<p>
  <a href="https://github.com/bossanova-dev/bossanova/releases"><img src="https://img.shields.io/github/v/release/bossanova-dev/bossanova" alt="Latest release"></a>
  <a href="#license"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="License: MIT"></a>
</p>

Bossanova is an orchestrator for Claude Code and Codex.

Orchestrate agents across multiple machines in isolated workspaces. Send messages between chat sessions across different providers. Repair CI and respond to reviews automatically. Run scheduled tasks. Control remote agent sessions from the web.

## Installation

### Prerequisites

- [Claude Code](https://claude.ai/download) or
  [OpenAI Codex](https://help.openai.com/en/articles/11096431-openai-codex-cli-getting-started)
  CLI.
- [GitHub CLI](https://cli.github.com/): required for PR operations.

### Via Homebrew (recommended)

```bash
brew install bossanova-dev/tap/bossanova
```

### Manual installation via curl

```bash
curl -fsSL https://bossanova.dev/install.sh | sh
```

The curl installer downloads the latest GitHub Release binaries for macOS and
Linux.

### Open the TUI

```bash
boss
```

See the docs for [installation](https://docs.bossanova.dev/install),
[quick start](https://docs.bossanova.dev/quick-start), and
[CLI reference](https://docs.bossanova.dev/reference/cli-reference).

- [Automation troubleshooting](docs/ops/automation-troubleshooting.md) covers common
  auto-repair and auto-merge failures, including GitHub workflow permission
  errors.

## Getting Started

Start with one command:

```bash
boss
```

From there, the terminal UI (TUI) handles the core workflow:

- [Open the dashboard](#open-the-dashboard)
- [Add a repository](#add-a-repository)
- [Configure repo settings](#configure-repo-settings)
- [Start a session](#start-a-session)
- [Chat with the agent](#chat-with-the-agent)
- [Watch PR and CI state](#watch-pr-and-ci-state)
- [Set up scheduled jobs](#set-up-scheduled-jobs)
- [Archive finished work](#archive-finished-work)
- [Clean up old chats](#clean-up-old-chats)
- [Sign in to Bossanova Cloud](#sign-in-to-bossanova-cloud)

### Open the dashboard

The home screen shows active sessions across your repositories, grouped around
the pull requests and human decisions that need attention.

<img src="https://bossanova.dev/screenshots/tour/gifs/boss-open-dashboard.gif" alt="opening the Bossanova dashboard" width="900">

### Add a repository

Press `s` to open Settings, then `r` to open the repository list, and `a` to
add a local checkout (or clone from a URL) once. After that, Bossanova can
create isolated worktrees for future sessions in that repository.

<img src="https://bossanova.dev/screenshots/tour/gifs/boss-add-repo.gif" alt="adding a repository in the Bossanova TUI" width="900">

### Configure repo settings

Confirm the setup command, merge strategy, and automation toggles before
starting serious work in the repository.

<img src="https://bossanova.dev/screenshots/tour/gifs/boss-repo-settings.gif" alt="configuring repository settings in the Bossanova TUI" width="900">

### Start a session

Press `n` from the home screen.

Pick the repository, choose the agent runner, describe the work, and let
Bossanova create the branch and worktree for the session.

<img src="https://bossanova.dev/screenshots/tour/gifs/boss-new-session.gif" alt="starting a new coding-agent session in the Bossanova TUI" width="900">

### Chat with the agent

Open a session and attach to the agent chat.

Bossanova keeps the terminal focused on the active conversation while the daemon
tracks lifecycle state in the background.

<img src="https://bossanova.dev/screenshots/tour/gifs/boss-chat.gif" alt="chatting with an AI coding agent in Bossanova" width="900">

### Watch PR and CI state

Return to the home screen to see whether work is still running, waiting for
review, blocked on CI, or ready to merge.

<img src="https://bossanova.dev/screenshots/tour/gifs/boss-pr-status.gif" alt="watching pull request and CI status in Bossanova" width="900">

### Set up scheduled jobs

Press `s` to open Settings, then `c` to open the scheduled sessions view and
create recurring agent work.

Use scheduled jobs for chores that should happen on a cadence: dependency
checks, weekly cleanup, release prep, or any repeated coding task that starts
from the same prompt.

<img src="https://bossanova.dev/screenshots/tour/gifs/boss-cron.gif" alt="setting up a Bossanova scheduled job" width="900">

### Archive finished work

Select a completed session, then press `a` from the session view (beside the
merge action).

Archiving removes the local worktree while keeping the branch and pull request
history intact.

<img src="https://bossanova.dev/screenshots/tour/gifs/boss-archive.gif" alt="archiving a completed Bossanova session" width="900">

### Clean up old chats

Press `s` to open Settings, then `t` to open Trash, where you can review
archived chats and permanently delete the ones you no longer need.

Archiving keeps completed work out of the active dashboard; Trash gives you the
final cleanup step when a branch, PR, or chat history is no longer useful.

<img src="https://bossanova.dev/screenshots/tour/gifs/boss-trash.gif" alt="deleting old archived chats from Bossanova Trash" width="900">

### Sign in to Bossanova Cloud

Sign in from the TUI when you want browser access to the same local sessions.

Bossanova Cloud lets you manage coding sessions remotely from the web and manage
boss sessions on multiple machines in one place. Sessions are securely streamed
to the browser so you can work from anywhere.

Use up to two machines per organization from your browser and phone for free.
Cloud is for more machines, or a team.
[Compare the plans](https://bossanova.dev/pricing).

<img src="https://bossanova.dev/screenshots/tour/gifs/boss-cloud-sign-in.gif" alt="signing in to Bossanova Cloud from the TUI" width="900">

## Control via agents & CLI

Bossanova is fully scriptable. Beyond the TUI, you can drive every core operation
— sessions, repositories, CI status, and scheduled jobs — from the `boss` CLI or
from any AI agent through the built-in **MCP server**. You can even create a
session non-interactively (`boss new --detach`), follow a running chat, send it a
follow-up message, and read back its final result — via `boss chat` or MCP.

```bash
make build-mcp     # build the MCP server (bin/mcp)
```

Point Claude Code or Claude Desktop at `bin/mcp` (the host spawns it over
stdio), or run `boss mcp install` to host it as an always-on local HTTP daemon.
The MCP server exposes 102 tools across 39 read-only, 47 mutating, and 16
`confirm`-gated destructive tools. See the [MCP guide](https://docs.bossanova.dev/guides/mcp)
for host wiring and the full tool catalog.

## What It Runs

- **`boss`**: the terminal UI for managing agent sessions.
- **`bossd`**: the local daemon that owns session lifecycle and git operations.
- **Agent plugins**: bundled Claude Code and Codex runners, plus automation
  plugins for repair, review, scheduled work, and integrations.
- **Boss Cloud**: optional browser access to the same local sessions, with
  real-time GitHub updates for conflicts, code review comments, and failing
  checks.

Read more in [How It Works](https://docs.bossanova.dev/how-it-works),
[Plugins](https://docs.bossanova.dev/plugins), and
[Security and Permissions](https://docs.bossanova.dev/reference/security-and-permissions).

## Build From Source

```bash
git clone https://github.com/bossanova-dev/bossanova.git
cd bossanova
make
```

> **Bazel unsupported in the public mirror.** The upstream repository builds and
> tests with Bazel, but the public mirror ships only a subset of modules, so its
> `go.work` does not resolve the Bazel workspace. Any `MODULE.bazel`/`BUILD` files
> present here are inert. Use the Makefile: `make test` automatically falls back to
> the native per-module Go test loop when Bazel is absent.

## Contributing

Issues and pull requests are welcome. Before opening a PR, run:

```bash
make lint
make test
```

## License

MIT. See [LICENSE](LICENSE).
