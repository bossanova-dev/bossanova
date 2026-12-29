---
title: Review pages
description: One page per pull request that shows what changed, how it was tested, how sure the check is, and what still needs your eyes.
---

A review page tells you what you need to know before you merge. An agent that didn't write the change checks it and writes the page.

<Screenshot src="review" alt="A review page. It says High confidence, with one sentence why, and Merge and Send back at the top." kind="wide" />

## What is on it {#contents}

- **How sure it is**, as High, Moderate, Low or Blocked, with the reason in a sentence
- **Evidence** for each thing the change claims to do: a test, a part of the diff, or a picture or recording of the screen
- **Where to look first**, if something is still open
- **Decisions** the agent made, and what else it considered

<Screenshot src="review-evidence" alt="The evidence part of a review page, with pictures of a checkout screen before and after the change." kind="wide" />

## Open it {#open}

<CommandTabs
app="Open the session. The **Review page** tab is first when there is one."
chat="open the review page for PR 42"
cli="boss proof open 42"
mcp="open_proof_page"
/>

"Proof page" is an older name for the same thing. Commands and addresses still use it.

## Reply to a part of it {#reply}

Select any text on the page and write your answer beside it. The agent gets what you selected along with your note. On the iPhone, use **Mark up** to [draw on a picture](/apps/iphone#markup).

## Merge or send back {#decide}

**Merge** merges the version you are looking at. If a newer commit has arrived, nothing is merged and you see the new state.

**Send back** returns it to the agent with your note. When the agent has pushed a fix, the change is checked again and you get a new page.

## How a pull request gets a page {#get}

Pages are written by the [verify step](/guides/software-factory#verify). Set it up as a schedule and it checks each pull request when it is ready. Or ask for one:

<CommandTabs
app="Choose **Verify again** on the session, or start a session on the pull request with `/boss-verify 42`."
cli={`boss new --repo storefront --pr 42 --verify-only --prompt "/boss-verify 42"`}
/>

Without a page, the tab shows what Bossanova knows by itself, like the size of the change and its checks, and says why there is no page.

To get pictures and recordings, your project needs a way to run in a browser. [Skill settings](/skills/config#proof) explains how to set that up.

## Merge without you {#auto-merge}

A checked pull request waits for a person unless you add a rule. This one merges everything rated High, in `.boss-skills.json`:

```json
{
  "verifyDefaults": {
    "merge": {
      "auto": [{ "level": "high" }]
    },
    "alwaysReview": {
      "Billing": ["billing/**"]
    }
  }
}
```

Anything that touches a path under `alwaysReview` still waits for you. The rules are read from your main branch, so a pull request can't change its own.

### Let Bossanova suggest a rule {#suggested-rules}

You merge every docs change without touching it? After 20 in a row, the last card of [Catch up](/sessions/catch-up) asks whether to merge them from now on, and shows the 20. It suggests one rule a week at most.

A row counts only if every pull request in it was rated High, stayed in one folder, was merged as it was, and wasn't reverted later. Folders under `alwaysReview` are never suggested. If you already have a rule for everything rated High, there is nothing to suggest.

When you say yes, a session opens a pull request that adds the rule. It counts once you merge that.

In **Settings**, **Repositories**, your project, **Merges without you** shows what each rule merged, and which files always wait for you. Every change you make there opens a pull request too.

A rule for a folder **pauses itself** as soon as one change in that folder is reverted. Press **Resume** when you trust it again.

:::note

A rule for a folder needs an up-to-date Bossanova on every computer that checks pull requests. An older one doesn't know such rules, and merges nothing until it is updated.

:::

## Who can see a page {#who}

Bossanova hosts the pages for you. They are stored encrypted, and deleted soon after the pull request closes or after 90 days.

An owner chooses in **Settings**, **Review pages**, whether members only or anyone with the link can open them, or turns hosting off.

<CommandTabs
app="**Settings**, your organization, **Review pages**."
cli={`boss proof hosting status
boss proof hosting off`}
mcp="set_proof_hosting"
/>

The key that opens a page is part of its link, and the link is posted on the pull request. So whoever can read the pull request has the key. Our service receives the link too, and doesn't store or log the key. [Privacy](/reference/privacy) has the details.
