---
title: Skill Configuration
description: How .boss-skills.json wires the boss-* skills to a repository, the smallest config that turns the tracker-driven skills on, and what every section controls.
slug: /skills/config
---

# Skill Configuration

The `boss-*` skills read `.boss-skills.json` from the repo root. It names the
issue tracker, the build commands, and the review configuration.

## Do you need this file?

Not for every skill. `boss-review` and `boss-finalize` run in a repository that
carries no `.boss-skills.json` at all. The built-in `DEFAULT_CONFIG` covers Go,
web, database, and API changes.

Customize the config file when you want the tracker-driven skills, when
detection produces the wrong command for a key, or when the built-in review
catalogue misses a language your repository uses.

## Where these values come from

`team`, the `states` values, and the label values are display strings out of
your own tracker. `boss init` writes them for you: with a Linear key it pins the
team, matches each state and label role to the team's real names, and writes
`trackerConfig.linear.states` and `.labels` entries only where a name differs from
the default. Otherwise copy them from the tracker rather than inventing them.
`validateConfig` checks that each is a non-empty string and stops there, so a
state name matching no real workflow state passes validation and fails much
later, inside a tracker write.

## The minimum viable config

Bossanova supports both [Linear](https://linear.app/) and
[GitHub Issues](https://docs.github.com/en/issues). With no tracker block in
`.boss-skills.json`, the loader detects Linear when `LINEAR_API_KEY` or a
Linear-named MCP server is configured, and otherwise falls back to GitHub Issues
for a repository whose `origin` remote is on GitHub (synthesizing
`trackerConfig.github.repository` and filling the default state and label maps).

When you pin a tracker explicitly, `boss-plan` relies on four workflow roles
under `states` (`unplanned`, `planned`, `inProgress`, and `inReview`), which
default to each tracker's standard names and only need overrides where your
tracker differs:

```json
{
  "adapters": { "tracker": "linear" },
  "trackerConfig": {
    "linear": {
      "mcpServer": "acme-linear",
      "team": "Acme",
      "states": {
        "unplanned": "Unplanned",
        "planned": "Todo",
        "inProgress": "In Progress",
        "inReview": "In Review"
      }
    }
  }
}
```

For GitHub Issues, pin `repository` (`OWNER/REPO` or `HOST/OWNER/REPO`) instead
of `mcpServer` and `team`:

```json
{
  "adapters": { "tracker": "github" },
  "trackerConfig": {
    "github": {
      "repository": "acme/tasks"
    }
  }
}
```

## Several Linear teams

List several Linear teams to use them in one repository, in one workspace or in
several. The ticket prefix picks the team: `ISS-12` belongs to the entry whose `teamKey` is
`ISS`. With one team, nothing changes and you need no edit.

```json
{
  "adapters": { "tracker": "linear" },
  "trackerConfig": {
    "linear": {
      "teams": [
        {
          "team": "Uploads",
          "teamKey": "UPL",
          "apiKeyEnv": "UPLOADS_LINEAR_API_KEY",
          "paths": ["apps/uploads"]
        },
        {
          "team": "Issues",
          "teamKey": "ISS",
          "apiKeyEnv": "ISSUES_LINEAR_API_KEY",
          "paths": ["apps/issues"],
          "states": { "unplanned": "Triage" }
        }
      ]
    }
  }
}
```

- `team`, `teamKey` and `apiKeyEnv` are required. `teamKey` is the ticket prefix,
  and must differ in every entry.
- `apiKeyEnv` is the **name** of a variable, never a key. It must contain
  `LINEAR_API_KEY` as whole words, in upper case, at most 64 characters:
  `ISSUES_LINEAR_API_KEY` is valid. Two teams of one workspace are free to share it.
- `paths` lists the folders a team covers. It is used only when a team is chosen
  by folder (`use-team --path`).
- Set `states`, `labels` and `mcpServer` once beside `teams` as defaults, and
  override them in an entry. `selection` is shared by all teams. Do not set
  `team` or `teamKey` beside `teams`.

Store each key on the repository. The value is read from stdin:

```bash
boss repo update <repo> --tracker-key-stdin ISSUES_LINEAR_API_KEY
boss repo update <repo> --clear-tracker-key ISSUES_LINEAR_API_KEY
```

Values are kept in the system keyring and are never shown; `boss repo show` lists
the names. A host without a keyring cannot store a named key. A team never uses
another team's key.

The plan and build stages look in every listed team, starting with the team
served least recently, so none is left waiting. A ticket whose prefix no entry
names stops with one line and writes nothing. A team with a missing key or
missing labels is named, and the other teams carry on. `boss init check` reports
each team.

An epic has limits: its tickets must belong to teams that share one key and the
same planned, in-review and done states and pipeline labels. Run one epic for
each team otherwise.

A Linear MCP server declared to your coding agent authenticates with
`LINEAR_API_KEY` only. The skills reach each team's workspace through Linear's
API, but that server, and viewing ticket images through it, reaches one
workspace.

## Declaring the tracker MCP server

This is your tracker vendor's own MCP server, not the Bossanova session-control
server described in the [MCP guide](/guides/mcp), which exposes sessions, repos,
and cron jobs to an agent.

Claude Code reads `.mcp.json`:

```json
{
  "mcpServers": {
    "acme-linear": {
      "type": "http",
      "url": "https://mcp.example.com/mcp",
      "headers": { "Authorization": "Bearer ${TRACKER_API_KEY}" }
    }
  }
}
```

Codex reads `.codex/config.toml`. Quote the table key: quoting is legal for
every key and required for a hyphenated one, so quoting always keeps the key
spelled the way `.boss-skills.json` spells it.

```toml
[mcp_servers."acme-linear"]
url = "https://mcp.example.com/mcp"
bearer_token_env_var = "TRACKER_API_KEY"
required = false
```

Use the `trackerConfig.<tracker>.mcpServer` name as the key. The skills also find the
server under another spelling (case, hyphens, underscores) or another name, as long
as it publishes the tracker's tools.

On Linear, the skills call Linear's own API for issues, labels, comments and
attachments, so they also need `LINEAR_API_KEY`. Store the key on the repository
in boss, and bossd passes it to every session. The MCP server is then used only
to view images.

## Config reference

| Section             | What it controls                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | Absent, or present and wrong                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| ------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `review`            | Which review `boss-build` runs: `skill` names a repo skill (or chain) that replaces `boss-review` and writes the same verdict; `secondModel` accepts `true`, `false`, or an ordered list of known agents (`codex`, `claude`, `antigravity`), e.g. `["codex", "antigravity"]`, probing candidates other than the running agent in order until the first ready one runs.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       | Absent: `boss-review` with `secondModel: true` (built-in order `["codex", "claude", "antigravity"]`). A malformed value warns and falls back to that. The retired `lensMap` and `reviewLedger` keys warn and are ignored.                                                                                                                                                                                                                                                                                                                                                                                                               |
| `models`            | The model each dispatch role names: `planDrafter`, `buildImplementer`, `buildImplementerHard`, `reviewMember`, `reviewCorrectness`, `reviewSecurity`, `reviewGuidelines`, `reviewVerifier`, `reviewSecondModel`, `verifyJudge`, `verifyResolution`, `verifyIntent`, `verifyProofAuthor`, `verifyExtension`, `verifySecondJudge` and `epicChild`. A value is an object of model names keyed by agent (`claude`, `codex`, `antigravity`), e.g. `{"reviewVerifier": {"claude": "sonnet"}, "reviewSecondModel": {"codex": "gpt-5.5"}}`. A plain string applies to every agent, so `"sonnet"` also reaches Codex and Antigravity hosts. The second-model and second-judge roles key by the agent whose CLI runs and take CLI model ids; `epicChild` keys by the child's agent and takes the session model id `boss-epic` starts each child on, such as `opus[1m]`; a Claude one runs in plan mode, which does not go below Sonnet. The rest key by the dispatching agent and take its dispatch names: on Claude Code, Agent-tool aliases such as `sonnet`, never full ids; on Antigravity, `inherit`, `pro`, `flash` or `flash_lite`. Verify reads this block from its trusted base tree, never the pull request. | Absent, on Claude: `planDrafter` runs on `opus`, `buildImplementer` and every review and verify role on `sonnet`, `epicChild` on `opus[1m]`, and `buildImplementerHard` on the build session's own model. Absent, on Codex and Antigravity: plan drafting, review members, the correctness and security finders, the hard implementer, the verify judge and the resolution lens use the running agent's own model; epic children run on the agent's default; other subagents take the agent's subagent default, and the CLIs their own. An unknown role warns and is ignored. A malformed value warns when read and keeps that default. |
| `commands`          | Command strings, read by name. Detection fills `build`, `lint`, `format`, and `test`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        | Absent: detection fills the four detectable keys from the repository's marker files and `command()` returns `null` for the rest. A non-string or empty value fails validation.                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `test.manifestPath` | Path to this repository's test-command manifest.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | Never defaulted and never detected. Absent: `manifestPath()` returns `null`. An empty string fails validation.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `reviewDefaults`    | `hangGuardMinutes` (one review dispatch) and `softBudgetMinutes` (the second model only).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    | Absent: 30 and 60. A non-object block fails validation. A value that is not a positive integer warns and falls back. Retired round and delta keys warn and are ignored.                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `env`               | Headless-detection signals, and whether an absent TTY counts as headless.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    | Absent: the built-in signals apply. A signal without a string `var`, or a non-boolean `headlessWhenNoTty`, fails validation.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `adapters`          | Which implementation the `tracker`, `publish`, and `sessionRunner` seams resolve to.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         | Absent: `publish` defaults to `proof`, `sessionRunner` to `bossd`, and `tracker` is detected in order: a single declared `trackerConfig.<name>` block, `linear` when `LINEAR_API_KEY` or a Linear-named MCP server is present, `github` for a GitHub `origin` remote (synthesizing `trackerConfig.github.repository`), else `linear`. Multiple declared `trackerConfig` blocks with no `adapters.tracker` keep the `linear` default. An empty or non-string selection fails validation.                                                                                                                                                 |
| `extensionRoots`    | Ordered repo-local skill roots scanned for `boss-*` extensions.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              | Absent: `.claude/skills` then `.codex/skills`. An empty array fails validation. A root that does not exist is passed over in silence.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `trackerConfig`     | Per-tracker identity and role maps: `mcpServer`, `team`, and `states`/`labels` for `linear`; `repository` (`OWNER/REPO` or `HOST/OWNER/REPO`) and `states`/`labels` for `github`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            | Absent: for `linear`, a team-less default block is synthesized (self-disabling if no MCP server or single team is reachable); for a GitHub `origin` with no Linear signal, `trackerConfig.github.repository` is synthesized with default GitHub states and labels. A role naming no real tracker entity fails inside a later tracker write.                                                                                                                                                                                                                                                                                             |
| `publishConfig`     | Per-publisher `bucket` and `baseUrl` for proof artifacts. `proof: false` opts out of the hosted review page fallback.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        | Absent: review pages go to the daemon's hosted review page host. A present block missing either field fails validation. `proof` also accepts `false`; any other non-object fails validation.                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `planStorage`       | Where `boss-plan` stores the implementation plan it writes.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  | Absent: `tracker-attachment`, the one accepted value. A `kind` of `r2` warns and is coerced back to it. Any other `kind` fails validation.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `planContract`      | The section contract for the tracker description `boss-plan` writes (the plan itself is free-form).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          | Absent: the shipped contract applies (only `## Summary` and `## Original notes` are required). A section with an unrecognised `required` class fails validation.                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `planDependencies`  | `boss-plan`'s dependency-scan `moduleRoots`, `repoWideTokens`, and `areaAliases`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            | Absent: all empty; a per-run payload extends them. A non-object block, unknown key, empty entry, or non-string alias fails validation.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `epicDefaults`      | `childWallClockMinutes`, the budget `boss-epic` gives one child before fail-isolating it.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    | Absent: 360. A non-object block fails validation. A value outside `[1, 1440]` warns and falls back to 360.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `notesDefaults`     | `sampleRate`, the probability that a run performs its reporting phases at all.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               | Absent: `1`, so every run reports. A non-object block fails validation. A number outside `[0, 1]` warns and falls back to `1`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |

## Failure modes

The third column above splits into four classes, distinguished by where the
failure shows up.

- **Silent self-disable.** An absent `trackerConfig`, or a `states` map missing
  one of the four planning roles, stops `boss-plan` at preflight. It prints one
  line and makes no tracker call, which is the intended behaviour in an
  unconfigured repository. `boss-build` stops quietly too, under a `NO_CHANGE`
  outcome, on a `states` map missing any of the three roles it drives.
  `boss-epic` is the exception: it stops loudly, naming both the adapter and the
  config it probed for a planned state.
- **Loud throw.** `labelName()` fails closed. Asking for a label role the config
  never mapped throws `skill-config: trackerConfig.<tracker>.labels.<role> must
be configured as a non-empty string` rather than resolving to nothing.
  Content-taxonomy labels that a repository legitimately leaves unmapped go
  through `optionalLabelName()`, which returns null instead.
- **Late failure.** A `states` or `labels` value that names no real workflow
  state or label passes `validateConfig`, because validation checks the type and
  not the tracker. The failure lands deep inside a later tracker write, after
  the skill has already done its work.

## Inheriting the plan structure

Bossanova uses the plan structure popularized by the [Compound
Engineering](https://github.com/everyinc/compound-engineering-plugin) skills.

### Overriding the plan structure

## Compound engineering

`boss-review` does not depend on the [compound-engineering
plugin](https://github.com/EveryInc/compound-engineering-plugin).

`boss-plan` resolves its drafting through three tiers. Tier 1 is a repo-local
`boss-plan-*` extension declaring `role: draft`; tier 2 is the host's own
drafting command; tier 3 is the skill's inline drafting prompt, which depends on
no external skill. Tiers 2 and 3 run whenever no tier-1 dispatch succeeded,
rather than only when no extension is installed.

No `role: draft` extension ships to adopters, so an adopting repository drafts
at tier 2 or tier 3. Its plans still carry the compound-engineering headings,
because those come from the `planContract` defaults rather than from the
drafting tier.

## Precedence and discovery

Three layers merge, lowest first: `DEFAULT_CONFIG`, then detection, then the
config file. Arrays replace wholesale, plain objects shallow-merge per key, and
scalars replace. Detection is anchored at the directory holding the discovered
file, and it runs only for the detectable command keys that file leaves
undeclared, so a fully-configured repository reads no marker file at all.

`findConfigFile()` walks up from the working directory and takes the first
`.boss-skills.json` it finds. A config in a subdirectory therefore shadows one
at the repository root for every skill run at or below that subdirectory. `boss
init` warns when the file it writes shadows an ancestor. Nothing warns at
skill-run time, so a nested config added by hand afterwards goes unannounced.

## Tracker support

Both `linear` and `github` tracker adapters ship, and `BUILDERS` in
`skills-toolbox/tracker/adapter.mjs` registers both. When `adapters.tracker` is
not set, `loadSkillConfig` selects the tracker in order:

1. **Single declared `trackerConfig.<name>` block:** selects `<name>` without
   reading the environment or git. Several declared blocks with no
   `adapters.tracker` keep the `linear` default.
2. **Linear signal:** selects `linear` when `LINEAR_API_KEY` is non-empty or a
   Linear-named MCP server (`/linear/i`) is declared in `.mcp.json`,
   `.codex/config.toml`, `~/.claude.json`, or `~/.codex/config.toml`.
3. **GitHub origin:** selects `github` when `git remote get-url origin` points
   to GitHub, synthesizing `trackerConfig.github.repository` (`OWNER/REPO` for
   `github.com`, `HOST/OWNER/REPO` for `github.*`) and filling default GitHub
   states and labels.
4. **Fallback:** `linear`, preserving the existing self-disable behavior for
   non-GitHub repositories with no tracker configuration.

Setting `"adapters": { "tracker": "linear" }` (or `"github"`) pins the selection
explicitly. This is useful when a repository relies on an implicit Linear
MCP server that the harness scan cannot see. At runtime, the `TRACKER`
environment variable overrides the resolved adapter; setting it to an
unregistered name throws `unknown tracker: <name>`.

## See also

- [Extension System](/skills/extensions) for repo-local add-ons to a core skill.
- [`boss init`](/reference/cli-reference) in the CLI reference, for the flags
  that bootstrap this file.
- `docs/skills/skill-config.md` in the Bossanova repository, for the
  field-by-field contract behind the table above.
