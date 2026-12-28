---
title: Schedules
description: Start agents at set times, check first whether there is work, wake an existing chat, and see how each run went.
slug: /guides/cron-jobs
---

A schedule starts an agent at set times with a message you wrote. In the apps it is called the **Scheduler**. On the command line it is `boss cron`.

<CommandTabs
app="**Settings**, **Scheduler**, **New schedule**."
chat="every weekday at 7, update our packages in storefront and open a pull request"
cli={`boss cron add --name "daily-updates" --repo <repo-id> \\
  --schedule "0 7 * * 1-5" \\
  --prompt "Update our packages to their newest minor versions and run the tests."`}
mcp="create_cron_job"
mcpArgs={`{
  "name": "daily-updates",
  "repo_id": "<repo-id>",
  "schedule": "0 7 * * 1-5",
  "prompt": "Update our packages to their newest minor versions and run the tests.",
  "run_setup_command": true
}`}
/>

<Screenshot src="scheduler" alt="The Scheduler, with schedules in plain words, their next and last runs, and buttons to run or pause each." />

It runs on one computer, which has to be on and awake at that time.

Nobody is there to answer, so write a message that doesn't need answers. Say what to do if something is unclear.

## When {#when}

The apps let you pick a time. Under it is a line with the next run, so you can see whether you got it right. On the command line, use five fields or a word:

| Schedule                                   | Runs                              |
| ------------------------------------------ | --------------------------------- |
| `0 9 * * 1-5`                              | Weekdays at 9:00                  |
| `*/15 * * * *`                             | Every 15 minutes                  |
| `0 3 1 * *`                                | At 3:00 on the first of the month |
| `@hourly`, `@daily`, `@weekly`, `@monthly` | As they say                       |

Times are those of the computer, unless you choose a time zone such as `Europe/London`. When the clocks go forward, a time in the missing hour is skipped. When they go back, a time in the repeated hour runs twice.

## Check first whether there is work {#gate-command}

A **gate** is a small command that runs before the agent. If it says no, nothing starts and no tokens are used. That way a schedule can look every few minutes.

This one lets an agent start only when a pull request has the label `needs-triage`:

```bash
test -n "$(gh pr list --label needs-triage --json number -q '.[].number')"
```

<CommandTabs
app="Fill in **Gate command** on the schedule."
cli={`boss cron update <id> --gate "./scripts/has-work.sh"`}
mcp="update_cron_job"
/>

What the command answers with its exit code:

| Exit code                                        | Meaning                                     |
| ------------------------------------------------ | ------------------------------------------- |
| `0`                                              | There is work. The agent starts             |
| `1`, and most others                             | Nothing to do. The schedule shows **gated** |
| `69`                                             | "I couldn't check." Shows **failed**        |
| `126`, `127`, a crash, or longer than 60 seconds | The gate itself is broken. Shows **failed** |

A command that starts with `/`, `./` or `../` runs directly. Anything else runs in a shell, so `&&` and `|` work.

### What a gate can use {#environment}

It runs in your own folder of the project, on the computer itself, with these variables:

| Variable                       | What it is                                                  |
| ------------------------------ | ----------------------------------------------------------- |
| `REPO_DIR`                     | Your folder of the project. `WORKTREE_DIR` is the same here |
| `LINEAR_API_KEY`               | The project's Linear key, if it has one                     |
| `SENTRY_API_KEY`, `SENTRY_ORG` | The project's Sentry key and organization, if it has them   |

What the gate prints goes to the log of the background service, so don't print keys.

## If the last run is still going {#overlap}

| In the apps            | `--concurrency`      | What happens                                        | Good for                                 |
| ---------------------- | -------------------- | --------------------------------------------------- | ---------------------------------------- |
| **Skip this run**      | `skip`               | The new run is left out                             | Almost everything. This is the standard  |
| **Cancel in progress** | `cancel-in-progress` | The old run is stopped, and its work so far is kept | Jobs where only the newest result counts |
| **Run alongside**      | `allow-concurrent`   | Both run                                            | Jobs that take one ticket each           |

A run that has finished and waits for a review doesn't count as going.

Three schedules can start at the same moment on one computer. Others wait for a free place.

### Limit how much runs at once {#limits}

<CommandTabs
app="On the schedule, fill in **Most runs at once** and turn on **Respect system load**."
chat="let the ticket builder run three at a time, and only when this computer isn't busy"
cli={`boss cron update <id> --concurrency allow-concurrent \\
  --max-concurrent-runs 3 --respect-system-load`}
mcp="update_cron_job"
mcpArgs={`{
  "id": "<id>",
  "concurrency_policy": "allow_concurrent",
  "max_concurrent_runs": 3,
  "respect_system_load": true
}`}
/>

- **Most runs at once** is for schedules whose runs go alongside each other. At the limit, a new run is left out, also with **Run now**. A run that waits for checks or a review doesn't count. Leave it empty for no limit, or use `0` on the command line.
- **Respect system load** makes a scheduled run wait while the computer is busy. The schedule says so. It looks again every minute, and gives up its place when the next one is due. **Run now** doesn't wait.

Busy means that the processor is at 85% or has fewer than two cores free, or that less than a tenth of the memory, or less than 2 GB, is left. You can't change these numbers.

## Wake a chat you already have {#wake}

A schedule can also write to an existing chat. The agent there remembers what came before, which is good for a daily report or for keeping an eye on other sessions.

<CommandTabs
app="Choose **Wake an existing chat** on the schedule."
cli={`boss cron add --name morning --repo <repo-id> --schedule "0 8 * * 1-5" \\
  --chat <chat-id> --prompt "What needs a decision from me today?"`}
/>

`boss chats <session-id>` lists the IDs. If the agent is busy, or has asked you something, or you have typed something you haven't sent, that run is skipped. If you archive the chat's session, the schedule is turned off and says why.

## Work that changes no code {#zero-output}

Turn on **Zero output** (`--zero-output`) for jobs that only report somewhere, like sorting issues or posting a summary. There is no copy of the project, no branch and no pull request, and the run disappears when it is done. The agent then works in your own folder, so make sure the message doesn't ask for changes.

Turn off **Run setup command** (`--run-setup=false`) for light jobs that don't need your packages installed.

## Agent, model and effort {#model}

Each schedule has its own, so simple jobs can use a cheaper model:

```bash
boss cron update <id> --agent claude --model haiku --effort low
```

## Run it now, pause it, change it {#manage}

<CommandTabs
app="Use the buttons on its row. In the terminal app: **s**, then **c**."
chat="run the daily updates now"
cli={`boss cron ls
boss cron run-now <id>
boss cron disable <id>
boss cron remove <id>`}
mcp="run_cron_job_now"
/>

**Run now** asks the gate too, so it is a good way to test one.

## How did it go? {#outcomes}

Every run that starts is a normal session. Find it in your list, or click the last run of the schedule. The schedule also remembers its last result:

| Result                 | What happened                                                          |
| ---------------------- | ---------------------------------------------------------------------- |
| `pr_created`           | There is a pull request                                                |
| `deleted_no_changes`   | There was nothing to change, and the session was removed               |
| `zero_output`          | A job without code changes finished                                    |
| `kept_unsaved_work`    | No commit, but files that are nowhere else. The session is still there |
| `gated`                | The gate said there was nothing to do                                  |
| `gate_failed`          | The gate couldn't run. Look at `boss tail`                             |
| `fire_failed`          | The session couldn't start. Look at `boss tail`                        |
| `run_blocked`          | The agent says something stopped it. The session has the reason        |
| `pr_failed`            | The work is there, but pushing or opening the pull request failed      |
| `pr_no_changes`        | The branch ended up the same as the main branch                        |
| `pr_skipped_no_github` | The project isn't on GitHub                                            |

If the computer restarts in the middle of a run, Bossanova finds it again and finishes it, usually within 15 minutes.

## Keep schedules with the project {#file}

[`.boss-project.json`](/guides/project-config) can list your schedules, so that they are reviewed like code and work the same on another computer.
