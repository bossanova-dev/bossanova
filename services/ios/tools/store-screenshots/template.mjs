import { look } from './shots.config.mjs'

const escape = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/"/g, '&quot;')

const base = (fontUrl, w, h) => `
@font-face { font-family: "Inter Display"; src: url("${fontUrl}") format("woff2"); font-weight: 100 900; size-adjust: 98.12%; }
* { box-sizing: border-box; margin: 0; }
html, body { width: ${w}px; height: ${h}px; overflow: hidden; }
body { position: relative; font-family: "Inter Display", sans-serif; font-optical-sizing: auto; -webkit-font-smoothing: antialiased; }
h1 { font-weight: 750; line-height: 1; letter-spacing: -0.026em; text-wrap: balance; text-align: center; }
.phone { position: absolute; background: #101216; box-shadow: 0 0 0 2px rgba(255,255,255,.14) inset; }
.phone .screen { position: absolute; overflow: hidden; }
.phone img, .zoom img, .watch img { display: block; }
.zoom { position: absolute; overflow: hidden; }
`

const page = ({ width, height, fontUrl, body }) =>
  `<!doctype html><html lang="en"><head><meta charset="utf-8"><style>${base(fontUrl, width, height)}body{background:${look.ground}}</style></head><body>${body}</body></html>`

// The iPhone: its capture, a body as thin as the real one and the island, which a capture leaves out.
const phone = ({ x, y, w, capture }) => {
  const edge = w * 0.026
  const sw = w - 2 * edge
  const sh = sw * (2868 / 1320)
  return {
    html: `<div class="phone" data-device style="left:${x}px;top:${y}px;width:${w}px;height:${sh + 2 * edge}px;border-radius:${w * 0.165}px">
  <div class="screen" style="inset:${edge}px;border-radius:${w * 0.141}px"><img src="${escape(capture)}" alt="" style="width:${sw}px;height:${sh}px"></div>
  <i style="position:absolute;left:50%;top:${edge + sw * 0.032}px;width:${sw * 0.286}px;height:${sw * 0.084}px;margin-left:${-sw * 0.143}px;border-radius:99px;background:#000"></i>
</div>`,
    screen: { x: x + edge, y: y + edge, w: sw, h: sh },
    height: sh + 2 * edge,
  }
}

const zoomed = ({ screen, zoom, capture }) => {
  const w = screen.w * zoom.w * zoom.scale
  const h = screen.h * zoom.h * zoom.scale
  const cx = screen.x + screen.w * (zoom.x + zoom.w / 2)
  const cy = screen.y + screen.h * (zoom.y + zoom.h / 2)
  const s = zoom.scale
  return `<div class="zoom" data-device style="left:${cx - w / 2}px;top:${cy - h / 2}px;width:${w}px;height:${h}px;border-radius:${screen.w * s * zoom.radius}px;box-shadow:0 ${w * 0.03}px ${w * 0.07}px rgba(10,20,40,.28)">
  <img src="${escape(capture)}" alt="" style="position:absolute;width:${screen.w * s}px;height:${screen.h * s}px;left:${-screen.w * s * zoom.x}px;top:${-screen.h * s * zoom.y}px"></div>`
}

// The watch as the website draws it (services/marketing/src/components/Watch.astro): a plain case
// with its crown, on a short band.
const watch = ({ cx, cy, w, capture }) => {
  const h = w * (514 / 422)
  const rim = w * 0.07
  const [W, H] = [w + 2 * rim, h + 2 * rim]
  const box = (x, y, bw, bh, radius, colour) =>
    `<div data-device style="position:absolute;left:${x}px;top:${y}px;width:${bw}px;height:${bh}px;border-radius:${radius}px;background:${colour}"></div>`
  const reach = W * 0.34
  return [
    box(cx - W * 0.38, cy - H / 2 - reach, W * 0.76, H + 2 * reach, `${W * 0.16}px / ${W * 0.09}`, look.text),
    box(cx + W / 2 - w * 0.02, cy - H * 0.25, w * 0.06, H * 0.24, w * 0.025, '#8b8f99'),
    box(cx - W / 2, cy - H / 2, W, H, W * 0.25, '#c3c6cd'),
    box(cx - W / 2 + rim * 0.3, cy - H / 2 + rim * 0.3, W - rim * 0.6, H - rim * 0.6, W * 0.235, '#000'),
    `<img src="${escape(capture)}" alt="" style="position:absolute;left:${cx - w / 2}px;top:${cy - h / 2}px;width:${w}px;height:${h}px;border-radius:${w * 0.2}px">`,
  ].join('')
}

// Two long, low waves. They are one curve across the whole set, so each picture carries on where the
// last one stopped: `from` is how many widths into the set this one starts.
const wavesHtml = ({ width: w, height: h, unit, from }) => {
  const bands = [
    { base: 0.4, amp: 0.075, length: 1.9, phase: 0.4 },
    { base: 0.63, amp: 0.06, length: 1.5, phase: 2.2 },
  ]
  const paths = bands.map(({ base, amp, length, phase }, i) => {
    const y = (x) => (base + amp * Math.sin(((from + x / unit) / length) * 2 * Math.PI + phase)) * h
    let d = `M 0 ${y(0)}`
    for (let x = 0; x <= w + 12; x += 12) d += ` L ${x} ${y(x)}`
    return `<path d="${d} L ${w + 12} ${h} L 0 ${h} Z" fill="${look.waves[i]}"/>`
  })
  return `<svg width="${w}" height="${h}" viewBox="0 0 ${w} ${h}" style="position:absolute;left:0;top:0">${paths.join('')}</svg>`
}

// The dotted line through the set, with this picture's stop on it. Its dots keep their places
// across the seam.
const lineHtml = ({ width: w, y, from, count, step }) => {
  const gap = w / 44
  const first = from === 0 ? w / 2 : 0
  const last = from === count - 1 ? w / 2 : w
  return `<svg width="${w}" height="${w * 0.1}" viewBox="0 0 ${w} ${w * 0.1}" style="position:absolute;left:0;top:${y - w * 0.05}px">
  <path d="M ${first + gap / 2} ${w * 0.05} H ${last}" stroke="${look.line}" stroke-opacity=".7" stroke-width="${w * 0.0068}" stroke-linecap="round" stroke-dasharray="0.1 ${gap - 0.1}"/></svg>
<div style="position:absolute;left:0;right:0;top:${y}px;transform:translateY(-50%);display:flex;justify-content:center">
  <span style="padding:${w * 0.0125}px ${w * 0.034}px;border-radius:999px;background:${look.line};color:${look.stop};font-size:${w * 0.037}px;line-height:1.2;font-weight:680;letter-spacing:-.005em">${escape(step)}</span></div>`
}

export const shotHtml = ({ shot, index, count, capture, width: w, height: h, fontUrl }) => {
  let device
  if (shot.device === 'watch') {
    device = watch({ cx: w / 2, cy: h * 0.615, w: w * 0.72, capture })
  } else {
    const pw = w * 0.82
    const body = phone({ x: (w - pw) / 2, y: h * 0.238, w: pw, capture })
    device = body.html + (shot.zoom ? zoomed({ screen: body.screen, zoom: shot.zoom, capture }) : '')
  }
  const heading = `<h1 id="headline" style="position:absolute;z-index:3;left:${w * 0.045}px;right:${w * 0.045}px;top:${h * 0.088}px;font-size:${w * 0.114}px;color:${look.text}">${escape(shot.headline)}</h1>`
  const art = wavesHtml({ width: w, height: h, unit: w, from: index })
  const line = lineHtml({ width: w, y: h * 0.049, from: index, count, step: shot.step })
  return page({ width: w, height: h, fontUrl, body: art + line + device + heading })
}

// The header: the headline alone in the safe area, between two phones that may be cut off.
const headerBody = ({ creative: { width, height, safe, headline }, captures }) => {
  const w = safe.x * 0.74
  const y = height * 0.2
  const left = phone({ x: safe.x * 0.1, y, w, capture: captures.question })
  const right = phone({ x: width - safe.x * 0.1 - w, y, w, capture: captures.list })
  return `${left.html}${right.html}
<h1 id="headline" style="position:absolute;left:${safe.x}px;width:${safe.w}px;top:${safe.y + safe.h / 2}px;transform:translateY(-50%);font-size:${safe.w * 0.13}px;color:${look.text}">${escape(headline)}</h1>`
}

// The search picture: the headline beside the agent's question, both in the safe area.
const searchBody = ({ creative: { safe, zoom, headline }, captures }) => {
  const card = safe.w * 0.45
  const w = card / (zoom.w * zoom.scale * 0.948)
  const centre = safe.x + safe.w - card / 2
  const probe = phone({ x: centre - w / 2, y: 0, w, capture: captures.question })
  const y = safe.y + safe.h / 2 - (probe.screen.y + probe.screen.h * (zoom.y + zoom.h / 2))
  const asking = phone({ x: centre - w / 2, y, w, capture: captures.question })
  return `${asking.html}${zoomed({ screen: asking.screen, zoom, capture: captures.question })}
<h1 id="headline" style="position:absolute;left:${safe.x}px;width:${safe.w - card}px;top:${safe.y + safe.h / 2}px;transform:translateY(-50%);text-align:left;font-size:${safe.w * 0.098}px;color:${look.text}">${escape(headline)}</h1>`
}

export const creativeHtml = ({ creative, captures, fontUrl }) =>
  page({ ...creative, fontUrl, body: wavesHtml({ ...creative, unit: creative.height * 0.6, from: 0 }) + (creative.zoom ? searchBody({ creative, captures }) : headerBody({ creative, captures })) })

export const watchHtml = (capture) =>
  `<!doctype html><html lang="en"><head><meta charset="utf-8"><style>*{margin:0}body{background:#000}img{display:block;width:100vw}</style></head><body><img src="${escape(capture)}" alt=""></body></html>`
