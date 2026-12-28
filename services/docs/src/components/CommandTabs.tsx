import React from 'react'
import Tabs from '@theme/Tabs'
import TabItem from '@theme/TabItem'
import CodeBlock from '@theme/CodeBlock'
import { boldParts } from '../lib/bold'

/**
 * Tab-sync group for the ways to do one thing. Docusaurus remembers the choice
 * per `groupId`, so every `<CommandTabs>` shares this one. It must differ from
 * the `os` group, or picking macOS would also pick an interface.
 */
export const COMMAND_TABS_GROUP_ID = 'interface'

const API_BASE = 'https://orchestrator.bossanova.dev/bossanova.v1.OrchestratorService'

export type CommandTabsProps = {
  /** Where to click in the Mac, web and iPhone apps. `**bold**` marks a label. */
  app?: string
  /** What to ask an agent that has the boss skill, e.g. `list my repos`. */
  chat?: string
  /** The `boss` command, e.g. `boss notes ls`. */
  cli?: string
  /**
   * Registered MCP tool name. `scripts/guards/check-docs-mcp-props.mjs` proves
   * it exists and `services/docs/scripts/check-examples.mjs` proves the arguments
   * do. Neither can tell whether the tool does what the command beside it
   * does: read its page before you pair them.
   */
  mcp?: string
  mcpArgs?: Record<string, unknown>
  /** API method name, e.g. `ListTriggers`. */
  api?: string
  apiBody?: Record<string, unknown>
}

function AppSteps({ text }: { text: string }): React.ReactElement {
  return (
    <p className="commandTabs__app">
      {boldParts(text).map((part) =>
        part.isBold ? <strong key={part.at}>{part.text}</strong> : part.text,
      )}
    </p>
  )
}

export function mcpCall(name: string, args?: Record<string, unknown>): string {
  return args ? JSON.stringify({ name, arguments: args }, null, 2) : name
}

export function apiCall(method: string, body: Record<string, unknown> = {}): string {
  return [
    `curl ${API_BASE}/${method} \\`,
    '  -H "Authorization: Bearer $BOSSANOVA_TOKEN" \\',
    '  -H "Content-Type: application/json" \\',
    '  -H "Connect-Protocol-Version: 1" \\',
    `  -d '${JSON.stringify(body)}'`,
  ].join('\n')
}

/**
 * One operation, shown each way you can do it. A way that does not exist gets
 * no tab.
 */
export default function CommandTabs(props: CommandTabsProps): React.ReactElement {
  const { app, chat, cli, mcp, mcpArgs, api, apiBody } = props
  const tabs = [
    app && { value: 'app', label: 'App', body: <AppSteps text={app} /> },
    chat && {
      value: 'chat',
      label: 'Ask an agent',
      body: <CodeBlock language="text">{chat}</CodeBlock>,
    },
    cli && {
      value: 'cli',
      label: 'Command line',
      body: <CodeBlock language="bash">{cli}</CodeBlock>,
    },
    mcp && {
      value: 'mcp',
      label: 'MCP',
      body: <CodeBlock language={mcpArgs ? 'json' : 'text'}>{mcpCall(mcp, mcpArgs)}</CodeBlock>,
    },
    api && {
      value: 'api',
      label: 'API',
      body: <CodeBlock language="bash">{apiCall(api, apiBody)}</CodeBlock>,
    },
  ].filter((tab) => typeof tab === 'object')

  return (
    <Tabs groupId={COMMAND_TABS_GROUP_ID} className="commandTabs">
      {tabs.map((tab) => (
        <TabItem
          key={tab.value}
          value={tab.value}
          label={tab.label}
          attributes={{ 'data-testid': `command-tab-${tab.value}` }}
        >
          {tab.body}
        </TabItem>
      ))}
    </Tabs>
  )
}
