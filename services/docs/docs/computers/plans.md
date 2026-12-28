---
title: Free and Cloud
description: What is free, what needs Bossanova Cloud, what counts as a seat, and how to start or cancel.
---

Bossanova is free on your own computers. Cloud is for more than two computers, and for teams. [The pricing page](https://bossanova.dev/pricing) has the price.

|                                                                     | Free              | Cloud           |
| ------------------------------------------------------------------- | ----------------- | --------------- |
| Mac app, terminal app, agents, reviews, repairs                     | Yes               | Yes             |
| Scheduled jobs and the [software factory](/guides/software-factory) | Yes               | Yes             |
| Your browser, your iPhone and your watch                            | For two computers | For all of them |
| Other computers [over SSH](/guides/remote-daemons#ssh)              | Yes               | Yes             |
| End-to-end encryption                                               | Yes               | Yes             |
| [Triggers](/guides/inbound-triggers) from GitHub and HTTP           |                   | Yes             |
| [Webhooks](/guides/webhooks) to Slack, Discord and your server      |                   | Yes             |
| The [GitHub App](/guides/organizations#github), for faster updates  |                   | Yes             |
| [Teams](/guides/organizations), shared sessions and shared notes    |                   | Yes             |
| [Synced agent accounts](/agents/synced-accounts)                    |                   | Yes             |

You pay the companies behind the agents yourself, with the plan you already have. Bossanova adds nothing to that.

## Do I need an account? {#account}

Not for one computer. The Mac app and the terminal app work without one. You need a free account for your browser, your phone and [hosted review pages](/sessions/review-pages).

## What is a seat? {#seats}

A seat is one person in your organization. Ten computers of one person are one seat. An invitation costs nothing until somebody accepts it. When people join or leave, the bill follows, and the difference is worked out to the day.

## Start Cloud {#start}

- **In the Mac app or the web app**, open **Settings**, your organization, then **Billing** and choose **Subscribe**.
- **In the terminal app**, press **u** on the home screen.

You can try it for 14 days. You need a card, and pay nothing if you cancel before the end.

## Change or cancel {#manage}

Only an owner can. In the Mac app or the web app, open **Settings**, your organization, **Billing** and choose **Manage**. Cards, invoices and cancelling are all there.

When Cloud ends, your sessions and your computers stay as they are. Triggers and webhooks stop.

## A third computer on the free plan {#third-computer}

It still works by itself, but you don't see it in the browser or on your phone. Start Cloud, or remove one of the others under **Settings**, **Computers**. In a terminal:

```bash
boss daemon remove old-laptop
```
