import { execFileSync } from 'node:child_process'
import { mkdtempSync, writeFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import assert from 'node:assert/strict'
import '../../scripts/test-infra/undeclared-api-url.mjs'
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'

import * as core from './adapter-core.mjs'
import {
  TRACKER_CAPABILITIES,
  OPTIONAL_TRACKER_CAPABILITIES,
  OPTIONAL_TRACKER_OPERATIONS,
  TRACKER_STATE_ROLES,
  REQUIRED_TRACKER_OPERATIONS,
  resolveTrackerAdapter,
  configuredTrackerName,
  trackerCredentialGap,
  assertConforms,
  declaredOperationArgKeys,
  assertWritePlanEntryExecutable,
} from './adapter.mjs'

// The contract itself is tested in adapter-core.test.mjs. This suite covers what
// adapter.mjs adds: the re-export surface every existing consumer imports from, and
// the Linear-bound BUILDERS registry.

test('every contract symbol is still importable from adapter.mjs (re-export surface)', () => {
  // 14 call sites import these from HERE. The split must not have moved any of them,
  // and identity — not just presence — is what proves there is no second copy.
  assert.equal(TRACKER_CAPABILITIES, core.TRACKER_CAPABILITIES)
  assert.equal(OPTIONAL_TRACKER_CAPABILITIES, core.OPTIONAL_TRACKER_CAPABILITIES)
  assert.equal(OPTIONAL_TRACKER_OPERATIONS, core.OPTIONAL_TRACKER_OPERATIONS)
  assert.equal(TRACKER_STATE_ROLES, core.TRACKER_STATE_ROLES)
  assert.equal(REQUIRED_TRACKER_OPERATIONS, core.REQUIRED_TRACKER_OPERATIONS)
  assert.equal(assertConforms, core.assertConforms)
})

test('resolveTrackerAdapter is adapter.mjs’s OWN registry-bound resolver', () => {
  // Not the core's — the core's requires a `builders` argument. Re-exporting that one
  // would break every call site, all of which call it with at most {env, fetchImpl}.
  assert.notEqual(resolveTrackerAdapter, core.resolveTrackerAdapter)
})

test('resolveTrackerAdapter defaults to the Linear adapter', () => {
  const adapter = resolveTrackerAdapter({ env: { LINEAR_API_KEY: 'k' } })
  assert.equal(adapter.tracker, 'linear')
})

test('resolveTrackerAdapter honours an explicit TRACKER=linear', () => {
  const adapter = resolveTrackerAdapter({ env: { TRACKER: 'linear', LINEAR_API_KEY: 'k' } })
  assert.equal(adapter.tracker, 'linear')
})

test('resolveTrackerAdapter takes no arguments at all', () => {
  // cron-gates/boss-build.mjs:34 calls `resolveTrackerAdapter()` bare, so the whole
  // options object must stay optional and default env to process.env.
  const prev = process.env.LINEAR_API_KEY
  process.env.LINEAR_API_KEY = 'k'
  try {
    assert.equal(resolveTrackerAdapter().tracker, 'linear')
  } finally {
    if (prev === undefined) delete process.env.LINEAR_API_KEY
    else process.env.LINEAR_API_KEY = prev
  }
})

test('resolveTrackerAdapter is SYNCHRONOUS — no call site awaits it', () => {
  // The alternative fix for the coupling (`await import('./linear.mjs')` inside the
  // builder) would return a Promise here and silently break all 14 call sites.
  const adapter = resolveTrackerAdapter({ env: { LINEAR_API_KEY: 'k' } })
  assert.ok(!(adapter instanceof Promise), 'resolveTrackerAdapter must not return a Promise')
})

test('resolveTrackerAdapter throws on an unknown tracker', () => {
  assert.throws(() => resolveTrackerAdapter({ env: { TRACKER: 'jira' } }), /unknown tracker: jira/)
})

test('an explicitly EMPTY TRACKER fails fast instead of resolving to linear', () => {
  assert.throws(() => resolveTrackerAdapter({ env: { TRACKER: '' } }), /unknown tracker: $/)
})

test('an inherited Object.prototype member is NOT a tracker', () => {
  // BUILDERS is a plain object literal, so `TRACKER=constructor` would resolve to
  // `Object` under a truthiness check and hand back a plain object.
  for (const inherited of ['constructor', 'toString', 'valueOf']) {
    assert.throws(
      () => resolveTrackerAdapter({ env: { TRACKER: inherited } }),
      new RegExp(`unknown tracker: ${inherited}`),
      `expected a throw for TRACKER=${inherited}`,
    )
  }
})

test('resolveTrackerAdapter treats a blank LINEAR_API_ENDPOINT as unset', async () => {
  const calls = []
  const fetchImpl = async (url) => {
    calls.push(url)
    return {
      ok: true,
      json: async () => ({ data: { issues: { nodes: [], pageInfo: { hasNextPage: false } } } }),
    }
  }
  const adapter = resolveTrackerAdapter({
    env: { LINEAR_API_KEY: 'k', LINEAR_API_ENDPOINT: '' },
    fetchImpl,
  })
  await adapter.hasWork({ state: 'Unplanned' })
  // Blank endpoint must fall through to Linear's default, never POST to ''.
  assert.equal(calls[0], 'https://api.linear.app/graphql')
})

function readFromRepoDeclaringApiUrl(t, endpoint) {
  const cwd = tempDir('adapter-api-url-', t)
  const config = {
    trackerConfig: { linear: { apiUrl: 'https://declared.example.invalid/graphql' } },
  }
  writeFileSync(join(cwd, '.boss-skills.json'), JSON.stringify(config))
  const adapterUrl = JSON.stringify(new URL('./adapter.mjs', import.meta.url).href)
  const script = `
    import { resolveTrackerAdapter } from ${adapterUrl}
    const urls = []
    const fetchImpl = async (url) => {
      urls.push(url)
      const data = { issues: { nodes: [], pageInfo: { hasNextPage: false } } }
      return { ok: true, json: async () => ({ data }) }
    }
    let error = null
    try {
      await resolveTrackerAdapter({ fetchImpl }).hasWork({ state: 'Unplanned' })
    } catch (caught) {
      error = caught.message
    }
    process.stdout.write(JSON.stringify({ urls, error }))
  `
  const { TRACKER: _ambient, ...env } = process.env
  return JSON.parse(
    execFileSync(process.execPath, ['--input-type=module', '-e', script], {
      cwd,
      encoding: 'utf8',
      env: { ...env, LINEAR_API_KEY: 'k', LINEAR_API_ENDPOINT: endpoint },
    }),
  )
}

test('a declared apiUrl with an empty LINEAR_API_ENDPOINT sends no request', (t) => {
  const { urls, error } = readFromRepoDeclaringApiUrl(t, '')
  assert.deepEqual(urls, [])
  assert.match(error, /trackerConfig\.linear\.apiUrl.*LINEAR_API_ENDPOINT/)
})

test('a declared apiUrl is not the endpoint: LINEAR_API_ENDPOINT is', (t) => {
  const endpoint = 'https://exported.example.invalid/graphql'
  assert.deepEqual(readFromRepoDeclaringApiUrl(t, endpoint), { urls: [endpoint], error: null })
})

test('assertConforms passes for the Linear adapter, with every operation declared', () => {
  const adapter = resolveTrackerAdapter({ env: { LINEAR_API_KEY: 'k' } })
  assert.doesNotThrow(() => assertConforms(adapter))
  // Pinning the count proves the reference impl is still validated over its whole surface
  // rather than quietly dropping an op whose omission would still conform.
  // Linear uses the attachment operations; single-record writePlan is an alternative
  // storage capability and must not be inferred from the shared optional manifest.
  // BOS-1198 raised the optional half to 8 with writeDescription, the file-based
  // description write the planning flow saves through.
  // Linear's preflight returns the team listing, and its descriptions are replaced whole.
  // BOS-1394 adds createIssue, the notes consumer’s issue creation descriptor.
  assert.equal(Object.keys(adapter.operationMap).length, 20)
  // BOS-1282 added the `classify-outcome` CLI capability and deliberately did NOT move this
  // number: classification is not something a tracker PERFORMS, so an operationMap entry for it
  // would make every already-vendored adapter non-conforming. The count not moving for it is how
  // that boundary is enforced rather than merely intended.
  for (const key of [
    ...REQUIRED_TRACKER_OPERATIONS,
    ...OPTIONAL_TRACKER_OPERATIONS.filter(
      (key) =>
        ![
          'listTeams',
          'createLabel',
          'patchDescription',
          'writePlan',
          'writeEpicSpec',
          'writeSourceNotes',
        ].includes(key),
    ),
  ]) {
    assert.ok(key in adapter.operationMap, `the reference adapter must still declare ${key}`)
  }
  assert.deepEqual(adapter.operationMap.listChildren.command, {
    helper: 'tracker/linear-children.mjs',
    verb: 'list-children',
  })
  assert.equal('writePlan' in adapter.operationMap, false)
  assert.equal('writeEpicSpec' in adapter.operationMap, false)
})

test('declaredOperationArgKeys reads the leading summary arg block', () => {
  assert.deepEqual(
    [
      ...declaredOperationArgKeys({
        tool: 't',
        summary: '{issue, contentType="text/markdown", size} -> upload',
      }),
    ],
    ['issue', 'contentType', 'size'],
  )
})

const executableAdapter = {
  operationMap: {
    preparePlanAttachment: {
      tool: 't',
      summary: '{issue, filename, contentType="text/markdown", size} -> signed upload',
    },
    moveState: {
      tool: 't',
      summary: '{id, state} -> transition',
    },
    noArgs: {
      tool: 't',
      summary: 'id -> summary without a leading block',
    },
    getIssue: {
      tool: 't',
      summary: '{id} -> issue',
    },
  },
}

test('assertWritePlanEntryExecutable accepts declared args plus runtime coverage', () => {
  assert.doesNotThrow(() =>
    assertWritePlanEntryExecutable(
      {
        op: 'preparePlanAttachment',
        args: { issue: 'BOS-1', filename: 'plan.md', contentType: 'text/markdown' },
        runtimeArgs: ['size'],
      },
      executableAdapter,
    ),
  )
})

test('assertWritePlanEntryExecutable rejects an undeclared args key with the specific message', () => {
  assert.throws(
    () =>
      assertWritePlanEntryExecutable(
        {
          op: 'preparePlanAttachment',
          args: { issueId: 'BOS-1', filename: 'plan.md', contentType: 'text/markdown' },
          runtimeArgs: ['size'],
        },
        executableAdapter,
      ),
    /preparePlanAttachment: emits "issueId", which its adapter summary does not declare \(issue, filename, contentType, size\)/,
  )
})

test('assertWritePlanEntryExecutable rejects an undeclared runtimeArgs name', () => {
  assert.throws(
    () =>
      assertWritePlanEntryExecutable(
        {
          op: 'preparePlanAttachment',
          args: { issue: 'BOS-1', filename: 'plan.md', contentType: 'text/markdown' },
          runtimeArgs: ['assetUrl'],
        },
        executableAdapter,
      ),
    /preparePlanAttachment: runtimeArg "assetUrl" is not a declared argument/,
  )
})

test('assertWritePlanEntryExecutable rejects a declared key covered by neither args nor runtimeArgs', () => {
  assert.throws(
    () =>
      assertWritePlanEntryExecutable(
        {
          op: 'preparePlanAttachment',
          args: { issue: 'BOS-1', filename: 'plan.md' },
          runtimeArgs: ['size'],
        },
        executableAdapter,
      ),
    /preparePlanAttachment: declared argument "contentType" is neither emitted nor listed in runtimeArgs/,
  )
})

test('assertWritePlanEntryExecutable rejects non-array runtimeArgs', () => {
  assert.throws(
    () =>
      assertWritePlanEntryExecutable(
        {
          op: 'preparePlanAttachment',
          args: { issue: 'BOS-1', filename: 'plan.md', contentType: 'text/markdown' },
          runtimeArgs: 'size',
        },
        executableAdapter,
      ),
    /preparePlanAttachment: runtimeArgs must always be present/,
  )
})

test('assertWritePlanEntryExecutable rejects an adapter op whose summary declares zero args', () => {
  assert.throws(
    () =>
      assertWritePlanEntryExecutable(
        {
          op: 'noArgs',
          args: {},
          runtimeArgs: [],
        },
        executableAdapter,
      ),
    /noArgs: could not read declared args from its summary/,
  )
})

test('assertWritePlanEntryExecutable rejects nonAdapterOps that are adapter operations', () => {
  assert.throws(
    () =>
      assertWritePlanEntryExecutable(
        {
          op: 'preparePlanAttachment',
          args: { issue: 'BOS-1', filename: 'plan.md', contentType: 'text/markdown' },
          runtimeArgs: ['size'],
        },
        executableAdapter,
        { nonAdapterOps: ['getIssue'] },
      ),
    /getIssue is now an adapter operation — re-partition/,
  )
})

test('assertWritePlanEntryExecutable lets deliberatelyOmitted cover only missing declared keys', () => {
  assert.doesNotThrow(() =>
    assertWritePlanEntryExecutable(
      {
        op: 'moveState',
        args: { id: 'BOS-1' },
        runtimeArgs: [],
      },
      executableAdapter,
      { deliberatelyOmitted: { moveState: ['state'] } },
    ),
  )
  assert.throws(
    () =>
      assertWritePlanEntryExecutable(
        {
          op: 'moveState',
          args: { id: 'BOS-1', state: 'Todo' },
          runtimeArgs: [],
        },
        executableAdapter,
        { deliberatelyOmitted: { moveState: ['state'] } },
      ),
    /moveState: "state" is pinned as deliberately omitted but is emitted/,
  )
})

test('config selects github and explicit environment overrides it; broken config fails closed', () => {
  const temp = mkdtempSync(join(tmpdir(), 'github-adapter-test-'))
  const cwd = process.cwd()
  try {
    process.chdir(temp)
    writeFileSync(
      '.boss-skills.json',
      JSON.stringify({
        adapters: { tracker: 'github' },
        trackerConfig: { github: { repository: 'acme/tasks' }, linear: { mcpServer: 'linear' } },
      }),
    )
    const adapter = resolveTrackerAdapter({ env: {} })
    assert.equal(adapter.tracker, 'github')
    assertConforms(adapter)
    assert.equal(resolveTrackerAdapter({ env: { TRACKER: 'linear' } }).tracker, 'linear')
    writeFileSync('.boss-skills.json', '{broken')
    assert.throws(() => resolveTrackerAdapter({ env: {} }))
  } finally {
    process.chdir(cwd)
    rmSync(temp, { recursive: true, force: true, maxRetries: 3 })
  }
})

test('configured tracker precedence preserves empty overrides', () => {
  const config = { adapters: { tracker: 'github' } }
  assert.equal(configuredTrackerName({ env: { TRACKER: 'linear' }, config }), 'linear')
  assert.equal(configuredTrackerName({ env: {}, config }), 'github')
  assert.equal(configuredTrackerName({ env: {}, config: { adapters: {} } }), 'linear')
  assert.equal(configuredTrackerName({ env: { TRACKER: '' }, config }), '')
})

test('credential requirements match the registered credential paths', () => {
  assert.equal(trackerCredentialGap({ tracker: 'linear', env: { LINEAR_API_KEY: 'k' } }), null)
  for (const env of [{}, { LINEAR_API_KEY: '' }, { LINEAR_API_KEY: '  ' }]) {
    assert.equal(trackerCredentialGap({ tracker: 'linear', env }), 'LINEAR_API_KEY is not set')
  }
  assert.equal(trackerCredentialGap({ tracker: 'github', env: {} }), null)
  for (const tracker of ['jira', '', 'constructor']) {
    assert.equal(trackerCredentialGap({ tracker, env: {} }), `unknown tracker: ${tracker}`)
  }
})

test('configuredTrackerName detects github for an unconfigured GitHub checkout and honours overrides', () => {
  const repo = mkdtempSync(join(tmpdir(), 'adapter-detect-repo-'))
  const home = mkdtempSync(join(tmpdir(), 'adapter-detect-home-'))
  try {
    execFileSync('git', ['init', '-q'], { cwd: repo })
    execFileSync('git', ['remote', 'add', 'origin', 'git@github.com:acme/tasks.git'], {
      cwd: repo,
    })
    assert.equal(configuredTrackerName({ env: {}, cwd: repo, home }), 'github')
    assert.equal(configuredTrackerName({ env: { TRACKER: 'linear' }, cwd: repo, home }), 'linear')
    assert.equal(
      configuredTrackerName({ env: { LINEAR_API_KEY: 'key' }, cwd: repo, home }),
      'linear',
    )
  } finally {
    rmSync(repo, { recursive: true, force: true, maxRetries: 5 })
    rmSync(home, { recursive: true, force: true, maxRetries: 5 })
  }
})

test('resolveTrackerAdapter honours injected env over process.env and TRACKER=linear in detected GitHub repo', () => {
  const repo = mkdtempSync(join(tmpdir(), 'adapter-resolve-env-repo-'))
  const home = mkdtempSync(join(tmpdir(), 'adapter-resolve-env-home-'))
  const prevCwd = process.cwd()
  const prevKey = process.env.LINEAR_API_KEY
  const prevHome = process.env.HOME
  const prevTracker = process.env.TRACKER
  try {
    execFileSync('git', ['init', '-q'], { cwd: repo })
    execFileSync('git', ['remote', 'add', 'origin', 'git@github.com:acme/tasks.git'], {
      cwd: repo,
    })
    process.chdir(repo)
    process.env.HOME = home
    delete process.env.TRACKER

    // Injected env without LINEAR_API_KEY still constructs github even when process.env.LINEAR_API_KEY is set.
    process.env.LINEAR_API_KEY = 'ambient-process-key'
    const gh = resolveTrackerAdapter({ env: {} })
    assert.equal(gh.tracker, 'github')
    assertConforms(gh)

    // TRACKER=linear override in an unconfigured GitHub checkout synthesizes trackerConfig.linear and Linear states.
    delete process.env.LINEAR_API_KEY
    const lin = resolveTrackerAdapter({ env: { TRACKER: 'linear' } })
    assert.equal(lin.tracker, 'linear')
    assert.equal(lin.states().planned, 'Todo')
  } finally {
    process.chdir(prevCwd)
    if (prevKey === undefined) delete process.env.LINEAR_API_KEY
    else process.env.LINEAR_API_KEY = prevKey
    if (prevHome === undefined) delete process.env.HOME
    else process.env.HOME = prevHome
    if (prevTracker === undefined) delete process.env.TRACKER
    else process.env.TRACKER = prevTracker
    rmSync(repo, { recursive: true, force: true, maxRetries: 5 })
    rmSync(home, { recursive: true, force: true, maxRetries: 5 })
  }
})
