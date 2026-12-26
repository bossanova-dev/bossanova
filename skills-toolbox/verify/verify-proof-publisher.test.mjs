import { test } from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import { loadSkillConfig } from '../skill-config.mjs'
import { recordHeadProof, uploadProofPage } from './verify-proof-publish.mjs'
import {
  discoverProofPublisher,
  fallbackNotice,
  hostedPageLimits,
  publisherFailure,
} from './verify-proof-publisher.mjs'
import { parseProofLine } from './verify-proof.mjs'
import { PAGE_OBJECT, PUBLISH_HOOK_TIMEOUT_MS } from './verify-publish-hook.mjs'

const HEAD = 'a'.repeat(40)
const BASE = 'b'.repeat(40)
const HOSTED = 'EVIDENCE_DESTINATION_HOSTED'
const OWN_BUCKET = 'EVIDENCE_DESTINATION_LOCAL'
const REVIEW_URL = `https://review.example/review/acme/widgets/7?head=${HEAD}`
const TARGET = { repo: 'acme/widgets', pr: 7, headSha: HEAD }
const LOCAL = { keyPrefix: `acme/widgets/7/${HEAD}/`, publicBaseUrl: 'https://proof.example/' }
const HOSTED_PAGE = { pageUrl: REVIEW_URL, destination: HOSTED }

function hook(root, name) {
  const dir = path.join(root, '.claude', 'skills', name)
  fs.mkdirSync(dir, { recursive: true })
  fs.writeFileSync(
    path.join(dir, 'SKILL.md'),
    `---\nname: ${name}\nx-boss-extension:\n  extends: boss-verify\n  role: proof-publish\n  publish: publish.mjs\n---\n\n# ${name}\n`,
  )
  fs.writeFileSync(path.join(dir, 'publish.mjs'), '')
}

const writeConfig = (root, config) =>
  fs.writeFileSync(path.join(root, '.boss-skills.json'), JSON.stringify(config))

test('the trusted base tree picks hook, then publishConfig.proof, then hosted @sessions.AC261101', (t) => {
  const trusted = tempDir('publisher-trusted-', t)
  const checkout = tempDir('publisher-checkout-', t)
  // The checkout opts out and supplies a hook; neither may change the choice.
  writeConfig(checkout, { publishConfig: { proof: false } })
  hook(checkout, 'boss-verify-head-hook')
  const common = { baseSha: BASE, cwd: checkout, trustedTree: () => ({ ok: true, root: trusted }) }
  const pick = (proof) =>
    discoverProofPublisher({
      ...common,
      loadConfig: (root) => {
        assert.equal(root, trusted, 'only the base tree is read')
        return proof === undefined ? {} : { publishConfig: { proof } }
      },
    })
  assert.deepEqual(discoverProofPublisher(common), { publisher: { kind: 'hosted' } })
  assert.deepEqual(pick(undefined), { publisher: { kind: 'hosted' } })
  const baseUrl = 'https://proof.example'
  assert.deepEqual(pick({ baseUrl, bucket: 'proof' }), {
    publisher: { kind: 'daemon' },
    fallback: { kind: 'hosted' },
  })
  assert.deepEqual(pick({ kind: 'daemon', baseUrl, bucket: 'proof' }), {
    publisher: { kind: 'daemon' },
    fallback: { kind: 'hosted' },
  })
  assert.deepEqual(pick({ kind: 'access-put', baseUrl }), {
    publisher: { kind: 'access-put', baseUrl, keychainService: undefined },
    fallback: { kind: 'hosted' },
  })
  assert.deepEqual(pick({ kind: 'access-put', baseUrl: 'http://proof.example' }), {
    publisher: { kind: 'hosted' },
    fallbackFrom: { kind: 'access-put', reason: 'invalid-publish-config' },
  })
  assert.deepEqual(
    pick({ kind: 'access-put', baseUrl: 'http://proof.example', hostedFallback: false }),
    { publisher: null, reason: 'invalid-publish-config' },
  )
  assert.deepEqual(discoverProofPublisher({ ...common, trustedTree: () => ({ ok: false }) }), {
    publisher: null,
    reason: 'trusted-tree-unavailable',
  })
  hook(trusted, 'boss-verify-base-hook')
  assert.equal(pick({ baseUrl, bucket: 'proof' }).publisher.kind, 'hook')
})

test('a hostedFallback-only proof block loads, keeps a hook without fallback and names no publisher @sessions.AC278701', (t) => {
  const trusted = tempDir('publisher-fallback-only-', t)
  writeConfig(trusted, { publishConfig: { proof: { hostedFallback: false } } })
  assert.equal(loadSkillConfig({ cwd: trusted }).publishConfig.proof.hostedFallback, false)
  const discover = () =>
    discoverProofPublisher({
      baseSha: BASE,
      cwd: tempDir('publisher-fallback-only-checkout-', t),
      trustedTree: () => ({ ok: true, root: trusted }),
    })
  assert.deepEqual(discover(), { publisher: { kind: 'hosted' } })
  hook(trusted, 'boss-verify-base-hook')
  const found = discover()
  assert.equal(found.publisher.kind, 'hook')
  assert.equal(found.fallback, undefined)
})

test('a base hook whose script path is unusable falls back, or publishes nothing when opted out @sessions.AC278701', (t) => {
  const trusted = tempDir('publisher-bad-script-', t)
  const skill = path.join(trusted, '.claude', 'skills', 'boss-verify-base-hook')
  hook(trusted, 'boss-verify-base-hook')
  const marker = path.join(skill, 'SKILL.md')
  const text = fs.readFileSync(marker, 'utf8')
  assert.match(text, /publish: publish\.mjs/)
  fs.writeFileSync(marker, text.replace('publish: publish.mjs', 'publish: ../publish.mjs'))
  const discover = () =>
    discoverProofPublisher({
      baseSha: BASE,
      cwd: trusted,
      trustedTree: () => ({ ok: true, root: trusted }),
    })
  assert.deepEqual(discover(), {
    publisher: { kind: 'hosted' },
    fallbackFrom: { kind: 'hook', reason: 'invalid-hook-marker' },
  })
  writeConfig(trusted, { publishConfig: { proof: { hostedFallback: false } } })
  assert.deepEqual(discover(), { publisher: null, reason: 'invalid-hook-marker' })
})

test('a base opt-out or unreadable base config publishes nothing, unless a base hook exists @sessions.AC261102', (t) => {
  const trusted = tempDir('publisher-optout-', t)
  const common = { baseSha: BASE, cwd: trusted, trustedTree: () => ({ ok: true, root: trusted }) }
  writeConfig(trusted, { publishConfig: { proof: false } })
  assert.deepEqual(discoverProofPublisher(common), { publisher: null, reason: 'opted-out' })
  fs.writeFileSync(path.join(trusted, '.boss-skills.json'), '{ not json')
  assert.deepEqual(discoverProofPublisher(common), {
    publisher: null,
    reason: 'config-unreadable',
  })
  writeConfig(trusted, { publishConfig: { proof: true } })
  assert.deepEqual(discoverProofPublisher(common), {
    publisher: null,
    reason: 'config-unreadable',
  })
  const throwing = () => {
    throw new Error('schema fault')
  }
  assert.deepEqual(discoverProofPublisher({ ...common, loadConfig: throwing }), {
    publisher: null,
    reason: 'config-unreadable',
  })
  // A discovery fault with a readable config is not a config fault, so only an opt-out stops it.
  const undiscovered = (publishConfig) =>
    discoverProofPublisher({
      ...common,
      discover: throwing,
      loadConfig: () => ({ publishConfig }),
    })
  assert.deepEqual(undiscovered(undefined), {
    publisher: { kind: 'hosted' },
    fallbackFrom: { kind: 'hook', reason: 'publisher-discovery-failed' },
  })
  assert.deepEqual(undiscovered({ proof: false }), { publisher: null, reason: 'opted-out' })
  assert.deepEqual(undiscovered({ proof: { hostedFallback: false } }), {
    publisher: null,
    reason: 'publisher-discovery-failed',
  })
  const baseUrl = 'https://proof.example'
  assert.deepEqual(
    undiscovered({ proof: { kind: 'access-put', baseUrl } }).publisher,
    { kind: 'access-put', baseUrl, keychainService: undefined },
    'a hook that cannot be read leaves the configured publisher in place',
  )
  hook(trusted, 'boss-verify-base-hook')
  assert.equal(discoverProofPublisher({ ...common, loadConfig: throwing }).publisher.kind, 'hook')
})

/** uploadProofPage through a recording daemon fake answering every call with `answer`. */
async function daemonUpload(t, { publisher, count = 2, answer = LOCAL }) {
  const workspace = tempDir('publisher-workspace-', t)
  const evidence = tempDir('publisher-evidence-', t)
  const assets = Array.from({ length: count }, (_, i) => {
    fs.writeFileSync(path.join(evidence, `s${i}.png`), `still ${i}`)
    return { name: `media/s${i}.png`, from: path.join(evidence, `s${i}.png`) }
  })
  const calls = []
  const callDaemon = async (_socket, method, message, opts) => {
    assert.equal(path.dirname(message.evidenceDir), path.join(workspace, '.verify-evidence'))
    calls.push({ method, message, opts, names: message.objects.map((o) => o.name) })
    if (answer instanceof Error) throw answer
    return answer
  }
  const result = await uploadProofPage({
    publisher: { kind: publisher },
    html: '<p>page</p>',
    assets,
    target: TARGET,
    workspaceRoot: workspace,
    callDaemon,
  })
  assert.equal(fs.existsSync(path.join(workspace, '.verify-evidence')), false)
  return { result, calls }
}

test('a page that fits one call goes up in one call, index.html last, on the media budget @sessions.AC261103', async (t) => {
  for (const [publisher, destination, answer] of [
    ['daemon', OWN_BUCKET, LOCAL],
    ['hosted', HOSTED, HOSTED_PAGE],
  ]) {
    const { result, calls } = await daemonUpload(t, { publisher, count: 63, answer })
    assert.equal(result.ok, true, publisher)
    assert.equal(calls.length, 1, publisher)
    assert.equal(calls[0].method, 'UploadEvidence')
    assert.equal(calls[0].message.destination, destination)
    assert.deepEqual([calls[0].message.prNumber, calls[0].message.headSha], [7, HEAD])
    assert.deepEqual(
      [calls[0].names.length, calls[0].names[0], calls[0].names.at(-1)],
      [64, 'media/s0.png', PAGE_OBJECT],
    )
    assert.equal(calls[0].opts.timeoutMs, PUBLISH_HOOK_TIMEOUT_MS)
  }
  const bare = await daemonUpload(t, { publisher: 'daemon', count: 0 })
  assert.deepEqual(bare.calls[0].names, [PAGE_OBJECT])
  assert.ok(bare.calls[0].opts.timeoutMs < PUBLISH_HOOK_TIMEOUT_MS, 'a lone page keeps its budget')
})

test('a page over one call is sent as 64-object media calls, then index.html alone @sessions.AC261103', async (t) => {
  const { result, calls } = await daemonUpload(t, { publisher: 'daemon', count: 64 })
  assert.equal(result.ok, true)
  assert.deepEqual(
    calls.map((c) => [c.names.length, c.names.at(-1), c.message.destination]),
    [
      [64, 'media/s63.png', OWN_BUCKET],
      [1, PAGE_OBJECT, OWN_BUCKET],
    ],
  )
  assert.equal(calls[0].opts.timeoutMs, PUBLISH_HOOK_TIMEOUT_MS)
  assert.ok(calls[1].opts.timeoutMs < PUBLISH_HOOK_TIMEOUT_MS)
})

test('a returned pageUrl is the page; without one the local prefix check holds @sessions.AC261104', async (t) => {
  for (const publisher of ['daemon', 'hosted']) {
    const { result } = await daemonUpload(t, { publisher, answer: HOSTED_PAGE })
    assert.deepEqual(result, { ok: true, url: REVIEW_URL }, publisher)
  }
  const local = await daemonUpload(t, { publisher: 'daemon' })
  assert.deepEqual(local.result, {
    ok: true,
    url: `https://proof.example/acme/widgets/7/${HEAD}/${PAGE_OBJECT}`,
  })
  const elsewhere = { ...LOCAL, keyPrefix: 'acme/widgets/8/x/' }
  assert.deepEqual((await daemonUpload(t, { publisher: 'daemon', answer: elsewhere })).result, {
    ok: false,
    reason: 'page-url-mismatch',
  })
  // A daemon that ignores destination answers a hosted page as a local upload.
  for (const answer of [LOCAL, { pageUrl: REVIEW_URL }, { destination: HOSTED }]) {
    assert.deepEqual((await daemonUpload(t, { publisher: 'hosted', answer })).result, {
      ok: false,
      reason: 'daemon-unsupported',
    })
  }
})

test('hosted refusals record their reason; other refusals keep the code map @sessions.AC261105', async (t) => {
  const refusal = (code, reason) => Object.assign(new Error('refused'), { code, reason })
  for (const [publisher, error, reason, detail] of [
    ['hosted', refusal('failed_precondition', 'not-configured'), 'not-configured'],
    ['hosted', refusal('failed_precondition', 'quota-exhausted'), 'quota-exhausted'],
    ['hosted', refusal('resource_exhausted', 'over-limit'), 'over-limit'],
    ['daemon', refusal('resource_exhausted', 'over-limit'), 'over-limit'],
    ['daemon', refusal('failed_precondition', 'not-configured'), 'not-configured'],
    ['daemon', refusal('failed_precondition', 'no-token'), 'credentials-missing'],
    ['daemon', refusal('failed_precondition'), 'page-refused'],
    ['hosted', refusal('failed_precondition', 'no-token'), 'page-refused'],
    ['daemon', refusal('resource_exhausted'), 'over-limit'],
    ['hosted', refusal('unimplemented'), 'daemon-unsupported'],
    ['daemon', refusal('unavailable'), 'upload-failed', 'unavailable: refused'],
    ['hosted', new Error('socket closed'), 'daemon-unavailable', 'Error: socket closed'],
  ]) {
    const { result, calls } = await daemonUpload(t, { publisher, answer: error })
    assert.deepEqual(
      result,
      { ok: false, reason, ...(detail ? { detail } : {}) },
      `${publisher} ${error.reason ?? error.code}`,
    )
    assert.equal(calls.length, 1, 'a refusal is never retried')
  }
})

test('an over-limit refusal carries its limit only when both headers are valid @sessions.AC261202', async (t) => {
  const refusal = (limit, limitMax, code = 'resource_exhausted', reason = 'over-limit') =>
    Object.assign(new Error('refused'), { code, reason, limit, limitMax })
  for (const [publisher, error, expected] of [
    ['hosted', refusal('file-count', '64'), { kind: 'file-count', max: 64 }],
    ['daemon', refusal('file-bytes', '5242880'), { kind: 'file-bytes', max: 5242880 }],
    ['hosted', refusal('page-bytes', '20971520'), { kind: 'page-bytes', max: 20971520 }],
    ['hosted', refusal(undefined, undefined), null],
    ['hosted', refusal('file-count', undefined), null],
    ['hosted', refusal(undefined, '64'), null],
    ['hosted', refusal('file-size', '64'), null],
    ['hosted', refusal('file-count', '0'), null],
    ['hosted', refusal('file-count', '-5'), null],
    ['hosted', refusal('file-count', '1.5'), null],
    ['hosted', refusal('file-count', '64, 64'), null],
    ['hosted', refusal('file-count', '9'.repeat(20)), null],
  ]) {
    const { result } = await daemonUpload(t, { publisher, answer: error })
    const label = `${publisher} ${error.limit} ${error.limitMax}`
    assert.deepEqual(
      result,
      { ok: false, reason: 'over-limit', ...(expected ? { limit: expected } : {}) },
      label,
    )
  }
  // Any other ResourceExhausted keeps the code map and names no limit.
  const other = await daemonUpload(t, {
    publisher: 'hosted',
    answer: refusal('file-count', '64', 'resource_exhausted', 'quota'),
  })
  assert.deepEqual(other.result, { ok: false, reason: 'over-limit' })
})

/** recordHeadProof for a parked head with real discovery over `trusted` and a recording daemon. */
async function recordParked(
  t,
  { trusted, answer = HOSTED_PAGE, loadConfig, actions = {}, env = {} },
) {
  const workspace = tempDir('publisher-record-', t)
  const daemon = []
  const notes = []
  const read = (command, args) => {
    if (command !== 'git') throw new Error(`unexpected ${command}`)
    if (args[0] === 'cat-file') return { ok: true }
    if (args[0] === 'diff') return { ok: true, output: 'diff --git a/a.proto b/a.proto\n+x\n' }
    if (args[0] === 'log') return { ok: true, output: '2026-11-10T00:00:00Z\tAdd x' }
    if (args[0] === 'rev-parse') return { ok: true, output: workspace }
    throw new Error(`unexpected git ${args.join(' ')}`)
  }
  const judged = {
    verdict: 'human',
    reasons: ['human-review:api-contract'],
    label: 'moderate: API contract',
    headSha: HEAD,
    baseSha: BASE,
    confidence: {
      level: 'moderate',
      asks: [{ area: 'api-contract', label: 'API contract', source: 'builtin' }],
      reasons: [],
      loweredBy: ['area-asks'],
      health: [],
    },
    facts: {
      areas: [
        { area: 'api-contract', label: 'API contract', paths: ['a.proto'], defaultAsk: 'always' },
      ],
      receipt: { state: 'success' },
    },
  }
  const result = await recordHeadProof(
    { read, repo: 'acme/widgets', pr: 7, headSha: HEAD, judged, cwd: workspace, env },
    {
      trustedTree: () => ({ ok: true, root: trusted }),
      ...(loadConfig ? { loadConfig } : {}),
      readOperatorMarkers: () => ({ readable: true, markers: [] }),
      readBranchContext: () => undefined,
      recordHeadNote: (_read, note) => (notes.push(note), { outcome: 'posted' }),
      callDaemon: async (_socket, method, message) => {
        daemon.push({ method, message })
        if (method === 'UploadEvidence') return answer
        return { htmlUrl: 'https://github.com/acme/widgets/runs/1', isCreated: true }
      },
      ...actions,
    },
  )
  return { result, daemon, notes }
}

test('an unconfigured base tree publishes to the hosted host and links its review page @sessions.AC261104', async (t) => {
  const { result, daemon, notes } = await recordParked(t, { trusted: tempDir('hosted-base-', t) })
  assert.deepEqual(result.page, { published: true, url: REVIEW_URL, publisher: 'hosted' })
  const upload = daemon.find((call) => call.method === 'UploadEvidence')
  assert.equal(upload.message.destination, HOSTED)
  assert.equal(upload.message.objects.at(-1).name, PAGE_OBJECT)
  assert.equal(parseProofLine(notes[0].note.body).page, REVIEW_URL)
  const check = daemon.find((call) => call.method === 'PostProofCheckRun')
  assert.equal(check.message.detailsUrl, REVIEW_URL)
})

test('an opted-out or unreadable base config never calls UploadEvidence @sessions.AC261102', async (t) => {
  for (const [loadConfig, reason] of [
    [() => ({ publishConfig: { proof: false } }), 'opted-out'],
    [
      () => {
        throw new Error('bad config')
      },
      'config-unreadable',
    ],
  ]) {
    const { result, daemon, notes } = await recordParked(t, {
      trusted: tempDir('optout-base-', t),
      loadConfig,
    })
    assert.deepEqual(result.page, { published: false, reason })
    assert.equal(notes.length, 1, 'the note still records the level')
    assert.ok(!daemon.some((call) => call.method === 'UploadEvidence'))
  }
})

const ACCESS = { kind: 'access-put', baseUrl: 'https://proof.example' }
const NO_KEYCHAIN = { readKeychain: () => null }
const uploads = (daemon) => daemon.filter((call) => call.method === 'UploadEvidence')
function reportingHook(root, result, exitCode = 0) {
  hook(root, 'boss-verify-base-hook')
  const script = path.join(root, '.claude', 'skills', 'boss-verify-base-hook', 'publish.mjs')
  if (result === null) fs.rmSync(script)
  else {
    const out = JSON.stringify({
      extension: 'boss-verify-base-hook',
      role: 'proof-publish',
      ...result,
    })
    fs.writeFileSync(
      script,
      `process.stdout.write(${JSON.stringify(out)})\nprocess.exitCode = ${exitCode}\n`,
    )
  }
}

test('access-put without credentials publishes once to the hosted host and names the missing variables @sessions.AC278701', async (t) => {
  const { result, daemon, notes } = await recordParked(t, {
    trusted: tempDir('fallback-access-', t),
    loadConfig: () => ({ publishConfig: { proof: ACCESS } }),
    actions: {
      ...NO_KEYCHAIN,
      fetchImpl: () => {
        throw new Error('must not reach the Access host')
      },
    },
  })
  const fallbackFrom = {
    kind: 'access-put',
    reason: 'credentials-missing',
    detail: 'PROOF_ACCESS_CLIENT_ID, PROOF_ACCESS_CLIENT_SECRET',
  }
  assert.deepEqual(result.page, {
    published: true,
    url: REVIEW_URL,
    publisher: 'hosted',
    fallbackFrom,
  })
  assert.equal(uploads(daemon).length, 1)
  assert.equal(uploads(daemon)[0].message.destination, HOSTED)
  const body = notes[0].note.body
  assert.ok(
    body.includes(
      'access-put: credentials missing (PROOF_ACCESS_CLIENT_ID, PROOF_ACCESS_CLIENT_SECRET); published to Bossanova hosting instead.',
    ),
  )
  assert.equal(parseProofLine(body).page, REVIEW_URL)
  assert.match(body.split('\n').at(-1), /^<!-- boss-proof-note head=/)
})

test('an Access host that is unreachable or refuses the page falls back @sessions.AC278701', async (t) => {
  const env = {
    PROOF_ACCESS_CLIENT_ID: 'client-id',
    PROOF_ACCESS_CLIENT_SECRET: 'client-secret-value',
  }
  const record = (fetchImpl) =>
    recordParked(t, {
      trusted: tempDir('fallback-unreachable-', t),
      loadConfig: () => ({ publishConfig: { proof: ACCESS } }),
      actions: { fetchImpl },
      env,
    })
  for (const code of ['ECONNREFUSED', 'ENOTFOUND']) {
    const { result, daemon } = await record(async () => {
      throw Object.assign(new TypeError('fetch failed'), { cause: { code } })
    })
    assert.equal(result.page.publisher, 'hosted', code)
    assert.equal(result.page.fallbackFrom.reason, 'host-unreachable', code)
    assert.equal(uploads(daemon).length, 1, code)
  }
  for (const [status, reason] of [
    [401, 'upload-refused'],
    [403, 'upload-refused'],
    [500, 'upload-failed'],
  ]) {
    const { result, daemon } = await record(async () => ({ status }))
    assert.equal(result.page.url, REVIEW_URL, String(status))
    assert.equal(result.page.fallbackFrom.reason, reason, String(status))
    assert.equal(uploads(daemon).length, 1, String(status))
  }
})

test('a hook that reports a setup failure, has no script or crashes falls back @sessions.AC278701', async (t) => {
  for (const [result, reason] of [
    [{ ok: false, error: 'not-configured' }, 'not-configured'],
    [{ ok: false, error: 'credentials-missing' }, 'credentials-missing'],
    [null, 'not-configured'],
  ]) {
    const trusted = tempDir('fallback-hook-', t)
    reportingHook(trusted, result)
    const recorded = await recordParked(t, { trusted })
    assert.deepEqual(recorded.result.page, {
      published: true,
      url: REVIEW_URL,
      publisher: 'hosted',
      fallbackFrom: { kind: 'hook', reason },
    })
    assert.equal(uploads(recorded.daemon).length, 1)
    assert.ok(
      recorded.notes[0].note.body.includes(`proof-publish hook: ${reason.replace('-', ' ')};`),
    )
  }
  const trusted = tempDir('fallback-hook-crash-', t)
  reportingHook(trusted, { ok: false, error: 'CLIENT_ID is not set' }, 1)
  const crashed = await recordParked(t, { trusted })
  assert.equal(crashed.result.page.url, REVIEW_URL)
  assert.ok(
    crashed.notes[0].note.body.includes(
      'proof-publish hook: failed with exit code 1; published to Bossanova hosting instead.',
    ),
  )
})

test('a daemon without a bucket publishes hosted with no notice, and nothing when opted out @sessions.AC278701', async (t) => {
  const run = (proof, reason = 'not-configured') => {
    const sent = []
    const callDaemon = async (_socket, method, message) => {
      if (method !== 'UploadEvidence') return {}
      sent.push(message.destination)
      if (message.destination === HOSTED) return HOSTED_PAGE
      throw Object.assign(new Error('refused'), {
        code: 'failed_precondition',
        reason,
      })
    }
    return recordParked(t, {
      trusted: tempDir('bucketless-', t),
      loadConfig: () => ({ publishConfig: { proof } }),
      actions: { callDaemon },
    }).then((recorded) => ({ ...recorded, sent }))
  }
  const published = await run({ kind: 'daemon' })
  assert.deepEqual(published.sent, [OWN_BUCKET, HOSTED])
  assert.equal(published.result.page.url, REVIEW_URL)
  assert.ok(!published.notes[0].note.body.includes('proof bucket'))
  const tokenless = await run({ kind: 'daemon' }, 'no-token')
  assert.equal(tokenless.result.page.url, REVIEW_URL)
  assert.ok(tokenless.notes[0].note.body.includes('proof bucket: credentials missing;'))
  const optedOut = await run({ kind: 'daemon', hostedFallback: false })
  assert.deepEqual(optedOut.sent, [OWN_BUCKET])
  assert.deepEqual(optedOut.result.page, { published: false, reason: 'not-configured' })
})

test('a hook that refuses the page for its content is never routed around @sessions.AC278701', async (t) => {
  const trusted = tempDir('fallback-hook-secret-', t)
  reportingHook(trusted, { ok: false, error: 'page-contains-secret' })
  const { result, daemon, notes } = await recordParked(t, { trusted })
  assert.deepEqual(result.page, { published: false, reason: 'hook-failed:page-contains-secret' })
  assert.equal(uploads(daemon).length, 0)
  const crashing = tempDir('fallback-hook-block-', t)
  reportingHook(crashing, { ok: false }, 1)
  const published = await recordParked(t, { trusted: crashing })
  assert.ok(
    published.notes[0].note.body.includes('diff --git'),
    'the note normally quotes the diff',
  )
  assert.ok(!notes[0].note.body.includes('diff --git'), 'a refused page is not quoted on the PR')
})

test('an opt-out, an unreadable config or a content failure never uploads to the hosted host @sessions.AC278701', async (t) => {
  const missing = { ...NO_KEYCHAIN, fetchImpl: () => ({ status: 201 }) }
  const optedOut = await recordParked(t, {
    trusted: tempDir('fallback-optout-', t),
    loadConfig: () => ({ publishConfig: { proof: { ...ACCESS, hostedFallback: false } } }),
    actions: missing,
  })
  assert.deepEqual(optedOut.result.page, {
    published: false,
    reason: 'credentials-missing',
    detail: 'PROOF_ACCESS_CLIENT_ID, PROOF_ACCESS_CLIENT_SECRET',
  })
  assert.equal(uploads(optedOut.daemon).length, 0)
  for (const loadConfig of [
    () => ({ publishConfig: { proof: false } }),
    () => ({ publishConfig: { proof: { ...ACCESS, hostedFallback: false } } }),
    () => {
      throw new Error('bad config')
    },
  ]) {
    const trusted = tempDir('fallback-hook-optout-', t)
    reportingHook(trusted, { ok: false, error: 'not-configured' })
    const { result, daemon } = await recordParked(t, { trusted, loadConfig })
    assert.deepEqual(result.page, { published: false, reason: 'hook-failed:not-configured' })
    assert.equal(uploads(daemon).length, 0)
  }
  const secret = await recordParked(t, {
    trusted: tempDir('fallback-secret-', t),
    loadConfig: () => ({ publishConfig: { proof: ACCESS } }),
    actions: {
      readKeychain: () => 'API contract',
      fetchImpl: missing.fetchImpl,
      uploadPage: (input) => uploadProofPage({ ...input, platform: 'darwin' }),
    },
  })
  assert.deepEqual(secret.result.page, { published: false, reason: 'page-contains-secret' })
  assert.equal(uploads(secret.daemon).length, 0)
})

test('any failure of a repo publisher falls back, except one the hosted host would share @sessions.AC278701', () => {
  for (const [kind, reason, named = reason] of [
    ['hook', 'hook-failed:exit:1', 'exit:1'],
    ['hook', 'hook-failed:timeout', 'timeout'],
    ['hook', 'hook-failed:script-missing', 'not-configured'],
    ['access-put', 'credentials-missing'],
    ['access-put', 'upload-refused'],
    ['daemon', 'page-refused'],
    ['daemon', 'daemon-unavailable'],
  ])
    assert.deepEqual(publisherFailure({ kind }, { ok: false, reason }), { kind, reason: named })
  for (const [kind, reason] of [
    ['hook', 'hook-failed:page-contains-secret'],
    ['access-put', 'page-contains-secret'],
    ['access-put', 'over-limit'],
    ['daemon', 'over-limit'],
    ['daemon', 'daemon-unsupported'],
  ])
    assert.equal(publisherFailure({ kind }, { ok: false, reason }), null, `${kind} ${reason}`)
  assert.equal(publisherFailure({ kind: 'hosted' }, { ok: false, reason: 'not-configured' }), null)
  assert.equal(publisherFailure(ACCESS, { ok: true, url: REVIEW_URL }), null)
  assert.equal(
    fallbackNotice(
      {
        kind: 'access-put',
        reason: 'host-unreachable',
        detail: 'TypeError: fetch failed (ENOTFOUND)',
      },
      { published: false, reason: 'quota-exhausted' },
    ),
    'access-put: host unreachable (TypeError: fetch failed (ENOTFOUND)); Bossanova hosting did not take the page either (quota-exhausted).',
  )
})

test('hostedPageLimits reads the daemon cache as page limits, and none on any failure @sessions.AC278401', async () => {
  const calls = []
  const read = (answer) =>
    hostedPageLimits({
      workspacePath: '/repo',
      env: { BOSS_SOCKET: '/s' },
      callDaemon: async (socket, method, message, options) => {
        calls.push({ socket, method, message, options })
        if (answer instanceof Error) throw answer
        return answer
      },
    })
  assert.deepEqual(
    await read({
      limits: { maxFileCount: 64, maxFileBytes: '52428800', maxPageBytes: '209715200' },
    }),
    [
      { kind: 'file-count', max: 64 },
      { kind: 'file-bytes', max: 52428800 },
      { kind: 'page-bytes', max: 209715200 },
    ],
  )
  assert.deepEqual(calls[0], {
    socket: '/s',
    method: 'GetHostedProofLimits',
    message: { workspacePath: '/repo' },
    options: { timeoutMs: 5000 },
  })
  assert.deepEqual(
    await read({ limits: { maxFileCount: 0, maxFileBytes: '-1', maxPageBytes: '12abc' } }),
    [],
  )
  assert.deepEqual(await read({ limits: { maxPageBytes: '4096' } }), [
    { kind: 'page-bytes', max: 4096 },
  ])
  assert.deepEqual(await read({}), [])
  assert.deepEqual(await read(null), [])
  assert.deepEqual(await read(new Error('GetHostedProofLimits → HTTP 404')), [])
})
