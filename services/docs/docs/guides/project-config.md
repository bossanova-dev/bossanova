---
title: Keep the setup in a file
description: Write the settings, scheduled jobs, triggers and webhooks of a project into .boss-project.json, review them like code and apply them on every computer.
slug: /guides/project-config
---

You can keep the setup of a project in a file called `.boss-project.json`, in the repository. Then a change to a scheduled job goes through a pull request like any other change, and a second computer gets the same setup with one command.

You don't need it. Everything in it can also be set in the app.

## Write the file {#export}

In your project, run:

```bash
boss project export --write
```

It writes down what you have now. With `--cloud`, it includes your [triggers](/guides/inbound-triggers) and [webhooks](/guides/webhooks). Commit the file and merge it.

For help while you type, add this line at the top of the file:

```json
{
  "$schema": "https://raw.githubusercontent.com/bossanova-dev/bossanova/main/lib/bossalib/kit/projectconfig/schema/boss-project.schema.json"
}
```

## Apply it {#apply}

```bash
boss project diff
boss project apply
```

`diff` only shows what would change. `apply` changes it, on this computer. With `--cloud`, both include your triggers, your webhooks and the jobs on your other computers.

When you add a project that has the file, Bossanova offers to apply it right away. `boss init` applies it too.

Bossanova only touches what the file mentions. If you leave out a setting, it stays as it is. If you leave out `enabled` on a job, you can turn that job on and off in the app and the file won't undo it.

### Jobs {#crons}

Jobs are found by their name.

| If the job                             | Then                                           |
| -------------------------------------- | ---------------------------------------------- |
| is only in the file                    | It is created                                  |
| is in both                             | It is changed to match                         |
| has the same name but was made by hand | The file takes it over                         |
| was in the file and has been removed   | It is turned off. With `--prune` it is deleted |
| was made by hand and isn't in the file | Nothing happens to it                          |
| belongs to the file of another project | Nothing happens, and you see a conflict        |

### What it asks first {#trust}

A file in a repository can be changed by anybody who can merge. So Bossanova asks before it does any of these:

- trust the repository
- create a job, a trigger or a webhook
- change what a job or a trigger tells the agent, or its gate
- replace a secret

It also only applies the file from your main branch. `--allow-branch` lifts that. In a script, `--yes` answers the questions. Without it, nothing is changed.

### Other computers {#fleet}

List your computers under `daemons`, and say on each job where it runs. `boss project apply --cloud` then sets up the jobs on every computer that is on. Settings of the project, and the first setup of a [factory](/guides/software-factory) job, still have to be applied on the computer itself.

### In a check {#ci}

`boss project diff --exit-code` ends with `1` when something doesn't match the file, and with `2` when it can't tell.

## Secrets {#secrets}

A secret never goes into the file. Write the name of a variable instead. It has to start with `BOSS_`:

```json
{
  "repo": {
    "originUrl": "https://github.com/acme/storefront",
    "secrets": { "linearApiKey": { "env": "BOSS_LINEAR_API_KEY" } }
  }
}
```

Set that variable when you run `boss project apply`. If it isn't set, the key you have now stays.

When applying the file creates a webhook or an HTTP trigger, its new secret is printed once. Save it then. `--rotate-secrets` replaces them all.

## With an agent {#agents}

<CommandTabs
chat="add a job to our project file that checks for outdated packages every Monday, and show me what would change"
cli="boss project diff"
mcp="diff_project_config"
/>

An agent can apply the file with `apply_project_config` and `"dry_run": false`. It can't trust a repository, delete jobs or see secrets. For those, run `boss project apply` yourself.

## Every field {#fields}

### Top level {#top-level}

| Field     | Meaning                                              |
| --------- | ---------------------------------------------------- |
| `version` | Always `1`. Required                                 |
| `project` | A short name for the project. Required               |
| `repo`    | The project itself. Required                         |
| `daemons` | Your computers                                       |
| `crons`   | Scheduled jobs                                       |
| `cloud`   | The organization, triggers and webhooks              |
| `archive` | Files that may be deleted when a session is archived |

### repo {#repo}

| Field               | Meaning                                                                                        |
| ------------------- | ---------------------------------------------------------------------------------------------- |
| `originUrl`         | The address on GitHub. Required                                                                |
| `isTrusted`         | Whether agents may use [the project's own settings](/reference/security-and-permissions#trust) |
| `displayName`       | The name in the app                                                                            |
| `defaultBaseBranch` | Where sessions start from. Only used when the project is added                                 |
| `setupScript`       | [The setup command](/guides/setup-scripts)                                                     |
| `sentryOrg`         | The name of your Sentry organization                                                           |
| `settings`          | See the next table                                                                             |
| `secrets`           | `linearApiKey` and `sentryAuthToken`                                                           |

| In `settings`                       | In the app                                    |
| ----------------------------------- | --------------------------------------------- |
| `canAutoMerge`                      | Mark ready when checks pass                   |
| `canAutoMergeDependabot`            | Merge Dependabot updates                      |
| `mergeStrategy`                     | Merge strategy: `merge`, `rebase` or `squash` |
| `canAutoRepair`                     | Repair automatically                          |
| `shouldKeepBranchesCurrent`         | Keep branches current                         |
| `shouldArchiveSessionsAfterMerge`   | Archive the session                           |
| `canAutoDeleteBranches`             | Delete its branches                           |
| `shouldArchiveSessionsAfterPrClose` | Archive after a closed pull request           |
| `shouldArchiveIdleSessions`         | Archive idle sessions                         |
| `shouldCopyEnvFiles`                | Copy private settings                         |
| `shouldStackSameCode`               | Stack sessions that change the same code      |

What each of them does is under [Project settings](/reference/repository-settings).

### daemons {#daemons}

| Field      | Meaning                                                 |
| ---------- | ------------------------------------------------------- |
| `name`     | The name of the computer. Required                      |
| `daemonId` | Its ID, if two have the same name                       |
| `path`     | Where the project is on it, such as `~/code/storefront` |

### crons {#crons-fields}

| Field                      | Meaning                                                                                                               |
| -------------------------- | --------------------------------------------------------------------------------------------------------------------- |
| `name`                     | Required                                                                                                              |
| `schedule`                 | When, such as `0 6 * * *`. Required, unless it is a factory job                                                       |
| `prompt`                   | What to do. Required, unless it is a factory job                                                                      |
| `factoryStage`             | `plan`, `build`, `verify` or `retro` for a [factory](/guides/software-factory) job. It brings its own prompt and gate |
| `agent`, `model`, `effort` | Which agent, and how hard it thinks                                                                                   |
| `timezone`                 | Such as `Europe/London`. If missing, that of the computer                                                             |
| `gateCommand`              | A script in the repository, written `./scripts/check.sh` or `node scripts/check.mjs`                                  |
| `runSetupCommand`          | Run the setup command first. Normally `true`                                                                          |
| `zeroOutput`               | No branch and no pull request. Normally `false`                                                                       |
| `concurrencyPolicy`        | `skip` (normal), `cancel-in-progress` or `allow-concurrent`                                                           |
| `maxConcurrentRuns`        | With `allow-concurrent`: how many runs work at once. Normally `0`, no limit                                           |
| `respectSystemLoad`        | Scheduled runs wait while the computer is busy. Normally `false`                                                      |
| `enabled`                  | If missing, the file leaves it alone                                                                                  |
| `daemons`                  | On which computers. Required if you have listed more than one                                                         |

### cloud {#cloud}

`organization` is the ID of the organization. `triggers` and `webhooks` are lists.

| In a trigger                       | Meaning                                                                                           |
| ---------------------------------- | ------------------------------------------------------------------------------------------------- |
| `name`, `type`                     | Required. The type is `http` or `github`, and can't be changed later                              |
| `github` or `http`                 | Settings of that type, such as `eventTypes`                                                       |
| `launch`                           | What to start: `promptTemplate`, `isZeroOutput`, `shouldRunSetupCommand`. Required                |
| `placement`                        | `{ "mode": "first-available" }`, or `{ "mode": "specific-daemon", "daemon": "laptop" }`. Required |
| `filters`, `payloadFields`, `gate` | See [Triggers](/guides/inbound-triggers)                                                          |
| `concurrencyPolicy`                | `skip-if-running` (normal), `cancel-in-progress` or `allow-parallel`                              |
| `cooldownSeconds`                  | The shortest time between two sessions                                                            |
| `enabled`                          | If missing, the file leaves it alone                                                              |

| In a webhook        | Meaning                                                                |
| ------------------- | ---------------------------------------------------------------------- |
| `url`, `eventTypes` | Required                                                               |
| `description`       | What it is for                                                         |
| `contentMode`       | `metadata` (normal) or `full`                                          |
| `secret`            | A variable with your own secret. Only used when the webhook is created |
| `enabled`           | If missing, the file leaves it alone                                   |

The format of a webhook, such as Slack, can't be set here yet. Set it in the app.

### archive {#archive}

When a session [moves to another computer](/computers/move), files that git ignores go along if nothing else has them. Folders such as `node_modules`, `dist` and `build` stay behind, because they can be made again. If your project makes other files like that, list them here:

```json
{
  "archive": {
    "deletablePaths": [".verify-evidence", "infra/tfplan*", "public/robots.txt"]
  }
}
```

This only counts for files that git ignores. [Archiving](/sessions/archive) deletes all of those, listed or not. `*` stands for part of a name, and `**` for any number of folders. Only the file on your main branch counts, so a session can't add to the list.

## A whole file {#example}

<details>
<summary>Factory jobs, a job of your own, a trigger and a webhook</summary>

```json
{
  "version": 1,
  "project": "storefront",
  "repo": {
    "originUrl": "https://github.com/acme/storefront",
    "displayName": "Storefront",
    "defaultBaseBranch": "main",
    "setupScript": "make setup",
    "settings": {
      "mergeStrategy": "squash",
      "canAutoRepair": true,
      "shouldArchiveSessionsAfterMerge": true
    }
  },
  "daemons": [
    { "name": "laptop", "path": "~/code/storefront" },
    { "name": "builder", "path": "~/code/storefront" }
  ],
  "crons": [
    { "name": "factory-plan", "factoryStage": "plan", "agent": "claude", "daemons": ["laptop"] },
    { "name": "factory-build", "factoryStage": "build", "agent": "claude", "daemons": ["builder"] },
    {
      "name": "morning-report",
      "agent": "codex",
      "prompt": "Summarize what was merged yesterday.",
      "schedule": "0 6 * * *",
      "timezone": "Europe/London",
      "gateCommand": "node scripts/has-merges.mjs",
      "zeroOutput": true,
      "daemons": ["laptop"]
    }
  ],
  "cloud": {
    "triggers": [
      {
        "name": "review new pull requests",
        "type": "github",
        "github": { "eventTypes": ["pull_request.opened"] },
        "launch": {
          "promptTemplate": "Review pull request {{event.pr_number}}.",
          "isZeroOutput": true,
          "shouldRunSetupCommand": false
        },
        "placement": { "mode": "first-available" }
      }
    ],
    "webhooks": [
      {
        "url": "https://hooks.example.com/bossanova",
        "description": "Team",
        "eventTypes": ["session.merged", "session.failing"]
      }
    ]
  }
}
```

</details>
