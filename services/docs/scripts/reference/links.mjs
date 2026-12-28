import { anchor } from './text.mjs'
import { commandTopic, toolTopic } from './topics.mjs'

export function cliLink(path) {
  return `[\`${path}\`](/reference/cli/${commandTopic(path).slug}#${anchor(path.replace(/^boss /, ''))})`
}

export function toolLink(name, data) {
  return `[\`${name}\`](/reference/mcp/${toolTopic(name, data.operations).slug}#${name})`
}

export function methodLink(name, data) {
  const group = data.api.groups.find((candidate) => name in candidate.methods)
  return `[\`${name}\`](/reference/api/${group.slug}#${name.toLowerCase()})`
}

/** One line naming the same operation on the other two interfaces. */
export function equivalents(from, data) {
  const [key] = Object.keys(from)
  const matches = data.operations.filter((operation) => operation[key] === from[key])
  const unique = (field) => [
    ...new Set(matches.map((operation) => operation[field]).filter(Boolean)),
  ]
  const parts = []
  if (key !== 'cli') for (const path of unique('cli')) parts.push(`command ${cliLink(path)}`)
  if (key !== 'mcp')
    for (const name of unique('mcp')) parts.push(`MCP tool ${toolLink(name, data)}`)
  if (key !== 'api')
    for (const name of unique('api')) parts.push(`API method ${methodLink(name, data)}`)
  return parts.length ? `**Same thing elsewhere:** ${parts.join(', ')}.` : ''
}
