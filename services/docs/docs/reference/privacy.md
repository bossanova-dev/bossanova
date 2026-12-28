---
title: Privacy
description: What bossd sends to Boss Cloud, what is encrypted, what our servers read and record, and how to disconnect.
---

# Privacy

This page says what Bossanova does with your data: what `bossd` sends to Boss
Cloud, what Boss Cloud reads and records, which third parties are involved and
how to disconnect. The [Security](https://bossanova.dev/security) page has the
full lists.

## TL;DR

- Signed out, `bossd` sends Boss Cloud nothing unless you turn on event tracing
  or error tracking. Both are off by default.
- Signed in, `bossd` syncs your sessions. Terminals, chats and session details
  are encrypted on your machine for your approved devices, and Boss Cloud has no
  key for them. This is on by default. A full-content session webhook is the
  exception: it sends us session titles and branch names.
- Routing needs some plain text, such as IDs, repository web addresses, tracker
  issue keys and session state.
- Our servers record what you do through the hosted service in PostHog. No
  setting turns that off.
- A hosted proof page is encrypted, but its link, key included, goes into the
  pull request and passes through Boss Cloud. So does the check's summary, in
  plain text, and at times it quotes lines of your code.
- The agent plugin talks to its provider directly: Claude Code talks to
  Anthropic, and OpenAI Codex CLI talks to OpenAI. Boss Cloud is not in that
  path. A Claude session on an account you added goes through a proxy on your
  own machine first.
- Bug reports (the `ctrl+g` modal) leave your machine only when you press
  _Submit_.
- The iPhone app sends a crash report when it crashes or freezes. You can turn that
  off. See [What the iPhone app sends](#what-the-iphone-app-sends).
- The hosted web app sends nothing to PostHog or Sentry. See
  [What the web app records](#what-the-web-app-records).

## Identity (WorkOS)

`boss login` runs the WorkOS device-code flow. Bossanova reads exactly
two identity fields from WorkOS:

- `user.id`: the WorkOS user ID.
- `user.email`: the email address WorkOS holds for the user.

Plus an `access_token` (a WorkOS JWT) and a `refresh_token`. None of
this is hand-rolled. It's a vanilla OAuth 2.0 device-code exchange.

The tokens are stored locally via `keyringutil`: macOS Keychain on
macOS, libsecret on Linux, encrypted file backend in containers. The
refresh token is never sent to Boss Cloud. The access token is sent as a
`Bearer` header so Boss Cloud can verify it against WorkOS.

Boss Cloud receives the email on first contact and uses it to
JIT-create the user row if one doesn't already exist. The Bossanova
code never asks WorkOS for additional profile data beyond what
arrives in the device-code response.

## What `bossd` sends to Boss Cloud

While you are signed in, `bossd` registers the machine and keeps a stream open
to Boss Cloud. It sends the machine's name, a daemon ID and public key, and an ID
and web address for every repository you added, private ones included. Then it
sends your sessions as they change.

| Data                                                                  | Does Boss Cloud read it?                                                                                                                                |
| --------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Session titles, prompts, paths and PR URL                             | No. Encrypted. A full-content session webhook is the exception: it sends us titles.                                                                     |
| Chat transcripts, terminal output and what you type                   | No. Encrypted, and sent while you have one open in a browser.                                                                                           |
| The question a waiting agent asked, up to 200 characters              | No. Encrypted, and sent with the session list, even with `cloud_control` at `private`.                                                                  |
| Note text and scheduled job prompts                                   | No. Encrypted. Job names, schedules, time zones, models, note tags and last error lines are readable.                                                   |
| Credentials of agent accounts you add                                 | No. Encrypted. Provider, status and plan are readable, and so is an account's label when you switch to it from the web app.                             |
| IDs, owner, repository, state, times, PR number and counts            | Yes.                                                                                                                                                    |
| Repository names, web addresses and branch names                      | Yes.                                                                                                                                                    |
| Tracker issue titles, branch names, links and states                  | No. Encrypted. Issue keys, PR numbers and search words are readable, and the link and branch name of an issue you start a session from.                 |
| Label names, the worktree folder and installed plugin paths           | Yes.                                                                                                                                                    |
| Short status and error lines about a session                          | Yes. They include file paths and checklist lines at times.                                                                                              |
| What you type into web app forms for your machine                     | Some of it: renamed titles, labels, callback messages, send-back notes, search filters, repository scripts, API keys and refreshed account credentials. |
| Setup output while a session is created, and a trigger's check script | Yes.                                                                                                                                                    |

Chat messages, answers, new session titles and prompts, and the credentials of an
account you add from the web app are encrypted.

See [what the relay can and cannot see](https://bossanova.dev/security#relay)
for the whole list, including inbound triggers and session webhooks.

Encryption covers what `bossd` sends while **Encryption required** is on, which
is the default. Only a local command turns it off. With it off, or once you
approve the hosted MCP server as a device, our servers see what that machine
sends them. See [Encryption required](./settings.md#cloud-control).

There is one exception. If you, or a teammate in an organization that shares
sessions, set a [session webhook](../guides/webhooks.md#content-modes) to full
content, a machine with `cloud_control` at `full`, the default, also sends that
organization's session titles and branch names unencrypted. Our relay tells the
machine which organizations asked, so whoever controlled the relay could ask for
them too. A machine set to `read-only` or `private` refuses.

In an organization, teammates read your repository notes, and your sessions and
terminals if the organization turns on session sharing.

`bossd` does not upload your repository or shell history. Code goes with what you
open in a browser (encrypted), and with the proof pages and check summaries
verify publishes. Output such as setup logs sometimes quotes it.

## Terminals and chats in the web app

When you open a session in the web app, Boss Cloud relays a second stream to
your daemon. `bossd` encrypts terminal output and chat transcripts for your
approved device, and your browser encrypts what you type. Boss Cloud passes the
ciphertext on. Closing the pane ends the stream. The tmux session underneath is
unaffected.

## Proof pages

Verify publishes proof pages to our hosting when you are signed in and your
organization has hosting on. A page holds code excerpts, screenshots and
recordings, and is stored encrypted. Verify puts the page's link, key included,
in the pull request's proof comment and check run, so anyone who reads the pull
request has the key. The check run goes through Boss Cloud, so we receive the key
and the check's summary too. The summary is plain text to us, and at times it
quotes lines of your diff. We do not store or log the key. We also see each file's name and
size. See
[where the page key goes](../guides/organizations.md#where-the-page-key-goes).

An organization owner runs `boss proof hosting off` to stop the uploads. The
check still goes through Boss Cloud unless the repository's `.boss-skills.json`
sets `proofDefaults.fallback` to `none`. Pages are deleted after the pull request
closes, or after 90 days.

## What the web app records

The hosted web app at app.bossanova.dev sends nothing to PostHog or Sentry. Neither
service receives your pageviews, clicks, form input, feature use, identity or
browser errors from it.

The web app does use:

- **Cloudflare Web Analytics**, which our hosting provider adds, to measure page
  loads.
- A **first-touch cookie**, `bossanova_ft`, which records how you first arrived.
  The web app sends it to Boss Cloud on each page load until one request
  succeeds. We store it when your account is created.

## What the iPhone app sends

When the iPhone app crashes or freezes, it sends us a report through Sentry. The
report holds:

- where in our code it happened, and what iOS said about it. Anything in quotes,
  web addresses, file paths and email addresses are removed first.
- the iPhone's model and the iOS and app versions.
- a random ID for that install, which is not linked to your account.
- the country or region, which Sentry works out from the internet address. We don't
  keep the address.

It never holds your sessions, messages, files, screens or account. The app sends
nothing when it runs normally, and no usage analytics.

This is on by default. Turn it off under **Settings → Preferences → Send crash
reports**. Apple collects its own crash reports as you set in iOS.

## What our servers record

Boss Cloud records sign-up, checkout, billing and cloud actions in PostHog,
linked to your account ID or email address, and its own errors in Sentry. That
happens on our servers, not in your browser, and no setting turns it off. It
also records that a bug report was submitted.

The web app used to send us a Google Analytics identifier when an account was
created. For those accounts, our servers still send Google Analytics an event when
you start a trial, subscribe or get a refund. The event carries that identifier and
an opaque account identifier, never your email address.

## Local software telemetry

`boss` and `bossd` send no telemetry unless you turn on event tracing (usage
analytics, in PostHog) or error tracking (crash reports, in Sentry). Both are off
by default. With event tracing on and a signed-in account, events from the
Terminal UI (TUI) and CLI are linked to your email address.

## Bug reports (opt-in, `ctrl+g`)

The TUI's `ctrl+g` modal builds a report payload and posts it to Boss Cloud.
`ctrl+b` remains a temporary deprecated alias outside tmux. The payload
always contains your comment, `BossVersion`, `BossCommit`, `Os`, `Arch` and
`Terminal` (the `TERM` env var). The rest is included only if you tick it
before you submit:

- `DaemonStatuses`: a small map of daemon IDs to status strings.
- `CurrentSession` and a slim summary of every other active session (id,
  repo id, title, state, PR number, PR URL, updated_at).
- `BossLogTail`: the **last 200 lines** of the boss TUI log file.
- `BossdLogTail`: the **last 200 lines** of the bossd daemon log file.

Logs may contain anything zerolog wrote, including paths, error
messages, and the occasional pasted shell command. They do **not**
contain chat transcripts or model outputs.

When `boss login` is current, the access token is attached as a Bearer
header so Boss Cloud can record the report against your WorkOS
identity. If you're not logged in, the report goes through anonymously.

The bug-report modal flow is the only path that submits a bug-report payload.
Bossanova does not auto-submit reports on crash, on panic, on stream
failure, or on plugin error.

## Local data

| Path                                                    | What lives there                                                                                                                         |
| ------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------- |
| `~/Library/Application Support/bossanova/bossd.db`      | The bossd SQLite database: repos, sessions, chats, attempts and chat transcripts. macOS path; Linux uses `~/.config/bossanova/bossd.db`. |
| `~/Library/Application Support/bossanova/settings.json` | Global settings; per-repo settings live in the bossd database.                                                                           |
| `~/.bossanova/worktrees/<repo>/<session>/`              | Git worktrees, one per session. The agent's working tree.                                                                                |
| `$XDG_STATE_HOME/bossanova/logs/{boss,bossd}.log`       | Rotated log files. Defaults to `~/.local/state/bossanova/logs/`.                                                                         |
| OS keychain (Keychain / libsecret)                      | WorkOS tokens, this machine's private keys and agent account credentials. Without a system keychain, an encrypted file backend.          |

Transcripts stay in the database. With encryption on, Boss Cloud receives them
encrypted when you open a chat in a browser, and does not store them.

## Third parties

Bossanova doesn't proxy most third-party traffic (the one exception is
the local failover proxy described below, for Claude sessions on accounts
you added). The agent and plugins talk to their
respective services directly:

- **Anthropic** (Claude Code): every chat message sent to the agent
  goes from your local `claude` process to `api.anthropic.com`. Boss
  Cloud is not in that path. See Anthropic's privacy policy for what
  they do with the prompts. (For a session on an account you added, this
  traffic first passes through a loopback proxy on your own machine unless
  you've disabled the local failover proxy or managed accounts; see below.)
- **OpenAI** (Codex CLI): every chat message sent to a Codex session
  goes from your local `codex` process to OpenAI. Boss Cloud is not in
  that path. See OpenAI's privacy policy for how they handle prompts.
- **GitHub:** the bundled session tooling shells out to `gh`. Whatever
  scopes your `gh auth login` token has, the agent gets too. With our
  GitHub App installed, webhooks flow GitHub → Boss Cloud → bossd, and
  Boss Cloud reads them to route them. When you open the TUI it also asks GitHub
  for the latest release, unless it got an answer in the last day. `boss upgrade`
  asks too. The request carries your GitHub token if one is set up.
- **Linear:** the `linear` plugin talks to `api.linear.app` directly, using the
  API key stored on the repo. `bossd` and your agents also use that key to change
  ticket states, labels and comments and to attach plans. `boss init` uses
  `LINEAR_API_KEY` when it is set.
- **Sentry:** the `sentry` plugin talks to `sentry.io` directly, using
  the API token and organization slug stored on the repo. It only reads
  issues (when you open the new-session picker); it never writes back to
  Sentry. Boss Cloud is not in that path.
- **WorkOS:** the auth flow above. WorkOS sees the device-code
  request, the device-code completion, and any subsequent token
  refreshes.
- **Third-party model vendors** (only if you add one): a Claude account
  added with `boss account add --upstream` sends that session's traffic to
  the vendor you named instead of to Anthropic. See
  [Third-party upstreams](#third-party-upstreams).

If you uninstall a plugin, its third-party calls stop with it.

## Local failover proxy (on by default)

Bossanova can transparently switch a Claude session to another of your
accounts when Anthropic returns a rate-limit (`429`) or auth (`401`)
response, without visibly restarting the session. This is powered by a
local reverse proxy (config key `managed_accounts.failover_proxy_enabled`,
**default on**). It runs entirely on your own machine, bound to
`127.0.0.1` only: Boss Cloud is never in the path, and no traffic leaves
your machine that wouldn't already go to `api.anthropic.com`.

It applies to sessions on accounts you added, whenever
`managed_accounts.enabled` is true (itself the default):
`bossd` points the `claude` subprocess at the loopback proxy via
`ANTHROPIC_BASE_URL` (**overriding** any custom `ANTHROPIC_BASE_URL` you set
yourself for Claude sessions) and the proxy forwards to
`api.anthropic.com`. If you point Claude at a custom endpoint (a corporate
gateway or Bedrock), turn the proxy off (see below); left on, it would
redirect that traffic to `api.anthropic.com` instead. The proxy forwards
your requests over TLS; on a `429`/`401` it swaps the `Authorization`
bearer to your next account and replays the request.

**Interactive sessions and the sentinel API key.** The interactive Claude
REPL authenticates only from your login keychain (it ignores the account
credential `bossd` injects), so managed accounts and rotation would
otherwise never take effect for an interactive chat. To make an interactive
chat actually run on the account `bossd` bound it to, `bossd` injects a
**fixed, non-secret sentinel** `ANTHROPIC_API_KEY` for proxied Claude
sessions. That key overrides the keychain and routes every request through
the loopback proxy as an `x-api-key` request; the proxy **strips** the
sentinel key and substitutes the bound account's OAuth bearer before
forwarding; the sentinel key never reaches `api.anthropic.com`. Because the
credential upstream receives is the OAuth bearer, **billing follows your
subscription**, not pay-per-use API/console billing. `bossd` also pre-seeds
a one-time approval for that key in `~/.claude.json`
(`customApiKeyResponses.approved`, merged non-destructively) so sessions
don't prompt to approve it. Because the proxy resolves the bound account's
OAuth bearer server-side, `bossd` does **not** also inject
`CLAUDE_CODE_OAUTH_TOKEN` into a proxied subprocess; that would be dead
weight and would trip Claude Code's "Both `CLAUDE_CODE_OAUTH_TOKEN` and
`ANTHROPIC_API_KEY` set" warning without changing the auth actually used.

The status header labelled **"API Usage Billing"** is **cosmetic**: it
reflects the client's belief about `ANTHROPIC_API_KEY`, not the auth actually
used. The real billing is your subscription, via the OAuth bearer the proxy
substitutes. (If the machine also has a `claude.ai` keychain login, Claude
Code may still show a "Both claude.ai and `ANTHROPIC_API_KEY` set" warning;
that too is cosmetic; the proxy resolves the auth.)

To opt out of the sentinel-key behavior, disable
`managed_accounts.failover_proxy_enabled` or `managed_accounts.enabled`
(below); interactive Claude then runs under your keychain login exactly as
before.

How to **opt out**:

- `managed_accounts.failover_proxy_enabled: false` turns the proxy off
  while leaving account rotation itself on: a capped session still moves
  to another account, it just does so by respawning rather than by a
  transparent mid-request swap.
- `managed_accounts.enabled: false` turns off all managed-account
  behavior (rotation and the proxy both) and Claude sessions run under
  your terminal's own login exactly as before this feature existed.

Because it's on by default, it's worth understanding the trade-off it
introduces: a deliberate auth-MITM on your own credentials, and a single
point of failure in the request path.

- **Auth-MITM.** The proxy terminates your own Claude auth traffic
  in-process and re-signs it with a different account's OAuth bearer. That
  is a deliberate machine-in-the-middle on your own credentials. Tokens are
  held only in memory for the duration of a request and are never written
  to logs, but the proxy does see every request your `claude` process makes.
- **Single point of failure.** The proxy sits in the hot request path, so a
  bug or crash in it can degrade or break Claude requests for the session.
  Injection is gated on both `managed_accounts.enabled` and
  `failover_proxy_enabled`, and on top of that it's liveness-gated (the
  `ANTHROPIC_BASE_URL` override is only injected once the proxy has actually
  bound its loopback port); a construction/bind failure is non-fatal to
  `bossd` and just leaves every session on the direct `api.anthropic.com`
  path. But once a session's subprocess has picked up the override, the
  proxy is a new dependency in that path for the life of the session.
  Known limitation: the proxy binds an ephemeral loopback port that is baked
  into the running `claude` subprocess at spawn. If `bossd` restarts (or the
  proxy dies) mid-session, an already-running subprocess still points at the
  old port and its requests fail until the session is restarted; it does not
  transparently re-home to a new port or to the direct path on its own.
  Restarting the session (or opting out via the flags above, which drops the
  override) restores the direct `api.anthropic.com` path. Relatedly, after a
  failover the swapped account's bearer is held in memory for the rest of the
  session; if that token later expires it surfaces as an auth (`401`)
  failover rather than a silent token refresh, which rotates the session to a
  further account.

With the proxy off (or managed accounts off entirely), Claude talks to
`api.anthropic.com` directly exactly as described above and none of this
applies.

## Third-party upstreams

A Claude account also accepts another vendor's
Anthropic-compatible endpoint, such as DeepSeek (see
[Account Rotation](../guides/account-rotation.md#third-party-upstream-accounts)).
Nothing goes to such a vendor unless you add an account for it and bind a
session to that account by name.

- **Vendor egress.** Your code and prompts go to the vendor. Everything Claude Code sends in
  a session bound to such an account (your prompts, the files it reads, tool
  output and diffs) goes through the local failover proxy to the vendor's
  endpoint, under the vendor's privacy policy and retention terms. The proxy sends
  none of it to Anthropic or Boss Cloud.
- **Quota reads.** While a Z.ai account is active, `bossd` asks Z.ai how much of
  the plan is used, on the same schedule as your other accounts. The request
  carries the key and nothing from your work, and goes only to Z.ai.
- **Data residency.** Some vendors process and store data outside your
  country. DeepSeek, for example, is operated from the People's Republic of
  China, where its terms and local law govern access to what you send. Do not
  bind a session for a repository you are not allowed to send there.
- **Key custody.** The vendor key is stored in your OS keyring and held in
  `bossd` memory while a request is forwarded. It is never put in the session's
  environment and never sent to Anthropic. While you are signed in, the account
  syncs to your other enrolled daemons with the key sealed end to end. Boss Cloud
  sees that the account exists, but not the key. See
  [third-party upstream accounts](../guides/account-rotation.md#third-party-upstream-accounts).
- **Request rewriting.** The proxy replaces the request's auth header
  with the vendor key and maps the requested Claude model to the vendor's
  model. It does not log request bodies.
- **Add-time check.** Adding an account sends one request. To check the key, `bossd` sends one
  minimal request (`max_tokens: 1`, no repository content) to the endpoint
  when you add or test the account.

## Retention

bossd retains everything locally indefinitely (including archived
sessions until you delete them). Worktrees stay until you remove them
or run `boss archive <session-id>` (which removes the worktree but
keeps the branch).

For Boss Cloud:

- When a daemon disconnects, Boss Cloud deletes its session rows after a short
  wait. The machine stays on your account until you remove it.
- Bug reports stay until you delete your account.
- Boss Cloud does not duplicate WorkOS profile storage; it re-validates
  JWTs against WorkOS on every connect.

## Deleting your account

In the iPhone or Mac app, or on the web, open
**Settings → Profile → Delete account**. The page lists what happens before you
agree. You sign in once more to show it's you, and the account is deleted
straight away. Nobody restores it afterwards.

Boss Cloud deletes your profile, devices, tokens, views, scheduled jobs,
triggers, webhooks, bug reports, proof pages and mailing list entry, and your
WorkOS user. Any plan you pay for ends, and the time left is not refunded. An
organization with nobody else in it is deleted. You leave the others, and they
carry on. If you are the only owner of an organization that has other members,
the page asks you to give it another owner first.

These stay:

- **Your computers:** your sessions, agents and code. The computers are
  signed out.
- **Stripe:** records of past payments and subscriptions, with your email
  address. If you sign up again with that address, we look there to see whether
  you already had a free trial.
- **PostHog, Google Analytics:** the usage events already recorded, as
  described in [What our servers record](#what-our-servers-record).
- **Boss Cloud:** a one-way hash of your WorkOS user ID, so that a machine
  still holding an old sign-in does not bring the account back, and an audit
  entry that says an account was deleted.

## The opt-out path

While you are signed out, `bossd` sends Boss Cloud nothing unless you turn on
event tracing or error tracking, both off by default. `boss logout` signs a
running daemon out without a restart.

To keep a daemon from connecting even while you are signed in, set
`BOSSD_ORCHESTRATOR_URL=""` (an explicit empty string) in the environment that
launches `bossd`:

- No bidi stream is opened. No snapshots, no deltas, no terminal
  attaches.
- No registration request is sent.
- The TUI keeps working. Boss talks to bossd over the local Unix
  socket.
- The bundled plugins keep working. They subscribe to bossd events
  over local gRPC.
- The web app can't see your sessions.

This is reversible. Unset the variable (or set it to a URL) and restart
`bossd` to reconnect.

## See also

- [Security and Permissions](./security-and-permissions.md): what an
  agent session can touch on your machine, the `dangerously_skip_permissions`
  toggle, and the kill switches.
- [Settings: Environment overrides](./settings.md#environment-overrides): every
  `BOSS_*` / `BOSSD_*` variable, including
  `BOSSD_ORCHESTRATOR_URL` and `BOSS_REPORT_URL`.
- [Web App](../guides/web.md): what Boss Cloud's UX looks like, on
  top of the data shown above.
