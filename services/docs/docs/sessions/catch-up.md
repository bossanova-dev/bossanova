---
title: Catch up
description: Go through everything that needs you, one card at a time, and put aside what can wait.
---

Catch up shows you what needs you across all your computers, one card at a time. With ten agents working, it is the quickest way to get them all going again.

<CommandTabs
app="Click **Catch up** above the session list, or choose **Go**, **Catch Up**."
chat="what needs me?"
cli="boss ls && boss task ls"
mcp="list_sessions"
/>

In the terminal app, press **w** for a list of what is waiting.

<Screenshot src="catch-up" alt="A Catch up card with an agent's question, its suggested answers as buttons, and Not now and Skip." />

## The cards {#cards}

| Card           | What you do                                                                                                          |
| -------------- | -------------------------------------------------------------------------------------------------------------------- |
| **Question**   | Pick an answer or write one                                                                                          |
| **Task**       | An agent [handed you something](/guides/human-tasks) to decide or do. Answer it, or dismiss it                       |
| **Fix**        | Something is stuck, like a conflict that repair couldn't solve. Send it back with a note, or open it                 |
| **Review**     | A pull request to look at. Open its [review page](/sessions/review-pages)                                            |
| **Merge**      | A pull request that is ready. Merge it, or send it back                                                              |
| **Suggestion** | Always the last card. A [merge rule](/sessions/review-pages#suggested-rules) for something you always merge as it is |

After each answer the next card comes up. On the iPhone, swipe left to skip a card and right to go back.

You never need the mouse: number keys pick an answer, **M** merges, **Z** puts aside, **J** skips. [All keys](/reference/shortcuts#web).

<Screenshot src="iphone-catch-up" alt="Catch up on an iPhone. The first of four cards is a question with three answers as buttons." kind="phone" />

## Not now {#not-now}

**Not now** takes a session out of **Needs you** until something changes. You can also pick a time:

- **For 2 hours**
- **Until tomorrow**, at nine in the morning
- **Until next push**, when the agent has new commits

It comes back earlier if something new happens. The bottom of the list says how many you have put aside, and shows them if you click.

**Skip** only moves on. The card is there again next time.

## Send back {#send-back}

**Send back** returns the work to the agent. Add a note that says what is wrong, or leave it empty to have the agent fix what the review found.
