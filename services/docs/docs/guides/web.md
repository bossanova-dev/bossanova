---
title: The web app
description: Use Bossanova from any browser at app.bossanova.dev. What it does, its addresses, and what it needs.
---

[app.bossanova.dev](https://app.bossanova.dev) is Bossanova in a browser. It looks and works like the Mac app. Use it on Windows, on Linux, on Android, or on a computer that isn't yours. [Set it up](/install/browser) first if you haven't.

It works with sessions on your own computers, so those have to be on. Sessions on a computer that is off aren't listed. A line above the list names the computer and says when it was last seen.

## What is where {#layout}

- **Sessions** is the first page. [Organize sessions](/sessions/organize) covers its filters, views and boards.
- **A session** has a **Review page**, its **Chats**, a **Terminal** and a details panel.
- **Trash** has the sessions you archived.
- **Settings** has your own settings first, then those of each organization.

Press **⌘K** or **Ctrl K** for the command menu, and **?** for [the shortcuts](/reference/shortcuts#web).

## On a phone {#phone}

Open the sidebar with the menu button. You see one thing at a time, and the back arrow goes up one level. On an iPhone, [the app](/apps/iphone) does more.

## Addresses {#addresses}

Every page has its own address, so you can bookmark it or send it to someone in your organization.

| Address                                | Opens                                                         |
| -------------------------------------- | ------------------------------------------------------------- |
| `/sessions`                            | All sessions                                                  |
| `/sessions?view=needs`                 | What needs you                                                |
| `/sessions/new`                        | A new session                                                 |
| `/sessions/<id>`                       | One session                                                   |
| `/sessions/<id>/proof`                 | Its review page                                               |
| `/sessions/<id>/chats/<chat>`          | One chat                                                      |
| `/sessions/<id>/chats/<chat>/terminal` | The chat's terminal                                           |
| `/review/<owner>/<repo>/<number>`      | The session for a pull request, or the pull request on GitHub |
| `/trash`                               | Archived sessions                                             |
| `/settings/…`                          | Your settings                                                 |

## API tokens {#tokens}

Create personal tokens in **Settings**, **Security & access**, for [the hosted MCP server](/guides/mcp#hosted) and [the API](/reference/api). Choose **Read-only**, **Full access** or **Custom**, and an expiry date if you want one. You see the token once, so copy it right away. You can have 50 at a time.

## Work without it {#local}

Bossanova works without the web app and without an account. To make sure a computer never connects to Bossanova Cloud, start its service with `BOSSD_ORCHESTRATOR_URL` set to an empty value. [Environment variables](/reference/environment) explains how.
