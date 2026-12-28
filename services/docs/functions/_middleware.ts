// Cloudflare Pages Function. A coding agent asks for a page with
// `Accept: text/markdown`, so it gets the Markdown copy the build wrote next to
// the HTML (plugins/agent-pages.mjs). A browser never sends that type.
// static/_routes.json keeps images and scripts from running this at all.

type Context = {
  request: Request
  next: (input?: Request | string, init?: RequestInit) => Promise<Response>
  env: { ASSETS: { fetch: (input: Request | URL | string) => Promise<Response> } }
}

export function wantsMarkdown(accept: string | null): boolean {
  if (!accept) return false
  const weights = new Map(
    accept.split(',').map((entry) => {
      const [type, ...parameters] = entry.split(';').map((part) => part.trim())
      const quality = parameters.find((parameter) => parameter.startsWith('q='))
      return [type.toLowerCase(), quality ? Number(quality.slice(2)) : 1] as const
    }),
  )
  const markdown = weights.get('text/markdown') ?? 0
  return markdown > 0 && markdown >= (weights.get('text/html') ?? 0)
}

/** `/guides/notes/` → `/guides/notes.md`, or null for a file that is not a page. */
export function markdownFor(pathname: string): string | null {
  const page = pathname.replace(/\/+$/, '')
  if (page === '') return '/index.md'
  return /\.\w+$/.test(page) ? null : `${page}.md`
}

export async function onRequest({ request, next, env }: Context): Promise<Response> {
  const url = new URL(request.url)
  const page = markdownFor(url.pathname)
  if (page === null || (request.method !== 'GET' && request.method !== 'HEAD')) return next()

  if (wantsMarkdown(request.headers.get('Accept'))) {
    const markdown = await env.ASSETS.fetch(new URL(page, url))
    if (markdown.ok) {
      const response = new Response(markdown.body, markdown)
      response.headers.set('Content-Type', 'text/markdown; charset=utf-8')
      response.headers.set('Content-Location', page)
      response.headers.set('Vary', 'Accept')
      return response
    }
  }

  const response = await next()
  const varied = new Response(response.body, response)
  varied.headers.append('Vary', 'Accept')
  return varied
}
