---
title: Organize sessions
description: Search, filter, label and group your sessions, and save the views you use.
---

A handful of sessions needs no organizing. These help once you have more.

## Search {#search}

Press **⌘F** or **Ctrl F** to search the list you are looking at. Press **⌘K** or **Ctrl K** to find any session by name, wherever you are. In the terminal app, press **/**.

## Filter {#filter}

Click a repository or a computer in the sidebar to see only its sessions. For anything else, press **F** or click **Filter**. You can filter by status, repository, computer, agent, label, person and more.

Each filter is a small label above the list. Click the word in its middle to switch between **is** and **is not**.

<Screenshot src="filter-menu" alt="The filter menu open over the session list." />

## Save a view {#views}

Click **Save** beside your filters to keep them as a tab above the list. A view keeps its filters, its grouping and its order. You see the same views in the Mac app and the web app.

Click the star at the top to put a view or a filter in **Favorites** in the sidebar.

## List or board {#board}

**Display options** switches between a list and a board with a column for each group. You can group by status, computer, needs, parent or repository, choose the order, and pick what each card shows.

## Labels {#labels}

Labels are your own, with a name and a color.

<CommandTabs
app="Press **L** on a session and pick labels, or type a new one."
chat="label this session urgent"
cli={`boss label create urgent --color red
boss session label <session-id> --add urgent
boss ls --label urgent`}
mcp="set_session_labels"
/>

## Sessions inside sessions {#parents}

A session that belongs to a bigger piece of work is listed under it. That happens when another session started it, when its ticket has a parent, or when its pull request is stacked on another. The parent's row counts how many are merged, working and waiting for you.

Click the arrow to fold it. A session that needs you is always shown under **Needs you**, folded or not. On a board grouped by status, a session sits in the column for its own status. If that isn't its parent's column, its card names the parent. If you'd rather see one flat list, change **Sub-sessions** in **Display options**.

## Rename and reorder {#rename}

Press **E** to rename a session, or **r** in the terminal app. There, **Alt ↑** and **Alt ↓** also move it.

## Your own buttons {#pin}

An open session has round buttons at the top for what you do most. Open **⋯** and pin the actions you want there, or arrange them in **Settings**, **Session actions**.
