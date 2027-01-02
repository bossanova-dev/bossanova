---
title: Move a session to another computer
description: Send a session and its agents from your laptop to another of your computers, what goes along, and which sessions can't move.
---

You are about to close your laptop, and an agent isn't done. Move its session to a computer that stays on. The agent goes on there, in the same conversation, and you find the session where it always was.

Both computers need Bossanova and the project, and both must be online and signed in to your account.

## Move one session {#one}

<CommandTabs
app="Open the session, then **⋯** and **Move to another computer…**."
cli="boss session move <session-id> --to build-box"
/>

If the session can't go to that computer, you see why before anything stops. In a terminal, `--check` only asks.

## Move all of them {#all}

In the web app, open **Settings**, **Computers** and the computer you are leaving. Under **Move sessions**, pick where they go. You see how many are ready, and why the others stay. Then click **Move now**.

## When your Mac sleeps {#sleep}

Bossanova can move working sessions by itself when you close the lid of your Mac. In the web app, open **Settings**, **Computers** and your Mac. Under **Sleep**, choose the computer next to **When this Mac sleeps**. Two more settings appear:

- **Keep a copy ready** sends uncommitted changes and chats there while the agents work, encrypted. A closing lid leaves only about 25 seconds, so leave this on.
- **Come back when it wakes** takes the sessions home when you open the lid. Each one stays where it is until its agent pauses.

Only sessions with an agent at work move, and quick chats stay. You get one notification on your phone, without sound, that says how many moved and where. A session that didn't get away in time stops, as it does today, and goes on when the Mac wakes.

The Mac app has to be open for this, because it is what notices that your Mac goes to sleep.

## What goes along {#what}

- The branch with its commits, and the changes that aren't committed yet.
- Every chat of the session.
- From a [quick chat](/concepts/glossary), only the chats. It works in the project's own folder, so push what it changed there before you move it.
- Files that Git ignores, but only when they exist nowhere else, such as a `.env` you wrote in the session's folder. What a tool makes again, such as `node_modules`, is made again there.

Everything is encrypted between your two computers. We can't read it.

The agents stop for a few seconds. On the other computer each one that was at work is told that it moved, and that it should ask before it repeats a step that could do harm, such as a deploy. Programs an agent had started, such as a test server, don't go along.

## What can't move {#cannot}

- Chats of agents other than Claude Code and Codex.
- A session that waits for an answer from you. Answer first.
- A session that is part of a bigger one, or has sessions under it.
- A session that a [schedule](/guides/cron-jobs) started.
- A project that needs Xcode, to a computer without it.
- A session in the middle of a rebase or a merge.

## If a computer goes away {#interrupted}

A session is only ever on one computer. If the other one goes offline halfway, your session waits for it and says **Moving to build-box**. When it is back, the move goes on by itself. After a day without an answer, the session goes on where it was.
