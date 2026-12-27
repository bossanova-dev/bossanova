/// Puts a Mark up button on each picture of the review page, in the highlight helper's world. The
/// buttons sit in a closed shadow root over the page, so neither one's styles reach the other.
enum ProofPictures {
  static let helper = #"""
    (() => {
      const doc = document
      const win = window
      const MIN_WIDTH = 140
      const MIN_HEIGHT = 60
      const MAX_SIDE = 2400
      const post = (m) => win.webkit.messageHandlers.proofQuote.postMessage({ v: 1, ...m })
      if (!doc.body) return

      const layer = doc.createElement('div')
      // Over the page's own pictures, and under anything the page raises over itself.
      layer.style.cssText = 'position:absolute;top:0;left:0;width:0;height:0;z-index:1'
      const root = layer.attachShadow({ mode: 'closed' })
      const sheet = new win.CSSStyleSheet()
      sheet.replaceSync(`
        button{position:absolute;transform:translate(-100%,-100%);display:flex;align-items:center;gap:6px;height:34px;padding:0 13px;
          border:0;border-radius:17px;background:rgba(20,22,26,.82);color:#fff;font:600 13px -apple-system,system-ui,sans-serif;
          white-space:nowrap;-webkit-tap-highlight-color:transparent;-webkit-user-select:none}
        button::before{content:'';position:absolute;inset:-6px}
        button:active{background:rgba(20,22,26,1)}
        svg{width:14px;height:14px;fill:none;stroke:currentColor;stroke-width:2;stroke-linecap:round;stroke-linejoin:round}
      `)
      root.adoptedStyleSheets = [sheet]
      doc.body.appendChild(layer)

      const squash = (s) => (s ?? '').replace(/\s+/g, ' ').trim()
      const caption = (img) => {
        const shot = img.closest('[data-cap]')
        const figure = img.closest('figure')?.querySelector('figcaption')
        return squash(shot?.getAttribute('data-cap') || img.alt || figure?.textContent)
      }
      const heading = (img) => {
        let best = ''
        for (const h of doc.querySelectorAll('h1, h2, h3, h4')) {
          if (h.compareDocumentPosition(img) & 4) best = squash(h.textContent)
          else break
        }
        return best
      }

      const encode = (source, width, height) => {
        const scale = Math.min(1, MAX_SIDE / Math.max(width, height))
        const canvas = doc.createElement('canvas')
        canvas.width = Math.max(1, Math.round(width * scale))
        canvas.height = Math.max(1, Math.round(height * scale))
        canvas.getContext('2d').drawImage(source, 0, 0, canvas.width, canvas.height)
        return canvas.toDataURL('image/png').split(',')[1]
      }
      // A sandboxed page's own pictures count as another site's, whose pixels a canvas will not give
      // back. Asked for again, one its host lets any page read comes with them.
      const refetch = async (img) => {
        const answer = await win.fetch(img.currentSrc || img.src, { mode: 'cors', credentials: 'omit' })
        const bitmap = await win.createImageBitmap(await answer.blob())
        return encode(bitmap, bitmap.width, bitmap.height)
      }
      const open = async (img) => {
        const about = { caption: caption(img), anchor: heading(img) }
        try {
          let data
          try {
            data = encode(img, img.naturalWidth, img.naturalHeight)
          } catch {
            data = await refetch(img)
          }
          post({ type: 'proof:picture', data, ...about })
        } catch {
          post({ type: 'proof:picture:failed' })
        }
      }

      const buttons = new Map()
      const make = (img) => {
        const b = doc.createElement('button')
        b.type = 'button'
        const about = caption(img)
        b.setAttribute('aria-label', about ? `Mark up: ${about}` : 'Mark up this picture')
        const svg = doc.createElementNS('http://www.w3.org/2000/svg', 'svg')
        svg.setAttribute('viewBox', '0 0 24 24')
        const path = doc.createElementNS('http://www.w3.org/2000/svg', 'path')
        path.setAttribute('d', 'M17 3a2.85 2.83 0 1 1 4 4L7.5 20.5 2 22l1.5-5.5Z')
        svg.appendChild(path)
        b.append(svg, 'Mark up')
        b.addEventListener('click', (e) => {
          e.preventDefault()
          e.stopPropagation()
          if (e.isTrusted) open(img)
        })
        root.appendChild(b)
        return b
      }

      const isPinned = (el) => {
        for (let n = el; n && n !== doc.body; n = n.parentElement) if (win.getComputedStyle(n).position === 'fixed') return true
        return false
      }
      const place = () => {
        const origin = layer.getBoundingClientRect()
        const seen = new Set()
        for (const img of doc.images) {
          const r = img.getBoundingClientRect()
          if (!img.complete || img.naturalWidth < MIN_WIDTH || r.width < MIN_WIDTH || r.height < MIN_HEIGHT || isPinned(img)) continue
          seen.add(img)
          let b = buttons.get(img)
          if (!b) buttons.set(img, (b = make(img)))
          b.style.left = `${Math.min(r.right, doc.documentElement.clientWidth) - origin.left - 8}px`
          b.style.top = `${r.bottom - origin.top - 8}px`
        }
        for (const [img, b] of buttons) {
          if (seen.has(img)) continue
          b.remove()
          buttons.delete(img)
        }
      }
      let isDue = false
      const later = () => {
        if (isDue) return
        isDue = true
        win.requestAnimationFrame(() => {
          isDue = false
          place()
        })
      }
      doc.addEventListener('load', later, true)
      doc.addEventListener('toggle', later, true)
      doc.addEventListener('scroll', later, { capture: true, passive: true })
      win.addEventListener('resize', later)
      new win.ResizeObserver(later).observe(doc.body)
      new win.MutationObserver(later).observe(doc.body, {
        childList: true,
        subtree: true,
        attributes: true,
        attributeFilter: ['class', 'hidden', 'open', 'src'],
      })
      later()
    })()
    """#
}
