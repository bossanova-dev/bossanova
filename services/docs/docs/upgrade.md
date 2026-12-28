---
title: Update Bossanova
description: Update the Mac app, the iPhone app, the terminal app and the background service, on this computer or from another one.
---

Bossanova looks for updates by itself. Your open chats carry on through an update. A scheduled run that is in the middle of something is finished first by the Mac app, and stopped by a restart from the terminal.

## Mac app {#mac}

When an update has downloaded, **Update ready** appears at the bottom of the sidebar. Click **Relaunch**. If you leave it, the app updates after you have been away for 30 minutes, and reopens where you were.

- To look for one now, choose **Check for Updates…** in the **Bossanova** menu.
- To update only when you say so, open **Settings**, **Updates**, and change **Install updates**.

No **Updates** page in Settings? Then your version is too old to update itself. [Download the app](https://bossanova.dev/download) once more.

## iPhone and Apple Watch {#iphone}

The App Store or TestFlight updates the app, depending on where you got it. The watch app comes with it.

## Terminal app {#terminal}

A line at the bottom of `boss` tells you about a new version. Press **u** to install it, then **r** to restart the background service, then quit and open `boss` again. **d** hides the message for a week, or until the next version.

If you installed with Homebrew, you can also run:

```bash
brew upgrade bossanova-dev/tap/bossanova
boss daemon restart
```

If you installed with the script:

<CommandTabs cli="boss upgrade --yes" />

That downloads the newest version, checks it and restarts the service. `boss upgrade --check` only looks, `--version` picks a particular version and `--no-restart` leaves the service alone.

If you run [the MCP server as a service](/guides/mcp#http), restart it too:

<CommandTabs cli="boss mcp install --force" />

## A computer you are away from {#remote}

In the Mac app, web app or iPhone app, open **Settings**, **Computers**, and pick the computer. Under **Bossanova** you see its version, and **Update to …** when there is a newer one. It is offline for a few seconds. The app tells you how many scheduled runs a restart would stop.

A computer that runs the Mac app is updated by that app instead.

## Check it {#verify}

<CommandTabs cli="boss version" />

`boss daemon status` shows the version of the service, which should match.
