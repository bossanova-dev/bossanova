---
title: Add a project
description: Add a folder from your computer or a repository from GitHub, choose its setup command, and decide whether to trust it.
---

Bossanova works with projects that use git. To open pull requests, a project also needs a home on GitHub.

<CommandTabs
app="Press **⌘N**, open the project list and choose **Add a project…**. Or open **Settings**, **Repositories**."
chat="add the project in ~/code/storefront"
cli="boss repo add ~/code/storefront"
mcp="register_repo"
mcpArgs={`{
  "local_path": "/Users/ana/code/storefront"
}`}
/>

Bossanova uses the folder you already have. It doesn't move or change it.

<Screenshot src="add-repository" alt="The card for adding a repository, with a folder, a repository from GitHub and its setup command." />

## From GitHub {#clone}

Paste a link or `owner/name`. The Mac app downloads it to the **Code** folder in your home folder. `boss repo add` without a path asks where to put it.

A private repository needs GitHub to know you: connect in the Mac app, or run `gh auth login`.

## The setup command {#setup}

A new session starts with a fresh copy, without things like `node_modules`. The setup command gets it ready. Bossanova looks at your project and suggests one. [Setup commands](/guides/setup-scripts) explains what it looks for.

## Trust {#trust}

A project can bring its own tools and settings for agents, and those can run programs on your computer. Bossanova doesn't use them until you say you trust the project. Antigravity, Grok and [agents you added](/agents/more-agents) always read them, so they only start in a project you trust.

<CommandTabs
app="Click **Trust and Start** when the app asks."
cli="boss repo update <repo-id> --trusted"
/>

You can only do this on the computer itself, not from the web, the phone or an agent. [What trust changes](/reference/security-and-permissions#trust).

## If it is on several computers {#computers}

Add it on each one. Sessions then let you pick the computer. Bossanova knows it is the same project by its GitHub address.

## Remove it {#remove}

<CommandTabs
app="In the web app: **Settings**, **Repositories**, your project, **Remove repository**."
chat="remove storefront from Bossanova"
cli="boss repo remove <repo-id>"
mcp="remove_repo"
/>

This deletes its sessions, not your folder and not the repository on GitHub. If a session has [work that exists nowhere else](/concepts/worktrees#ask), nothing is removed until you decide.

## Set up the rest {#init}

To see what else Bossanova recommends for a project, ask an agent to run `/boss-init`, or see [Let an agent set up Bossanova](/agents/set-up-bossanova).
