# How we write the docs

Two readers use this site: a person who wants to get something done, and an agent that was sent here
to find one fact. The same page has to work for both.

## Words

- Say what happens, in the order it happens. Short sentences, one idea each.
- Talk to the reader as "you". Use the verb: "Click **Merge**", not "merging can be performed".
- Use the names the apps use, in bold: **Settings**, **Needs you**. Copy them from the code.
- Say "the background service", "computer" and "project" in guides. `bossd`, "daemon" and
  "repository" belong in the reference, and where the reader types them.
- Give the reason when a step looks odd. Leave it out when it doesn't.
- No slogans, no "simply", no lists of three for the rhythm, no summary at the end of a page.
- Say what doesn't work. A limit the reader finds alone costs more trust than one we name.
- Never write the price. Link to <https://bossanova.dev/pricing>.

An agent reads a page on its own, often only the Markdown copy. So a page doesn't lean on the one
before it, a link says where it goes, and nothing important is only in a picture.

## Pages

| Kind      | Answers                 | Where                                                           |
| --------- | ----------------------- | --------------------------------------------------------------- |
| Start     | How do I begin?         | `intro.mdx`, `quick-start.md`, `install/`                       |
| Guide     | How do I do this?       | `sessions/`, `guides/`, `repositories/`, `computers/`, `skills` |
| Reference | What exactly is it?     | `reference/` by hand, `generated/` from the program             |
| Agents    | I'm an agent. Now what? | `agents/`                                                       |

- The first paragraph says what the thing is and when you want it. No heading before it.
- `title` and `description` are what an agent sees in `llms.txt` when it picks a page. Write the
  description as an answer to "what will I find here?".
- Every heading has its own `{#anchor}`, so that rewording it breaks no link. The apps link to some
  of them (`services/web/src/**/docsLinks.ts`). The build fails on a broken link or anchor.
- Put a way to do something in tabs with `<CommandTabs>`: the app first, then asking an agent, the
  command, the MCP tool and the API.
- Examples use Acme: `storefront`, `acme/storefront`, `sam@example.com`. Never a real name, path or
  account.

## What keeps the docs true

- **Commands, MCP tools and API methods** are pages made from the program. `make gen-docs-reference`
  writes `reference/surface.json`, and `reference/api.json` holds the sentences the API has no
  comment for. Don't list flags or tools by hand.
- **Examples** in every page are checked against that file by `scripts/check-examples.mjs`: a
  command, flag, tool or argument that doesn't exist fails `make lint`.
- **Facts about the apps** are checked by nobody but you. Look at the app or its code.

## Pictures

- Use the Mac app for pictures, with sample data: `<Screenshot src="list" alt="…" />` takes
  `static/img/app/list-light.webp` and `list-dark.webp`. The `alt` says what a reader should notice.
- Don't take a picture of what a sentence says better, and none of a screen that changes weekly.
- Terminal recordings come from `node scripts/record-terminal.mjs`, which runs them against an
  isolated Bossanova with the projects in `demo/acme.json`.

## Checks

`pnpm run lint:prose` runs Vale over the pages and holds each file to its em-dash density in
`prose-baseline.json`. A new page needs an entry, and new pages get `0`. When you change a Vale rule,
change its fixture in `testdata/vale` too.
