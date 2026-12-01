import assert from 'node:assert/strict'
import { before, beforeEach, test } from 'node:test'
import { webcrypto } from 'node:crypto'

import { HTMLRewriter } from './html-rewriter-adapter.mjs'
import * as published from '../../terraform/modules/proof-host/worker.mjs'
import worker, {
  GATE_SCRIPT,
  JWKS_REFETCH_COOLDOWN_MS,
  PROOF_QUOTE_PATH,
  PROOF_QUOTE_SCRIPT,
  PROOF_QUOTE_VERSION,
  gatePage,
  handleRequest,
  resetJwksCache,
  signinTarget,
} from '../../infra/modules/cf-proof-host/worker.mjs'

const PROOF_QUOTE_TAG = `<script src="${PROOF_QUOTE_PATH}" defer data-proof-quote></script>`
const HTML_ETAG = `"etag-pq${PROOF_QUOTE_VERSION}"`

const BASE = 'https://proof.bossanova.dev'
const sha = 'a'.repeat(40)
const prefix = `owner/repo/7/${sha}/`
const PAGE_FILE = `/${prefix}index.html`
const EMAIL = 'reviewer@example.com'
const CERTS = 'https://proof-team.cloudflareaccess.com/cdn-cgi/access/certs'
const CSP =
  "default-src 'none'; script-src 'self'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors https://app.bossanova.dev https://app-staging.bossanova.dev http://localhost:5151"
const encode = (value) => Buffer.from(JSON.stringify(value)).toString('base64url')
const signinFor = (path) => `${BASE}/_signin?next=${encodeURIComponent(path)}`

let pair, jwk
let jwksCalls = 0
let clock = Date.now()
const deps = {
  HTMLRewriter,
  fetchImpl: async (url) => {
    assert.equal(url, CERTS)
    jwksCalls++
    return Response.json({ keys: [jwk] })
  },
  now: () => clock,
}

before(async () => {
  pair = await webcrypto.subtle.generateKey(
    {
      name: 'RSASSA-PKCS1-v1_5',
      modulusLength: 2048,
      publicExponent: new Uint8Array([1, 0, 1]),
      hash: 'SHA-256',
    },
    true,
    ['sign', 'verify'],
  )
  jwk = {
    ...(await webcrypto.subtle.exportKey('jwk', pair.publicKey)),
    kid: 'test-key',
    alg: 'RS256',
  }
})
beforeEach(() => {
  resetJwksCache()
  jwksCalls = 0
  clock = Date.now()
})

async function token(claims = {}, header = {}) {
  const now = Math.floor(clock / 1000)
  const message = `${encode({ alg: 'RS256', kid: jwk.kid, ...header })}.${encode({ aud: ['proof-aud'], iss: 'https://proof-team.cloudflareaccess.com', exp: now + 300, email: EMAIL, ...claims })}`
  const signature = await webcrypto.subtle.sign(
    'RSASSA-PKCS1-v1_5',
    pair.privateKey,
    new TextEncoder().encode(message),
  )
  return `${message}.${Buffer.from(signature).toString('base64url')}`
}
function bucket(entries = {}) {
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
      const defaultType = key.toLowerCase().endsWith('.html') ? 'text/html' : 'video/mp4'
      const content = typeof entry === 'string' ? entry : entry.body
      const contentType =
        typeof entry === 'string' ? defaultType : (entry.contentType ?? defaultType)
      const httpEtag = typeof entry === 'string' ? '"etag"' : (entry.etag ?? '"etag"')
      const bytes = new TextEncoder().encode(content)
      const metadata = {
        size: bytes.length,
        httpEtag,
        uploaded: new Date(clock - 1000),
        writeHttpMetadata(headers) {
          headers.set('Content-Type', contentType)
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
        const offset = Number(match[1]),
          length = Number(match[2]) - offset + 1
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
function env(b = bucket()) {
  return {
    PROOF_BUCKET: b,
    ACCESS_AUD: 'proof-aud',
    ACCESS_TEAM_DOMAIN: 'proof-team.cloudflareaccess.com',
    ALLOWED_EMAILS: `someone@example.org, ${EMAIL.toUpperCase()}`,
    RETENTION_DAYS: '90',
  }
}
function request(path, { jwt, cookie, headers = {}, method = 'GET' } = {}) {
  return new Request(`${BASE}/${path.replace(/^\//, '')}`, {
    method,
    headers: {
      ...(jwt ? { 'Cf-Access-Jwt-Assertion': jwt } : {}),
      ...(cookie ? { Cookie: `CF_Authorization=${cookie}` } : {}),
      ...headers,
    },
  })
}
const call = (path, options, e = env()) => handleRequest(request(path, options), e, deps)
const framed = { 'Sec-Fetch-Dest': 'iframe' }
const tab = { 'Sec-Fetch-Dest': 'document' }

function secure(response, cache = 'private, no-store') {
  assert.equal(response.headers.get('X-Robots-Tag'), 'noindex, nofollow')
  assert.equal(response.headers.get('X-Content-Type-Options'), 'nosniff')
  assert.equal(response.headers.get('Referrer-Policy'), 'no-referrer')
  assert.equal(response.headers.get('Cache-Control'), cache)
  assert.equal(response.headers.get('Content-Security-Policy'), CSP)
}
async function assertGate(response, path) {
  assert.equal(response.status, 200)
  assert.equal(response.headers.get('Content-Type'), 'text/html; charset=utf-8')
  secure(response)
  const body = await response.text()
  assert.equal(body, gatePage(signinFor(path)))
  return body
}

test('a framed page read with no session gets the frameable gate and never reads R2', async () => {
  const b = bucket({ [`${prefix}index.html`]: '<html>proof</html>' })
  for (const path of [PAGE_FILE, `/${prefix}`]) {
    const body = await assertGate(await call(path, { headers: framed }, env(b)), path)
    assert.match(body, /<h1>Sign in to review this PR<\/h1>/)
    const links = [...body.matchAll(/<a\b[^>]*>/g)].map(([tag]) => tag)
    // The Sign in button, and the same sign-in as "the review page" for when no tab opens.
    assert.deepEqual(links, [
      `<a class="signin" href="${signinFor(path)}" target="_blank" rel="noopener noreferrer">`,
      `<a href="${signinFor(path)}" target="_blank" rel="noopener noreferrer">`,
    ])
    assert.deepEqual(
      [...body.matchAll(/<script\b[^>]*>/g)].map(([tag]) => tag),
      ['<script src="/_gate.js" defer>'],
    )
  }
  // A request with no Sec-Fetch-Dest (an older browser, curl) is treated as framed.
  await assertGate(await call(PAGE_FILE, {}, env(b)), PAGE_FILE)
  const head = await call(PAGE_FILE, { headers: framed, method: 'HEAD' }, env(b))
  assert.equal(head.status, 200)
  assert.equal(await head.text(), '')
  assert.deepEqual(b.gets, [])
})

test('the gate script is served unauthenticated as JavaScript the CSP admits', async () => {
  const response = await call('/_gate.js')
  assert.equal(response.status, 200)
  assert.equal(response.headers.get('Content-Type'), 'text/javascript; charset=utf-8')
  secure(response)
  assert.equal(await response.text(), GATE_SCRIPT)
})

test('the gate and its script match the published proof-host module', () => {
  const url = `${signinFor(PAGE_FILE)}&x="<'>`
  assert.equal(gatePage(url), published.gatePage(url))
  assert.equal(GATE_SCRIPT, published.GATE_SCRIPT)
})

test('a top-level tab with no session is redirected to /_signin with its path as next', async () => {
  const b = bucket()
  for (const path of [
    PAGE_FILE,
    `/${prefix}`,
    `/${prefix}video.mp4`,
    '/plans/bossanova/BOS-7/a.md',
  ]) {
    const response = await call(path, { headers: tab }, env(b))
    assert.equal(response.status, 302, path)
    assert.equal(response.headers.get('Location'), signinFor(path), path)
    secure(response)
  }
  assert.deepEqual(b.gets, [])
})

test('a signed-out asset or unreadable path is refused without reading R2', async () => {
  const b = bucket()
  for (const [path, headers] of [
    [`/${prefix}video.mp4`, framed],
    [`/${prefix}player.js`, {}],
    ['/plans/legacy.html', framed],
    ['/', tab],
    ['/a//b', tab],
    ['/_signinx', tab],
    ['/%zz', framed],
  ]) {
    const response = await call(path, { headers }, env(b))
    assert.equal(response.status, 403, path)
    secure(response)
  }
  assert.deepEqual(b.gets, [])
})

test('a valid Access JWT in the header or the cookie serves the page', async () => {
  const jwt = await token()
  const b = bucket({ [`${prefix}index.html`]: '<html>proof</html>' })
  for (const options of [{ jwt }, { cookie: jwt }]) {
    const response = await call(PAGE_FILE, { ...options, headers: framed }, env(b))
    assert.equal(response.status, 200)
    assert.equal(await response.text(), `<html>proof</html>${PROOF_QUOTE_TAG}`)
    assert.equal(response.headers.get('Content-Type'), 'text/html')
    secure(response, 'private, max-age=300')
  }
  const stale = await token({ exp: Math.floor(clock / 1000) - 1 })
  const mixed = await call(
    PAGE_FILE,
    { headers: { Cookie: `CF_AppSession=x; CF_Authorization=${stale}; CF_Authorization=${jwt}` } },
    env(b),
  )
  assert.equal(mixed.status, 200, 'a stale duplicate cookie does not hide a valid one')
})

test('a forged, expired or otherwise invalid JWT is treated as signed out', async () => {
  const good = await token()
  const badSignature =
    good.slice(0, good.lastIndexOf('.') + 1) + Buffer.alloc(256).toString('base64url')
  const now = Math.floor(clock / 1000)
  for (const jwt of [
    'invalid',
    badSignature,
    await token({}, { alg: 'HS256' }),
    await token({}, { kid: 'unknown' }),
    await token({ exp: now - 1 }),
    await token({ exp: undefined }),
    await token({ aud: ['other'] }),
    await token({ iss: 'https://other' }),
    await token({ nbf: now + 300 }),
    await token({ email: 'stranger@example.com' }),
    await token({ email: undefined }),
  ]) {
    const b = bucket({ [`${prefix}index.html`]: 'proof' })
    for (const options of [{ jwt }, { cookie: jwt }]) {
      await assertGate(await call(PAGE_FILE, { ...options, headers: framed }, env(b)), PAGE_FILE)
      const asset = await call(`/${prefix}video.mp4`, options, env(b))
      assert.equal(asset.status, 403)
    }
    assert.deepEqual(b.gets, [])
  }
  for (const binding of ['ACCESS_AUD', 'ACCESS_TEAM_DOMAIN', 'ALLOWED_EMAILS']) {
    const e = env(bucket({ [`${prefix}index.html`]: 'proof' }))
    e[binding] = ''
    await assertGate(await call(PAGE_FILE, { jwt: good, headers: framed }, e), PAGE_FILE)
    assert.deepEqual(e.PROOF_BUCKET.gets, [])
  }
})

test('unknown kids refetch the JWKS at most once per cooldown window', async () => {
  for (let i = 0; i < 5; i++) {
    const jwt = await token({}, { kid: `forged-${i}` })
    assert.equal((await call(`/${prefix}x`, { jwt })).status, 403)
  }
  assert.equal(jwksCalls, 1)
  clock += JWKS_REFETCH_COOLDOWN_MS
  assert.equal((await call(`/${prefix}x`, { jwt: await token({}, { kid: 'forged' }) })).status, 403)
  assert.equal(jwksCalls, 2)
})

test('/_signin sends an allowed login in the Access header on to next', async () => {
  const jwt = await token()
  for (const next of [PAGE_FILE, `/${prefix}`, '/plans/bossanova/BOS-7/a.md']) {
    const response = await call(`/_signin?next=${encodeURIComponent(next)}`, { jwt })
    assert.equal(response.status, 302, next)
    assert.equal(response.headers.get('Location'), `${BASE}${next}`)
    secure(response)
  }
  const bare = await call('/_signin', { jwt })
  assert.equal(bare.status, 200)
  assert.equal(await bare.text(), 'Signed in. You can close this tab.')
  for (const options of [{}, { cookie: jwt }, { jwt: await token({ email: 'x@example.com' }) }]) {
    const response = await call(`/_signin?next=${encodeURIComponent(PAGE_FILE)}`, options)
    assert.equal(response.status, 403)
    assert.equal(response.headers.get('Location'), null)
  }
})

test('/_signin never redirects off this host or to its own paths', async () => {
  const jwt = await token()
  for (const next of [
    '',
    'owner/repo/7/x',
    'https://evil.example/',
    `${BASE}${PAGE_FILE}`,
    'http://proof.bossanova.dev/x',
    '//evil.example/',
    '///evil.example/',
    '/\\evil.example/',
    '/\\/evil.example/',
    '/%2F%2Fevil.example/',
    '/%5Cevil.example/',
    '%2F%2Fevil.example',
    '/\t/evil.example/',
    '/\n/evil.example/',
    'javascript:alert(1)',
    `${PAGE_FILE}?x=1`,
    `${PAGE_FILE}#x`,
    `/${prefix}../../../`,
    `/${prefix}%2e%2e/`,
    '/owner/repo/7/./x',
    '/_signin',
    '/_gate.js',
    '/',
  ]) {
    const response = await call(`/_signin?next=${encodeURIComponent(next)}`, { jwt })
    assert.equal(response.status, 400, JSON.stringify(next))
    assert.equal(response.headers.get('Location'), null, JSON.stringify(next))
    assert.equal(signinTarget(next, `${BASE}/_signin`), null, JSON.stringify(next))
  }
  const doubleEncoded = await call(
    `/_signin?next=${encodeURIComponent(encodeURIComponent('//evil.example/'))}`,
    { jwt },
  )
  assert.equal(doubleEncoded.status, 400)
})

test('signed-in exact objects, HEAD, ranges and conditional reads keep their headers', async () => {
  const jwt = await token(),
    key = `${prefix}video.mp4`,
    b = bucket({ [key]: '0123456789abcdefghij' }),
    e = env(b)
  let response = await call(key, { jwt }, e)
  assert.equal(response.status, 200)
  assert.equal(await response.text(), '0123456789abcdefghij')
  assert.equal(response.headers.get('Content-Type'), 'video/mp4')
  secure(response, 'private, max-age=300')
  response = await call(key, { cookie: jwt, headers: { Range: 'bytes=0-9' } }, e)
  assert.equal(response.status, 206)
  assert.equal(response.headers.get('Content-Range'), 'bytes 0-9/20')
  assert.equal(await response.text(), '0123456789')
  secure(response, 'private, max-age=300')
  response = await call(key, { jwt, method: 'HEAD' }, e)
  assert.equal(response.status, 200)
  assert.equal(response.headers.get('Content-Length'), '20')
  assert.equal(await response.text(), '')
  for (const [headers, status] of [
    [{ 'If-None-Match': '"etag"' }, 304],
    [{ 'If-Match': '"other"' }, 412],
    [{ 'If-Match': '"etag"', 'If-None-Match': '"etag"' }, 304],
  ]) {
    response = await call(key, { jwt, headers }, e)
    assert.equal(response.status, status)
    secure(response, 'private, max-age=300')
  }
  assert.deepEqual(b.lists, [])
})

test('only full proof prefixes map to index.html; unsafe keys and directories never list', async () => {
  const jwt = await token(),
    b = bucket({ [`${prefix}index.html`]: '<html>proof</html>', 'plans/legacy.html': 'plan' }),
    e = env(b)
  let response = await call(prefix, { jwt }, e)
  assert.equal(response.status, 200)
  assert.equal(response.headers.get('Content-Type'), 'text/html')
  for (const path of [
    '',
    'owner/',
    'owner/repo/',
    'owner/repo/7/',
    'a/%2e%2e%2fb',
    'a//b',
    'a/%5cb',
    '%zz',
    'missing',
  ]) {
    response = await call(path, { jwt }, e)
    assert.equal(response.status, 404, path)
    secure(response, 'private, max-age=300')
  }
  assert.equal((await call('plans/legacy.html', { jwt }, e)).status, 200)
  response = await call(prefix, { jwt, method: 'POST' }, e)
  assert.equal(response.status, 405)
  secure(response)
  assert.deepEqual(b.lists, [])
})

test('a bucket error answers 500 with the security headers', async () => {
  const b = bucket()
  b.get = async () => {
    throw new Error('r2 down')
  }
  const response = await call(PAGE_FILE, { jwt: await token() }, env(b))
  assert.equal(response.status, 500)
  secure(response)
})

test('the default export serves through handleRequest', async () => {
  const response = await worker.fetch(request('/_gate.js'), env())
  assert.equal(response.status, 200)
  assert.equal(await response.text(), GATE_SCRIPT)
})

test('daily sweep follows cursors, deletes old evidence, and exempts plans and recent objects', async () => {
  const now = Date.now(),
    old = new Date(now - 91 * 86400000),
    recent = new Date(now - 89 * 86400000),
    b = bucket()
  b.list = async function (options) {
    this.lists.push(options)
    return options.cursor
      ? { objects: [{ key: 'other/old', uploaded: old }], truncated: false }
      : {
          objects: [
            { key: 'evidence/old', uploaded: old },
            { key: 'evidence/new', uploaded: recent },
            { key: 'plans/history', uploaded: old },
          ],
          truncated: true,
          cursor: 'next',
        }
  }
  await worker.scheduled({ scheduledTime: now }, env(b))
  assert.deepEqual(b.deleted, ['evidence/old', 'other/old'])
  assert.equal(b.lists[1].cursor, 'next')
})

test('invalid retention is fail safe and every sweep has a finite page budget', async () => {
  for (const retention of [undefined, '0', 'abc', '1.5', '-1']) {
    const b = bucket()
    await worker.scheduled({ scheduledTime: Date.now() }, { ...env(b), RETENTION_DAYS: retention })
    assert.deepEqual(b.lists, [])
    assert.deepEqual(b.deleted, [])
  }
  const b = bucket()
  b.list = async function (options) {
    this.lists.push(options)
    return { objects: [], truncated: true, cursor: String(this.lists.length) }
  }
  await worker.scheduled({ scheduledTime: Date.now() }, env(b))
  assert.ok(b.lists.length > 0 && b.lists.length <= 100)
})

test('signed-in HTML without the helper gets one injected tag at the real body end or document end @sessions.AC279101', async () => {
  const jwt = await token()
  const pages = {
    [`${prefix}basic.html`]: {
      body: '<!doctype html><html><body><p>hello</p></body></html>',
      contentType: 'text/html; charset=utf-8',
    },
    [`${prefix}script.html`]:
      '<html><body><script>const s = "</body>"</script><p>ok</p></body></html>',
    [`${prefix}textarea.html`]: '<html><body><textarea></body></textarea><p>ok</p></body></html>',
    [`${prefix}comment.html`]: '<html><body><!-- </body> --><p>ok</p></body></html>',
    [`${prefix}template.html`]:
      '<html><body><template><body>fake</body></template><p>ok</p></body></html>',
    [`${prefix}template-stray.html`]:
      '<html><body><template></body></template><p>ok</p></body></html>',
    [`${prefix}nobody.html`]: '<!doctype html><html><p>fragment</p></html>',
  }
  const e = env(bucket(pages))

  for (const [name, expected] of [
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
    const response = await call(`/${prefix}${name}`, { jwt }, e)
    assert.equal(response.status, 200, name)
    const body = await response.text()
    assert.equal(body, expected, name)
    assert.equal(body.split(PROOF_QUOTE_TAG).length - 1, 1, `${name}: exactly one tag`)
    secure(response, 'private, max-age=300')
  }

  const strayResponse = await call(`/${prefix}template-stray.html`, { jwt }, e)
  assert.equal(strayResponse.status, 200)
  const strayBody = await strayResponse.text()
  assert.equal(strayBody.split(PROOF_QUOTE_TAG).length - 1, 1, 'template-stray: exactly one tag')
  assert.ok(
    strayBody.indexOf(PROOF_QUOTE_TAG) > strayBody.indexOf('</template>'),
    'template-stray: injected outside <template>',
  )
})

test('signed-in HTML that already carries a [data-proof-quote] element is served unchanged @sessions.AC279102', async () => {
  const jwt = await token()
  const cases = {
    [`${prefix}script-tag.html`]:
      '<html><head><script src="/_boss/proof-quote.v1.js" defer data-proof-quote></script></head><body>hi</body></html>',
    [`${prefix}root-attr.html`]: '<html data-proof-quote="1"><body>hi</body></html>',
    [`${prefix}mark.html`]: '<html><body><mark data-proof-quote>quoted</mark></body></html>',
  }
  const e = env(bucket(cases))
  for (const [key, original] of Object.entries(cases)) {
    const response = await call(`/${key}`, { jwt }, e)
    assert.equal(response.status, 200, key)
    assert.equal(await response.text(), original, key)
  }
})

test('non-HTML objects and non-HTML .html keys are served byte for byte with R2 ETag @sessions.AC279103', async () => {
  const jwt = await token()
  const entries = {
    [`${prefix}diagram.svg`]: {
      body: '<svg xmlns="http://www.w3.org/2000/svg"><text></body></text></svg>',
      contentType: 'image/svg+xml',
    },
    [`${prefix}data.json`]: {
      body: '{"html":"</body>"}',
      contentType: 'application/json',
    },
    [`${prefix}app.js`]: {
      body: 'console.log("</body>")',
      contentType: 'text/javascript; charset=utf-8',
    },
    [`${prefix}raw.html`]: {
      body: '<html><body>plain text</body></html>',
      contentType: 'text/plain',
    },
  }
  const b = bucket(entries)
  const e = env(b)

  for (const name of ['diagram.svg', 'data.json', 'app.js']) {
    const entry = entries[`${prefix}${name}`]
    const full = await call(`/${prefix}${name}`, { jwt }, e)
    assert.equal(full.status, 200, name)
    assert.equal(full.headers.get('Content-Type'), entry.contentType, name)
    assert.equal(full.headers.get('ETag'), '"etag"', name)
    assert.equal(full.headers.get('Accept-Ranges'), 'bytes', name)
    assert.equal(full.headers.get('Content-Length'), String(Buffer.byteLength(entry.body)), name)
    assert.equal(await full.text(), entry.body, name)

    const partial = await call(`/${prefix}${name}`, { jwt, headers: { Range: 'bytes=0-4' } }, e)
    assert.equal(partial.status, 206, `${name}: range status`)
    assert.equal(
      partial.headers.get('Content-Range'),
      `bytes 0-4/${Buffer.byteLength(entry.body)}`,
      name,
    )
    assert.equal(partial.headers.get('Content-Length'), '5', name)
    assert.equal(await partial.text(), entry.body.slice(0, 5), `${name}: range body`)
  }

  const plainHtml = entries[`${prefix}raw.html`]
  const plainRes = await call(`/${prefix}raw.html`, { jwt, headers: { Range: 'bytes=0-9' } }, e)
  assert.equal(plainRes.status, 200)
  assert.equal(plainRes.headers.get('Content-Type'), 'text/plain')
  assert.equal(plainRes.headers.get('ETag'), '"etag"')
  assert.equal(plainRes.headers.get('Content-Range'), null)
  assert.equal(plainRes.headers.get('Content-Length'), String(Buffer.byteLength(plainHtml.body)))
  assert.equal(await plainRes.text(), plainHtml.body)
})

test('Range on HTML returns 200 with the whole injected page and never forwards Range to R2 @sessions.AC279103', async () => {
  const jwt = await token()
  const b = bucket({
    [`${prefix}index.html`]: '<html><body>0123456789abcdefghij</body></html>',
  })
  const response = await call(PAGE_FILE, { jwt, headers: { Range: 'bytes=0-9' } }, env(b))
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
  const jwt = await token()
  const weakEtag = `W/"etag-pq${PROOF_QUOTE_VERSION}"`
  const b = bucket({
    [`${prefix}index.html`]: '<html><body>hello</body></html>',
    [`${prefix}weak.html`]: { body: '<html><body>weak</body></html>', etag: 'W/"etag"' },
  })
  const e = env(b)

  const fresh = await call(PAGE_FILE, { jwt }, e)
  assert.equal(fresh.status, 200)
  assert.equal(fresh.headers.get('ETag'), HTML_ETAG)
  assert.equal(await fresh.text(), `<html><body>hello${PROOF_QUOTE_TAG}</body></html>`)

  const weakFresh = await call(`/${prefix}weak.html`, { jwt }, e)
  assert.equal(weakFresh.status, 200)
  assert.equal(weakFresh.headers.get('ETag'), weakEtag)
  assert.equal(await weakFresh.text(), `<html><body>weak${PROOF_QUOTE_TAG}</body></html>`)

  const hit = await call(PAGE_FILE, { jwt, headers: { 'If-None-Match': HTML_ETAG } }, e)
  assert.equal(hit.status, 304)
  assert.equal(hit.headers.get('ETag'), HTML_ETAG)
  assert.equal(hit.headers.get('Accept-Ranges'), null)
  assert.equal(hit.headers.get('Content-Length'), null)
  assert.equal(await hit.text(), '')
  secure(hit, 'private, max-age=300')

  const weakHit = await call(
    `/${prefix}weak.html`,
    { jwt, headers: { 'If-None-Match': weakEtag } },
    e,
  )
  assert.equal(weakHit.status, 304)
  assert.equal(weakHit.headers.get('ETag'), weakEtag)

  for (const stale of ['"etag"', '"etag-pq000000000000"']) {
    const miss = await call(PAGE_FILE, { jwt, headers: { 'If-None-Match': stale } }, e)
    assert.equal(miss.status, 200, `If-None-Match ${stale}`)
    assert.equal(miss.headers.get('ETag'), HTML_ETAG, `If-None-Match ${stale}`)
    assert.equal(await miss.text(), `<html><body>hello${PROOF_QUOTE_TAG}</body></html>`)
  }

  const mismatch = await call(PAGE_FILE, { jwt, headers: { 'If-Match': '"etag"' } }, e)
  assert.equal(mismatch.status, 412)
  assert.equal(mismatch.headers.get('ETag'), HTML_ETAG)

  const matched = await call(PAGE_FILE, { jwt, headers: { 'If-Match': HTML_ETAG } }, e)
  assert.equal(matched.status, 200)
  assert.equal(matched.headers.get('ETag'), HTML_ETAG)
  assert.equal(await matched.text(), `<html><body>hello${PROOF_QUOTE_TAG}</body></html>`)

  const ims = await call(
    PAGE_FILE,
    { jwt, headers: { 'If-Modified-Since': new Date(clock + 60_000).toUTCString() } },
    e,
  )
  assert.equal(ims.status, 200)
  assert.equal(await ims.text(), `<html><body>hello${PROOF_QUOTE_TAG}</body></html>`)
  assert.equal(b.calls.at(-1).onlyIf['if-modified-since'], undefined)

  const ius = await call(
    PAGE_FILE,
    { jwt, headers: { 'If-Unmodified-Since': new Date(clock - 60_000).toUTCString() } },
    e,
  )
  assert.equal(ius.status, 200)
  assert.equal(await ius.text(), `<html><body>hello${PROOF_QUOTE_TAG}</body></html>`)
  assert.equal(b.calls.at(-1).onlyIf['if-unmodified-since'], undefined)
})

test('conditional headers on a non-HTML .html key evaluate against R2 unversioned ETag and timestamps', async () => {
  const jwt = await token()
  const body = '<html><body>plain text</body></html>'
  const b = bucket({
    [`${prefix}raw.html`]: { body, contentType: 'text/plain' },
  })
  const e = env(b)

  for (const [label, headers] of [
    ['If-Match unversioned', { 'If-Match': '"etag"' }],
    ['If-None-Match versioned', { 'If-None-Match': HTML_ETAG }],
    ['If-Modified-Since past', { 'If-Modified-Since': new Date(clock - 60_000).toUTCString() }],
    [
      'If-Unmodified-Since future',
      { 'If-Unmodified-Since': new Date(clock + 60_000).toUTCString() },
    ],
    ['If-Match with Range stays whole', { 'If-Match': '"etag"', Range: 'bytes=0-9' }],
  ]) {
    const res = await call(`/${prefix}raw.html`, { jwt, headers }, e)
    assert.equal(res.status, 200, label)
    assert.equal(res.headers.get('Content-Type'), 'text/plain', label)
    assert.equal(res.headers.get('ETag'), '"etag"', label)
    assert.equal(res.headers.get('Content-Range'), null, label)
    assert.equal(res.headers.get('Content-Length'), String(Buffer.byteLength(body)), label)
    assert.equal(await res.text(), body, label)
    secure(res, 'private, max-age=300')
  }

  for (const [label, headers, status] of [
    ['If-None-Match unversioned', { 'If-None-Match': '"etag"' }, 304],
    ['If-Match versioned', { 'If-Match': HTML_ETAG }, 412],
    ['If-Match other', { 'If-Match': '"other"' }, 412],
    [
      'If-Match and If-None-Match unversioned',
      { 'If-Match': '"etag"', 'If-None-Match': '"etag"' },
      304,
    ],
    [
      'If-Modified-Since future',
      { 'If-Modified-Since': new Date(clock + 60_000).toUTCString() },
      304,
    ],
    [
      'If-Unmodified-Since past',
      { 'If-Unmodified-Since': new Date(clock - 60_000).toUTCString() },
      412,
    ],
  ]) {
    const res = await call(`/${prefix}raw.html`, { jwt, headers }, e)
    assert.equal(res.status, status, label)
    assert.equal(res.headers.get('ETag'), '"etag"', label)
    assert.equal(await res.text(), '', label)
    secure(res, 'private, max-age=300')
  }
})

test('proof-quote helper route is served unauthenticated before JWT checks with zero R2 reads', async () => {
  const b = bucket({ [`${prefix}index.html`]: '<html>proof</html>' })
  const e = env(b)

  const getRes = await call(PROOF_QUOTE_PATH, {}, e)
  assert.equal(getRes.status, 200)
  assert.equal(getRes.headers.get('Content-Type'), 'text/javascript; charset=utf-8')
  assert.equal(getRes.headers.get('ETag'), `"pq-${PROOF_QUOTE_VERSION}"`)
  assert.equal(await getRes.text(), PROOF_QUOTE_SCRIPT)
  secure(getRes)

  const headRes = await call(PROOF_QUOTE_PATH, { method: 'HEAD' }, e)
  assert.equal(headRes.status, 200)
  assert.equal(headRes.headers.get('Content-Type'), 'text/javascript; charset=utf-8')
  assert.equal(headRes.headers.get('ETag'), `"pq-${PROOF_QUOTE_VERSION}"`)
  assert.equal(await headRes.text(), '')
  secure(headRes)

  const postRes = await call(PROOF_QUOTE_PATH, { method: 'POST' }, e)
  assert.equal(postRes.status, 405)
  assert.equal(postRes.headers.get('Allow'), 'GET, HEAD')
  secure(postRes)

  assert.deepEqual(b.gets, [])
  assert.equal(jwksCalls, 0)

  const jwt = await token()
  const signinRes = await call(`/_signin?next=${encodeURIComponent(PROOF_QUOTE_PATH)}`, { jwt }, e)
  assert.equal(signinRes.status, 400)
  assert.equal(signinRes.headers.get('Location'), null)
  assert.equal(signinTarget(PROOF_QUOTE_PATH, `${BASE}/_signin`), null)
})

test('HEAD on a signed-in HTML page returns 200 with empty body, no length or range headers, and versioned ETag', async () => {
  const jwt = await token()
  const b = bucket({ [`${prefix}index.html`]: '<html><body>proof</body></html>' })
  const response = await call(PAGE_FILE, { jwt, method: 'HEAD' }, env(b))
  assert.equal(response.status, 200)
  assert.equal(response.headers.get('Content-Type'), 'text/html')
  assert.equal(response.headers.get('ETag'), HTML_ETAG)
  assert.equal(response.headers.get('Content-Length'), null)
  assert.equal(response.headers.get('Accept-Ranges'), null)
  assert.equal(await response.text(), '')
  secure(response, 'private, max-age=300')
})
