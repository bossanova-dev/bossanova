---
title: Install on Linux
description: Install the Bossanova terminal app on Linux with Homebrew or a script, set up the background service, or build it from source.
---

On Linux you get the terminal app, the `boss` command and the background service. Ready-made builds are for Intel and AMD processors (x86_64). For ARM, [build it yourself](#source).

## Before you start {#before}

Install these with your package manager:

- `git` and `tmux`
- the [GitHub CLI](https://github.com/cli/cli#installation), then run `gh auth login`
- at least one agent, signed in: [Claude Code](https://claude.ai/download), [Codex](https://help.openai.com/en/articles/11096431-openai-codex-cli-getting-started), [Antigravity](https://antigravity.google/docs/getting-started?tab=cli) or [Grok](https://x.ai/cli)

## Install {#install}

<Tabs groupId="linux-install">
<TabItem value="brew" label="Homebrew">

```bash
brew install bossanova-dev/tap/bossanova
boss daemon install
```

The second command sets up the background service with systemd, so it starts when you log in.

</TabItem>
<TabItem value="script" label="Script">

```bash
curl -fsSL https://bossanova.dev/install.sh | sh
```

The script downloads the newest release, checks it against its checksum and sets up the service. It installs to `~/.local/bin` if that folder exists and is on your `PATH`, and otherwise to `/usr/local/bin` with `sudo`.

It stops if `claude` or `gh` is missing. If you use another agent, install with Homebrew.

</TabItem>
</Tabs>

## Check it and open it {#check}

```bash
boss daemon doctor
boss
```

The doctor names anything that is missing. `boss` opens the [terminal app](/apps/terminal).

## Keep it running after you log out {#linger}

systemd stops your services when your last session ends. On a server, or any machine you reach over SSH, turn that off once:

```bash
sudo loginctl enable-linger "$USER"
```

[Run Bossanova on a server](/computers/server) covers the rest.

## Without systemd {#no-systemd}

In a container, or on a distribution without systemd, `boss daemon install` has nothing to install into. Run the service yourself under whatever keeps programs alive for you:

```bash
bossd
```

## Build from source {#source}

You need git, Go and [Homebrew](https://brew.sh). `make deps` installs the other tools.

```bash
git clone https://github.com/bossanova-dev/bossanova.git
cd bossanova
make deps
make build plugins
```

The programs are in `bin/`. Put them on your `PATH`, then run `boss daemon install`.

## Use it from your phone or browser {#sign-in}

```bash
boss login
```

It shows a code and a link. Open the link on any device and approve the code. Then see [the web app](/install/browser) and [the iPhone app](/install/iphone).
