// The executable half of Linear's operation map: every operation is one GraphQL request made here,
// so a rename on Linear's MCP server cannot break a run, and stored bytes never cross a model.
import { createHash } from 'node:crypto'
import { readFileSync, renameSync, writeFileSync } from 'node:fs'
import { parseArgs } from 'node:util'
import { LINEAR_ENDPOINT, linearRequest } from '../linear-gate-lib.mjs'
import { uploadOrigin } from '../linear-hosts.mjs'
import { isMainModule } from '../main-module.mjs'
import { loadSkillConfig, trackerConfigFor } from '../skill-config.mjs'
import { normalizeIssue } from './linear-children.mjs'
import { linearEndpoint } from './linear-endpoint.mjs'
import { linearApplyIssueCreate } from './linear-issue-create.mjs'
import { READ_ISSUE_SNAPSHOT_QUERY } from './linear-issue-snapshot.mjs'
import {
  APPLY_ISSUE_WRITES_LABELS_QUERY,
  APPLY_ISSUE_WRITES_READ_QUERY,
  linearApplyIssueWrites,
} from './linear-issue-writes.mjs'
import { linearReadClaimComments } from './linear-settle-reads.mjs'
import { linearSelectPlanned } from './linear.mjs'
import { scopeLinearCall } from './linear-team-scope.mjs'
import { preflightLinearTeams } from './linear-teams-preflight.mjs'
import { indeterminateWriteError, isDefinitiveWriteRejection } from './outcome.mjs'

const UUID = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i
const PREFLIGHT_QUERY = `query Preflight {
  viewer { id }
  teams(first: 250) { nodes { id name key } pageInfo { hasNextPage } }
}`
const PROJECT_QUERY = `query CreateProject($name: String!) {
  projects(first: 2, filter: { name: { eq: $name } }) { nodes { id } }
}`
const ATTACHMENT_QUERY = `query PlanAttachment($id: String!) {
  attachment(id: $id) { id title url }
}`
const UPDATE_MUTATION = `mutation UpdateIssue($id: String!, $input: IssueUpdateInput!) {
  issueUpdate(id: $id, input: $input) {
    success
    issue { identifier priority estimate state { name } labels(first: 250) { nodes { name } } }
  }
}`
const RELATE_MUTATION = `mutation RelateIssue($input: IssueRelationCreateInput!) {
  issueRelationCreate(input: $input) { success }
}`
const COMMENT_CREATE_MUTATION = `mutation CreateComment($input: CommentCreateInput!) {
  commentCreate(input: $input) { success comment { id url } }
}`
const COMMENT_UPDATE_MUTATION = `mutation UpdateComment($id: String!, $input: CommentUpdateInput!) {
  commentUpdate(id: $id, input: $input) { success comment { id url } }
}`
const COMMENT_DELETE_MUTATION = `mutation DeleteComment($id: String!) {
  commentDelete(id: $id) { success }
}`
const UPLOAD_MUTATION = `mutation PrepareUpload($filename: String!, $contentType: String!, $size: Int!) {
  fileUpload(filename: $filename, contentType: $contentType, size: $size) {
    success
    uploadFile { uploadUrl assetUrl headers { key value } }
  }
}`
const ATTACH_MUTATION = `mutation AttachUpload($input: AttachmentCreateInput!) {
  attachmentCreate(input: $input) { success attachment { id title url } }
}`
const DETACH_MUTATION = `mutation DeleteAttachment($id: String!) {
  attachmentDelete(id: $id) { success }
}`

// Verb -> [required keys, optional keys]. An unlisted key is refused, never dropped.
const VERB_KEYS = {
  preflight: ['', ''],
  'select-planned': ['state', 'team label limit'],
  'get-issue': ['id', 'includeRelations'],
  'create-issue': ['title description state', 'team labels parentId project priority estimate'],
  'update-issue': ['id', 'state labels priority estimate description'],
  'read-labels': ['id', ''],
  'append-dependency': ['id blockedBy', ''],
  'append-related': ['id relatedTo', ''],
  'read-comments': ['issueId', ''],
  'write-comment': ['issueId body', ''],
  'update-comment': ['id body', ''],
  'delete-comment': ['id', ''],
  'prepare-attachment': ['issue filename size', 'contentType'],
  'finalize-attachment': ['issue assetUrl title', ''],
  'read-attachment': ['id outFile', ''],
  'delete-attachment': ['id', ''],
}

const TICKET_KEYS = {
  'get-issue': ['id'],
  'create-issue': ['parentId'],
  'update-issue': ['id'],
  'read-labels': ['id'],
  'append-dependency': ['id', 'blockedBy'],
  'append-related': ['id', 'relatedTo'],
  'read-comments': ['issueId'],
  'write-comment': ['issueId'],
  'prepare-attachment': ['issue'],
  'finalize-attachment': ['issue'],
}

/** @param {string} verb @param {Record<string, unknown>} args */
function checkArgs(verb, args) {
  const keys = Object.hasOwn(VERB_KEYS, verb) ? VERB_KEYS[verb] : null
  if (!keys) throw new Error(`tracker/linear: unsupported operation ${verb}`)
  const [required, optional] = keys.map((list) => list.split(' ').filter(Boolean))
  const missing = required.filter((key) => args[key] === undefined || args[key] === '')
  if (missing.length) throw new Error(`tracker/linear ${verb}: missing ${missing.join(', ')}`)
  const unknown = Object.keys(args).filter((key) => ![...required, ...optional].includes(key))
  if (unknown.length) throw new Error(`tracker/linear ${verb}: unknown key ${unknown.join(', ')}`)
}

/**
 * @param {string} verb @param {Record<string, any>} args
 * @param {{env?: NodeJS.ProcessEnv, fetchImpl?: typeof fetch, cwd?: string}} [deps]
 */
export async function runLinearOperation(verb, args, deps = {}) {
  const { env: runEnv = process.env, fetchImpl, cwd } = deps
  checkArgs(verb, args)
  if (verb === 'preflight') {
    const config = loadSkillConfig({ env: runEnv, cwd })
    const checked = await preflightLinearTeams(config, {
      env: runEnv,
      fetchImpl,
      teamsQuery: PREFLIGHT_QUERY,
    })
    if (checked) return checked
  }
  const { env, entry } = scopeLinearCall({
    env: runEnv,
    cwd,
    team: args.team,
    tickets: (TICKET_KEYS[verb] ?? []).flatMap((key) => args[key] ?? []),
  })
  if (entry && args.team !== undefined) args = { ...args, team: entry.team }
  const apiKey = env.LINEAR_API_KEY?.trim() ?? ''
  const transport = { apiKey, fetchImpl, endpoint: linearEndpoint({ env, cwd }) }
  const configuredTeam = () => trackerConfigFor(loadSkillConfig({ env, cwd }), 'linear')?.team
  const read = (query, variables) => linearRequest({ ...transport, query, variables })
  const write = async (query, variables, field) => {
    let result
    try {
      result = (await linearRequest({ ...transport, query, variables, operation: 'write' }))?.[
        field
      ]
    } catch (error) {
      if (isDefinitiveWriteRejection(error)) throw error
      throw indeterminateWriteError(`tracker/linear ${verb}: write may have applied`, error)
    }
    if (result?.success === false) throw new Error(`tracker/linear ${verb}: ${field} was rejected`)
    if (result?.success !== true)
      throw indeterminateWriteError(`tracker/linear ${verb}: write may have applied`, field)
    return result
  }
  const readIssue = async (id) =>
    normalizeIssue((await read(READ_ISSUE_SNAPSHOT_QUERY, { id }))?.issue, id)

  switch (verb) {
    case 'preflight': {
      const { viewer, teams } = (await read(PREFLIGHT_QUERY)) ?? {}
      if (!viewer?.id || !Array.isArray(teams?.nodes))
        throw new Error('tracker preflight: Linear returned no viewer or teams')
      const team = configuredTeam()
      const hasNextPage = teams.pageInfo?.hasNextPage !== false
      if (team && !hasNextPage && !teams.nodes.some((node) => node.name === team))
        throw new Error(
          `tracker preflight: LINEAR_API_KEY cannot see the configured team ${JSON.stringify(team)}; it may belong to another workspace`,
        )
      return { ok: true, teams: teams.nodes, hasNextPage }
    }
    case 'select-planned':
      return linearSelectPlanned({
        ...transport,
        team: args.team ?? configuredTeam(),
        state: args.state,
        selection: undefined,
        requireLabels: args.label === undefined ? undefined : [args.label].flat(),
        excludeLabels: undefined,
        limit: args.limit,
      })
    case 'get-issue':
      return readIssue(args.id)
    case 'read-labels':
      return (await readIssue(args.id)).labels
    case 'create-issue': {
      const { team = configuredTeam(), state, project, ...rest } = args
      let projectId = project
      if (project !== undefined && !UUID.test(project)) {
        const nodes = (await read(PROJECT_QUERY, { name: project }))?.projects?.nodes ?? []
        if (nodes.length !== 1)
          throw new Error(`tracker/linear create-issue: ${nodes.length} projects named ${project}`)
        projectId = nodes[0].id
      }
      /** @type {{ok: boolean, outcome: string, issue?: any}} */
      const created = await linearApplyIssueCreate({
        ...transport,
        ...rest,
        team,
        stateName: state,
        projectId,
      })
      settle(verb, created)
      return { ...created.issue, id: created.issue.identifier, uuid: created.issue.id }
    }
    case 'update-issue': {
      const { id, state, labels, ...input } = args
      if (state !== undefined || labels !== undefined) {
        const issue = (await read(APPLY_ISSUE_WRITES_READ_QUERY, { id }))?.issue
        if (!issue?.id) throw new Error(`tracker/linear update-issue: no issue ${id}`)
        if (state !== undefined) {
          input.stateId = issue.team.states.nodes.find((node) => node.name === state)?.id
          if (!input.stateId) throw new Error(`tracker/linear update-issue: no state ${state}`)
        }
        if (labels !== undefined) input.labelIds = await labelIds(labels, issue, read)
      }
      // A blank description erases the reporter's notes, and Linear keeps no history of them.
      if ('description' in input && !String(input.description ?? '').trim())
        throw new Error('tracker/linear update-issue: refusing to blank the description')
      if (!Object.keys(input).length)
        throw new Error('tracker/linear update-issue: nothing to update')
      const { issue } = await write(UPDATE_MUTATION, { id, input }, 'issueUpdate')
      return {
        id: issue?.identifier ?? id,
        state: issue?.state?.name,
        labels: issue?.labels?.nodes?.map((label) => label.name),
        priority: issue?.priority,
        estimate: issue?.estimate,
      }
    }
    case 'append-dependency':
      settle(
        verb,
        await linearApplyIssueWrites({
          ...transport,
          issueId: args.id,
          addBlockedBy: args.blockedBy,
        }),
      )
      return { id: args.id, blockedBy: args.blockedBy }
    case 'append-related': {
      const { uuid, relations } = await readIssue(args.id)
      const known = new Set(relations.relatedTo.flatMap((entry) => [entry.id, entry.uuid]))
      let landed = 0
      for (const relatedIssueId of args.relatedTo.filter((id) => !known.has(id))) {
        const input = { issueId: uuid, relatedIssueId, type: 'related' }
        try {
          await write(RELATE_MUTATION, { input }, 'issueRelationCreate')
        } catch (error) {
          if (!landed) throw error
          throw indeterminateWriteError('write may have applied', error)
        }
        landed += 1
      }
      return { id: args.id, relatedTo: args.relatedTo }
    }
    case 'read-comments': {
      const options = { ...transport, issueId: args.issueId, pageCap: Infinity }
      return (await linearReadClaimComments(options)).comments
    }
    case 'write-comment':
      return (
        await write(
          COMMENT_CREATE_MUTATION,
          { input: { issueId: args.issueId, body: args.body } },
          'commentCreate',
        )
      ).comment
    case 'update-comment':
      return (
        await write(
          COMMENT_UPDATE_MUTATION,
          { id: args.id, input: { body: args.body } },
          'commentUpdate',
        )
      ).comment
    case 'delete-comment':
      await write(COMMENT_DELETE_MUTATION, { id: args.id }, 'commentDelete')
      return { id: args.id, deleted: true }
    case 'prepare-attachment': {
      const { filename, size, contentType = 'text/markdown' } = args
      const { uploadFile } = await write(
        UPLOAD_MUTATION,
        { filename, contentType, size },
        'fileUpload',
      )
      const headers = Object.fromEntries(uploadFile.headers.map(({ key, value }) => [key, value]))
      return {
        uploadRequest: {
          method: 'PUT',
          url: uploadFile.uploadUrl,
          headers: { 'Content-Type': contentType, ...headers },
        },
        assetUrl: uploadFile.assetUrl,
      }
    }
    case 'finalize-attachment':
      return (
        await write(
          ATTACH_MUTATION,
          { input: { issueId: args.issue, url: args.assetUrl, title: args.title } },
          'attachmentCreate',
        )
      ).attachment
    case 'read-attachment':
      return downloadAttachment(args, {
        apiKey,
        fetchImpl,
        read,
        origin: uploadOrigin(transport.endpoint ?? LINEAR_ENDPOINT),
      })
    case 'delete-attachment':
      await write(DETACH_MUTATION, { id: args.id }, 'attachmentDelete')
      return { id: args.id, deleted: true }
  }
}

/** Raise a non-ok executable-capability verdict, keeping a possible write visible to the caller. */
function settle(verb, verdict) {
  if (verdict.ok) return
  const reason = new Error(`tracker/linear ${verb}: ${verdict.reason}`)
  if (verdict.outcome === 'indeterminate' || verdict.applied?.length)
    throw indeterminateWriteError('write may have applied', reason)
  throw reason
}

/** Resolve the whole desired label set, keeping the id of any label the issue already carries. */
async function labelIds(names, issue, read) {
  if (!Array.isArray(names) || names.some((name) => typeof name !== 'string' || !name.trim()))
    throw new Error('tracker/linear: labels must be an array of names')
  const wanted = [...new Set(names)]
  const missing = wanted.filter((name) => !issue.labels.nodes.some((node) => node.name === name))
  const nodes = missing.length
    ? ((await read(APPLY_ISSUE_WRITES_LABELS_QUERY, { names: missing }))?.issueLabels?.nodes ?? [])
    : []
  return wanted.map((name) => {
    const matches = nodes.filter((node) => node.name === name)
    const pick =
      issue.labels.nodes.find((node) => node.name === name) ??
      matches.find((node) => node.team?.id === issue.team.id) ??
      matches.find((node) => !node.team)
    if (!pick) throw new Error(`tracker/linear: no label ${name}`)
    return pick.id
  })
}

/** @param {Record<string, any>} args @param {Record<string, any>} deps */
async function downloadAttachment({ id, outFile }, { apiKey, fetchImpl = fetch, read, origin }) {
  const attachment = (await read(ATTACHMENT_QUERY, { id }))?.attachment
  if (!attachment?.id) throw new Error(`tracker/linear read-attachment: no attachment ${id}`)
  if (!origin || new URL(attachment.url).origin !== origin)
    throw new Error(
      'tracker/linear read-attachment: the attachment is a link, not an uploaded file',
    )
  const response = await fetchImpl(attachment.url, { headers: { Authorization: apiKey } })
  if (!response.ok)
    throw new Error(`tracker/linear read-attachment: download failed, HTTP ${response.status}`)
  const bytes = Buffer.from(await response.arrayBuffer())
  const temp = `${outFile}.${process.pid}.tmp`
  writeFileSync(temp, bytes, { mode: 0o600 })
  renameSync(temp, outFile)
  return {
    id: attachment.id,
    title: attachment.title,
    outFile,
    bytes: bytes.length,
    sha256: createHash('sha256').update(bytes).digest('hex'),
  }
}

/** @param {string[]} argv
 * @param {{env?: NodeJS.ProcessEnv, fetchImpl?: typeof fetch, cwd?: string,
 * write?: (text: string) => unknown, errWrite?: (text: string) => unknown}} [deps] */
export async function main(argv, deps = {}) {
  try {
    const { values, positionals } = parseArgs({
      args: argv,
      strict: true,
      allowPositionals: true,
      options: { 'args-file': { type: 'string' } },
    })
    if (positionals.length !== 1)
      throw new Error('usage: linear-operations.mjs <verb> [--args-file <json-file>]')
    const args = values['args-file'] ? JSON.parse(readFileSync(values['args-file'], 'utf8')) : {}
    if (!args || typeof args !== 'object' || Array.isArray(args))
      throw new Error('tracker/linear: arguments must be an object')
    const result = await runLinearOperation(positionals[0], args, deps)
    ;(deps.write ?? ((text) => process.stdout.write(text)))(JSON.stringify(result) + '\n')
    return 0
  } catch (error) {
    ;(deps.errWrite ?? ((text) => process.stderr.write(text)))(
      `${String(error?.message ?? error).replace(/[\r\n]+/g, ' ')}\n`,
    )
    return 2
  }
}
if (isMainModule(import.meta.url)) process.exitCode = await main(process.argv.slice(2))
