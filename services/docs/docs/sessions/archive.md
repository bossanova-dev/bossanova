---
title: Archive and restore
description: Put finished sessions away, bring them back, and know what is deleted and what is kept.
---

Archive a session when you are done with it. It leaves the list and gives back its disk space. You can bring it back with its chats.

<CommandTabs
app="Press **A**, or choose **Archive** in the **⋯** menu."
chat="archive the sessions whose pull requests are merged"
cli="boss archive <session-id>"
mcp="archive_session"
/>

## What is kept {#kept}

|                      | Archive     | Delete from the trash                                                    |
| -------------------- | ----------- | ------------------------------------------------------------------------ |
| Chats                | Kept        | Deleted                                                                  |
| Branch and commits   | Kept        | The local branch is deleted, unless it has commits that are nowhere else |
| The session's folder | Deleted     | Deleted                                                                  |
| Pull request         | Not touched | Not touched                                                              |

If the folder has something that exists nowhere else, Bossanova asks first and names the first file. That covers changes you haven't committed and new files that git doesn't ignore. Choose **Keep session** or **Archive anyway**. Files that git ignores are deleted without asking, including a `.env` you edited there. So is another git worktree inside an ignored folder, such as `.worktrees/`, along with its uncommitted files, even if it's locked.

<CommandTabs cli="boss archive <session-id> --discard-files" mcp="archive_session" mcpArgs={`{
  "id": "<session-id>",
  "discard_files": true,
  "confirm": true
}`} />

What counts as such a file, and what doesn't, is under [Worktrees](/concepts/worktrees#ask).

## Bring one back {#restore}

<CommandTabs
app="Open **Trash** in the sidebar and click **Restore**."
chat="restore the gift card session from the trash"
cli={`boss trash ls
boss trash restore <session-id>`}
mcp="resurrect_session"
/>

It gets a new folder on its old branch. Your setup command runs again.

## Archive automatically {#automatic}

Each repository has three switches in its settings, and all three are on for a repository you add now:

- **Archive the session** when its pull request is merged
- **Archive after a closed pull request**, a day after it was closed without merging
- **Archive idle sessions** that have no pull request, after 7 days

An automatic archive never throws away work: a session with changes or commits that aren't on GitHub stays. So do orchestrators, sessions you wrote to in the last 30 days, and sessions with an open task for you.

## Empty the trash {#empty}

**Empty trash** deletes every archived session for good. So does `boss trash empty`.
