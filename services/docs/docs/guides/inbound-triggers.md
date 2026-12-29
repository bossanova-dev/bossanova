---
title: Triggers
description: Start a session when something happens on GitHub, or when another program sends an HTTP request.
slug: /guides/inbound-triggers
---

A trigger starts a session by itself when something happens somewhere else. A check fails, somebody opens a pull request, or your own system sends a request.

Triggers need [Bossanova Cloud](/computers/plans), and a computer that is on.

<Screenshot src="triggers" alt="The list of triggers, each with a switch and the last thing it did" />

## Make one {#add}

1. Open **Settings**, **Triggers** and choose **New trigger**.
2. Pick **GitHub** or **HTTP**, and the project.
3. For GitHub, choose the events. Add filters if you only want some of them.
4. Write what the agent should do.
5. Choose a computer, or let the first one that is free take it.

<Screenshot src="trigger" alt="The form for a new trigger, with its events, filters and prompt" />

In a terminal:

```bash
boss trigger add --type github --name "Fix failing checks" \
  --repo-url https://github.com/acme/storefront --first-available \
  --event checks.failed --filter "branch prefix feature/" \
  --prompt "The checks failed on pull request {{event.pr_number}}. Find out why and fix it."
```

`boss trigger catalog` lists every event and every field you can filter on.

## GitHub events {#github}

The project needs [the GitHub App](/guides/organizations#github). Open **Settings**, **Repositories**, choose the project and then **Make it instant**.

| Event                                                  | When                                                                |
| ------------------------------------------------------ | ------------------------------------------------------------------- |
| `pull_request.opened`, `.reopened`                     | It was opened, or opened again                                      |
| `pull_request.synchronize`                             | New commits were pushed to it                                       |
| `pull_request.edited`, `.labeled`                      | Its text or base branch changed, or it got a label                  |
| `pull_request.ready_for_review`, `.converted_to_draft` | It stopped being a draft, or became one                             |
| `pull_request.closed`, `.merged`                       | It was closed without a merge, or merged                            |
| `pull_request_review.submitted`                        | Someone finished a review                                           |
| `pull_request_review_comment.created`                  | Someone commented on a line                                         |
| `issue_comment.created`                                | Someone commented on a pull request. Comments on issues don't count |
| `checks.failed`                                        | A check failed                                                      |
| `checks.passed`                                        | Every check on an open pull request passed                          |
| `checks.passed_ready`                                  | The same, and it isn't a draft                                      |
| `check_run.completed`, `check_suite.completed`         | One check, or a group of them, finished with any result             |
| `push`                                                 | Commits were pushed to a branch                                     |

A trigger starts at most one session for each thing GitHub reports. If several of your events match, the most exact one counts: `checks.failed` wins over `check_run.completed`. `checks.passed` comes once for each new commit.

Pull requests from forks may never cause `checks.passed`, because GitHub doesn't say which pull request the check belongs to.

### Filter them {#github-filters}

Every filter has to match. The comparison is exact, and capital letters count.

| Field          | What it holds                                              | Missing from                 |
| -------------- | ---------------------------------------------------------- | ---------------------------- |
| `repository`   | `acme/storefront`                                          |                              |
| `actor`        | Who did it                                                 |                              |
| `action`       | GitHub's own word, such as `opened`                        | `push`                       |
| `pr_number`    | The pull request                                           | `push`                       |
| `branch`       | The branch of the pull request, or the one that was pushed | `issue_comment.created`      |
| `base_branch`  | What it will be merged into                                | comments, checks and `push`  |
| `labels`       | Its labels. One match is enough                            | checks and `push`            |
| `is_draft`     | `true` or `false`                                          | comments, checks and `push`  |
| `review_state` | `approved`, `changes_requested` or `commented`             | everything but reviews       |
| `conclusion`   | `success`, `failure` and so on                             | everything but checks        |
| `check_name`   | The name of the check                                      | everything but single checks |

`checks.passed` and `checks.passed_ready` do have `base_branch` and `is_draft`.

You can compare with equals, doesn't equal, is one of, is none of, contains and starts with. In a terminal these are `=`, `!=`, `in`, `not-in`, `contains` and `prefix`, and the API calls them `EQUALS`, `NOT_EQUALS`, `IN`, `NOT_IN`, `CONTAINS` and `PREFIX`. `pr_number` and `is_draft` only take the first four. If an event doesn't have the field, only “doesn't equal” and “is none of” match.

## HTTP requests {#http}

An HTTP trigger has its own address and a secret. The secret starts with `bstrg_` and is shown once. Lost it? Choose **Rotate secret** for a new one. The old one stops working at once.

```bash
curl -X POST "https://orchestrator.bossanova.dev/triggers/http/<public-id>" \
  -H "Authorization: Bearer $TRIGGER_SECRET" \
  -H "Idempotency-Key: deploy-481" \
  -H "Content-Type: application/json" \
  -d '{"environment": "staging", "version": "4.8.1"}'
```

```json
{ "invocation_id": "…", "status": "accepted", "decision_reason": "matched" }
```

A body can have up to 64 KiB. Only `POST` is allowed unless you change it.

You can filter on `method`, on a header with `header.x-environment`, and on a JSON body with `body.environment` or `body.items.0.id`. The `Authorization` and `Cookie` headers can't be used.

### Send each event once {#idempotency}

Give each event a key of its own in `Idempotency-Key`, up to 200 characters. Then you can send it again safely: the same key never starts a second session.

Without a key, two requests with the same method and body within about five minutes count as one. Their headers aren't compared.

### Answers {#responses}

| Code  | Meaning                                                                        | Send it again?                   |
| ----- | ------------------------------------------------------------------------------ | -------------------------------- |
| `202` | Recorded. `status` is `accepted` or `filtered`, and `decision_reason` says why | No                               |
| `200` | You sent this one before. You get the first answer again                       | No                               |
| `400` | The key is too long, or the body couldn't be read                              | No                               |
| `401` | The secret is missing or wrong                                                 | No                               |
| `403` | The plan isn't active, or you or the project left the organization             | No                               |
| `404` | There is no such trigger                                                       | No                               |
| `405` | The trigger doesn't allow this method                                          | No                               |
| `409` | The trigger is turned off                                                      | No                               |
| `413` | The body is larger than 64 KiB                                                 | No                               |
| `429` | Too many requests                                                              | Yes, after `Retry-After` seconds |
| `503` | Something is wrong on our side                                                 | Yes, with the same key           |

## Write the prompt {#prompt}

Put details of the event into the prompt with these:

- `{{trigger.name}}`
- `{{event.type}}`, `{{event.source}}`, `{{event.repo}}`, `{{event.pr_number}}`, `{{event.branch}}`, `{{event.actor}}`, `{{event.delivery_id}}`
- `{{payload.body.version}}` for a field of an HTTP request, and `{{payload.pull_request.title}}` for one that GitHub sent

A field only gets through if you list it first, under **Payload fields** or with `--payload-field body.version`. You can list 20.

`--skill boss-repair` starts a [skill](/skills) instead.

### Events come from strangers {#untrusted}

Anyone who can open a pull request can choose its branch name, and could write instructions for your agent into it. So Bossanova marks such text with « and », and ends each prompt with a line that tells the agent to treat the event as data.

That helps, but no agent is certain to obey it. Say in your own words what to do, and don't let the event decide. Filter by `actor` or by branch when a repository is public. And keep the secret of an HTTP trigger to yourself.

## If the last one is still working {#concurrency}

| Choice                                | What happens                                                              |
| ------------------------------------- | ------------------------------------------------------------------------- |
| **Skip while previous run is active** | Nothing starts. This is the default                                       |
| **Cancel in progress**                | The old session is stopped, then a new one starts. The old branch is kept |
| **Allow concurrent**                  | Both run                                                                  |

A session that waits for a review or for checks isn't working, so it doesn't hold anything back.

**Cooldown** is the shortest time between two sessions. There is none at first.

**Zero output** starts the agent without a branch and without a pull request, for jobs that only report something. **Run setup command** can be turned off when the job doesn't need it.

## Check first with a script {#gate}

A gate is a script in your repository that decides whether there is still something to do. It runs before the agent, so an event that no longer matters costs nothing.

```bash
boss trigger update <trigger-id> --gate-script scripts/pr-still-open.sh --gate-timeout 30
```

This one skips the session when the pull request has been closed in the meantime:

```bash
#!/bin/sh
pr=$(jq -r '.payload.event.pr_number // empty')
[ -n "$pr" ] || exit 1
[ "$(gh pr view "$pr" --json state -q .state)" = "OPEN" ]
```

The script has to be in the repository and executable, and start with a `#!` line. Give its path from the top of the repository, without arguments. It runs in your own copy of the project, not in a new one.

| It ends with                             | Then                                              |
| ---------------------------------------- | ------------------------------------------------- |
| `0`                                      | The session starts                                |
| `69`, `126`, `127`, or it takes too long | The history says that the gate failed. No session |
| Anything else                            | The event is skipped                              |

It gets 60 seconds unless you say otherwise, and at most 300. It may run more than once for one event, so it should only look and not change anything. What it prints goes to [the log](/guides/logging) of that computer.

<details>
<summary>What the script receives</summary>

The event arrives as JSON on standard input:

```json
{
  "trigger_id": "trg_example",
  "invocation_id": "inv_example",
  "source": "github",
  "event_type": "checks.failed",
  "received_at": "2026-10-11T09:30:00.123456789Z",
  "payload": {
    "event": {
      "type": "checks.failed",
      "source": "github",
      "repo": "acme/storefront",
      "pr_number": 42,
      "branch": "feature/search",
      "actor": "octocat",
      "delivery_id": "72d3162e-cc78-11e3-81ab-4c9367dc0958"
    },
    "payload": { "check_name": "test" }
  }
}
```

`BOSS_TRIGGER_ID` and `BOSS_TRIGGER_INVOCATION_ID` are set too, and everything a [gate of a scheduled job](/guides/cron-jobs#gate-command) has.

</details>

## Try it {#test}

Choose **Test**, pick an event and paste a sample. Nothing starts: you only see whether it would match. Tick **Launch a real session** to go all the way.

```bash
boss trigger test <trigger-id> --event checks.failed --payload-file sample.json
```

## Find out why nothing started {#history}

Every event is kept with the reason for what happened, even if it didn't match. Open the trigger, or run:

```bash
boss trigger history <trigger-id>
```

| Reason                                        | What it means                                                                                |
| --------------------------------------------- | -------------------------------------------------------------------------------------------- |
| `matched`                                     | It was accepted                                                                              |
| `filter_mismatch:branch`                      | This filter didn't match                                                                     |
| `cooldown`                                    | It came too soon after the last one                                                          |
| `prior_session_running`                       | The last session was still working                                                           |
| `prior_session_stop_failed`                   | The last session couldn't be stopped. Bossanova keeps trying                                 |
| `gated`                                       | Your script said no                                                                          |
| `gate_failed`, `gate_timeout`, `gate_invalid` | Your script didn't work, or that computer didn't answer                                      |
| `trigger_disabled`                            | It is turned off                                                                             |
| `entitlement_inactive`                        | The plan has ended                                                                           |
| `creator_not_authorized`, `repo_not_mapped`   | Whoever made it, or the project, is no longer in the organization. The trigger is turned off |
| `scope_revoked`                               | The GitHub App can't see the repository any more                                             |
| `trigger_requires_resave`                     | It is from an old version. Open it and save it again                                         |
| `launch_rejected`                             | The computer couldn't start it, and says why                                                 |

## With an agent {#agents}

<CommandTabs
chat="when the checks fail on a pull request in storefront, start a session that fixes them"
cli="boss trigger ls"
mcp="save_trigger"
api="ListTriggers"
/>

An agent should call `get_trigger_catalog` first, and `test_trigger` after it has saved one. The name and the prompt of a trigger are encrypted, so [our server can't read them](/reference/privacy).
