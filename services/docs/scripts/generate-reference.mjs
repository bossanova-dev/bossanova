#!/usr/bin/env node
// Writes the command line, MCP and API reference into docs/generated/ before a
// build. The pages are not committed: reference/surface.json (made by
// `boss gen-docs-reference`) and the OpenAPI file are the source, and
// reference/{api,operations}.json hold the wording a person writes.

import { cp, mkdir, readFile, rm, writeFile } from 'node:fs/promises'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import yaml from 'js-yaml'
import { apiPages, checkCoverage } from './reference/api.mjs'
import { cliPages } from './reference/cli.mjs'
import { mcpPages } from './reference/mcp.mjs'

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const SECTIONS = { cli: 'Command line', mcp: 'MCP tools', api: 'API' }

export async function loadReference(root = ROOT) {
  const read = (path) => readFile(join(root, path), 'utf8')
  const [surface, api, operations, spec, apiIntro, gateway, admission] = await Promise.all([
    read('reference/surface.json').then(JSON.parse),
    read('reference/api.json').then(JSON.parse),
    read('reference/operations.json').then(JSON.parse),
    read('openapi/bossanova.v1.openapi.yaml').then((text) => yaml.load(text)),
    read('reference/api-intro.md'),
    read('../mcp-gateway/internal/adapter/proxybackend/tools.go'),
    read('../../lib/bossalib/kit/daemoncaps/admission.go'),
  ])
  const proxiable = gateway.match(/ProxiableTools = map\[string\]bool\{([\s\S]*?)\n\}/)?.[1]
  const hostedTools = new Set(
    [...(proxiable ?? '').matchAll(/"([a-z_]+)":\s*true/g)].map((match) => match[1]),
  )
  if (hostedTools.size === 0)
    throw new Error('found no hosted tools in the MCP gateway: did ProxiableTools move?')
  const signedCommands = new Set(
    [...admission.matchAll(/"([a-z_]+)":\s*\{class: AdmitSigned(?:Sealed)?\}/g)].map(
      (match) => match[1],
    ),
  )
  if (signedCommands.size === 0)
    throw new Error('found no signed commands in daemoncaps/admission.go')
  return {
    signedCommands,
    surface,
    api,
    operations,
    apiIntro,
    hostedTools,
    schemas: spec.components.schemas,
    version: spec.info.version,
  }
}

async function main() {
  const data = await loadReference()
  const problems = checkCoverage(data)
  if (problems.length) throw new Error(`the reference is out of date:\n  ${problems.join('\n  ')}`)

  const out = join(ROOT, 'docs/generated')
  await rm(out, { recursive: true, force: true })
  const pages = [...cliPages(data), ...mcpPages(data), ...apiPages(data)]
  for (const [index, [directory, label]] of Object.entries(SECTIONS).entries()) {
    await mkdir(join(out, directory), { recursive: true })
    await writeFile(
      join(out, directory, '_category_.json'),
      JSON.stringify({ label, position: index + 1 }),
    )
  }
  await Promise.all(pages.map((page) => writeFile(join(out, page.file), `${page.body}\n`)))
  await cp(join(ROOT, 'openapi/bossanova.v1.openapi.yaml'), join(ROOT, 'static/openapi.yaml'))
  console.log(`[generate-reference] wrote ${pages.length} pages`)
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch((error) => {
    console.error(error.message)
    process.exitCode = 1
  })
}
