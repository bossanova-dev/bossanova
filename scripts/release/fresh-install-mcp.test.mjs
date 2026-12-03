import assert from 'node:assert/strict'
import { describe, test } from 'node:test'

import { MCP_PROTOCOL_VERSION, McpCallError, callMcpTool } from './fresh-install-mcp.mjs'

const LOAD_TOLERANT_DEADLINE_MS = 30_000

function fakeMcpServerScript(body) {
  return [
    'const rl = require("node:readline").createInterface({ input: process.stdin, crlfDelay: Infinity });',
    'const send = (obj) => process.stdout.write(JSON.stringify(obj) + "\\n");',
    'rl.on("line", (line) => {',
    '  if (!line.trim()) return;',
    '  const msg = JSON.parse(line);',
    body,
    '});',
  ].join('\n')
}

describe('fresh-install-mcp', () => {
  test('exports the expected MCP protocol version', () => {
    assert.equal(MCP_PROTOCOL_VERSION, '2025-06-18')
  })

  test('happy path: initialize, notifications/initialized, tools/call and clean exit', async () => {
    const serverScript = fakeMcpServerScript(`
      if (msg.method === 'initialize') {
        if (msg.params?.protocolVersion !== '2025-06-18') {
          send({ jsonrpc: '2.0', id: msg.id, error: { code: -32600, message: 'bad protocol' } });
          return;
        }
        process.stdout.write('\\n');
        send({ jsonrpc: '2.0', method: 'notifications/message', params: { level: 'info', data: 'boot' } });
        send({
          jsonrpc: '2.0',
          id: msg.id,
          result: {
            protocolVersion: '2025-06-18',
            capabilities: { tools: {} },
            serverInfo: { name: 'fake-mcp', version: '0.0.0' },
          },
        });
        return;
      }
      if (msg.method === 'notifications/initialized') {
        globalThis.__initialized = true;
        return;
      }
      if (msg.method === 'tools/call') {
        const payload = {
          initialized: Boolean(globalThis.__initialized),
          tool: msg.params.name,
          arguments: msg.params.arguments,
        };
        send({
          jsonrpc: '2.0',
          id: msg.id,
          result: {
            content: [{ type: 'text', text: JSON.stringify(payload) }],
          },
        });
      }
    `)

    const outcomes = []
    let scheduledMs = null
    let clearedHandle = null
    const sentinelHandle = Symbol('deadline')

    const result = await callMcpTool({
      binary: process.execPath,
      spawnArgs: ['-e', serverScript],
      env: process.env,
      tool: 'get_repo_factory',
      args: { repo_id: 'repo-42' },
      deadlineMs: LOAD_TOLERANT_DEADLINE_MS,
      onOutcome: (outcome) => outcomes.push(outcome),
      scheduleTimeout: (_fn, ms) => {
        scheduledMs = ms
        return sentinelHandle
      },
      clearScheduledTimeout: (handle) => {
        clearedHandle = handle
      },
    })

    assert.deepEqual(result, {
      initialized: true,
      tool: 'get_repo_factory',
      arguments: { repo_id: 'repo-42' },
    })
    assert.equal(scheduledMs, LOAD_TOLERANT_DEADLINE_MS)
    assert.equal(clearedHandle, sentinelHandle)
    assert.equal(outcomes.length, 1)
    assert.equal(outcomes[0].timedOut, false)
    assert.equal(outcomes[0].status, 0)
    assert.match(outcomes[0].stdout, /get_repo_factory/)
  })

  test('defaults omitted args to an empty object', async () => {
    const serverScript = fakeMcpServerScript(`
      if (msg.method === 'initialize') {
        send({ jsonrpc: '2.0', id: msg.id, result: { protocolVersion: '2025-06-18', capabilities: {} } });
      } else if (msg.method === 'tools/call') {
        send({
          jsonrpc: '2.0',
          id: msg.id,
          result: { content: [{ type: 'text', text: JSON.stringify(msg.params.arguments) }] },
        });
      }
    `)

    const result = await callMcpTool({
      binary: process.execPath,
      spawnArgs: ['-e', serverScript],
      env: process.env,
      tool: 'list_repos',
      deadlineMs: LOAD_TOLERANT_DEADLINE_MS,
    })

    assert.deepEqual(result, {})
  })

  test('rejects with McpCallError on isError: true tool result and records outcome', async () => {
    const serverScript = fakeMcpServerScript(`
      if (msg.method === 'initialize') {
        send({ jsonrpc: '2.0', id: msg.id, result: { protocolVersion: '2025-06-18', capabilities: {} } });
      } else if (msg.method === 'tools/call') {
        send({
          jsonrpc: '2.0',
          id: msg.id,
          result: {
            isError: true,
            content: [{ type: 'text', text: 'repo not found: repo-99' }],
          },
        });
      }
    `)

    const outcomes = []
    await assert.rejects(
      () =>
        callMcpTool({
          binary: process.execPath,
          spawnArgs: ['-e', serverScript],
          env: process.env,
          tool: 'get_repo_factory',
          args: { repo_id: 'repo-99' },
          deadlineMs: LOAD_TOLERANT_DEADLINE_MS,
          onOutcome: (outcome) => outcomes.push(outcome),
        }),
      (err) => {
        assert.ok(err instanceof McpCallError)
        assert.match(err.message, /^mcp: /)
        assert.match(err.message, /repo not found: repo-99/)
        assert.equal(err.timedOut, false)
        assert.equal(err.status, 0)
        return true
      },
    )

    assert.equal(outcomes.length, 1)
    assert.equal(outcomes[0].timedOut, false)
    assert.equal(outcomes[0].status, 0)
  })

  test('rejects with McpCallError on JSON-RPC error during tools/call', async () => {
    const serverScript = fakeMcpServerScript(`
      if (msg.method === 'initialize') {
        send({ jsonrpc: '2.0', id: msg.id, result: { protocolVersion: '2025-06-18', capabilities: {} } });
      } else if (msg.method === 'tools/call') {
        send({
          jsonrpc: '2.0',
          id: msg.id,
          error: { code: -32602, message: 'unknown tool: nope' },
        });
      }
    `)

    const outcomes = []
    await assert.rejects(
      () =>
        callMcpTool({
          binary: process.execPath,
          spawnArgs: ['-e', serverScript],
          env: process.env,
          tool: 'nope',
          deadlineMs: LOAD_TOLERANT_DEADLINE_MS,
          onOutcome: (outcome) => outcomes.push(outcome),
        }),
      (err) => {
        assert.ok(err instanceof McpCallError)
        assert.match(err.message, /^mcp: /)
        assert.match(err.message, /unknown tool: nope/)
        assert.equal(err.timedOut, false)
        return true
      },
    )

    assert.equal(outcomes.length, 1)
    assert.equal(outcomes[0].timedOut, false)
  })

  test('rejects with McpCallError on JSON-RPC error during initialize', async () => {
    const serverScript = fakeMcpServerScript(`
      if (msg.method === 'initialize') {
        send({
          jsonrpc: '2.0',
          id: msg.id,
          error: { code: -32600, message: 'unsupported protocol version' },
        });
      }
    `)

    const outcomes = []
    await assert.rejects(
      () =>
        callMcpTool({
          binary: process.execPath,
          spawnArgs: ['-e', serverScript],
          env: process.env,
          tool: 'get_repo_factory',
          deadlineMs: LOAD_TOLERANT_DEADLINE_MS,
          onOutcome: (outcome) => outcomes.push(outcome),
        }),
      (err) => {
        assert.ok(err instanceof McpCallError)
        assert.match(err.message, /^mcp: /)
        assert.match(err.message, /unsupported protocol version/)
        assert.equal(err.timedOut, false)
        return true
      },
    )

    assert.equal(outcomes.length, 1)
    assert.equal(outcomes[0].timedOut, false)
  })

  test('kills a server that never answers on deadline and records timedOut: true', async () => {
    const silentServer = 'process.stdin.resume();'
    const outcomes = []
    let scheduledMs = null

    await assert.rejects(
      () =>
        callMcpTool({
          binary: process.execPath,
          spawnArgs: ['-e', silentServer],
          env: process.env,
          tool: 'get_repo_factory',
          deadlineMs: LOAD_TOLERANT_DEADLINE_MS,
          onOutcome: (outcome) => outcomes.push(outcome),
          scheduleTimeout: (fn, ms) => {
            scheduledMs = ms
            return setImmediate(fn)
          },
          clearScheduledTimeout: (handle) => {
            clearImmediate(handle)
          },
        }),
      (err) => {
        assert.ok(err instanceof McpCallError)
        assert.equal(err.message, 'mcp: timed out')
        assert.equal(err.timedOut, true)
        return true
      },
    )

    assert.equal(scheduledMs, LOAD_TOLERANT_DEADLINE_MS)
    assert.equal(outcomes.length, 1)
    assert.equal(outcomes[0].timedOut, true)
  })

  test('rejects with McpCallError on non-JSON tool result text', async () => {
    const serverScript = fakeMcpServerScript(`
      if (msg.method === 'initialize') {
        send({ jsonrpc: '2.0', id: msg.id, result: { protocolVersion: '2025-06-18', capabilities: {} } });
      } else if (msg.method === 'tools/call') {
        send({
          jsonrpc: '2.0',
          id: msg.id,
          result: { content: [{ type: 'text', text: '{not-valid-json' }] },
        });
      }
    `)

    const outcomes = []
    await assert.rejects(
      () =>
        callMcpTool({
          binary: process.execPath,
          spawnArgs: ['-e', serverScript],
          env: process.env,
          tool: 'get_repo_factory',
          deadlineMs: LOAD_TOLERANT_DEADLINE_MS,
          onOutcome: (outcome) => outcomes.push(outcome),
        }),
      (err) => {
        assert.ok(err instanceof McpCallError)
        assert.match(err.message, /^mcp: /)
        assert.equal(err.timedOut, false)
        return true
      },
    )

    assert.equal(outcomes.length, 1)
    assert.equal(outcomes[0].timedOut, false)
  })

  test('rejects with McpCallError when tool result has missing content', async () => {
    const serverScript = fakeMcpServerScript(`
      if (msg.method === 'initialize') {
        send({ jsonrpc: '2.0', id: msg.id, result: { protocolVersion: '2025-06-18', capabilities: {} } });
      } else if (msg.method === 'tools/call') {
        send({
          jsonrpc: '2.0',
          id: msg.id,
          result: { content: [] },
        });
      }
    `)

    const outcomes = []
    await assert.rejects(
      () =>
        callMcpTool({
          binary: process.execPath,
          spawnArgs: ['-e', serverScript],
          env: process.env,
          tool: 'get_repo_factory',
          deadlineMs: LOAD_TOLERANT_DEADLINE_MS,
          onOutcome: (outcome) => outcomes.push(outcome),
        }),
      (err) => {
        assert.ok(err instanceof McpCallError)
        assert.match(err.message, /^mcp: /)
        assert.equal(err.timedOut, false)
        return true
      },
    )

    assert.equal(outcomes.length, 1)
    assert.equal(outcomes[0].timedOut, false)
  })

  test('rejects with McpCallError on invalid JSON line from server stdout', async () => {
    const outcomes = []
    await assert.rejects(
      () =>
        callMcpTool({
          binary: process.execPath,
          spawnArgs: ['-e', 'process.stdout.write("not json\\n");'],
          env: process.env,
          tool: 'get_repo_factory',
          deadlineMs: LOAD_TOLERANT_DEADLINE_MS,
          onOutcome: (outcome) => outcomes.push(outcome),
        }),
      (err) => {
        assert.ok(err instanceof McpCallError)
        assert.match(err.message, /^mcp: /)
        assert.equal(err.timedOut, false)
        return true
      },
    )

    assert.equal(outcomes.length, 1)
    assert.equal(outcomes[0].timedOut, false)
  })

  test('rejects with McpCallError on premature child exit', async () => {
    const outcomes = []
    await assert.rejects(
      () =>
        callMcpTool({
          binary: process.execPath,
          spawnArgs: ['-e', 'process.stderr.write("fatal: no socket\\n"); process.exit(1);'],
          env: process.env,
          tool: 'get_repo_factory',
          deadlineMs: LOAD_TOLERANT_DEADLINE_MS,
          onOutcome: (outcome) => outcomes.push(outcome),
        }),
      (err) => {
        assert.ok(err instanceof McpCallError)
        assert.match(err.message, /^mcp: /)
        assert.match(err.message, /fatal: no socket/)
        assert.equal(err.timedOut, false)
        assert.equal(err.status, 1)
        assert.match(err.stderr, /fatal: no socket/)
        return true
      },
    )

    assert.equal(outcomes.length, 1)
    assert.equal(outcomes[0].timedOut, false)
    assert.equal(outcomes[0].status, 1)
  })

  test('rejects cleanly with McpCallError when binary cannot be spawned', async () => {
    const outcomes = []
    await assert.rejects(
      () =>
        callMcpTool({
          binary: '/nonexistent/boss-mcp-missing-binary',
          env: process.env,
          tool: 'get_repo_factory',
          deadlineMs: LOAD_TOLERANT_DEADLINE_MS,
          onOutcome: (outcome) => outcomes.push(outcome),
        }),
      (err) => {
        assert.ok(err instanceof McpCallError)
        assert.match(err.message, /^mcp: /)
        assert.equal(err.timedOut, false)
        assert.equal(err.status, null)
        return true
      },
    )

    assert.equal(outcomes.length, 1)
    assert.equal(outcomes[0].timedOut, false)
    assert.equal(outcomes[0].status, null)
  })

  test('rejects with McpCallError when server exits non-zero after tools/call response', async () => {
    const serverScript = [
      fakeMcpServerScript(`
        if (msg.method === 'initialize') {
          send({ jsonrpc: '2.0', id: msg.id, result: { protocolVersion: '2025-06-18', capabilities: {} } });
        } else if (msg.method === 'tools/call') {
          send({
            jsonrpc: '2.0',
            id: msg.id,
            result: { content: [{ type: 'text', text: JSON.stringify({ ok: true }) }] },
          });
        }
      `),
      'rl.on("close", () => { process.stderr.write("shutdown failed\\n"); process.exit(1); });',
    ].join('\n')

    const outcomes = []
    await assert.rejects(
      () =>
        callMcpTool({
          binary: process.execPath,
          spawnArgs: ['-e', serverScript],
          env: process.env,
          tool: 'get_repo_factory',
          deadlineMs: LOAD_TOLERANT_DEADLINE_MS,
          onOutcome: (outcome) => outcomes.push(outcome),
        }),
      (err) => {
        assert.ok(err instanceof McpCallError)
        assert.match(err.message, /^mcp: /)
        assert.match(err.message, /status 1/)
        assert.match(err.message, /shutdown failed/)
        assert.equal(err.timedOut, false)
        assert.equal(err.status, 1)
        assert.match(err.stderr, /shutdown failed/)
        return true
      },
    )

    assert.equal(outcomes.length, 1)
    assert.equal(outcomes[0].timedOut, false)
    assert.equal(outcomes[0].status, 1)
  })

  test('rejects with McpCallError when server terminates by signal after tools/call response', async () => {
    const serverScript = [
      fakeMcpServerScript(`
        if (msg.method === 'initialize') {
          send({ jsonrpc: '2.0', id: msg.id, result: { protocolVersion: '2025-06-18', capabilities: {} } });
        } else if (msg.method === 'tools/call') {
          send({
            jsonrpc: '2.0',
            id: msg.id,
            result: { content: [{ type: 'text', text: JSON.stringify({ ok: true }) }] },
          });
        }
      `),
      'rl.on("close", () => { process.kill(process.pid, "SIGTERM"); });',
    ].join('\n')

    const outcomes = []
    await assert.rejects(
      () =>
        callMcpTool({
          binary: process.execPath,
          spawnArgs: ['-e', serverScript],
          env: process.env,
          tool: 'get_repo_factory',
          deadlineMs: LOAD_TOLERANT_DEADLINE_MS,
          onOutcome: (outcome) => outcomes.push(outcome),
        }),
      (err) => {
        assert.ok(err instanceof McpCallError)
        assert.match(err.message, /^mcp: /)
        assert.match(err.message, /signal SIGTERM/)
        assert.match(err.message, /after response/)
        assert.equal(err.timedOut, false)
        assert.equal(err.status, null)
        return true
      },
    )

    assert.equal(outcomes.length, 1)
    assert.equal(outcomes[0].timedOut, false)
    assert.equal(outcomes[0].status, null)
  })
})
