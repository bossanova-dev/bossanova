import { cell, fence, frontmatter, mdx, publicText, table } from './text.mjs'
import { TOPICS, toolTopic } from './topics.mjs'
import { equivalents, toolLink } from './links.mjs'

const TIER = {
  read: 'Reads only',
  write: 'Changes something',
  destructive: 'Merges, deletes or cannot be undone',
}

function typeName(schema = {}) {
  const types = [].concat(schema.type ?? 'any').filter((type) => type !== 'null')
  if (types[0] === 'array') return `list of ${typeName(schema.items)}`
  return (
    { string: 'text', integer: 'whole number', boolean: 'true or false', object: 'object' }[
      types[0]
    ] ?? types[0]
  )
}

export function where(tool, data) {
  if (tool.isHostedOnly) return 'Hosted server only'
  return data.hostedTools.has(tool.name) ? 'Local and hosted servers' : 'Local server only'
}

function sample(name, schema = {}) {
  const type = [].concat(schema.type ?? 'string').find((candidate) => candidate !== 'null')
  if (schema.enum) return schema.enum[0]
  if (type === 'array') return [sample(name.replace(/s$/, ''), schema.items)]
  if (type === 'boolean') return true
  if (type === 'integer' || type === 'number') return 1
  if (type === 'object') return {}
  if (/schedule/.test(name)) return '0 9 * * 1-5'
  if (/_id$|^id$/.test(name)) return `<${name}>`
  return `<${name}>`
}

function toolSection(tool, data) {
  const schema = tool.inputSchema ?? {}
  const properties = Object.entries(schema.properties ?? {})
  const required = new Set(schema.required ?? [])
  const parts = [
    `## ${tool.name} {#${tool.name}}`,
    mdx(publicText(tool.description)),
    `**${TIER[tool.tier]}.** ${where(tool, data)}.`,
  ]
  if (properties.length) {
    const sorted = [...properties].sort(
      ([a], [b]) => Number(required.has(b)) - Number(required.has(a)),
    )
    parts.push(
      table(
        ['Argument', 'Type', 'What it is'],
        sorted.map(([name, property]) => [
          `\`${name}\`${required.has(name) ? ' (required)' : ''}`,
          typeName(property),
          cell(publicText(property.description ?? '')) || ' ',
        ]),
      ),
    )
  }
  const args = Object.fromEntries(
    properties
      .filter(([name]) => required.has(name))
      .map(([name, property]) => [name, sample(name, property)]),
  )
  parts.push(fence('json', JSON.stringify({ name: tool.name, arguments: args }, null, 2)))
  const same = equivalents({ mcp: tool.name }, data)
  if (same) parts.push(same)
  return parts.join('\n\n')
}

export function mcpPages(data) {
  const { tools } = data.surface
  const byTopic = (topic) => tools.filter((tool) => toolTopic(tool.name, data.operations) === topic)
  const pages = TOPICS.filter((topic) => byTopic(topic).length).map((topic, index) => ({
    file: `mcp/${topic.slug}.md`,
    body: [
      frontmatter({
        title: `MCP tools: ${topic.title.toLowerCase()}`,
        sidebar_label: topic.title,
        sidebar_position: index + 2,
        description: `Every Bossanova MCP tool for ${topic.title.toLowerCase()}, with its arguments and an example call.`,
        slug: `/reference/mcp/${topic.slug}`,
        custom_edit_url: null,
      }),
      topic.intro,
      ...byTopic(topic).map((tool) => toolSection(tool, data)),
    ].join('\n\n'),
  }))
  const count = (tier) => tools.filter((tool) => tool.tier === tier).length
  const index = {
    file: 'mcp/index.md',
    body: [
      frontmatter({
        title: 'MCP tool reference',
        sidebar_label: 'Overview',
        sidebar_position: 1,
        description:
          'Every tool the Bossanova MCP server offers, what it changes and where it runs.',
        slug: '/reference/mcp',
        custom_edit_url: null,
      }),
      'An agent that speaks the Model Context Protocol can run Bossanova through these tools. [Connect an agent](/guides/mcp) shows how to set it up.',
      `There are two servers. The local one, \`boss-mcp\`, talks to the computer it runs on. The hosted one, at \`https://mcp.bossanova.dev/mcp\`, reaches every computer signed in to your account. Between them they offer ${tools.length} tools: ${count('read')} only read, ${count('write')} change something, and ${count('destructive')} merge, delete or do something you cannot undo.`,
      'Arguments use `snake_case`, and ids come from the matching `list_` tool.',
      ...TOPICS.filter((topic) => byTopic(topic).length).flatMap((topic) => [
        `## ${topic.title}`,
        table(
          ['Tool', 'Effect', 'Server'],
          byTopic(topic).map((tool) => [
            toolLink(tool.name, data),
            TIER[tool.tier],
            where(tool, data)
              .replace(/ servers?| server only/, '')
              .replace('Hosted', 'Hosted only')
              .replace(/^Local$/, 'Local only'),
          ]),
        ),
      ]),
    ].join('\n\n'),
  }
  return [index, ...pages]
}
