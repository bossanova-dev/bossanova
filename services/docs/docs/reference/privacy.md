---
title: Privacy
description: What stays on your computer, what reaches our server, what we can read, and how to send nothing at all.
slug: /reference/privacy
---

- **Without an account, nothing reaches us** but [crash reports from the apps](#apps), which you can turn off.
- **With an account,** your chats, terminals, prompts and titles are encrypted on your computer. Only your approved devices can read them.
- **Your code isn't uploaded.** Pieces of it are in chats and review pages, which are encrypted.
- **Agents talk to their own provider.** Claude Code talks to Anthropic and Codex to OpenAI, directly from your computer.

[Our security page](https://bossanova.dev/security) has the long version, and [the privacy policy](https://bossanova.dev/privacy) the legal one.

## What we can read {#what}

This counts for a computer that is signed in.

|                                                                                           | Can we read it? |
| ----------------------------------------------------------------------------------------- | --------------- |
| Chats, terminals and what you type                                                        | No              |
| Titles, prompts and paths of sessions                                                     | No              |
| Questions an agent asks you                                                               | No              |
| Notes and the prompts of scheduled jobs                                                   | No              |
| Titles, links and states of tickets                                                       | No              |
| Keys of agent accounts                                                                    | No              |
| Names and addresses of your repositories, also private ones                               | Yes             |
| Names of branches, numbers of pull requests, ticket keys such as `ACME-12`                | Yes             |
| The state of a session, times and counts                                                  | Yes             |
| Names of labels, computers, jobs and their schedules                                      | Yes             |
| Short messages about errors. They can contain a path                                      | Yes             |
| What a setup command prints while a session starts                                        | Yes             |
| Some of what you type into forms in the web app, such as a repository's commands and keys | Yes             |

We need the ones we can read to show you the right list and to bring GitHub events to the right computer.

### When that is different {#exceptions}

- **You turn off encryption** for a computer. It is on unless you do.
- **You approve our hosted MCP server** as a device. It then reads what you ask it to read.
- **A webhook sends full content.** Then [titles and branch names](/guides/webhooks#content) go through us unencrypted. In an organization, an owner can turn this on for shared sessions. A computer that is set to `read-only` or `private` doesn't take part.

## In a team {#team}

Members of [your organization](/guides/organizations) see the notes of its projects. If an owner has turned on sharing, they also see your sessions and terminals there.

## Review pages {#review-pages}

[Review pages](/sessions/review-pages) are stored with us, encrypted, until the pull request is closed or 90 days have passed. The key is part of the link, and the link is in the pull request. So whoever can read the pull request can open the page, if your organization's settings allow it.

The link also passes through our server, together with a short summary that can quote a line of code. We don't save the key. To keep the pages away from us, an owner can run `boss proof hosting off`, or you can use [your own storage](/reference/settings#proof_upload-fields).

## The apps {#apps}

- **The iPhone app and the Mac app** send a report when they crash or freeze, also without an account: where in our code, what the system says went wrong, the model of the device and the versions. Text in quotes, addresses and file paths are taken out first. It has no content and no name. Turn it off under **Settings**, **Preferences**, **Send crash reports**.
- **The web app** uses no analytics apart from Cloudflare's count of page loads. A cookie remembers how you first found us.

### The terminal app and the service {#telemetry}

They send neither statistics nor crash reports, unless you turn that on in [the settings](/reference/settings#telemetry).

## Our server {#server}

It records in PostHog that you signed up, paid or used a cloud feature, together with your account. Errors of the server go to Sentry. You can't turn these off.

You sign in through WorkOS, which gives us your email address and an ID. Payments go through Stripe.

## Bug reports {#bug-reports}

A bug report is only sent when you send it. In the terminal app, press **Ctrl+G**. It contains your text, the version and the system. You choose whether to add the list of sessions and the last 200 lines of the logs. Have a look at them first, because they can contain paths and commands.

## Who else is involved {#others}

Your computer talks to these directly, not through us:

| Who                        | What for                                                            |
| -------------------------- | ------------------------------------------------------------------- |
| The provider of each agent | Everything the agent reads and writes                               |
| GitHub                     | Pull requests and checks, with your login. Also to look for updates |
| Linear, Sentry             | Tickets and errors, if you connected them                           |

If you connected [the GitHub App](/guides/organizations#github), GitHub tells our server about events, and we pass them on.

### The small server on your computer {#failover-proxy}

If you added several Claude accounts, Claude Code reaches Anthropic through a small server that runs on your own computer. When an account runs out, it changes to the next one without a break. It sees all requests, writes none of them down, and nobody else can reach it.

You will notice two harmless things. Claude Code says **API Usage Billing** although your subscription is used, and an address you set yourself in `ANTHROPIC_BASE_URL` has no effect. If you need your own address, for a company gateway for example, turn the server off with `"failover_proxy_enabled": false` under [`managed_accounts`](/reference/settings#managed_accounts).

### Other providers for Claude Code {#third-party-upstreams}

You can add [an account of another company](/guides/account-rotation) that offers a model for Claude Code, such as DeepSeek or Z.ai. Sessions on that account send everything there: prompts, files the agent reads, and results. Their terms count, and some of them store data in other countries. Don't use one for a project whose code may not go there.

Nothing goes to such a company unless you add the account and choose it.

## How long things are kept {#retention}

| Where                              | How long                                                                      |
| ---------------------------------- | ----------------------------------------------------------------------------- |
| On your computer                   | Until you delete it. Notes are kept for [180 days](/reference/settings#notes) |
| The list of sessions on our server | Until the computer disconnects                                                |
| Review pages                       | Until the pull request is closed, at most 90 days                             |
| History of webhooks                | 30 days                                                                       |
| Bug reports                        | Until you delete your account                                                 |

## Send nothing {#off}

`boss logout` is enough for the computer. In the Mac app, also turn off **Send crash reports** under **Settings**, **Preferences**. To make sure that a computer never connects, even if somebody signs in, set [`BOSSD_ORCHESTRATOR_URL`](/reference/environment#service) to an empty value. Everything on that computer still works.

## Delete your account {#delete}

Open **Settings**, **Profile** and choose **Delete account**. It is gone at once, with your devices, tokens, jobs, triggers, webhooks and review pages. A plan ends without a refund, and organizations where you are alone are deleted.

What stays: your code and sessions on your own computers, payment records at Stripe, statistics that were already recorded, and a scrambled form of your ID, so that an old computer can't bring the account back.
