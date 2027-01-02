// Draws the App Store pictures from the captures:
//   node compose.mjs [--captures captures] [--out out] [--only <shot or creative id>]
import { existsSync, mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { parseArgs } from 'node:util'

import { creatives, shots, targets, watchShots, watchTarget } from './shots.config.mjs'
import { creativeHtml, shotHtml, watchHtml } from './template.mjs'
import { chromium, fontUrl } from './website.mjs'

const here = fileURLToPath(new URL('.', import.meta.url))
const { values: args } = parseArgs({
  options: {
    captures: { type: 'string', default: join(here, 'captures') },
    out: { type: 'string', default: join(here, 'out') },
    only: { type: 'string' },
  },
})
const capture = (name) => {
  const file = resolve(args.captures, `${name}.png`)
  if (!existsSync(file)) throw new Error(`missing capture ${file}: run capture.sh`)
  return pathToFileURL(file).href
}

const browser = await chromium.launch()
/** Draws one picture, and fails where its headline does not fit or its font did not load. */
const draw = async (html, { width, height }, file, lines) => {
  const page = await browser.newPage({ viewport: { width, height }, deviceScaleFactor: 1 })
  const scratch = `${file}.html`
  writeFileSync(scratch, html)
  await page.goto(pathToFileURL(scratch).href)
  await page.evaluate(() => document.fonts.ready)
  const problem = await page.evaluate((most) => {
    if ([...document.images].some((i) => !i.naturalWidth)) return 'a capture did not load'
    const h1 = document.querySelector('#headline')
    if (!h1) return ''
    if (!document.fonts.check('750 40px "Inter Display"')) return 'Inter did not load'
    const count = Math.round(h1.offsetHeight / parseFloat(getComputedStyle(h1).fontSize))
    if (count > most) return `the headline takes ${count} lines, more than ${most}`
    // The words themselves, not their box, which is as wide as the picture.
    const words = document.createRange()
    words.selectNodeContents(h1)
    const touches = (a, b) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom
    const devices = [...document.querySelectorAll('[data-device]')].map((d) => d.getBoundingClientRect())
    if ([...words.getClientRects()].some((line) => devices.some((d) => touches(line, d)))) return 'the headline runs into the device'
    return h1.scrollWidth > h1.clientWidth ? 'the headline is wider than its box' : ''
  }, lines)
  if (problem) throw new Error(`${file}: ${problem}`)
  await page.screenshot({ type: 'png', path: file })
  await page.close()
  rmSync(scratch)
}

try {
  const jobs = []
  for (const target of targets) {
    mkdirSync(join(args.out, target.id), { recursive: true })
    for (const [i, shot] of shots.entries()) {
      if (args.only && args.only !== shot.id) continue
      const html = shotHtml({ shot, index: i, count: shots.length, capture: capture(shot.capture), ...target, fontUrl })
      jobs.push(() => draw(html, target, join(args.out, target.id, `${i + 1}-${shot.id}.png`), 2))
    }
  }
  mkdirSync(join(args.out, 'creative'), { recursive: true })
  for (const creative of creatives) {
    if (args.only && args.only !== creative.id) continue
    const captures = { question: capture('question'), list: capture('list') }
    jobs.push(() => draw(creativeHtml({ creative, captures, fontUrl }), creative, join(args.out, 'creative', `${creative.id}.png`), 3))
  }
  // Four at a time: each holds a picture of up to ten million pixels.
  await Promise.all(Array.from({ length: 4 }, async () => { for (let job = jobs.shift(); job; job = jobs.shift()) await job() }))
  if (!args.only) {
    mkdirSync(join(args.out, 'watch'), { recursive: true })
    // Drawn too, because Apple refuses a picture with transparency and a capture has it.
    for (const [i, name] of watchShots.entries())
      await draw(watchHtml(capture(`watch-${name}`)), watchTarget, join(args.out, 'watch', `${i + 1}-${name}.png`), 0)
  }
} finally {
  await browser.close()
}
console.log(`drawn in ${args.out}`)
