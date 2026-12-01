// Compares one screen's two inventories, the web's page and the Mac's window, as `make
// macos-parity` captures them: every element the web shows that the Mac lacks, every element
// the Mac shows that the web lacks, and every element the two place or size differently. An
// element is the same on both sides when the Mac's element carries the web's words near where
// the web draws them; a Mac control often reads as one element holding several of the web's
// runs of text, as a card does. Deliberate differences come from the deviations list
// (services/macos/parity/deviations.json), each with its reason.

/** @typedef {{ x: number, y: number, w: number, h: number }} Box */
/** @typedef {Box & { role: string, name: string }} Item */
/** @typedef {Item & { n: string }} Named */
/**
 * @typedef {{
 *   reason: string,
 *   screens?: string[],
 *   region?: { x: number, y: number, w: number, h: number },
 *   dx?: number,
 *   dy?: number,
 *   name?: string,
 *   side?: 'web' | 'mac',
 * }} Deviation
 */
/** @typedef {{ name: string, dx: number, dy: number, dw: number, dh: number, web: Item, mac: Item }} Move */

/** How far apart, in points, the two sides may draw one element and still be matched. */
export const NEAR = 24
/** The drift, in points, from which a matched element counts as moved or resized. */
export const DRIFT = 6
/** How far an element of the same words may have moved and still be the same element. */
export const FAR = 160

/**
 * Words as both sides compare them: lower case, one space, no punctuation but what names carry
 * (`#12644`, `+292`, `−24`, `fre-2541`), and an ellipsis as three full stops.
 * @param {string} s
 */
export function normalize(s) {
  return s
    .toLowerCase()
    .replace(/…/g, '...')
    .replace(/[^\p{L}\p{N}#+−\-./ ]+/gu, ' ')
    .replace(/\s+/g, ' ')
    .trim()
}

/** @param {Box} a */
const center = (a) => ({ x: a.x + a.w / 2, y: a.y + a.h / 2 })

/**
 * Whether `a`'s centre falls within `b` grown by `slack` on every side.
 * @param {Box} a
 * @param {Box} b
 * @param {number} slack
 */
const within = (a, b, slack) => {
  const c = center(a)
  return (
    c.x >= b.x - slack && c.x <= b.x + b.w + slack && c.y >= b.y - slack && c.y <= b.y + b.h + slack
  )
}

/** @param {Box} a @param {Box} b */
const distance = (a, b) => Math.hypot(center(a).x - center(b).x, center(a).y - center(b).y)

/**
 * The web item where the Mac is meant to draw it: deviations that move a region shift it.
 * @param {Item} item
 * @param {Deviation[]} deviations
 * @returns {Item}
 */
function expected(item, deviations) {
  for (const d of deviations) {
    if (!d.region || !within(item, d.region, 0)) continue
    return { ...item, x: item.x + (d.dx ?? 0), y: item.y + (d.dy ?? 0) }
  }
  return item
}

/**
 * Whether a deviation accepts this element being on one side only.
 * @param {Named} item
 * @param {'web' | 'mac'} side
 * @param {Deviation[]} deviations
 */
const accepted = (item, side, deviations) =>
  deviations.some((d) => d.name !== undefined && d.side === side && normalize(d.name) === item.n)

/**
 * The elements a side shows inside its viewport, with their words, once each.
 * @param {Item[]} items
 * @param {{ w: number, h: number }} viewport
 * @returns {Named[]}
 */
function shown(items, viewport) {
  const seen = new Set()
  const out = []
  for (const i of items) {
    const n = normalize(i.name ?? '')
    if (!n || i.role === 'Window') continue
    if (i.x >= viewport.w || i.y >= viewport.h || i.x + i.w <= 0 || i.y + i.h <= 0) continue
    const key = `${n}@${Math.round(center(i).x / 8)},${Math.round(center(i).y / 8)}`
    if (seen.has(key)) continue
    seen.add(key)
    out.push({ ...i, n })
  }
  return out
}

/**
 * One screen's differences.
 * @param {Item[]} web
 * @param {Item[]} mac
 * @param {{ screen?: string, web?: { w: number, h: number }, mac?: { w: number, h: number }, deviations?: Deviation[] }} [options]
 * @returns {{ missing: Named[], extra: Named[], moved: Move[] }}
 */
export function compare(web, mac, options = {}) {
  const screen = options.screen ?? ''
  const deviations = (options.deviations ?? []).filter(
    (d) => !d.screens || d.screens.includes(screen),
  )
  const W = shown(web, options.web ?? { w: 1440, h: 900 }).map((w) => ({
    ...w,
    at: expected(w, deviations),
  }))
  const M = shown(mac, options.mac ?? { w: 1440, h: 932 })

  /** @type {Named[]} */
  const missing = []
  /** @type {Move[]} */
  const moved = []
  const matched = new Set()
  for (const w of W) {
    const near = (/** @type {Item} */ m) => within(w.at, m, NEAR) || within(m, w.at, NEAR)
    const holder = M.some((m) => m.n.includes(w.n) && near(m))
    const exact = M.filter((m) => m.n === w.n && distance(m, w.at) <= FAR).sort(
      (a, b) => distance(a, w.at) - distance(b, w.at),
    )[0]
    // A nearby element holding the words is a better match than the same words drawn further off.
    if (exact && (near(exact) || !holder)) {
      matched.add(exact)
      // Text matched to a control wrapping it, or the reverse, has another box by nature: only
      // where their centres sit is compared.
      const sameKind = (exact.role === 'StaticText') === (w.role === 'StaticText')
      const dx = sameKind ? exact.x - w.at.x : Math.round(center(exact).x - center(w.at).x)
      const dy = sameKind ? exact.y - w.at.y : Math.round(center(exact).y - center(w.at).y)
      const dw = sameKind ? exact.w - w.w : 0
      const dh = sameKind ? exact.h - w.h : 0
      if (Math.max(Math.abs(dx), Math.abs(dy), Math.abs(dw), Math.abs(dh)) >= DRIFT)
        moved.push({ name: w.name, dx, dy, dw, dh, web: w, mac: exact })
      continue
    }
    if (!holder && !accepted(w, 'web', deviations)) missing.push(w)
  }
  const extra = M.filter(
    (m) =>
      !matched.has(m) &&
      !W.some(
        (w) =>
          (m.n.includes(w.n) || w.n.includes(m.n)) &&
          (within(w.at, m, NEAR) || within(m, w.at, NEAR)),
      ) &&
      !accepted(m, 'mac', deviations),
  )
  return { missing, extra, moved }
}
