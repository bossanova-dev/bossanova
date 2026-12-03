import { spawn } from 'node:child_process'

export const MCP_PROTOCOL_VERSION = '2025-06-18'

const DEFAULT_DEADLINE_MS = 60_000
const KILL_ESCALATION_MS = 500
const CLIENT_INFO = Object.freeze({ name: 'fresh-install', version: '0.0.0' })

/**
 * @typedef {{
 *   timedOut: boolean,
 *   status: number | null,
 *   stdout: string,
 *   stderr: string,
 *   output: string,
 * }} McpCallOutcome
 */

/**
 * @typedef {{
 *   binary: string,
 *   spawnArgs?: string[],
 *   env?: NodeJS.ProcessEnv,
 *   tool: string,
 *   args?: Record<string, unknown>,
 *   deadlineMs?: number,
 *   onOutcome?: (outcome: McpCallOutcome) => void,
 *   scheduleTimeout?: (fn: () => void, ms: number) => unknown,
 *   clearScheduledTimeout?: (handle: unknown) => void,
 * }} CallMcpToolOptions
 */

export class McpCallError extends Error {
  /**
   * @param {string} message
   * @param {Partial<McpCallOutcome>} [outcome]
   */
  constructor(message, outcome = {}) {
    super(message)
    this.name = 'McpCallError'
    this.timedOut = Boolean(outcome.timedOut)
    this.status = outcome.status ?? null
    this.stdout = outcome.stdout ?? ''
    this.stderr = outcome.stderr ?? ''
    this.output = outcome.output ?? ''
  }
}

/**
 * @param {unknown} value
 * @returns {value is Record<string, unknown>}
 */
function isRecord(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
}

/**
 * @param {string} stdout
 * @param {string} stderr
 * @returns {string}
 */
function combineOutput(stdout, stderr) {
  return [stdout, stderr].filter(Boolean).join('\n').trim()
}

/**
 * @param {unknown} rpcError
 * @returns {string}
 */
function formatJsonRpcError(rpcError) {
  if (isRecord(rpcError) && typeof rpcError.message === 'string' && rpcError.message.trim()) {
    return rpcError.message.trim()
  }
  if (typeof rpcError === 'string' && rpcError.trim()) {
    return rpcError.trim()
  }
  return JSON.stringify(rpcError)
}

/**
 * @param {unknown} content
 * @returns {string}
 */
function extractErrorContentText(content) {
  if (!Array.isArray(content)) return 'tool returned an error'
  const parts = content
    .filter((item) => isRecord(item) && typeof item.text === 'string' && item.text.length > 0)
    .map((item) => /** @type {string} */ (item.text))
  return parts.length > 0 ? parts.join('\n') : 'tool returned an error'
}

/**
 * @param {number | null} code
 * @param {NodeJS.Signals | null} signal
 * @param {string} stderr
 * @param {string} when
 * @returns {string}
 */
function formatServerExit(code, signal, stderr, when) {
  const exitDesc = code !== null ? `status ${code}` : signal ? `signal ${signal}` : 'unknown exit'
  const detail = stderr.trim()
  return detail
    ? `mcp: server exited (${exitDesc}): ${detail}`
    : `mcp: server exited (${exitDesc}) ${when}`
}

/**
 * Spawn an MCP server over stdio, perform `initialize` -> `notifications/initialized`
 * -> `tools/call`, close stdin and wait for exit under a single deadline, and return
 * the parsed JSON text payload from `result.content[0].text`.
 *
 * @param {CallMcpToolOptions} options
 * @returns {Promise<unknown>}
 */
export function callMcpTool({
  binary,
  spawnArgs = [],
  env,
  tool,
  args,
  deadlineMs = DEFAULT_DEADLINE_MS,
  onOutcome,
  scheduleTimeout = (fn, ms) => globalThis.setTimeout(fn, ms),
  clearScheduledTimeout = (handle) =>
    globalThis.clearTimeout(/** @type {ReturnType<typeof setTimeout>} */ (handle)),
}) {
  return new Promise((resolve, reject) => {
    /** @type {import('node:child_process').ChildProcessWithoutNullStreams} */
    let child
    try {
      child = spawn(binary, spawnArgs, {
        env,
        stdio: ['pipe', 'pipe', 'pipe'],
      })
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err)
      /** @type {McpCallOutcome} */
      const outcome = { timedOut: false, status: null, stdout: '', stderr: msg, output: msg }
      onOutcome?.(outcome)
      reject(new McpCallError(`mcp: ${msg}`, outcome))
      return
    }

    let stdout = ''
    let stderr = ''
    let stdoutBuffer = ''
    let timedOut = false
    let settled = false
    /** @type {'init' | 'call' | 'closing' | 'failing'} */
    let phase = 'init'
    /** @type {unknown} */
    let parsedResult = undefined
    /** @type {string | null} */
    let pendingErrorMessage = null
    /** @type {unknown} */
    let timeoutHandle = undefined
    let hasTimeoutHandle = false
    /** @type {ReturnType<typeof setTimeout> | null} */
    let killEscalationTimer = null

    const clearTimers = () => {
      if (hasTimeoutHandle) {
        hasTimeoutHandle = false
        clearScheduledTimeout(timeoutHandle)
      }
      if (killEscalationTimer !== null) {
        globalThis.clearTimeout(killEscalationTimer)
        killEscalationTimer = null
      }
    }

    const closeStdin = () => {
      try {
        if (!child.stdin.destroyed && !child.stdin.writableEnded) {
          child.stdin.end()
        }
      } catch {
      }
    }

    const terminateChild = () => {
      closeStdin()
      try {
        child.kill('SIGTERM')
      } catch {
      }
      if (killEscalationTimer === null) {
        killEscalationTimer = globalThis.setTimeout(() => {
          killEscalationTimer = null
          try {
            child.kill('SIGKILL')
          } catch {
          }
        }, KILL_ESCALATION_MS)
        killEscalationTimer.unref?.()
      }
    }

    /**
     * @param {Record<string, unknown>} message
     */
    const sendJsonLine = (message) => {
      if (settled || timedOut) return
      if (child.stdin.destroyed || child.stdin.writableEnded) return
      try {
        child.stdin.write(`${JSON.stringify(message)}\n`)
      } catch {
      }
    }

    /**
     * @param {string} message
     */
    const beginFail = (message) => {
      if (phase === 'failing' || settled) return
      phase = 'failing'
      pendingErrorMessage = message
      closeStdin()
    }

    /**
     * @param {{ status: number | null, errorMessage?: string | null, value?: unknown }} finalState
     */
    const settle = ({ status, errorMessage = null, value = undefined }) => {
      if (settled) return
      settled = true
      clearTimers()
      /** @type {McpCallOutcome} */
      const outcome = {
        timedOut,
        status,
        stdout,
        stderr,
        output: combineOutput(stdout, stderr),
      }
      onOutcome?.(outcome)
      if (errorMessage !== null) {
        reject(new McpCallError(errorMessage, outcome))
      } else {
        resolve(value)
      }
    }

    /**
     * @param {string} line
     */
    const handleLine = (line) => {
      if (settled || timedOut || phase === 'closing' || phase === 'failing') return
      /** @type {unknown} */
      let message
      try {
        message = JSON.parse(line)
      } catch (err) {
        const detail = err instanceof Error ? err.message : String(err)
        beginFail(`mcp: invalid JSON-RPC message: ${detail}`)
        return
      }
      if (!isRecord(message)) {
        beginFail('mcp: invalid JSON-RPC message: expected object')
        return
      }

      if (typeof message.method === 'string') {
        if (message.id !== undefined && message.id !== null) {
          if (message.method === 'ping') {
            sendJsonLine({ jsonrpc: '2.0', id: message.id, result: {} })
          } else {
            sendJsonLine({
              jsonrpc: '2.0',
              id: message.id,
              error: { code: -32601, message: 'method not supported by client' },
            })
          }
        }
        return
      }

      if (phase === 'init') {
        if (message.id !== 1) return
        if (message.error !== undefined && message.error !== null) {
          beginFail(`mcp: ${formatJsonRpcError(message.error)}`)
          return
        }
        if (!isRecord(message.result)) {
          beginFail('mcp: malformed initialize response')
          return
        }
        phase = 'call'
        sendJsonLine({ jsonrpc: '2.0', method: 'notifications/initialized' })
        sendJsonLine({
          jsonrpc: '2.0',
          id: 2,
          method: 'tools/call',
          params: { name: tool, arguments: args ?? {} },
        })
        return
      }

      if (phase === 'call') {
        if (message.id !== 2) return
        if (message.error !== undefined && message.error !== null) {
          beginFail(`mcp: ${formatJsonRpcError(message.error)}`)
          return
        }
        if (!isRecord(message.result)) {
          beginFail('mcp: malformed tools/call response')
          return
        }
        if (message.result.isError === true) {
          beginFail(`mcp: ${extractErrorContentText(message.result.content)}`)
          return
        }
        const firstContent = Array.isArray(message.result.content)
          ? message.result.content[0]
          : null
        if (!isRecord(firstContent) || typeof firstContent.text !== 'string') {
          beginFail('mcp: missing text content in tool result')
          return
        }
        try {
          parsedResult = JSON.parse(firstContent.text)
        } catch (err) {
          const detail = err instanceof Error ? err.message : String(err)
          beginFail(`mcp: invalid JSON in tool result: ${detail}`)
          return
        }
        phase = 'closing'
        closeStdin()
      }
    }

    child.stdin.on('error', () => {
    })

    child.stdout.setEncoding('utf8')
    child.stdout.on('data', (chunk) => {
      stdout += chunk
      stdoutBuffer += chunk
      let newlineIdx = stdoutBuffer.indexOf('\n')
      while (newlineIdx !== -1) {
        const line = stdoutBuffer.slice(0, newlineIdx).trim()
        stdoutBuffer = stdoutBuffer.slice(newlineIdx + 1)
        if (line.length > 0) {
          handleLine(line)
          if (settled || timedOut || phase === 'closing' || phase === 'failing') return
        }
        newlineIdx = stdoutBuffer.indexOf('\n')
      }
    })

    child.stderr.setEncoding('utf8')
    child.stderr.on('data', (chunk) => {
      stderr += chunk
    })

    child.on('error', (err) => {
      const msg = err instanceof Error ? err.message : String(err)
      if (!stderr) stderr = msg
      settle({ status: null, errorMessage: timedOut ? 'mcp: timed out' : `mcp: ${msg}` })
    })

    child.on('close', (code, signal) => {
      if (!timedOut && (phase === 'init' || phase === 'call')) {
        const trailing = stdoutBuffer.trim()
        stdoutBuffer = ''
        if (trailing.length > 0) {
          handleLine(trailing)
        }
      }
      if (timedOut) {
        settle({ status: code, errorMessage: 'mcp: timed out' })
        return
      }
      if (phase === 'closing') {
        if (code !== 0 || signal !== null) {
          settle({
            status: code,
            errorMessage: formatServerExit(code, signal, stderr, 'after response'),
          })
          return
        }
        settle({ status: code, value: parsedResult })
        return
      }
      if (phase === 'failing') {
        settle({ status: code, errorMessage: pendingErrorMessage ?? 'mcp: call failed' })
        return
      }
      settle({
        status: code,
        errorMessage: formatServerExit(code, signal, stderr, 'before response'),
      })
    })

    timeoutHandle = scheduleTimeout(() => {
      if (settled) return
      timedOut = true
      terminateChild()
    }, deadlineMs)
    hasTimeoutHandle = true

    if (!settled && !timedOut) {
      sendJsonLine({
        jsonrpc: '2.0',
        id: 1,
        method: 'initialize',
        params: {
          protocolVersion: MCP_PROTOCOL_VERSION,
          capabilities: {},
          clientInfo: CLIENT_INFO,
        },
      })
    }
  })
}
