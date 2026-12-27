---
title: Web App
description: Drive your Bossanova sessions from a browser using the optional Boss Cloud web app.
---

import CommandTabs from '@site/src/components/CommandTabs';

# Web App

Bossanova ships with an optional web app at
[app.bossanova.dev](https://app.bossanova.dev) for managing your
agent sessions from a browser. It pairs with the local `bossd`
daemon over Boss Cloud, so anything you can see in the `boss` Terminal UI (TUI) you
can also see and drive from the web.

## What you can do

- **Sessions.** One page lists every active session across every daemon
  you've paired with your account, as a board with columns for **Needs
  you**, **Working** and **Idle**, or as a list. The view tabs above it
  switch between **All sessions**, **Needs you** and **Working**, and any
  view you saved. Each card shows the repository and PR, the title, the
  PR's size, its ticket, its chats and when it last changed, with the
  session's status pill at the top right.

  A card or row under **Needs you** says why instead. It is labelled
  **Question**, **Fix**, **Review** or **Merge**, shows one line naming what is
  wrong or asked, and offers one action: **Answer** a question, **Open
  conflict** (or Send to repair) for a fix, **Open proof** for a review, or
  **Merge**. The other actions are under **⋯**. **Answer** opens the choices
  over the list, so you reply without opening the chat.

  Sessions run on your machines, so the sessions of an offline machine are not
  listed. When no session is listed and a machine of yours is offline, the page
  names it and says when it last connected. Above listed sessions, one line does
  the same for a machine that last connected within the past 24 hours. The
  iPhone app, and the Mac app when it connects through Bossanova Cloud, do the
  same.

- **Session page.** Open a session to see it on one page: its **Review page** (the
  PR's review page, framed in place), its **Chats** (each chat's
  conversation, with a reply box) and its **Terminal**, plus a **Details**
  panel with its repository, PR, ticket, branch, size, checks and why it
  needs you. **Merge** sits beside them once the PR can merge. The round
  buttons at the top are pinned actions; every other action is under
  **⋯**, where you can pin it too. With a chat open, **Stop agent…** ends
  that chat's agent; your next message starts it again.
- **Chats.** A chat reads as a conversation: your messages on the right,
  the agent's replies as plain text, and its steps folded into one line.
  A question the agent asks docks above the reply box, with its options
  as one-tap answers. To give the agent files, use the paperclip, drop
  them on the reply box or paste them in. Each file uploads at once and
  shows its progress; **Send** waits for them, then the agent gets each
  file's path ahead of your message. The files go to your machine through
  Bossanova Cloud, as the conversation does, so they upload even when the
  terminal is end-to-end encrypted. **New chat** opens an empty composer
  with the agent, model and effort to start it with. **Delete chat** moves
  a chat to the session's trash: **Undo** on the toast, or **Chat trash**
  under **⋯**, puts it back. Deleted chats go for good when the session does.
- **Trash.** The sidebar's **Trash** lists archived sessions. **Restore**
  brings one back on its branch with a fresh worktree; **Delete** and
  **Empty trash** remove sessions and their chats for good, and delete each
  local branch unless it holds commits that are not anywhere else. A session
  archived by a rule says which one. Each repository has two
  rules, on for repositories added from now on: archive a session a day after
  its pull request closes without merging, and archive a session with no pull
  request after 7 idle days. Orchestrators, sessions you replied to in the
  last 30 days and sessions with work that is not in git are kept. To keep a
  chat, mark it as an orchestrator or reply to it. A file only on your machine
  counts as work unless git ignores it and it is build output, such as
  `node_modules`, `dist` or a compiled program in `bin`, or your project lists
  it in [`archive.deletablePaths`](./project-config.md#archive), or it is an
  unchanged file `bossd` wrote, or it is a copy of the same file in your main
  checkout, or it is a `.env` whose every line is also in your main checkout's.
  When you archive a session yourself and that would delete a file that counts
  as work, the web asks once: **Keep session** or **Archive anyway**. See
  [what counts](../concepts/worktrees.md#archiving-asks-before-it-deletes-files).
  Removing a repository in its settings asks the same way: **Keep repository**
  or **Remove anyway**.
- **Settings.** Your own settings (Preferences, Profile, Notifications,
  Security & access, Agent accounts, Session actions, Views & favorites),
  then each organization's (General, Members, Repositories, Daemons,
  Scheduler, Triggers, Webhooks, Review pages, Notes, Billing). The
  Scheduler lists every cron job; see
  [Cron Jobs](./cron-jobs.md#the-web-scheduler).

Organization owners on a Bossanova Cloud plan also get
[session webhooks](./webhooks.md), which send a signed HTTPS request to
their own server whenever a session changes state.
Owners invite teammates, set their roles and remove members on each
organization's **Members** settings page. See
[Organizations and Members](./organizations.md).

## Personal API tokens

Open **Settings → Security & access** to create, list or revoke personal
tokens for hosted MCP and bots. Choose a name, organization and permissions.
**Read-only** selects the read permissions you hold; **Full access** selects all
your available permissions, and **Custom** lets you choose them individually.
Expiry defaults to **Never**; choose a duration or date to set an expiry.

Copy the token when it appears: its full value is shown only once. After that,
the list keeps only a hint, permissions, dates and status. Revoke a token you no
longer need; you must confirm before it stops working. At the 50-token limit,
revoke an unused token before creating another. See
[Personal API tokens](./mcp.md#personal-api-tokens) for connecting to hosted MCP.

## Getting around

The sidebar on the left has the **Bossanova** menu (Settings, Keyboard
shortcuts and Log out), then **Sessions** with how many sessions need you,
then your **Favorites**, **Organizations**, **Daemons** and
**Repositories**. Click an organization, daemon or repository to filter
Sessions by it, and click it again to remove the filter; choices combine.
The star in the Sessions header saves the current view or filter to
Favorites.

**Filter** opens the filter menu, and the chips under the header show each
filter: click a chip's operator to flip between _is_ and _is not_, or its ×
to remove it. **Save** keeps the filters as a view of your own. **Display
options** choose the board or the list, how to group and order sessions, and
which properties the cards show.

A session made for part of another one's work, such as one issue of an epic, is
indented under its parent, whose row counts what is merged, what needs you and
what is working. Click the parent's arrow to fold it. A sub-session that needs
you stays under **Needs you**, naming its parent. Under **Display options**,
**Sub-sessions** is **Nested**, **Flat** or **Hidden**, and **Parent** groups
the page by parent. The Mac app does the same, and a choice saved on one shows on the
other. In its list, ← and → fold and unfold the highlighted parent.

On a phone the sidebar opens from the menu button, and the page shows one thing
at a time: Sessions, then a session with round buttons for its review page, chats and
details, then a chat on its own. The back arrow always goes up one level.

## Reviewing a PR

A session whose PR waits for you shows under **Needs you**. Open it to read the
PR's review page in the **Review page** view, then **Merge** it, or **Send back**
under **⋯** to return it to the agent. A PR with no review page shows one built
from what verify recorded: its confidence, the areas it asks you to review, the
PR's size and head. A notice above the title says why the page wasn't
published, or that its host could not be reached, with **Retry**. When review
page hosting isn't set up it links to the setup docs;
otherwise it offers **Verify again**.

A link to `/review` opens the **Needs you** view. A link to
`/review/<owner>/<name>/<pr>` opens that PR's session, on its review page when
it has one, or the PR on GitHub when you have no session for it. Review pages
link a stacked PR's parent there, so clicking it opens the parent's session.
Inside the app the click opens it in place; on a page opened on its own it
opens a new tab.

## Routes

These URL routes make up the web app. Every `/sessions` address is one
page, so moving between sessions and chats keeps the list where it was:

| Route                                | View        | What it shows                                                         |
| ------------------------------------ | ----------- | --------------------------------------------------------------------- |
| `/` or `/sessions`                   | Sessions    | Every active session across every paired daemon.                      |
| `/sessions?view=needs`               | Needs you   | The sessions waiting for you.                                         |
| `/sessions/:id`                      | Session     | The session on its review page, or on its chats when nothing applies. |
| `/sessions/:id/proof`                | Review page | The PR's review page, or one built from its record when it has none.  |
| `/sessions/:id/chats/:chat`          | Chat        | The chat's conversation and reply box.                                |
| `/sessions/:id/chats/:chat/terminal` | Terminal    | The chat's live terminal.                                             |
| `/sessions/:id/terminal`             | Terminal    | The live terminal of the session's default chat.                      |
| `/sessions/:id/chats/new`            | New chat    | The composer for a new chat in the session.                           |
| `/sessions/new`                      | New session | The composer for a new session.                                       |
| `/trash`                             | Trash       | Archived sessions, to restore or delete for good.                     |
| `/settings/…`, `/:org/settings/…`    | Settings    | Your settings, and each organization's.                               |

Bookmarkable URLs mean a teammate can paste you a link to a specific
session or chat and you'll land in the same view, auth permitting.

## Getting started

1. **Sign in.** Visit
   [app.bossanova.dev](https://app.bossanova.dev) and authenticate
   with your account (WorkOS-backed SSO).
2. **Pair your daemon.** On the machine where `bossd` runs:

   <CommandTabs
   cli="boss login"
   />

   This kicks off a WorkOS device-code flow. Approve in the browser
   and `bossd` registers itself with Boss Cloud under its
   `daemon_id` (set via the `BOSSD_DAEMON_ID` env var; defaults to
   the machine hostname). For what the command prints and how to
   approve it, see [Signing In](./login.md#cli).

3. **Open the web app.** Your daemon should now appear under
   **Daemons**, and any sessions it's running should show up in
   **Sessions**.

## Local-only mode

The web app is optional. Set `BOSSD_ORCHESTRATOR_URL=""` (an
explicitly empty value) in `bossd`'s environment to opt out of cloud
sync entirely, or simply leave the daemon unauthenticated and the
web app won't see it. Every core feature, including TUI, worktrees, and plugins,
works without it.

## Authentication management

| Command            | What it does                                     |
| ------------------ | ------------------------------------------------ |
| `boss login`       | Pair this daemon with your Boss Cloud account.   |
| `boss logout`      | [Sign this machine out](./login.md#signing-out). |
| `boss auth-status` | Show whether this daemon is signed in.           |

To point at a non-production endpoint (e.g. a staging environment),
set the `BOSSD_ORCHESTRATOR_URL` and `BOSS_WORKOS_CLIENT_ID`
environment variables; see [Settings](../reference/settings.md) for
the full list of environment overrides.

## Keyboard shortcuts

Press `?` on any screen to list the keyboard shortcuts, and `⌘K` (or
`Ctrl K`) to open the command menu. The page itself never shows key hints;
the list is the one place they appear.

| Screen    | Key                    | Action                       |
| --------- | ---------------------- | ---------------------------- |
| Sessions  | `J` `K` or `↑` `↓`     | Move through the sessions    |
| Sessions  | `Enter` or `→`         | Open the selected session    |
| Sessions  | `F`                    | Add a filter                 |
| Sessions  | `⌘F` or `Ctrl F`       | Find in this view            |
| Sessions  | `N` or `C`             | New session                  |
| Session   | `1` `2` `3`            | Review page, Chats, Terminal |
| Session   | `Esc`, `←` or `Ctrl X` | Back to Sessions             |
| Session   | `N`                    | New chat                     |
| Session   | `M`                    | Merge                        |
| Session   | `S`                    | Send back                    |
| Session   | `E`                    | Rename the session           |
| Session   | `G`                    | Open on GitHub               |
| Session   | `I`                    | Open the ticket              |
| Session   | `A`                    | Archive the session          |
| Scheduler | `N`                    | New job                      |
| Scheduler | `R`                    | Run now                      |
| Scheduler | `E`                    | Edit job                     |
| Scheduler | `Space`                | Pause or resume              |

In a chat's terminal, keys typed into the terminal go to the agent, so the
keys above work only while focus is outside it; `Ctrl X` inside it leaves the
terminal.

## Link a phone or browser

Link each phone or browser you use with Bossanova once. Until then it does not open encrypted
sessions and terminals. Linking puts the browser on your device roster. A computer or browser that
is already on the roster must approve it.

The first time you sign in on a new browser, Bossanova asks you to link it. If you choose
**Not now**, use **Link this browser** at the top of the sidebar, or open
**Settings → Security & access** and select **Approve this browser**.

To link a browser:

1. On the new phone or browser, select **Link this browser**. Keep the page open. It shows a QR
   code, a link and a fallback `boss devices approve <request>` command. The request expires after
   10 minutes.
2. Approve the request from a device that is already linked. Do one of these:
   - On a computer that runs Bossanova, open boss or the Bossanova app. It shows the approval
     pop-up within a few seconds, with the requesting browser's name and its approximate location.
     A linked browser shows the same pop-up while Bossanova is open in it.
   - If no pop-up appears, run the `boss devices approve <request>` command that the page shows in
     a terminal on that computer.
   - With a linked phone, scan the QR code. Or open the link in a linked browser.
3. Both screens show a six-digit code. Approve only if the codes are the same. Then confirm the
   code on the new browser.
4. The new browser shows **This browser is approved**. Its encryption keys arrive from your
   computer within a few seconds. Until they do, a page that needs them says **Encryption keys are
   arriving** and asks you to try again; the browser does not need verifying again.

A computer asks to join by itself once it is signed in. Approve it the same way, after comparing
its code, in the TUI, the Mac app or **Settings → Devices**.

The browser keeps its private signing and encryption keys in its profile. **Settings → Devices**
lists your computers and browsers with their fingerprints. Before an approved browser opens a
computer's encrypted terminal, choose **Confirm…** on the computer's row. A dialog shows its
fingerprint. On the computer itself, open Bossanova, then **Settings → Security & access**, which
shows that computer's own fingerprint. `boss devices fingerprint` prints the same one. Choose
**It matches** only if the two are the same. Compare with nothing else: device lists and computer
names come from the server, so they do not prove which computer it is. If the computer shows no
fingerprint, update Bossanova on it first.

If a computer's key later differs from the one you confirmed, its row warns you. Check the machine,
then choose **Forget old**. If the device that approved this browser vouches for the new key, the row
goes straight to **Trusted** and asks for no comparison. Otherwise choose **Confirm…** and compare the
new fingerprint.

To retire a browser, remove it from **Settings → Devices** on another device or run
`boss devices revoke <device>`. Once a browser is linked, Bossanova asks it to keep its storage, so
Safari is less likely to clear the keys after a week without a visit. If the keys are lost, link the
browser again: the approved page offers to remove the old entry with the same name.

### If linking fails

The **Link this browser** page names the step that failed:

| Message                                               | What to do                                                                                                                                                   |
| ----------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Couldn't load your device list                        | The browser could not reach Bossanova. Check the connection, then select **Try again**.                                                                      |
| Your device list didn't verify                        | The device list failed its signature checks. Select **Try again**. If it fails again, open **Settings → Devices** on a linked device and check your devices. |
| This browser couldn't create or read its keys         | The browser could not store its private keys. Turn off private browsing and allow website data for app.bossanova.dev, or use another browser.                |
| This browser doesn't support the keys Bossanova needs | The browser does not support IndexedDB, X25519 or Ed25519. Update it, or use a current Safari, Chrome, Edge or Firefox.                                      |
| Couldn't create the link request                      | Bossanova did not accept the request. Check the connection, then select **Try again**.                                                                       |

The **Details** line under the message helps support find the cause.
