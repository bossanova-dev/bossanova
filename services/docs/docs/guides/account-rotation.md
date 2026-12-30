---
title: Accounts
description: Add your accounts for Claude, Codex, Antigravity and Grok, see how much you have used, and let Bossanova switch when one runs out.
slug: /guides/account-rotation
---

Plans for coding agents have limits, for a few hours and for a week. If you have more than one account, Bossanova moves your chats to the next one when a limit is reached, and the work goes on.

With one account you don't have to do anything. Bossanova uses the sign-in your agent already has.

## Add an account {#add}

<CommandTabs
app="**Settings**, **Agent accounts**, **Add account**. Pick the agent and the computer, then click **Sign in**."
cli={`boss account add claude
boss account add codex`}
/>

The agent's own sign-in page opens. Codex and Grok ask there for the code the app shows. Claude and Antigravity give you a code to paste back.

<Screenshot src="agent-accounts" alt="Agent accounts in Settings, with each account's use for five hours and a week." />

Your sign-ins are kept in your computer's keychain. Sign in to Bossanova, and an account can also [work on your other computers](/agents/synced-accounts).

An agent can register an account for you if you already have its token, with the [`add_account`](/reference/mcp/agents-and-accounts#add_account) tool.

## See your usage {#usage}

<CommandTabs
app="**Settings**, **Agent accounts**."
chat="how much of my Claude plan have I used?"
cli="boss account ls"
mcp="list_accounts"
/>

You see the use of the last five hours and of the week, when it starts again, and whether the sign-in works. Some Codex plans only have a weekly number.

## What happens at a limit {#rotation}

1. The agent says that the limit is reached.
2. Bossanova sets that account aside until its limit starts again.
3. It picks another account for the same agent and continues the chat with it. A line in the chat says so.

If the agent was in the middle of an answer, that answer may be cut off. Bossanova doesn't send your last message again, so ask it to continue.

When every account is at its limit, the chat waits and shows until when, and you get one notification. You then choose: [another agent takes over](#continue), or the chat waits and goes on by itself when the limit ends.

### Which account is next {#order}

The account with the lowest **priority** number. Among equals, Bossanova uses the one whose week ends soonest, so that nothing goes to waste, and leaves out accounts that are nearly at their limit.

## Switch a chat yourself {#switch}

<CommandTabs
app="In the reply box, type `/boss switch` and the account's name. In the terminal app, press **c** on the chat."
cli="boss account switch <session-id> <account>"
mcp="switch_account"
/>

`/boss switch` works even when the agent can't answer any more, because Bossanova handles it. Without a name it picks the next account. To go back to the agent's own sign-in, use `system-default` as the account.

An agent that is in the middle of something isn't switched, unless you add `--force`.

## Continue with another agent {#continue}

Another agent can go on with a chat, for example Codex when Claude is at its limit.

<CommandTabs
app="Click **Continue with …** when a chat is at its limit. At any other time, click the agent's name in the reply box. In the terminal app, press **c** on the chat and pick the agent."
cli="boss chat continue <session-id> --with codex"
mcp="switch_account"
/>

It stays the same chat. The new agent is told what the ticket is, which files changed, how the last test run ended, what you decided and what was said last, and it can look up the rest. The chat shows a short version of that.

Each agent keeps its own memory of the chat. Go back to the first one later, and it still knows what it did.

**Wait until …** leaves the chat with its agent. It goes on by itself when the limit ends.

A run that nobody is watching, such as a scheduled job, doesn't ask. When all accounts of its agent are at their limit, the agent with the most left of its week takes over, if that is at least 10%. This happens three times at most in one chat.

## Use what's left of a week {#left}

A weekly limit starts again whether you used it or not. In the last 12 hours before that, Bossanova looks at your planned tickets. If some fit in what is left, it asks whether to build them, on the **Sessions** page and under **Settings**, **Agent accounts**. You see how much each ticket should take.

- **Build 3 tickets** starts them, two at a time, each in a session of its own.
- **Start no more** lets the ones that are running finish.
- **Not this week** ends the question until the next limit.

Nothing starts without your answer. The plans of Anthropic and OpenAI are meant for work that a person asked for, so Bossanova asks each time.

It keeps 15% of the week for you. When only that is left, the agents stop, and go on by themselves after the limit has started again. Bossanova also starts nothing while more than 10 pull requests wait for you.

You get the question for Claude Code and Codex plans, in [trusted projects](/repositories/add#trust) where [the skills](/skills) can read your tickets. Bossanova works out how much a ticket takes from the ones it built on this computer, so it needs three finished tickets before it asks. What you use on another computer counts as well, so the guess is more often too high than too low.

To change the numbers or turn it off, open **Settings**, **Computers**, the computer, **Use what's left**.

## Turn switching off {#off}

<CommandTabs
app="For one project: **Settings**, **Repositories**, your project, **Rotate accounts**."
cli="boss settings --no-managed-accounts"
/>

The command turns it off for the whole computer. You can still switch by hand, and no other agent takes over by itself.

## When an account stops working {#trouble}

<CommandTabs
app="**Settings**, **Agent accounts**, the account's **⋯** menu, **Sign in again**."
cli={`boss account test <account>
boss account reauth <account>`}
/>

Sign in again instead of adding the account a second time. That keeps its name, its priority and the sessions that use it.

| What it says                    | What it means                                                                                                     |
| ------------------------------- | ----------------------------------------------------------------------------------------------------------------- |
| **Never checked**               | Nobody has tried it yet                                                                                           |
| **OK**                          | The provider accepted the sign-in                                                                                 |
| **Failed**                      | The provider refused it. Sign in again                                                                            |
| **Reauth needed**, but it works | Codex in your terminal shares this sign-in, and one of them will be signed out. Sign in again to separate them    |
| **Credential injection failed** | Something on this computer got in the way. It often clears by itself with the next session. If not, sign in again |

If a session is meant to use an account and Bossanova can't provide it, the session doesn't start. That way your work never runs on the wrong account without you noticing.

## Claude inside other agents {#child-claude}

If a Codex or Grok session runs `claude -p`, that uses your Claude accounts too, and switches between them the same way. To send those runs to another model, see [Pools](/agents/pools#child).

## Is this allowed? {#terms}

That depends on your provider's terms, and it is up to you to check them. Bossanova only uses accounts you added, and never shares them with other people.
