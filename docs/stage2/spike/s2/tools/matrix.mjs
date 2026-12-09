#!/usr/bin/env node
// S2 矩阵：对每种 runtime 通过 hub 起一个 agent，用最便宜模型跑一条 PONG 回合。
import fs from 'node:fs'
import path from 'node:path'

const HUB = process.env.S2_HUB || 'http://127.0.0.1:18099'
const OUT = path.resolve(import.meta.dirname, '../artifacts/s2-matrix.json')
const TIMEOUT_MS = 240000

const MATRIX = [
  { runtime: 'dsh', provider: 'opencode-go', model: 'deepseek-v4.1-flash' },
  { runtime: 'codex', provider: '', model: 'gpt-5.6-luna' },
  { runtime: 'claude', provider: '', model: 'haiku' },
  { runtime: 'pi', provider: 'opencode-go', model: 'deepseek-v4.1-flash' },
]

const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

async function jfetch(url, options) {
  const res = await fetch(url, options)
  const text = await res.text()
  let body
  try { body = JSON.parse(text) } catch { body = { raw: text } }
  return { status: res.status, body }
}

async function runOne(item) {
  const started = Date.now()
  const record = { ...item, ok: false, elapsedMs: 0, agentId: null, sessionId: null, capabilities: null, texts: [], events: 0, error: null }
  let agentId = null
  try {
    const created = await jfetch(`${HUB}/api/agents`, {
      method: 'POST', headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ runtime: item.runtime, provider: item.provider, model: item.model }),
    })
    if (!created.body.ok) throw new Error(`create failed: ${JSON.stringify(created.body)}`)
    agentId = created.body.agentId
    record.agentId = agentId
    record.capabilities = created.body.ready?.capabilities ?? null
    record.sessionId = created.body.ready?.sessionId ?? null

    const sent = await jfetch(`${HUB}/api/agents/${agentId}/send`, {
      method: 'POST', headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ text: 'Reply with exactly: PONG', mode: 'followup' }),
    })
    if (!sent.body.ok) throw new Error(`send failed: ${JSON.stringify(sent.body)}`)

    const deadline = Date.now() + TIMEOUT_MS
    let after = 0
    let ended = false
    while (Date.now() < deadline) {
      await sleep(500)
      const got = await jfetch(`${HUB}/api/agents/${agentId}/events?after=${after}`)
      if (!got.body.ok) continue
      for (const ev of got.body.events || []) {
        record.events += 1
        if (ev.type === 'event' && ev.event === 'text' && typeof ev.data?.text === 'string') record.texts.push(ev.data.text)
        if (ev.type === 'event' && ev.event === 'error') record.error = JSON.stringify(ev.data)
        if (ev.type === 'event' && ev.event === 'turn.end') { ended = true; record.turnEnd = ev.data }
        if (ev.type === 'event' && ev.event === 'status' && ev.data?.sessionId) record.sessionId = ev.data.sessionId
      }
      after = got.body.next ?? after
      if (ended) break
    }
    if (!ended) throw new Error('turn.end timeout')
    const joined = record.texts.join('\n')
    record.ok = joined.includes('PONG')
    if (!record.ok) record.error = `texts did not contain PONG: ${joined.slice(0, 300)}`
  } catch (error) {
    record.error = String(error.message || error)
  } finally {
    record.elapsedMs = Date.now() - started
    if (agentId) {
      await jfetch(`${HUB}/api/agents/${agentId}/stop`, { method: 'POST' }).catch(() => {})
    }
  }
  return record
}

async function main() {
  const only = (process.env.S2_RUNTIMES || '').split(',').map((x) => x.trim()).filter(Boolean)
  const selected = only.length ? MATRIX.filter((m) => only.includes(m.runtime)) : MATRIX
  const health = await jfetch(`${HUB}/api/health`)
  if (!health.body.ok) throw new Error('hub not healthy; start hub first')
  const results = []
  for (const item of selected) {
    process.stdout.write(`[matrix] ${item.runtime} (${item.model}) ... `)
    const record = await runOne(item)
    results.push(record)
    console.log(record.ok ? `PASS ${record.elapsedMs}ms` : `FAIL ${record.error}`)
  }
  fs.mkdirSync(path.dirname(OUT), { recursive: true })
  fs.writeFileSync(OUT, `${JSON.stringify(results, null, 2)}\n`)
  console.log('\n| runtime | model | result | elapsed | session |')
  console.log('|---|---|---|---|---|')
  for (const r of results) console.log(`| ${r.runtime} | ${r.model} | ${r.ok ? 'PASS' : 'FAIL'} | ${r.elapsedMs}ms | ${r.sessionId ?? '-'} |`)
  console.log(`\n[matrix] wrote ${OUT}`)
  if (results.some((r) => !r.ok)) process.exitCode = 1
}

main().catch((error) => { console.error(error); process.exitCode = 1 })
