#!/usr/bin/env node

// Asks the operator without pausing the orchestrator. The question dialog is what raises boss's
// `? question` status and its notification, and it pauses the chat that opens it. So the
// orchestrator opens a short-lived question chat in its own session, which asks through the
// dialog, sends the answers back to the orchestrator chat as one `ANSWER <id>: <json>` message,
// and stops. The orchestrator keeps running rounds and reads the message when it arrives.
//
//   node orchestrate-ask.mjs ask --id <question-id> --questions <file.json>
//        [--session <own-session>] [--reply-to <orchestrator-chat-id>] [--topic <title topic>]
//        [--agent claude]
// `--session` and `--reply-to` default to the BOSS_SESSION_ID and BOSS_AGENT_SESSION_ID bossd sets
// in every chat pane, so an orchestrator running in boss names neither.
//   node orchestrate-ask.mjs parse-answer [--message <text>]   (stdin when --message is absent)
//   node orchestrate-ask.mjs cancel --chat <question-chat-id>
//   node orchestrate-ask.mjs resolve --message <ANSWER …> [--answered <file>]
// `ask` and `cancel` take [--host <ssh-host>] [--boss <boss>].
//
// The operator watches dozens of chats and sees only the ones showing `? question`, so every item
// that waits on them is asked from a question chat, never written in the orchestrator's own chat.
// `operatorAsks` is the check the snapshot runs each round: which operator items no open question
// chat asks and no recent answer settled, batched into ready-to-ask question files.

import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'

import { isMainModule } from '../main-module.mjs'
import { DEFAULT_REMOTE_PATH } from './orchestrate-dump.mjs'
import { DEFAULT_STATE_DIR } from './orchestrate-outage.mjs'
import { chatPane, paneTail } from './orchestrate-pane.mjs'

/**
 * @typedef {{ label: string, description?: string }} QuestionOption
 * @typedef {{ question: string, header: string, options: QuestionOption[], multiSelect?: boolean }} Question
 * @typedef {(args: string[]) => string} BossRunner
 * @typedef {Record<string, string | string[]>} Answers
 */

// What the question dialog shows: one to four questions, each with a short header and two to
// four labelled options.
const MAX_QUESTIONS = 4
const MAX_HEADER = 12
const MIN_OPTIONS = 2
const MAX_OPTIONS = 4
const ID = /^[A-Za-z0-9][A-Za-z0-9._-]*$/
const ANSWER = /\bANSWER ([A-Za-z0-9][A-Za-z0-9._-]*):/
const SUBMITTED = 'DELIVERY_STATE_SUBMITTED'
// The question dialog that raises boss's question status is Claude Code's.
export const DEFAULT_AGENT = 'claude'
export const CANCELLED_TITLE = 'question (cancelled)'
const CANCEL_INSTRUCTION =
  'The orchestrator cancelled this question because it no longer needs an answer. Close the question dialog if it is open, send no ANSWER, and stop.'

const isText = (/** @type {unknown} */ value) => typeof value === 'string' && value.trim() !== ''

/**
 * Checks `questions` against what the question dialog can show and returns it unchanged.
 * @param {unknown} questions
 * @returns {Question[]}
 */
export function validateQuestions(questions) {
  if (!Array.isArray(questions)) throw new Error('questions must be a JSON array')
  if (questions.length < 1 || questions.length > MAX_QUESTIONS)
    throw new Error(`questions: ask 1 to ${MAX_QUESTIONS}, not ${questions.length}`)
  const headers = new Set()
  questions.forEach((item, i) => {
    const where = `question ${i + 1}`
    if (!item || typeof item !== 'object') throw new Error(`${where} must be an object`)
    if (!isText(item.question)) throw new Error(`${where} needs question text`)
    if (!isText(item.header) || item.header.length > MAX_HEADER)
      throw new Error(`${where} needs a header of 1 to ${MAX_HEADER} characters`)
    if (headers.has(item.header)) throw new Error(`${where} repeats the header "${item.header}"`)
    headers.add(item.header)
    if (item.multiSelect !== undefined && typeof item.multiSelect !== 'boolean')
      throw new Error(`${where} multiSelect must be true or false`)
    const options = item.options
    if (!Array.isArray(options) || options.length < MIN_OPTIONS || options.length > MAX_OPTIONS)
      throw new Error(`${where} needs ${MIN_OPTIONS} to ${MAX_OPTIONS} options`)
    options.forEach((option, j) => {
      if (!option || !isText(option.label))
        throw new Error(`${where} option ${j + 1} needs a label`)
    })
  })
  return /** @type {Question[]} */ (questions)
}

function validateId(/** @type {unknown} */ id) {
  if (typeof id !== 'string' || !ID.test(id))
    throw new Error(
      `question id must be letters, digits, '.', '_' or '-', not ${JSON.stringify(id)}`,
    )
  return id
}

/**
 * The prompt a question chat runs: ask exactly `questions` in one dialog, send the answers back
 * to the `replyTo` chat as `ANSWER <id>: <json>`, then stop without acting on them.
 * @param {{ replyTo: string, id: string, questions: Question[] }} options
 */
export function relayPrompt({ replyTo, id, questions }) {
  return [
    `You are a question relay for the orchestrator chat ${replyTo}. Do these three steps, then stop.`,
    '',
    '1. Ask the operator exactly the questions below in one question dialog (the AskUserQuestion tool), unchanged: the same question text, headers, options and multiSelect. Ask nothing else.',
    '',
    '```json',
    JSON.stringify(questions, null, 2),
    '```',
    '',
    '2. When the operator answers, send the answers back with this one command:',
    '',
    `    boss chat send --json ${replyTo} 'ANSWER ${id}: <answers>'`,
    '',
    "   <answers> is one compact JSON object on one line. Its keys are the question headers. Each value is the chosen option's label, a list of labels for a multiSelect question, or the operator's own words when they wrote their own answer. Inside the single quotes, write each ' as '\\''. If the reply's delivery.delivery_state is neither DELIVERY_STATE_SUBMITTED nor DELIVERY_STATE_QUEUED, send it once more.",
    '',
    '3. Then stop. Never act on the answers yourself: run no other command, edit no file and message no other chat. The orchestrator carries the answers out.',
    '',
    'If a message says this question is cancelled, close the dialog and stop without replying.',
  ].join('\n')
}

/**
 * Reads an `ANSWER <id>: <json>` message back into its question id and answers. Text before the
 * message, such as a delivery prefix, is ignored.
 * @param {string} message
 * @returns {{ id: string, answers: Answers }}
 */
export function parseAnswer(message) {
  const match = ANSWER.exec(String(message))
  if (!match) throw new Error('not an answer: expected "ANSWER <question-id>: <json>"')
  const rest = message.slice(match.index + match[0].length).trim()
  /** @type {unknown} */
  let answers
  try {
    answers = JSON.parse(rest)
  } catch {
    const end = rest.lastIndexOf('}')
    try {
      answers = JSON.parse(rest.slice(0, end + 1))
    } catch {
      throw new Error(`answer ${match[1]} does not carry a JSON object`)
    }
  }
  if (!answers || typeof answers !== 'object' || Array.isArray(answers))
    throw new Error(`answer ${match[1]} must carry a JSON object keyed by question header`)
  const entries = Object.entries(answers)
  const valid = ([, value]) =>
    typeof value === 'string' ||
    (Array.isArray(value) && value.every((label) => typeof label === 'string'))
  if (!entries.length || !entries.every(valid))
    throw new Error(`answer ${match[1]} must map each header to a label or a list of labels`)
  return { id: match[1], answers: /** @type {Answers} */ (answers) }
}

const onHost = (/** @type {string | undefined} */ host) => (host ? ['--host', host] : [])

// How much of a dead question chat's pane an error carries: what the agent said instead of
// opening its dialog.
export const PANE_TAIL_LINES = 30
/** @typedef {(target: { chat: string, host?: string }) => string} PaneReader */
/** @type {PaneReader} */
const readChatPane = ({ chat, host }) =>
  chatPane({ host, chat, remotePath: DEFAULT_REMOTE_PATH }).read(PANE_TAIL_LINES)

/**
 * Opens a question chat in `session`, sends it the relay prompt and confirms the operator can see
 * it: the prompt was submitted and the chat shows its dialog (`confirmDialog`). A relay that fails
 * either is closed, so asking again cannot raise two dialogs, and the error says the operator was
 * not asked. The chat's pane tail is read first, best effort, and rides in that error, because
 * closing the chat destroys the only evidence of why it never asked.
 * @param {{ session: string, replyTo: string, id: string, questions: unknown, topic?: string,
 *   agent?: string, host?: string, runBoss: BossRunner, clock?: Clock, readPane?: PaneReader }} options
 * @returns {{ chat: string, id: string }}
 */
export function ask({
  session,
  replyTo,
  id,
  questions,
  topic,
  agent = DEFAULT_AGENT,
  host,
  runBoss,
  clock = realClock,
  readPane = readChatPane,
}) {
  validateId(id)
  const asked = validateQuestions(questions)
  if (!isText(session)) throw new Error('ask needs --session <the orchestrator’s own session>')
  if (!isText(replyTo)) throw new Error('ask needs --reply-to <the orchestrator chat id>')
  const boss = (/** @type {string[]} */ args) => runBoss([...onHost(host), 'chat', ...args])
  // The id leads the title, so `ls` and `resolve` can find this chat again from an ANSWER.
  const title = `${QUESTION_TITLE_PREFIX}${id}${topic ? ` · ${topic}` : ''}`
  const created = JSON.parse(
    boss(['new', session, '--role', 'operator', '--title', title, '--agent', agent, '--json']),
  )
  const chat = created?.chat?.agent_session_id
  if (!isText(chat)) throw new Error('boss chat new --json returned no chat id')
  const close = () => {
    try {
      boss(['delete', chat, '--json'])
    } catch {
      // Best effort: the error below already tells the caller the relay did not start.
    }
  }
  // Reads the pane, then closes the chat, and returns the error to throw: `message`, then the pane.
  const giveUp = (/** @type {string} */ message) => {
    let tail = ''
    try {
      tail = paneTail(readPane({ chat, host }), PANE_TAIL_LINES)
    } catch {
      // Best effort: without a pane the error below stands alone.
    }
    close()
    return Object.assign(
      new Error(tail ? `${message}\nquestion chat pane tail:\n${tail}` : message),
      {
        hasPaneTail: Boolean(tail),
      },
    )
  }
  let state
  try {
    const sent = JSON.parse(
      boss(['send', '--json', chat, relayPrompt({ replyTo, id, questions: asked })]),
    )
    state = sent?.delivery?.delivery_state
  } catch (error) {
    close()
    throw error
  }
  if (state !== SUBMITTED)
    throw giveUp(`relay prompt to question chat ${chat} was ${state}; it is closed, ask again`)
  try {
    confirmDialog({ session, chat, host, runBoss, clock })
  } catch (error) {
    throw giveUp(
      `${/** @type {Error} */ (error).message}; it is closed and the operator was NOT asked`,
    )
  }
  return { chat, id }
}

// How long a question chat may take to show its dialog, and how long the dialog must then stay
// up. bossd reaps a quiet pane of a closed session after a 30-second grace and a confirming sweep,
// so a dialog that outlives two such windows is one the operator can answer.
export const DIALOG_TIMEOUT_MS = 120 * 1000
export const DIALOG_HOLD_MS = 60 * 1000
const DIALOG_POLL_MS = 5 * 1000
// Statuses of a chat whose operator answered and whose relay is now replying.
const REPLYING = new Set(['WORKING', 'IDLE', 'WAITING'])

/** @typedef {{ now: () => number, sleep: (ms: number) => void }} Clock */
/** @type {Clock} */
export const realClock = {
  now: () => Date.now(),
  sleep: (ms) => {
    Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, ms)
  },
}

/**
 * Waits until question chat `chat` shows its dialog (status QUESTION) and keeps it up for
 * DIALOG_HOLD_MS, or until the operator answers it. Throws when the dialog never appears within
 * DIALOG_TIMEOUT_MS, or when the chat stops or disappears (its pane reaped) before an answer.
 * @param {{ session: string, chat: string, host?: string, runBoss: BossRunner, clock?: Clock,
 *   timeoutMs?: number, holdMs?: number }} options
 */
export function confirmDialog({
  session,
  chat,
  host,
  runBoss,
  clock = realClock,
  timeoutMs = DIALOG_TIMEOUT_MS,
  holdMs = DIALOG_HOLD_MS,
}) {
  const start = clock.now()
  /** @type {number | null} */
  let shownAt = null
  for (;;) {
    const listed = JSON.parse(runBoss([...onHost(host), 'chats', '--json', session]))
    const row = (listed?.chats ?? []).find(
      (/** @type {{ agent_session_id?: string }} */ c) => c?.agent_session_id === chat,
    )
    const status = String(row?.status ?? '')
    const now = clock.now()
    if (!row || status === 'STOPPED' || (shownAt !== null && status === 'UNSPECIFIED'))
      throw new Error(
        `question chat ${chat} ${row ? 'stopped' : 'disappeared'} before the operator answered`,
      )
    if (status === 'QUESTION') shownAt ??= now
    else if (shownAt !== null && REPLYING.has(status)) return
    if (shownAt !== null && now - shownAt >= holdMs) return
    if (shownAt === null && now - start >= timeoutMs)
      throw new Error(
        `question chat ${chat} showed no dialog within ${Math.round(timeoutMs / 1000)}s (status ${status || 'unknown'})`,
      )
    clock.sleep(DIALOG_POLL_MS)
  }
}

export const QUESTION_TITLE_PREFIX = 'question: '

/**
 * The question chats open in `session`: the chats whose title `ask` gave them, with the question id
 * read back from that title.
 * @param {{ session: string, host?: string, runBoss: BossRunner }} options
 * @returns {{ chat: string, id: string, status: string }[]}
 */
export function listQuestions({ session, host, runBoss }) {
  if (!isText(session)) throw new Error('ls needs --session <the orchestrator’s own session>')
  const listed = JSON.parse(runBoss([...onHost(host), 'chats', '--json', session]))
  return (listed?.chats ?? [])
    .filter((c) => typeof c?.title === 'string' && c.title.startsWith(QUESTION_TITLE_PREFIX))
    .map((c) => ({
      chat: c.agent_session_id,
      id: c.title.slice(QUESTION_TITLE_PREFIX.length).split(' · ')[0].trim(),
      status: c.status ?? '',
    }))
}

/**
 * Reads an ANSWER message and closes the question chat that asked it, so an answered question never
 * leaves its chat open. Returns the answers even when no open chat matches (it may be closed already).
 * It records the answered item keys in `answeredFile`, so the snapshot does not ask them again.
 * @param {{ message: string, session: string, host?: string, runBoss: BossRunner,
 *   answeredFile?: string | null, now?: number }} options
 */
export function resolve({
  message,
  session,
  host,
  runBoss,
  answeredFile = null,
  now = Date.now(),
}) {
  const answer = parseAnswer(message)
  if (answeredFile) recordAnswered(answeredFile, itemKeys(answer.id), now)
  const closed = listQuestions({ session, host, runBoss })
    .filter((q) => q.id === answer.id)
    .map((q) => cancel({ chat: q.chat, host, runBoss }))
  return { ...answer, closed: closed.map((c) => c.chat) }
}

// --- Operator items and whether a question chat asks them -------------------------------------

/** Where `resolve` records answered item keys and the snapshot reads them. */
export const answeredFile = (dir = DEFAULT_STATE_DIR) => path.join(dir, 'answered.json')
// An answered item is not asked again for a day. A parked PR whose head changes is a new item, so
// it is asked again at once.
export const ANSWER_HOLD = 24 * 60 * 60 * 1000
// A batch's question id joins its items' keys, so `ls` shows which items an open chat asks.
const KEY_JOIN = '.'
const ITEM_KEY = /^(?:park|draft|ext)-[A-Za-z0-9-]+$/
const ASK_SCRIPT = fileURLToPath(import.meta.url)

/** The item keys a question id carries: one per item of the batch `operatorAsks` built. */
export const itemKeys = (/** @type {string} */ id) => String(id).split(KEY_JOIN).filter(Boolean)

/**
 * Answered item keys with when they were answered; empty when the file is missing or unreadable.
 * @param {string} file
 * @returns {Record<string, number>}
 */
export function readAnswered(file) {
  try {
    const parsed = JSON.parse(readFileSync(file, 'utf8'))
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : {}
  } catch {
    return {}
  }
}

/**
 * Records `keys` as answered at `now`, dropping answers older than ANSWER_HOLD.
 * @param {string} file @param {string[]} keys @param {number} now
 */
export function recordAnswered(file, keys, now) {
  const kept = Object.entries(readAnswered(file)).filter(([, at]) => now - at < ANSWER_HOLD)
  const answered = { ...Object.fromEntries(kept), ...Object.fromEntries(keys.map((k) => [k, now])) }
  mkdirSync(path.dirname(file), { recursive: true })
  writeFileSync(file, `${JSON.stringify(answered)}\n`)
}

/**
 * @typedef {{ action: string, why: string, repo?: string, pr?: number | null, head?: string,
 *   title?: string, session?: string, finishChat?: string, unread?: boolean }} OperatorRow
 * @typedef {{ extension: string, title: string, detail: string }} OperatorItem
 * @typedef {{ key: string, kind: string, ref: string, question: Question }} Ask
 */

const keyPart = (/** @type {unknown} */ text) =>
  String(text ?? '')
    .replace(/[^A-Za-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')

const HOLD = {
  label: 'Hold',
  description: 'Leave it as it is. Asked again in a day, or at once if it changes.',
}

/**
 * The question for one row waiting on the operator, or null when the row needs no operator.
 * @param {OperatorRow} row
 * @returns {Ask | null}
 */
function rowAsk(row) {
  const repo = String(row.repo ?? '')
    .split('/')
    .pop()
  const ref = row.pr ? `${repo}#${row.pr}` : `session ${row.session}`
  const id = [repo, row.pr ?? row.session, String(row.head ?? '').slice(0, 7)].map(keyPart)
  const about = `${ref}${row.title ? ` (${row.title})` : ''}`
  const header = row.pr ? `#${row.pr}` : 'Session'
  if (row.action === 'ask-operator')
    return {
      key: ['draft', ...id].filter(Boolean).join('-'),
      kind: 'draft',
      ref,
      question: {
        question: `${about} is a draft that verify did not hold (${row.why}). Mark it ready for review?`,
        header,
        options: [
          { label: 'Mark ready', description: `The orchestrator runs gh pr ready ${row.pr}.` },
          { label: 'Keep draft', description: 'Someone holds it on purpose; leave it.' },
        ],
      },
    }
  if (row.action !== 'awaiting-operator') return null
  const key = ['park', ...id].filter(Boolean).join('-')
  if (row.finishChat)
    return {
      // Each finish chat's outcome is a new question: a retry that parks again on the same head is
      // asked again, not settled by the answer that sent it.
      key: `${key}-fin-${keyPart(String(row.finishChat).slice(0, 8))}`,
      kind: 'park',
      ref,
      question: {
        question: `${about} is a partial build. Its finish chat ${row.finishChat} ended with the park standing: ${row.why}. What now?`,
        header,
        options: [
          { label: 'Retry finish', description: 'Send one more finish chat, every cap waived.' },
          { label: 'Approve', description: `Merge it as it is: boss pr approve ${row.pr}.` },
          HOLD,
        ],
      },
    }
  return {
    key,
    kind: 'park',
    ref,
    question: {
      question: `${about} is verified as far as policy allows and waits for your review: ${row.why}. Approve it?`,
      header,
      options: [
        {
          label: 'Approve',
          description: `The orchestrator runs boss pr approve ${row.pr}; verify then merges it.`,
        },
        HOLD,
        {
          label: 'Send back',
          description: 'Type what to change; the orchestrator tells its session.',
        },
      ],
    },
  }
}

/** @param {OperatorItem} item @returns {Ask} */
function extensionAsk(item) {
  const digest = createHash('sha256').update(`${item.extension}\n${item.title}`).digest('hex')
  return {
    key: `ext-${digest.slice(0, 12)}`,
    kind: 'extension',
    ref: `${item.title} (${item.extension})`,
    question: {
      question: `${item.title}: ${item.detail} (from ${item.extension})`,
      header: item.title.slice(0, MAX_HEADER).trim() || 'Extension',
      options: [
        { label: 'Go ahead', description: 'The orchestrator acts on it as its rules say.' },
        HOLD,
      ],
    },
  }
}

/** Gives each question of a batch a distinct header within the dialog's limit. */
function distinctHeaders(/** @type {Question[]} */ questions) {
  const used = new Set()
  return questions.map((q, i) => {
    let header = q.header
    if (used.has(header)) header = `${header.slice(0, MAX_HEADER - 3).trim()} ${i + 1}`
    used.add(header)
    return { ...q, header }
  })
}

/**
 * The round's operator items, from the rows waiting on the operator (`awaiting-operator`,
 * `ask-operator`) and the round extensions' items, against the open question chats (`ls`) and the
 * recent answers. `unasked` is every item that no open question chat asks and no answer within
 * ANSWER_HOLD settled; `batches` asks them, up to the dialog's four questions per chat, each with
 * the `ask` command that asks it. `moot` lists open question chats that ask only items no longer
 * waiting, to cancel. An item missing only because its facts went unread may still wait, so
 * `moot` is empty when a host or a row went unread, and leaves out a chat asking any extension
 * item while a round extension (`skipped`) did not run. When the open question chats could not
 * be listed (`openUnread`), nothing is known to be asked: `unasked` and `moot` stay empty
 * rather than ask a second dialog, and `held` says why.
 * With `dir`, each batch's questions are written to `<dir>/<id>.json`.
 * @param {{ rows: OperatorRow[], operatorItems?: OperatorItem[],
 *   open?: { chat: string, id: string }[], answered?: Record<string, number>, now?: number,
 *   unread?: string[], skipped?: string[], openUnread?: boolean, dir?: string | null }} input
 */
export function operatorAsks({
  rows,
  operatorItems = [],
  open = [],
  answered = {},
  now = Date.now(),
  unread = [],
  skipped = [],
  openUnread = false,
  dir = null,
}) {
  if (openUnread)
    return {
      open: 0,
      unasked: [],
      batches: [],
      moot: [],
      held: ['the open question chats could not be listed; asked again next round'],
    }
  const items = [
    .../** @type {Ask[]} */ (rows.map(rowAsk).filter(Boolean)),
    ...operatorItems.map(extensionAsk),
  ]
  const asking = new Set(open.flatMap((q) => itemKeys(q.id)))
  const settled = (/** @type {string} */ key) => now - (answered[key] ?? -Infinity) < ANSWER_HOLD
  const seen = new Set()
  const unasked = items.filter((item) => {
    const fresh = !asking.has(item.key) && !settled(item.key) && !seen.has(item.key)
    seen.add(item.key)
    return fresh
  })
  const batches = []
  for (let i = 0; i < unasked.length; i += MAX_QUESTIONS) {
    const batch = unasked.slice(i, i + MAX_QUESTIONS)
    const id = batch.map((item) => item.key).join(KEY_JOIN)
    const questions = distinctHeaders(batch.map((item) => item.question))
    const file = dir ? path.join(dir, `${id}.json`) : '<questions.json>'
    if (dir) {
      mkdirSync(dir, { recursive: true })
      writeFileSync(file, `${JSON.stringify(questions, null, 2)}\n`)
    }
    const topic = `${batch.length} for you: ${batch.map((item) => item.ref).join(', ')}`
    batches.push({
      id,
      questions,
      file,
      next: `node ${ASK_SCRIPT} ask --id ${id} --questions ${file} --topic '${topic.replace(/'/g, `'\\''`)}'`,
    })
  }
  const waiting = new Set(items.map((item) => item.key))
  const held = []
  if (unread.length) held.push(`hosts unread: ${unread.join(', ')}`)
  const rowUnread = rows.some((row) => row.unread)
  if (rowUnread) held.push('a session row went unread')
  if (skipped.length) held.push(`round extensions skipped: ${skipped.join(', ')}`)
  const moot =
    unread.length || rowUnread
      ? []
      : open.filter((q) => {
          const keys = itemKeys(q.id)
          // A skipped extension's items are unknown this round, and an ext- key does not say whose.
          if (skipped.length && keys.some((key) => key.startsWith('ext-'))) return false
          return keys.every((key) => ITEM_KEY.test(key)) && !keys.some((key) => waiting.has(key))
        })
  return {
    open: open.length,
    held,
    unasked: unasked.map(({ key, kind, ref }) => ({ key, kind, ref })),
    batches,
    moot: moot.map((q) => ({
      ...q,
      next: `node ${ASK_SCRIPT} cancel --chat ${q.chat}`,
    })),
  }
}

/** @param {unknown} error */
const missingDeleteVerb = (error) => {
  const failure = /** @type {{ message?: unknown, stderr?: unknown }} */ (error ?? {})
  return /unknown command "?delete"?/.test(`${failure.message ?? ''}\n${failure.stderr ?? ''}`)
}

/**
 * Closes a question chat whose question went moot: `boss chat delete` stops its pane and removes
 * it. A boss too old to delete chats gets the best the chat surface offers instead: a cancel
 * instruction and a title that marks the chat cancelled.
 * @param {{ chat: string, host?: string, runBoss: BossRunner }} options
 */
export function cancel({ chat, host, runBoss }) {
  if (!isText(chat)) throw new Error('cancel needs --chat <question chat id>')
  const boss = (/** @type {string[]} */ args) => runBoss([...onHost(host), 'chat', ...args])
  try {
    boss(['delete', chat, '--json'])
    return { chat, closed: true }
  } catch (error) {
    if (!missingDeleteVerb(error)) throw error
  }
  boss(['send', '--json', chat, CANCEL_INSTRUCTION])
  boss(['rename', chat, CANCELLED_TITLE])
  return { chat, closed: false, fallback: 'cancel instruction sent and chat renamed' }
}

/**
 * Runs `boss` with `args` and returns its stdout.
 * @param {string} bossBin
 * @returns {BossRunner}
 */
export function bossRunner(bossBin) {
  return (args) => execFileSync(bossBin, args, { encoding: 'utf8', maxBuffer: 64 << 20 })
}

/**
 * @param {string[]} argv
 * @param {{ write: (text: string) => void, runBoss?: BossRunner, clock?: Clock,
 *   readPane?: PaneReader, env: Record<string, string | undefined> }} io
 */
function main(argv, io) {
  const { values, positionals } = parseArgs({
    args: argv,
    allowPositionals: true,
    strict: true,
    options: {
      session: { type: 'string' },
      'reply-to': { type: 'string' },
      id: { type: 'string' },
      questions: { type: 'string' },
      topic: { type: 'string' },
      agent: { type: 'string', default: DEFAULT_AGENT },
      chat: { type: 'string' },
      message: { type: 'string' },
      answered: { type: 'string', default: answeredFile() },
      host: { type: 'string' },
      boss: { type: 'string', default: process.env.BOSS_BIN || 'boss' },
    },
  })
  const runBoss = io.runBoss ?? bossRunner(values.boss)
  const print = (/** @type {unknown} */ value) => io.write(`${JSON.stringify(value)}\n`)
  const [command] = positionals
  if (command === 'ask') {
    if (!values.questions) throw new Error('ask needs --questions <file.json>')
    print(
      ask({
        session: values.session ?? io.env.BOSS_SESSION_ID ?? '',
        replyTo: values['reply-to'] ?? io.env.BOSS_AGENT_SESSION_ID ?? '',
        id: values.id ?? '',
        questions: JSON.parse(readFileSync(values.questions, 'utf8')),
        topic: values.topic,
        agent: values.agent,
        host: values.host,
        runBoss,
        clock: io.clock,
        readPane: io.readPane,
      }),
    )
    return 0
  }
  if (command === 'parse-answer') {
    print(parseAnswer(values.message ?? readFileSync(0, 'utf8')))
    return 0
  }
  if (command === 'ls') {
    print(
      listQuestions({
        session: values.session ?? io.env.BOSS_SESSION_ID ?? '',
        host: values.host,
        runBoss,
      }),
    )
    return 0
  }
  if (command === 'resolve') {
    print(
      resolve({
        message: values.message ?? readFileSync(0, 'utf8'),
        session: values.session ?? io.env.BOSS_SESSION_ID ?? '',
        host: values.host,
        runBoss,
        answeredFile: values.answered,
      }),
    )
    return 0
  }
  if (command === 'cancel') {
    print(cancel({ chat: values.chat ?? '', host: values.host, runBoss }))
    return 0
  }
  process.stderr.write('usage: orchestrate-ask.mjs ask|parse-answer|resolve|ls|cancel [options]\n')
  return 64
}

/**
 * Runs one verb and returns its exit code: 0 done, 1 failed, 64 usage.
 * @param {string[]} argv
 * @param {{ write?: (text: string) => void, runBoss?: BossRunner, clock?: Clock,
 *   readPane?: PaneReader, env?: Record<string, string | undefined> }} [io]
 */
export function run(argv, io = {}) {
  try {
    return main(argv, { write: (text) => process.stdout.write(text), env: process.env, ...io })
  } catch (error) {
    // Other errors carry a command's multi-line output; the pane tail is the one rest worth printing.
    const { message, hasPaneTail } = /** @type {Error & { hasPaneTail?: boolean }} */ (error)
    process.stderr.write(
      `orchestrate-ask: ${hasPaneTail ? message : String(message).split('\n')[0]}\n`,
    )
    return 1
  }
}

if (isMainModule(import.meta.url)) process.exitCode = run(process.argv.slice(2))
