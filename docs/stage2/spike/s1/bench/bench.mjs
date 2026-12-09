#!/usr/bin/env node
// S1 内存/启动/体积基准：对 Node 与 Go 的最小 hub 跑同一批场景。
// 用法：node bench/bench.mjs [--hubs node,go]
import { spawn } from 'node:child_process'
import { execSync } from 'node:child_process'
import fs from 'node:fs'
import http from 'node:http'
import net from 'node:net'
import path from 'node:path'

const HERE = path.dirname(new URL(import.meta.url).pathname)
const S1 = path.resolve(HERE, '..')
const ART = path.join(S1, 'artifacts')
const STUB = path.join(S1, 'stub-agent.js')
const TMP = path.join(ART, 'bench-tmp')

const HUBS = {
  node: process.env.HUB_NODE || path.join(ART, 'hub-node-darwin-arm64'),
  go: process.env.HUB_GO || path.join(ART, 'hub-go-darwin-arm64'),
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

function rssKb(pid) {
  try {
    const out = execSync(`ps -o rss= -p ${pid}`, { encoding: 'utf8' }).trim()
    return Number(out) || 0
  } catch {
    return 0
  }
}
const mb = (kb) => Math.round((kb / 1024) * 10) / 10

function cpuPercent(pid) {
  try {
    const out = execSync(`ps -o %cpu= -p ${pid}`, { encoding: 'utf8' }).trim()
    return Number(out) || 0
  } catch {
    return 0
  }
}

function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer()
    srv.once('error', reject)
    srv.listen(0, '127.0.0.1', () => {
      const { port } = srv.address()
      srv.close(() => resolve(port))
    })
  })
}

function waitReady(child, timeoutMs = 20000) {
  return new Promise((resolve, reject) => {
    let stdout = ''
    let stderr = ''
    const timer = setTimeout(() => reject(new Error(`READY timeout\nstdout:${stdout}\nstderr:${stderr}`)), timeoutMs)
    child.stdout.on('data', (chunk) => {
      stdout += chunk
      const match = stdout.match(/READY http:\/\/127\.0\.0\.1:(\d+)/)
      if (match) {
        clearTimeout(timer)
        resolve({ port: Number(match[1]) })
      }
    })
    child.stderr.on('data', (chunk) => { stderr += chunk })
    child.on('exit', (code) => {
      clearTimeout(timer)
      reject(new Error(`hub exited early code=${code}\nstderr:${stderr}`))
    })
  })
}

async function startHub(hub) {
  const stamp = `${Date.now()}-${Math.random().toString(36).slice(2, 7)}`
  const dataDir = path.join(TMP, stamp)
  fs.mkdirSync(dataDir, { recursive: true })
  const socket = path.join('/tmp', `ag-s1-${stamp}.sock`)
  const port = await freePort()
  const startedAt = Date.now()
  const child = spawn(hub, ['--data-dir', dataDir, '--http-port', String(port), '--socket', socket], {
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  const ready = await waitReady(child)
  const startupMs = Date.now() - startedAt
  return { child, dataDir, socket, port: ready.port, startupMs }
}

function stopProc(child) {
  return new Promise((resolve) => {
    if (!child || child.exitCode !== null) return resolve()
    child.once('exit', () => resolve())
    try { child.kill('SIGTERM') } catch { resolve() }
    setTimeout(() => { try { child.kill('SIGKILL') } catch { /* ignore */ } resolve() }, 3000)
  })
}

function spawnStub(socket, agentId) {
  const child = spawn(process.execPath, [STUB, '--socket', socket, '--agent-id', agentId], {
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  return child
}

function openSse(port, count) {
  const conns = []
  for (let i = 0; i < count; i += 1) {
    const req = http.get(
      { host: '127.0.0.1', port, path: '/api/events', headers: { accept: 'text/event-stream' } },
      (res) => {
        res.on('data', () => {})
        conns.push({ req, res })
      },
    )
    req.on('error', () => {})
  }
  return conns
}

function closeSse(conns) {
  for (const conn of conns) { try { conn.req.destroy() } catch { /* ignore */ } }
}

async function postMessages(port, count, concurrency = 8) {
  let next = 0
  async function worker() {
    while (next < count) {
      next += 1
      await fetch(`http://127.0.0.1:${port}/api/messages`, {
        method: 'POST',
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify({ text: `bench message ${next}` }),
      })
    }
  }
  await Promise.all(Array.from({ length: concurrency }, worker))
}

async function sampleAvg(pid, times = 5, gapMs = 200) {
  const values = []
  for (let i = 0; i < times; i += 1) {
    values.push(rssKb(pid))
    await sleep(gapMs)
  }
  return Math.round(values.reduce((a, b) => a + b, 0) / values.length)
}

async function runScenario(hubName, hubPath, scenario) {
  const hub = await startHub(hubPath)
  const stubs = []
  const sse = []
  let peakKb = 0
  let sampling = null
  try {
    await sleep(1500)
    if (scenario.agents) {
      for (let i = 1; i <= scenario.agents; i += 1) stubs.push(spawnStub(hub.socket, `${hubName}-a${i}`))
      await sleep(1200)
    }
    if (scenario.sse) {
      sse.push(...openSse(hub.port, scenario.sse))
      await sleep(1200)
    }
    if (scenario.messages) {
      if (scenario.peak) {
        sampling = setInterval(() => { peakKb = Math.max(peakKb, rssKb(hub.child.pid)) }, 100)
      }
      await postMessages(hub.port, scenario.messages)
      await sleep(1200)
    }
    const hubKb = await sampleAvg(hub.child.pid)
    const stubKb = stubs.reduce((sum, child) => sum + rssKb(child.pid), 0)
    const cpu = cpuPercent(hub.child.pid)
    return {
      hub: hubName,
      scenario: scenario.name,
      startupMs: hub.startupMs,
      hubRssMb: mb(hubKb),
      stubRssMb: mb(stubKb),
      peakRssMb: peakKb ? mb(peakKb) : null,
      idleCpuPct: cpu,
    }
  } finally {
    if (sampling) clearInterval(sampling)
    closeSse(sse)
    for (const child of stubs) { try { child.kill('SIGKILL') } catch { /* ignore */ } }
    await stopProc(hub.child)
    try { fs.unlinkSync(hub.socket) } catch { /* ignore */ }
    fs.rmSync(hub.dataDir, { recursive: true, force: true })
  }
}

const SCENARIOS = [
  { name: 'idle', agents: 0, sse: 0, messages: 0 },
  { name: '1-agent', agents: 1, sse: 0, messages: 0 },
  { name: '3-agents', agents: 3, sse: 0, messages: 0 },
  { name: '10-sse', agents: 0, sse: 10, messages: 0 },
  { name: '1000-messages', agents: 0, sse: 0, messages: 1000 },
  { name: 'peak(3a+10sse+1000msg)', agents: 3, sse: 10, messages: 1000, peak: true },
]

async function main() {
  fs.mkdirSync(TMP, { recursive: true })
  const wanted = (process.argv.find((arg) => arg.startsWith('--hubs=')) || '--hubs=node,go')
    .split('=')[1].split(',').map((s) => s.trim()).filter(Boolean)
  const results = []
  for (const hubName of wanted) {
    const hubPath = HUBS[hubName]
    if (!hubPath || !fs.existsSync(hubPath)) {
      console.error(`[bench] missing hub binary: ${hubName} -> ${hubPath}`)
      process.exitCode = 1
      continue
    }
    const sizeMb = Math.round((fs.statSync(hubPath).size / 1024 / 1024) * 10) / 10
    for (const scenario of SCENARIOS) {
      process.stdout.write(`[bench] ${hubName} / ${scenario.name} ... `)
      const row = await runScenario(hubName, hubPath, scenario)
      row.binarySizeMb = sizeMb
      results.push(row)
      console.log(`hub=${row.hubRssMb}MB peak=${row.peakRssMb ?? '-'}MB startup=${row.startupMs}ms`)
    }
  }
  const out = path.join(ART, 'bench-results.json')
  fs.writeFileSync(out, `${JSON.stringify(results, null, 2)}\n`)
  console.log(`\n[bench] wrote ${out}`)
  console.log('\n| hub | scenario | RSS MB | peak MB | stubs MB | startup ms | idle CPU % | binary MB |')
  console.log('|---|---|---|---|---|---|---|---|')
  for (const row of results) {
    console.log(`| ${row.hub} | ${row.scenario} | ${row.hubRssMb} | ${row.peakRssMb ?? '-'} | ${row.stubRssMb} | ${row.startupMs} | ${row.idleCpuPct} | ${row.binarySizeMb} |`)
  }
}

main().catch((error) => {
  console.error(error)
  process.exitCode = 1
})
