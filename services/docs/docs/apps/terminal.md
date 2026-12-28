---
title: The terminal app
description: Run and steer your agents from a terminal. The home screen, chats, starting work, schedules and settings, with the keys for each.
---

`boss` without anything else opens the terminal app. It shows the same sessions as the Mac app and uses the same background service, so you can go back and forth.

<TerminalDemo src="/img/terminal/home.cast" title="The home screen of the terminal app. Sessions that need you are at the top, with their pull request and what they need. A session is opened, closed again, and another one found with the search." />

The last line of each screen shows the keys you can press there. [All keys](/reference/shortcuts#terminal).

## Home {#home}

What needs you is at the top, and what is running is below. The right column says why: `⨯ failing`, `? question`, `? merge`. [What each one means](/reference/statuses).

| Key                   | What it does                                          |
| --------------------- | ----------------------------------------------------- |
| **↑ ↓** and **Enter** | Choose a session and open it                          |
| **n**                 | Start one                                             |
| **/**                 | Search                                                |
| **w**                 | Go through the pull requests that wait for you        |
| **s**                 | Settings, repositories, schedules, accounts and trash |
| **q**                 | Quit. Your agents carry on                            |

## Start a session {#new}

Press **n**, choose a repository and the kind of work, and give it a name.

<TerminalDemo src="/img/terminal/new-session.cast" title="Starting a session. A repository is chosen, then a new pull request, then the name of the session is typed." />

Faster, from anywhere:

```bash
boss new --repo storefront --prompt "Save the delivery address"
```

## Talk to an agent {#chat}

Open a session, choose a chat and press **Enter**. You are now in the agent's own program, for example Claude Code, and everything you type goes there.

**Ctrl X** takes you back. The agent carries on.

In a session you can also press **n** for a second chat, **t** for a terminal in its folder, **g** for the pull request, **m** to merge and **a** to archive.

## Go through what waits {#waiting}

**w** on the home screen shows the pull requests that wait for you, one after the other. **p** opens [the review page](/sessions/review-pages), **m** merges and **a** accepts. **o** changes the order.

## Schedules {#schedules}

Press **s**, then **c**. **n** makes a new one, **Space** turns one on or off and **r** runs it now.

<TerminalDemo src="/img/terminal/schedule.cast" title="Making a scheduled job. Settings and Cron jobs are opened, and a job called Update dependencies gets its instructions." />

[Scheduled jobs](/guides/cron-jobs) explains the rest.

## Settings {#settings}

**s** on the home screen opens them. **General** has the look of the list, notifications and the agents. **Security & access** says what your other devices may do here. **Trash** is where archived sessions are.

## Your terminal {#terminals}

- **Any terminal works**, if it has colors. It should be at least 80 characters wide.
- **Over SSH** you have two ways: `ssh workstation` and then `boss`, or `boss --host workstation` on your own computer. The second one also takes screenshots that you paste. See [Other computers](/guides/remote-daemons#ssh).
- **In tmux** it works too. Bossanova has its own tmux for the agents, so **Ctrl X** isn't tmux's.
- **If the screen is a mess** after a connection was cut, run `boss fix-terminal`.

## In scripts {#scripts}

Most commands have `--json`. [The command reference](/reference/cli) has all of them, and [Run other agents](/agents/run-other-agents) shows how to start an agent, wait for it and read its answer.
