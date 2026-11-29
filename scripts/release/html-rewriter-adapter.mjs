import { HTMLRewriter as WasmHTMLRewriter } from 'html-rewriter-wasm'

/**
 * @typedef {import('html-rewriter-wasm').ElementHandlers} ElementHandlers
 * @typedef {import('html-rewriter-wasm').DocumentHandlers} DocumentHandlers
 */

/**
 * Subset of Cloudflare Workers' `HTMLRewriter` API backed by `html-rewriter-wasm`.
 * Each `transform()` call allocates its own Wasm rewriter lazily when the returned
 * response body is read and always calls `free()` in `finally` to avoid Wasm leaks.
 */
export class HTMLRewriter {
  /** @type {Array<{ selector: string, handlers: ElementHandlers }>} */
  #elementHandlers = []

  /** @type {DocumentHandlers[]} */
  #documentHandlers = []

  /**
   * Register element handlers for a CSS selector.
   *
   * @param {string} selector
   * @param {ElementHandlers} handlers
   * @returns {this}
   */
  on(selector, handlers) {
    this.#elementHandlers.push({ selector, handlers })
    return this
  }

  /**
   * Register document-level handlers.
   *
   * @param {DocumentHandlers} handlers
   * @returns {this}
   */
  onDocument(handlers) {
    this.#documentHandlers.push(handlers)
    return this
  }

  /**
   * Return a new Response whose body streams through lol-html with all registered handlers.
   *
   * @param {Response} response
   * @returns {Response}
   */
  transform(response) {
    const headers = new Headers(response.headers)
    headers.delete('Content-Length')
    if (!response.body) {
      return new Response(null, {
        headers,
        status: response.status,
        statusText: response.statusText,
      })
    }

    const elementHandlers = [...this.#elementHandlers]
    const documentHandlers = [...this.#documentHandlers]
    const source = response.body
    let started = false

    const stream = new ReadableStream({
      async pull(controller) {
        if (started) return
        started = true
        const reader = source.getReader()
        const rewriter = new WasmHTMLRewriter((chunk) => {
          if (chunk.byteLength > 0) controller.enqueue(new Uint8Array(chunk))
        })
        try {
          for (const { selector, handlers } of elementHandlers) rewriter.on(selector, handlers)
          for (const handlers of documentHandlers) rewriter.onDocument(handlers)
          while (true) {
            const { done, value } = await reader.read()
            if (done) break
            await rewriter.write(value)
          }
          await rewriter.end()
          controller.close()
        } catch (error) {
          controller.error(error)
        } finally {
          rewriter.free()
          reader.releaseLock()
        }
      },
      async cancel(reason) {
        if (!started) await source.cancel(reason)
      },
    })

    return new Response(stream, {
      headers,
      status: response.status,
      statusText: response.statusText,
    })
  }
}
