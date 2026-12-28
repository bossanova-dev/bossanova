// After a build, writes what agents read next to what browsers read:
//   <page>.md       every page as Markdown
//   llms.txt        the map of the site, one line a page
//   llms-full.txt   every guide in one file, without the generated reference

import { mkdir, readFile, writeFile } from 'node:fs/promises'
import { dirname, join, posix } from 'node:path'
import { toMarkdown } from '../scripts/markdown-twin.mjs'

const INTRO = `# Bossanova

> Bossanova runs coding agents such as Claude Code, Codex, Antigravity and Grok side by side on your own computers. Each session works in its own git worktree and opens a pull request. People steer it from a Mac, iPhone, Apple Watch, web or terminal app, and agents steer it through the \`boss\` command, an MCP server or an HTTP API.

Every page is available as Markdown: add \`.md\` to its address, or send \`Accept: text/markdown\`.

If you are an agent running inside a Bossanova session, start with "Work inside a session". If you were asked to set Bossanova up, start with "Install Bossanova".`

export function markdownPath(permalink) {
  return permalink === '/' ? '/index.md' : `${permalink.replace(/\/$/, '')}.md`
}

/** Doc ids in sidebar order, grouped under the top-level category that holds them. */
function sections(sidebars) {
  const found = []
  const collect = (item) => {
    if (item.type === 'doc' || item.type === 'ref') return [item.id]
    if (item.type !== 'category') return []
    return [...(item.link?.type === 'doc' ? [item.link.id] : []), ...item.items.flatMap(collect)]
  }
  for (const items of Object.values(sidebars)) {
    for (const item of items) {
      const ids = collect(item)
      if (ids.length) found.push({ label: item.label ?? 'Start', ids })
    }
  }
  return found
}

export default function agentPages(context) {
  const site = context.siteConfig.url.replace(/\/$/, '')
  return {
    name: 'bossanova-agent-pages',
    async postBuild({ outDir, plugins }) {
      const docsPlugin = plugins.find((plugin) => plugin.name === 'docusaurus-plugin-content-docs')
      const [version] = docsPlugin.content.loadedVersions
      const bySource = new Map(
        version.docs.map((doc) => [doc.source.replace('@site/docs/', ''), doc]),
      )
      const byId = new Map(version.docs.map((doc) => [doc.id, doc]))
      const pages = new Map()

      await Promise.all(
        version.docs.map(async (doc) => {
          const file = doc.source.replace('@site/docs/', '')
          const source = await readFile(join(context.siteDir, 'docs', file), 'utf8')
          const body = toMarkdown(source, {
            site,
            resolve(link) {
              const target = bySource.get(posix.normalize(posix.join(posix.dirname(file), link)))
              if (!target) throw new Error(`${file} links to ${link}, which is not a page`)
              return markdownPath(target.permalink)
            },
          })
          const text = [
            `# ${doc.title}`,
            doc.description ? `> ${doc.description}` : '',
            `Web page: ${site}${doc.permalink} · All pages: ${site}/llms.txt`,
            body,
          ]
          pages.set(doc.id, `${text.filter(Boolean).join('\n\n')}`)
          const target = join(outDir, markdownPath(doc.permalink))
          await mkdir(dirname(target), { recursive: true })
          await writeFile(target, pages.get(doc.id))
        }),
      )

      const map = sections(version.sidebars)
      const line = (id) => {
        const doc = byId.get(id)
        return `- [${doc.title}](${site}${markdownPath(doc.permalink)})${doc.description ? `: ${doc.description}` : ''}`
      }
      const llms = map.map(({ label, ids }) => `## ${label}\n\n${ids.map(line).join('\n')}`)
      await writeFile(join(outDir, 'llms.txt'), `${[INTRO, ...llms].join('\n\n')}\n`)

      const written = [...new Set(map.flatMap(({ ids }) => ids))].filter(
        (id) => !id.startsWith('generated/'),
      )
      const note = `The generated command, MCP and API pages are not in this file. They are listed in ${site}/llms.txt.`
      await writeFile(
        join(outDir, 'llms-full.txt'),
        `${[INTRO, note, ...written.map((id) => pages.get(id))].join('\n\n---\n\n')}\n`,
      )
    },
  }
}
