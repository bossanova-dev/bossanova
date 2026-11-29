// Behaviour tests for the untrusted proof host Worker (infra/modules/cf-user-uploads/worker.mjs).
// URLs are signed here with node:crypto over the documented message, independently of the Worker,
// so these tests pin the view-signature contract bosso mints against (BOS-2604).
import assert from 'node:assert/strict'
import { createHmac } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { HTMLRewriter } from './html-rewriter-adapter.mjs'
import worker, {
  CONTENT_TYPES,
  PROOF_QUOTE_PATH,
  PROOF_QUOTE_SCRIPT,
  PROOF_QUOTE_VERSION,
  contentSecurityPolicy,
  contentTypeFor,
  handleRequest,
  orgLabelFor,
} from '../../infra/modules/cf-user-uploads/worker.mjs'

const PROOF_QUOTE_TAG = `<script src="${PROOF_QUOTE_PATH}" defer data-proof-quote></script>`
const HTML_ETAG = `"etag-pq${PROOF_QUOTE_VERSION}"`

const DOMAIN = 'bossanova-user-uploads.com'
const KEY = 'ab'.repeat(32)
const STAGING_KEY = '0f'.repeat(40)
const TOKEN = 'Q2xpcFRva2VuMTIzNDU2Nzg'
const OTHER_TOKEN = 'b3RoZXJQYWdlVG9rZW4xMjM'
const NOW = 1_800_000_000_000
const NOW_S = NOW / 1000
const WEEK_S = 7 * 24 * 60 * 60
const PRODUCTION_ANCESTORS = 'https://app.bossanova.dev https://app-staging.bossanova.dev'
const STAGING_ANCESTORS = 'https://app-staging.bossanova.dev'
const CSP_PREFIX =
  "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; font-src 'self'; connect-src 'self'; worker-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors "
const PRODUCTION_CSP = `${CSP_PREFIX}https://app.bossanova.dev https://app-staging.bossanova.dev`

// The proof extension table bosso and bossd each compare their own list against. Its two copies
// must agree byte for byte, and the Worker serves exactly its extensions with its types.
const TABLE_COPIES = [
  '../../services/bosso/internal/domain/proofpage/testdata/proof-extensions.json',
  '../../services/bossd/api/daemon/testdata/proof-extensions.json',
].map((path) => readFileSync(new URL(path, import.meta.url), 'utf8'))
const TYPES = JSON.parse(TABLE_COPIES[0]).contentTypes

function signature({ org = 'acme', token = TOKEN, exp = NOW_S + 3600, key = KEY } = {}) {
  const sig = createHmac('sha256', Buffer.from(key, 'hex'))
    .update(`bossanova-user-uploads/v1\n${org}\n${token}\n${exp}`)
    .digest('base64url')
  return `v1.${exp}.${sig}`
}

function url({
  host = `acme.${DOMAIN}`,
  segment = signature(),
  token = TOKEN,
  path = 'index.html',
} = {}) {
  return `https://${host}/${segment}/${token}/${path}`
}

// A fake R2 bucket. Stored objects carry hostile HTTP metadata the Worker must never copy.
function bucket(entries = {}, { etag = '"etag"' } = {}) {
  return {
    gets: [],
    calls: [],
    lists: [],
    deleted: [],
    async get(key, options) {
      this.gets.push(key)
      this.calls.push({
        key,
        hasRangeOption: Boolean(options && 'range' in options && options.range !== undefined),
        range: options?.range?.get?.('Range') ?? null,
        onlyIf: options?.onlyIf ? Object.fromEntries(options.onlyIf.entries()) : null,
      })
      const entry = entries[key]
      if (entry === undefined) return null
      const content = typeof entry === 'string' ? entry : entry.body
      const httpEtag = typeof entry === 'string' ? etag : (entry.etag ?? etag)
      const bytes = new TextEncoder().encode(content)
      const metadata = {
        size: bytes.length,
        httpEtag,
        uploaded: new Date(NOW - 1000),
        httpMetadata: { contentType: 'text/html', contentDisposition: 'inline' },
        writeHttpMetadata(headers) {
          headers.set('Content-Type', 'text/html')
          headers.set('Content-Disposition', 'inline')
          headers.set('Set-Cookie', 'session=stolen')
        },
      }
      const ifNoneMatch = options?.onlyIf?.get?.('If-None-Match')
      if (
        ifNoneMatch &&
        (ifNoneMatch === '*' ||
          ifNoneMatch.split(',').some((tag) => tag.trim() === metadata.httpEtag))
      )
        return metadata
      const ifMatch = options?.onlyIf?.get?.('If-Match')
      if (
        ifMatch &&
        ifMatch !== '*' &&
        !ifMatch.split(',').some((tag) => tag.trim() === metadata.httpEtag)
      )
        return metadata
      const ifModifiedSince = options?.onlyIf?.get?.('If-Modified-Since')
      if (
        !ifNoneMatch &&
        ifModifiedSince &&
        Math.floor(metadata.uploaded.getTime() / 1000) <= Date.parse(ifModifiedSince) / 1000
      )
        return metadata
      const ifUnmodifiedSince = options?.onlyIf?.get?.('If-Unmodified-Since')
      if (
        !ifMatch &&
        ifUnmodifiedSince &&
        Math.floor(metadata.uploaded.getTime() / 1000) > Date.parse(ifUnmodifiedSince) / 1000
      )
        return metadata
      const match = /^bytes=(\d+)-(\d+)$/.exec(options?.range?.get?.('Range') ?? '')
      if (match) {
        const offset = Number(match[1])
        const length = Number(match[2]) - offset + 1
        return {
          ...metadata,
          body: bytes.slice(offset, offset + length),
          range: { offset, length },
        }
      }
      return { ...metadata, body: bytes }
    },
    async list(options) {
      this.lists.push(options)
      return { objects: [], truncated: false }
    },
    async delete(keys) {
      this.deleted.push(...keys)
    },
  }
}

function production(b = bucket(), overrides = {}) {
  return {
    UPLOADS_BUCKET: b,
    UPLOADS_DOMAIN: DOMAIN,
    UPLOADS_ENV: 'production',
    UPLOADS_VIEW_KEY: KEY,
    FRAME_ANCESTORS: PRODUCTION_ANCESTORS,
    RETENTION_DAYS: '90',
    ...overrides,
  }
}

function staging(b = bucket(), overrides = {}) {
  return production(b, {
    UPLOADS_ENV: 'staging',
    UPLOADS_VIEW_KEY: STAGING_KEY,
    FRAME_ANCESTORS: STAGING_ANCESTORS,
    ...overrides,
  })
}

function fetch(target, env, { method = 'GET', headers = {} } = {}) {
  return handleRequest(new Request(target, { method, headers }), env, {
    HTMLRewriter,
    now: NOW,
  })
}

function secure(response, csp = PRODUCTION_CSP) {
  assert.equal(response.headers.get('Content-Security-Policy'), csp)
  assert.equal(response.headers.get('X-Content-Type-Options'), 'nosniff')
  assert.equal(response.headers.get('Referrer-Policy'), 'no-referrer')
  assert.equal(response.headers.get('X-Robots-Tag'), 'noindex, nofollow')
  assert.equal(response.headers.get('Cache-Control'), 'private, max-age=300')
  assert.equal(response.headers.get('Set-Cookie'), null)
  assert.equal(response.headers.get('Content-Disposition'), null)
}

async function refused(target, env, label) {
  const response = await fetch(target, env)
  assert.equal(response.status, 404, label)
  secure(response, contentSecurityPolicy(env.FRAME_ANCESTORS))
  assert.deepEqual(env.UPLOADS_BUCKET.gets, [], `${label}: no R2 read`)
  assert.deepEqual(env.UPLOADS_BUCKET.lists, [], `${label}: no R2 list`)
}

const pageBucket = () =>
  bucket({
    [`acme/${TOKEN}/index.html`]: '<html>proof</html>',
    [`acme/${TOKEN}/player.js`]: 'play()',
    [`acme/${TOKEN}/media/clip.mp4`]: 'mp4-bytes',
  })

test('a signed page, its root and its relative assets are served with the pinned headers', async () => {
  const b = pageBucket()
  const env = production(b)
  for (const [path, body, type] of [
    ['index.html', `<html>proof</html>${PROOF_QUOTE_TAG}`, TYPES.html],
    ['', `<html>proof</html>${PROOF_QUOTE_TAG}`, TYPES.html],
    ['player.js', 'play()', TYPES.js],
    ['media/clip.mp4', 'mp4-bytes', TYPES.mp4],
  ]) {
    const response = await fetch(url({ path }), env)
    assert.equal(response.status, 200, path)
    assert.equal(await response.text(), body)
    assert.equal(response.headers.get('Content-Type'), type)
    secure(response)
  }
  assert.deepEqual(b.gets, [
    `acme/${TOKEN}/index.html`,
    `acme/${TOKEN}/index.html`,
    `acme/${TOKEN}/player.js`,
    `acme/${TOKEN}/media/clip.mp4`,
  ])
  // The default export runs on the real clock.
  const live = signature({ exp: Math.floor(Date.now() / 1000) + 600 })
  const response = await worker.fetch(new Request(url({ segment: live })), env)
  assert.equal(response.status, 200)
  // The longest link lifetime is accepted at its boundary.
  assert.equal((await fetch(url({ segment: signature({ exp: NOW_S + WEEK_S }) }), env)).status, 200)
})

test('missing, malformed, wrong, expired, over-long and cross-org or cross-page signatures are 404 without reading R2', async () => {
  const good = signature()
  const [, exp, sig] = good.split('.')
  for (const path of ['index.html', 'media/clip.mp4']) {
    const cases = {
      'no signature segment': `https://acme.${DOMAIN}/${TOKEN}/${path}`,
      'version 2': url({ path, segment: `v2.${exp}.${sig}` }),
      'leading zero expiry': url({ path, segment: `v1.0${exp}.${sig}` }),
      'short signature': url({ path, segment: `v1.${exp}.${sig.slice(1)}` }),
      'padded signature': url({ path, segment: `v1.${exp}.${sig}=` }),
      'empty segment': url({ path, segment: '' }),
      'wrong signature': url({ path, segment: signature({ key: 'cd'.repeat(32) }) }),
      'exp edited after signing': url({ path, segment: `v1.${Number(exp) + 1}.${sig}` }),
      expired: url({ path, segment: signature({ exp: NOW_S - 1 }) }),
      'expires now': url({ path, segment: signature({ exp: NOW_S }) }),
      'past the maximum lifetime': url({ path, segment: signature({ exp: NOW_S + WEEK_S + 1 }) }),
      'minted for another org': url({ path, segment: signature({ org: 'globex' }) }),
      'minted for another token': url({ path, segment: signature({ token: OTHER_TOKEN }) }),
    }
    for (const [label, target] of Object.entries(cases))
      await refused(target, production(pageBucket()), `${path}: ${label}`)
  }
})

test('a missing, empty or non-hex view key fails closed for a correctly signed request', async () => {
  for (const key of [undefined, '', 'AB'.repeat(32), 'ab'.repeat(31), `${KEY}a`, 'zz'.repeat(32)]) {
    await refused(url(), production(pageBucket(), { UPLOADS_VIEW_KEY: key }), `key ${key}`)
  }
})

test('the signed path is 404 on another org, the apex, a deeper host, workers.dev or an empty domain', async () => {
  for (const [label, host, overrides] of [
    ['other org', `globex.${DOMAIN}`, {}],
    ['apex', DOMAIN, {}],
    ['two levels', `www.acme.${DOMAIN}`, {}],
    ['workers.dev', 'bossanova-user-uploads-production.example.workers.dev', {}],
    ['bad label', `-acme.${DOMAIN}`, {}],
    ['empty domain', `acme.${DOMAIN}`, { UPLOADS_DOMAIN: '' }],
    ['missing domain', `acme.${DOMAIN}`, { UPLOADS_DOMAIN: undefined }],
  ])
    await refused(url({ host }), production(pageBucket(), overrides), label)
  // A signature minted for another org reads only that org's prefix, never acme's object.
  const b = pageBucket()
  const response = await fetch(
    url({ host: `globex.${DOMAIN}`, segment: signature({ org: 'globex' }) }),
    production(b),
  )
  assert.equal(response.status, 404)
  assert.deepEqual(b.gets, [`globex/${TOKEN}/index.html`])
})

test('allow-listed extensions get their table type whatever the stored metadata says; others are 404 unread', async () => {
  const entries = {}
  for (const extension of Object.keys(TYPES)) entries[`acme/${TOKEN}/file.${extension}`] = 'x'
  entries[`acme/${TOKEN}/LOUD.HTML`] = 'x'
  const b = bucket(entries)
  for (const [extension, type] of Object.entries(TYPES)) {
    const response = await fetch(url({ path: `file.${extension}` }), production(b))
    assert.equal(response.status, 200, extension)
    assert.equal(response.headers.get('Content-Type'), type, extension)
    secure(response)
  }
  assert.equal(
    (await fetch(url({ path: 'LOUD.HTML' }), production(b))).headers.get('Content-Type'),
    TYPES.html,
  )
  for (const path of ['file.exe', 'file.mov', 'file.html.bak', 'README', '.html', 'media/clip'])
    await refused(url({ path }), production(bucket(entries)), path)
})

test('the Worker serves exactly the shared proof extension table @sessions.AC278201', () => {
  assert.equal(TABLE_COPIES[1], TABLE_COPIES[0], "the bossd copy of the table differs from bosso's")
  const table = JSON.parse(TABLE_COPIES[0])
  assert.deepEqual({ ...CONTENT_TYPES }, table.contentTypes)
  for (const [extension, type] of Object.entries(table.contentTypes))
    assert.equal(contentTypeFor(`media/clip.${extension}`), type, extension)
  for (const extension of table.daemonMedia)
    assert.ok(Object.hasOwn(table.contentTypes, extension), `daemon media ${extension} has no type`)
  assert.equal(contentTypeFor('screenshots/a.jpeg'), 'image/jpeg')
  assert.equal(contentTypeFor('media/clip.webm'), 'video/webm')
  assert.equal(contentTypeFor('media/clip.mov'), null)
})

test('the Worker serves sealed proof objects as opaque bytes @sessions.AC278601', () => {
  for (const path of [
    'page.html.enc',
    'screenshots/a.png.enc',
    'manifest.json.enc',
    'media/clip.webm.enc',
  ])
    assert.equal(contentTypeFor(path), 'application/octet-stream', path)
  assert.equal(contentTypeFor('index.html'), TYPES.html)
  assert.equal(contentTypeFor('proof-shim.js'), TYPES.js)
})

test('only a stored sealed object is readable by the opaque-origin review frame, never with credentials', async () => {
  const env = production(
    bucket({
      [`acme/${TOKEN}/page.html.enc`]: 'ciphertext',
      [`acme/${TOKEN}/index.html`]: '<html>proof</html>',
      [`acme/${TOKEN}/player.js`]: 'play()',
    }),
  )
  const origin = { headers: { Origin: 'null' } }
  for (const init of [origin, { headers: { Origin: 'null', 'If-None-Match': '"etag"' } }]) {
    const response = await fetch(url({ path: 'page.html.enc' }), env, init)
    assert.equal(response.headers.get('Access-Control-Allow-Origin'), '*', String(response.status))
    assert.equal(response.headers.get('Access-Control-Allow-Credentials'), null)
    secure(response)
  }
  for (const [target, label] of [
    [url({ path: 'index.html' }), 'plain page'],
    [url({ path: 'player.js' }), 'plain script'],
    [url({ path: 'missing.png.enc' }), 'absent sealed object'],
    [url({ path: 'page.html.enc', segment: signature({ token: OTHER_TOKEN }) }), 'bad signature'],
  ]) {
    const response = await fetch(target, env, origin)
    assert.equal(response.headers.get('Access-Control-Allow-Origin'), null, label)
  }
})

test('every status carries the security headers and never a Set-Cookie', async () => {
  const b = pageBucket()
  const env = production(b)
  const statuses = []
  for (const [target, init] of [
    [url(), {}],
    [url(), { headers: { 'If-None-Match': HTML_ETAG } }],
    [url({ path: 'missing.html' }), {}],
    [url(), { method: 'POST' }],
    [url(), { headers: { 'If-Match': '"other"' } }],
  ]) {
    const response = await fetch(target, env, init)
    statuses.push(response.status)
    secure(response)
  }
  assert.deepEqual(statuses, [200, 304, 404, 405, 412])
  const broken = production({
    gets: [],
    async get() {
      throw new Error('R2 down')
    },
  })
  const response = await fetch(url(), broken)
  assert.equal(response.status, 500)
  secure(response)
})

test('frame-ancestors lists exactly the configured https origins and fails closed otherwise', async () => {
  assert.equal(contentSecurityPolicy(PRODUCTION_ANCESTORS), PRODUCTION_CSP)
  assert.equal(contentSecurityPolicy(STAGING_ANCESTORS), `${CSP_PREFIX}${STAGING_ANCESTORS}`)
  for (const value of [
    undefined,
    '',
    '   ',
    'https://app.bossanova.dev http://evil.example',
    "'self'",
  ])
    assert.equal(contentSecurityPolicy(value), `${CSP_PREFIX}'none'`, String(value))
  const response = await fetch(url(), production(pageBucket(), { FRAME_ANCESTORS: '' }))
  assert.equal(response.status, 200)
  assert.equal(response.headers.get('Content-Security-Policy'), `${CSP_PREFIX}'none'`)
})

test('@sessions.AC278801 the CSP widens only what the proof reader needs', () => {
  const directives = Object.fromEntries(
    contentSecurityPolicy(PRODUCTION_ANCESTORS)
      .split('; ')
      .map((directive) => {
        const [name, ...sources] = directive.split(' ')
        return [name, sources]
      }),
  )
  assert.deepEqual(directives['connect-src'], ["'self'"])
  assert.deepEqual(directives['img-src'], ["'self'", 'data:', 'blob:'])
  assert.deepEqual(directives['media-src'], ["'self'", 'blob:'])
  assert.deepEqual(directives['script-src'], ["'self'"])
  assert.deepEqual(directives['default-src'], ["'self'"])
  assert.deepEqual(directives['worker-src'], ["'none'"])
  assert.deepEqual(directives['form-action'], ["'none'"])
  assert.deepEqual(directives['base-uri'], ["'none'"])
  assert.deepEqual(directives['frame-ancestors'], PRODUCTION_ANCESTORS.split(' '))
  assert.equal(directives['script-src-elem'], undefined)
  assert.equal(directives['script-src-attr'], undefined)
})

test('signed ranges, HEAD and conditional reads use R2 native handling', async () => {
  const key = `acme/${TOKEN}/media/clip.mp4`
  const b = bucket({ [key]: '0123456789abcdefghij' })
  const env = production(b)
  const target = url({ path: 'media/clip.mp4' })
  let response = await fetch(target, env, { headers: { Range: 'bytes=0-9' } })
  assert.equal(response.status, 206)
  assert.equal(response.headers.get('Content-Range'), 'bytes 0-9/20')
  assert.equal(response.headers.get('Content-Length'), '10')
  assert.equal(await response.text(), '0123456789')
  secure(response)
  response = await fetch(target, env, { method: 'HEAD' })
  assert.equal(response.status, 200)
  assert.equal(response.headers.get('Content-Length'), '20')
  assert.equal(response.headers.get('Content-Type'), TYPES.mp4)
  assert.equal(await response.text(), '')
  response = await fetch(target, env, { headers: { 'If-None-Match': '"etag"' } })
  assert.equal(response.status, 304)
  assert.equal(response.headers.get('ETag'), '"etag"')
  response = await fetch(target, env, { headers: { 'If-Match': '"other"' } })
  assert.equal(response.status, 412)
  assert.deepEqual(b.lists, [])
})

test('unsafe paths are 404, other methods are 405, and nothing lists the bucket', async () => {
  for (const [label, target] of [
    ['encoded traversal', url({ path: '%2e%2e/index.html' })],
    ['encoded traversal into another page', url({ path: `%2e%2e%2f${OTHER_TOKEN}%2findex.html` })],
    ['empty segment', url({ path: 'media//clip.mp4' })],
    ['trailing directory', url({ path: 'media/' })],
    ['encoded slash', url({ path: 'media%2fclip.mp4' })],
    ['backslash', url({ path: 'media%5cclip.mp4' })],
    ['undecodable', url({ path: '%zz.html' })],
    ['short token', url({ token: 'short' })],
    ['token with a dot', url({ token: `${TOKEN}.x` })],
    ['no trailing slash', `https://acme.${DOMAIN}/${signature()}/${TOKEN}`],
  ])
    await refused(target, production(pageBucket()), label)
  const b = pageBucket()
  for (const method of ['POST', 'PUT', 'DELETE', 'PATCH']) {
    const response = await fetch(url(), production(b), { method })
    assert.equal(response.status, 405, method)
    assert.equal(response.headers.get('Allow'), 'GET, HEAD')
    secure(response)
  }
  assert.deepEqual(b.gets, [])
  assert.deepEqual(b.lists, [])
})

test('the sweep deletes old objects in every prefix and follows cursors', async () => {
  const old = new Date(NOW - 91 * 86400000)
  const recent = new Date(NOW - 89 * 86400000)
  const b = bucket()
  b.list = async function (options) {
    this.lists.push(options)
    return options.cursor
      ? { objects: [{ key: 'globex/t/old.html', uploaded: old }], truncated: false }
      : {
          objects: [
            { key: 'acme/t/old.html', uploaded: old },
            { key: 'acme/t/new.html', uploaded: recent },
            { key: 'plans/history.html', uploaded: old },
          ],
          truncated: true,
          cursor: 'next',
        }
  }
  await worker.scheduled({ scheduledTime: NOW }, production(b))
  assert.deepEqual(b.deleted, ['acme/t/old.html', 'plans/history.html', 'globex/t/old.html'])
  assert.deepEqual(
    b.lists.map((options) => options.cursor),
    [undefined, 'next'],
  )
})

test('an invalid retention deletes nothing and a sweep stops at its page budget', async () => {
  for (const retention of [undefined, '', '0', '-1', '1.5', 'abc']) {
    const b = bucket()
    await worker.scheduled({ scheduledTime: NOW }, production(b, { RETENTION_DAYS: retention }))
    assert.deepEqual(b.lists, [], String(retention))
    assert.deepEqual(b.deleted, [])
  }
  const b = bucket()
  b.list = async function (options) {
    this.lists.push(options)
    return {
      objects: [{ key: `k${this.lists.length}`, uploaded: new Date(0) }],
      truncated: true,
      cursor: String(this.lists.length),
    }
  }
  await worker.scheduled({ scheduledTime: NOW }, production(b))
  assert.equal(b.lists.length, 100)
  assert.equal(b.deleted.length, 100)
})

test('staging serves <org>-staging hosts with its own key and frame origin; each env refuses the other', async () => {
  const stagingSignature = signature({ key: STAGING_KEY })
  const stagingHost = `acme-staging.${DOMAIN}`

  const b = pageBucket()
  const response = await fetch(url({ host: stagingHost, segment: stagingSignature }), staging(b))
  assert.equal(response.status, 200)
  assert.equal(await response.text(), `<html>proof</html>${PROOF_QUOTE_TAG}`)
  secure(response, `${CSP_PREFIX}https://app-staging.bossanova.dev`)
  assert.deepEqual(b.gets, [`acme/${TOKEN}/index.html`])

  for (const [label, target, env] of [
    ['production refuses a staging host', url({ host: stagingHost }), production(pageBucket())],
    [
      'production refuses a staging host signed over its full label',
      url({ host: stagingHost, segment: signature({ org: 'acme-staging' }) }),
      production(pageBucket()),
    ],
    [
      'staging refuses a production host',
      url({ segment: stagingSignature }),
      staging(pageBucket()),
    ],
    [
      'a production key does not open staging',
      url({ host: stagingHost, segment: signature() }),
      staging(pageBucket()),
    ],
  ])
    await refused(target, env, label)

  for (const value of [undefined, '', 'Production', 'dev'])
    await refused(url(), production(pageBucket(), { UPLOADS_ENV: value }), `UPLOADS_ENV ${value}`)

  for (const label of ['-staging', 'acme--staging', 'staging', '-acme-staging', 'acme-stagingx'])
    await refused(
      url({ host: `${label}.${DOMAIN}`, segment: stagingSignature }),
      staging(pageBucket()),
      `staging label ${label}`,
    )
})

test('a deleted object is 404 on the next request through the same signed URL, and no response is shared-cacheable', async () => {
  const entries = { [`acme/${TOKEN}/index.html`]: '<html>proof</html>' }
  const b = bucket(entries)
  const env = production(b)
  const target = url()
  const served = await fetch(target, env)
  assert.equal(served.status, 200)
  assert.match(served.headers.get('Cache-Control'), /^private, max-age=(\d+)$/)
  assert.ok(Number(/max-age=(\d+)/.exec(served.headers.get('Cache-Control'))[1]) <= 300)
  // bosso's proof page deleter removes the object from R2 (BOS-2603).
  delete entries[`acme/${TOKEN}/index.html`]
  const gone = await fetch(target, env)
  assert.equal(gone.status, 404)
  assert.match(gone.headers.get('Cache-Control'), /^private\b/)
  assert.deepEqual(b.gets, [`acme/${TOKEN}/index.html`, `acme/${TOKEN}/index.html`])
})

// bosso's signer (services/bosso/internal/proofview) reproduces the same file, so a drift from the
// contract on either side fails both suites.
const VECTORS = JSON.parse(
  readFileSync(
    new URL(
      '../../services/bosso/internal/proofview/testdata/view-signature-vectors.json',
      import.meta.url,
    ),
    'utf8',
  ),
)

test('the shared view-signature vectors open their page and the tampered ones are 404', async () => {
  assert.ok(VECTORS.valid.length > 0 && VECTORS.refused.length > 0)
  const vectorBucket = () =>
    bucket(
      Object.fromEntries(
        [...VECTORS.valid, ...VECTORS.refused].map((v) => [
          `${v.label}/${v.token}/index.html`,
          'page',
        ]),
      ),
    )
  const at = (v, env) =>
    handleRequest(new Request(`https://${v.label}.${DOMAIN}/${v.segment}/${v.token}/`), env, {
      HTMLRewriter,
      now: v.now * 1000,
    })
  for (const v of VECTORS.valid) {
    const response = await at(v, production(vectorBucket(), { UPLOADS_VIEW_KEY: VECTORS.key }))
    assert.equal(response.status, 200, v.name)
    assert.equal(await response.text(), `page${PROOF_QUOTE_TAG}`, v.name)
  }
  for (const v of VECTORS.refused) {
    const env = production(vectorBucket(), { UPLOADS_VIEW_KEY: VECTORS.key })
    const response = await at(v, env)
    assert.equal(response.status, 404, v.name)
    assert.deepEqual(env.UPLOADS_BUCKET.gets, [], `${v.name}: no R2 read`)
  }
})

test('the shared host vectors map back to their org label in their environment and fail in the other @sessions.AC267401', () => {
  assert.ok(Array.isArray(VECTORS.hosts) && VECTORS.hosts.length > 0, 'hosts section must exist')
  const seenEnvironments = new Set()
  for (const v of VECTORS.hosts) {
    seenEnvironments.add(v.environment)
    assert.equal(orgLabelFor(v.host, v.domain, v.environment), v.label, v.name)
    const other = v.environment === 'staging' ? 'production' : 'staging'
    assert.equal(orgLabelFor(v.host, v.domain, other), null, `${v.name}: refused in ${other}`)
  }
  assert.ok(seenEnvironments.has('production') && seenEnvironments.has('staging'))
})

test('HTML without the helper gets one injected tag at the real body end or document end @sessions.AC279101', async () => {
  const pages = {
    [`acme/${TOKEN}/basic.html`]: '<!doctype html><html><body><p>hello</p></body></html>',
    [`acme/${TOKEN}/script.html`]:
      '<html><body><script>const s = "</body>"</script><p>ok</p></body></html>',
    [`acme/${TOKEN}/textarea.html`]:
      '<html><body><textarea></body></textarea><p>ok</p></body></html>',
    [`acme/${TOKEN}/comment.html`]: '<html><body><!-- </body> --><p>ok</p></body></html>',
    [`acme/${TOKEN}/template.html`]:
      '<html><body><template><body>fake</body></template><p>ok</p></body></html>',
    [`acme/${TOKEN}/template-stray.html`]:
      '<html><body><template></body></template><p>ok</p></body></html>',
    [`acme/${TOKEN}/nobody.html`]: '<!doctype html><html><p>fragment</p></html>',
  }
  const env = production(bucket(pages))

  for (const [path, expected] of [
    ['basic.html', `<!doctype html><html><body><p>hello</p>${PROOF_QUOTE_TAG}</body></html>`],
    [
      'script.html',
      `<html><body><script>const s = "</body>"</script><p>ok</p>${PROOF_QUOTE_TAG}</body></html>`,
    ],
    [
      'textarea.html',
      `<html><body><textarea></body></textarea><p>ok</p>${PROOF_QUOTE_TAG}</body></html>`,
    ],
    ['comment.html', `<html><body><!-- </body> --><p>ok</p>${PROOF_QUOTE_TAG}</body></html>`],
    [
      'template.html',
      `<html><body><template><body>fake</body></template><p>ok</p>${PROOF_QUOTE_TAG}</body></html>`,
    ],
    ['nobody.html', `<!doctype html><html><p>fragment</p></html>${PROOF_QUOTE_TAG}`],
  ]) {
    const response = await fetch(url({ path }), env)
    assert.equal(response.status, 200, path)
    const body = await response.text()
    assert.equal(body, expected, path)
    assert.equal(body.split(PROOF_QUOTE_TAG).length - 1, 1, `${path}: exactly one tag`)
  }

  const strayResponse = await fetch(url({ path: 'template-stray.html' }), env)
  assert.equal(strayResponse.status, 200)
  const strayBody = await strayResponse.text()
  assert.equal(strayBody.split(PROOF_QUOTE_TAG).length - 1, 1, 'template-stray: exactly one tag')
  assert.ok(
    strayBody.indexOf(PROOF_QUOTE_TAG) > strayBody.indexOf('</template>'),
    'template-stray: injected outside <template>',
  )
})

test('HTML that already carries a [data-proof-quote] element is served unchanged @sessions.AC279102', async () => {
  const cases = {
    [`acme/${TOKEN}/script-tag.html`]:
      '<html><head><script src="/_boss/proof-quote.v1.js" defer data-proof-quote></script></head><body>hi</body></html>',
    [`acme/${TOKEN}/root-attr.html`]: '<html data-proof-quote="1"><body>hi</body></html>',
    [`acme/${TOKEN}/mark.html`]: '<html><body><mark data-proof-quote>quoted</mark></body></html>',
  }
  const env = production(bucket(cases))
  for (const [key, original] of Object.entries(cases)) {
    const path = key.split('/').pop()
    const response = await fetch(url({ path }), env)
    assert.equal(response.status, 200, path)
    assert.equal(await response.text(), original, path)
  }
})

test('non-HTML objects (SVG, JSON, JS) are served byte for byte with R2 ETag and native Range @sessions.AC279103', async () => {
  const entries = {
    [`acme/${TOKEN}/diagram.svg`]:
      '<svg xmlns="http://www.w3.org/2000/svg"><text></body></text></svg>',
    [`acme/${TOKEN}/data.json`]: '{"html":"</body>"}',
    [`acme/${TOKEN}/app.js`]: 'console.log("</body>")',
  }
  const b = bucket(entries)
  const env = production(b)

  for (const [path, type] of [
    ['diagram.svg', TYPES.svg],
    ['data.json', TYPES.json],
    ['app.js', TYPES.js],
  ]) {
    const original = entries[`acme/${TOKEN}/${path}`]
    const full = await fetch(url({ path }), env)
    assert.equal(full.status, 200, path)
    assert.equal(full.headers.get('Content-Type'), type, path)
    assert.equal(full.headers.get('ETag'), '"etag"', path)
    assert.equal(full.headers.get('Accept-Ranges'), 'bytes', path)
    assert.equal(full.headers.get('Content-Length'), String(Buffer.byteLength(original)), path)
    assert.equal(await full.text(), original, path)

    const partial = await fetch(url({ path }), env, { headers: { Range: 'bytes=0-4' } })
    assert.equal(partial.status, 206, `${path}: range status`)
    assert.equal(
      partial.headers.get('Content-Range'),
      `bytes 0-4/${Buffer.byteLength(original)}`,
      path,
    )
    assert.equal(partial.headers.get('Content-Length'), '5', path)
    assert.equal(await partial.text(), original.slice(0, 5), `${path}: range body`)
  }
})

test('Range on HTML returns 200 with the whole injected page and never forwards Range to R2 @sessions.AC279103', async () => {
  const b = bucket({
    [`acme/${TOKEN}/index.html`]: '<html><body>0123456789abcdefghij</body></html>',
  })
  const env = production(b)
  const response = await fetch(url(), env, { headers: { Range: 'bytes=0-9' } })
  assert.equal(response.status, 200)
  assert.equal(response.headers.get('Content-Range'), null)
  assert.equal(response.headers.get('Accept-Ranges'), null)
  assert.equal(response.headers.get('Content-Length'), null)
  assert.equal(
    await response.text(),
    `<html><body>0123456789abcdefghij${PROOF_QUOTE_TAG}</body></html>`,
  )
  assert.equal(b.calls.length, 1)
  assert.equal(b.calls[0].hasRangeOption, false)
  assert.equal(b.calls[0].range, null)
})

test('rewritten HTML versions strong and weak ETags and enforces versioned preconditions @sessions.AC279103', async () => {
  const weakEtag = `W/"etag-pq${PROOF_QUOTE_VERSION}"`
  const b = bucket({
    [`acme/${TOKEN}/index.html`]: '<html><body>hello</body></html>',
    [`acme/${TOKEN}/weak.html`]: { body: '<html><body>weak</body></html>', etag: 'W/"etag"' },
  })
  const env = production(b)

  const fresh = await fetch(url(), env)
  assert.equal(fresh.status, 200)
  assert.equal(fresh.headers.get('ETag'), HTML_ETAG)
  assert.equal(await fresh.text(), `<html><body>hello${PROOF_QUOTE_TAG}</body></html>`)

  const weakFresh = await fetch(url({ path: 'weak.html' }), env)
  assert.equal(weakFresh.status, 200)
  assert.equal(weakFresh.headers.get('ETag'), weakEtag)
  assert.equal(await weakFresh.text(), `<html><body>weak${PROOF_QUOTE_TAG}</body></html>`)

  const hit = await fetch(url(), env, { headers: { 'If-None-Match': HTML_ETAG } })
  assert.equal(hit.status, 304)
  assert.equal(hit.headers.get('ETag'), HTML_ETAG)
  assert.equal(hit.headers.get('Accept-Ranges'), null)
  assert.equal(hit.headers.get('Content-Length'), null)
  assert.equal(await hit.text(), '')

  const weakHit = await fetch(url({ path: 'weak.html' }), env, {
    headers: { 'If-None-Match': weakEtag },
  })
  assert.equal(weakHit.status, 304)
  assert.equal(weakHit.headers.get('ETag'), weakEtag)

  for (const stale of ['"etag"', '"etag-pq000000000000"']) {
    const miss = await fetch(url(), env, { headers: { 'If-None-Match': stale } })
    assert.equal(miss.status, 200, `If-None-Match ${stale}`)
    assert.equal(miss.headers.get('ETag'), HTML_ETAG, `If-None-Match ${stale}`)
    assert.equal(await miss.text(), `<html><body>hello${PROOF_QUOTE_TAG}</body></html>`)
  }

  const mismatch = await fetch(url(), env, { headers: { 'If-Match': '"etag"' } })
  assert.equal(mismatch.status, 412)
  assert.equal(mismatch.headers.get('ETag'), HTML_ETAG)

  const matched = await fetch(url(), env, { headers: { 'If-Match': HTML_ETAG } })
  assert.equal(matched.status, 200)
  assert.equal(matched.headers.get('ETag'), HTML_ETAG)
  assert.equal(await matched.text(), `<html><body>hello${PROOF_QUOTE_TAG}</body></html>`)

  const ims = await fetch(url(), env, {
    headers: { 'If-Modified-Since': new Date(NOW + 60_000).toUTCString() },
  })
  assert.equal(ims.status, 200)
  assert.equal(await ims.text(), `<html><body>hello${PROOF_QUOTE_TAG}</body></html>`)
  assert.equal(b.calls.at(-1).onlyIf['if-modified-since'], undefined)

  const ius = await fetch(url(), env, {
    headers: { 'If-Unmodified-Since': new Date(NOW - 60_000).toUTCString() },
  })
  assert.equal(ius.status, 200)
  assert.equal(await ius.text(), `<html><body>hello${PROOF_QUOTE_TAG}</body></html>`)
  assert.equal(b.calls.at(-1).onlyIf['if-unmodified-since'], undefined)
})

test('proof-quote helper route serves the embedded script with security headers and zero R2 reads', async () => {
  const b = pageBucket()
  const env = production(b)
  const route = `https://acme.${DOMAIN}${PROOF_QUOTE_PATH}`

  const getRes = await fetch(route, env)
  assert.equal(getRes.status, 200)
  assert.equal(getRes.headers.get('Content-Type'), TYPES.js)
  assert.equal(getRes.headers.get('ETag'), `"pq-${PROOF_QUOTE_VERSION}"`)
  assert.equal(await getRes.text(), PROOF_QUOTE_SCRIPT)
  secure(getRes)

  const headRes = await fetch(route, env, { method: 'HEAD' })
  assert.equal(headRes.status, 200)
  assert.equal(headRes.headers.get('Content-Type'), TYPES.js)
  assert.equal(headRes.headers.get('ETag'), `"pq-${PROOF_QUOTE_VERSION}"`)
  assert.equal(await headRes.text(), '')
  secure(headRes)

  const postRes = await fetch(route, env, { method: 'POST' })
  assert.equal(postRes.status, 405)
  assert.equal(postRes.headers.get('Allow'), 'GET, HEAD')
  secure(postRes)

  assert.deepEqual(b.gets, [])

  for (const [label, target, targetEnv] of [
    ['apex', `https://${DOMAIN}${PROOF_QUOTE_PATH}`, production(pageBucket())],
    ['two levels', `https://www.acme.${DOMAIN}${PROOF_QUOTE_PATH}`, production(pageBucket())],
    [
      'staging host on production',
      `https://acme-staging.${DOMAIN}${PROOF_QUOTE_PATH}`,
      production(pageBucket()),
    ],
    [
      'production host on staging',
      `https://acme.${DOMAIN}${PROOF_QUOTE_PATH}`,
      staging(pageBucket()),
    ],
  ])
    await refused(target, targetEnv, label)
})

test('HEAD on an HTML page returns 200 with empty body, no length or range headers, and versioned ETag', async () => {
  const env = production(pageBucket())
  const response = await fetch(url(), env, { method: 'HEAD' })
  assert.equal(response.status, 200)
  assert.equal(response.headers.get('Content-Type'), TYPES.html)
  assert.equal(response.headers.get('ETag'), HTML_ETAG)
  assert.equal(response.headers.get('Content-Length'), null)
  assert.equal(response.headers.get('Accept-Ranges'), null)
  assert.equal(await response.text(), '')
  secure(response)
})
