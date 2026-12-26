---
title: Signing In
description: Sign in to Bossanova Cloud from the terminal with boss login or from the TUI with l, and confirm that it worked.
---

import CommandTabs from '@site/src/components/CommandTabs';

# Signing In

Bossanova signs in with a **device code**. The client shows you a short code and
a verification URL, you approve that code in a browser, and the client stores
the credentials it gets back. There are two front ends for the same flow: the
`boss login` command and the `l` key in the Terminal UI (TUI). They diverge
in only two places, both called out below.

## When you need to sign in

Signing in is only needed for **Bossanova Cloud**: browser access to your
sessions through the [Web App](./web.md), and pairing more than one machine to
the same account. The TUI, the daemon, worktrees, agent plugins, and the pull
request automation all work signed out.

Already signed in? Check before you start:

<CommandTabs
cli="boss auth-status"
/>

`boss auth-status` reads this machine's own credential store, so there is no
chat prompt and no MCP tool for it; the tabs record that rather than leaving it
ambiguous.

If it prints `Logged in.` you are already signed in and can stop here;
[Confirming it worked](#confirming-it-worked) explains the rest of that output.
The TUI carries the same signal in its home action bar: it offers `[l]ogout`
when you are signed in, and `[l]ogin` when you are not.

## Sign in from the CLI {#cli}

<CommandTabs
cli="boss login"
/>

`boss login` drives a browser flow on this machine, so there is no chat prompt
and no MCP tool for it either.

The command prints your code and the verification URL, then waits:

```text

Your authentication code: <your-code>

Visit: <verification-url>

Waiting for authentication...
```

Both values above are placeholders. The real code is short-lived and
single-use, and the real URL carries that same code inside it. Treat both as
credentials, and keep them out of issues, chat messages, and screenshots.

`boss login` also tries to open the verification URL in your browser. When it
cannot, it says so and leaves the URL on screen for you:

```text
Could not open browser. Please visit the URL above.
```

Open that URL and approve the code. It does not have to be this machine's
browser: the URL works from **any device** (a phone, a tablet, another
laptop), which is what makes the flow usable over SSH or on a headless box.

:::warning Approve only a code you started yourself
Approving grants a device access to your account. If a code or a verification
URL reaches you any other way (someone sends you one, or one appears that you
did not ask for), do not approve it. Approve only the code that the `boss login`
or TUI run in front of you just printed.
:::

Once you approve, polling stops and the command prints your account:

```text
Logged in as you@example.com
```

The command keeps polling until the device code's own expiry. If it runs out,
start it again for a fresh code; see
[Troubleshooting](../help/troubleshooting.md#workos-device-code-flow-times-out).

## Sign in from the TUI {#tui}

Start the TUI and press `l` on the home screen:

<CommandTabs
cli="boss"
/>

The action bar at the bottom of the home screen reads `[l]ogin` while you are
signed out and `[l]ogout` once you are signed in, so one key covers both
directions and the label tells you which one you are about to get.

The login screen shows `Requesting device code...`, then the same two values the
CLI prints, with a spinner while it waits:

```text
Your authentication code: <your-code>

Visit: <verification-url>

Waiting for authentication...
```

The action bar offers `[esc] cancel`. As on the CLI, the verification URL can be
opened on **any device**. You do not have to approve from the machine running
the TUI.

The difference that matters: here, a failed browser-open is silent. The TUI
opens the verification URL on a best-effort basis and discards the result, so
there is no `Could not open browser` line and no error message; a browser that
never appeared looks exactly like a browser you simply did not notice. Do not
wait for a warning that is never coming. If no browser window shows up within a
second or two, take the `Visit:` URL off the screen and open it yourself.

Once you approve, the TUI does not stop on a "signed in" screen. It goes
straight into checking your Bossanova Cloud account, so what you see next is a
spinner and `Loading your account...` rather than a `Logged in as ...` line. On
a paid account that check passes through to
`Bossanova Cloud is ready. Returning home...`. On a free account the TUI returns
to the home screen without asking for anything. See
[If Bossanova Cloud needs a subscription](#if-bossanova-cloud-needs-a-subscription)
for when a plan matters.

The account check is skipped only on a client with no cloud endpoint at all —
the local-only posture described in [Web App](./web.md#local-only-mode), reached
by setting `BOSSD_ORCHESTRATOR_URL` to an explicitly empty value. That page sets
it in `bossd`'s environment; the check described here is the TUI's own, so it is
this process's environment that decides it. There the screen shows
`Logged in as you@example.com` and returns home on its own.

## Confirming it worked {#confirming-it-worked}

<CommandTabs
cli="boss auth-status"
/>

A signed-in machine reports the account and how much life the current access
token has left:

```text
Logged in.
  Email: you@example.com
  Token expires: 2027-01-30T09:15:00Z
  Remaining: 23h58m12s
```

A machine that never signed in, or that has signed out, reports:

```text
Not logged in.
Run 'boss login' to authenticate with Bossanova cloud.
```

There is a third outcome this guide does not cover: `Sign in required.`, with
the account and a reason, means stored credentials that can no longer be used;
[Troubleshooting](../help/troubleshooting.md#auth-and-login) has the remedies.

In the TUI, the home action bar is the quick version of the same check:
`[l]ogout` means you are signed in.

## If Bossanova Cloud needs a subscription

Use up to two machines per organization from your browser and phone for free.
Cloud is for more machines, or a team; see
[pricing](https://bossanova.dev/pricing). Signing in on the free plan asks you to
buy nothing, and local sessions keep working either way.

A third machine signs in successfully but is not connected to Bossanova Cloud.
Both front ends say so.

### From the CLI

On a third machine, `boss login` prints its `Logged in as ...` line and then the
reason this machine was not connected:

```text
Free covers 2 machines. Start Cloud ($9 a month per seat) to add this one, or remove one of your machines with `boss daemon remove <machine>` or in the web app.
```

To start Cloud, press `u` in the TUI. An organization owner also has
**Subscribe** on the **Billing** page in the web app.

If `boss login` prints `Cloud access status unavailable:` followed by
`Bossanova Cloud requires an active subscription.`, it could not read your
account's plan. The first line gives the reason. Your credentials are still
stored: `boss auth-status` says `Logged in.`

### From the TUI

On a third machine the home screen shows the same message, ending with
`Type u to start Cloud.`

Press `u` on the home screen to open the **interactive checkout screen**. Signing
in does not open it for you. It stays there until the subscription is active or
you leave:

- It opens the checkout page in your browser. Unlike the login screen's browser
  open, this one is not silent: if it fails, the screen adds
  `Open this billing URL: ...` beneath the status line.
- It then polls your account every **3 seconds**, showing either
  `Loading your account...` or
  `Activating your subscription. This can take a few minutes...`.
- The action bar changes with the state:
  `[enter] re-open subscription page  [esc] cancel` once there is a checkout
  page to reopen, and `[enter] check again  [esc] cancel` while it waits for the
  activation to land. Every other state (the first check, creating the checkout,
  the timeout, a failure, and the success moment) shows
  `[enter] retry  [esc] cancel`. `o` re-opens the subscription page too.
- It stops waiting after **2 minutes** and shows
  `Subscription activation is taking longer than expected.` above
  `Press enter to check again or reopen checkout.` That is the wait timing
  out, not the purchase failing.
- On success it shows `Bossanova Cloud is ready. Returning home...` and returns
  to the home screen.
- If billing itself is unreachable it says so and offers
  `[enter] continue  [esc] cancel`; continuing drops you back into a working,
  local-only Bossanova. The account check at sign-in shows this too.

`[esc]` leaves the checkout screen at any point, and leaving it does not sign you
out.

## Signing out {#signing-out}

<CommandTabs
cli="boss logout"
/>

`boss logout`, or `l` in the TUI, does three things:

- It removes the stored credentials from this machine.
- A running daemon stops sending to Bossanova, without a restart. Local sessions
  keep running.
- That daemon asks Bossanova Cloud to revoke its session token, its last request
  until you sign in again. The token is refused from then on, and any connection
  still open with it closes within about a minute.

The machine stays on your account and keeps its place in your plan. `boss login`
brings it back, with a new token and no other setup.

Logout does not wait for the network. If the daemon cannot revoke the token,
because you are offline for example, you are still signed out and you see:

```text
Logged out.
This machine's session token could not be revoked on Bossanova Cloud. It expires on its own within 30 days.
```

The daemon keeps that token only in memory and drops it at logout. With `bossd`
stopped there is no token to revoke: the one it held went when it stopped, and
expires the same way.

## Where to go next

- Set up browser access in [Web App](./web.md).
- The full command table is in
  [Web App](./web.md#authentication-management).
- To point the flow at a non-production environment, set `BOSS_WORKOS_CLIENT_ID`
  and `BOSS_CLOUD_URL`; see [Settings](../reference/settings.md).
- What gets stored, and where, is in
  [Security and Permissions](../reference/security-and-permissions.md).
- If signing in fails, work through
  [Troubleshooting](../help/troubleshooting.md#auth-and-login).
