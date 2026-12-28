import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import CommandTabs, { type CommandTabsProps } from './CommandTabs'

// `@theme/*` only resolves inside a Docusaurus build, so `vitest.config.ts`
// points it at the doubles in `src/test/theme/`.

function show(props: CommandTabsProps): HTMLElement {
  const page = document.createElement('div')
  page.innerHTML = renderToStaticMarkup(<CommandTabs {...props} />)
  return page
}

function labels(page: HTMLElement): (string | null)[] {
  return [...page.querySelectorAll('[role="tab"]')].map((tab) => tab.textContent)
}

describe('CommandTabs', () => {
  it('shows a tab for each way to do something, always in the same order', () => {
    const page = show({
      api: 'ProxyListNotes',
      mcp: 'list_notes',
      mcpArgs: { repo_id: 'storefront' },
      cli: 'boss notes ls',
      chat: 'list my notes',
      app: 'Open **Notes**.',
    })
    expect(labels(page)).toEqual(['App', 'Ask an agent', 'Command line', 'MCP', 'API'])
    expect(page.querySelector('strong')?.textContent).toBe('Notes')
    expect(page.textContent).toContain('"repo_id": "storefront"')
    expect(page.textContent).toContain('OrchestratorService/ProxyListNotes')
  })

  it('leaves out a way that does not exist', () => {
    expect(labels(show({ cli: 'boss login' }))).toEqual(['Command line'])
  })
})
