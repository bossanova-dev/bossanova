// Turns the source of a docs page into plain Markdown for agents: the same
// words, with the components a browser draws written out as text. It cuts
// replacements into the source by position, so everything it does not know
// stays exactly as the author wrote it.

import remarkFrontmatter from 'remark-frontmatter'
import remarkGfm from 'remark-gfm'
import remarkMdx from 'remark-mdx'
import remarkParse from 'remark-parse'
import { unified } from 'unified'

const parser = unified().use(remarkParse).use(remarkFrontmatter).use(remarkGfm).use(remarkMdx)
const API_BASE = 'https://orchestrator.bossanova.dev/bossanova.v1.OrchestratorService'

// Docusaurus reads `## Title {#id}` before MDX does. MDX alone would take the
// braces for JavaScript, so they become spaces and every position still holds.
export function parsePage(source) {
  const readable = source.replace(
    /^(#{1,6} .*?)(\s*\{#[\w-]+\})[ \t]*$/gm,
    (_, head, id) => head + ' '.repeat(id.length),
  )
  return parser.parse(readable.padEnd(source.length))
}

/** The value of a literal JSX attribute, or an error naming what is not one. */
function literal(node) {
  switch (node.type) {
    case 'Literal':
      return node.value
    case 'TemplateLiteral':
      if (node.expressions.length === 0) return node.quasis[0].value.cooked
      break
    case 'ArrayExpression':
      return node.elements.map(literal)
    case 'ObjectExpression':
      return Object.fromEntries(
        node.properties.map((property) => [
          property.key.name ?? property.key.value,
          literal(property.value),
        ]),
      )
    case 'UnaryExpression':
      if (node.operator === '-') return -literal(node.argument)
      break
    default:
  }
  throw new Error(`a component property must be a plain value, found ${node.type}`)
}

export function propsOf(node) {
  return Object.fromEntries(
    node.attributes.map((attribute) => {
      if (attribute.value === null || attribute.value === undefined) return [attribute.name, true]
      if (typeof attribute.value === 'string') return [attribute.name, attribute.value]
      return [attribute.name, literal(attribute.value.data.estree.body[0].expression)]
    }),
  )
}

export function walk(node, visit) {
  if (visit(node) === false) return
  for (const child of node.children ?? []) walk(child, visit)
}

const code = (language, body) => `\`\`\`${language}\n${body}\n\`\`\``

function commandTabs({ app, chat, cli, mcp, mcpArgs, api, apiBody = {} }) {
  const parts = []
  if (app) parts.push(`In the app: ${app}`)
  if (chat) parts.push(`Ask an agent: "${chat}"`)
  if (cli) parts.push(`Command line:\n\n${code('bash', cli)}`)
  if (mcp)
    parts.push(
      `MCP tool:\n\n${mcpArgs ? code('json', JSON.stringify({ name: mcp, arguments: mcpArgs }, null, 2)) : `\`${mcp}\``}`,
    )
  if (api) parts.push(`API: \`POST ${API_BASE}/${api}\` with body \`${JSON.stringify(apiBody)}\``)
  return parts.join('\n\n')
}

/** What each component says in text. A name missing here keeps its children and loses its tags. */
const COMPONENTS = {
  CommandTabs: commandTabs,
  Screenshot: ({ src, alt, caption }) =>
    `![${alt}](${/^https?:/.test(src) ? src : `/img/app/${src}-light.webp`})${caption ? `\n\n${caption}` : ''}`,
  TerminalDemo: ({ title }) => `(Terminal recording: ${title})`,
}

const OPENERS = {
  TabItem: ({ label, value }) => `**${label ?? value}**\n\n`,
  Card: ({ title, href }) => `- [${title}](${href}): `,
}

function absolute(url, page) {
  if (url.startsWith('pathname://')) return page.site + url.slice('pathname://'.length)
  if (/^(https?:|mailto:|#)/.test(url)) return url
  const [path, hash] = url.split('#')
  const suffix = hash ? `#${hash}` : ''
  if (/\.mdx?$/.test(path)) return `${page.site}${page.resolve(path)}${suffix}`
  if (/\.\w{2,5}$/.test(path)) return page.site + (path.startsWith('/') ? path : `/${path}`)
  return `${page.site}${path === '/' ? '/index' : path.replace(/\/$/, '')}.md${suffix}`
}

/**
 * `page.site` is the site origin and `page.resolve(file)` returns the `.md`
 * path of a linked source file.
 */
export function toMarkdown(source, page) {
  const cuts = []
  const cut = (from, to, text = '') => cuts.push({ from, to, text })

  walk(parsePage(source), (node) => {
    const from = node.position?.start.offset
    const to = node.position?.end.offset
    switch (node.type) {
      case 'yaml':
      case 'mdxjsEsm':
      case 'mdxFlowExpression':
      case 'mdxTextExpression':
        cut(from, to)
        return false
      case 'text': {
        const raw = source.slice(from, to)
        const plain = raw.replace(/\\([{}<])/g, '$1')
        if (plain !== raw) cut(from, to, plain)
        return true
      }
      case 'heading': {
        const id = source
          .slice(from, source.indexOf('\n', from) + 1 || undefined)
          .match(/\s*\{#[\w-]+\}\s*$/)
        if (id) cut(from + id.index, from + id.index + id[0].trimEnd().length)
        return true
      }
      case 'link':
      case 'image': {
        const raw = source.slice(from, to)
        const url = absolute(node.url, page)
        if (url !== node.url) {
          const at = raw.lastIndexOf(`](${node.url}`)
          if (at >= 0) cut(from + at + 2, from + at + 2 + node.url.length, url)
        }
        return true
      }
      case 'mdxJsxFlowElement':
      case 'mdxJsxTextElement': {
        const render = COMPONENTS[node.name]
        if (render) {
          cut(
            from,
            to,
            render(propsOf(node)).replace(
              /\]\((\/[^)]*)\)/g,
              (_, url) => `](${absolute(url, page)})`,
            ),
          )
          return false
        }
        if (node.children.length === 0) {
          cut(from, to)
          return false
        }
        const first = node.children[0].position.start.offset
        const last = node.children.at(-1).position.end.offset
        const open = OPENERS[node.name]?.(propsOf(node)) ?? (node.name === 'summary' ? '**' : '')
        cut(
          from,
          first,
          open.replace(/\]\((\/[^)]*)\)/g, (_, url) => `](${absolute(url, page)})`),
        )
        cut(last, to, node.name === 'summary' ? '**\n\n' : '')
        return true
      }
      default:
        return true
    }
  })

  let at = 0
  let out = ''
  for (const { from, to, text } of cuts.sort((a, b) => a.from - b.from || a.to - b.to)) {
    if (from < at) continue
    out += source.slice(at, from) + text
    at = to
  }
  out += source.slice(at)
  return `${out
    .replace(/[ \t]+$/gm, '')
    .replace(/\n{3,}/g, '\n\n')
    .trim()}\n`
}
