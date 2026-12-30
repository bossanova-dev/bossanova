---
title: Questions and answers
description: What Bossanova costs, which agents it runs, whether your code leaves your computer, and how it compares to doing it yourself.
---

## Is it for me? {#for-whom}

If you use a coding agent and wait for it, yes. Bossanova lets you give the next task to a second one meanwhile, and tells you when one needs you. You don't have to know the terminal. The Mac app sets everything up.

## What does it cost? {#cost}

Nothing on your own computers. You can also reach one of them from one phone or browser for free. [Free and Cloud](/computers/plans) shows what the paid plan adds. You pay for the agents themselves with the plan you already have.

## Which agents work with it? {#agents}

Claude Code, Codex, Antigravity and Grok. OpenCode works too, as an experiment. You can add others that speak the [Agent Client Protocol](/agents/more-agents). [Compare them](/guides/agent-runners).

## Can I use several at once? {#mix}

Yes, also in one session. For example, Claude Code writes and Codex reviews.

## Do I need Git and GitHub? {#git}

The project has to use Git, because that is how each agent gets its own copy. If you have nothing yet, the Mac app can start a new project for you. You need GitHub only for pull requests.

## Does my code leave my computer? {#code}

It goes to the agent you use, as it does without Bossanova. It doesn't go to us. If you sign in, your chats travel through our server to your phone or browser, encrypted so that we can't read them. We do see names, such as those of repositories and branches. [The whole list](/reference/privacy).

## Can I use it without an account? {#no-account}

Yes, on one computer. The phone, the browser and other computers need one.

## Do agents go on when I close the app? {#close}

Yes. They run in the background until the computer sleeps or shuts down. To let them work at night, use a computer that stays on, or [a server](/computers/server).

## What happens when I hit my usage limit? {#limits}

If you have added a second account for the agent, Bossanova switches to it. Otherwise the agent waits until you have usage again. [Accounts](/guides/account-rotation).

## Can agents break something? {#safety}

They work in their own copy of the project, so your files are safe from everyday mistakes. It isn't a wall, though: an agent has the same rights on your computer as you have. At first it asks before it does something risky. [Security](/reference/security-and-permissions) says what you can allow, and what you should think about.

## Does it merge without asking me? {#merge}

Your own pull requests: only if you write [a rule](/sessions/review-pages#auto-merge) for it. Dependabot's updates are merged when their checks pass, unless you turn that off for the project.

## Isn't that just worktrees and tmux? {#diy}

Those are inside, and you can do it by hand. Bossanova does the rest: a list that shows who needs you, answers from your phone, repairs when checks fail, a review page for each change, several accounts, schedules, and cleaning up.

## Can I still use my editor? {#editor}

Yes. Each session is a normal folder, and you can open it in any editor. `boss show <session-id>` prints where it is, and [Worktrees](/concepts/worktrees#where) explains the names. Your changes and the agent's are in the same place.

## Can I move a chat to another session? {#move}

No. Start a new session and give it the link to the pull request, or ask the agent for a summary to take along.

## I deleted a chat by mistake {#undelete}

Click **Undo**, or open **Chat trash** in the session's **⋯** menu. In a terminal:

```bash
boss chat trash ls <session-id>
boss chat trash restore <session-id> <chat-id>
```

## What are the skills? {#skills}

Instructions that Bossanova gives your agents, such as how to plan a ticket or check a pull request. You use them with a slash, as in `/boss-review`. [All skills](/skills).

## Does it run on Windows? {#windows}

In WSL, yes. The web app works in any browser. [Windows](/install/windows).

## Is it open source? {#open-source}

The code is [on GitHub](https://github.com/bossanova-dev/bossanova), and you can build it yourself.

## How do I tell you something? {#contact}

Write to [support@bossanova.dev](mailto:support@bossanova.dev). In the terminal app, **Ctrl+G** sends a report.
