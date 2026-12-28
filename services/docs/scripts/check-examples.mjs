// Every command, flag, MCP tool and API method that a page shows has to exist in the program.
// surface.json is written by `make gen-docs-reference` from the real CLI, MCP server and API.
//
//   node scripts/check-examples.mjs

import { globSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { pathToFileURL } from 'node:url'
import { parsePage, propsOf, walk } from './markdown-twin.mjs'

const SHELL_LANGUAGES = new Set(['bash', 'sh', 'shell', 'console'])
/** Added to every command by the CLI library, so the surface leaves them out. */
const BUILT_IN_FLAGS = ['help']
/** Text in quotes, which may hold anything. */
const QUOTED = /"(?:[^"\\]|\\.)*"|'[^']*'/g
/** What comes before a command: a prompt sign, environment settings and `boss` itself. */
const LEADING = /^(?:\$\s*)?(?:[A-Z_][A-Z0-9_]*=(?:"[^"]*"|\S*)\s+)*boss(?=\s|$)/

/** The `boss` commands in a shell snippet, one string each, continuation lines joined. */
export function commandsIn(shell) {
  return shell
    .replace(/\s*\\\n\s*/g, ' ')
    .replace(QUOTED, "''")
    .split('\n')
    .flatMap((line) => line.replace(/(^|\s)#.*$/, '').split(/\s*(?:&&|\|\||;|\|)\s*/))
    .map((command) => command.replace(/^\w*=?\$\(/, '').trim())
    .filter((command) => LEADING.test(command))
    .map((command) => command.replace(LEADING, 'boss'))
}

const parentOf = (path, commands) =>
  [...commands.keys()].some((other) => other.startsWith(`${path} `))

/** What is wrong with one `boss` command, or null. */
export function problemWith(command, surface) {
  const words = command.split(/\s+/)
  const globals = new Set([...surface.globalFlags.map((flag) => flag.name), ...BUILT_IN_FLAGS])
  const commands = new Map(
    surface.groups.flatMap((group) => group.commands).map((c) => [c.path, c]),
  )
  const parents = new Set(
    [...commands.keys()].flatMap((path) =>
      path.split(' ').map((_, i, all) => all.slice(0, i + 1).join(' ')),
    ),
  )
  let path = 'boss'
  let at = 1
  while (at < words.length) {
    if (words[at].startsWith('--') && path === 'boss') {
      // A global flag before the subcommand, with its value.
      at += words[at].includes('=') || words[at] === '--help' ? 1 : 2
      continue
    }
    if (!parents.has(`${path} ${words[at]}`)) {
      break
    }
    path = `${path} ${words[at]}`
    at += 1
  }
  const known = commands.get(path)
  const next = words[at]
  if (!known && path !== 'boss' && !words.includes('--help')) {
    return `“${path}${next ? ` ${next}` : ''}” is not a command`
  }
  // A group such as `boss session` takes no arguments, so a word after it was meant as a command.
  const takesArguments = /[<[](?!flags|command)/.test((known?.usage ?? '').replace('[flags]', ''))
  if (next && /^[a-z]/.test(next) && parentOf(path, commands) && !takesArguments) {
    return `“${path} ${next}” is not a command`
  }
  const flags = new Set([...globals, ...(known?.flags ?? []).map((flag) => flag.name)])
  for (const word of words.slice(at)) {
    const flag = /^--([a-z][a-z0-9-]*)/.exec(word)?.[1]
    if (flag && !flags.has(flag)) {
      return `“${path}” has no --${flag}`
    }
  }
  return null
}

/**
 * What a complete command without any argument needs, or null: `boss daemon remove` needs
 * `<machine>`. With one argument it passes, because a flag can stand in for the others.
 */
export function missingArgument(command, surface) {
  const commands = surface.groups.flatMap((group) => group.commands)
  const known = commands
    .filter((c) => command === c.path || command.startsWith(`${c.path} `))
    .sort((a, b) => b.path.length - a.path.length)[0]
  if (!known || command.includes('--help')) {
    return null
  }
  const types = new Map(
    [...surface.globalFlags, ...(known.flags ?? [])].map((f) => [f.name, f.type]),
  )
  const required = known.usage.replace(/\[[^\]]*\]/g, '').match(/<[^>]+>/g) ?? []
  if (required.length === 0) {
    return null
  }
  let isValue = false
  for (const word of command.slice(known.path.length).split(/\s+/).filter(Boolean)) {
    if (isValue) {
      isValue = false
    } else if (word.startsWith('--')) {
      isValue = !word.includes('=') && types.get(word.slice(2)) !== ''
    } else if (/^[<>]$/.test(word)) {
      break
    } else if (!word.startsWith('-') || word === '-') {
      return null
    }
  }
  return `“${known.path}” needs ${required[0]}`
}

/** Everything wrong with one page's examples. */
export function problemsIn(source, surface) {
  const tools = new Map(surface.tools.map((tool) => [tool.name, tool]))
  const procedures = new Set(surface.procedures.map((procedure) => procedure.name))
  const found = []
  const checkShell = (shell, isComplete = true) => {
    for (const command of commandsIn(shell)) {
      const problem =
        problemWith(command, surface) ?? (isComplete ? missingArgument(command, surface) : null)
      if (problem) {
        found.push(`${problem}: ${command}`)
      }
    }
  }
  let page
  try {
    page = parsePage(source)
  } catch (error) {
    return [`the page does not parse: ${error.reason ?? error.message}`]
  }
  walk(page, (node) => {
    if (node.type === 'code' && SHELL_LANGUAGES.has(node.lang)) {
      checkShell(node.value)
    }
    if (node.type === 'inlineCode' && /^boss [a-z]/.test(node.value) && !/[…*]/.test(node.value)) {
      // In a sentence, a command is often only named.
      checkShell(node.value, false)
    }
    if (node.name !== 'CommandTabs') {
      return
    }
    const { cli, mcp, mcpArgs, api } = propsOf(node)
    if (cli) {
      checkShell(cli)
    }
    if (mcp && !tools.has(mcp)) {
      found.push(`no MCP tool is called ${mcp}`)
    }
    if (api && !procedures.has(api)) {
      found.push(`no API method is called ${api}`)
    }
    if (mcp && mcpArgs && tools.has(mcp)) {
      const known = tools.get(mcp).inputSchema?.properties ?? {}
      let given
      try {
        given = JSON.parse(mcpArgs)
      } catch {
        found.push(`the arguments for ${mcp} are not JSON`)
        return
      }
      for (const name of Object.keys(given)) {
        if (!(name in known)) {
          found.push(`${mcp} takes no “${name}”; it takes ${Object.keys(known).join(', ')}`)
        }
      }
      for (const name of tools.get(mcp).inputSchema?.required ?? []) {
        if (!(name in given)) {
          found.push(`${mcp} needs “${name}”`)
        }
      }
    }
  })
  return found
}

function main() {
  const root = join(import.meta.dirname, '..')
  const surface = JSON.parse(readFileSync(join(root, 'reference/surface.json'), 'utf8'))
  let count = 0
  // The generated pages are written from surface.json itself.
  for (const file of globSync('docs/**/*.{md,mdx}', { cwd: root }).filter(
    (path) => !path.includes('generated/'),
  )) {
    for (const problem of problemsIn(readFileSync(join(root, file), 'utf8'), surface)) {
      count += 1
      console.error(`${file}: ${problem}`)
    }
  }
  if (count > 0) {
    console.error(
      `\n${count} example${count === 1 ? '' : 's'} would not work. If the program changed, run make gen-docs-reference.`,
    )
    process.exit(1)
  }
  console.log('Every example matches the program.')
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? '').href) {
  main()
}
