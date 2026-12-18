// The orchestrate snapshot as the attended chat reads it: the operator items no question chat asks
// yet, the question chats left asking moot items, crons whose fires fail before any session
// exists, the rows that need action, then the PRs waiting on the operator, the done PRs, shared
// reds, extension items, an open outage record, errors and the extension ledger.

const ACTION_ORDER = [
  'question-chat',
  'waive-cap',
  'unblock',
  'stalled-chat',
  'upstream-red',
  'mark-ready',
  'refresh-park',
  'finish-build',
  'ask-operator',
  'repair',
  'verify',
  'stalled',
  'stale-session',
  'grace',
  'wait-ci',
  'waiting',
  'working',
  'held',
  'awaiting-operator',
  'finalizing',
  'operator-own',
  'ok',
  'dependabot',
  'done',
  'skip',
]

export function printTable({
  rows,
  errors,
  cronFailures = [],
  sharedReds: shared = [],
  rules = [],
  operatorItems = [],
  ledger = [],
  outage = null,
  asks = null,
}) {
  const sorted = rows
    .filter((row) => row.action !== 'skip')
    .sort((a, b) => ACTION_ORDER.indexOf(a.action) - ACTION_ORDER.indexOf(b.action))
  const counts = {}
  for (const row of sorted) counts[row.action] = (counts[row.action] ?? 0) + 1
  const short = (row) =>
    row.pr ? `${String(row.repo).split('/').pop()}#${row.pr}` : String(row.repo)
  // The operator sees only question chats, so an unasked item first: it is asked this round.
  if (asks?.unasked.length) {
    process.stdout.write(
      `UNASKED ${asks.unasked.length} operator item(s): no open question chat asks them. Ask each batch now:\n`,
    )
    for (const item of asks.unasked)
      process.stdout.write(`    ${item.kind.padEnd(9)} ${item.ref}\n`)
    for (const batch of asks.batches) process.stdout.write(`    next: ${batch.next}\n`)
    process.stdout.write('\n')
  }
  for (const chat of asks?.moot ?? [])
    process.stdout.write(
      `moot question chat ${chat.chat} (${chat.id}): none of its items waits now\n    next: ${chat.next}\n`,
    )
  // Facts this round could not read: some asks or cancels wait for a round that reads them.
  for (const why of asks?.held ?? []) process.stdout.write(`asks held: ${why}\n`)
  // No session exists for these, so no row below shows them; a whole agent can be down behind one.
  for (const cron of cronFailures)
    process.stdout.write(
      `${'failing-cron'.padEnd(13)} ${cron.host.padEnd(7)} ${cron.cron} ${cron.name}\n` +
        `    why: ${cron.why}\n    next: ${cron.next}\n`,
    )
  for (const row of sorted) {
    if (row.action === 'done' || row.action === 'awaiting-operator') continue
    process.stdout.write(
      `${row.action.padEnd(13)} ${row.host.padEnd(7)} ${row.session} ${row.state.padEnd(18)} ${short(row)}\n` +
        `    ${(row.title ?? '').slice(0, 90)}\n    why: ${row.why}\n` +
        (row.classifiedBy ? `    classified by: ${row.classifiedBy}\n` : '') +
        (row.next ? `    next: ${row.next}\n` : ''),
    )
  }
  // Parked and done rows are re-judged every round; list them so a regression or a gap shows.
  const list = (action) => sorted.filter((row) => row.action === action)
  const awaiting = list('awaiting-operator')
  if (awaiting.length) {
    process.stdout.write(`\nwaiting on the operator (ask each from a question chat):\n`)
    for (const row of awaiting)
      // gate-region-ok: a display cap on one reason line, not a section window.
      process.stdout.write(`    ${short(row).padEnd(22)} ${row.why.slice(0, 100)}\n`)
  }
  const done = list('done')
  if (done.length)
    process.stdout.write(`\ndone (verified, ready for review): ${done.map(short).join(' ')}\n`)
  for (const group of shared) {
    const prs = group.prs.map((p) => `#${p.pr} (${p.session}, ${p.action})`).join(', ')
    const origin =
      (group.inherited ? ' (inherited from the base, per a repair residual)' : '') +
      (group.infra ? ' (infrastructure: an outage, not a fix; see orchestrate-outage.mjs)' : '')
    process.stdout.write(
      `\nshared red: ${group.repo} check "${group.check}" fails on ${prs}${origin}; elect one fixer, hold the rest\n`,
    )
  }
  if (operatorItems.length) {
    process.stdout.write(`\nfrom extensions, for the operator (ask each from a question chat):\n`)
    for (const item of operatorItems)
      process.stdout.write(`    ${item.title} (${item.extension})\n      ${item.detail}\n`)
  }
  for (const rule of rules) process.stdout.write(`\nrules: ${rule.name} ${rule.skillPath}\n`)
  if (cronFailures.length) counts['failing-cron'] = cronFailures.length
  if (asks) {
    counts.unasked = asks.unasked.length
    counts['open-questions'] = asks.open
  }
  process.stdout.write(
    `\nsummary: ${Object.entries(counts)
      .map(([k, v]) => `${k}=${v}`)
      .join(' ')}\n`,
  )
  if (outage)
    process.stdout.write(
      `\noutage paused since ${outage.since} (${outage.reason}): ${outage.crons?.length ?? 0} cron(s) off, ${outage.sessions?.length ?? 0} session(s) held; probe with orchestrate-outage.mjs status, then resume\n`,
    )
  for (const error of errors) process.stdout.write(`error: ${error}\n`)
  for (const line of ledger) process.stdout.write(`${line}\n`)
}
