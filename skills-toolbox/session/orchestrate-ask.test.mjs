#!/usr/bin/env node
import assert from 'node:assert/strict'
import { writeFileSync } from 'node:fs'
import path from 'node:path'
import test from 'node:test'

import { tempDir } from '../../scripts/test-infra/test-tmpdir.mjs'
import {
  ANSWER_HOLD,
  CANCELLED_TITLE,
  QUESTION_TITLE_PREFIX,
  ask,
  cancel,
  listQuestions,
  operatorAsks,
  parseAnswer,
  readAnswered,
  resolve,
  relayPrompt,
  run,
  validateQuestions,
} from './orchestrate-ask.mjs'

const question = (header, over = {}) => ({
  question: `Merge the ${header} PR?`,
  header,
  multiSelect: false,
  options: [
    { label: 'A: merge (recommended)', description: 'Its park is policy only.' },
    { label: 'B: hold', description: 'Wait for the release.' },
  ],
  ...over,
})
const ORCHESTRATOR = '11111111-2222-3333-4444-555555555555'
const QUESTION_CHAT = 'aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee'

// A clock whose sleep only moves time on, so waiting on a dialog costs no wall time.
const fakeClock = () => {
  let at = 0
  return { now: () => at, sleep: (/** @type {number} */ ms) => void (at += ms) }
}

// A daemon behind the `boss` argv the helper sends. `delivery` is the state `chat send` reports;
// `deleteError` is what `chat delete` throws, if anything. `statuses` is what successive
// `boss chats` reads report for the question chat (the last repeats; null: the chat is gone).
function fakeBoss({
  delivery = 'DELIVERY_STATE_SUBMITTED',
  deleteError = null,
  /** @type {(string | null)[]} */ statuses = ['QUESTION'],
} = {}) {
  const calls = []
  let reads = 0
  const runBoss = (/** @type {string[]} */ args) => {
    calls.push(args)
    const verbs = args.filter((arg, i) => arg !== '--host' && args[i - 1] !== '--host')
    const [group, verb, target] = verbs
    if (group === 'chats') {
      const status = statuses[Math.min(reads++, statuses.length - 1)]
      const chats = status === null ? [] : [{ agent_session_id: QUESTION_CHAT, status }]
      return JSON.stringify({ chats })
    }
    assert.equal(group, 'chat')
    if (verb === 'new')
      return JSON.stringify({
        chat: { agent_session_id: QUESTION_CHAT, session_id: target, role: 'operator' },
      })
    if (verb === 'send')
      return JSON.stringify({
        agent_session_id: verbs[3],
        delivery: { delivered: true, delivery_state: delivery },
      })
    if (verb === 'delete') {
      if (deleteError) throw deleteError
      return JSON.stringify({ agent_session_id: target, deleted: true })
    }
    if (verb === 'rename') return `Chat ${target} renamed.`
    throw new Error(`unexpected boss call ${args.join(' ')}`)
  }
  return { runBoss, calls }
}

test('validateQuestions accepts one to four questions with options', () => {
  const four = ['Alpha', 'Beta', 'Gamma', 'Delta'].map((h) => question(h))
  assert.deepEqual(validateQuestions(four), four)
  assert.deepEqual(validateQuestions([question('Alpha')]), [question('Alpha')])
})

test('validateQuestions rejects what the question dialog cannot show', () => {
  const bad = {
    'not a list': { questions: 'x' },
    'no questions': [],
    'five questions': ['A', 'B', 'C', 'D', 'E'].map((h) => question(h)),
    'one option': [question('Alpha', { options: [question('Alpha').options[0]] })],
    'five options': [
      question('Alpha', {
        options: ['1', '2', '3', '4', '5'].map((label) => ({ label, description: 'd' })),
      }),
    ],
    'an unlabelled option': [
      question('Alpha', { options: [{ description: 'd' }, { label: 'B' }] }),
    ],
    'a long header': [question('Much too long a header')],
    'no question text': [question('Alpha', { question: ' ' })],
    'two questions under one header': [question('Alpha'), question('Alpha')],
    'a non-boolean multiSelect': [question('Alpha', { multiSelect: 'yes' })],
  }
  for (const [name, questions] of Object.entries(bad))
    assert.throws(() => validateQuestions(questions), /question/i, name)
})

const promptFor = (over = {}) =>
  relayPrompt({ replyTo: ORCHESTRATOR, id: 'merge-4012', questions: [question('Alpha')], ...over })

test('the relay prompt replies to the orchestrator chat under the question id', () => {
  const prompt = promptFor()
  // The only boss command it may run is the reply to the orchestrator chat.
  const commands = prompt.match(/\bboss\b[^\n`]*/g) ?? []
  assert.ok(commands.length > 0)
  for (const command of commands)
    assert.ok(
      command.startsWith(`boss chat send --json ${ORCHESTRATOR} 'ANSWER merge-4012: `),
      command,
    )
  // The answer the reply carries reads back under the same id.
  const message = `ANSWER merge-4012: ${JSON.stringify({ Alpha: 'A: merge (recommended)' })}`
  assert.deepEqual(parseAnswer(message), {
    id: 'merge-4012',
    answers: { Alpha: 'A: merge (recommended)' },
  })
})

test('the relay prompt asks exactly the given questions', () => {
  const questions = [question('Alpha'), question('Beta', { multiSelect: true })]
  const prompt = promptFor({ questions })
  const block = prompt.match(/```json\n([\s\S]*?)\n```/)
  assert.ok(block, 'the questions travel as one JSON block')
  assert.deepEqual(JSON.parse(block[1]), questions)
})

test('the relay prompt forbids acting on the answers and ends the chat’s work', () => {
  const prompt = promptFor()
  assert.match(prompt, /never act on the answers/i)
  assert.match(prompt, /then stop/i)
})

test('parseAnswer reads an ANSWER message back into its id and answers', () => {
  const answers = { Alpha: 'A: merge (recommended)', Beta: ['B: hold', 'Other: ask Sam'] }
  const message = `\n  ANSWER q-7: ${JSON.stringify(answers)}\n`
  assert.deepEqual(parseAnswer(message), { id: 'q-7', answers })
  // Text around the message, such as a delivery prefix, is ignored.
  assert.deepEqual(parseAnswer(`from chat x:\nANSWER q-7: {"Alpha":"B"}`), {
    id: 'q-7',
    answers: { Alpha: 'B' },
  })
})

test('parseAnswer rejects a message that is not an answer', () => {
  for (const message of [
    'please merge it',
    'ANSWER : {}',
    'ANSWER q-7 {"Alpha":"B"}',
    'ANSWER q-7: not json',
    'ANSWER q-7: ["B"]',
    'ANSWER q-7: {"Alpha": 3}',
  ])
    assert.throws(() => parseAnswer(message), /answer/i, message)
})

test('ask opens a question chat in the orchestrator’s session and relays the questions', () => {
  const boss = fakeBoss()
  const questions = [question('Alpha')]
  const result = ask({
    session: 'sess-1',
    replyTo: ORCHESTRATOR,
    id: 'merge-4012',
    questions,
    runBoss: boss.runBoss,
    clock: fakeClock(),
  })
  assert.deepEqual(result, { chat: QUESTION_CHAT, id: 'merge-4012' })
  const [create, send] = boss.calls
  assert.deepEqual(create, [
    'chat',
    'new',
    'sess-1',
    '--role',
    'operator',
    '--title',
    'question: merge-4012',
    '--agent',
    'claude',
    '--json',
  ])
  assert.deepEqual(send.slice(0, 4), ['chat', 'send', '--json', QUESTION_CHAT])
  assert.equal(send[4], relayPrompt({ replyTo: ORCHESTRATOR, id: 'merge-4012', questions }))
  // Then it only reads the chat until its dialog has stayed up; it never closes it.
  for (const call of boss.calls.slice(2)) assert.deepEqual(call, ['chats', '--json', 'sess-1'])
})

test('ask drives the daemon on another host', () => {
  const boss = fakeBoss()
  ask({
    session: 'sess-1',
    replyTo: ORCHESTRATOR,
    id: 'q1',
    questions: [question('Alpha')],
    host: 'build-host',
    topic: 'merges',
    runBoss: boss.runBoss,
    clock: fakeClock(),
  })
  for (const call of boss.calls) assert.deepEqual(call.slice(0, 2), ['--host', 'build-host'])
  assert.ok(boss.calls[0].includes('question: q1 · merges'))
})

test('ask closes the question chat when the relay prompt was not submitted', () => {
  const boss = fakeBoss({ delivery: 'DELIVERY_STATE_UNCONFIRMED' })
  assert.throws(
    () =>
      ask({
        session: 'sess-1',
        replyTo: ORCHESTRATOR,
        id: 'q1',
        questions: [question('Alpha')],
        runBoss: boss.runBoss,
        readPane: () => '',
      }),
    /DELIVERY_STATE_UNCONFIRMED/,
  )
  // A relay that might still raise the dialog later is closed, so a retry cannot ask twice.
  assert.deepEqual(boss.calls.at(-1), ['chat', 'delete', QUESTION_CHAT, '--json'])
})

test('ask refuses invalid questions before it opens a chat', () => {
  const boss = fakeBoss()
  assert.throws(() =>
    ask({ session: 's', replyTo: ORCHESTRATOR, id: 'q1', questions: [], runBoss: boss.runBoss }),
  )
  assert.throws(() =>
    ask({
      session: 's',
      replyTo: ORCHESTRATOR,
      id: 'two words',
      questions: [question('Alpha')],
      runBoss: boss.runBoss,
    }),
  )
  assert.deepEqual(boss.calls, [])
})

test('cancel closes the question chat', () => {
  const boss = fakeBoss()
  assert.deepEqual(cancel({ chat: QUESTION_CHAT, host: 'build-host', runBoss: boss.runBoss }), {
    chat: QUESTION_CHAT,
    closed: true,
  })
  assert.deepEqual(boss.calls, [
    ['--host', 'build-host', 'chat', 'delete', QUESTION_CHAT, '--json'],
  ])
})

test('cancel falls back to a cancel instruction on a boss without chat delete', () => {
  const old = Object.assign(new Error('Command failed'), {
    stderr: 'Error: unknown command "delete" for "boss chat"\n',
  })
  const boss = fakeBoss({ deleteError: old })
  assert.deepEqual(cancel({ chat: QUESTION_CHAT, runBoss: boss.runBoss }), {
    chat: QUESTION_CHAT,
    closed: false,
    fallback: 'cancel instruction sent and chat renamed',
  })
  const [, send, rename] = boss.calls
  assert.deepEqual(send.slice(0, 4), ['chat', 'send', '--json', QUESTION_CHAT])
  assert.deepEqual(rename, ['chat', 'rename', QUESTION_CHAT, CANCELLED_TITLE])
})

test('cancel reports any other delete failure', () => {
  const boss = fakeBoss({ deleteError: new Error('daemon unreachable') })
  assert.throws(() => cancel({ chat: QUESTION_CHAT, runBoss: boss.runBoss }), /unreachable/)
  assert.equal(boss.calls.length, 1)
})

test('the CLI asks from a questions file and prints the question chat', (t) => {
  const dir = tempDir('orchestrate-ask-', t)
  const file = path.join(dir, 'questions.json')
  writeFileSync(file, JSON.stringify([question('Alpha')]))
  const boss = fakeBoss()
  /** @type {string[]} */
  const out = []
  const argv = ['ask', '--session', 's', '--reply-to', ORCHESTRATOR, '--id', 'q1']
  const exit = run([...argv, '--questions', file], {
    runBoss: boss.runBoss,
    write: (text) => out.push(text),
    clock: fakeClock(),
  })
  assert.equal(exit, 0)
  assert.deepEqual(JSON.parse(out.join('')), { chat: QUESTION_CHAT, id: 'q1' })
  const asked = boss.calls.length
  // An unknown flag is refused before any boss call.
  const refused = run([...argv, '--questions', file, '--bogus'], {
    runBoss: boss.runBoss,
    write: () => {},
  })
  assert.notEqual(refused, 0)
  assert.equal(boss.calls.length, asked)
})

test('the CLI replies to the chat it runs in by default', (t) => {
  const dir = tempDir('orchestrate-ask-', t)
  const file = path.join(dir, 'questions.json')
  writeFileSync(file, JSON.stringify([question('Alpha')]))
  const boss = fakeBoss()
  const exit = run(['ask', '--id', 'q1', '--questions', file], {
    runBoss: boss.runBoss,
    write: () => {},
    clock: fakeClock(),
    env: { BOSS_SESSION_ID: 'sess-own', BOSS_AGENT_SESSION_ID: ORCHESTRATOR },
  })
  assert.equal(exit, 0)
  const [create, send] = boss.calls
  assert.equal(create[2], 'sess-own')
  assert.ok(send[4].includes(`boss chat send --json ${ORCHESTRATOR} 'ANSWER q1: `))
  // Outside a boss chat there is nothing to default to, so ask refuses before any call.
  const outside = fakeBoss()
  const refused = run(['ask', '--id', 'q1', '--questions', file], {
    runBoss: outside.runBoss,
    write: () => {},
    env: {},
  })
  assert.notEqual(refused, 0)
  assert.deepEqual(outside.calls, [])
})

test('the CLI parses an answer from its argument', () => {
  /** @type {string[]} */
  const out = []
  const exit = run(['parse-answer', '--message', 'ANSWER q1: {"Alpha":"B"}'], {
    runBoss: () => assert.fail('parse-answer needs no daemon'),
    write: (text) => out.push(text),
  })
  assert.equal(exit, 0)
  assert.deepEqual(JSON.parse(out.join('')), { id: 'q1', answers: { Alpha: 'B' } })
})

// A boss whose `chats --json` lists the orchestrator chat, two question chats and a repair chat.
function sessionBoss() {
  const calls = []
  const runBoss = (/** @type {string[]} */ args) => {
    calls.push(args)
    if (args[0] === 'chats')
      return JSON.stringify({
        chats: [
          { agent_session_id: ORCHESTRATOR, title: 'conductor', status: 'WORKING' },
          { agent_session_id: 'qchat-a', title: 'question: q-4158 · merges', status: 'WAITING' },
          { agent_session_id: 'qchat-b', title: 'question: q-12', status: 'IDLE' },
          { agent_session_id: 'other', title: 'repair: question: not mine', status: 'IDLE' },
        ],
      })
    if (args[0] === 'chat' && args[1] === 'delete')
      return JSON.stringify({ agent_session_id: args[2], deleted: true })
    throw new Error(`unexpected boss call ${args.join(' ')}`)
  }
  return { runBoss, calls }
}

test('ls lists only the question chats ask opened, with their question ids', () => {
  const boss = sessionBoss()
  assert.deepEqual(listQuestions({ session: 'sess-1', runBoss: boss.runBoss }), [
    { chat: 'qchat-a', id: 'q-4158', status: 'WAITING' },
    { chat: 'qchat-b', id: 'q-12', status: 'IDLE' },
  ])
})

test('resolve reads the answer and closes exactly the question chat that asked it', () => {
  const boss = sessionBoss()
  const result = resolve({
    message: 'ANSWER q-4158: {"bs #4158":"Merge it (Recommended)"}',
    session: 'sess-1',
    runBoss: boss.runBoss,
  })
  assert.deepEqual(result, {
    id: 'q-4158',
    answers: { 'bs #4158': 'Merge it (Recommended)' },
    closed: ['qchat-a'],
  })
  const deletes = boss.calls.filter((c) => c[0] === 'chat' && c[1] === 'delete').map((c) => c[2])
  assert.deepEqual(deletes, ['qchat-a'])
})

test('resolve still returns the answers when the question chat is already closed', () => {
  const boss = sessionBoss()
  const result = resolve({
    message: 'ANSWER q-99: {"x":"A"}',
    session: 'sess-1',
    runBoss: boss.runBoss,
  })
  assert.deepEqual(result.closed, [])
  assert.deepEqual(result.answers, { x: 'A' })
})

// A policy-parked PR row as the snapshot lists it.
const parkRow = (over = {}) => ({
  action: 'awaiting-operator',
  why: 'human-review:asks',
  repo: 'acme/app',
  pr: 41,
  head: 'abc1234def',
  title: 'Add the thing',
  session: 's41',
  ...over,
})
const NOW = Date.parse('2026-12-10T09:00:00Z')

test('an item answered through resolve is not asked again until the hold lapses', (t) => {
  const file = path.join(tempDir('orchestrate-answered-', t), 'answered.json')
  const rows = [parkRow(), parkRow({ pr: 42, session: 's42' })]
  const [batch] = operatorAsks({ rows, now: NOW }).batches
  resolve({
    message: `ANSWER ${batch.id}: {"#41":"Hold","#42":"Approve"}`,
    session: 'sess-1',
    runBoss: sessionBoss().runBoss,
    answeredFile: file,
    now: NOW,
  })
  const answered = readAnswered(file)
  assert.deepEqual(operatorAsks({ rows, answered, now: NOW + 60_000 }).unasked, [])
  const later = operatorAsks({ rows, answered, now: NOW + ANSWER_HOLD })
  assert.equal(later.unasked.length, 2)
})

test('every operator row kind becomes a question the dialog can show', () => {
  const rows = [
    parkRow(),
    parkRow({ repo: 'acme/web', session: 'w41' }),
    parkRow({ pr: 43, session: 's43', why: 'partial-build', finishChat: 'fin-1' }),
    parkRow({ action: 'ask-operator', pr: 44, session: 's44', why: 'draft held' }),
    parkRow({ action: 'repair', pr: 45, session: 's45' }),
  ]
  const operatorItems = [
    { extension: 'bs-orchestrate-audit', title: 'Access audit decisions', detail: '7 open' },
  ]
  const result = operatorAsks({ rows, operatorItems, now: NOW })
  // Every row waiting on the operator and every extension item; nothing an agent can move.
  assert.equal(result.unasked.length, 5)
  for (const batch of result.batches) {
    assert.deepEqual(validateQuestions(batch.questions), batch.questions)
    assert.equal(parseAnswer(`ANSWER ${batch.id}: {"x":"y"}`).id, batch.id)
  }
  // A batch id names its items, so the question chat asked for it covers each of them.
  const open = result.batches.map((batch, i) => ({ chat: `q${i}`, id: batch.id }))
  assert.deepEqual(operatorAsks({ rows, operatorItems, open, now: NOW }).unasked, [])
})

test('the ask command a batch carries opens its question chat', (t) => {
  const dir = tempDir('orchestrate-batch-', t)
  const [batch] = operatorAsks({ rows: [parkRow()], dir, now: NOW }).batches
  // `node <script> ask --id <id> --questions <file> --topic …`
  const argv = batch.next.split(' ').slice(2, 7)
  const boss = fakeBoss()
  const exit = run(argv, {
    runBoss: boss.runBoss,
    write: () => {},
    clock: fakeClock(),
    env: { BOSS_SESSION_ID: 'sess-own', BOSS_AGENT_SESSION_ID: ORCHESTRATOR },
  })
  assert.equal(exit, 0)
  const [create] = boss.calls
  assert.ok(
    create.some((arg) => arg.startsWith(`${QUESTION_TITLE_PREFIX}${batch.id}`)),
    create.join(' '),
  )
})

const askWith = (
  /** @type {(string | null)[]} */ statuses,
  /** @type {Record<string, unknown>} */ extra = {},
  /** @type {Parameters<typeof fakeBoss>[0]} */ bossOptions = {},
) => {
  const boss = fakeBoss({ statuses, ...bossOptions })
  const attempt = () =>
    ask({
      session: 'sess-1',
      replyTo: ORCHESTRATOR,
      id: 'q1',
      questions: [question('Alpha')],
      runBoss: boss.runBoss,
      clock: fakeClock(),
      readPane: () => '',
      ...extra,
    })
  return { boss, attempt }
}
const closedLast = (/** @type {string[][]} */ calls) =>
  assert.deepEqual(calls.at(-1), ['chat', 'delete', QUESTION_CHAT, '--json'])

test('ask fails and closes the chat when its dialog never appears', () => {
  const { boss, attempt } = askWith(['WORKING', 'IDLE'])
  assert.throws(attempt, /no dialog.*NOT asked/)
  closedLast(boss.calls)
})

// The pane a failed question chat left behind: the agent refused instead of opening the dialog.
const refusedPane = `${Array.from({ length: 60 }, (_, i) => `older row ${i}`).join('\n')}\n\nI can't open that dialog here.\nReply sent as text instead.\n`

test('ask puts the dead chat’s pane tail in its error before it closes the chat', () => {
  /** @type {{ chat: string, host?: string }[]} */
  const reads = []
  /** @type {boolean[]} */
  const closedBeforeRead = []
  const { boss, attempt } = askWith(['WORKING', 'IDLE'], {
    host: 'build-host',
    readPane: (/** @type {{ chat: string, host?: string }} */ target) => {
      reads.push(target)
      closedBeforeRead.push(boss.calls.some((call) => call.includes('delete')))
      return refusedPane
    },
  })
  assert.throws(attempt, (error) => {
    const message = /** @type {Error} */ (error).message
    assert.match(message, /no dialog.*NOT asked/)
    assert.ok(message.includes("I can't open that dialog here."), message)
    assert.ok(message.includes('Reply sent as text instead.'), message)
    // Only the last 30 non-empty rows come back.
    assert.ok(message.includes('older row 59'), message)
    assert.ok(!message.includes('older row 29\n'), message)
    return true
  })
  assert.deepEqual(reads, [{ chat: QUESTION_CHAT, host: 'build-host' }])
  assert.deepEqual(closedBeforeRead, [false])
  assert.deepEqual(boss.calls.at(-1)?.slice(-3), ['delete', QUESTION_CHAT, '--json'])
})

test('ask reads the pane when the relay prompt was not submitted too', () => {
  const { boss, attempt } = askWith(
    ['QUESTION'],
    { readPane: () => refusedPane },
    {
      delivery: 'DELIVERY_STATE_UNCONFIRMED',
    },
  )
  assert.throws(attempt, /DELIVERY_STATE_UNCONFIRMED[^]*Reply sent as text instead\./)
  closedLast(boss.calls)
})

test('ask still surfaces its own error and closes the chat when the pane cannot be read', () => {
  const { boss, attempt } = askWith(['WORKING', 'IDLE'], {
    readPane: () => {
      throw new Error('no tmux pane for chat')
    },
  })
  assert.throws(attempt, (error) => {
    const message = /** @type {Error} */ (error).message
    assert.match(
      message,
      /^question chat \S+ showed no dialog within 120s \(status IDLE\); it is closed and the operator was NOT asked$/,
    )
    return true
  })
  closedLast(boss.calls)
})

test('the CLI prints the pane tail of a question chat that never showed its dialog', (t) => {
  const file = path.join(tempDir('orchestrate-ask-', t), 'questions.json')
  writeFileSync(file, JSON.stringify([question('Alpha')]))
  const boss = fakeBoss({ statuses: ['WORKING', 'IDLE'] })
  const stderr = []
  const original = process.stderr.write
  process.stderr.write = (/** @type {string} */ text) => (stderr.push(text), true)
  let exit
  try {
    exit = run(
      ['ask', '--session', 's', '--reply-to', ORCHESTRATOR, '--id', 'q1', '--questions', file],
      {
        runBoss: boss.runBoss,
        write: () => {},
        clock: fakeClock(),
        readPane: () => refusedPane,
      },
    )
  } finally {
    process.stderr.write = original
  }
  assert.equal(exit, 1)
  assert.match(stderr.join(''), /NOT asked[^]*Reply sent as text instead\./)
})

test('ask fails when the question chat is reaped while its dialog waits', () => {
  for (const gone of ['STOPPED', null, 'UNSPECIFIED']) {
    const { boss, attempt } = askWith(['WORKING', 'QUESTION', 'QUESTION', gone])
    assert.throws(attempt, /before the operator answered.*NOT asked/, String(gone))
    closedLast(boss.calls)
  }
})

test('ask succeeds once the dialog has stayed up, or the operator answered it', () => {
  for (const statuses of [
    ['WORKING', 'QUESTION'],
    ['QUESTION', 'WORKING'],
  ]) {
    const { boss, attempt } = askWith(statuses)
    assert.deepEqual(attempt(), { chat: QUESTION_CHAT, id: 'q1' })
    assert.ok(!boss.calls.some((call) => call[1] === 'delete'), statuses.join(','))
  }
})

test('the CLI exits non-zero when the operator never saw the question', (t) => {
  const file = path.join(tempDir('orchestrate-ask-', t), 'questions.json')
  writeFileSync(file, JSON.stringify([question('Alpha')]))
  const boss = fakeBoss({ statuses: ['QUESTION', 'STOPPED'] })
  /** @type {string[]} */
  const out = []
  const argv = ['ask', '--session', 's', '--reply-to', ORCHESTRATOR, '--id', 'q1']
  const exit = run([...argv, '--questions', file], {
    runBoss: boss.runBoss,
    write: (text) => out.push(text),
    clock: fakeClock(),
    readPane: () => '',
  })
  assert.equal(exit, 1)
  assert.deepEqual(out, [])
  closedLast(boss.calls)
})

test('a finish chat that parks again on the same head is asked again despite the earlier answer', (t) => {
  const file = path.join(tempDir('orchestrate-answered-', t), 'answered.json')
  const partial = (finishChat) => parkRow({ why: 'partial-build', finishChat, head: 'abc1234def' })
  const [batch] = operatorAsks({ rows: [partial('fin-aaaa1111')], now: NOW }).batches
  resolve({
    message: `ANSWER ${batch.id}: {"#41":"Retry finish"}`,
    session: 'sess-1',
    runBoss: sessionBoss().runBoss,
    answeredFile: file,
    now: NOW,
  })
  const answered = readAnswered(file)
  const later = NOW + 60_000
  assert.deepEqual(
    operatorAsks({ rows: [partial('fin-aaaa1111')], answered, now: later }).unasked,
    [],
  )
  // The retry's own finish chat ended with the park standing and the head unchanged.
  const retried = operatorAsks({ rows: [partial('fin-bbbb2222')], answered, now: later })
  assert.deepEqual(
    retried.unasked.map((item) => item.ref),
    ['app#41'],
  )
  assert.deepEqual(validateQuestions(retried.batches[0].questions), retried.batches[0].questions)
})
