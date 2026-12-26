---
title: Worktrees
description: How Bossanova uses git worktrees to isolate every agent session in its own directory.
---

# Worktrees

Every Bossanova session runs in its own git worktree. This page covers what
that means, where the worktrees live, when they're created and torn down,
and the gotchas worth knowing about.

## What is a worktree?

A git worktree is a second working copy of the same repository, on its own
branch, sharing the same `.git` object database as the main clone. You get
a real on-disk directory you can `cd` into, edit, run, and commit from
without touching the files in your primary checkout. The
[`git-worktree(1)`](https://git-scm.com/docs/git-worktree) man page is the
canonical reference; for Bossanova users the only thing you need to know
is that worktrees are cheap, isolated, and don't require a re-clone.

## Why a worktree per session?

A coding-agent CLI run bare against your main checkout has to take over
your branch and your working tree to make any changes. That makes running
two of them at once almost impossible. They fight over `git switch`,
trample each other's uncommitted work, and force you into a constant
`stash`/`switch`/`pop` dance.

Bossanova hands each session its own worktree, which gives you:

- **Parallel safety:** two sessions in the same repo can't step on each
  other's files. Each branches from `main` (or your configured base) and
  edits its own directory.
- **Inspectable state mid-run:** you can `cd` into any worktree directory
  and look at exactly what the agent has done so far. Run the tests. Open
  the diff. From the session view, press `t` to open a terminal window
  directly in the worktree folder. Nothing is hidden in a stash.
- **No branch ping-pong:** your primary checkout stays on whatever you
  had checked out. Bossanova never modifies it.
- **Cheap teardown:** archiving a session removes the worktree directory
  and prunes the metadata. The branch survives.

## Where worktrees live

The default base directory is `~/.bossanova/worktrees`, defined in
[`lib/bossalib/kit/config/config.go`](https://github.com/bossanova-dev/bossanova/blob/main/lib/bossalib/kit/config/config.go).
Override it with the `worktree_base_dir` field in `settings.json`; see
the [Settings reference](../reference/settings.md).

Inside the base directory, paths follow `<repo-name>/<branch>`:

```
~/.bossanova/worktrees/
├── my-app/
│   ├── fix-login-bug/        # session 1 worktree
│   └── add-dark-mode/        # session 2 worktree
└── infra/
    └── upgrade-terraform/    # session 3 worktree (different repo)
```

Your main clone (the one you ran `boss repo add` against) stays exactly
where it was. The relationship looks like this:

```
~/code/my-app/                         # your primary checkout
└── .git/                               # shared object DB

~/.bossanova/worktrees/my-app/
├── fix-login-bug/                     # branch: fix-login-bug
│   └── .git                            # file containing: gitdir: <abs path into primary .git/worktrees/...>
└── add-dark-mode/                     # branch: add-dark-mode
    └── .git                            # file containing: gitdir: <abs path into primary .git/worktrees/...>
```

Each session worktree's `.git` isn't a directory and isn't a symlink.
It's a small text file whose contents are `gitdir: <absolute path>`
pointing back into the primary clone's `.git/worktrees/` metadata. That
indirection is how a single object database serves all of them.

## Lifecycle

The flow lives in
[`services/bossd/internal/session/lifecycle.go`](https://github.com/bossanova-dev/bossanova/blob/main/services/bossd/internal/session/lifecycle.go).

1. **Start:** `StartSession` runs `git worktree add -b <branch>` from
   the primary clone. The branch is derived from the session title (or
   supplied explicitly for cron). The base is fetched fresh from `origin`
   so the worktree starts from the latest remote state.
2. **Setup:** if the repo has a setup script configured, it runs inside
   the new worktree. See [Setup Scripts](../guides/setup-scripts.md).
3. **Run:** the agent plugin starts its CLI inside the worktree.
4. **Archive:** `ArchiveSession` runs `git worktree remove --force`,
   which deletes the directory but leaves the branch in place. You can
   resurrect the session later (re-creates the worktree from the branch)
   or merge / delete the branch yourself. If removing the directory would
   delete files that exist nowhere else,
   [Bossanova asks first](#archiving-asks-before-it-deletes-files).

## Archiving asks before it deletes files

The branch survives an archive, so commits on it survive too, pushed or not.
The worktree directory doesn't. When you or an agent archive a session,
`bossd` refuses once, before it stops any chat, if the worktree holds:

- uncommitted changes to tracked files
- files that are not in git and cannot be made again, including ignored files
  you wrote by hand
- commits that only a detached `HEAD` reaches
- a locked worktree, an unfinished rebase or merge, or an initialized
  submodule

Build output that git ignores, the files `bossd` writes while you leave them
unchanged, [files your setup script left](#files-your-setup-script-leaves),
copies of files in your main checkout, a `.env` file whose every line is also in
your main checkout's and the paths in
[`archive.deletablePaths`](../guides/project-config.md#archive) do not count.

It also refuses when it cannot check. Nothing is archived, and you see what
would be lost, naming the first file when it knows one. To go ahead, choose
**Archive anyway** in the app, pass `boss archive <session-id> --discard-files`
on the command line, or pass `discard_files: true` to the `archive_session`
MCP tool. `--force` is not consent: it only skips the wait for a busy chat.

An archive that waits for a busy chat is checked again when it runs. If files
appeared in the meantime, the session stays and shows why. Archives that a
[rule or a merge makes on its own](../guides/web.md) are stricter: they also
keep a session whose commits are not pushed.

Over Bossanova Cloud the file name travels encrypted: the relay sees why an
archive was refused, never the name. A device that cannot decrypt it shows the
reason without a name.

## Removing a session or a repository

Removing runs the same check before it deletes a worktree:

- Removing a session checks its worktree before any chat is stopped.
- Removing a repository checks every session in it before it removes any. If
  one holds work, nothing is removed, and you see how many sessions hold work,
  the first one and, when known, its file.

Fix what it names and remove again. To delete the files instead, choose
**Remove anyway** on the web or in the TUI, run
`boss repo remove <repo-id> --discard-files`, or pass `discard_files: true` to
the `remove_session` or `remove_repo` MCP tool.

## Branches after a delete

Removing a session, deleting it from the trash and emptying the trash also
delete its local branch, unless that branch holds commits that are on no
remote, tag or other local branch. A commit that a pull request holds on GitHub
is not lost, so a branch merged by squash or rebase is deleted. `bossd` keeps
the branch when it cannot check, and logs each branch it keeps. In a repository
with no GitHub origin, a branch merged by squash stays: delete it with
`git branch -D <branch>` once you no longer need it.

Removing a repository keeps its local branches. The exception is a branch whose
commits are already in its base branch, when the repository's **Delete its
branches** setting is on.

## Removals nobody asked for

`bossd` also removes a worktree after a run that made nothing, after a start
that failed, and before it creates a worktree where an old directory was left.
It first runs the same check as above. It keeps the directory when the check
finds work or cannot run:

- A finished run keeps its session, which shows why it was not archived. A
  [scheduled run](../guides/cron-jobs.md#completion-outcomes) records the
  outcome.
- A new session that would land on the old directory fails to start and names
  the path. Move or delete the directory, then start the session again.

Commits on a branch that stays do not count here.

An old directory that git no longer knows as a worktree does not block a new
session. `bossd` renames it, adding `~leftover` to its name, starts the
session and logs both paths. It never deletes the renamed directory, so remove
it yourself after you have looked through it.

## Files your setup script leaves

When a setup script ends, `bossd` records a fingerprint of each file that is not
in git, such as a generated `.env` or a copied config. A file that still matches
its fingerprint is not work. A file you edit, or create later, is.

If setup runs again in a worktree that already has files in it, `bossd` records
only new files and files that an earlier run left and nobody has changed.

One setup run records at most 5,000 files and 256 MiB, and stops after 5
seconds. Files beyond those limits count as work. The record is in
`.boss/setup-residue.json` inside the worktree.

## Gotchas

- **Branch already exists.** Two sessions in the same repo with the same
  derived branch name will collide. `StartSession` returns
  `ErrBranchExists` and the second one fails. Use a different title, or
  pass `ForceBranch` (the cron path does this with a unique
  `cron-<slug>-<unix>` suffix per fire).
- **Dirty worktrees.** The branch only retains what you committed.
  Archiving a session with uncommitted changes asks first, and discards them
  with the directory only when you say so.
- **Stale worktree refs after a daemon crash.** If `bossd` is killed
  mid-archive, git can be left with a worktree directory that no longer
  exists on disk but still appears in `git worktree list`. Run
  `git worktree prune` from your primary clone to clean it up. The
  archive path runs this automatically when forcing a branch overwrite.
- **The base directory is shared across daemons.** Don't point two
  `bossd` instances at the same `worktree_base_dir`; they'll race on
  directory creation. One daemon per machine is the normal case.
- **Automatic archives keep work.** A rule or a merge does not archive a
  session whose worktree holds uncommitted changes, unpushed commits or files
  that cannot be made again, including ignored files you wrote by hand. Build
  output that git ignores, the files `bossd` writes while you leave them
  unchanged, files your setup script left, copies of files in your main
  checkout, a `.env` file whose every line is also in your main checkout's and
  the paths in
  [`archive.deletablePaths`](../guides/project-config.md#archive) do not count.
  An archive you or an agent start
  [asks first](#archiving-asks-before-it-deletes-files) about the same files.

## See also

- [How It Works](../how-it-works.md): where the worktree leg sits in
  the bigger picture.
- [Setup Scripts](../guides/setup-scripts.md): what runs in the worktree
  before the agent starts.
- [Settings reference](../reference/settings.md): configuring
  `worktree_base_dir`.

## Multiple sessions

Each session gets its own worktree. Two sessions on the same repo run
in two separate directories with independent indexes. Neither blocks
the other. See [Cron Jobs](../guides/cron-jobs.md)
for how the scheduler uses this.
