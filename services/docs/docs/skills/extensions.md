---
title: Extend the skills
description: Add your own step to a Bossanova skill, such as an extra check, a release or a way to write plans, without changing the skill.
slug: /skills/extensions
---

An extension is a small skill in your repository that one of ours calls at the right moment. Your team gets it with the code, and an update of Bossanova doesn't touch it.

## An example {#example}

This one makes sure that verify checks your translations. Save it as `.claude/skills/boss-verify-translations/SKILL.md`:

```markdown
---
name: boss-verify-translations
description: Checks that every text has a translation.
disable-model-invocation: true
x-boss-extension:
  extends: boss-verify
  role: verify
  order: 40
---

Run `pnpm run i18n:check` in the worktree you are given.

- If it passes, answer `pass` and name the command as evidence.
- If it fails, answer `fail` with one finding for each missing text.
- If the pull request changes no texts, answer `abstain`.

Don't change any files.
```

Commit it. From then on, `boss-verify` runs it for every pull request once it is on your main branch.

## The rules {#rules}

- The folder's name starts with the skill it extends: `boss-verify-translations`, `boss-build-tidy`.
- `extends` names that skill, and `role` says where the extension joins in.
- `order` decides which goes first. Small numbers come first, and without one it is `100`.
- `modes: interactive` runs it only when somebody is there. `headless` is for scheduled runs.
- Extensions are found in `.claude/skills` and `.codex/skills`.

## What you can add {#roles}

| `role`           | Extends        | When it runs                                                             |
| ---------------- | -------------- | ------------------------------------------------------------------------ |
| `draft`          | `boss-plan`    | Instead of our way to write a plan                                       |
| `plan-reviewer`  | `boss-plan`    | Once the plan is written, as one more reader                             |
| `polish`         | `boss-build`   | After building, before the review. May commit                            |
| `knowledge`      | `boss-build`   | Before the pull request, to save what was learned. May commit            |
| `notes`          | `boss-build`   | At the very end, to report somewhere                                     |
| `verify`         | `boss-verify`  | For each pull request, to say whether it is fine                         |
| `proof-describe` | `boss-verify`  | To explain a kind of change on [the review page](/sessions/review-pages) |
| `proof-section`  | `boss-verify`  | To add a section to the review page                                      |
| `proof-media`    | `boss-verify`  | To add pictures and recordings                                           |
| `release`        | `boss-release` | To bring a commit to an environment                                      |

## What it receives {#input}

Your extension gets a short JSON document with the `role`, the skill that calls it (`core`), a `context`, a folder for temporary files (`runTmp`) and the file to write the answer to (`outPath`). The `context` depends on the role:

| `role`          | In `context`                                                                                     |
| --------------- | ------------------------------------------------------------------------------------------------ |
| `draft`         | `mode`, `planPath`, `ticket`, and `designDoc` if there is one                                    |
| `plan-reviewer` | `planPath`, `ticket`                                                                             |
| `polish`        | `mergeBase`, `planPath`                                                                          |
| `knowledge`     | `mode`, `core`, `planPath`, `mergeBase`, `head`, `repoId`                                        |
| `notes`         | `mode`, `core`, `outcome`, `repoId`, `observationPath`, and `runId` if there is one              |
| `verify`        | `pr`, `headSha`, `baseSha`, `changedPaths`, `ticket`, and `range` and `intent` if they are known |
| `release`       | `environment`, `fromRef`, `toRef`, `commits`                                                     |

## What it has to answer {#answers}

### verify {#verify}

```json
{
  "ok": true,
  "extension": "boss-verify-translations",
  "role": "verify",
  "verdict": "pass",
  "evidence": [{ "kind": "test", "ref": "pnpm run i18n:check" }],
  "findings": []
}
```

| `verdict` | Meaning                                                                                                                                                           |
| --------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `pass`    | It is fine. There has to be evidence                                                                                                                              |
| `fail`    | It isn't. There has to be at least one finding with a `title`                                                                                                     |
| `human`   | A person has to look. Add evidence, and `human-review:security`, `human-review:database` or `human-review:ui` as the `reason`. Any other reason counts as a crash |
| `wait`    | Ask again later. Add a `reason` such as `stack-busy`                                                                                                              |
| `abstain` | This has nothing to do with me                                                                                                                                    |

If the extension crashes, takes too long or gives a `pass` without evidence, the pull request waits for a person. Write `optional: true` next to `role` if it shouldn't.

### release {#release}

Say which environments there are, in order:

```yaml
x-boss-extension:
  extends: boss-release
  role: release
  environments: staging, production
```

It gets one environment and the commits for it, does the release, and answers:

```json
{ "action": "released", "reason": "Deployed", "ref": "0123456789abcdef0123456789abcdef01234567" }
```

`action` can also be `skipped` or `needs-human`. Production is only offered what staging already has.

## If it doesn't run {#problems}

Ask which extensions are found:

```bash
node ~/.claude/skills/boss-verify/toolbox/skill-extensions.mjs discover --core boss-verify --role verify --json
```

Those under `skipped` come with a reason. The usual ones are a wrong `extends`, or a comment behind a value in the header.

An extension of `boss-plan` or `boss-build` that fails is left out, and the work goes on.
