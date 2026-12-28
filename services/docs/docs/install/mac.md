---
title: Install on a Mac
description: Download the Bossanova Mac app and set it up without a terminal, or install the terminal version with Homebrew.
---

The Mac app has everything in it: the background service, the plugins and git. You don't need Xcode, Homebrew or a terminal. It needs macOS 26 or later, on Apple silicon or Intel.

## Install the app {#app}

1. [Download Bossanova](https://bossanova.dev/download). It is about 270 MB.
2. Open the zip, and drag **Bossanova** to your **Applications** folder.
3. Open it and click **Get Started**. If you already have a Bossanova account, click **Sign in** instead.

<Screenshot src="first-run-welcome" alt="The welcome screen: All your agents, side by side. A Get Started button, and a line that says no account is needed." />

## Choose an agent {#agent}

The app lists the agents it found and the ones it can install.

- **Set Up** installs the agent and then signs you in.
- **Sign In** means it is installed, and only needs your account. Your browser opens on the agent's own page. If it shows a code, the app has already copied it for you.

You need one agent to continue. Add more later in **Settings**, then **Agent accounts**.

| Agent       | What you need                        |
| ----------- | ------------------------------------ |
| Claude Code | A paid Claude plan                   |
| Codex       | A ChatGPT plan                       |
| Antigravity | A Google account. It has a free tier |
| Grok        | A Grok plan                          |

The app can't install Grok for you, so Grok is only in the list if you [installed it](/install/agents#terminal) before.

## Pick a project {#project}

- **A project from the list.** These are folders on your Mac where an agent has worked, or where you keep code.
- **Open a folder** finds any other folder.
- **Start something new** makes an empty project. Say what you want to build and an agent begins.
- **Get one from GitHub** downloads a repository. Paste its link, or type `owner/name`.

<Screenshot src="first-run-projects" alt="The Pick a project screen, with three folders, Start something new, Open a folder and Get one from GitHub." />

macOS asks for permission when a project is in Documents, Desktop or Downloads. Click **Allow**. If you clicked **Don't Allow**, turn it on in **System Settings**, **Privacy & Security**, **Files and Folders**.

A project can bring its own settings, and those can run programs on your Mac. When you see **Trust and Start**, go ahead only if you know where the project came from.

## Give it a first task {#task}

Write what you want, or use one of the suggestions, and click **Start**. Leave **Tell me when it needs me** on to get a notification when the agent has a question.

## Connect GitHub {#github}

Agents open pull requests as you. The app asks you to connect the first time one is needed, or click **Connect** on the card in the sidebar. You sign in on GitHub's own page.

## Use it on your other devices {#sign-in}

Open **Settings**, **Account**, and click **Sign In…**. Then [add your iPhone](/install/iphone), [open the web app](/install/browser) or [add another computer](/guides/remote-daemons). When the app offers a recovery phrase, take a minute and [write it down](/computers/devices#recovery).

## The terminal version {#terminal}

Prefer the keyboard, or have an older macOS? Install the terminal app and the `boss` command:

```bash
brew install bossanova-dev/tap/bossanova
brew install gh tmux
gh auth login
boss daemon install
```

Install an agent yourself too, and check that it starts: `claude`, `codex`, `agy` or `grok`. Then run `boss`.

You can have both. The Mac app and the terminal app use the same background service and show the same sessions.

## If something goes wrong {#trouble}

- **"Bossanova isn't answering on this Mac."** Click **Try Again**. If it stays, quit and reopen the app.
- **An agent says it isn't signed in.** Open **Settings**, **Agent accounts**, and choose **Sign in again** in its **⋯** menu.
- **Anything else:** [Troubleshooting](/help/troubleshooting).
