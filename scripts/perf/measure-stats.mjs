// Pure parts of the daemon measurements: parsing process tables, comparing what the daemon
// serves before and after a restart, and summarizing samples.

/** @param {number[]} values */
export function summarize(values) {
  const sorted = values.filter((value) => Number.isFinite(value)).sort((a, b) => a - b)
  if (sorted.length === 0) return { n: 0, min: null, median: null, p95: null, max: null }
  const middle = sorted.length / 2
  const median =
    sorted.length % 2 ? sorted[Math.floor(middle)] : (sorted[middle - 1] + sorted[middle]) / 2
  return {
    n: sorted.length,
    min: sorted[0],
    median,
    // Nearest rank: a percentile that is always a value that was measured.
    p95: sorted[Math.ceil(sorted.length * 0.95) - 1],
    max: sorted.at(-1),
  }
}

/** `ps` CPU time (`[[dd-]hh:]mm:ss[.cc]`) in seconds. */
export function parseCpuTime(text) {
  const match = /^(?:(?:(\d+)-)?(\d+):)?(\d+):(\d+(?:\.\d+)?)$/.exec(text.trim())
  if (!match) throw new Error(`unreadable cpu time: ${JSON.stringify(text)}`)
  const [, days = '0', hours = '0', minutes, seconds] = match
  return Number(days) * 86400 + Number(hours) * 3600 + Number(minutes) * 60 + Number(seconds)
}

/** Rows of `ps -A -o pid=,ppid=,rss=,time=,command=` (rss in KiB). */
export function parsePs(text) {
  const rows = []
  for (const line of text.split('\n')) {
    const match = /^\s*(\d+)\s+(\d+)\s+(\d+)\s+([\d:.-]+)\s+(.*)$/.exec(line)
    if (!match) continue
    const [, pid, ppid, rss, time, command] = match
    rows.push({
      pid: Number(pid),
      ppid: Number(ppid),
      rssBytes: Number(rss) * 1024,
      cpuSeconds: parseCpuTime(time),
      command,
    })
  }
  return rows
}

/** Every row below `pid` in the process tree, nearest first. */
export function descendants(rows, pid) {
  const found = []
  let parents = [pid]
  while (parents.length > 0) {
    const children = rows.filter((row) => parents.includes(row.ppid) && row.pid !== pid)
    found.push(...children)
    parents = children.map((row) => row.pid)
  }
  return found
}

/** `Rss` and `Pss` from `/proc/<pid>/smaps_rollup`, in bytes. */
export function parseSmapsRollup(text) {
  const read = (field) => {
    const match = new RegExp(`^${field}:\\s+(\\d+) kB$`, 'm').exec(text)
    if (!match) throw new Error(`smaps_rollup has no ${field}`)
    return Number(match[1]) * 1024
  }
  return { rssBytes: read('Rss'), pssBytes: read('Pss') }
}

/**
 * CPU ticks from `/proc/<pid>/stat`: the process's own, and its reaped children's. The command
 * field may contain spaces and parentheses, so fields are counted from the last `)`.
 */
export function parseProcStat(text) {
  const fields = text
    .slice(text.lastIndexOf(')') + 1)
    .trim()
    .split(/\s+/)
  const [utime, stime, cutime, cstime] = fields.slice(11, 15).map(Number)
  if (![utime, stime, cutime, cstime].every(Number.isFinite)) throw new Error('unreadable stat')
  return { ownTicks: utime + stime, childTicks: cutime + cstime }
}

/**
 * `footprint --json` output: each process's phys_footprint by pid, and the tool's own total,
 * which counts memory the named processes share once.
 */
export function parseFootprint(json) {
  const scale = json['bytes per unit']
  if (!Number.isFinite(scale)) throw new Error('footprint output has no "bytes per unit"')
  return {
    perPid: Object.fromEntries(json.processes.map((entry) => [entry.pid, entry.footprint * scale])),
    totalBytes: json['total footprint'] * scale,
  }
}

/** Nested values as `a.b.c -> value`, so two snapshots compare field by field. */
export function flatten(value, prefix = '', into = {}) {
  if (value !== null && typeof value === 'object') {
    for (const [key, child] of Object.entries(value)) {
      flatten(child, prefix ? `${prefix}.${key}` : key, into)
    }
    return into
  }
  into[prefix] = value
  return into
}

// What a person loses if it changes: identity, what the session is, where it stands, its pull
// request, where its work is, and the chat's link to its pane. Everything else the daemon
// recomputes while running. Both kinds are reported; only this list counts as loss on its own.
export const DURABLE_FIELDS = {
  session: [
    'id',
    'repoId',
    'title',
    'plan',
    'state',
    'prNumber',
    'prUrl',
    'worktreePath',
    'branchName',
    'baseBranch',
    'agentSessionId',
    'agentName',
    'blockedReason',
    'setupError',
    'archivedAt',
    'archivePending',
    'trackerId',
    'trackerUrl',
    'isAutomationEnabled',
    'accountId',
    'labels',
  ],
  chat: [
    'id',
    'sessionId',
    'agentSessionId',
    'title',
    'role',
    'agentName',
    'providerSessionId',
    'tmuxSessionName',
    'startError',
  ],
}

export function isDurable(entity, field) {
  return DURABLE_FIELDS[entity]?.includes(field.split('.')[0]) ?? false
}

function compareEntities(entity, before, after, changes) {
  const lost = []
  for (const [id, row] of Object.entries(before)) {
    if (!after[id]) {
      lost.push(id)
      continue
    }
    const was = flatten(row)
    const is = flatten(after[id])
    for (const field of new Set([...Object.keys(was), ...Object.keys(is)])) {
      if (was[field] === is[field]) continue
      changes.push({
        entity,
        id,
        field,
        before: was[field] ?? null,
        after: is[field] ?? null,
        durable: isDurable(entity, field),
      })
    }
  }
  return { lost, added: Object.keys(after).filter((id) => !before[id]) }
}

// A working stub pane appends a counter, so what it showed last must still be on screen or in
// scrollback; an idle or asking pane must still read the same. Only the last lines are checked:
// the oldest ones of a busy pane leave tmux's history on their own.
function paneKeptContent(before, after) {
  const lines = before.split('\n').filter((line) => line.trim() !== '')
  return lines.slice(-5).every((line) => after.includes(line))
}

/**
 * Compare two snapshots `{sessions, chats, statuses, panes}`, each keyed by id (panes by tmux
 * session name, as `{pid, text}`). A pane is lost when its tmux session is gone, replaced when
 * another process now runs in it, and emptied when what it showed is no longer there.
 */
export function compareSnapshots(before, after) {
  const changes = []
  const sessions = compareEntities('session', before.sessions, after.sessions, changes)
  const chats = compareEntities('chat', before.chats, after.chats, changes)
  compareEntities('status', before.statuses, after.statuses, changes)
  const panes = { lost: [], replaced: [], emptied: [] }
  for (const [name, pane] of Object.entries(before.panes)) {
    const now = after.panes[name]
    if (!now) panes.lost.push(name)
    else if (now.pid !== pane.pid) panes.replaced.push(name)
    else if (!paneKeptContent(pane.text, now.text)) panes.emptied.push(name)
  }
  return { sessions, chats, panes, changes }
}

/** Fold many comparisons into counts, keeping a few examples of each changed field. */
export function tallyComparisons(comparisons, { examples = 3 } = {}) {
  const totals = {
    trials: comparisons.length,
    sessionsLost: 0,
    chatsLost: 0,
    panesLost: 0,
    panesReplaced: 0,
    panesEmptied: 0,
  }
  const fields = {}
  for (const comparison of comparisons) {
    totals.sessionsLost += comparison.sessions.lost.length
    totals.chatsLost += comparison.chats.lost.length
    totals.panesLost += comparison.panes.lost.length
    totals.panesReplaced += comparison.panes.replaced.length
    totals.panesEmptied += comparison.panes.emptied.length
    for (const change of comparison.changes) {
      const key = `${change.entity}.${change.field}`
      const tally = (fields[key] ??= {
        count: 0,
        durable: change.durable,
        transitions: {},
        examples: [],
      })
      tally.count += 1
      if (change.durable) {
        const move = `${JSON.stringify(change.before)} -> ${JSON.stringify(change.after)}`
        tally.transitions[move] = (tally.transitions[move] ?? 0) + 1
      }
      if (tally.examples.length < examples) {
        tally.examples.push({ before: change.before, after: change.after })
      }
    }
  }
  return { ...totals, fields }
}

/** A plain fixed-width table. */
export function table(headers, rows) {
  const cells = [headers, ...rows].map((row) => row.map((cell) => String(cell ?? '-')))
  const widths = headers.map((_, i) => Math.max(...cells.map((row) => row[i].length)))
  return cells
    .map((row) =>
      row
        .map((cell, i) => cell.padEnd(widths[i]))
        .join('  ')
        .trimEnd(),
    )
    .join('\n')
}
