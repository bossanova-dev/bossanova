---
title: Skill settings
description: The .boss-skills.json file tells the skills which tracker you use, how to test your project, which models to use and what may be merged without you.
slug: /skills/config
---

The skills read `.boss-skills.json` at the top of your repository. `boss init` writes it for you, and `boss init --show` prints what is in force.

You don't need the file to review, repair or finish work. You need it for tickets, or when something isn't detected correctly.

## Your tracker {#tracker}

### Linear {#linear}

If your Linear key can see only one team and you use the usual names, you don't have to write anything. Otherwise:

```json
{
  "adapters": { "tracker": "linear" },
  "trackerConfig": {
    "linear": {
      "team": "Acme",
      "states": {
        "unplanned": "Backlog",
        "planned": "Todo",
        "inProgress": "In Progress",
        "inReview": "In Review",
        "done": "Done"
      },
      "labels": {
        "agentPlan": "agent-plan",
        "agentBuild": "agent-build",
        "needsHuman": "needs-human"
      }
    }
  }
}
```

Copy the names exactly as they are in Linear. A name that doesn't exist only shows up later, when a skill tries to use it.

The key belongs to the project, not into the file. Set it under **Settings**, **Repositories**, or:

```bash
boss init --merge --linear-key-stdin
```

To let the agent see pictures in tickets, also add Linear's own MCP server to `.mcp.json`:

```json
{
  "mcpServers": {
    "linear": { "type": "http", "url": "https://mcp.linear.app/mcp" }
  }
}
```

### GitHub Issues {#github}

Bossanova uses GitHub Issues when your repository is on GitHub and there is no sign of Linear. To make that clear:

```json
{
  "adapters": { "tracker": "github" },
  "trackerConfig": {
    "github": { "repository": "acme/storefront" }
  }
}
```

It uses the `gh` command you are signed in with, and labels such as `boss:todo` for the states. Create them with:

```bash
boss init --merge --create-labels
```

### Several Linear teams {#teams}

```json
{
  "adapters": { "tracker": "linear" },
  "trackerConfig": {
    "linear": {
      "teams": [
        { "team": "Web", "teamKey": "WEB", "apiKeyEnv": "WEB_LINEAR_API_KEY" },
        { "team": "Mobile", "teamKey": "MOB", "apiKeyEnv": "MOBILE_LINEAR_API_KEY" }
      ]
    }
  }
}
```

`teamKey` is the start of the ticket numbers, as in `WEB-12`. `apiKeyEnv` is the name for the key, and has to contain `LINEAR_API_KEY`. Save each key on your computer:

```bash
boss repo update <repo-id> --tracker-key-stdin WEB_LINEAR_API_KEY
```

The agents look after all teams in turn.

## Your commands {#commands}

The skills find `build`, `lint`, `format` and `test` in your `Makefile` or `package.json`. Write them down if they guess wrong:

```json
{
  "commands": {
    "build": "make build",
    "lint": "make lint",
    "format": "make format",
    "test": "make test",
    "testAffected": "node scripts/test-changed.mjs"
  }
}
```

`testAffected` tests only what has changed, which saves a lot of time. The full tests then run on GitHub.

## Models {#models}

Plans are written by a strong model, and routine work and reviews are done by a faster one. To choose for yourself:

```json
{
  "models": {
    "planDrafter": { "claude": "opus" },
    "buildImplementer": { "claude": "sonnet" },
    "verifyJudge": { "claude": "opus", "codex": "gpt-5.5" }
  }
}
```

| Role                                                      | What it does                                                 | Claude, if you say nothing |
| --------------------------------------------------------- | ------------------------------------------------------------ | -------------------------- |
| `planDrafter`                                             | Writes the plan                                              | `opus`                     |
| `buildImplementer`                                        | Builds ordinary parts                                        | `sonnet`                   |
| `buildImplementerHard`                                    | Builds difficult parts, and those where the first one failed | The model of the session   |
| `reviewCorrectness`, `reviewSecurity`, `reviewGuidelines` | Look for problems                                            | `sonnet`                   |
| `reviewVerifier`                                          | Confirms each problem in the code                            | `sonnet`                   |
| `reviewSecondModel`                                       | The second opinion from another agent                        | `sonnet`                   |
| `verifyJudge`                                             | Decides about a pull request                                 | `sonnet`                   |
| `verifySecondJudge`                                       | A second judge from another agent                            | `sonnet`                   |
| `epicChild`                                               | The sessions that `boss-epic` starts                         | `opus[1m]`                 |

For Claude, write `opus`, `sonnet` or `haiku`. For `reviewSecondModel`, `verifySecondJudge` and `epicChild`, write the full name you would give to the agent. The other agents use the model of the session if you say nothing.

## Review {#review}

```json
{
  "review": { "secondModel": ["codex", "antigravity"] }
}
```

The first of them that works gives the second opinion. `false` turns it off. `"skill": "my-review"` uses your own review skill instead of `boss-review`.

## What verify may do {#verify}

These rules are read from your main branch, so a pull request can't loosen them for itself. [From ticket to merged pull request](/guides/software-factory#merge) shows the first steps.

| Under `verifyDefaults` | What it does                                                                             |
| ---------------------- | ---------------------------------------------------------------------------------------- |
| `merge.auto`           | What may be merged without you                                                           |
| `merge.policy`         | A Markdown file with rules in your own words, such as "Changes to billing need a person" |
| `alwaysReview`         | Names and paths that always need you                                                     |
| `noSignOff`            | Paths that never need you, such as docs                                                  |
| `reviewers`            | Who is asked. People, or teams as `acme/web`                                             |
| `requireGreenBase`     | Also wait until the main branch passes. Normally `false`                                 |
| `ci.whenAbsent`        | If no test ran at all: `park` asks you, `wait` keeps waiting                             |
| `admission`            | Whether to look at pull requests without a ticket, from people, bots and forks           |

A rule under `merge.auto` can name these. If it names several, all of them have to be true.

| Field    | Values                                                                                               |
| -------- | ---------------------------------------------------------------------------------------------------- |
| `level`  | `high`, `moderate` or `low`                                                                          |
| `area`   | `migrations`, `api-contract`, `infra`, `agent-rules`, `dependencies`, `ui`, `database` or `security` |
| `proof`  | `tests` or `recording`. Only with `"area": "ui"`                                                     |
| `change` | `additive`, for changes that only add something. Only with an `area`                                 |
| `paths`  | Folders or files, as in `["docs/**"]`. No other file may have changed. Only with a `level` or `area` |
| `since`  | A day, as in `2026-12-02`. With `paths`, the rule pauses once a change since that day is reverted    |
| `name`   | What [Settings](/reference/repository-settings#merge-rules) calls the rule                           |

A change to these rules always needs you. So does everything under `alwaysReview`, whatever the rules say.

### Pull requests from others {#admission}

Normally verify only looks at pull requests that belong to a ticket. This adds those that people open by hand, and Dependabot's:

```json
{
  "verifyDefaults": {
    "admission": {
      "human": { "admit": true },
      "bot": { "admit": true, "merge": "auto" }
    }
  }
}
```

A pull request from a fork is never merged by itself.

### Tests that have to run {#required-checks}

If some tests don't start on drafts, name them. Then a pull request isn't called green before they ran:

```json
{
  "ci": { "required": { "checks": ["test", "lint"] } }
}
```

## Pictures and recordings {#proof}

[A review page](/sessions/review-pages) can show the change in use. For that, your own browser tests make the recording, and Bossanova picks it up from GitHub Actions. This works with [Playwright](https://playwright.dev).

1. Copy the helper into your project:

   ```bash
   node ~/.claude/skills/boss-verify/toolbox/verify/verify-proof-capture.mjs export --out e2e/proof
   ```

2. Say in a test what it shows:

   ```js
   import { test, expect } from '@playwright/test'
   import { createProof } from './proof/verify-proof-steps.mjs'

   const proof = createProof({ test })

   test('saves a profile', async ({ page }) => {
     proof.begin()
     await page.goto('/profile')
     await proof.chapter(page, 'Saving keeps the new name')
     const name = page.getByLabel('Display name')
     await proof.show(page, name, 'Before: the old name')
     await name.fill('')
     await proof.type(name, 'Ada')
     await proof.tap(page, page.getByRole('button', { name: 'Save' }), 'Save')
     await expect(name).toHaveValue('Ada')
     await proof.show(page, name, 'After: Ada is saved')
   })
   ```

   Without `PROOF=1` it runs like any other test.

3. Add `playwright.proof.config.ts`, which turns on the video:

   ```ts
   import { defineConfig } from '@playwright/test'
   import base from './playwright.config'

   export default defineConfig({
     ...base,
     outputDir: 'proof-results',
     reporter: [['json', { outputFile: 'proof-results/report.json' }]],
     use: { ...base.use, video: 'on', screenshot: 'on' },
   })
   ```

4. Record it in GitHub Actions. This is `.github/workflows/proof.yml`:

   ```yaml
   name: Proof
   on: pull_request
   permissions:
     contents: read

   jobs:
     proof:
       name: Browser proof
       runs-on: ubuntu-latest
       env:
         PROOF_HEAD: ${{ github.event.pull_request.head.sha }}
         PROOF_RUN_URL: ${{ github.server_url }}/${{ github.repository }}/actions/runs/${{ github.run_id }}
       steps:
         - uses: actions/checkout@v7
           with:
             ref: ${{ github.event.pull_request.head.sha }}
         - uses: actions/setup-node@v7
           with:
             node-version: 24
         - run: sudo apt-get update && sudo apt-get install -y ffmpeg
         - run: npm ci && npx playwright install --with-deps chromium
         - run: PROOF=1 npx playwright test --config playwright.proof.config.ts
         - run: >-
             node e2e/proof/verify-proof-capture.mjs
             --results proof-results --out proof-media --head "$PROOF_HEAD"
             --prefix browser --reached reached.json --source-url "$PROOF_RUN_URL"
         - uses: actions/upload-artifact@v7
           with:
             name: browser-proof-${{ github.event.pull_request.head.sha }}
             path: proof-media/
   ```

   The `ref` line matters. Without it GitHub checks out a merge of your branch, and the recording belongs to a commit that nobody knows.

5. Say which test shows which file, in `reached.json`. Write it by hand, or let a script make it from the changed files:

   ```json
   [{ "spec": "e2e/profile.spec.ts", "files": ["src/profile.tsx"] }]
   ```

6. Tell the skills where it is:

   ```json
   {
     "proofDefaults": {
       "media": {
         "sources": [
           {
             "suite": "browser",
             "workflow": "proof.yml",
             "job": "Browser proof",
             "artifact": "browser-proof-{head}"
           }
         ]
       }
     }
   }
   ```

A review page holds up to six clips, each under 60 seconds and 15 MB, and 60 MB in total.

Or ask an agent: "Set up recordings for our review pages with Playwright. Read docs.bossanova.dev/skills/config first."

`"pages": "all"` under `proofDefaults` makes a page for every pull request, not only for those that wait for you. `"none"` makes none.

## Everything else {#all}

| Section                              | What it is for                                                     |
| ------------------------------------ | ------------------------------------------------------------------ |
| `trackerConfig.<tracker>.selection`  | [Which tickets to take](/guides/software-factory#filter)           |
| `planDependencies`                   | Files that many tickets change without getting in each other's way |
| `epicDefaults.childWallClockMinutes` | How long `boss-epic` waits for one ticket                          |
| `notesDefaults.sampleRate`           | How often runs write [notes](/guides/notes), from `0` to `1`       |
| `extensionRoots`                     | Where to look for [extensions](/skills/extensions)                 |
| `subagentPoolRoles`                  | What may run on [an account pool](/agents/pools) for subagents     |
| `publishConfig`                      | Your own storage for review pages                                  |
| `env.headlessSignals`                | How the skills know that nobody is watching                        |

## If a skill says it isn't set up {#problems}

- **It stops with one line and does nothing.** It found no tracker, or one of the four states `unplanned`, `planned`, `inProgress` and `inReview` has no name. Run `boss init`.
- **Two teams are visible.** Write down which one, under `team`.
- **It uses the wrong settings.** The skills take the first `.boss-skills.json` they find on the way up from the current folder. Look for a second one.
- **It worked before an update.** Run `boss skills install`.
