import {
  eligibleAsks,
  parseSecondJudgeMarker,
  secondJudgeEnvelope,
  secondJudgeMarker,
  secondJudgePolicy,
  validateSecondJudgeOutput,
} from './verify-second-judge-record.mjs'

/** @typedef {import('./verify-second-judge-record.mjs').SecondJudgeRunResult} RecordResult */

/** @param {import('./verify-second-judge-record.mjs').SecondJudgeAskResult[]} asks */
const highConfidencePasses = (asks) =>
  asks.filter((a) => a.verdict === 'pass' && a.confidence === 'high')

/** A failed or stale local result is an attempted judge, never permission to rerun or pass.
 * @param {unknown} value @param {string} headSha @param {readonly (string|{area: string})[]} [asks]
 * @returns {RecordResult}
 */
export function secondJudgeRecord(value, headSha, asks) {
  if (value && typeof value === 'object' && 'ran' in value && value.ran === false) {
    return {
      version: 1,
      ran: false,
      reason:
        'reason' in value && typeof value.reason === 'string'
          ? value.reason
          : 'invalid unavailable record',
    }
  }
  if (!value || typeof value !== 'object' || !('ran' in value) || value.ran !== true)
    return { version: 1, ran: false, reason: 'invalid second-judge record' }
  const entries = 'asks' in value && Array.isArray(value.asks) ? value.asks : []
  const validated = validateSecondJudgeOutput(value, { headSha, asks: asks ?? entries })
  return !('error' in validated)
    ? { version: 1, ran: true, head: validated.head, agent: validated.agent, asks: validated.asks }
    : { version: 1, ran: false, reason: validated.error }
}

/** @param {string} body */
export function secondJudgeCommentMarker(body) {
  const parsed = parseSecondJudgeMarker(body)
  return parsed ? { kind: 'second-judge', ...parsed } : null
}

/** @param {readonly {kind: string, head: string, at: number, id: number, agent?: import('./verify-second-judge-record.mjs').SecondJudgeAgent, asks?: string[]}[]} markers @param {string} head */
export function recordedSecondJudge(markers, head) {
  return (
    markers
      .filter((m) => m.kind === 'second-judge' && m.head === head.toLowerCase())
      .sort((a, b) => b.at - a.at || b.id - a.id)[0] ?? null
  )
}

/** Read only the base policy's eligible asks and the newest trusted record for this head.
 * @param {{file?: unknown, supplied: boolean, markers: Parameters<typeof recordedSecondJudge>[0], headSha: string, confidence: import('./verify-confidence.mjs').ConfidenceResult & {merge?: import('./verify-merge-policy.mjs').MergeDecisions}, areas: import('./verify-confidence.mjs').ConfidenceFacts['areas'], policy: unknown}} input
 */
export function secondJudgeFacts({ file, supplied, markers, headSha, confidence, areas, policy }) {
  const configured = secondJudgePolicy(policy)
  const wanted = new Set((confidence?.asks ?? []).map((ask) => ask.area))
  const eligible = eligibleAsks({ asks: areas ?? confidence?.asks ?? [] }, configured).filter(
    (ask) => wanted.has(ask.area),
  )
  const marker = recordedSecondJudge(markers, headSha)
  /** @type {RecordResult|null} */
  const record = supplied
    ? secondJudgeRecord(file, headSha, eligible)
    : marker?.agent && marker.asks
      ? {
          version: 1,
          ran: true,
          head: headSha,
          agent: marker.agent,
          asks: eligible.map((ask) => ({
            area: ask.area,
            verdict: marker.asks.includes(ask.area) ? 'pass' : 'park',
            confidence: marker.asks.includes(ask.area) ? 'high' : 'low',
            reason: marker.asks.includes(ask.area)
              ? 'Recorded high-confidence pass'
              : 'No recorded high-confidence pass for this ask',
          })),
        }
      : null
  const passed = record?.ran ? highConfidencePasses(record.asks).map((a) => a.area) : []
  const allowed = new Set(eligible.map((a) => a.area))
  const fact = record?.ran
    ? { agent: record.agent, passed: passed.filter((id) => allowed.has(id)) }
    : null
  const uncovered = confidence?.merge?.decisions?.filter((ask) => !ask.covered) ?? []
  return {
    record,
    fact,
    eligible,
    required:
      !record &&
      eligible.length > 0 &&
      uncovered.length > 0 &&
      uncovered.every((ask) => allowed.has(ask.area)),
  }
}

/** @param {RecordResult|null|undefined} record @returns {string[]} */
export function secondJudgeLines(record) {
  if (!record) return []
  if ('reason' in record) return [`Second judge unavailable: ${record.reason}`]
  return record.asks.map(
    (ask) =>
      `Second judge ${record.agent}: ${ask.area} — ${ask.verdict}, ${ask.confidence}: ${ask.reason}`,
  )
}

/** The envelope contains the pinned change, with only eligible ask paths crossing the boundary. */
export function gateSecondJudgeEnvelope(read, { headSha, baseSha, areas, eligible, pr }) {
  const diff = read(
    'git',
    ['diff', '--no-ext-diff', '--no-textconv', '--no-color', `${baseSha}...${headSha}`],
    { raw: true },
  )
  if (!diff.ok) return null
  return secondJudgeEnvelope({
    judgeOutput: { headSha, baseSha, areas },
    asks: eligible,
    diff: diff.output,
    pr,
  })
}

/** Record passes only after a successful verdict write, reusing a matching trusted marker. */
export function recordSecondJudge(ctx, record, { readMarkers, postPrComment }) {
  if (!record?.ran) return {}
  const passed = highConfidencePasses(record.asks)
  const eligible = eligibleAsks({ asks: passed }, { asks: passed.map((a) => a.area) })
  if (!eligible.length) return {}
  const markers = readMarkers()
  if (!markers.readable) return { secondJudgeRecord: 'unknown' }
  const previous = recordedSecondJudge(markers.markers, ctx.headSha)
  const asks = eligible.map((a) => a.area)
  if (previous?.agent === record.agent && JSON.stringify(previous.asks) === JSON.stringify(asks))
    return { secondJudgeRecord: 'current' }
  const body = [
    'Second judge passed with high confidence:',
    ...secondJudgeLines({ ...record, asks: passed }),
    secondJudgeMarker(ctx.headSha, record.agent, asks),
  ].join('\n\n')
  ctx.writes.push({ kind: 'pr-comment', body })
  return {
    secondJudgeRecord: ctx.dryRun
      ? 'planned'
      : postPrComment(ctx.read, ctx.repo, ctx.pr, body)
        ? 'posted'
        : 'failed',
  }
}
