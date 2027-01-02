// Holds the listing and the drawn pictures to Apple's rules: node check.mjs [--out out]
import { existsSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'

import { listing } from './listing.mjs'
import { creatives, shots, targets, watchShots, watchTarget } from './shots.config.mjs'

const { values: args } = parseArgs({
  options: { out: { type: 'string', default: fileURLToPath(new URL('./out', import.meta.url)) } },
})
const problems = []

const limits = { name: 30, subtitle: 30, keywords: 100, promotionalText: 170, description: 4000, whatsNew: 4000 }
for (const [field, most] of Object.entries(limits)) {
  const length = listing[field].length
  console.log(`${field}: ${length} of ${most}`)
  if (!length || length > most) problems.push(`${field} has ${length} characters, and Apple takes 1 to ${most}`)
}
const words = (text) => text.toLowerCase().match(/[a-z0-9]+/g) ?? []
const searched = [listing.name, listing.subtitle, listing.keywords].flatMap(words)
for (const word of new Set(searched.filter((w, i) => searched.indexOf(w) !== i))) problems.push(`"${word}" is in the name, subtitle or keywords twice`)
if (/,\s|\s,/.test(listing.keywords)) problems.push('keywords have a space beside a comma, which counts')
for (const { headline } of [...shots, ...creatives])
  if (/#1|\bbest\b|\bfree\b|[$€£]|—/i.test(headline)) problems.push(`headline "${headline}" makes a claim Apple refuses`)

const expected = [
  ...targets.flatMap((t) => shots.map((s, i) => [`${t.id}/${i + 1}-${s.id}.png`, t])),
  ...creatives.map((c) => [`creative/${c.id}.png`, c]),
  ...watchShots.map((name, i) => [`watch/${i + 1}-${name}.png`, watchTarget]),
]
if (shots.length > 10 || watchShots.length > 10) problems.push('Apple takes ten pictures for each device')
for (const [name, { width, height }] of expected) {
  const file = join(args.out, name)
  if (!existsSync(file)) {
    problems.push(`${name} is missing`)
    continue
  }
  const head = readFileSync(file).subarray(0, 26)
  const size = [head.readUInt32BE(16), head.readUInt32BE(20)]
  if (size[0] !== width || size[1] !== height) problems.push(`${name} is ${size.join('×')}, not ${width}×${height}`)
  if (head[25] !== 2) problems.push(`${name} has transparency or a palette; Apple takes plain RGB`)
  if (statSync(file).size > 10_000_000) problems.push(`${name} is larger than 10 MB`)
}
if (problems.length) {
  console.error(problems.join('\n'))
  process.exit(1)
}
console.log(`${expected.length} pictures are right`)
