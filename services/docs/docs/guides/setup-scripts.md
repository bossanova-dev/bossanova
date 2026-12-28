---
title: Setup commands
description: Run a command in every new session, copy your .env files, and give agents the variables they need.
slug: /guides/setup-scripts
---

A new session is a fresh copy of your project. It has no installed packages, no build output and no `.env`. The setup command puts those in place before the agent starts.

<CommandTabs
app="**Settings**, **Repositories**, your project, **Setup command**."
chat="set the setup command for storefront to npm install"
cli={`boss repo update <repo-id> --setup-script "npm install"`}
mcp="update_repo"
mcpArgs={`{
  "id": "<repo-id>",
  "setup_script": "npm install"
}`}
/>

An empty command removes it.

## What Bossanova suggests {#detected}

When you add a project, Bossanova looks for these, in this order, and suggests the first it finds. It doesn't run anything to find out.

1. A target in your `Makefile` called `setup-worktree`, `setup` or `bootstrap`
2. A script called `script/setup`, `scripts/setup.sh` or `bin/setup`
3. A lock file: pnpm, npm, Yarn, Bun, uv or Bundler
4. A list of tool versions for mise or asdf

## Files your command can use {#variables}

It runs in the session's folder, with these variables:

| Variable       | What it is                     |
| -------------- | ------------------------------ |
| `REPO_DIR`     | Your own folder of the project |
| `WORKTREE_DIR` | The session's folder           |

Use them to bring over something from your own folder:

```bash
cp "$REPO_DIR/config/local.yml" "$WORKTREE_DIR/config/local.yml"
npm install
```

## Copy your .env files {#env}

Your `.env` isn't in git, so a new session doesn't have it. Turn on **Copy private settings** and it is copied to every new session, with other `.env.*` files that git ignores.

<CommandTabs
app="**Settings**, **Repositories**, your project, **Copy private settings**."
cli="boss repo update <repo-id> --copy-env-files"
/>

It is off at first, because agents can read what is in those files. To give them only part of it, leave the switch off and write the lines they need in your setup command:

```bash
grep -E '^(DATABASE_URL|STRIPE_TEST_KEY)=' "$REPO_DIR/.env" > "$WORKTREE_DIR/.env"
```

The copy never replaces a file that is there already. It leaves out a file that the branch doesn't ignore, so an agent can't commit it by accident.

## Variables for agents {#agent-variables}

If a session's folder has a `.env`, Bossanova gives its variables to every agent it starts there. You don't need `source` or direnv. This is how an MCP server in your `.mcp.json` gets a key like `${LINEAR_API_KEY}`.

- Keep lines simple: `KEY=value`. One pair of quotes is removed. Variables inside values and values over several lines don't work, and a `#` in a value is part of the value.
- Bossanova's own variables always win.
- What is in the file is never written to a log.

## When it fails {#trouble}

The agent doesn't start. `boss tail -n 200` shows what the command printed. To try it yourself, go to the session's folder, which `boss show <session-id>` prints, and run it there. When it works, archive the session and start a new one, because setup runs only at the start.

The usual reasons:

- **A program isn't found.** The background service starts with your login shell's settings. If you install tools with nvm, mise or asdf, make sure that shell loads them.
- **The command waits for an answer.** Nobody can answer. Use a flag like `--yes`.
- **It needs a key.** Copy it as shown above.

A setup command can also start things that keep running, but then nothing stops them. Use [the serve command](/sessions/services) for that.
