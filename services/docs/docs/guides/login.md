---
title: Sign in
description: Sign in to Bossanova in the Mac app, in a terminal or on a server without a screen, and what changes when you sign out.
slug: /guides/login
---

You only need an account to use more than one computer, your browser, your phone or a team. On a single computer, everything works without one.

## In the apps {#apps}

Choose **Sign in** in the Mac app, the iPhone app or at [app.bossanova.dev](https://app.bossanova.dev). Your browser opens, and you are back in the app when you are done. The first time, one of your computers also [lets the new device in](/computers/devices). That takes a few seconds.

## In a terminal {#cli}

```bash
boss login
```

It shows a short code and a link, and opens the link if it can. Check that the code is the same and approve it.

The link works on any device. So if you are on a server without a browser, open it on your phone.

:::warning
Approving a code lets a computer into your account. Only approve one that you asked for yourself just now.
:::

In [the terminal app](/apps/terminal), press **l** on the home screen.

## Am I signed in? {#confirming-it-worked}

```bash
boss auth-status
```

| It says             | Meaning                                                 |
| ------------------- | ------------------------------------------------------- |
| `Logged in.`        | All good                                                |
| `Not logged in.`    | Run `boss login`                                        |
| `Sign in required.` | The old sign-in no longer works. Run `boss login` again |

## Next, a recovery phrase {#recovery}

After you sign in for the first time, Bossanova offers you a recovery phrase. Take it. If you lose all your devices, [the phrase](/computers/devices#recovery) is the only way to read your sessions again.

## Sign out {#signing-out}

In the web app and on the Mac, open the **Bossanova** menu at the top left and choose **Log out**. On the iPhone, it is **Settings**, then **Sign out**. In a terminal, run `boss logout`.

The computer stops sending anything to Bossanova. Its sessions go on, and you can still use them there. It stays on your list of computers, so [remove it](/guides/remote-daemons#remove) if you won't use it again.

If you are offline, you are signed out all the same. The old access then ends by itself within 30 days.

## If it doesn't work {#problems}

- **The code ran out.** Start again. You get a new one.
- **No browser opened.** Open the link by hand.
- **It never finishes.** Your network may block `api.workos.com`, which handles the sign-in. Try another network. Also make sure that the clock of the computer is right.
- **"Free covers 1 computer."** You are signed in, but you see another computer on your phone and in the browser. [Switch to this one](/computers/plans#second-computer).
- **"Cloud access status unavailable."** We couldn't look up your plan just now. Everything on this computer works. Try again later.
