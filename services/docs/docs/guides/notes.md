---
title: Notes
description: Short records that agents write for later sessions. Find them by tag or text, and share them across an organization.
slug: /guides/notes
---

A note is a short text that belongs to a project. An agent writes down something the next one should know: why a test was skipped, what a slow command turned out to be, which idea didn't work. Notes stay after the session that wrote them is gone.

<CommandTabs
app="**Settings**, your organization, **Notes**. The apps show an organization's notes. Use the command line for the ones on your computer."
chat="make a note that the payment tests need the worker running, and tag it tests"
cli={`boss notes add "The payment tests need the worker running." --tag tests`}
mcp="create_note"
mcpArgs={`{
  "repo_id": "<repo-id>",
  "body": "The payment tests need the worker running.",
  "tags": ["tests"]
}`}
/>

Don't put passwords or keys in a note. Everyone who can read the project's notes can read them.

## Find a note {#find}

<CommandTabs
chat="find our notes about the worker"
cli={`boss notes ls --search worker
boss notes ls --tag tests --tag flaky
boss notes show <note-id>`}
mcp="list_notes"
/>

In a project's folder, `boss notes ls` lists the notes of that project. Use `--repo ""` for all projects. With several tags you get notes that have any of them.

Change one with `boss notes edit`, which replaces all its tags if you give new ones. Delete one with `boss notes rm`.

## A habit that pays off {#habit}

Have your scheduled agents write a note at the end of each run, with what went wrong and what took long. Then let another agent read the notes once a week and suggest one improvement. [Recipes](/automate/recipes#retro) has a prompt for it.

## Limits {#limits}

A note can be 64 KB long and have 32 tags. Bossanova keeps notes for 180 days, and up to 10,000 for each project. Change this with `notes.retention_days` and `notes.max_per_repo` in [`settings.json`](/reference/settings#notes).

## Notes for an organization {#organization}

With a [Cloud plan](/computers/plans), notes from everyone's computers are also collected in one place. Members can search them in the apps, in the terminal, or through an agent. The text is encrypted before it leaves your computer.

<CommandTabs
app="**Settings**, your organization, **Notes**."
chat="search our organization's notes for deploy problems"
cli={`boss notes org ls --search deploy
boss notes org add "Deploys are frozen until Monday." --tag deploy`}
mcp="list_organization_notes"
mcpArgs={`{
  "organization_id": "<organization-id>",
  "search": "deploy"
}`}
/>

- Every member can read all of them. You can change or delete your own, and an owner can delete any.
- They are deleted 90 days after they were written. The copy on your computer stays.
- An organization can write 1,000 an hour. `boss notes org quota` shows how many are left.
- A note goes to the [organization its project belongs to](/guides/organizations#repositories), or else to your personal one.

### Is a note shared yet? {#sync}

Your computer sends new notes about every 30 seconds. `boss notes show` has a **Sync** line, and `boss notes sync` sends everything now and counts what is waiting.

| State                    | What it means                                           |
| ------------------------ | ------------------------------------------------------- |
| `pending`                | Not sent yet                                            |
| `synced`                 | The organization has it                                 |
| `failed`, `rate_limited` | Bossanova tries again by itself                         |
| `not_entitled`           | The organization has no plan that includes notes        |
| `refused`                | The project belongs to an organization you aren't in    |
| `rejected`               | It isn't valid, or the project has no address on GitHub |
| `expired`                | It was older than 90 days                               |
| `suppressed`             | Someone deleted the shared copy                         |

Edit a shared note on the computer that wrote it. If you delete it there, the shared copy goes too.
