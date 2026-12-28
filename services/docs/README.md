# bossanova-docs

End-user documentation site for bossanova, served at
[docs.bossanova.dev](https://docs.bossanova.dev). Built with
[Docusaurus](https://docusaurus.io).

## Local development

This package has its own `pnpm-lock.yaml` and is **not** part of the pnpm
workspace at the repo root. Docusaurus pulls in deps that conflict with the
marketing/web vite tree, so we keep them isolated.

```bash
make deps     # one-time: pnpm install (docs is its own pnpm workspace root)
make dev      # http://localhost:3001
make build    # produces build/
make test     # typecheck + unit tests + build (catches broken links and MDX errors)
make format   # prettier
```

[STYLE.md](STYLE.md) says how to write a page, which kinds there are and what is checked.

## Components

A page needs no `import` line. `src/theme/MDXComponents.tsx` makes these available everywhere:

| Component                          | Use it for                                                        |
| ---------------------------------- | ----------------------------------------------------------------- |
| `<CommandTabs>`                    | One task in the app, by asking, as a command, over MCP or the API |
| `<Screenshot>`                     | A picture of an app, in light and dark                            |
| `<TerminalDemo>`                   | A terminal recording                                              |
| `<Cards>`, `<Card>`                | The links on the start page                                       |
| `<Tabs>`, `<TabItem>`, `<details>` | Everything else                                                   |

```mdx
<CommandTabs
  app="Open the session and click **Merge**."
  chat="merge the gift card session"
  cli="boss merge <session-id>"
  mcp="merge_session"
  mcpArgs={`{ "id": "<session-id>", "confirm": true }`}
/>
```

- Leave out what doesn't exist, and that tab isn't shown. `chat` is what a person would type to an
  agent, without quotes.
- Component properties are plain values: the Markdown copies are made without running the page.
- A property in quotes has no escapes. For quotes inside, or several lines, use a template literal:
  ``cli={`boss new --prompt "Fix it"`}``.
- `.md` pages are MDX too, so a bare `<` or `{` in the text is an error. Put it in backticks.

## What agents read

`plugins/agent-pages.mjs` writes a Markdown copy of every page into the build, and `llms.txt` and
`llms-full.txt`. `functions/_middleware.ts` is a Cloudflare Pages Function that gives the copy to
anyone who sends `Accept: text/markdown`. To try it, build, then run from this folder:

```bash
pnpm install --dir ../../tools/wrangler
../../tools/wrangler/node_modules/.bin/wrangler pages dev build --port 3055
curl -H 'Accept: text/markdown' localhost:3055/guides/mcp
```

## The reference pages

`scripts/generate-reference.mjs` writes `docs/generated/` before every build, from:

- `reference/surface.json`, every command and MCP tool. `make gen-docs-reference` writes it.
- `openapi/bossanova.v1.openapi.yaml`, every API method. `make generate` writes it.
- `reference/api.json` and `reference/operations.json`, written by hand: how the methods are grouped,
  a sentence for each, and which command, tool and method do the same thing. A new method without an
  entry fails the build.

## Testing `@theme/*` components

Docusaurus resolves `@theme/*` modules through webpack aliases that do not
exist in bare Vitest. A test that imports `@theme/Tabs`, `@theme/TabItem`, or
`@theme/CodeBlock` without a local alias fails during Vite import analysis
before any `vi.mock` factory can run.

Extend the existing `resolve.alias` block in `services/docs/vitest.config.ts`
when a component needs another `@theme/*` module, and put the double under
`services/docs/src/test/theme/`. The existing doubles live at
`services/docs/src/test/theme/Tabs.tsx`,
`services/docs/src/test/theme/TabItem.tsx`, and
`services/docs/src/test/theme/CodeBlock.tsx`. Keep the same two safety
conditions: production code must never import the double, and `tsc --noEmit`
must not need it to typecheck the site. The double should expose only the props
the unit test asserts; Docusaurus behavior belongs to Docusaurus.

## Linking between docs pages

**Link to another docs page relatively (`./notes.md`), never by absolute
`https://docs.bossanova.dev/...` URL** — `onBrokenLinks: 'throw'` only resolves
relative links, so an absolute self-link is never checked and a dead one never
reds the build. `scripts/guards/check-docs-absolute-selflinks.mjs` (run by `make lint`)
enforces this; a link that genuinely must be absolute opts out with
`<!-- absolute-link: intentional -->` on that line or the line above it, which
stays greppable so every exception can be audited in one command.

## Where things live

- `docs/`: the pages. `sidebars.ts` lists them, in three groups: Docs, Reference and For agents.
- `docusaurus.config.ts`: site metadata, theme, plugins.
- `src/css/custom.css`: the theme. Its colours come from `services/marketing/src/styles/theme.css`.
- `static/img/app/`: pictures of the apps. `static/img/terminal/`: recordings, made by
  `scripts/record-terminal.mjs`. `static/img/screenshots/tour/` feeds `make readme-gifs`.
- `static/_headers`, `static/_redirects`, `static/_routes.json`: for Cloudflare Pages.

## Deploy

Production and staging deploy automatically on release via
`.github/workflows/perform-{production,staging}-release.yml`.
