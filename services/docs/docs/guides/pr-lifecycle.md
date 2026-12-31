---
title: From session to merge
description: What happens to a pull request in Bossanova, step by step, and what you can automate.
---

Most sessions end with a merged pull request. This is the way there.

```mermaid
flowchart LR
  A[Agent works] --> B[Pull request opens]
  B --> C[Checks run on GitHub]
  C -->|fail| D[Repair fixes it]
  D --> C
  C -->|pass| E[Verify writes a review page]
  E --> F[You merge]
  F --> G[Session is archived]
```

1. **The agent works** in its own copy of the project, and commits as it goes.
2. **A pull request opens.** It is a draft until the agent is done.
3. **Your checks run.** They are your own, on GitHub or wherever you run them. Bossanova only reads the result.
4. **Repair fixes** failing checks, conflicts and review comments. See [Automatic repair](/sessions/repair).
5. **Verify checks the change** and writes a [review page](/sessions/review-pages). This step is optional, and [you set it up](/guides/software-factory#verify).
6. **You merge**, or a rule does.
7. **The session is archived** and its folder is removed.

## Merge {#merge}

<CommandTabs
app="Open the session and click **Merge**, or press **M**."
chat="merge the gift card session"
cli="boss merge <session-id>"
mcp="merge_session"
/>

Bossanova merges with the strategy set for the repository, and only when GitHub allows it. If your branch protection needs an approval or a check, that still counts.

To be sure that nothing new slips in, name the commit you looked at. The apps do this for you.

```bash
boss merge <session-id> --yes --match-head <commit>
```

## What can happen by itself {#automate}

Each repository has these switches, in **Settings**, **Repositories**.

| Switch                                       | What it does                                                                                                                                                            | At first |
| -------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- |
| **Repair automatically**                     | Fixes failing checks, conflicts and review comments                                                                                                                     | On       |
| **Merge Dependabot updates**                 | Merges Dependabot's pull requests when their checks pass                                                                                                                | On       |
| **Mark ready when checks pass**              | Turns a draft into a pull request that is ready for review. It doesn't merge                                                                                            | Off      |
| **Keep branches current**                    | Rebases open branches when the main branch moves                                                                                                                        | Off      |
| **Stack sessions that change the same code** | When two agents change the same function, puts the newer pull request on top of the older one. Only for sessions an agent or a schedule started, and not after a review | On       |
| **Archive the session**                      | Archives after the merge                                                                                                                                                | On       |
| **Delete its branches**                      | Deletes the merged branch on your computer after archiving                                                                                                              | Off      |

[Repository settings](/reference/repository-settings) has the names for the command line and for agents.

To have checked pull requests merge without you, add [a merge rule](/sessions/review-pages#auto-merge). If verify also checks bot pull requests in a repository, Dependabot's updates go through it instead of being merged right away.

## Follow a pull request from a script {#script}

```bash
boss pr state 42                       # its state on GitHub, from Bossanova's cache
boss pr wait 42 --until checks-settled # wait for its checks, up to 5 minutes
boss pr sign-offs                      # which pull requests wait for your approval
```

Agents can ask to be woken when something happens to a pull request. See [GitHub callbacks](/guides/github-callbacks).

## A pull request that is already open {#existing}

Choose **Existing pull request** when you [start a session](/sessions/start). The agent works on that branch. To only have it checked, and leave the branch alone, add `--verify-only`.

## Look after pull requests from other tools {#outside}

You don't have to start your work in Bossanova. If you have open pull requests in a project that no session made, the Sessions page offers once to look after them. After **Look after them**, each gets a session within a few minutes, and so does every one you open later. With **Choose which**, only those you pick do.

Bossanova then fixes failing checks and conflicts, and has another agent check the change and write a review page. You go on in the tool you like.

- **It waits 10 minutes after a push** that it didn't make, so two agents never work on one branch.
- **Pull before you go on.** A conflict is solved with a rebase, so the branch on GitHub can be ahead of yours or rewritten. Bossanova never overwrites a commit that it hasn't seen.
- **It waits for the chat that wrote it.** When a chat in Bossanova opened the pull request, its card names that chat and opens it. The card stays under Working while the chat works, and says **Merge** once the chat has been quiet for 10 minutes.
- **It never merges them by itself** and never ends a draft, whatever [your merge rules](/sessions/review-pages#auto-merge) say.
- **It leaves some alone:** pull requests from forks and bots, and drafts unless you change that.
- **Archive the session** to stop for one pull request. Bossanova doesn't pick it up again.

Its session works in a copy of its own, and your checkout stays as it is. Such a session can't be [moved to another computer](/computers/move) or stacked on another.

If the project is on several of your computers, one of them does the work. The settings are under **Opened outside Bossanova** in the project's settings. See [Project settings](/reference/repository-settings#outside).
