---
title: Troubleshooting
description: Find the message you see or what is wrong, and how to fix it. Starting, signing in, agents, Mac permissions, folders, merging and the terminal.
---

## Start here {#start}

Ask Bossanova what is wrong. It checks itself, and says how to fix what it finds.

<Tabs groupId="surface">
<TabItem value="mac" label="Mac app">

Open **Settings**, **Computers**. **Status**, under **This Mac**, says whether the background service runs. To restart it, pick your Mac in the list below. If an agent is the problem, look under **Agent accounts**.

</TabItem>
<TabItem value="terminal" label="Terminal">

```bash
boss daemon doctor
```

If a repair is the problem, run `boss repair doctor`. If nothing is wrong there, the log often knows more: `boss tail -n 200`. See [Logs](/guides/logging).

</TabItem>
<TabItem value="agent" label="Ask an agent">

```text
Bossanova has a problem: <what you see>.
Run `boss daemon doctor` and `boss tail -n 200`, read
https://docs.bossanova.dev/help/troubleshooting.md and tell me what is wrong.
Ask me before you restart anything.
```

</TabItem>
</Tabs>

## Bossanova doesn't start {#not-running}

### "Bossanova isn't answering on this Mac" {#not-answering}

Click **Try Again**. If it stays, quit the app and open it again.

### "Cannot connect to the bossd daemon" {#no-daemon}

The background service isn't running. Install it, so that it starts by itself from now on:

```bash
boss daemon install
boss daemon status
```

If it was installed already, `boss daemon start` is enough.

### "bossd is running an older build than the one installed" {#stale}

You updated, and the service still runs the version from before. Restart it. Open chats carry on, but a scheduled run that is in the middle of something is stopped.

```bash
boss daemon restart
```

### "The daemon is now stopped" {#stopped}

The restart stopped the service but couldn't start it again. Run `boss daemon start`.

### "No AgentRunner plugin loaded" {#no-plugin}

A part of Bossanova is missing, usually because only some of the files were copied. Install it again [the normal way](/install), and restart the service.

## Signing in {#sign-in}

### The sign-in never finishes {#sign-in-stuck}

Start again to get a new code. If it still doesn't work, look at the clock of your computer, and try another network. Some companies block `api.workos.com`, which handles the sign-in.

[More about signing in](/guides/login#problems).

### "Verify this device in Security settings" {#verify-device}

This device isn't approved yet. [Approve it](/computers/devices#approve) on one you already use.

### It asks for a recovery phrase {#recovery}

Bossanova wants you to have a way back if you lose all your devices. [Set one up](/computers/devices#recovery) and write it down. You can skip it, and it will ask again.

## Agents {#agents}

### An agent isn't found {#agent-missing}

It is installed, but the background service looks in other places than your terminal. Run `boss daemon restart` after installing an agent. [If an agent is missing](/guides/agent-runners#trouble) has the rest.

### An agent isn't signed in {#agent-signed-out}

In the app, open **Settings**, **Agent accounts**, and choose **Sign in again**. In a terminal, start the agent once by itself, for example `claude`, and sign in there.

### The setup command failed {#setup-failed}

The session shows **setup died** and no agent starts. `boss tail -n 200` has the output of the command. [When it fails](/guides/setup-scripts#trouble) lists the usual reasons. After fixing it, start a new session.

### An agent stopped in the middle {#agent-lost}

Open the chat and send a message, such as "Go on". That starts the agent again, with everything it knew.

### It asks before everything {#asking}

That is how agents work at first. You can [let it do more without asking](/guides/agent-runners#permissions).

### It doesn't know the skills {#skills}

```bash
boss skills install
```

Then start a new chat. If you said no to the skills once, Bossanova doesn't ask again, but this command still installs them.

## On a Mac {#mac}

### Everything hangs without a message {#mac-permissions}

macOS probably waits for you to allow something. Look for a window that asks whether `bossd` may open a folder, and choose **Allow**.

If there is none, open **System Settings**, **Privacy & Security**, **Full Disk Access** and add this file:

```text
~/Library/Application Support/bossanova/bin/bossd
```

Then restart the service. `boss repair doctor` tells you whether it can read your folders now.

This happens with projects in **Documents**, **Desktop** and **Downloads**. A project in another folder, such as `~/code`, needs no permission.

### A Mac without a screen {#headless}

You can't answer that window over SSH. Move the project out of the three folders above. [More about Macs without a screen](/computers/server#mac).

### It asks for the keychain after an update {#keychain}

In December 2026, our Mac programs got a new certificate, and macOS asks once more whether you trust them. Enter your Mac password and choose **Always Allow**. Allow the folders too. Be at the Mac when you install this update, because the windows only appear there. If you are signed out afterwards, sign in again.

## GitHub {#github}

### "gh: not found", or error 401 {#gh}

Bossanova uses GitHub's own program, `gh`, with your login. In the Mac app, click **Connect GitHub**. In a terminal:

```bash
gh auth status
gh auth login
```

### Private repositories are missing {#gh-private}

`gh` isn't allowed to see them:

```bash
gh auth refresh -s repo,read:org
```

If your organization uses single sign-on, follow the link that it prints.

### The first push is refused {#push-refused}

There is an old branch of the same name on GitHub. The agent sees `rejected (non-fast-forward)`. Tell it to push under another name, or to replace the old branch if you are sure that nobody needs it.

## Folders and files {#folders}

### "Archiving would permanently delete files" {#files-lost}

The session has files that Git doesn't know, and nothing was archived. Commit or copy what you need, and archive again. To delete the rest, choose that in the app, or:

```bash
boss archive <session-id> --discard-files
```

The same goes for removing a project. [What counts as your work](/concepts/worktrees#ask).

### A session's folder is gone {#folder-gone}

Its branch is still there. Archive the session and [restore it](/sessions/archive#restore), and it gets a new folder.

### A folder is left behind {#folder-left}

```bash
git -C <your-project> worktree list
git -C <your-project> worktree remove <the-folder>
```

Git refuses if there is work in it. Look at it before you use `--force`.

## Merging and repairs {#merging}

### A pull request isn't merged by itself {#no-merge}

**Mark ready when checks pass** doesn't merge. It only ends the draft. To merge without you, set up [a merge rule](/sessions/review-pages#auto-merge). For Dependabot, turn on **Merge Dependabot updates**.

If it still waits, GitHub knows why:

```bash
gh pr view 128 --json mergeStateStatus,reviewDecision
gh pr checks 128
```

`BLOCKED` means that an approval or a check is missing.

### Repair starts again and again {#repair-loop-edge-cases}

Repair gives up after five tries on one commit. If it goes on longer, something makes a new commit each time, or a check fails only sometimes.

- **A check that fails now and then:** make it reliable, or don't require it on GitHub.
- **A reviewer you disagree with:** pause repair on this session and answer the reviewer yourself.
- **Stop it now:** choose **Pause automatic repair** in the session's **⋯** menu, or run `boss session pause <session-id>`.

[Automatic repair](/sessions/repair) has the details.

### Conflict markers in a commit {#conflict-markers}

An agent gave up in the middle. Tell it so in the chat: "There are conflict markers in the last commit. Resolve them." Look at the result before you merge.

## The terminal {#terminal}

### Numbers appear when you move the mouse {#mouse}

You see something like `35;51;14M35;48;14M`. A program ended before it could clean up, often because the SSH connection dropped. Run this in that terminal, even if you can't see what you type:

```bash
boss fix-terminal
```

If `boss` isn't there:

```bash
printf '\033[?1000l\033[?1002l\033[?1003l\033[?1006l\033[?1004l\033[?2004l'
```

### A question ignores what you type {#keyboard}

While an agent signs in, the bottom line says **claude has the terminal**, and your keys go to that program. **Ctrl C** stops it. In other cases press **Esc**, and then use `boss fix-terminal`.

If you had already made a token, it isn't lost. Bossanova shows the start of it, so that you can delete it at the agent's provider.

### A pasted screenshot is only a path {#screenshot}

Your terminal saved the picture on the computer in front of you, but the agent runs on another. Connect from your own computer instead, and Bossanova sends the picture along:

```bash
boss --host workstation
```

[Paste a screenshot](/guides/remote-daemons#paste) says more. The apps don't have this problem.

## The phone and the browser {#cloud}

### A computer is missing or offline {#computer-offline}

It has to be on, awake, online and signed in to the same account. Run `boss auth-status` there. A free account shows one computer. [Switch to another one](/computers/plans#second-computer).

### "Free covers one phone or browser" {#one-device}

You use Bossanova on another phone or in another browser. Choose **Use this browser instead** or **Use this iPhone instead**. [How it works](/computers/plans#second-device).

### "Encryption keys are arriving" {#keys}

One of your computers has to send them. Turn it on and wait a few seconds. [Other messages](/computers/devices#problems).

## Still stuck? {#report}

In the terminal app, press **Ctrl+G** to send us a report. You choose what goes along, and get a number to refer to. From the other apps, write to [support@bossanova.dev](mailto:support@bossanova.dev), with your version and what you see.

Never send passwords or keys. [What a report contains](/reference/privacy#bug-reports).
