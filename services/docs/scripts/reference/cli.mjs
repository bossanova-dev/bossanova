import { anchor, cell, fence, frontmatter, mdx, publicText, table } from './text.mjs'
import { TOPICS, commandTopic } from './topics.mjs'
import { equivalents } from './links.mjs'

const DEPRECATED = /^boss (viewer|account devices)\b/

const TYPES = {
  string: 'text',
  stringArray: 'text, repeatable',
  strings: 'text, repeatable',
  int: 'number',
  int32: 'number',
  duration: 'duration',
}

function flagType(type) {
  // Cobra takes a flag's value name from the first back-quoted words of its
  // help, which is sometimes a whole command.
  if (!type) return ''
  return ` <${TYPES[type] ?? (/^[\w-]+$/.test(type) ? type : 'text')}>`
}

function flagRows(flags) {
  return flags.map((flag) => [
    `\`--${flag.name}${flagType(flag.type)}\``,
    cell(publicText(flag.usage)) + (flag.default ? ` Default: \`${flag.default}\`.` : ''),
  ])
}

function commandSection(command, data) {
  const parts = [`## ${command.path} {#${anchor(command.path.replace(/^boss /, ''))}}`]
  parts.push(`${mdx(command.synopsis)}.`.replace(/\.\.$/, '.'))
  parts.push(fence('bash', command.usage))
  const long = (command.long ?? '')
    .split(/\n\s*\n/)
    .map((paragraph) => mdx(publicText(paragraph)))
    .filter((paragraph) => paragraph && paragraph !== command.synopsis)
  const isShort = long.join(' ').length < 420
  if (isShort) parts.push(...long)
  for (const example of command.examples ?? []) {
    if (example.explanation) parts.push(`${mdx(example.explanation)}:`.replace(/[.:]:$/, ':'))
    parts.push(fence('bash', example.command))
  }
  if (command.flags?.length) parts.push(table(['Flag', 'What it does'], flagRows(command.flags)))
  if (!isShort)
    parts.push(`<details>\n<summary>The fine print</summary>\n\n${long.join('\n\n')}\n\n</details>`)
  const same = equivalents({ cli: command.path }, data)
  if (same) parts.push(same)
  return parts.join('\n\n')
}

export function cliPages(data) {
  const commands = data.surface.groups
    .flatMap((group) => group.commands)
    .filter((command) => !command.isGroup && !DEPRECATED.test(command.path))
  const pages = TOPICS.map((topic, index) => {
    const own = commands.filter((command) => commandTopic(command.path) === topic)
    const rows = own.map((command) => [
      `[\`${command.path}\`](#${anchor(command.path.replace(/^boss /, ''))})`,
      cell(command.synopsis),
    ])
    return {
      file: `cli/${topic.slug}.md`,
      body: [
        frontmatter({
          title: `Commands: ${topic.title.toLowerCase()}`,
          sidebar_label: topic.title,
          sidebar_position: index + 2,
          description: `Every boss command for ${topic.title.toLowerCase()}, with its flags and examples.`,
          slug: `/reference/cli/${topic.slug}`,
          custom_edit_url: null,
        }),
        topic.intro,
        table(['Command', 'What it does'], rows),
        ...own.map((command) => commandSection(command, data)),
      ].join('\n\n'),
    }
  })
  const index = {
    file: 'cli/index.md',
    body: [
      frontmatter({
        title: 'Command line reference',
        sidebar_label: 'Overview',
        sidebar_position: 1,
        description: 'Every boss command on one page, linked to its flags and examples.',
        slug: '/reference/cli',
        custom_edit_url: null,
      }),
      `The \`boss\` command does everything the apps do. Run \`boss\` on its own for the [terminal app](/apps/terminal), or add a command to do one thing and exit. There are ${commands.length} commands, and \`boss <command> --help\` prints what you see here.`,
      `Most commands take \`--json\`, which prints a stable format for scripts. Three flags work everywhere:`,
      table(['Flag', 'What it does'], flagRows(data.surface.globalFlags)),
      ...TOPICS.flatMap((topic) => [
        `## ${topic.title}`,
        table(
          ['Command', 'What it does'],
          commands
            .filter((command) => commandTopic(command.path) === topic)
            .map((command) => [
              `[\`${command.path}\`](/reference/cli/${topic.slug}#${anchor(command.path.replace(/^boss /, ''))})`,
              cell(command.synopsis),
            ]),
        ),
      ]),
    ].join('\n\n'),
  }
  return [index, ...pages]
}
