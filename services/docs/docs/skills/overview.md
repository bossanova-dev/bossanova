---
title: Skills
description: Ready-made instructions that teach your agents to plan, build, review and finish work the same way every time.
slug: /skills
---

A skill is a set of instructions that an agent loads when it needs them. Bossanova brings its own, so your agent knows how to plan a ticket, how to review a branch and how to finish a pull request. They work in any repository.

## Install them {#install}

In the Mac app, choose **Install** when it offers the skills. In a terminal:

```bash
boss skills install
```

They go to every agent you have: Claude Code, Codex, Antigravity, Grok and Hermes. After an update of Bossanova, run it again, or `boss skills check` to see whether you need to. Skills you changed yourself are only replaced with `--force`.

## Use one {#use}

Write its name in a chat:

> /boss-review

In Codex, use a dollar sign: `$boss-review`. You can also just say what you want, such as "review this branch". The agent then picks the skill itself.

| Skill           | What it does                                                                  |
| --------------- | ----------------------------------------------------------------------------- |
| `boss-init`     | Looks at your project and this computer, and helps you set up what is missing |
| `boss-plan`     | Turns a ticket into a plan                                                    |
| `boss-build`    | Builds a planned ticket and opens a pull request that is ready for review     |
| `boss-review`   | Reviews the branch, and only reports what it could confirm in the code        |
| `boss-verify`   | Checks an open pull request, and merges it if you allowed that                |
| `boss-repair`   | Fixes conflicts, failed checks and comments from a review                     |
| `boss-finalize` | Makes sure that everything is committed and pushed                            |
| `boss-epic`     | Works through a parent ticket with everything below it                        |
| `boss-release`  | Brings merged work to staging and production, with a step you write           |
| `boss-retro`    | Looks at what went wrong lately and files tickets                             |
| `boss`          | Teaches the agent to use Bossanova itself                                     |

`boss-review`, `boss-repair` and `boss-finalize` work right away. `boss-plan`, `boss-build` and `boss-epic` need to know [your ticket system](/skills/config#tracker).

## Run them by themselves {#factory}

Together they take a ticket all the way to a merged pull request. See [From ticket to merged pull request](/guides/software-factory).

## A second opinion {#second-model}

If you have more than one agent, `boss-review` asks another one as well: Codex when Claude did the work, and the other way round. Two models rarely miss the same thing. You can [turn it off](/skills/config#review).

## Change how they work {#change}

- [Skill settings](/skills/config) are in a file in your repository: your tracker, your commands, which models to use.
- [Extensions](/skills/extensions) add a step of your own.

Don't edit the skills themselves. The next update would replace your changes.

Your own skills keep working next to these. Bossanova only touches those whose names start with `boss`.
