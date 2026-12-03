#!/usr/bin/env node

// Writes the Mac app's copy of the web's design world: the sessions, machines, repositories,
// organizations, members, notes, schedules, agent accounts, viewer devices, views, chats and
// transcripts the web's design fixture (services/web/e2e/fixtures/designFixture.ts) shows. It runs
// the web's own fake API (services/web/e2e/fakes/api.ts) on that fixture, with the clock frozen at
// DESIGN_NOW as the e2e tests freeze it, and records each response as protobuf JSON. The Mac's fake
// backend decodes them with the same mapping its cloud backend uses, so both apps draw the same
// sessions, derived the same way. `--check` exits 1 when the recorded world no longer matches.

import { readFileSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { parseArgs } from 'node:util'

import { isMainModule } from '../../skills-toolbox/main-module.mjs'

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..')
const WEB = path.join(ROOT, 'services/web')
export const TARGET = 'lib/bossanova-kit/Sources/BossClient/Resources/design-world.json'

/**
 * Loads a module through the web app's Vite, which resolves its `~/` aliases and TypeScript.
 * @returns {Promise<{ load: (id: string) => Promise<any>, close: () => Promise<void> }>}
 */
async function webModules() {
  const vite = await import(
    pathToFileURL(createRequire(path.join(WEB, 'package.json')).resolve('vite')).href
  )
  const server = await vite.createServer({
    root: WEB,
    configFile: path.join(WEB, 'vite.config.ts'),
    server: { middlewareMode: true },
    appType: 'custom',
    logLevel: 'error',
  })
  return { load: (id) => server.ssrLoadModule(id), close: () => server.close() }
}

/**
 * Every generated message schema, by type name, for writing responses as protobuf JSON.
 * @param {(id: string) => Promise<any>} load
 */
async function schemas(load) {
  const protobuf = await load('@bufbuild/protobuf')
  const files = ['models', 'orchestrator', 'stream', 'daemon'].map(
    (f) => `/src/gen/bossanova/v1/${f}_pb.ts`,
  )
  const all = []
  for (const file of files) {
    const mod = await load(file)
    for (const value of Object.values(mod)) {
      if (value && typeof value === 'object' && value.kind === 'message') all.push(value)
    }
  }
  const registry = protobuf.createRegistry(...all)
  return (/** @type {any} */ message) =>
    protobuf.toJson(registry.getMessage(message.$typeName), message, { registry })
}

/** A Web Storage stand-in that keeps nothing between runs. */
function memoryStorage() {
  const items = new Map()
  return {
    getItem: (/** @type {string} */ k) => items.get(k) ?? null,
    setItem: (/** @type {string} */ k, /** @type {string} */ v) => void items.set(k, String(v)),
    removeItem: (/** @type {string} */ k) => void items.delete(k),
  }
}

/**
 * The design world, as the Mac's fake backend reads it.
 * @param {(id: string) => Promise<any>} load
 */
export async function record(load) {
  const { designFixture, DESIGN_NOW } = await load('/e2e/fixtures/designFixture.ts')
  // The fake reads its fixture from the page's window and stamps times from the page's clock.
  Object.assign(globalThis, {
    window: globalThis,
    bossanovaE2e: designFixture,
    localStorage: memoryStorage(),
    sessionStorage: memoryStorage(),
  })
  Date.now = () => DESIGN_NOW
  const toJson = await schemas(load)
  const api = (await load('/e2e/fakes/api.ts')).createApi(async () => 'design-world')

  // With the archived sessions, which the Mac's fake keeps apart for its Trash.
  const sessions = await api.proxyListSessions({ includeArchived: true })
  const chats = {}
  const transcripts = {}
  for (const s of sessions.sessions) {
    const stream = api.proxyStreamChats({ sessionId: s.id })
    const first = await stream[Symbol.asyncIterator]().next()
    if (first.done) continue
    chats[s.id] = toJson(first.value)
    // ProxyChatListEvent's first event is its snapshot, in the `event` oneof.
    const snapshot = first.value.event?.case === 'snapshot' ? first.value.event.value : null
    for (const chat of snapshot?.chats ?? []) {
      const t = await api.proxyGetChatTranscript({
        sessionId: s.id,
        agentSessionId: chat.agentSessionId,
        shouldIncludeActivity: true,
      })
      transcripts[`${s.id}/${chat.agentSessionId}`] = toJson(t)
    }
  }
  // The organization settings pages draw the first organization's members, notes and quota.
  const organizations = await api.listOrganizations({})
  const organizationId = organizations.organizations[0]?.id ?? ''
  // The Agent accounts page reads every online daemon's accounts and the shared registry.
  const daemons = await api.listDaemons({})
  const agentAccounts = {}
  for (const d of daemons.daemons.filter((d) => d.online)) {
    agentAccounts[d.daemonId] = toJson(
      await api.proxyManageListAgentAccounts({ daemonId: d.daemonId }),
    )
  }
  return {
    now: new Date(DESIGN_NOW).toISOString(),
    sessions: toJson(sessions),
    daemons: toJson(daemons),
    repos: toJson(await api.proxyListReposAggregated({})),
    organizations: toJson(organizations),
    members: toJson(await api.listOrganizationMembers({ organizationId })),
    notes: toJson(await api.listOrganizationNotes({ organizationId, pageSize: 200 })),
    noteQuota: toJson(await api.getOrganizationNoteQuota({ organizationId })),
    cronJobs: toJson(await api.proxyListCronJobs({})),
    favorites: toJson(await api.listFavorites({})),
    savedViews: toJson(await api.listSavedViews({})),
    syncedAccounts: toJson(await api.listSyncedAgentAccounts({})),
    // The browsers the person registered for encrypted terminals, which the Mac approves.
    viewerDevices: toJson(await api.listViewerDevices({})),
    agentAccounts,
    chats,
    transcripts,
  }
}

async function main() {
  const { values } = parseArgs({
    options: { check: { type: 'boolean', default: false } },
    strict: true,
  })
  const modules = await webModules()
  let json
  try {
    json = `${JSON.stringify(await record(modules.load), null, 1)}\n`
  } finally {
    await modules.close()
  }
  const target = path.join(ROOT, TARGET)
  if (values.check) {
    let current = ''
    try {
      current = readFileSync(target, 'utf8')
    } catch {}
    if (current !== json) {
      console.error(
        `${TARGET} is out of date with the web's design fixture; run make macos-design-world`,
      )
      process.exitCode = 1
    }
    return
  }
  writeFileSync(target, json)
}

if (isMainModule(import.meta.url)) await main()
