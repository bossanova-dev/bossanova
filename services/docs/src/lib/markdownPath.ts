/** Where the Markdown copy of a page lives. `plugins/agent-pages.mjs` writes them. */
export function markdownPath(pathname: string): string {
  const page = pathname.replace(/\/+$/, '')
  return page === '' ? '/index.md' : `${page}.md`
}
