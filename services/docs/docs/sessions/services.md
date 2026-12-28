---
title: Try a session's work
description: Run a session's version of your app and open it in a browser, on this computer or from your phone.
---

Before you merge, you may want to click through the change yourself. Give your project a **serve command**, and every session can run its own version of the app.

## Set the command {#command}

<CommandTabs
app="**Settings**, **Repositories**, your project, **Serve**."
cli={`boss repo update <repo-id> --serve-script "make serve"`}
/>

It runs in the session's own folder. It should keep running until it is stopped.

## Start it {#start}

<CommandTabs
app="Open the session, click **▶** beside its name and choose **Start serving**."
cli="boss session serve start <session-id> --wait 30s"
/>

<Screenshot src="services-menu" alt="The Services menu of a session, with a link to its web app and Stop serving." />

Agents can start it too, to look at their own work. If the command stops by itself, the menu says why.

## Get links in the menu {#links}

Bossanova doesn't know which address your app uses, so your command has to say. It writes a small JSON file to the path in `BOSS_SERVICES_FILE`:

```bash
#!/bin/sh
PORT=$((3000 + $(printf %s "$BOSS_SESSION_ID" | cksum | cut -d' ' -f1) % 1000))
URL=$(tailscale serve --bg --https="$PORT" "$PORT" | grep -o 'https://[^ ]*')

echo "{\"Web app\": \"$URL\"}" > "$BOSS_SERVICES_FILE.new"
mv "$BOSS_SERVICES_FILE.new" "$BOSS_SERVICES_FILE"

exec npm run dev -- --port "$PORT"
```

This example picks a port for each session, so that two can run at once, and uses [Tailscale](https://tailscale.com/kb/1312/serve) to make an address that works from your phone. Any tool that gives you an `https` address will do.

The rules for the file:

- One object, with names and addresses. Up to 16 of them, and up to 64 KB.
- Addresses start with `https://` and have no user name or password in them.
- Names are up to 32 letters, digits, spaces, dots, dashes and underscores.

Bossanova reads the file every two seconds, so you can add a link later. The links disappear when the command stops.

## What the command gets {#variables}

| Variable             | What it is                     |
| -------------------- | ------------------------------ |
| `BOSS_SESSION_ID`    | The session's ID               |
| `REPO_DIR`           | Your own folder of the project |
| `WORKTREE_DIR`       | The session's folder           |
| `BOSS_SERVICES_FILE` | Where to write the links       |

## Look at the files instead {#files}

Every session has an ordinary folder that you can open in your editor. In the terminal app, open the session and press **t** for a terminal in it. [Where sessions keep their files](/concepts/worktrees#where).
