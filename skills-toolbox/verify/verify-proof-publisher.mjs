// Who publishes a proof page, and how a page goes through the daemon's UploadEvidence.
//
// Publisher, first that applies, read only from the trusted base tree: its `proof-publish` hook;
// no page when its config is unreadable or sets `publishConfig.proof: false`; its configured
// Access PUT host; the daemon's own bucket when it sets a `publishConfig.proof` block; else the
// daemon's hosted proof host, which also takes the page whenever one of the others fails.
//
// Both daemon publishers send the whole page in one call when it fits, `index.html` last, because
// the hosted host takes the whole manifest before any byte. A response `pageUrl` is the page.
import { loadSkillConfig, publishConfigFor } from '../skill-config.mjs'
import { discoverExtensions } from '../skill-extensions.mjs'
import { isAccessPublishUrl } from './verify-access-put.mjs'
import { daemonSocket } from './verify-daemon-rpc.mjs'
import { failureDetail, safeDetail } from './verify-failure-detail.mjs'
import { PAGE_LIMIT_KINDS } from './verify-proof-fit.mjs'
import { PAGE_OBJECT, PUBLISH_HOOK_TIMEOUT_MS, PUBLISH_ROLE } from './verify-publish-hook.mjs'

// The daemon takes at most this many objects per call.
export const MAX_OBJECTS_PER_CALL = 64

/** The UploadEvidence destination each daemon publisher sends. */
export const DAEMON_DESTINATIONS = Object.freeze({
  daemon: 'EVIDENCE_DESTINATION_LOCAL',
  hosted: 'EVIDENCE_DESTINATION_HOSTED',
})

// Failures the hosted host would meet as well, or that fitting the page answers. Every other
// failure of a repo's own publisher falls back.
const NO_FALLBACK_REASONS = [
  'page-contains-secret',
  'over-limit',
  'no-prefix',
  'no-workspace',
  'daemon-unsupported',
]

/**
 * The failure of a repo's own publisher that an uploadProofPage refusal reports, as
 * `{kind, reason, detail?}`, else null. The hosted host is the fallback itself, so never has one.
 * @param {{kind?: string} | null | undefined} publisher
 * @param {{ok?: boolean, reason?: string, detail?: string} | null | undefined} failed
 * @returns {{kind: string, reason: string, detail?: string} | null}
 */
export function publisherFailure(publisher, failed) {
  const kind = publisher?.kind
  if (failed?.ok !== false || !kind || kind === 'hosted') return null
  // A hook's own refusal arrives prefixed.
  const reason = (failed.reason ?? '').replace(/^hook-failed:/, '')
  if (NO_FALLBACK_REASONS.includes(reason)) return null
  return {
    kind,
    reason: reason === 'script-missing' ? 'not-configured' : reason,
    ...(failed.detail ? { detail: failed.detail } : {}),
  }
}

const PUBLISHER_NAMES = { hook: 'proof-publish hook', daemon: 'proof bucket' }

/**
 * The proof note line for a hosted fallback from `from` (publisherFailure), given the `page` result:
 * the failed publisher, its reason and its safe detail, then where the page went. Null without one,
 * and for a daemon with no bucket of its own, where hosted is the ordinary destination.
 * @param {{kind: string, reason: string, detail?: string} | null | undefined} from
 * @param {{published?: boolean, reason?: string}} [page]
 */
export function fallbackNotice(from, page) {
  if (!from || (from.kind === 'daemon' && from.reason === 'not-configured')) return null
  const detail = safeDetail(from.detail ?? '')
  const label =
    PUBLISHER_NAMES[/** @type {keyof typeof PUBLISHER_NAMES} */ (from.kind)] ?? from.kind
  const exit = /^exit:(\d+)$/.exec(from.reason)
  const reason = exit
    ? `failed with exit code ${exit[1]}`
    : safeDetail(from.reason).replaceAll('-', ' ')
  const failed = `${label}: ${reason}${detail ? ` (${detail})` : ''}`
  return page?.published
    ? `${failed}; published to Bossanova hosting instead.`
    : `${failed}; Bossanova hosting did not take the page either (${page?.reason ?? 'unknown'}).`
}

/**
 * @param {any} config
 */
function hostedFallbackFor(config) {
  if (!config || config.publishConfig?.proof === false) return null
  return config.publishConfig?.proof?.hostedFallback === false ? null : { kind: 'hosted' }
}

// Discovery's skips of a marker that did name this role. A skip without a role may be any
// extension's, so it says nothing about the publisher.
const HOOK_FAULTS = ['invalid-publish', 'invalid-modes', 'invalid-leg-timeout']

/**
 * A publisher that cannot be used at all: `fallback` takes its place, or nothing publishes.
 * @param {string} kind @param {string} reason @param {{kind: string} | null} fallback
 */
const replaced = (kind, reason, fallback) =>
  fallback ? { publisher: fallback, fallbackFrom: { kind, reason } } : { publisher: null, reason }

/**
 * The publisher for a page on `baseSha` (see the module comment), as `{publisher, fallback?}` or
 * `{publisher: null, reason}`. A repo's own publisher carries `fallback: {kind: 'hosted'}` unless
 * its config forbids one; one that cannot even be read is replaced by it, with `fallbackFrom`. Only
 * the base tree is read, so a PR can neither supply a publisher nor switch uploads or the fallback
 * on or off. Never throws.
 */
export function discoverProofPublisher({
  baseSha,
  cwd,
  read,
  trustedTree,
  discover = discoverExtensions,
  loadConfig = (root) => loadSkillConfig({ cwd: root }),
}) {
  try {
    const trusted = trustedTree({ baseSha, cwd, read })
    if (!trusted?.ok) return { publisher: null, reason: 'trusted-tree-unavailable' }
    // A base hook that cannot be read is a failed publisher, never an absent one.
    let hookFault = ''
    let extension
    try {
      const found = discover({ core: 'boss-verify', role: PUBLISH_ROLE, root: trusted.root })
      extension = found.extensions?.[0]
      if (found.skipped?.some((entry) => HOOK_FAULTS.includes(entry.code)))
        hookFault = 'invalid-hook-marker'
    } catch {
      hookFault = 'publisher-discovery-failed'
    }
    // A broken opt-out must never become a hosted upload.
    let config = null
    try {
      config = loadConfig(trusted.root) ?? {}
    } catch {
      // Stays null: unreadable.
    }
    const fallback = hostedFallbackFor(config)
    if (extension)
      return { publisher: { kind: 'hook', extension }, ...(fallback ? { fallback } : {}) }
    if (!config) return { publisher: null, reason: 'config-unreadable' }
    // publishConfigFor maps a non-object block to null, so `false` is read raw.
    if (config.publishConfig?.proof === false) return { publisher: null, reason: 'opted-out' }
    const proof = /** @type {{kind?: string, baseUrl: string, keychainService?: string} | null} */ (
      publishConfigFor(config, 'proof')
    )
    if (proof?.kind === 'access-put') {
      if (!isAccessPublishUrl(proof.baseUrl))
        return replaced('access-put', 'invalid-publish-config', fallback)
      return {
        publisher: {
          kind: 'access-put',
          baseUrl: proof.baseUrl,
          keychainService: proof.keychainService,
        },
        ...(fallback ? { fallback } : {}),
      }
    }
    // A block holding only `hostedFallback` names no publisher of its own.
    const fallbackOnly = proof && Object.keys(proof).join() === 'hostedFallback'
    if (!proof || fallbackOnly)
      return hookFault ? replaced('hook', hookFault, fallback) : { publisher: { kind: 'hosted' } }
    return { publisher: { kind: 'daemon' }, ...(fallback ? { fallback } : {}) }
  } catch {
    return { publisher: null, reason: 'publisher-discovery-failed' }
  }
}

/** Whether `publisher` uploads through the daemon, from the workspace evidence directory. */
export const isDaemonPublisher = (/** @type {{kind?: string} | null | undefined} */ publisher) =>
  publisher?.kind === 'daemon' || publisher?.kind === 'hosted'

/**
 * The upload calls for a page whose assets are `names`, in order, `index.html` always in the last.
 * A daemon publisher sends everything in one call when it fits; otherwise assets go in calls of at
 * most MAX_OBJECTS_PER_CALL and the page alone follows.
 * @param {{kind?: string}} publisher @param {string[]} names @returns {string[][]}
 */
export function planUploadCalls(publisher, names) {
  if (isDaemonPublisher(publisher) && names.length < MAX_OBJECTS_PER_CALL)
    return [[...names, PAGE_OBJECT]]
  const calls = []
  for (let i = 0; i < names.length; i += MAX_OBJECTS_PER_CALL)
    calls.push(names.slice(i, i + MAX_OBJECTS_PER_CALL))
  calls.push([PAGE_OBJECT])
  return calls
}

/**
 * A call carrying anything but the page gets the media budget; the page alone gets `pageTimeoutMs`.
 * @param {string[]} names @param {number} pageTimeoutMs
 */
export const callTimeoutMs = (names, pageTimeoutMs) =>
  names.some((name) => name !== PAGE_OBJECT) ? PUBLISH_HOOK_TIMEOUT_MS : pageTimeoutMs

const DAEMON_REASONS = {
  unimplemented: 'daemon-unsupported',
  failed_precondition: 'page-refused',
  permission_denied: 'upload-refused',
  invalid_argument: 'upload-refused',
  unavailable: 'upload-failed',
  resource_exhausted: 'over-limit',
}
// The refusals that name no cause of their own, so they carry the error's detail.
const OPAQUE_REASONS = ['upload-failed', 'daemon-unavailable']
// Plain words for a daemon stage an operator must act on, put before the detail. The daemon's
// own message is never reflected, so the words live here.
const STAGE_EXPLANATIONS = {
  'server-not-configured': "Hosted review pages aren't set up on this server",
}
// The refusal headers each publisher records as its page reason.
const NAMED_REFUSALS = {
  hosted: {
    'not-configured': 'not-configured',
    'quota-exhausted': 'quota-exhausted',
    'over-limit': 'over-limit',
  },
  daemon: { 'not-configured': 'not-configured', 'no-token': 'credentials-missing' },
}

/**
 * The page reason for an UploadEvidence refusal through `publisher`.
 * @param {{kind?: string}} publisher @param {unknown} error
 */
export function daemonRefusalReason(publisher, error) {
  const { code, reason } = /** @type {{code?: string, reason?: string}} */ (error ?? {})
  /** @type {Record<string, string> | undefined} */
  const named = NAMED_REFUSALS[/** @type {keyof typeof NAMED_REFUSALS} */ (publisher?.kind)]
  if (reason && named && Object.hasOwn(named, reason)) return named[reason]
  return DAEMON_REASONS[/** @type {keyof typeof DAEMON_REASONS} */ (code)] ?? 'daemon-unavailable'
}

/**
 * The refusal result for an UploadEvidence error through `publisher`. A ResourceExhausted
 * `over-limit` refusal also carries the hosted page limit it broke, `limit: {kind, max}`, from the
 * daemon's limit headers; with either header missing or malformed it carries none, so nothing is
 * fitted to a guessed limit. An `upload-failed` or `daemon-unavailable` refusal carries the error's
 * failureDetail as `detail`, with the daemon's stage reason after its code and, for a stage an
 * operator must act on, plain words before it.
 * @param {{kind?: string}} publisher @param {unknown} error
 * @returns {{ok: false, reason: string, detail?: string, limit?: {kind: string, max: number}}}
 */
export function daemonRefusal(publisher, error) {
  const reason = daemonRefusalReason(publisher, error)
  const { code, limit, limitMax } =
    /** @type {{code?: string, limit?: unknown, limitMax?: unknown}} */ (error ?? {})
  const header = /** @type {{reason?: string}} */ (error ?? {}).reason
  const max = typeof limitMax === 'string' && /^[1-9][0-9]*$/.test(limitMax) ? Number(limitMax) : 0
  if (
    reason === 'over-limit' &&
    code === 'resource_exhausted' &&
    header === 'over-limit' &&
    typeof limit === 'string' &&
    PAGE_LIMIT_KINDS.includes(limit) &&
    Number.isSafeInteger(max) &&
    max > 0
  )
    return { ok: false, reason, limit: { kind: limit, max } }
  if (OPAQUE_REASONS.includes(reason)) {
    // The daemon names the stage that failed in its reason header; its message is never reflected.
    const stage = typeof header === 'string' && /^[a-z][a-z-]{0,39}$/.test(header) ? header : ''
    const detail = failureDetail(error)
    const at = detail.indexOf(':')
    const staged = stage && at > 0 ? `${detail.slice(0, at)} (${stage})${detail.slice(at)}` : detail
    const explanation = STAGE_EXPLANATIONS[/** @type {keyof typeof STAGE_EXPLANATIONS} */ (stage)]
    return { ok: false, reason, detail: explanation ? `${explanation}; ${staged}` : staged }
  }
  return { ok: false, reason }
}

/**
 * Send `names` from `dir` to UploadEvidence for `target`: `{ok: true, url}` when the daemon returns
 * the page URL, `{ok: true, base}` for a local bucket keyed by this PR head, or `{ok: false, reason}`.
 * @param {{publisher: {kind?: string}, names: string[], dir: string | null,
 *   target: {pr: number, headSha: string}, env: Record<string, string | undefined>,
 *   callDaemon: Function, timeoutMs: number}} input
 * @returns {Promise<{ok: true, url: string} | {ok: true, base: string} | {ok: false, reason: string, detail?: string, limit?: {kind: string, max: number}}>}
 */
export async function sendDaemonCall({
  publisher,
  names,
  dir,
  target,
  env,
  callDaemon,
  timeoutMs,
}) {
  let result
  try {
    result = await callDaemon(
      daemonSocket(env),
      'UploadEvidence',
      {
        evidenceDir: dir,
        objects: names.map((name) => ({ name, path: name })),
        prNumber: target.pr,
        headSha: target.headSha,
        destination: DAEMON_DESTINATIONS[/** @type {'daemon' | 'hosted'} */ (publisher.kind)],
      },
      { timeoutMs },
    )
  } catch (error) {
    return daemonRefusal(publisher, error)
  }
  const pageUrl = typeof result?.pageUrl === 'string' ? result.pageUrl : ''
  // A daemon that predates destination ignores it and answers as a local upload.
  if (publisher.kind === 'hosted')
    return result?.destination === DAEMON_DESTINATIONS.hosted && pageUrl
      ? { ok: true, url: pageUrl }
      : { ok: false, reason: 'daemon-unsupported' }
  if (pageUrl) return { ok: true, url: pageUrl }
  // The daemon derives the slug from the workspace's origin; the page is keyed by this PR head.
  const keyed = new RegExp(`^[^/]+/[^/]+/${target.pr}/${target.headSha}/$`)
  if (!keyed.test(String(result?.keyPrefix ?? '')))
    return { ok: false, reason: 'page-url-mismatch' }
  return { ok: true, base: String(result.publicBaseUrl ?? '').replace(/\/+$/, '') }
}

const HOSTED_LIMIT_FIELDS = Object.freeze({
  'file-count': 'maxFileCount',
  'file-bytes': 'maxFileBytes',
  'page-bytes': 'maxPageBytes',
})

/**
 * The page limits the daemon last saw bosso return for `workspacePath`'s repository, as
 * `[{kind, max}]`. Empty when the daemon has none fresh, predates the read, or the call fails, so
 * the caller keeps fitting on refusal. Never throws.
 * @param {{workspacePath: string, env: Record<string, string | undefined>, callDaemon: Function,
 *   timeoutMs?: number}} input
 * @returns {Promise<{kind: string, max: number}[]>}
 */
export async function hostedPageLimits({ workspacePath, env, callDaemon, timeoutMs = 5000 }) {
  let result
  try {
    result = await callDaemon(
      daemonSocket(env),
      'GetHostedProofLimits',
      { workspacePath },
      { timeoutMs },
    )
  } catch {
    return []
  }
  const limits = /** @type {Record<string, unknown>} */ (result?.limits ?? {})
  return Object.entries(HOSTED_LIMIT_FIELDS).flatMap(([kind, field]) => {
    // Connect JSON carries int64 as a decimal string.
    const raw = limits[field]
    const max = typeof raw === 'string' && /^[1-9][0-9]*$/.test(raw) ? Number(raw) : raw
    return typeof max === 'number' && Number.isSafeInteger(max) && max > 0 ? [{ kind, max }] : []
  })
}
