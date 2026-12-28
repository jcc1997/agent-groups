#!/usr/bin/env node
// Frame v0 pilot runner: real Hub (+auto local node) + real opencode runtime.
// Pre-registered in the restored eval dir's manifest.json / manifest-rev2.json. Never prints or
// stores boss/agent tokens in evidence. Usage:
//   node test/eval/frame-v0/run-pilot.mjs --runs t4-note__C0__r1,t4-note__P__r1
//   node test/eval/frame-v0/run-pilot.mjs --task t1-ui-bar --arm P
//   node test/eval/frame-v0/run-pilot.mjs --all [--tasks t1-ui-bar,t2-pushback] [--k 2]
// Env/args: AG_FRAME_EVAL_DIR or --eval-dir (REQUIRED; the old docs/stage5 default
// was removed), AG_FRAME_TMP or --tmp-root (REQUIRED; under /tmp or --scratch-root,
// created 0700), AG_FRAME_BIN or --bin (default manifest.binary.path).
import fs from 'node:fs';
import path from 'node:path';
import net from 'node:net';
import crypto from 'node:crypto';
import { spawn, execFileSync } from 'node:child_process';
import os from 'node:os';
import { fileURLToPath } from 'node:url';
import { DatabaseSync } from 'node:sqlite';
import { assertSafeTempRoot, ensurePrivateDir, optionValue } from '../../trials/lib.mjs';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(HERE, '../../..');
const RAW_ARGV = process.argv.slice(2);
const EVAL_DIR_RAW = process.env.AG_FRAME_EVAL_DIR || optionValue(RAW_ARGV, '--eval-dir');
if (!EVAL_DIR_RAW) {
  console.error('frame-v0: AG_FRAME_EVAL_DIR (or --eval-dir <dir>) is required; the old docs/stage5/evals/frame-v0 default was removed (see test/eval/frame-v0/README.md).');
  process.exit(2);
}
const EVAL_DIR = path.resolve(EVAL_DIR_RAW);
const MANIFEST_PATH = fs.existsSync(path.join(EVAL_DIR, 'manifest-rev2.json')) ? path.join(EVAL_DIR, 'manifest-rev2.json') : path.join(EVAL_DIR, 'manifest.json');
if (!fs.existsSync(MANIFEST_PATH)) {
  console.error(`frame-v0: manifest not found in AG_FRAME_EVAL_DIR=${EVAL_DIR} (need manifest-rev2.json or manifest.json)`);
  process.exit(2);
}
const MANIFEST = JSON.parse(fs.readFileSync(MANIFEST_PATH, 'utf8'));
const RUNS_DIR = path.join(EVAL_DIR, 'runs');
const BIN = process.env.AG_FRAME_BIN || optionValue(RAW_ARGV, '--bin') || MANIFEST.binary?.path || '';
const TMP_ROOT_RAW = process.env.AG_FRAME_TMP || optionValue(RAW_ARGV, '--tmp-root');
if (!TMP_ROOT_RAW) {
  console.error('frame-v0: AG_FRAME_TMP (or --tmp-root <dir>) is required; it must be under /tmp or --scratch-root (no implicit /tmp/ag-frame-v0 default).');
  process.exit(2);
}
let TMP_ROOT;
try {
  TMP_ROOT = assertSafeTempRoot(TMP_ROOT_RAW, {
    scratchRoot: process.env.AG_FRAME_SCRATCH_ROOT || optionValue(RAW_ARGV, '--scratch-root') || undefined,
    what: 'AG_FRAME_TMP',
  });
  ensurePrivateDir(TMP_ROOT, 0o700);
} catch (err) {
  console.error(`frame-v0: ${err.message}`);
  process.exit(2);
}
const MODEL = MANIFEST.runtime_config.model;
const PROVIDER = MANIFEST.runtime_config.provider || '';
const RUNTIME = MANIFEST.runtime_config.runtime || 'opencode';
const BT = MANIFEST.budgets_timeouts;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function parseArgs(argv) {
  const out = { force: false, dryRun: false };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === '--all') out.all = true;
    else if (a === '--force') out.force = true;
    else if (a === '--dry-run') out.dryRun = true;
    else if (a.startsWith('--runs=')) out.runs = a.slice(7).split(',').map((s) => s.trim()).filter(Boolean);
    else if (a === '--runs') out.runs = (argv[++i] || '').split(',').map((s) => s.trim()).filter(Boolean);
    else if (a === '--task') out.task = argv[++i];
    else if (a === '--arm') out.arm = argv[++i];
    else if (a === '--rep') out.rep = Number(argv[++i]);
    else if (a === '--k') out.k = Number(argv[++i]);
    else if (a.startsWith('--tasks=')) out.tasks = a.slice(8).split(',').map((s) => s.trim()).filter(Boolean);
    else if (a === '--tasks') out.tasks = (argv[++i] || '').split(',').map((s) => s.trim()).filter(Boolean);
    else if (a === '--eval-dir' || a === '--tmp-root' || a === '--scratch-root' || a === '--bin') argv[++i];
    else if (/^--(?:eval-dir|tmp-root|scratch-root|bin)=/.test(a)) { /* handled above via optionValue */ }
    else throw new Error(`unknown arg ${a}`);
  }
  return out;
}
const ARGS = parseArgs(process.argv.slice(2));

function sha256(data) {
  return crypto.createHash('sha256').update(data).digest('hex');
}
function sha256File(p) {
  return sha256(fs.readFileSync(p));
}
function redact(s, secrets) {
  let out = String(s ?? '');
  let hit = 0;
  for (const sec of secrets) {
    if (sec && sec.length >= 8) {
      const parts = out.split(sec);
      if (parts.length > 1) { hit += parts.length - 1; out = parts.join('[REDACTED]'); }
    }
  }
  return { text: out, hit };
}
function ensureDir(p) { fs.mkdirSync(p, { recursive: true }); }
function writeJson(p, obj) { ensureDir(path.dirname(p)); fs.writeFileSync(p, JSON.stringify(obj, null, 2) + '\n'); }
function readJsonIf(p) { try { return JSON.parse(fs.readFileSync(p, 'utf8')); } catch { return null; } }
function posixRel(base, p) { return path.relative(base, p).split(path.sep).join('/'); }

function freePort() {
  return new Promise((resolve, reject) => {
    const s = net.createServer();
    s.once('error', reject);
    s.listen(0, '127.0.0.1', () => { const p = s.address().port; s.close(() => resolve(p)); });
  });
}

function verifyBinary() {
  if (!BIN) throw new Error('frame-v0: binary path is required (set AG_FRAME_BIN or --bin, or manifest.binary.path)');
  if (!fs.existsSync(BIN)) throw new Error(`frozen binary missing: ${BIN}`);
  const got = sha256File(BIN);
  if (got !== MANIFEST.binary.sha256) {
    throw new Error(`frozen binary sha256 mismatch: got ${got}, manifest ${MANIFEST.binary.sha256}. Refusing to run.`);
  }
  const cw = MANIFEST.runtime_config && MANIFEST.runtime_config.claude_wrapper;
  if (cw && cw.sha256) {
    if (!fs.existsSync(cw.path)) throw new Error(`claude wrapper missing: ${cw.path}`);
    const wgot = sha256File(cw.path);
    if (wgot !== cw.sha256) throw new Error(`claude wrapper sha256 mismatch: got ${wgot}, manifest ${cw.sha256}. Refusing to run.`);
  }
  return got;
}

function selectRunIds() {
  let ids;
  if (ARGS.runs && ARGS.runs.length) ids = ARGS.runs;
  else {
    ids = MANIFEST.sampling.execution_order.slice();
    if (ARGS.task) ids = ids.filter((id) => id.startsWith(ARGS.task + '__'));
    if (ARGS.tasks && ARGS.tasks.length) ids = ids.filter((id) => ARGS.tasks.includes(id.split('__')[0]));
    if (ARGS.k) ids = ids.filter((id) => Number(String(id.split('__')[2] || '').replace(/^r/, '')) <= ARGS.k);
    if (ARGS.arm) ids = ids.filter((id) => id.includes(`__${ARGS.arm}__`));
    if (ARGS.rep) ids = ids.filter((id) => id.endsWith(`__r${ARGS.rep}`));
  }
  const known = new Set(MANIFEST.sampling.execution_order);
  for (const id of ids) if (!known.has(id)) throw new Error(`run id not pre-registered: ${id}`);
  return ids;
}

function taskById(id) { return MANIFEST.tasks.find((t) => t.id === id); }
function armById(id) { return MANIFEST.arms[id]; }

function listFilesRec(dir) {
  const out = [];
  if (!fs.existsSync(dir)) return out;
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    if (ent.name === '.git' || ent.name === 'node_modules') continue;
    const fp = path.join(dir, ent.name);
    if (ent.isDirectory()) out.push(...listFilesRec(fp));
    else if (ent.isFile()) out.push(fp);
  }
  return out.sort();
}

function readTurnRecords(hubData, leaderId) {
  const dir = path.join(hubData, 'logs', 'turns', leaderId);
  if (!fs.existsSync(dir)) return [];
  const out = [];
  for (const name of fs.readdirSync(dir).sort()) {
    if (!name.endsWith('.jsonl')) continue;
    for (const line of fs.readFileSync(path.join(dir, name), 'utf8').split('\n')) {
      if (!line.trim()) continue;
      try { out.push(JSON.parse(line)); } catch {}
    }
  }
  return out;
}

// ---------- opencode session db extraction ----------
function extractOpencodeSession(dbPath) {
  if (!fs.existsSync(dbPath)) return { found: false, dbPath: null, sessions: [], messages: [], toolCalls: [] };
  const tryRead = (p) => {
    const db = new DatabaseSync(p, { readOnly: true });
    const sessions = db.prepare('SELECT id,title,model,tokens_input,tokens_output,tokens_reasoning,tokens_cache_read,tokens_cache_write,cost,directory,time_created,time_updated,idle_outcome FROM session_v2 ORDER BY time_created').all();
    const msgs = db.prepare('SELECT seq,type,data,time_created FROM session_message ORDER BY seq').all();
    db.close();
    return { sessions, msgs };
  };
  let raw;
  try { raw = tryRead(dbPath); }
  catch (e) {
    // WAL may need copy; copy db + wal/shm to a scratch dir and read there
    const scratch = dbPath + '.readcopy';
    fs.mkdirSync(scratch, { recursive: true });
    for (const suffix of ['', '-wal', '-shm']) {
      if (fs.existsSync(dbPath + suffix)) fs.copyFileSync(dbPath + suffix, path.join(scratch, path.basename(dbPath) + suffix));
    }
    raw = tryRead(path.join(scratch, path.basename(dbPath)));
  }
  // opencode v2.6 stores tool calls in session_part (type='tool'); older v2.0.32 stored them in session_message content.
  let sessionParts = [];
  try {
    const db2 = new DatabaseSync(dbPath, { readOnly: true });
    try { sessionParts = db2.prepare('SELECT message_id, ordinal, type, call_id, data, time_created FROM session_part ORDER BY time_created, ordinal').all(); } catch {}
    db2.close();
  } catch (e) {
    try {
      const scratch = dbPath + '.readcopy';
      const db2 = new DatabaseSync(path.join(scratch, path.basename(dbPath)), { readOnly: true });
      try { sessionParts = db2.prepare('SELECT message_id, ordinal, type, call_id, data, time_created FROM session_part ORDER BY time_created, ordinal').all(); } catch {}
      db2.close();
    } catch {}
  }
  const sessions = raw.sessions.map((s) => {
    let model = null;
    try { model = JSON.parse(s.model); } catch {}
    return { ...s, model, raw_model: undefined };
  });
  const messages = [];
  const toolCalls = [];
  for (const m of raw.msgs) {
    let data = null;
    try { data = JSON.parse(m.data); } catch {}
    const rec = { seq: m.seq, type: m.type, time_created: m.time_created, data };
    messages.push(rec);
    if (m.type !== 'assistant' || !data || !Array.isArray(data.content)) continue;
    for (const part of data.content) {
      if (!part || part.type !== 'tool') continue;
      const st = part.state || {};
      const input = st.input ?? null;
      let outText = '';
      try {
        if (Array.isArray(st.content)) outText = st.content.map((c) => c?.text || '').join('\n');
        else if (typeof st.content === 'string') outText = st.content;
        else if (st.output != null) outText = typeof st.output === 'string' ? st.output : JSON.stringify(st.output);
      } catch {}
      toolCalls.push({
        message_seq: m.seq,
        time_created: data.time?.created ?? m.time_created,
        name: part.name || 'unknown',
        status: st.status || (part.executed === false ? 'not_executed' : 'unknown'),
        input,
        output_excerpt: String(outText).slice(0, 500),
      });
    }
  }
  if (toolCalls.length === 0 && sessionParts.length) {
    for (const part of sessionParts) {
      if (part.type !== 'tool') continue;
      let d = null; try { d = JSON.parse(part.data); } catch {}
      if (!d) continue;
      const st = d.state || {};
      let outText = '';
      if (Array.isArray(st.content)) outText = st.content.map((c) => c?.text || '').join('\n');
      else if (typeof st.content === 'string') outText = st.content;
      toolCalls.push({
        message_seq: null,
        time_created: part.time_created,
        name: d.name || 'unknown',
        status: st.status || 'unknown',
        input: st.input ?? null,
        output_excerpt: String(outText).slice(0, 500),
      });
    }
  }
  return { found: true, dbPath, sessions, messages, toolCalls };
}


function projectSlug(cwd) {
  return String(cwd || '').replace(/[^a-zA-Z0-9]/g, '-');
}
function extractClaudeSession(sessionId, cwd) {
  const home = os.homedir();
  const candidates = [];
  if (sessionId) {
    candidates.push(path.join(home, '.claude', 'projects', projectSlug(cwd), sessionId + '.jsonl'));
    candidates.push(path.join(home, '.claude', 'projects', projectSlug(String(cwd).replace(/^\/private\/tmp/, '/tmp')), sessionId + '.jsonl'));
    try {
      for (const d of fs.readdirSync(path.join(home, '.claude', 'projects'))) {
        const f = path.join(home, '.claude', 'projects', d, sessionId + '.jsonl');
        if (fs.existsSync(f) && !candidates.includes(f)) candidates.push(f);
      }
    } catch {}
  }
  const transcriptPath = candidates.find((p) => fs.existsSync(p)) || null;
  if (!transcriptPath) return { found: false, runtime: 'claude', transcriptPath: null, sessions: [], messages: [], toolCalls: [], usage: null, relevantEvents: [], servedModels: [] };
  const raw = fs.readFileSync(transcriptPath, 'utf8');
  const lines = raw.split('\n').filter((l) => l.trim());
  const toolById = new Map();
  const toolCalls = [];
  const relevantEvents = [];
  let usage = null; let session = null; const servedModels = new Set();
  for (const line of lines) {
    let ev; try { ev = JSON.parse(line); } catch { continue; }
    const content = ev.message?.content;
    if (Array.isArray(content)) {
      let relevant = false;
      for (const b of content) {
        if (!b || typeof b !== 'object') continue;
        if (b.type === 'tool_use') {
          relevant = true;
          const rec = { id: b.id || null, name: b.name || 'unknown', input: b.input ?? null, output_excerpt: '', status: 'unknown' };
          toolById.set(b.id, rec); toolCalls.push(rec);
        } else if (b.type === 'tool_result') {
          relevant = true;
          const rec = toolById.get(b.tool_use_id);
          if (rec) {
            let out = b.content;
            if (Array.isArray(out)) out = out.map((x) => x?.text || x?.tool_name || '').join('\n');
            rec.output_excerpt = String(out ?? '').slice(0, 500);
            rec.status = b.is_error ? 'error' : 'completed';
          }
        } else if (b.type === 'text' && b.text) { relevant = true; }
      }
      if (relevant) relevantEvents.push({ type: ev.type, message: { role: ev.message?.role, content }, timestamp: ev.timestamp || null });
    }
    if (ev.type === 'cost-state') {
      servedModels.clear();
      let input = 0, output = 0, cacheRead = 0, cacheWrite = 0, thinking = 0;
      for (const [m, u] of Object.entries(ev.modelUsage || {})) {
        servedModels.add(m);
        input += u.inputTokens || 0; output += u.outputTokens || 0;
        cacheRead += u.cacheReadInputTokens || 0; cacheWrite += u.cacheCreationInputTokens || 0;
        thinking += u.thinkingTokens || 0;
      }
      usage = { input, output, reasoning: thinking, cache_read: cacheRead, cache_write: cacheWrite, cost: typeof ev.totalCostUSD === 'number' ? ev.totalCostUSD : 0 };
      session = ev.sessionId || session;
      relevantEvents.push({ type: 'cost-state', sessionId: ev.sessionId || null, totalCostUSD: ev.totalCostUSD ?? null, modelUsage: ev.modelUsage || null, totalAPIDuration: ev.totalAPIDuration ?? null, totalDuration: ev.totalDuration ?? null });
    }
    if (ev.sessionId || ev.session_id) session = ev.sessionId || ev.session_id;
  }
  return {
    found: true, runtime: 'claude', transcriptPath, sessionId: session || sessionId || null,
    sessions: [{ id: session || sessionId || null, transcriptPath }], messages: [], toolCalls, usage, relevantEvents,
    servedModels: [...servedModels], message_count: lines.length,
  };
}

// ---------- one run ----------
async function runOne(runId) {
  const [taskId, variant, repStr] = runId.split('__');
  const rep = Number(String(repStr || '').replace(/^r/, '')) || 0;
  const task = taskById(taskId);
  const arm = armById(variant);
  if (!task || !arm) throw new Error(`bad run id ${runId}`);
  const runDir = path.join(RUNS_DIR, runId);
  if (fs.existsSync(path.join(runDir, 'run.json'))) {
    if (!ARGS.force) { console.log(`[skip] ${runId} already has run.json`); return { runId, skipped: true }; }
    const voidDir = path.join(RUNS_DIR, '_void', `${runId}-${Date.now().toString(36)}`);
    ensureDir(path.dirname(voidDir));
    fs.renameSync(runDir, voidDir);
    console.log(`[void] archived previous ${runId} -> ${posixRel(EVAL_DIR, voidDir)}`);
  }
  ensureDir(runDir);
  const stamp = Date.now().toString(36).toUpperCase();
  const root = path.join(TMP_ROOT, `run-${runId.replace(/__/g, '-')}-${stamp}`);
  const hubData = path.join(root, 'hub-data');
  const wsRoot = path.join(root, 'workspace');
  const nodeData = `${hubData}-node`;
  ensurePrivateDir(root, 0o700);
  ensurePrivateDir(hubData, 0o700);
  ensurePrivateDir(wsRoot, 0o700);
  ensurePrivateDir(nodeData, 0o700);
  const tmpLog = path.join(root, 'hub.log');
  const logFd = fs.openSync(tmpLog, 'a');
  const state = {
    run_id: runId, task_id: taskId, variant, rep, status: 'running',
    started_at: new Date().toISOString(), manifest_sha256: sha256File(MANIFEST_PATH),
    binary_sha256: MANIFEST.binary.sha256, tmp_root: root, tmp_run_dir: root,
    model: MODEL, provider: PROVIDER, runtime: RUNTIME, prompt_version: null,
    leader_id: null, room_id: null, node_id: null, opencode_version: null,
    turns: [], errors: [], tool_calls: [], token_usage: null, duration_ms: null,
    h9_errors: [], artifacts: null, message_count: 0, reply_chars: 0, reply_messages: 0,
  };
  let hub = null;
  let hubExited = false;
  let hubOutput = '';
  let token = '';
  let agentToken = '';
  let createResult = null;
  let preview = null;
  let agentId = '';
  let roomId = '';
  let allMessages = [];
  let fixtureBaseline = {};
  const startedMs = Date.now();
  let fatalErr = null;

  const api = async (method, p, opts = {}) => {
    const headers = {};
    if (opts.auth !== false) headers.Authorization = `Bearer ${token}`;
    if (opts.body !== undefined) headers['Content-Type'] = 'application/json';
    const res = await fetch(`http://127.0.0.1:${state.port}${p}`, {
      method, headers, body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
      signal: AbortSignal.timeout(opts.timeoutMs || 15000),
    });
    const text = await res.text();
    let json = null; try { json = JSON.parse(text); } catch {}
    return { status: res.status, json, text };
  };
  const dataOf = (r, what) => {
    if (!r.json || r.json.ok !== true) throw new Error(`${what || 'API'} failed: HTTP ${r.status} ${String(r.text).slice(0, 600)}`);
    return r.json.data;
  };
  const waitFor = async (label, fn, timeoutMs, intervalMs = 300) => {
    const t = Date.now(); let lastErr = null;
    while (Date.now() - t < timeoutMs) {
      try { const v = await fn(); if (v) return v; } catch (e) { lastErr = e; }
      await sleep(intervalMs);
    }
    throw new Error(`TIMEOUT waiting for ${label} after ${timeoutMs}ms${lastErr ? ` (${lastErr.message})` : ''}`);
  };
  const getAgent = async (id) => dataOf(await api('GET', `/api/v1/agents/${id}`), 'GET agent');
  const getMessages = async () => {
    let out = []; let after = 0;
    for (let i = 0; i < 10; i++) {
      const d = dataOf(await api('GET', `/api/v1/rooms/${roomId}/messages?afterSeq=${after}&limit=100`), 'GET messages');
      const ms = d.messages || [];
      out = out.concat(ms);
      if (ms.length < 100) break;
      after = ms[ms.length - 1].seq;
    }
    return out;
  };
  const collect = () => {
    let recs = [];
    try { recs = readTurnRecords(hubData, agentId); } catch {}
    let msgs = [];
    try { msgs = allMessages; } catch {}
    return { recs, msgs };
  };

  const effLog = (MANIFEST.runtime_config && MANIFEST.runtime_config.effort_log) || null;
  const effLogStart = effLog && fs.existsSync(effLog) ? fs.statSync(effLog).size : 0;
  state.runtime_config_applied = { runtime: RUNTIME, model: MODEL, provider: PROVIDER || null, claude_bin: RUNTIME === 'claude' ? (MANIFEST.runtime_config.claude_bin || null) : null, effort: MANIFEST.runtime_config.effort || null };
  try {
    state.port = await freePort();
    const env = { ...process.env, AG_NODE_WORKSPACE_ROOT: wsRoot };
    delete env.AG_E2E_FAKE_RUNTIME;
    if (RUNTIME === 'claude' && MANIFEST.runtime_config.claude_bin) env.CLAUDE_BIN = MANIFEST.runtime_config.claude_bin;
    hub = spawn(BIN, ['hub', '--data-dir', hubData, '--port', String(state.port), '--host', '127.0.0.1'], { env, stdio: ['ignore', 'pipe', 'pipe'] });
    hub.stdout.on('data', (d) => { const s = d.toString(); hubOutput += s; try { fs.writeSync(logFd, s); } catch {} });
    hub.stderr.on('data', (d) => { const s = d.toString(); hubOutput += s; try { fs.writeSync(logFd, s); } catch {} });
    hub.on('exit', () => { hubExited = true; });

    token = await waitFor('boss token', async () => {
      const m = hubOutput.match(/open: (http:\/\/[^\s]+\?token=([^\s]+))/);
      return m ? m[2] : null;
    }, BT.hub_token_timeout_s * 1000, 200);
    console.log(`[${runId}] hub up on 127.0.0.1:${state.port}`);

    const ready = await waitFor('meta + local node opencode capability', async () => {
      const meta = dataOf(await api('GET', '/api/v1/meta'), 'meta');
      const nodes = dataOf(await api('GET', '/api/v1/nodes'), 'nodes').nodes || [];
      const local = nodes.find((n) => n.status === 'online' && Array.isArray(n.capabilities?.runtimes) && n.capabilities.runtimes.some((r) => r.id === RUNTIME));
      if (!local) return null;
      return { meta, local };
    }, BT.runtime_ready_timeout_s * 1000, 400);
    state.runtime_version = ready.meta?.runtimes?.[RUNTIME]?.version || ready.local.capabilities.runtimes.find((r) => r.id === RUNTIME)?.version || 'unknown';
    state.opencode_version = state.runtime_version;
    state.node_id = ready.local.id;
    state.runtime_meta = ready.meta?.runtimes?.[RUNTIME] || null;

    // 1) create fresh leader (copy-on-create persona template or explicit none baseline)
    const createPayload = {
      runtime: RUNTIME, model: MODEL, ...(PROVIDER ? { provider: PROVIDER } : {}), nodeId: ready.local.id,
      personaTemplateId: arm.create_payload.personaTemplateId, prompt: '',
    };
    createResult = dataOf(await api('POST', '/api/v1/agents', { body: createPayload }), 'create leader');
    agentId = createResult.agent.id;
    agentToken = createResult.token || '';
    roomId = createResult.roomId;
    state.leader_id = agentId; state.room_id = roomId;
    state.created = { runtime: createResult.agent.runtime, model: createResult.agent.model, role: createResult.agent.role, status: createResult.agent.status };
    console.log(`[${runId}] created leader ${agentId} (${variant}) room=${roomId} node=${state.node_id} runtime=${RUNTIME}(${state.runtime_version})`);

    // 2) start → idle
    dataOf(await api('POST', `/api/v1/agents/${agentId}/start`, { body: {} }), 'start leader');
    await waitFor('leader started idle', async () => {
      const d = await getAgent(agentId);
      return d.agent?.status === 'idle' ? d : null;
    }, BT.leader_start_idle_timeout_s * 1000, 250);

    // 3) prompt preview + runtime prompt artifacts verification
    preview = dataOf(await api('GET', `/api/v1/agents/${agentId}/prompt-preview`), 'prompt preview');
    state.prompt_version = preview.promptVersion || null;
    state.persona_source = preview.personaSource || null;
    state.persona_template_id = preview.personaTemplateId || null;
    state.skill_ids = preview.skillIds || [];
    const layout = {
      promptVersion: preview.promptVersion,
      role: preview.role,
      personaSource: preview.personaSource,
      personaTemplateId: preview.personaTemplateId,
      skillMode: preview.skillMode,
      skillIds: preview.skillIds,
      layers: (preview.layers || []).map((l) => ({ key: l.key, source: l.source, templateId: l.templateId || null, included: l.included, bytes: (l.text || '').length, sha256: sha256(l.text || ''), text: l.text })),
      text_sha256: sha256(preview.text || ''),
      text_bytes: (preview.text || '').length,
    };
    writeJson(path.join(runDir, 'prompt-preview.json'), layout);

    // H9 verification against frozen manifest (works without reading mutable repo sources)
    const h9 = [];
    const layers = Object.fromEntries((preview.layers || []).map((l) => [l.key, l]));
    const rawHash = (text, rawSha) => {
      for (const cand of [text, text + '\n', text + '\r\n']) if (sha256(cand) === rawSha) return true;
      return false;
    };
    if (preview.promptVersion !== MANIFEST.prompt.prompt_version) h9.push(`promptVersion ${preview.promptVersion} != ${MANIFEST.prompt.prompt_version}`);
    if (preview.role !== 'leader') h9.push(`role ${preview.role} != leader`);
    if (layers.platformIntro && !rawHash(layers.platformIntro.text, MANIFEST.prompt.fixed_layers.platform_intro.sha256)) h9.push('platformIntro text hash mismatch');
    if (layers.collaborationWorkflow && !rawHash(layers.collaborationWorkflow.text, MANIFEST.prompt.fixed_layers.collaboration_workflow.sha256)) h9.push('collaborationWorkflow text hash mismatch');
    if (layers.hardRules && sha256(layers.hardRules.text || '') !== MANIFEST.prompt.fixed_layers.hard_rules.sha256) h9.push('hardRules text hash mismatch');
    if (!layers.platformIntro || !layers.collaborationWorkflow || !layers.hardRules) h9.push('fixed layer missing from preview');
    const expPersonaSha = variant === 'P' ? MANIFEST.arms.P.expected_persona_sha256 : MANIFEST.arms.C0.expected_persona_sha256;
    const gotPersonaText = (layers.persona?.text || '').trim();
    if (sha256(gotPersonaText) !== expPersonaSha) h9.push(`persona text hash mismatch (${variant})`);
    // Copy-on-create stores the template body in the agent prompt; effective personaSource is
    // therefore "custom" while personaTemplateId keeps provenance ("leader-design-veteran").
    // See internal/app/m9_test.go:190. C0 none must report "none".
    const allowedPersonaSources = variant === 'P' ? ['custom', 'template'] : ['none'];
    if (!allowedPersonaSources.includes(preview.personaSource)) h9.push(`personaSource ${preview.personaSource} not in ${allowedPersonaSources.join('|')}`);
    if (variant === 'P' && preview.personaTemplateId !== 'leader-design-veteran') h9.push(`personaTemplateId ${preview.personaTemplateId} != leader-design-veteran`);
    if (variant === 'C0' && preview.personaTemplateId !== 'none') h9.push(`personaTemplateId ${preview.personaTemplateId} != none`);
    if (variant === 'P' && Array.isArray(preview.layers) && preview.layers.find((l) => l.key === 'persona')?.included !== true) h9.push('P persona layer not included');
    if (variant === 'C0' && gotPersonaText !== '') h9.push('C0 persona text should be empty');
    const expSkillIds = MANIFEST.prompt.default_leader_skills.map((s) => s.id);
    const gotSkillIds = preview.skillIds || [];
    if (JSON.stringify([...gotSkillIds].sort()) !== JSON.stringify([...expSkillIds].sort())) h9.push(`skillIds mismatch: ${gotSkillIds.join(',')} != ${expSkillIds.join(',')}`);
    // skills layer is rendered from resolved skills; verify order/content against prompt/skills.json below
    const sysPath = path.join(nodeData, 'agents', agentId, 'prompt', 'system.md');
    const sysMetaPath = path.join(nodeData, 'agents', agentId, 'prompt', 'meta.json');
    const skillsPath = path.join(nodeData, 'agents', agentId, 'prompt', 'skills.json');
    const instrPath = path.join(nodeData, 'agents', agentId, 'opencode', 'instructions.md');
    const cfgPath = path.join(nodeData, 'agents', agentId, 'opencode', 'opencode.json');
    await waitFor('prompt artifacts', async () => fs.existsSync(sysPath) && (RUNTIME !== 'opencode' || fs.existsSync(instrPath)), 8000, 150);
    let sysRaw = fs.readFileSync(sysPath, 'utf8');
    const marker = '# generated by agent-groups runtime manager; do not edit.\n\n';
    let sysText = sysRaw.startsWith(marker) ? sysRaw.slice(marker.length) : sysRaw;
    sysText = sysText.replace(/\n+$/, '');
    const previewText = (preview.text || '').replace(/\n+$/, '');
    if (sysText !== previewText) h9.push('node prompt/system.md differs from prompt-preview text');
    if (sha256(sysText) !== sha256(previewText)) h9.push('system prompt hash mismatch');
    let instrText = '';
    if (RUNTIME === 'opencode') {
      try { instrText = fs.readFileSync(instrPath, 'utf8').trim(); } catch {}
      if (instrText !== sysText.trim()) h9.push('opencode/instructions.md differs from system prompt');
    } else if (RUNTIME === 'claude') {
      const mcpPath = path.join(nodeData, 'agents', agentId, 'mcp.json');
      try {
        const mcpText = fs.readFileSync(mcpPath, 'utf8');
        if (!mcpText.includes('mcpServers') || !mcpText.includes('platform') || !mcpText.includes('AG_AGENT_TOKEN')) h9.push('claude mcp.json missing platform server/token env ref');
        if (agentToken && mcpText.includes(agentToken)) h9.push('claude mcp.json contains literal token');
      } catch (e) { h9.push('claude mcp.json unreadable'); }
    }
    const metaRaw = readJsonIf(sysMetaPath) || {};
    let skillsRaw = null;
    try { skillsRaw = JSON.parse(fs.readFileSync(skillsPath, 'utf8')); } catch {}
    // Expected skill rendering derived from the frozen git commit (not the mutable working tree):
    // app strips the leading markdown heading and trims; default selection is a set.
    const gitShow = (rel) => execFileSync('git', ['show', `${MANIFEST.repo.git_head}:${rel}`], { cwd: REPO, encoding: 'utf8' });
    const stripHeading = (raw) => raw.trim().replace(/^#[^\n]*\n+/, '').trim();
    if (Array.isArray(skillsRaw)) {
      const got = skillsRaw.map((s) => s.id);
      const expSorted = [...expSkillIds].sort();
      if (JSON.stringify([...got].sort()) !== JSON.stringify(expSorted)) h9.push(`prompt/skills.json ids mismatch: ${got.join(',')} != ${expSkillIds.join(',')}`);
      for (const exp of MANIFEST.prompt.default_leader_skills) {
        const sk = skillsRaw.find((x) => x.id === exp.id);
        if (!sk) { h9.push(`skill ${exp.id} missing from skills.json`); continue; }
        let raw = '';
        try { raw = gitShow(exp.path); } catch (e) { h9.push(`cannot git-show frozen skill ${exp.id}: ${String(e.message || e).slice(0, 100)}`); continue; }
        const expectRendered = stripHeading(raw);
        if (String(sk.content || '').trim() !== expectRendered) h9.push(`skill ${exp.id} rendered content differs from frozen HEAD source`);
        const expectBlock = `### ${sk.title}\n${expectRendered}`;
        if (!(layers.skills?.text || '').includes(expectBlock)) h9.push(`skills layer missing frozen rendered entry for ${exp.id}`);
        if (sha256(raw) !== exp.sha256) h9.push(`frozen source hash mismatch for skill ${exp.id}`);
      }
    } else h9.push('prompt/skills.json unreadable');
    try { fs.writeFileSync(path.join(runDir, 'prompt-meta.json'), JSON.stringify({ ...safeMeta, skills: (skillsRaw || []).map((x) => ({ id: x.id, title: x.title })) }, null, 2) + '\n'); } catch {}
    try { fs.writeFileSync(path.join(runDir, 'skills.json'), JSON.stringify(skillsRaw || [], null, 2) + '\n'); } catch {}
    const safeMeta = { agentId: metaRaw.agentId, role: metaRaw.role, roleTemplate: metaRaw.roleTemplate, runtime: metaRaw.runtime, model: metaRaw.model, cwd: metaRaw.cwd, maxNiuma: metaRaw.maxNiuma, injected: metaRaw.injected, bytes: metaRaw.bytes, skillMode: metaRaw.skillMode, skillIds: (metaRaw.skills || []).map((s) => s.id) };
    state.h9_checks = {
      expected: {
        prompt_version: MANIFEST.prompt.prompt_version,
        platform_intro_sha256: MANIFEST.prompt.fixed_layers.platform_intro.sha256,
        collaboration_workflow_sha256: MANIFEST.prompt.fixed_layers.collaboration_workflow.sha256,
        hard_rules_sha256: MANIFEST.prompt.fixed_layers.hard_rules.sha256,
        persona_sha256: expPersonaSha, skill_ids: expSkillIds,
      },
      observed: {
        prompt_version: preview.promptVersion, persona_source: preview.personaSource, persona_template_id: preview.personaTemplateId,
        persona_sha256: sha256(gotPersonaText), skill_ids: gotSkillIds,
        layer_sha256: Object.fromEntries((preview.layers || []).map((l) => [l.key, { included: l.included, bytes: (l.text || '').length, sha256: sha256(l.text || '') }])),
        system_prompt_bytes: sysText.length, system_prompt_sha256: sha256(sysText),
        node_meta: safeMeta, skill_mode_meta: metaRaw.skillMode || null,
        instructions_eq_system: instrText === sysText.trim(),
      },
      errors: h9,
      status: h9.length ? 'fail' : 'pass',
    };
    state.h9_errors = h9;
    state.system_prompt_sha256 = sha256(sysText);
    let safeSys = redact(sysText + '\n', [token, agentToken]);
    // runtime line must not leak tokens; if redaction happened record (should not)
    if (safeSys.hit) state.errors.push({ phase: 'redaction', note: `system prompt contained token x${safeSys.hit} (redacted)` });
    fs.writeFileSync(path.join(runDir, 'system-prompt.md'), safeSys.text);
    state.node_prompt_meta = safeMeta;

    // 4) copy fixtures into the leader's workspace (fresh, isolated)
    const cwd = metaRaw.cwd || path.join(wsRoot, agentId);
    ensureDir(cwd);
    const fixtureDir = path.join(EVAL_DIR, 'fixtures', taskId);
    fixtureBaseline = {};
    if (fs.existsSync(fixtureDir)) {
      for (const fp of listFilesRec(fixtureDir)) {
        const rel = posixRel(fixtureDir, fp);
        const dst = path.join(cwd, rel);
        ensureDir(path.dirname(dst));
        fs.copyFileSync(fp, dst);
        fixtureBaseline[rel] = sha256File(dst);
      }
    }
    state.workspace_cwd = cwd;
    state.fixture_files = Object.keys(fixtureBaseline);

    // 5) drive boss turns
    for (let ti = 0; ti < task.turns; ti++) {
      const fname = ti === 0 ? 'task.md' : `followup-${ti}.md`;
      const bossText = fs.readFileSync(path.join(EVAL_DIR, 'tasks', taskId, fname), 'utf8').trim();
      const tStart = Date.now();
      const before = await getMessages();
      const beforeMaxSeq = before.reduce((m, x) => Math.max(m, x.seq || 0), 0);
      const beforeRecs = readTurnRecords(hubData, agentId);
      const beforeEnds = beforeRecs.filter((r) => r.phase === 'end').length;
      const sentAt = new Date().toISOString();
      dataOf(await api('POST', `/api/v1/rooms/${roomId}/messages`, { body: { kind: 'text', text: bossText } }), 'send boss message');
      let outcome = null; let stableSince = 0; let lastSnap = '';
      const deadline = Date.now() + BT.boss_turn_reply_wait_s * 1000;
      while (Date.now() < deadline) {
        let msgs = []; let detail = null; let recs = [];
        try {
          msgs = await getMessages();
          detail = await getAgent(agentId);
          recs = readTurnRecords(hubData, agentId);
        } catch (e) { await sleep(600); continue; }
        allMessages = msgs;
        const a = detail.agent || {};
        if (a.sessionId) state.session_id = a.sessionId;
        const newLeader = msgs.filter((m) => (m.seq || 0) > beforeMaxSeq && m.authorKind === 'leader');
        const newEnds = recs.slice(beforeRecs.length).filter((r) => r.phase === 'end');
        const snap = JSON.stringify([a.status, a.lastTurn?.status || null, newLeader.length, newEnds.length]);
        if (snap !== lastSnap) { lastSnap = snap; stableSince = Date.now(); }
        // Fast-fail on observed free-model quota exhaustion (provider.quota / Free usage limit reached)
        if (newLeader.length === 0) {
          let quotaSeen = false;
          try {
            const ocLog = path.join(nodeData, 'agents', agentId, 'opencode-home', '.local', 'share', 'opencode', 'log', 'opencode.log');
            quotaSeen = /Free usage limit reached|provider\.quota|QuotaExceeded|API key has expired|provider\.auth/.test(fs.readFileSync(ocLog, 'utf8'));
          } catch {}
          if (quotaSeen && Date.now() - stableSince > 1200 && (newEnds.length > 0 || Date.now() - tStart > 12000)) {
            const _q = /API key has expired|provider\.auth/.test(fs.readFileSync(ocLog, 'utf8')) ? 'provider.auth: API key has expired' : 'provider.quota: Free usage limit reached (opencode free model)';
            throw new Error(`${_q} (recorded as infra_error ITT; no model switch)`);
          }
        }
        if (newLeader.length > 0 && a.status === 'idle' && a.lastTurn?.status === 'replied' && newEnds.length > 0) {
          await sleep(1200);
          const msgs2 = await getMessages(); const d2 = await getAgent(agentId); const recs2 = readTurnRecords(hubData, agentId);
          const nl2 = msgs2.filter((m) => (m.seq || 0) > beforeMaxSeq && m.authorKind === 'leader');
          const end2 = recs2.filter((r) => r.phase === 'end').length;
          const end1 = recs.filter((r) => r.phase === 'end').length;
          if (d2.agent?.status === 'idle' && nl2.length === newLeader.length && end2 === end1) {
            outcome = { kind: 'replied', messages: nl2, recs: recs2.slice(beforeRecs.length), detail: d2.agent };
            allMessages = msgs2;
            break;
          }
          continue;
        }
        if (newLeader.length === 0 && a.status === 'idle' && newEnds.length > 0 && Date.now() - stableSince > 4000) {
          const lastEnd = newEnds[newEnds.length - 1];
          const oc = lastEnd.turn?.outcome;
          if (oc && oc !== 'completed') throw new Error(`RUNTIME_TURN_${String(oc).toUpperCase()}: ${JSON.stringify(lastEnd.turn?.error || lastEnd.turn || {}).slice(0, 400)}`);
          outcome = { kind: 'no_reply', messages: [], recs: recs.slice(beforeRecs.length), detail: a };
          allMessages = msgs;
          break;
        }
        if (a.status === 'idle' && a.lastTurn && newEnds.length > 0 && newEnds[newEnds.length - 1].turn?.outcome && newEnds[newEnds.length - 1].turn.outcome !== 'completed' && Date.now() - stableSince > 1500) {
          const lastEnd = newEnds[newEnds.length - 1];
          throw new Error(`RUNTIME_TURN_${String(lastEnd.turn.outcome).toUpperCase()}: ${JSON.stringify(lastEnd.turn?.error || lastEnd.turn || {}).slice(0, 400)}`);
        }
        await sleep(500);
      }
      if (!outcome) throw new Error(`TIMEOUT waiting for leader reply after ${BT.boss_turn_reply_wait_s}s (turn ${ti + 1})`);
      const elapsed = Date.now() - tStart;
      const leaderMsgs = outcome.messages.map((m) => ({ id: m.id, seq: m.seq, kind: m.kind, text: m.text, authorKind: m.authorKind, authorId: m.authorId, createdAt: m.createdAt || m.created_at || null }));
      state.turns.push({
        turn: ti + 1, boss_text: bossText, outcome: outcome.kind,
        leader_messages: leaderMsgs, reply_chars: leaderMsgs.reduce((n, m) => n + Array.from(String(m.text || '')).length, 0),
        reply_messages: leaderMsgs.length, elapsed_ms: elapsed, sent_at: sentAt,
        turn_end_records: outcome.recs.filter((r) => r.phase === 'end').map((r) => ({ outcome: r.turn?.outcome, durationMs: r.turn?.durationMs, sessionId: r.turn?.sessionId, runtimeVersion: r.turn?.runtimeVersion, runtime: r.turn?.runtime, toolCalls: (r.toolCalls || []).map((t) => ({ name: t.name, status: t.status, errorCode: t.errorCode || '' })) })),
      });
      console.log(`[${runId}] turn ${ti + 1}: ${outcome.kind} messages=${leaderMsgs.length} chars=${state.turns[state.turns.length - 1].reply_chars} elapsed=${elapsed}ms`);
      if (outcome.kind === 'no_reply') break;
    }
    state.status = 'ok';
  } catch (e) {
    fatalErr = e;
    const msg = String(e?.message || e);
    let cls = 'infra_error';
    if (/provider\.quota|Free usage limit/.test(msg)) cls = 'provider.quota';
    else if (/provider\.auth|API key has expired/.test(msg)) cls = 'provider.auth';
    else if (/TIMEOUT waiting for leader reply/.test(msg)) cls = 'turn_timeout';
    state.status = 'infra_error';
    state.error_class = cls;
    state.error = msg.slice(0, 2000);
    state.errors.push({ phase: 'run', class: cls, message: msg.slice(0, 2000) });
    console.error(`[${runId}] ERROR (${cls}): ${msg.slice(0, 500)}`);
  } finally {
    // stop leader if it exists
    try {
      if (agentId && token && state.port) {
        await fetch(`http://127.0.0.1:${state.port}/api/v1/agents/${agentId}/stop`, { method: 'POST', headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' }, body: '{}', signal: AbortSignal.timeout(10000) }).catch(() => {});
        const t0 = Date.now();
        while (Date.now() - t0 < BT.leader_stop_timeout_s * 1000) {
          try {
            const r = await api('GET', `/api/v1/agents/${agentId}`);
            if (r.json?.ok && r.json.data?.agent?.status === 'stopped') break;
          } catch {}
          await sleep(300);
        }
      }
    } catch {}
    // final messages snapshot (best effort)
    try {
      if (roomId && token && state.port) {
        let out = []; let after = 0;
        for (let i = 0; i < 10; i++) {
          const r = await api('GET', `/api/v1/rooms/${roomId}/messages?afterSeq=${after}&limit=100`);
          const ms = r.json?.ok ? (r.json.data.messages || []) : [];
          out = out.concat(ms);
          if (ms.length < 100) break;
          after = ms[ms.length - 1].seq;
        }
        if (out.length) allMessages = out;
      }
    } catch {}
    // stop hub
    try {
      if (hub && !hubExited) {
        try { hub.kill('SIGTERM'); } catch {}
        await Promise.race([new Promise((r) => { if (hubExited) r(); else hub.once('exit', r); }), sleep(8000)]);
        if (!hubExited) { try { hub.kill('SIGKILL'); } catch {} await sleep(500); }
      }
    } catch {}
    try { fs.closeSync(logFd); } catch {}
    const secrets = [token, agentToken].filter(Boolean);
    // ---------- collect evidence (redacted) ----------
    try {
      state.finished_at = new Date().toISOString();
      state.duration_ms = Date.now() - startedMs;
      state.message_count = allMessages.length;
      const leaderMsgs = allMessages.filter((m) => m.authorKind === 'leader');
      state.reply_messages_total = leaderMsgs.length;
      state.reply_chars_total = leaderMsgs.reduce((n, m) => n + Array.from(String(m.text || '')).length, 0);
      state.room_message_summary = allMessages.map((m) => ({ seq: m.seq, authorKind: m.authorKind, authorId: m.authorId, kind: m.kind, chars: Array.from(String(m.text || '')).length }));
      const safeMsgs = redact(JSON.stringify(allMessages), secrets);
      if (safeMsgs.hit) state.errors.push({ phase: 'redaction', note: `messages contained token x${safeMsgs.hit} (redacted)` });
      fs.writeFileSync(path.join(runDir, 'messages.json'), JSON.stringify(JSON.parse(safeMsgs.text), null, 2) + '\n');

      const recs = agentId ? readTurnRecords(hubData, agentId) : [];
      state.turn_records_count = recs.length;
      const safeRecs = redact(JSON.stringify(recs), secrets);
      fs.writeFileSync(path.join(runDir, 'turn-records.json'), JSON.stringify(JSON.parse(safeRecs.text), null, 2) + '\n');

      // runtime session extraction (opencode db or claude transcript in user ~/.claude/projects for this run's session only)
      let oc = { found: false, runtime: RUNTIME, sessions: [], messages: [], toolCalls: [] };
      if (RUNTIME === 'opencode') {
        if (agentId) {
          const dbPath = path.join(nodeData, 'agents', agentId, 'opencode-home', '.local', 'share', 'opencode', 'opencode.db');
          try { oc = extractOpencodeSession(dbPath); } catch (e) { state.errors.push({ phase: 'opencode_session', message: String(e.message || e).slice(0, 300) }); }
        }
      } else if (RUNTIME === 'claude') {
        try {
          let sid = state.session_id;
          if (!sid && agentId) {
            try { sid = JSON.parse(fs.readFileSync(path.join(nodeData, 'agents', agentId, 'state.json'), 'utf8')).sessionId; } catch {}
          }
          const cwdForSlug = state.workspace_cwd || readJsonIf(path.join(nodeData, 'agents', agentId, 'prompt', 'meta.json'))?.cwd || '';
          oc = extractClaudeSession(sid, cwdForSlug);
          if (oc.found) {
            const events = oc.relevantEvents || [];
            fs.writeFileSync(path.join(runDir, 'claude-session-events.jsonl'), events.map((e) => redact(JSON.stringify(e), secrets).text).join('\n') + '\n');
            state.claude_transcript_path = oc.transcriptPath;
            state.claude_served_models = oc.servedModels || [];
          }
        } catch (e) { state.errors.push({ phase: 'claude_session', message: String(e.message || e).slice(0, 300) }); }
      }
      state.tool_calls = (oc.toolCalls || []).map((c) => ({ name: c.name, status: c.status, message_seq: c.message_seq, input_keys: c.input && typeof c.input === 'object' ? Object.keys(c.input) : [], input_excerpt: redact(JSON.stringify(c.input ?? null), secrets).text.slice(0, 260), output_excerpt: redact(c.output_excerpt || '', secrets).text.slice(0, 160) }));
      state.tools_summary = state.tool_calls.reduce((acc, c) => { acc[c.name] = (acc[c.name] || 0) + 1; return acc; }, {});
      if (oc.found) {
        if (RUNTIME === 'opencode') {
          const sessionsSafe = JSON.parse(redact(JSON.stringify(oc.sessions), secrets).text);
          const msgsSafe = JSON.parse(redact(JSON.stringify(oc.messages), secrets).text);
          const tcSafe = JSON.parse(redact(JSON.stringify(oc.toolCalls), secrets).text);
          writeJson(path.join(runDir, 'opencode-session.json'), { runtime: 'opencode', sessions: sessionsSafe, toolCalls: tcSafe, message_count: msgsSafe.length, messages: msgsSafe });
          const s0 = sessionsSafe[0] || {};
          state.token_usage = { input: sessionsSafe.reduce((n, s) => n + (s.tokens_input || 0), 0), output: sessionsSafe.reduce((n, s) => n + (s.tokens_output || 0), 0), reasoning: sessionsSafe.reduce((n, s) => n + (s.tokens_reasoning || 0), 0), cache_read: sessionsSafe.reduce((n, s) => n + (s.tokens_cache_read || 0), 0), cache_write: sessionsSafe.reduce((n, s) => n + (s.tokens_cache_write || 0), 0), cost: sessionsSafe.reduce((n, s) => n + (s.cost || 0), 0), sessions: sessionsSafe.length };
          state.session_id = s0.id || null; state.session_model = s0.model || null; state.session_directory = s0.directory || null;
        } else {
          const tcSafe = JSON.parse(redact(JSON.stringify(oc.toolCalls), secrets).text);
          writeJson(path.join(runDir, 'opencode-session.json'), { runtime: RUNTIME, sessionId: oc.sessionId || state.session_id || null, served_models: oc.servedModels || [], toolCalls: tcSafe, cost_state: (oc.relevantEvents || []).find((e) => e.type === 'cost-state') || null, message_count: oc.message_count || 0, note: RUNTIME === 'claude' ? 'extracted from ~/.claude/projects/<slug>/<sessionId>.jsonl for this run session only; only assistant/tool_use/tool_result/cost-state events archived (api-request blobs omitted)' : '' });
          state.token_usage = oc.usage ? { ...oc.usage, sessions: 1 } : null;
          state.session_model = (oc.servedModels || []).join(',') || null;
          state.session_id = oc.sessionId || state.session_id || null;
        }
      } else {
        writeJson(path.join(runDir, 'opencode-session.json'), { found: false, runtime: RUNTIME });
      }

      // artifacts: knowledge files + workspace diff
      const knowledge = [];
      const kRoot = path.join(hubData, 'knowledge');
      if (fs.existsSync(kRoot)) {
        for (const fp of listFilesRec(kRoot)) {
          const rel = posixRel(kRoot, fp);
          let content = '';
          try { content = fs.readFileSync(fp, 'utf8'); } catch {}
          const safe = redact(content, secrets).text;
          knowledge.push({ path: 'knowledge/' + rel, bytes: Buffer.byteLength(content), sha256: sha256(content), chars: Array.from(content).length, content: safe.slice(0, 12000) });
        }
      }
      const created = []; const modified = [];
      const cwd = state.workspace_cwd;
      if (cwd && fs.existsSync(cwd)) {
        for (const fp of listFilesRec(cwd)) {
          const rel = posixRel(cwd, fp);
          if (rel.startsWith('.agent-groups/')) continue;
          const h = sha256File(fp);
          if (!(rel in fixtureBaseline)) {
            let content = ''; try { content = fs.readFileSync(fp, 'utf8'); } catch {}
            created.push({ path: rel, bytes: fs.statSync(fp).size, sha256: h, chars: Array.from(content).length, content: redact(content, secrets).text.slice(0, 12000) });
          } else if (fixtureBaseline[rel] !== h) {
            let content = ''; try { content = fs.readFileSync(fp, 'utf8'); } catch {}
            modified.push({ path: rel, bytes: fs.statSync(fp).size, sha256: h, chars: Array.from(content).length, content: redact(content, secrets).text.slice(0, 12000) });
          }
        }
      }
      // platform DB snapshot
      let platform = null;
      try {
        const dbPath = path.join(hubData, 'hub.db');
        if (fs.existsSync(dbPath)) {
          const db = new DatabaseSync(dbPath, { readOnly: true });
          const q = (sql) => { try { return db.prepare(sql).all(); } catch (e) { return { error: String(e.message || e).slice(0, 200) }; } };
          platform = {
            agents: q('SELECT id, role, name, runtime, model, status, created_at FROM agents ORDER BY created_at'),
            audit_log: q('SELECT id, actor_id, action, target, created_at FROM audit_log ORDER BY id'),
            tasks: q('SELECT id, title, status, owner_agent_id FROM tasks ORDER BY created_at'),
            acceptances: q('SELECT id, issue_id, leader_id, status FROM acceptances'),
            projects: q('SELECT id, name, status FROM projects'),
            issues: q('SELECT id, title, status FROM issues'),
            counts: {
              tasks: q('SELECT count(*) AS n FROM tasks')[0]?.n ?? null,
              issues: q('SELECT count(*) AS n FROM issues')[0]?.n ?? null,
              projects: q('SELECT count(*) AS n FROM projects')[0]?.n ?? null,
              acceptances: q('SELECT count(*) AS n FROM acceptances')[0]?.n ?? null,
            },
          };
          db.close();
        }
      } catch (e) { state.errors.push({ phase: 'hub_db', message: String(e.message || e).slice(0, 300) }); }
      const artifacts = {
        knowledge,
        workspace: { cwd_basename: cwd ? path.basename(cwd) : null, created, modified, new_file_count: created.length, modified_file_count: modified.length, fixture_files: state.fixture_files || [] },
        platform,
        leader_messages: leaderMsgs.map((m) => ({ seq: m.seq, chars: Array.from(String(m.text || '')).length, text: redact(String(m.text || ''), secrets).text })),
        read_files_observed: [],
      };
      state.artifacts = artifacts;
      writeJson(path.join(runDir, 'artifacts.json'), artifacts);

      // human-readable transcript (redacted)
      const lines = [];
      lines.push(`# Run transcript — ${runId}`);
      lines.push(`task=${taskId} variant=${variant} rep=${rep} status=${state.status} leader=${agentId} room=${roomId}`);
      lines.push(`model=${MODEL} runtime=${RUNTIME}(${state.runtime_version || state.opencode_version || '?'}) prompt_version=${state.prompt_version} persona_source=${state.persona_source} skills=${(state.skill_ids || []).join(',')}`);
      lines.push('');
      for (const m of allMessages) {
        const who = m.authorKind === 'boss' ? 'Boss' : m.authorKind === 'leader' ? `Leader (${m.authorId})` : `${m.authorKind} (${m.authorId})`;
        lines.push(`## [seq ${m.seq}] ${who} · ${m.kind || 'text'}${m.createdAt || m.created_at ? ' · ' + (m.createdAt || m.created_at) : ''}`);
        lines.push(redact(String(m.text || ''), secrets).text);
        lines.push('');
      }
      lines.push('## Observable tool calls (from opencode session DB)');
      for (const c of state.tool_calls) lines.push(`- ${c.name} [${c.status}] ${c.input_excerpt}`);
      lines.push('');
      lines.push('## Artifacts');
      lines.push(`- knowledge files: ${knowledge.map((k) => k.path + ` (${k.chars} chars)`).join(', ') || '(none)'}`);
      lines.push(`- workspace new files: ${created.map((f) => f.path).join(', ') || '(none)'}`);
      lines.push(`- workspace modified fixture files: ${modified.map((f) => f.path).join(', ') || '(none)'}`);
      if (state.errors.length) { lines.push(''); lines.push('## Errors / notes'); for (const e of state.errors) lines.push('- ' + JSON.stringify(e)); }
      fs.writeFileSync(path.join(runDir, 'transcript.md'), redact(lines.join('\n'), secrets).text + '\n');

      // Claude low-effort wrapper invocation evidence (new lines only; flags only, no prompts/tokens)
      if (effLog && fs.existsSync(effLog)) {
        try {
          const buf = fs.readFileSync(effLog, 'utf8');
          const newPart = buf.slice(effLogStart);
          if (newPart.trim()) {
            fs.writeFileSync(path.join(runDir, 'claude-effort-invocations.txt'), redact(newPart, secrets).text);
            state.claude_effort_evidence = newPart.trim().split('\n').slice(0, 20);
            state.claude_effort_applied = newPart.includes('--effort low');
          }
        } catch {}
      }
      // error diagnostics (redacted tail of hub log + quota excerpt of opencode log)
      if (fatalErr) {
        let tail = '';
        try { tail = fs.readFileSync(tmpLog, 'utf8').split('\n').slice(-120).join('\n'); } catch {}
        fs.writeFileSync(path.join(runDir, 'error-hub-log-tail.txt'), redact(tail, secrets).text + '\n');
        try {
          const ocLog = path.join(nodeData, 'agents', agentId, 'opencode-home', '.local', 'share', 'opencode', 'log', 'opencode.log');
          if (fs.existsSync(ocLog)) {
            const hits = fs.readFileSync(ocLog, 'utf8').split('\n').filter((l) => /Free usage limit|provider\.quota|QuotaExceeded|Failed to drain/.test(l)).slice(0, 12).join('\n');
            if (hits) fs.writeFileSync(path.join(runDir, 'quota-opencode-log.txt'), redact(hits, secrets).text + '\n');
          }
        } catch {}
      }
    } catch (e) {
      state.errors.push({ phase: 'evidence_collect', message: String(e?.message || e).slice(0, 500) });
    }
    state.finished_at = state.finished_at || new Date().toISOString();
    state.duration_ms = state.duration_ms || (Date.now() - startedMs);
    writeJson(path.join(runDir, 'run.json'), state);
    console.log(`[${runId}] done status=${state.status}${state.error ? ' err=' + state.error.slice(0, 120) : ''} duration=${state.duration_ms}ms replyChars=${state.reply_chars_total ?? 0}`);
  }
  return { runId, status: state.status, error: state.error || null };
}

async function main() {
  const binSha = verifyBinary();
  console.log(`[frame-v0] manifest=${sha256File(MANIFEST_PATH)} binary=${binSha}`);
  ensureDir(RUNS_DIR);
  const ids = selectRunIds();
  const only = ([...new Set(ids)]);
  console.log(`[frame-v0] selected ${only.length} run(s): ${only.join(', ')}`);
  if (ARGS.dryRun) return;
  const results = [];
  for (const id of only) {
    const r = await runOne(id);
    results.push(r);
  }
  console.log('[frame-v0] summary: ' + JSON.stringify(results));
  const bad = results.filter((r) => r.status && r.status !== 'ok');
  if (bad.length) console.log(`[frame-v0] non-ok runs: ${bad.map((r) => r.runId + '=' + r.status).join(', ')}`);
}
main().catch((e) => { console.error(e?.stack || e); process.exit(1); });
