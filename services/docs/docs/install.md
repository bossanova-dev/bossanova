---
title: Install Bossanova
description: Pick the right way to install Bossanova on a Mac, Linux, Windows, iPhone, Apple Watch or a server.
---

You install Bossanova on the computer where your agents will work. Then you can reach it from anything else you own.

| You have                               | Install                                                 | Agents run here              |
| -------------------------------------- | ------------------------------------------------------- | ---------------------------- |
| A Mac with macOS 26 or later           | [The Mac app](/install/mac)                             | Yes                          |
| An older Mac, or you like the terminal | [The terminal app](/install/mac#terminal)               | Yes                          |
| Linux on an Intel or AMD processor     | [The terminal app](/install/linux)                      | Yes                          |
| Linux on an ARM processor              | [Build it yourself](/install/linux#source)              | Yes                          |
| Windows                                | [WSL, or the browser](/install/windows)                 | With WSL                     |
| A server or a cloud machine            | [The terminal app, without a screen](/computers/server) | Yes                          |
| An iPhone or Apple Watch               | [The iPhone app](/install/iphone)                       | No, it steers your computers |
| Any browser                            | [The web app](/install/browser)                         | No, it steers your computers |

The computer that runs agents has to stay on and awake while they work. If yours sleeps a lot, think about [a server](/computers/server).

## What you need {#prerequisites}

- **A coding agent and an account for it.** Claude Code, Codex, Antigravity, Grok, or [any agent that speaks ACP](/agents/more-agents). The Mac app installs one for you.
- **A GitHub account** and the [GitHub CLI](https://cli.github.com), so agents can open pull requests. The Mac app sets this up when you first need it.
- **A project.** The Mac app can start an empty one. In the terminal, use a folder with git set up and a remote on GitHub.

You don't need a Bossanova account for one computer. You need one to use the phone, the browser or [more than one computer](/guides/remote-daemons).

## Check that it works {#verify}

In the Mac app, open **Settings**, then **Computers**. **Status**, under **This Mac**, should say **Running**. In a terminal:

```bash
boss daemon doctor
```

It checks the background service, your agents and their sign-ins, and says how to fix what is missing.
