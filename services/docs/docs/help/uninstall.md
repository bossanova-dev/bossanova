---
title: Uninstall
description: Remove Bossanova from a Mac, Linux, iPhone or Apple Watch, and choose whether to keep your data.
---

Before you start, look for work you want to keep. Each session has its own copy of the project in `~/.bossanova/worktrees`, and anything not committed exists only there.

## 1. Remove the computer from your account {#cloud}

Skip this if you never signed in.

<CommandTabs app="In [the web app](https://app.bossanova.dev): **Settings**, your organization, **Computers**, pick the computer, **Remove…**." cli="boss daemon remove <computer> && boss logout" />

## 2. Stop the background service {#service}

```bash
boss daemon uninstall
```

If you ran the MCP server as a service, also run `boss mcp uninstall`.

## 3. Remove the programs {#programs}

- **Mac app:** quit it and move **Bossanova** from Applications to the Trash.
- **Homebrew:** `brew uninstall bossanova-dev/tap/bossanova`
- **Script:** delete `boss`, `bossd` and `boss-mcp` from `~/.local/bin` or `/usr/local/bin`. The plugins are in the settings folder, in step 4. If you keep your data, delete the `plugins` folder in it.
- **iPhone:** touch and hold the app, then **Remove App**. The watch app goes with it.

## 4. Delete the data, if you want {#data}

This can't be undone. It deletes your settings, chats and notes, and every session's copy of its project.

<Tabs groupId="os">
<TabItem value="mac" label="Mac">

```bash
rm -rf ~/.bossanova
rm -rf ~/Library/"Application Support"/bossanova
rm -rf ~/Library/Logs/bossanova ~/.local/state/bossanova
```

Then open **Keychain Access**, search for `bossanova` and delete what it finds.

</TabItem>
<TabItem value="linux" label="Linux">

```bash
rm -rf ~/.bossanova
rm -rf ~/.config/bossanova ~/.local/state/bossanova
```

</TabItem>
</Tabs>

Bossanova also added its skills to your agents. They are the folders whose names start with `boss` in `~/.claude/skills`, `~/.codex/skills`, `~/.gemini/config/skills`, `~/.grok/skills` and `~/.hermes/skills`.

## Delete your account {#account}

In any of the apps, open **Settings**, **Profile**, **Delete account**. It lists what is deleted before you decide.
