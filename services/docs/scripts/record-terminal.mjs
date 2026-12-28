// Records the terminal demos of the docs (static/img/terminal/*.cast) against the
// isolated stack of the verify skill, with the sample projects in demo/acme.json.
//
//   make build plugins        once, from the repository root
//   node scripts/record-terminal.mjs [name…]
//
// It never touches the Bossanova on this computer.

import { execFileSync } from 'node:child_process'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { setTimeout as sleep } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'

const docs = join(dirname(fileURLToPath(import.meta.url)), '..')
const root = join(docs, '../..')
const out = join(docs, 'static/img/terminal')
const SIZE = { cols: 100, rows: 21 }

/** What is pressed, and how long a reader needs to take in the result. */
const DEMOS = {
  home: [
    ['wait', 'NEEDS YOU', 1800],
    ['key', 'down', 700],
    ['key', 'down', 700],
    ['key', 'up', 700],
    ['key', 'enter', 2600],
    ['key', 'esc', 1200],
    ['key', '/', 700],
    ['slow', 'gift', 1800],
    ['key', 'esc', 1500],
  ],
  'new-session': [
    ['wait', 'NEEDS YOU', 1200],
    ['key', 'n', 1300],
    ['key', 'down', 450],
    ['key', 'down', 700],
    ['key', 'enter', 1500],
    ['key', 'up', 450],
    ['key', 'up', 900],
    ['key', 'enter', 1200],
    ['slow', 'Save the delivery address', 1200],
  ],
  schedule: [
    ['wait', 'NEEDS YOU', 900],
    ['key', 's', 1100],
    ['key', 'c', 1200],
    ['key', 'n', 1200],
    ['slow', 'Update dependencies', 700],
    ['key', 'tab', 400],
    ['key', 'down', 300],
    ['key', 'down', 700],
    ['key', 'tab', 400],
    ['key', 'tab', 400],
    ['key', 'tab', 700],
    ['type', 'Update the dependencies, run the tests and open one pull request.', 1200],
    ['key', 'enter', 2500],
  ],
}

const boss = (...args) =>
  execFileSync('node', [join(root, '.claude/skills/verify/bin/control-boss'), ...args], {
    cwd: root,
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'inherit'],
  })

/** `--json` has to stand before a `--`, which starts the arguments of another program. */
const json = (verb, ...args) =>
  JSON.parse(verb === 'cli' ? boss(verb, '--json', ...args) : boss(verb, ...args, '--json')).result

/** Shows what a reader's own terminal would, at the same width: their folders, and an agent they know. */
function tidy(cast) {
  const fit = (text, width) =>
    text.length > width ? `${text.slice(0, width - 1)}…` : text.padEnd(width)
  const project = 'storefront|payments-api|mobile-app'
  return cast
    .replace(
      /\/tmp\/control-boss\/[\w-]+\/worktrees\/fixture-\d+(.{0,30})· Unmanaged/g,
      (whole, style) => {
        const path = '~/.bossanova/worktrees/coupon-total'
        const gap = whole.length - style.length - path.length
        return `${path}${style}${' '.repeat(gap)}`
      },
    )
    .replace(
      new RegExp(
        `(${project})((?:(?!${project}).)*?)(/tmp/control-boss/[\\w-]+/repo-\\d+/[^\\s\\\\]*)`,
        'g',
      ),
      (_, name, between, path) => `${name}${between}${fit(`~/code/${name}`, path.length)}`,
    )
    .replaceAll('stub', 'grok')
    .replaceAll('\\u001b[2mdev\\u001b', '\\u001b[2m   \\u001b')
}

const names = process.argv.slice(2).length ? process.argv.slice(2) : Object.keys(DEMOS)
mkdirSync(out, { recursive: true })
const run = json('stack', 'up', '--wait-timeout', '5m')
try {
  boss('scenario', 'apply', join(docs, 'demo/acme.json'))
  // Leave only the sample projects, without the hint about their setup.
  const ids = json('cli', '--', 'repo', 'ls').stdout.matchAll(/([0-9a-f]{16})\s+(\S+)/g)
  for (const [, id, name] of ids) {
    if (name === 'e2e-app') {
      boss('cli', '--', 'repo', 'remove', id)
      continue
    }
    const { stdout } = json('cli', '--', 'repo', 'show', id, '--json')
    const [, folder] = stdout.match(/"(\/tmp\/control-boss\/[^"]*\/checkout[^"]*)"/)
    boss('cli', '--', 'init', 'check', '--mark-reviewed', '--dir', folder)
  }
  for (const name of names) {
    const started = json('tui', 'start', '--cols', String(SIZE.cols), '--rows', String(SIZE.rows))
    for (const [action, value, pause] of DEMOS[name]) {
      if (action === 'wait') boss('tui', 'wait', value)
      if (action === 'key') boss('tui', 'key', value)
      if (action === 'type') boss('tui', 'type', value)
      if (action === 'slow') for (const word of value.match(/\S+\s*/g)) boss('tui', 'type', word)
      await sleep(pause)
    }
    boss('tui', 'stop')
    const file = join(root, '.verify-evidence', run.run ?? run.runId, started.cast)
    writeFileSync(join(out, `${name}.cast`), tidy(readFileSync(file, 'utf8')))
    console.log(`recorded ${name}`)
  }
} finally {
  boss('cleanup')
}
