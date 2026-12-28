import { cell, fence, frontmatter, mdx, publicText, table } from './text.mjs'
import { equivalents } from './links.mjs'

const BASE = 'https://orchestrator.bossanova.dev/bossanova.v1.OrchestratorService'
const PLAN = {
  CLOUD: 'a paid Cloud plan',
  CLOUD_REQUESTED_ORGANIZATION: 'a paid Cloud plan for the organization you name',
}
// Fields only an app with its own encryption keys fills in.
const PRIVATE_FIELD = /^sealed|Sealed|envelope|ciphertext|contentKey|signature/i
const SCHEMA_PREFIX = 'bossanova.v1.'

// The daemon's name for a command, where it is not the method name in snake case.
const COMMANDS = {
  StopSession: 'stop',
  PauseSession: 'pause',
  ResumeSession: 'resume',
  MergeSession: 'merge',
  ArchiveSession: 'archive',
  TransferSession: 'transfer',
  AttachSession: 'attach',
  SwitchSessionAgentAccount: 'switch_account',
  AddAgentAccount: 'add_account',
  UpdateAgentAccount: 'update_account',
  RefreshAgentAccount: 'refresh_account',
  RemoveAgentAccount: 'remove_account',
  TestAgentAccount: 'test_account',
}

/** Whether a computer that requires encryption wants this call signed by an approved device. */
function needsApprovedDevice(name, data) {
  const bare = name.replace(/^Proxy/, '')
  const command =
    COMMANDS[bare] ??
    bare
      .replace('GitHub', 'Github')
      .replace(/(?<=[a-z0-9])[A-Z]/g, (letter) => `_${letter}`)
      .toLowerCase()
  return data.signedCommands.has(command)
}

/** `Repo.Status` → `repo-status`. A dot in a heading's id would end the id. */
const anchorOf = (name) => name.toLowerCase().replaceAll('.', '-')

function refName(ref) {
  return ref.replace('#/components/schemas/', '')
}

function describeType(schema, data) {
  if (schema.$ref) {
    const name = refName(schema.$ref)
    if (name.startsWith('google.protobuf.Timestamp')) return 'time (RFC 3339)'
    if (name.startsWith('google.protobuf.Duration')) return 'duration, such as `"30s"`'
    if (!name.startsWith(SCHEMA_PREFIX)) return 'object'
    const target = data.schemas[name]
    const short = name.slice(SCHEMA_PREFIX.length)
    return `[${short}](/reference/api/objects#${anchorOf(short)})`
  }
  for (const key of ['oneOf', 'anyOf', 'allOf']) {
    const option = schema[key]?.find((candidate) => candidate.type !== 'null')
    if (option) return describeType(option, data)
  }
  const type = [].concat(schema.type ?? 'object').find((candidate) => candidate !== 'null')
  if (type === 'array') return `list of ${describeType(schema.items ?? {}, data)}`
  if (type === 'object' && schema.additionalProperties) return 'map'
  if (type === 'integer' || type === 'number') return 'number'
  if (type === 'string' && schema.format === 'byte') return 'text (base64)'
  return { string: 'text', boolean: 'true or false', object: 'object' }[type] ?? type
}

function fieldsOf(name, data) {
  const schema = data.schemas[SCHEMA_PREFIX + name]
  const own = Object.entries(schema?.properties ?? {})
  const choices = (schema?.oneOf ?? schema?.anyOf ?? []).flatMap((choice) =>
    Object.entries(choice.properties ?? {}),
  )
  const nested = (schema?.allOf ?? []).flatMap((part) => [
    ...Object.entries(part.properties ?? {}),
    ...(part.oneOf ?? part.anyOf ?? []).flatMap((choice) =>
      Object.entries(choice.properties ?? {}),
    ),
  ])
  return [...new Map([...own, ...choices, ...nested])].filter(
    ([field, value]) => !PRIVATE_FIELD.test(field) && !value.deprecated,
  )
}

function fieldTable(name, data) {
  return table(
    ['Field', 'Type', 'What it is'],
    fieldsOf(name, data).map(([field, schema]) => [
      `\`${field}\``,
      describeType(schema, data),
      cell(publicText(schema.description ?? '')) || ' ',
    ]),
  )
}

function refsIn(value, found = new Set()) {
  if (Array.isArray(value)) for (const item of value) refsIn(item, found)
  else if (value && typeof value === 'object') {
    if (typeof value.$ref === 'string') found.add(refName(value.$ref))
    for (const item of Object.values(value)) refsIn(item, found)
  }
  return found
}

/** Every named object the documented methods reach, so none of the type links dangles. */
function reachable(methods, data) {
  const queue = methods.flatMap((name) => [`${name}Request`, `${name}Response`])
  const roots = new Set(queue)
  const found = new Set()
  const seen = new Set()
  while (queue.length) {
    const name = queue.pop()
    if (seen.has(name)) continue
    seen.add(name)
    if (!roots.has(name)) found.add(name)
    const schema = data.schemas[SCHEMA_PREFIX + name]
    const fields = schema?.enum ? [] : fieldsOf(name, data).map(([, value]) => value)
    for (const ref of refsIn(fields)) {
      if (!ref.startsWith(SCHEMA_PREFIX)) continue
      const target = ref.slice(SCHEMA_PREFIX.length)
      // One method's request can be a field of another's, and is linked to like any object.
      if (roots.has(target)) found.add(target)
      queue.push(target)
    }
  }
  return [...found].sort()
}

function sampleBody(name, data) {
  const body = {}
  for (const [field, schema] of fieldsOf(`${name}Request`, data)) {
    const types = [].concat(schema.type ?? [])
    if (
      types.includes('null') ||
      schema.$ref ||
      field === 'organizationId' ||
      /^page|Token$/.test(field)
    )
      continue
    if (types.includes('string')) body[field] = `<${field}>`
    if (Object.keys(body).length === 3) break
  }
  return body
}

function methodSection(name, summary, data) {
  const procedure = data.surface.procedures.find((candidate) => candidate.name === name)
  const facts = []
  if (procedure.permission && procedure.permission !== 'none')
    facts.push(`Permission: \`${procedure.permission}\`.`)
  if (PLAN[procedure.entitlement]) facts.push(`Needs ${PLAN[procedure.entitlement]}.`)
  if (needsApprovedDevice(name, data)) {
    facts.push('Needs an [approved device](/reference/api#approved-devices) by default.')
  }
  if (procedure.level === 'ORG_OWNER') facts.push('Organization owners only.')
  const parts = [`## ${name} {#${name.toLowerCase()}}`, mdx(summary), facts.join(' ')]
  if (procedure.isStreaming) {
    parts.push(
      'This method streams, so call it with a [Connect client](/reference/api#streaming) instead of plain `curl`.',
    )
  } else {
    const body = JSON.stringify(sampleBody(name, data))
    parts.push(
      fence(
        'bash',
        `curl ${BASE}/${name} \\\n  -H "Authorization: Bearer $BOSSANOVA_TOKEN" \\\n  -H "Content-Type: application/json" \\\n  -H "Connect-Protocol-Version: 1" \\\n  -H "Bossanova-Version: ${data.version}" \\\n  -d '${body}'`,
      ),
    )
  }
  const request = fieldTable(`${name}Request`, data)
  parts.push(request ? `**You send**\n\n${request}` : 'You send an empty object.')
  const response = fieldTable(`${name}Response`, data)
  if (response) parts.push(`**You get back**\n\n${response}`)
  else if (!procedure.isStreaming) parts.push('You get back an empty object.')
  const same = equivalents({ api: name }, data)
  if (same) parts.push(same)
  return parts.filter(Boolean).join('\n\n')
}

function objectSection(name, data) {
  const schema = data.schemas[SCHEMA_PREFIX + name]
  const parts = [`## ${name} {#${anchorOf(name)}}`]
  if (schema?.enum) {
    parts.push(
      `One of: ${schema.enum
        .filter((value) => typeof value === 'string' && !/_UNSPECIFIED$/.test(value))
        .map((value) => `\`${value}\``)
        .join(', ')}.`,
    )
  } else {
    parts.push(fieldTable(name, data) || 'No fields.')
  }
  return parts.join('\n\n')
}

export function apiPages(data) {
  const { groups } = data.api
  const pages = groups.map((group, index) => ({
    file: `api/${group.slug}.md`,
    body: [
      frontmatter({
        title: `API: ${group.title.toLowerCase()}`,
        sidebar_label: group.title,
        sidebar_position: index + 2,
        description: `Bossanova API methods for ${group.title.toLowerCase()}, with fields, permissions and curl examples.`,
        slug: `/reference/api/${group.slug}`,
        custom_edit_url: null,
      }),
      mdx(group.intro),
      ...Object.entries(group.methods).map(([name, summary]) => methodSection(name, summary, data)),
    ].join('\n\n'),
  }))
  const methods = groups.flatMap((group) => Object.keys(group.methods))
  const objects = {
    file: 'api/objects.md',
    body: [
      frontmatter({
        title: 'API objects',
        sidebar_label: 'Objects',
        sidebar_position: groups.length + 2,
        description: 'The objects and fixed values that API requests and responses share.',
        slug: '/reference/api/objects',
        custom_edit_url: null,
        toc_max_heading_level: 2,
      }),
      'Requests and responses are built from these. Each method links to the ones it uses.',
      ...reachable(methods, data).map((name) => objectSection(name, data)),
    ].join('\n\n'),
  }
  const list = groups.flatMap((group) => [
    `## ${group.title} {#methods-${group.slug}}`,
    table(
      ['Method', 'What it does'],
      Object.entries(group.methods).map(([name, summary]) => [
        `[\`${name}\`](/reference/api/${group.slug}#${name.toLowerCase()})`,
        cell(summary),
      ]),
    ),
  ])
  const index = {
    file: 'api/index.md',
    body: [
      frontmatter({
        title: 'API reference',
        sidebar_label: 'Overview',
        sidebar_position: 1,
        description:
          'Call the Bossanova API: get a token, make a first request, and find every method.',
        slug: '/reference/api',
        custom_edit_url: null,
      }),
      data.apiIntro.replaceAll('{{version}}', data.version).trim(),
      ...list,
    ].join('\n\n'),
  }
  return [index, ...pages, objects]
}

/** Fails when a method is neither documented nor listed as internal, or is listed but gone. */
export function checkCoverage(data) {
  const documented = new Set(data.api.groups.flatMap((group) => Object.keys(group.methods)))
  const internal = new Set(Object.values(data.api.internal).flat())
  const real = new Set(data.surface.procedures.map((procedure) => procedure.name))
  const problems = []
  for (const { name, level } of data.surface.procedures) {
    if (!documented.has(name) && !internal.has(name) && !level.startsWith('DAEMON')) {
      problems.push(
        `${name} is a new API method: describe it in reference/api.json, or list it under "internal"`,
      )
    }
  }
  for (const name of [...documented, ...internal]) {
    if (!real.has(name))
      problems.push(`${name} is in reference/api.json but the API has no such method`)
  }
  const cli = new Set(
    data.surface.groups.flatMap((group) => group.commands.map((command) => command.path)),
  )
  const tools = new Set(data.surface.tools.map((tool) => tool.name))
  for (const operation of data.operations) {
    if (operation.cli && !cli.has(operation.cli))
      problems.push(`operations.json names a missing command: ${operation.cli}`)
    if (operation.mcp && !tools.has(operation.mcp))
      problems.push(`operations.json names a missing tool: ${operation.mcp}`)
    if (operation.api && !documented.has(operation.api))
      problems.push(`operations.json names a missing method: ${operation.api}`)
  }
  const mapped = new Set(data.operations.map((operation) => operation.mcp))
  for (const name of tools)
    if (!mapped.has(name))
      problems.push(`${name} is a new MCP tool: add it to reference/operations.json`)
  return problems
}
