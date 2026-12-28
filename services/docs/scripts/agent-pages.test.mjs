import { describe, expect, it } from 'vitest'
import { markdownFor, onRequest, wantsMarkdown } from '../functions/_middleware.ts'
import { commandsIn, problemsIn } from './check-examples.mjs'
import { apiPages } from './reference/api.mjs'
import { loadReference } from './generate-reference.mjs'
import { toMarkdown } from './markdown-twin.mjs'

const page = { site: 'https://docs.bossanova.dev', resolve: (link) => link }

describe('the Markdown copy of a page', () => {
  it('writes out what a browser draws', () => {
    const copy = toMarkdown(
      [
        '---',
        'title: Merge',
        '---',
        '',
        '## Merge {#merge}',
        '',
        '<CommandTabs app="Click **Merge**." cli="boss merge <session-id>" mcp="merge_session" />',
        '',
        '<Screenshot src="list" alt="The session list" />',
      ].join('\n'),
      page,
    )
    expect(copy).toContain('Click **Merge**.')
    expect(copy).toContain('```bash\nboss merge <session-id>\n```')
    expect(copy).toContain('merge_session')
    expect(copy).toContain('The session list')
    expect(copy).not.toMatch(/<CommandTabs|<Screenshot|title: Merge/)
  })
})

describe('asking for Markdown', () => {
  it('knows an agent from a browser', () => {
    expect(wantsMarkdown('text/markdown, text/html;q=0.9')).toBe(true)
    expect(wantsMarkdown('text/html,application/xhtml+xml,*/*;q=0.8')).toBe(false)
    expect(markdownFor('/guides/notes/')).toBe('/guides/notes.md')
    expect(markdownFor('/llms.txt')).toBeNull()
  })

  it('answers with the copy at the same address', async () => {
    const response = await onRequest({
      request: new Request('https://docs.bossanova.dev/guides/notes', {
        headers: { Accept: 'text/markdown' },
      }),
      next: async () => new Response('<html>', { headers: { 'Content-Type': 'text/html' } }),
      env: { ASSETS: { fetch: async (url) => new Response(`# ${new URL(url).pathname}`) } },
    })
    expect(await response.text()).toBe('# /guides/notes.md')
    expect(response.headers.get('Content-Type')).toContain('text/markdown')
    expect(response.headers.get('Vary')).toBe('Accept')
  })
})

describe('checking the examples', () => {
  const surface = {
    globalFlags: [{ name: 'remote' }],
    groups: [
      {
        commands: [
          { path: 'boss ls', usage: 'boss ls [flags]', flags: [{ name: 'json' }] },
          { path: 'boss session pause', usage: 'boss session pause <session-id>', flags: [] },
        ],
      },
    ],
    tools: [{ name: 'get_session', inputSchema: { properties: { id: {} }, required: ['id'] } }],
    procedures: [{ name: 'ProxyGetSession' }],
  }

  it('finds the commands in a snippet', () => {
    expect(commandsIn('cd x && FOO=1 boss ls \\\n  --json # all\ngit status')).toEqual([
      'boss ls --json',
    ])
  })

  it('wants the argument of a complete command, but not in a sentence', () => {
    expect(problemsIn('```bash\nboss session pause\n```\n', surface)).toEqual([
      '“boss session pause” needs <session-id>: boss session pause',
    ])
    expect(problemsIn('Run `boss session pause` first.\n', surface)).toEqual([])
  })

  it('names what the program does not have', () => {
    const problems = problemsIn(
      [
        '```bash',
        'boss ls --json',
        'boss ls --colour',
        'boss session stop abc',
        '```',
        '',
        `<CommandTabs mcp="get_session" mcpArgs='{"session": "x"}' api="GetSession" />`,
      ].join('\n'),
      surface,
    )
    expect(problems.join('\n')).toMatch(/no --colour/)
    expect(problems.join('\n')).toMatch(/“boss session stop” is not a command/)
    expect(problems.join('\n')).toMatch(/takes no “session”/)
    expect(problems.join('\n')).toMatch(/no API method is called GetSession/)
    expect(problems).toHaveLength(5)
  })
})

describe('the generated reference', () => {
  it('gives every method a heading that a link can reach', async () => {
    const pages = apiPages(await loadReference())
    const text = pages.map(({ body, content }) => body ?? content).join('\n')
    expect(text).toContain('## ProxyListSessions {#proxylistsessions}')
    // A dot would end the id early, and the build would read the rest as code.
    expect(text).not.toMatch(/\{#[^}]*\.[^}]*\}/)
  })
})
