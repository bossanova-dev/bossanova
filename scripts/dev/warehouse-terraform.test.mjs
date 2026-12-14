// BOS-1317: pin the shape of the dbt warehouse's Terraform. `terraform validate`
// proves the configuration parses; it cannot prove the warehouse login sits on the
// EXISTING shared instance (Bossanova must never create or alter that instance), nor
// that no plan can change a live login's password: since the Terraform Cloud exit the
// passwords come from Secret Manager variables, Terraform sets one only when it creates
// the login, and no password leaves Terraform as an output (infra/README.md).

import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'

const moduleURL = new URL('../../infra/modules/gcp-sql/main.tf', import.meta.url)
const moduleOutputsURL = new URL('../../infra/modules/gcp-sql/outputs.tf', import.meta.url)
const rootOutputsURL = new URL('../../infra/environments/outputs.tf', import.meta.url)
const rootMainURL = new URL('../../infra/environments/main.tf', import.meta.url)
const rootVariablesURL = new URL('../../infra/environments/variables.tf', import.meta.url)

// Returns the body of the first top-level `<kind> "<a>" ["<b>"] {` block, matched by
// brace depth so nested blocks stay inside it.
export function terraformBlock(source, header) {
  const start = source.indexOf(`${header} {`)
  assert.notEqual(start, -1, `block not found: ${header}`)
  let depth = 0
  for (let i = source.indexOf('{', start); i < source.length; i++) {
    if (source[i] === '{') depth++
    if (source[i] === '}' && --depth === 0) return source.slice(start, i + 1)
  }
  assert.fail(`unterminated block: ${header}`)
}

test('the warehouse user is created on the existing instance data source', async () => {
  const source = await readFile(moduleURL, 'utf8')
  const user = terraformBlock(source, 'resource "google_sql_user" "warehouse"')
  assert.match(user, /instance\s*=\s*data\.google_sql_database_instance\.bosso_existing\[0\]\.name/)
  assert.match(user, /name\s*=\s*var\.warehouse_database_user/)
  assert.match(user, /count\s*=\s*var\.enabled \? 1 : 0/)
  assert.doesNotMatch(source, /resource\s+"google_sql_database_instance"/)
})

test('every login takes its password from a variable and never has it changed by a plan', async () => {
  const source = await readFile(moduleURL, 'utf8')
  const logins = {
    bosso: 'var.database_password',
    posthog_export: 'var.posthog_export_database_password',
    warehouse: 'var.warehouse_database_password',
  }
  for (const [name, variable] of Object.entries(logins)) {
    const user = terraformBlock(source, `resource "google_sql_user" "${name}"`)
    assert.match(user, new RegExp(`password\\s*=\\s*${variable.replace('.', '\\.')}\\n`), name)
    assert.match(user, /ignore_changes\s*=\s*\[password\]/, name)
    assert.match(user, /prevent_destroy\s*=\s*true/, name)
  }
  assert.doesNotMatch(source, /random_password|random_id/)
})

test('the warehouse and export passwords are long, sensitive and free of special characters', async () => {
  const source = await readFile(rootVariablesURL, 'utf8')
  for (const name of ['warehouse_database_password', 'posthog_export_database_password']) {
    const variable = terraformBlock(source, `variable "${name}"`)
    assert.match(variable, /sensitive\s*=\s*true/, name)
    assert.match(variable, /\^\[A-Za-z0-9\]\{32,\}\$/, name)
    assert.doesNotMatch(variable, /default\s*=/, name)
  }
})

test('no password, token or admin URL is a Terraform output', async () => {
  for (const url of [moduleOutputsURL, rootOutputsURL]) {
    const source = await readFile(url, 'utf8')
    const names = [...source.matchAll(/^output "([a-z0-9_]+)"/gm)].map((m) => m[1])
    assert.ok(names.length > 0, url.pathname)
    for (const name of names)
      assert.doesNotMatch(name, /password|token|admin_url|kestra_secret/, name)
  }
})

// BOS-1319: the PostHog batch-export user. It must sit on the existing instance,
// exist only in production (an internet-reachable password user nothing uses would
// be pure exposure), and never leak its host or password through a plain output.

test('the PostHog export user is created on the existing instance, gated by its flag', async () => {
  const source = await readFile(moduleURL, 'utf8')
  const user = terraformBlock(source, 'resource "google_sql_user" "posthog_export"')
  assert.match(user, /instance\s*=\s*data\.google_sql_database_instance\.bosso_existing\[0\]\.name/)
  assert.match(user, /name\s*=\s*var\.posthog_export_database_user/)
  assert.match(user, /count\s*=\s*var\.enabled && var\.posthog_export_enabled \? 1 : 0/)
})

test('the PostHog export is enabled only in production', async () => {
  const source = await readFile(rootMainURL, 'utf8')
  const lines = source.split('\n').filter((line) => /^\s*posthog_export_enabled\s*=/.test(line))
  // One local definition plus the module argument that passes it on.
  assert.equal(lines.length, 2, lines.join('\n'))
  assert.match(lines[0], /=\s*local\.gcp_sql_enabled && local\.env == "production"$/)
  assert.match(lines[1], /=\s*local\.posthog_export_enabled$/)
})

test('the module exposes the public IP only as a sensitive output', async () => {
  const source = await readFile(moduleOutputsURL, 'utf8')
  assert.match(terraformBlock(source, 'output "database_public_ip"'), /sensitive\s*=\s*true/)
})

test('the PostHog batch-export host output is sensitive', async () => {
  const source = await readFile(rootOutputsURL, 'utf8')
  const output = terraformBlock(source, 'output "posthog_batch_export_host"')
  assert.match(output, /sensitive\s*=\s*true/)
  assert.match(output, /local\.posthog_export_enabled \?/)
})

test('the PostHog batch-export configuration names the raw_posthog landing tables', async () => {
  const source = await readFile(rootOutputsURL, 'utf8')
  const output = terraformBlock(source, 'output "posthog_batch_export_configuration"')
  assert.match(output, /schema\s*=\s*"raw_posthog"/)
  assert.match(output, /events_table\s*=\s*"events"/)
  assert.match(output, /persons_table\s*=\s*"persons"/)
  assert.match(output, /user\s*=\s*module\.gcp_sql\.posthog_export_database_user/)
  assert.match(output, /local\.posthog_export_enabled \?[\s\S]*: null/)
  // Non-secret by design, so no password or host may ride along in it.
  assert.doesNotMatch(output, /password|public_ip/)
})

test('terraformBlock rejects a missing block so a rename cannot pass vacuously', () => {
  assert.throws(() => terraformBlock('output "other" {}', 'output "absent"'), /block not found/)
})
