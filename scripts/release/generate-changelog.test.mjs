import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import {
  chmodSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import { tempDir } from '../test-infra/test-tmpdir.mjs'

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '../..')

test('generate-changelog skips cleanly when ANTHROPIC_API_KEY is missing', () => {
  const version = '999.999.999'
  const outPath = resolve(ROOT, 'services/marketing/src/content/changelog', `${version}.md`)
  const tmp = mkdtempSync(join(tmpdir(), 'boss-changelog-test-'))
  const binDir = join(tmp, 'bin')
  const ghPath = join(binDir, 'gh')

  rmSync(outPath, { force: true })
  rmSync(binDir, { recursive: true, force: true })
  mkdirSync(binDir, { recursive: true })
  writeFileSync(
    ghPath,
    `#!/usr/bin/env node
const endpoint = process.argv[3] || ''
if (endpoint.includes('/releases/tags/')) {
  console.log(JSON.stringify({ published_at: '2026-01-01T00:00:00Z' }))
} else if (endpoint.includes('/tags?')) {
  console.log(JSON.stringify([{ name: 'v${version}' }]))
} else if (endpoint.includes('/compare/')) {
  console.log(JSON.stringify({ commits: [] }))
} else {
  console.error('unexpected gh endpoint: ' + endpoint)
  process.exit(1)
}
`,
    { mode: 0o755 },
  )
  chmodSync(ghPath, 0o755)

  try {
    const result = spawnSync(
      process.execPath,
      ['scripts/release/generate-changelog.mjs', '--version', version],
      {
        cwd: ROOT,
        encoding: 'utf8',
        env: {
          ...process.env,
          ANTHROPIC_API_KEY: '',
          GITHUB_REPOSITORY: 'recurser/bossanova',
          GH_TOKEN: 'fake-token',
          LINEAR_API_KEY: '',
          PATH: `${binDir}:${process.env.PATH || ''}`,
        },
      },
    )
    const output = `${result.stdout}\n${result.stderr}`
    assert.equal(result.status, 0)
    assert.match(output, /skipped: no ANTHROPIC_API_KEY/)
    assert.doesNotMatch(output, /generation failed/)
    assert.equal(existsSync(outPath), false)
  } finally {
    rmSync(outPath, { force: true })
    rmSync(tmp, { recursive: true, force: true })
  }
})

test('generate-changelog skips prerelease versions before any GitHub or model lookup', () => {
  for (const version of ['999.999.999-staging.1', '999.999.999-beta.1']) {
    testPrereleaseSkip(version)
  }
})

function testPrereleaseSkip(version) {
  const outPath = resolve(ROOT, 'services/marketing/src/content/changelog', `${version}.md`)
  const tmp = mkdtempSync(join(tmpdir(), 'boss-changelog-prerelease-test-'))
  const binDir = join(tmp, 'bin')
  const ghPath = join(binDir, 'gh')

  rmSync(outPath, { force: true })
  mkdirSync(binDir, { recursive: true })
  writeFileSync(
    ghPath,
    `#!/usr/bin/env node
console.error('gh must not be called for prerelease changelog versions')
process.exit(1)
`,
    { mode: 0o755 },
  )
  chmodSync(ghPath, 0o755)

  try {
    const result = spawnSync(
      process.execPath,
      ['scripts/release/generate-changelog.mjs', '--version', version],
      {
        cwd: ROOT,
        encoding: 'utf8',
        env: {
          ...process.env,
          ANTHROPIC_API_KEY: 'sk-fake-key',
          GITHUB_REPOSITORY: 'recurser/bossanova',
          GH_TOKEN: 'fake-token',
          LINEAR_API_KEY: '',
          PATH: `${binDir}:${process.env.PATH || ''}`,
        },
      },
    )
    const output = `${result.stdout}\n${result.stderr}`
    assert.equal(result.status, 0)
    assert.match(output, new RegExp(`skipped: prerelease ${version.replaceAll('.', '\\.')}`))
    assert.doesNotMatch(output, /gh must not be called/)
    assert.doesNotMatch(output, /generation failed/)
    assert.equal(existsSync(outPath), false)
  } finally {
    rmSync(outPath, { force: true })
    rmSync(tmp, { recursive: true, force: true })
  }
}

// One release holding one pull request for BOS-12. Every fetch is recorded and none leaves the
// machine; the model call is refused, so no entry is written.
function changelogFetches(t, { config, endpoint }) {
  const version = '999.999.998'
  const cwd = tempDir('boss-changelog-endpoint-', t)
  const log = join(cwd, 'fetches.log')
  writeFileSync(log, '')
  writeFileSync(join(cwd, '.boss-skills.json'), JSON.stringify(config))
  writeFileSync(
    join(cwd, 'gh'),
    `#!/usr/bin/env node
const endpoint = process.argv[3] || ''
const replies = [
  ['/releases/tags/', { published_at: '2026-01-01T00:00:00Z' }],
  ['/tags?', [{ name: 'v${version}' }, { name: 'v999.999.997' }]],
  ['/compare/', { commits: [{ commit: { message: 'fix(boss): [#7] mend it' } }] }],
  ['/pulls/7', { title: 'mend it', head: { ref: 'bos-12-mend-it' }, body: '' }],
]
console.log(JSON.stringify(replies.find(([part]) => endpoint.includes(part))[1]))
`,
  )
  chmodSync(join(cwd, 'gh'), 0o755)
  const preload = join(cwd, 'fetch.mjs')
  writeFileSync(
    preload,
    `import { appendFileSync } from 'node:fs'
globalThis.fetch = async (input) => {
  appendFileSync(${JSON.stringify(log)}, String(input?.url ?? input) + '\\n')
  return new Response('{}', { status: 400, headers: { 'content-type': 'application/json' } })
}
`,
  )
  const result = spawnSync(
    process.execPath,
    [
      '--import',
      preload,
      resolve(ROOT, 'scripts/release/generate-changelog.mjs'),
      '--version',
      version,
    ],
    {
      cwd,
      encoding: 'utf8',
      env: {
        ...process.env,
        ANTHROPIC_API_KEY: 'sk-fake-key',
        ANTHROPIC_BASE_URL: 'https://model.example.invalid',
        GITHUB_REPOSITORY: 'recurser/bossanova',
        GH_TOKEN: 'fake-token',
        LINEAR_API_KEY: 'k',
        LINEAR_API_ENDPOINT: endpoint,
        PATH: `${cwd}:${process.env.PATH || ''}`,
      },
    },
  )
  const urls = readFileSync(log, 'utf8').split('\n').filter(Boolean)
  return {
    status: result.status,
    stderr: result.stderr,
    tracker: urls.filter((url) => !url.startsWith('https://model.example.invalid')),
    reachedModel: urls.some((url) => url.startsWith('https://model.example.invalid')),
  }
}

test('ticket lookups follow LINEAR_API_ENDPOINT and a declared apiUrl never fails the release', (t) => {
  const undeclared = { trackerConfig: { linear: { team: 'Team' } } }
  const declared = { trackerConfig: { linear: { apiUrl: 'https://declared.example.invalid/' } } }
  const endpoint = 'https://tracker.example.invalid/graphql'
  const expected = [
    [undeclared, '', ['https://api.linear.app/graphql']],
    [undeclared, endpoint, [endpoint]],
    [declared, endpoint, [endpoint]],
    [declared, '', []],
  ]
  for (const [config, value, tracker] of expected) {
    const run = changelogFetches(t, { config, endpoint: value })
    assert.deepEqual(run.tracker, tracker, run.stderr)
    assert.equal(run.reachedModel, true, run.stderr)
    assert.equal(run.status, 0)
    if (tracker.length === 0) assert.match(run.stderr, /BOS-12.*apiUrl.*LINEAR_API_ENDPOINT/)
  }
})
