// Preload (`node --require`) set up by scripts-job-scope.mjs. Records which product areas each
// script test file and lint check reaches, including through the processes it starts.
// scripts-job-reads.json is built from, and checked against, these records.

const fs = require('node:fs')
const path = require('node:path')
const childProcess = require('node:child_process')
const nodeModule = require('node:module')
const { promisify } = require('node:util')
const { fileURLToPath } = require('node:url')

const { SCRIPT_READS_DIR: dir, SCRIPT_READS_ROOT: root, SCRIPT_READS_AREAS: list } = process.env

// A test file or a script names the process; its children inherit the name through the env.
function ownTag() {
  const entry = process.argv[1]
  if (!entry?.startsWith(`${root}/`)) return null
  const script = path.relative(root, entry)
  if (/\.test\.mjs$/.test(script)) return process.env.NODE_TEST_CONTEXT ? script : null
  return `lint:${[script, ...process.argv.slice(2)].join(' ')}`
}

function install(tags) {
  const areas = list.split(' ').map((area) => ({
    area,
    // Matches `services/web`, `./services/web/x` and `../../services/web`, not `a/services/web`.
    mention: new RegExp(`(?<![\\w-]|[\\w-]/)${area}(?![\\w-])`),
  }))
  const sink = path.join(dir, `${process.pid}.log`)
  const append = fs.appendFileSync
  const seen = new Set()
  const note = (item) => {
    if (seen.has(item)) return
    seen.add(item)
    append(sink, tags.map((tag) => `${tag}\t${item}\n`).join(''))
  }
  const relative = (target) => {
    const text = target instanceof URL ? fileURLToPath(target) : String(target)
    const full = path.resolve(text)
    if (full === root) return '.'
    if (!full.startsWith(`${root}/`) || full.includes('/node_modules/')) return null
    return full.slice(root.length + 1)
  }
  // `lists` is true for calls that see what a directory holds, `copies` for whole trees.
  const read = (target, { lists = false, copies = false } = {}) => {
    if (typeof target !== 'string' && !(target instanceof URL) && !Buffer.isBuffer(target)) return
    const file = relative(target)
    if (file === null) return
    for (const { area } of areas) {
      if (
        file.startsWith(`${area}/`) ||
        (lists && file === area) ||
        (copies && (file === '.' || area === file || area.startsWith(`${file}/`)))
      )
        note(area)
    }
  }
  // Calls `see` first, keeping the original's own properties and its promisified form.
  const before = (original, see) => {
    const around = (inner) =>
      function (...args) {
        see(args)
        return inner.apply(this, args)
      }
    const wrapper = around(original)
    const { [promisify.custom]: _, ...own } = Object.getOwnPropertyDescriptors(original)
    Object.defineProperties(wrapper, own)
    if (original[promisify.custom]) {
      Object.defineProperty(wrapper, promisify.custom, {
        value: around(original[promisify.custom]),
      })
    }
    return wrapper
  }
  const wrap = (object, names, options) => {
    for (const name of names) {
      if (typeof object[name] !== 'function') continue
      object[name] = before(object[name], ([target]) => read(target, options))
    }
  }
  wrap(
    fs,
    ['readFileSync', 'readFile', 'openSync', 'open', 'createReadStream', 'statSync', 'stat'],
    {},
  )
  wrap(fs, ['lstatSync', 'lstat', 'existsSync', 'accessSync', 'copyFileSync', 'copyFile'], {})
  wrap(fs, ['readdirSync', 'readdir', 'opendirSync', 'globSync'], { lists: true })
  wrap(fs, ['cpSync', 'cp'], { copies: true })
  wrap(fs.promises, ['readFile', 'open', 'stat', 'lstat', 'access', 'copyFile'], {})
  wrap(fs.promises, ['readdir', 'opendir'], { lists: true })
  wrap(fs.promises, ['cp'], { copies: true })
  // `import` and `require` load files without going through `fs`.
  nodeModule.registerHooks?.({
    load(url, context, next) {
      if (url.startsWith('file:')) read(new URL(url))
      return next(url, context)
    },
  })

  // Another program's reads are invisible, so its directory and arguments stand in for them.
  // `services/...`, or a bare `lib`, names every area under it.
  const parents = ['services', 'lib'].map((parent) => ({
    parent,
    mention: new RegExp(`(?<![\\w-]|[\\w-]/)${parent}(/\\.\\.\\.|/)?(?=\\s|$)`),
  }))
  const spawned = (command, args, cwd) => {
    const where = relative(cwd ?? process.cwd())
    const text = [command, ...args].join(' ').split(`${root}/`).join('')
    const whole = where === '.' && /(^|\/)go$/.test(command) && args.includes('./...')
    const named = parents.filter(({ mention }) => mention.test(text)).map(({ parent }) => parent)
    for (const { area, mention } of areas) {
      if (
        whole ||
        mention.test(text) ||
        named.includes(area.split('/')[0]) ||
        where === area ||
        where?.startsWith(`${area}/`)
      )
        note(area)
    }
  }
  const env = (options) => {
    if (!options?.env || options.env.SCRIPT_READS_DIR) return options
    const inherited = Object.fromEntries(
      Object.entries(process.env).filter(([key]) => key.startsWith('SCRIPT_READS_')),
    )
    const flags = [options.env.NODE_OPTIONS, `--require ${JSON.stringify(__filename)}`]
    return {
      ...options,
      env: { ...options.env, ...inherited, NODE_OPTIONS: flags.filter(Boolean).join(' ') },
    }
  }
  for (const name of ['spawn', 'spawnSync', 'execFile', 'execFileSync', 'exec', 'execSync']) {
    childProcess[name] = before(childProcess[name], (params) => {
      const [command, ...rest] = params
      const args = Array.isArray(rest[0]) ? rest[0] : []
      const at = Array.isArray(rest[0]) ? 2 : 1
      const options = typeof params[at] === 'object' ? params[at] : undefined
      spawned(String(command), args.map(String), options?.cwd && String(options.cwd))
      // A caller's own `env` would otherwise stop the record at the next node process.
      if (options && (command === process.execPath || command === 'node')) params[at] = env(options)
    })
  }
  nodeModule.syncBuiltinESMExports()
}

if (dir && root && list) {
  const own = ownTag()
  const tags = (process.env.SCRIPT_READS_TAGS ?? '').split('\n').filter(Boolean)
  if (own) tags.push(own)
  if (tags.length) {
    process.env.SCRIPT_READS_TAGS = tags.join('\n')
    install(tags)
  }
}
