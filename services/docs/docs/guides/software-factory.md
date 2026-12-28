---
title: From ticket to merged pull request
description: Label a ticket, and let agents plan it, build it, check it and merge it. You decide what may be merged without you.
slug: /guides/software-factory
---

You put a label on a ticket. An agent writes a plan, a second one builds it, a third one checks the result, and the pull request is merged or waits for you. We call this the software factory. Bossanova itself is built this way.

It works with Linear and with GitHub Issues. Nothing is merged without you until you allow it.

## How a ticket moves {#stages}

```mermaid
flowchart LR
    A[You add agent-plan] --> B[Plan]
    B -->|agent-build| C[Build and review]
    C --> D[Pull request]
    D --> E[Verify]
    E -->|passed| F[Merged]
    E -->|a problem| G[Repair]
    G --> D
    E -->|needs you| H[Waits for you]
```

| Step        | What the agent does                                                                     | Skill          |
| ----------- | --------------------------------------------------------------------------------------- | -------------- |
| **Plan**    | Reads the ticket, writes a plan and attaches it. A small, clear ticket goes straight on | `boss-plan`    |
| **Build**   | Builds the plan in its own worktree, reviews its own work and opens the pull request    | `boss-build`   |
| **Verify**  | Checks the newest commit, then merges it, sends it back or asks you                     | `boss-verify`  |
| **Repair**  | Fixes failed checks, conflicts and what verify found. It stops after five tries         | `boss-repair`  |
| **Release** | Brings merged work to staging and production. You have to add this one                  | `boss-release` |
| **Retro**   | Looks at what went wrong and files tickets so it doesn't happen again                   | `boss-retro`   |

Each step is a [scheduled job](/guides/cron-jobs) that looks for work first. If there is none, no agent starts and it costs nothing.

## Set it up {#setup}

You need a project in Bossanova, Claude Code or Codex, Node.js, and the [GitHub CLI](https://cli.github.com) signed in.

Go to your project in a terminal and run:

```bash
boss init
```

It asks a few questions: which tracker you use, your Linear key, which team, whether it may create missing labels, and which jobs to start. Every step can be repeated, so run it again if you stop halfway.

At the end it writes `.boss-skills.json`. Commit that file and merge it, because the agents read it from your main branch.

The plan, build and verify jobs start turned on. If you add a trusted project in the app, Bossanova creates the same three by itself. You find them under **Settings**, **Scheduler**.

<details>
<summary>Set it up without questions</summary>

For GitHub Issues:

```bash
boss init --tracker github --register --create-labels --cron plan,build,verify,retro
```

For Linear, with your key in `LINEAR_API_KEY`:

```bash
boss init --register --store-env-keys --create-labels --cron plan,build,verify,retro
```

</details>

### Labels and states {#labels}

|                       | Linear                       | GitHub Issues                     |
| --------------------- | ---------------------------- | --------------------------------- |
| Waiting for a plan    | **Backlog** and `agent-plan` | `boss:unplanned` and `agent-plan` |
| Ready to build        | **Todo** and `agent-build`   | `boss:todo` and `agent-build`     |
| Someone has to decide | `needs-human`                | `needs-human`                     |

`boss init` can create the labels. If your team uses other names, it writes yours into [the settings](/skills/config).

## Your first ticket {#first}

1. Pick something small and describe what should be different afterwards.
2. Give it the label `agent-plan`.
3. Within about 15 minutes a session appears in your list. To go faster, open the job under **Settings**, **Scheduler** and choose **Run now**.

A ticket that depends on another one waits until the other is merged.

## Verify {#verify}

Verify looks at one commit at a time. It checks that the tests passed, that the pull request can be merged and that a review took place. Then an agent reads the change. It writes its answer on the commit, where you see it on GitHub among the checks:

| `boss/verify` says | Meaning                                                |
| ------------------ | ------------------------------------------------------ |
| `verifying…`       | It is looking                                          |
| `waiting: …`       | It is waiting for something, such as your tests        |
| `verified`         | This commit is fine                                    |
| `defect: …`        | It found a problem. Repair takes over                  |
| `needs human: …`   | You have to decide, and it says why                    |
| `cannot assess: …` | It couldn't read something it needs. It will try again |

Only the commit that was checked gets merged. A new push has to be checked again.

## When it needs you {#approve}

The pull request shows up under [**Needs you**](/guides/human-tasks) with the reason, and the ticket gets the label `needs-human`. Look at [the review page](/sessions/review-pages), then:

- **To merge it**, choose **Merge** in the app, or run `boss pr approve 128`. That counts for this commit only.
- **To have something changed**, write to the agent in the session.
- **To merge in spite of a finding**, run `boss pr accept 128 <finding-id> --reason "…"`. It files a ticket so that nobody forgets.
- **To keep small remarks for later**, run `boss pr follow-up 128 --all`. It makes tickets of them.

Taking the label off the ticket isn't enough. An approval by a teammate on GitHub also counts.

`boss pr sign-offs` lists everything that waits for you.

## Let it merge by itself {#merge}

At first every pull request waits for you. When you trust it, write down what may be merged without you in `.boss-skills.json`:

```json
{
  "verifyDefaults": {
    "merge": {
      "auto": [{ "level": "high" }]
    }
  }
}
```

`high` means that verify is confident and nothing in the change asks for a person. You can be more exact:

| Rule                                               | What it lets through                      |
| -------------------------------------------------- | ----------------------------------------- |
| `{ "area": "ui", "proof": "tests" }`               | Changes to the interface that tests cover |
| `{ "area": "ui", "proof": "recording" }`           | Changes to the interface with a recording |
| `{ "area": "api-contract", "change": "additive" }` | Additions to an API that break nothing    |

And you can say what must always wait:

```json
{
  "verifyDefaults": {
    "alwaysReview": {
      "Billing": ["services/billing/**"]
    }
  }
}
```

The rules count once they are on your main branch, so a pull request can't change its own. More of them are under [Skill settings](/skills/config#verify).

## Choose the tickets {#filter}

By default every ticket with the right label is taken. This leaves some out:

```json
{
  "trackerConfig": {
    "linear": {
      "selection": {
        "labels": { "include": ["automation"], "exclude": ["sensitive"] },
        "projects": { "include": ["Platform"] },
        "assignees": { "include": ["me"] }
      }
    }
  }
}
```

There is `creators` as well. If a label or a person doesn't exist, nothing is taken.

## More than one computer {#computers}

Every computer that has the jobs works on tickets, and a ticket is only taken once. For verify, choose one computer that looks after pull requests without a session. On the others, add `--local-sessions-only` to its gate, so they only look after their own.

[A project file](/guides/project-config) keeps the jobs the same everywhere.

## A whole group of tickets {#epic}

Give `boss-epic` a parent ticket. It works out the order, builds what it can side by side, and merges one after the other.

> /boss-epic ACME-120

## Let it learn {#retro}

When something unexpected happens, the agents write a [note](/guides/notes). Retro reads these every week, together with what you corrected. What happened more than once becomes a ticket with a suggestion for a lasting fix. It then goes through the factory like any other.

To see what it would file without doing it, write `/boss-retro --dry-run` in a session.

## Pause it {#pause}

Turn off the jobs under **Settings**, **Scheduler**, or:

```bash
boss cron ls
boss cron disable <cron-id>
```

Running `boss init` again doesn't turn them back on. Turn off verify first if you only want to stop the merges.

## If nothing happens {#stuck}

- **The job says it skipped.** Its gate found no work. Check the label and the state of the ticket, and that `needs-human` isn't on it.
- **The job is turned off after the setup.** Something was missing when it was created, usually Node.js or `gh`. [The log](/guides/logging) names it. Fix it and turn the job on.
- **The verify job always says it skipped.** That is normal. It does its work inside the sessions of the pull requests.
- **Everything waits for you although you allowed it.** An older setup may have `"**"` under `alwaysHumanPaths`. Remove that line.

To add your own checks or a release step, see [Extend the skills](/skills/extensions).
