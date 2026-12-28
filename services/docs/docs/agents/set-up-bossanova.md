---
title: Set up Bossanova for someone
description: For an agent that was asked to install Bossanova or prepare a project. What to run, what to leave to the person, and how to check that it works.
---

People: copy this to your agent.

```text
Set up Bossanova on this computer and for this project.
Read https://docs.bossanova.dev/agents/set-up-bossanova.md and follow it.
```

Agents: go through the steps in order. Say what you are about to change before you do it.

## 1. Look at what is there {#look}

```bash
uname -s
command -v boss brew git gh tmux claude codex agy grok
boss version
boss daemon status
```

- On a Mac with a screen, suggest [the Mac app](/install/mac). It brings everything with it, and the person needs no terminal. Stop here if they want that.
- If `boss` is there and the service runs, go on with step 4.

## 2. Install {#install}

```bash
brew install bossanova-dev/tap/bossanova
brew install gh tmux
```

Without Homebrew on Linux, use [the script](/install/linux). On Windows, everything goes [into WSL](/install/windows).

## 3. Start the service {#service}

```bash
boss daemon install
boss daemon doctor
```

The doctor lists what is missing and how to fix it. Fix what you can and run it again.

:::warning
On a computer that already runs Bossanova, a restart of the service interrupts it. Don't run `boss daemon restart` or `boss upgrade` there without asking, and never start a second `bossd`.
:::

## 4. Add the project {#project}

```bash
cd <the-project>
boss repo add
boss init check
```

`boss init check` changes nothing. It lists what could be better, each with an id. For the ones that can be fixed without a decision:

```bash
boss init apply <check-id>
```

Ask about the rest. If the person doesn't want something, remember it for them, so nobody asks again:

```bash
boss init decline <check-id> --reason "We don't use a tracker"
```

If the [`boss-init` skill](/skills) is installed, use it. It does all of this.

## 5. A setup command {#setup}

Every session gets a fresh copy of the project, without `node_modules` or other files that Git ignores. Find out what the project needs before its tests run, and suggest it:

```bash
boss repo update <repo-id> --setup-script "pnpm install"
```

[Setup commands](/guides/setup-scripts) has examples.

## 6. Leave these to the person {#person}

| What                                                                  | Why                                                                                                         |
| --------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------- |
| `gh auth login`, and signing in to `claude`, `codex`, `agy` or `grok` | It opens a browser, and it is their account                                                                 |
| `boss login`                                                          | Only for the phone, the browser and other computers. Not needed otherwise                                   |
| Writing down the recovery phrase                                      | You should never see it                                                                                     |
| `boss settings --skip-permissions`                                    | The agent then runs commands without asking. Explain [what that means](/reference/security-and-permissions) |
| Trusting a repository, automatic merges, scheduled jobs               | They let things happen without anyone looking                                                               |

## 7. Check that it works {#check}

```bash
boss new --repo <the-project> --prompt "Say in one sentence what this project does. Change nothing." --json
boss chat wait <chat-id> --timeout 5m
boss archive <session-id>
```

If you get a sentence back, you are done. Tell the person how to go on: `boss` opens the terminal app, and [Quick start](/quick-start) shows the rest.
