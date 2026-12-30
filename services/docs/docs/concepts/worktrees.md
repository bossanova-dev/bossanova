---
title: Where sessions keep their files
description: Each session has its own folder and branch, called a git worktree. Where it is, what it shares, and what Bossanova checks before it deletes one.
---

Every session works in its own folder, on its own branch. Git calls such a folder a **worktree**. It shares the history of your project, so it is quick to make and takes little space, but its files are separate. Agents can't get in each other's way, and your own folder stays as you left it.

A **quick chat** is the exception. It has no folder of its own and works in yours.

## Where the folder is {#where}

```text
~/code/storefront/                       your own folder

~/.bossanova/worktrees/storefront/
├── gift-cards/                          one session
└── slow-search/                         another session
```

You can open it in your editor, run the tests or look at the diff. In the terminal app, open the session and press **t** for a terminal there. `boss show <session-id>` prints the path.

To keep the folders somewhere else, set a folder for one repository with `boss repo update <repo-id> --worktree-base-dir <path>`, or for all of them with [`worktree_base_dir`](/reference/settings).

## What happens to it {#life}

1. When a session starts, Bossanova gets the newest version of your main branch and makes the folder from it.
2. It copies your `.env` files, if you [turned that on](/guides/setup-scripts#env), and runs your setup command.
3. The agent works there.
4. When you archive the session, the folder is deleted. The branch stays, and so do your commits.

Commit something you want to keep. Your branch has only what was committed.

## Bossanova asks before it deletes your work {#ask}

Before it deletes a session's folder, Bossanova looks for things that exist nowhere else:

- changes that aren't committed
- new files that git doesn't ignore and that are kept nowhere else
- commits that no branch has
- a rebase or merge that isn't finished, a locked worktree, or a submodule in use

If it finds one, or can't check, it deletes nothing and tells you what it found. Then you decide: **Keep session** or **Archive anyway**.

<CommandTabs
app="Click **Archive anyway**."
cli="boss archive <session-id> --discard-files"
/>

`--force` is something else. It archives while a chat is still busy.

Archives that happen by themselves are stricter. They also keep a session with commits that aren't on GitHub, and they never ask.

### What doesn't count {#ignored}

- every file that git ignores. It is deleted with the folder, including a `.env` you edited there
- files your setup command made, if nobody changed them since
- a file that is the same in your own folder
- files that Bossanova wrote itself

An ignored folder is deleted with everything in it. That includes another git worktree kept there, such as one in `.worktrees/`, even if it's locked, and a repository you cloned there. Their uncommitted and new files are lost. Commits on a worktree's branch stay; commits that only the clone has are lost.

## Deleting a session or a repository {#remove}

Deleting a session makes the same check first. It also deletes the branch on your computer, unless that branch has commits that are nowhere else. A branch that was squashed into your main branch on GitHub counts as safe.

Removing a repository checks all of its sessions, and removes nothing if one of them has unsaved work.

<CommandTabs cli="boss repo remove <repo-id> --discard-files" />

## When something is in the way {#trouble}

- **The branch exists already.** Another session has the same name. Choose a different one.
- **A new session finds an old folder.** If it has work in it, the session doesn't start and tells you the path. Look inside, then move or delete it. If git no longer knows the folder, Bossanova renames it with `~leftover` at the end and goes on. It never deletes that one.
- **Git lists a worktree that is gone.** This can happen after a crash. Run `git worktree prune` in your own folder.
- **Two Bossanova services on one computer** must not share a worktree folder.
