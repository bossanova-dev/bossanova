// Builds the made-up review page the pictures show, with the code that makes the real ones:
//   node review/build.mjs <out dir>   (index.html, player.js, before.png and after.png)
// Needs ffmpeg, for the page's short recording.
import { spawnSync } from 'node:child_process'
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

import { renderPr } from '../../../../../skills-toolbox/verify/verify-proof-render-pr.mjs'
import { chromium, fontUrl } from '../website.mjs'
import { shopHtml } from './shop.mjs'

const out = process.argv[2]
if (!out) throw new Error('Usage: node review/build.mjs <out dir>')
const page = JSON.parse(readFileSync(new URL('./page.json', import.meta.url), 'utf8'))
mkdirSync(out, { recursive: true })
const browser = await chromium.launch()
const shop = await browser.newPage({ viewport: { width: 390, height: 520 }, deviceScaleFactor: 3 })
// A page without an address may not open files, so the font goes along inside it.
const font = `data:font/woff2;base64,${readFileSync(fileURLToPath(fontUrl)).toString('base64')}`
for (const [name, isAfter] of [['before', false], ['after', true]]) {
  await shop.setContent(shopHtml(isAfter, font))
  await shop.evaluate(() => document.fonts.ready)
  await shop.screenshot({ path: join(out, `${name}.png`) })
}
await browser.close()

const work = mkdtempSync(join(tmpdir(), 'store-review-'))
const repo = join(work, 'repo')
mkdirSync(repo, { recursive: true })

const git = (...args) => {
  const env = {
    ...process.env,
    GIT_CONFIG_GLOBAL: '/dev/null',
    GIT_CONFIG_NOSYSTEM: '1',
    GIT_AUTHOR_NAME: 'Alex Kim',
    GIT_AUTHOR_EMAIL: 'alex@acme.example',
    GIT_COMMITTER_NAME: 'Alex Kim',
    GIT_COMMITTER_EMAIL: 'alex@acme.example',
    GIT_AUTHOR_DATE: '1797000000 +0000',
    GIT_COMMITTER_DATE: '1797000000 +0000',
  }
  const run = spawnSync('git', args, { cwd: repo, encoding: 'utf8', env })
  if (run.status !== 0) throw new Error(`git ${args[0]}: ${run.stderr}`)
  return run.stdout.trim()
}
const write = (name, value) => {
  const file = join(work, `${name}.json`)
  writeFileSync(file, JSON.stringify(value))
  return file
}

try {
  git('init', '--quiet', '--initial-branch=main')
  const shas = page.commits.map(({ message, files }) => {
    for (const [file, lines] of Object.entries(files)) {
      mkdirSync(dirname(join(repo, file)), { recursive: true })
      writeFileSync(join(repo, file), `${lines.join('\n')}\n`)
    }
    git('add', '--all')
    git('commit', '--quiet', '-m', message)
    return git('rev-parse', 'HEAD')
  })
  const head = shas.at(-1)
  const media = join(work, 'media')
  mkdirSync(media)
  for (const name of ['before', 'after']) copyFileSync(join(out, `${name}.png`), join(media, `${name}.png`))
  const film = spawnSync('ffmpeg', ['-v', 'error', '-loop', '1', '-t', '1', '-i', 'before.png', '-loop', '1', '-t', '1', '-i', 'after.png',
    '-filter_complex', '[0][1]concat=n=2:v=1,scale=780:-2,format=yuv420p', '-r', '10', 'checkout.mp4'], { cwd: media, encoding: 'utf8' })
  if (film.status !== 0) throw new Error(`ffmpeg: ${film.stderr || film.error}`)
  const clip = {
    id: 'checkout', side: 'head', title: 'The order summary', file: 'checkout.mp4', durationMs: 2000,
    chapters: [{ atMs: 0, caption: 'Before' }, { atMs: 1000, caption: 'With the delivery date' }],
    stills: [{ file: 'before.png', caption: 'Before', atMs: 0 }, { file: 'after.png', caption: 'With the delivery date', atMs: 1000 }],
  }
  writeFileSync(join(media, 'media.json'), JSON.stringify({ schema: 'proof-media/1', head, clips: [clip], transcripts: [] }))
  await renderPr({
    cwd: repo,
    base: shas[0],
    head,
    name: 'acme/storefront',
    pr: 1284,
    judge: write('judge', page.judge),
    intent: write('intent', page.intent),
    spec: write('spec', { ...page.spec, head }),
    media: join(media, 'media.json'),
    generatedAt: '2026-12-14T09:41:00.000Z',
    out,
  })
} finally {
  rmSync(work, { recursive: true, force: true })
}
