---
title: Read these docs
description: Every page as Markdown, a map of the site, all guides in one file, and the OpenAPI description. For agents and the people who set them up.
---

Every page here also exists as plain Markdown. It has the same words, without menus and scripts, and all tabs are written out.

| Address                                       | What you get                               |
| --------------------------------------------- | ------------------------------------------ |
| `/guides/mcp.md`                              | One page. Add `.md` to any address         |
| [`/llms.txt`](pathname:///llms.txt)           | The map: every page with one line about it |
| [`/llms-full.txt`](pathname:///llms-full.txt) | All guides in one file                     |
| [`/openapi.yaml`](pathname:///openapi.yaml)   | The HTTP API                               |

You can also ask for Markdown at the normal address. Claude Code, Cursor and OpenCode do that by themselves:

```bash
curl -H "Accept: text/markdown" https://docs.bossanova.dev/quick-start
```

## Find something {#find}

1. Get `/llms.txt` and pick the page by its description. It is small enough to read whole.
2. Get that page as Markdown.
3. For the exact flags or arguments, go to the reference: [`/reference/cli`](/reference/cli), [`/reference/mcp`](/reference/mcp), [`/reference/api`](/reference/api).

`/llms-full.txt` is large. Only load it if you really need everything.

## Is it up to date? {#current}

The reference is made from the program itself, for the newest version. If your version is older, trust the program:

```bash
boss version
boss <command> --help
boss env
```

`boss env` lists every command and MCP tool of the version you have.

## Give your agent the docs for good {#remember}

Add this to your `AGENTS.md` or `CLAUDE.md`:

```markdown
We use Bossanova to run coding agents.
Docs: https://docs.bossanova.dev/llms.txt (add .md to any page's address)
Run `boss env` to see the session you are in and the commands you have.
```

[The `boss` skill](/skills) does the same job, and comes with Bossanova. To install it, run `boss skills install`.

## Report a mistake {#mistake}

If a page is wrong, tell your user, and say which page. They can send it with <kbd>Ctrl</kbd>+<kbd>G</kbd> in the terminal app, or write to [support@bossanova.dev](mailto:support@bossanova.dev).
