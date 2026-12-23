import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import {
  AREAS,
  READS,
  narrowedAreas,
  needsPalette,
  observedReads,
  planAreas,
  underRecorded,
} from './scripts-job-scope.mjs'
import { tempDir } from './test-tmpdir.mjs'

const repoRoot = fileURLToPath(new URL('../..', import.meta.url))
const workflow = fs.readFileSync(path.join(repoRoot, '.github/workflows/test-scripts.yml'), 'utf8')
const scopeJob = workflow.match(/^ {2}scope:\n([\s\S]*?)^ {2}scripts:$/m)[1]

test('a change inside the areas narrows to every area it touches', () => {
  assert.deepEqual(narrowedAreas(['infra/main.tf']), ['infra'])
  assert.deepEqual(narrowedAreas(['services/web/src/a.ts', 'docs/features/a.md']), [
    'docs',
    'services/web',
  ])
})

test('an empty list, an unmapped path or a mixed change runs the whole suite', () => {
  assert.deepEqual(narrowedAreas([]), [])
  assert.deepEqual(narrowedAreas(['tools/sqlc/go.mod']), [])
  assert.deepEqual(narrowedAreas(['services/web-next/a.ts']), [])
  assert.deepEqual(narrowedAreas(['infra/main.tf', 'scripts/release/vultr/deploy-vultr.sh']), [])
})

// The public mirror ships this file without the private areas.
const skip =
  AREAS.some((area) => !fs.existsSync(path.join(repoRoot, area))) && 'this tree lacks some areas'

test('each narrowed plan carries the checks of its own area', { skip }, async () => {
  const expected = {
    infra: 'scripts/release/vultr/tf-guards.test.mjs',
    'services/macos': 'lint:scripts/guards/check-macos-colours.mjs',
    'services/web': 'lint:scripts/guards/check-web-css-colours.mjs',
    'services/bossd': 'lint:scripts/guards/store-imports.mjs',
  }
  for (const [area, key] of Object.entries(expected)) {
    const { tests, checks } = await planAreas([area])
    assert.ok([...tests, ...checks.map((check) => check.key)].includes(key), `${area}: ${key}`)
  }
  assert.ok(
    !(await planAreas(['infra'])).checks.some((check) => check.key === expected['services/web']),
  )
})

test('a test with no record runs in every narrowed plan', async () => {
  const { tests } = await planAreas(['infra'], { reads: {} })
  assert.ok(tests.includes('scripts/test-infra/scripts-job-scope.test.mjs'))
})

test('a guard runs for the files it declares, whatever its record says', { skip }, async () => {
  // It reads names only, so a recording cannot see what it looks at.
  const key = 'lint:scripts/guards/bossalib-contract-subgroups.mjs'
  const { checks } = await planAreas(['lib/bossalib'], { reads: { [key]: '' } })
  assert.ok(checks.some((check) => check.key === key))
})

test('the palette test follows boss and the modules it builds from', () => {
  assert.equal(needsPalette([]), true)
  assert.equal(needsPalette(['services/boss']), true)
  assert.equal(needsPalette(['lib/bossalib']), true)
  assert.equal(needsPalette(['services/web']), false)
})

test('the recorder follows fs reads, imports and child processes', (t) => {
  const root = fs.realpathSync(tempDir('scripts-reads-', t))
  const sink = fs.realpathSync(tempDir('scripts-reads-sink-', t))
  const write = (file, text) => {
    fs.mkdirSync(path.dirname(path.join(root, file)), { recursive: true })
    fs.writeFileSync(path.join(root, file), text)
  }
  write('services/web/a.txt', '')
  write('lib/bossalib/b.mjs', '')
  write('infra/c.txt', '')
  write(
    'scripts/child.mjs',
    "import fs from 'node:fs'\nfs.readFileSync(new URL('../infra/c.txt', import.meta.url))\n",
  )
  write(
    'scripts/x.test.mjs',
    `import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import '../lib/bossalib/b.mjs'
fs.readFileSync('services/web/a.txt')
execFileSync(process.execPath, ['scripts/child.mjs'], { env: {} })
execFileSync('true', ['./lib/...'])
`,
  )
  const { NODE_TEST_CONTEXT: _, ...env } = process.env
  const tracer = fileURLToPath(new URL('read-trace.cjs', import.meta.url))
  const result = spawnSync(
    process.execPath,
    ['--require', tracer, '--test', 'scripts/x.test.mjs'],
    {
      cwd: root,
      encoding: 'utf8',
      env: {
        ...env,
        SCRIPT_READS_DIR: sink,
        SCRIPT_READS_ROOT: root,
        SCRIPT_READS_AREAS: AREAS.join(' '),
        SCRIPT_READS_TAGS: '',
      },
    },
  )
  assert.equal(result.status, 0, result.stdout + result.stderr)
  const seen = observedReads(sink).get('scripts/x.test.mjs')
  assert.deepEqual([...seen].sort(), [
    'infra',
    'lib/bossalib',
    'lib/bossanova-kit',
    'lib/web-helpers',
    'services/web',
  ])
})

test('a run that reaches more than its record says is reported', () => {
  const observed = new Map([['a', new Set(['infra', 'services/web'])]])
  assert.deepEqual(underRecorded(observed, { a: 'infra' }, ['a']), ['"a": add services/web'])
  assert.deepEqual(underRecorded(observed, { a: 'infra services/web' }, ['a']), [])
})

function probe(t, response) {
  const dir = tempDir('scripts-scope-', t)
  const fixture = path.join(dir, 'compare.json')
  if (response) fs.writeFileSync(fixture, JSON.stringify(response))
  // Stands in for `gh api <url> --jq <expr>`, applying the workflow's own expression.
  fs.writeFileSync(path.join(dir, 'gh'), `#!/bin/sh\nexec jq -r "$4" '${fixture}'\n`, {
    mode: 0o755,
  })
  const script = scopeJob.match(/run: \|\n((?: {10}.*\n|\n)+)/)[1].replace(/^ {10}/gm, '')
  const output = path.join(dir, 'output')
  const result = spawnSync('bash', ['-e', '-c', script], {
    cwd: repoRoot,
    encoding: 'utf8',
    env: {
      ...process.env,
      PATH: `${dir}${path.delimiter}${process.env.PATH}`,
      GITHUB_OUTPUT: output,
      REPO: 'o/r',
      BASE_REF: 'main',
      HEAD_SHA: 'abc',
    },
  })
  assert.equal(result.status, 0, result.stderr)
  return fs.readFileSync(output, 'utf8').split('\n')[0]
}

test('the probe narrows only on a complete file list', (t) => {
  const infra = (count) => ({
    files: Array.from({ length: count }, (_, i) => ({ filename: `infra/${i}.tf` })),
  })
  assert.equal(probe(t, infra(2)), 'areas=infra')
  assert.equal(probe(t, infra(300)), 'areas=', 'a full page may be truncated')
  assert.equal(probe(t, undefined), 'areas=', 'a failed call runs the whole suite')
  assert.equal(
    probe(t, { files: [{ filename: 'infra/a.sh', previous_filename: 'scripts/a.sh' }] }),
    'areas=',
    'a file moved into an area still counts where it came from',
  )
})

test('release PRs, the nightly run and a dispatch never narrow', () => {
  const condition = scopeJob.match(/^ {4}if: \$\{\{ (.*) \}\}$/m)[1]
  const runs = (event, base) =>
    runInNewContext(condition, {
      github: { event_name: event, base_ref: base },
    })
  assert.equal(runs('pull_request', 'main'), true)
  assert.equal(runs('pull_request', 'staging'), false)
  assert.equal(runs('pull_request', 'production'), false)
  assert.equal(runs('schedule', ''), false)
  assert.equal(runs('workflow_dispatch', ''), false)
})

test('the palette step runs for the whole suite, and otherwise only when the plan asks', () => {
  const step = workflow.split(/^ {6}- /m).find((s) => s.includes('name: Verify terminal intent'))
  const condition = step.match(/^ {8}if: (.*)$/m)[1]
  const runs = (areas, palette) =>
    runInNewContext(condition, {
      needs: { dedup: { outputs: { skip: '' } }, scope: { outputs: { areas, palette } } },
    })
  assert.equal(runs('', 'false'), true)
  assert.equal(runs('infra', 'false'), false)
  assert.equal(runs('infra', 'true'), true)
})
