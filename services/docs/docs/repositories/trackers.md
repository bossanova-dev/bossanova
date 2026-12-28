---
title: Linear, GitHub Issues and Sentry
description: Start sessions from tickets and errors, and keep the ticket up to date while agents work.
---

Connect the place where your work is written down, and you can start a session from it. The agent gets the text, and you don't have to copy anything.

## Linear {#linear}

1. In Linear, open **Settings**, **Security & access**, and create a personal API key.
2. Give it to Bossanova:

   <CommandTabs
   app="In the web app: **Settings**, **Repositories**, your project, **Linear API key**."
   cli="boss init --linear-key-stdin < key.txt"
   />

3. Start a session and choose **Linear ticket**.

The session shows the ticket's number, with a link. The pull request mentions the ticket, so Linear can follow it.

Each project has its own key, so they can belong to different Linear workspaces.

## GitHub Issues {#github}

Issues work with the [ticket skills](/guides/software-factory), which plan and build tickets for you. Choose GitHub as the tracker when you set those up:

```bash
boss init --tracker github --github-repo acme/storefront
```

For a single issue, start a session and paste its link. The agent reads it with the GitHub CLI.

## Sentry {#sentry}

1. In Sentry, create an auth token that can read issues and organizations.
2. In [the web app](https://app.bossanova.dev), open **Settings**, **Repositories**, your project. Enter the token as **Sentry API key**, and your organization's short name.
3. Start a session and choose **Sentry issue**.

You see the open errors of the last 14 days, the newest first. The agent gets the error, the most important lines of its stack trace, how many people it hit, and the environment and release.

## Where keys are kept {#keys}

Keys are stored on your computer in its keychain. They are given to the agents of that project and to nobody else. When you type a key in the web app, it is encrypted for your computer first. [Privacy](/reference/privacy).

## Another tracker {#other}

Paste the ticket's text or a link in the first message. If your tracker has an MCP server, [add it to your agent](/guides/mcp#other-servers) and it can read and update tickets itself.

## Fix a link {#link}

Bossanova finds the ticket in the session's name or its branch, such as `ENG-42`. If it picked the wrong one, set it yourself:

<CommandTabs
chat="this session is about ENG-42"
cli="boss session set-tracker <session-id> ENG-42"
mcp="update_session"
/>
