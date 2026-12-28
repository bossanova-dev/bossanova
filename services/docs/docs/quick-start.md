---
title: Quick start
description: Install Bossanova, give an agent its first task, answer its question and merge the result.
toc_max_heading_level: 2
---

You need a computer that runs macOS or Linux, and an account with a coding agent: Claude Code, Codex, Antigravity or Grok. A free Google account is enough for Antigravity. Bossanova itself is free and needs no account.

<Tabs groupId="surface">
<TabItem value="mac" label="Mac app">

### 1. Open the app {#mac-install}

[Download Bossanova](https://bossanova.dev/download), open the zip and drag Bossanova to your Applications folder. Then open it and click **Get Started**.

### 2. Choose an agent {#mac-agent}

The app looks for agents you already have. If there are none, click **Set Up** beside one. Bossanova installs it and opens the agent's own sign-in page. One agent is enough.

<Screenshot src="first-run-agents" alt="The setup screen, Choose an agent to start with: Claude Code, Codex and Antigravity, each with a Set Up or Sign In button." />

### 3. Pick a project {#mac-project}

Choose a folder from the list, click **Open a folder** to find another, or click **Start something new** if you don't have a project yet.

### 4. Give it a task {#mac-task}

Say what you want in your own words, or start from a suggestion such as **Show me around**. Leave **Tell me when it needs me** on, and click **Start**.

<Screenshot src="first-run-task" alt="The setup screen, What should Claude Code do first? A task is written in the box and a Start button is below it." />

The agent works in its own copy of the project, so your files stay as they are.

### 5. Answer when it asks {#mac-answer}

The session moves to **Needs you** when the agent has a question. Open it, pick an answer or type your own, and it carries on.

<Screenshot src="question" alt="A session in the Mac app. Claude explains a coupon bug, then asks whether to change the API, or the API and the cart." kind="wide" />

### 6. Review and merge {#mac-merge}

When the agent changes code, it opens a pull request on GitHub. The app asks you to **Connect GitHub** the first time. Read what changed, then click **Merge**.

### 7. Start another {#mac-more}

This is where Bossanova pays off. Press <kbd>n</kbd> and give a second agent something else to do. Both work at once, and neither sees the other's half-finished files.

</TabItem>
<TabItem value="terminal" label="Terminal">

### 1. Install {#terminal-install}

You need [Homebrew](https://brew.sh), and at least one agent that already runs in your terminal, such as `claude` or `codex`.

```bash
brew install bossanova-dev/tap/bossanova
brew install gh tmux
gh auth login
boss daemon install
```

The last command sets up the background service that runs your agents. `boss daemon doctor` tells you whether everything is in place.

No Homebrew? See [Linux](/install/linux) for the script.

### 2. Add a project {#terminal-project}

```bash
cd ~/code/storefront
boss repo add
```

If you use Antigravity or Grok, also say that you [trust the project](/repositories/add#trust). They don't start without it. `boss repo ls` shows the ID:

```bash
boss repo update <repo-id> --trusted
```

### 3. Start an agent {#terminal-start}

```bash
boss new --repo storefront --prompt "Show me around this project. Don't change anything."
```

Bossanova makes a copy of the project, starts the agent in it and prints the session's id.

### 4. Watch and answer {#terminal-answer}

```bash
boss
```

This opens the terminal app. Use the arrow keys to pick the session and press <kbd>Enter</kbd> to talk to the agent. To leave the chat with the agent still running, press <kbd>Ctrl</kbd>+<kbd>X</kbd>.

### 5. Merge {#terminal-merge}

Ask for a change this time, and the agent opens a pull request.

```bash
boss new --repo storefront --prompt "Fix the typo on the checkout page"
boss ls
boss merge <session-id>
```

`boss ls` shows whether checks have passed. `boss merge` merges the pull request.

</TabItem>
</Tabs>

## Next

- [Start and steer sessions](/sessions/start): models, branches, issues and running many at once.
- [Get it on your phone](/install/iphone) or [in a browser](/install/browser), so you can answer from anywhere.
- [Add a setup script](/guides/setup-scripts), so each copy of your project is ready to run.
