// Shared helpers for the Stage 4 E2E harness.
//
// The suite runs against ONE throwaway hub started by global-setup.mjs (fresh
// temp dataDir, E2E port, fake runtime) plus, where a pristine instance is
// needed, a short-lived isolated hub spawned by `startIsolatedHub()`.
//
// Everything here talks to real HTTP/MCP endpoints of the hub — no in-memory
// mocking. UI drives user paths; these helpers create fixtures and assert
// persisted state.
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { expect } from '@playwright/test';

export const here = path.dirname(fileURLToPath(import.meta.url));
export const repoRoot = path.resolve(here, '../..');
const tmpDir = path.join(here, '.tmp');
// State is keyed by the hub port so two E2E runs on different ports (45995 /
// 45996) in the same checkout never clobber each other's hub.json.
export const stateKey = process.env.E2E_HUB_PORT || '45995';
export const stateFile = path.join(tmpDir, `hub-${stateKey}.json`);
const sharedFile = path.join(tmpDir, `shared-${stateKey}.json`);
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let uidCounter = 0;
/** Unique-ish label suffix so repeated tests never collide on names/titles. */
export function uid(prefix = 'E2E') {
  uidCounter += 1;
  return `${prefix}-${Date.now().toString(36)}-${uidCounter}`;
}

export function hubState() {
  return JSON.parse(fs.readFileSync(stateFile, 'utf8'));
}

/* -------------------------------------------------------------------------- */
/* Cross-test shared state (things only available once, e.g. secretary token)  */
/* -------------------------------------------------------------------------- */

export function sharedState() {
  try {
    return JSON.parse(fs.readFileSync(sharedFile, 'utf8'));
  } catch {
    return {};
  }
}

export function remember(key, value) {
  const next = { ...sharedState(), [key]: value };
  fs.mkdirSync(tmpDir, { recursive: true });
  fs.writeFileSync(sharedFile, JSON.stringify(next, null, 2));
  return value;
}

/* -------------------------------------------------------------------------- */
/* Browser entry                                                               */
/* -------------------------------------------------------------------------- */

/**
 * Opens the real app with the first-run `?token=` link (the same way a boss
 * would). The app is expected to move the token into sessionStorage, strip it
 * from the URL, and render either the 8-step onboarding or the app shell.
 */
export async function openApp(page, options = {}) {
  const hub = options.hub || hubState();
  const base = options.baseURL || hub.baseURL;
  const pathName = options.path || '/';
  const sep = pathName.includes('?') ? '&' : '?';
  await page.goto(`${base}${pathName}${sep}token=${encodeURIComponent(hub.token)}`, {
    waitUntil: 'domcontentloaded',
  });
  await expect(page.getByTestId('app-root')).toBeVisible({ timeout: 20_000 });
  await expect(page).not.toHaveURL(/[?&]token=/);
  await expect(
    page.locator('[data-testid="setup-page"], [data-testid="app-shell"], [data-testid="access-gate"]').first(),
  ).toBeVisible({ timeout: 25_000 });
  return hub;
}

/** Opens the app after onboarding and waits for the shell. */
export async function openShell(page, options = {}) {
  const hub = options.hub || hubState();
  // The shared hub is expected to be onboarded once; tests that run alone
  // (single spec file) bootstrap the singleton Secretary + onboarding via the
  // real API, exactly like an operator finishing first-run setup.
  if (options.ensureBase !== false) await ensureOnboardingCompleted(hub);
  await openApp(page, { ...options, hub, path: options.path || '/leaders' });
  await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
  return hub;
}

/**
 * Makes sure the singleton Secretary is actually running on the current hub
 * process. Agent rows stay "idle" in SQLite across a hub restart even though
 * the old runtime process is gone, so a real restart through the public API is
 * needed before tests that expect Secretary replies (E9 restarts the shared
 * hub earlier in the suite). Idempotent: restarting a live Secretary is safe.
 */
export async function ensureSecretaryAlive(hub) {
  const info = await getSecretaryApi(hub);
  if (!info?.agent?.id) throw new Error('hub has no Secretary to restart');
  await waitUntilApi(async () => {
    const res = await apiFetch(hub, '/api/v1/nodes');
    const nodes = res.body?.data?.nodes || res.body?.data || [];
    return Array.isArray(nodes) && nodes.some((node) => node.status === 'online');
  }, { timeout: 20_000, message: 'local node online before restarting Secretary' });
  const res = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(info.agent.id)}/restart`, {
    method: 'POST',
    body: '{}',
  });
  if (res.status !== 200) {
    throw new Error(`restart secretary failed: HTTP ${res.status} ${JSON.stringify(res.body)}`);
  }
  await waitUntilApi(async () => {
    const next = await getSecretaryApi(hub);
    return Boolean(next) && next.agent.status !== 'stopped' && next.agent.status !== 'created';
  }, { timeout: 15_000, message: 'secretary running after restart' });
  return getSecretaryApi(hub);
}

/**
 * Idempotently completes the base instance state used by the shared hub:
 * singleton Secretary created+started, onboarding completed, autogit on.
 * Returns the Secretary API info (agent etc.).
 */
export async function ensureOnboardingCompleted(hub) {
  const meta = await apiFetch(hub, '/api/v1/meta');
  if (meta.status !== 200) throw new Error(`GET /meta failed: ${JSON.stringify(meta.body)}`);
  if (meta.body.data?.onboardingCompleted === true) return getSecretaryApi(hub);
  let secretaryInfo = await getSecretaryApi(hub);
  if (!secretaryInfo) {
    await createSecretaryApi(hub, { runtime: 'fake', name: 'E2E 秘书' });
    secretaryInfo = await getSecretaryApi(hub);
  }
  const patched = await apiFetch(hub, '/api/v1/settings', {
    method: 'PATCH',
    body: JSON.stringify({ onboarding: { completed: true }, autogit: { enabled: true } }),
  });
  if (patched.status !== 200) {
    throw new Error(`complete onboarding failed: HTTP ${patched.status} ${JSON.stringify(patched.body)}`);
  }
  await waitUntilApi(async () => {
    const next = await apiFetch(hub, '/api/v1/meta');
    return next.body.data?.onboardingCompleted === true;
  }, { timeout: 10_000, message: 'onboardingCompleted' });
  return getSecretaryApi(hub);
}

/** Navigate inside the SPA without re-sending the token. */
export async function go(page, pathName) {
  await page.goto(`${hubState().baseURL}${pathName}`, { waitUntil: 'domcontentloaded' });
}

/* -------------------------------------------------------------------------- */
/* Boss HTTP API                                                               */
/* -------------------------------------------------------------------------- */

export async function apiFetch(hub, pathName, options = {}) {
  const resp = await fetch(`${hub.baseURL}${pathName}`, {
    ...options,
    headers: {
      Authorization: `Bearer ${hub.token}`,
      'Content-Type': 'application/json',
      ...(options.headers || {}),
    },
  });
  let body = null;
  const text = await resp.text();
  try {
    body = text ? JSON.parse(text) : null;
  } catch {
    body = { raw: text };
  }
  return { status: resp.status, body };
}

/** Asserts a 2xx envelope and returns `body.data`. */
export async function apiOK(hub, pathName, options = {}) {
  const res = await apiFetch(hub, pathName, options);
  if (res.status < 200 || res.status >= 300) {
    throw new Error(`${options.method || 'GET'} ${pathName} failed: HTTP ${res.status} ${JSON.stringify(res.body)}`);
  }
  return res.body?.data;
}

/* -------------------------------------------------------------------------- */
/* MCP (agent token)                                                           */
/* -------------------------------------------------------------------------- */

export async function mcpCall(hub, agentToken, method, params) {
  const resp = await fetch(`${hub.baseURL}/mcp`, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${agentToken}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify({ jsonrpc: '2.0', id: Date.now(), method, params }),
  });
  return resp.json();
}

/** Calls one MCP tool and returns its `data` (throws on business error). */
export async function mcpTool(hub, agentToken, name, args = {}) {
  for (let attempt = 0; attempt < 10; attempt += 1) {
    const rpc = await mcpCall(hub, agentToken, 'tools/call', { name, arguments: args });
    const sc = rpc.result?.structuredContent;
    if (sc?.error?.code === 'RATE_LIMITED' || rpc.error?.code === 'RATE_LIMITED') {
      await sleep(250 * (attempt + 1));
      continue;
    }
    if (!sc || sc.ok !== true) {
      throw new Error(`tool ${name} failed: ${JSON.stringify(rpc)}`);
    }
    return sc.data;
  }
  throw new Error(`tool ${name} still rate limited after retries`);
}

/** Calls an MCP tool expecting an error; returns the error code (or ''). */
export async function mcpToolError(hub, agentToken, name, args = {}) {
  for (let attempt = 0; attempt < 10; attempt += 1) {
    const rpc = await mcpCall(hub, agentToken, 'tools/call', { name, arguments: args });
    const sc = rpc.result?.structuredContent;
    if (sc?.error?.code === 'RATE_LIMITED' || rpc.error?.code === 'RATE_LIMITED') {
      await sleep(250 * (attempt + 1));
      continue;
    }
    if (sc?.ok === true) return { ok: true, code: '', raw: rpc };
    return { ok: false, code: sc?.error?.code || rpc.error?.code || '', raw: rpc };
  }
  throw new Error(`tool ${name} still rate limited after retries`);
}

/**
 * Reads a room through the agent MCP `room_read` tool and returns the full
 * text: inline messages when small, or the materialized tmp file when the
 * result overflowed the inline cap. Useful for office rooms (boss HTTP 403).
 */
export async function roomReadText(hub, agentToken, roomId, limit = 50) {
  const data = await mcpTool(hub, agentToken, 'room_read', { roomId, limit });
  if (Array.isArray(data?.messages)) {
    return { text: JSON.stringify(data.messages), messages: data.messages, data };
  }
  if (data?.tmpDir && data?.file) {
    const file = path.join(data.tmpDir, data.file);
    return { text: fs.readFileSync(file, 'utf8'), messages: null, data };
  }
  return { text: JSON.stringify(data), messages: null, data };
}

/** Waits until a room's latestSeq stops changing (fake runtime echo guard). */
export async function waitForStableSeq(hub, roomId, options = {}) {
  const quietMs = options.quietMs ?? 1800;
  const timeout = options.timeout ?? 12_000;
  const deadline = Date.now() + timeout;
  let last = -1;
  let since = Date.now();
  while (Date.now() < deadline) {
    const res = await apiFetch(hub, `/api/v1/rooms/${encodeURIComponent(roomId)}/messages?afterSeq=0&limit=1`);
    if (res.status === 200) {
      const seq = res.body.data.latestSeq;
      if (seq !== last) {
        last = seq;
        since = Date.now();
      } else if (Date.now() - since >= quietMs) {
        return last;
      }
    }
    await sleep(200);
  }
  return last;
}

/* -------------------------------------------------------------------------- */
/* Fixtures                                                                    */
/* -------------------------------------------------------------------------- */

/**
 * Creates the singleton Secretary through the boss API when the instance does
 * not have one yet. Returns its agent / token (token is only returned at
 * creation) / boss room id.
 */
export async function createSecretaryApi(hub, options = {}) {
  const payload = {
    runtime: options.runtime || 'fake',
    ...(options.name ? { name: options.name } : {}),
    ...(options.prompt ? { prompt: options.prompt } : {}),
    ...(options.model ? { model: options.model } : {}),
    ...(options.provider ? { provider: options.provider } : {}),
    ...(options.skills ? { skills: options.skills } : {}),
    ...(options.nodeId ? { nodeId: options.nodeId } : {}),
  };
  const created = await apiFetch(hub, '/api/v1/secretary', {
    method: 'POST',
    body: JSON.stringify(payload),
  });
  let agent;
  let token = '';
  let roomId = '';
  if (created.status === 200) {
    agent = created.body.data.agent;
    token = created.body.data.token || '';
    roomId = created.body.data.roomId || created.body.data.currentRoomId || '';
  } else if (created.status === 409) {
    // Already exists — adopt it (read-only; the token is only shown once).
    const existing = await apiFetch(hub, '/api/v1/secretary');
    if (existing.status !== 200) {
      throw new Error(`create secretary conflict then GET failed: ${JSON.stringify(existing.body)}`);
    }
    agent = existing.body.data.agent;
    roomId = existing.body.data.roomId || existing.body.data.currentRoomId || '';
  } else {
    throw new Error(`create secretary failed: HTTP ${created.status} ${JSON.stringify(created.body)}`);
  }
  if (!agent?.id) throw new Error(`secretary response missing agent: ${JSON.stringify(created.body)}`);
  // The raw agent token is returned once at creation; remember it in the
  // per-port harness state so later API/MCP assertions can use the real token.
  if (token) remember('secretaryToken', token);
  // POST /secretary only creates; the 06 step explicitly starts it afterwards.
  const started = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(agent.id)}/start`, {
    method: 'POST',
    body: '{}',
  });
  if (started.status !== 200) {
    throw new Error(`start secretary failed: HTTP ${started.status} ${JSON.stringify(started.body)}`);
  }
  return { agent, agentId: agent.id, token, roomId, created: created.status === 200 };
}

/** Raw secretary agent token, only available when this run created the singleton. */
export function secretaryAgentToken() {
  return sharedState().secretaryToken || '';
}

/** GET /api/v1/secretary (null when not created). */
export async function getSecretaryApi(hub) {
  const res = await apiFetch(hub, '/api/v1/secretary');
  if (res.status === 404) return null;
  if (res.status !== 200) {
    throw new Error(`GET /secretary failed: HTTP ${res.status} ${JSON.stringify(res.body)}`);
  }
  return res.body.data;
}

/**
 * Creates + starts a leader through the boss API. `nodeId` is optional (the
 * auto-started local execution node is the default placement).
 */
export async function createLeaderApi(hub, options = {}) {
  const body = {
    role: 'leader',
    runtime: options.runtime || 'fake',
    ...(options.name ? { name: options.name } : {}),
    ...(options.nodeId ? { nodeId: options.nodeId } : {}),
    ...(options.prompt ? { prompt: options.prompt } : {}),
    ...(options.slug ? { slug: options.slug } : {}),
    ...(options.model ? { model: options.model } : {}),
    ...(options.provider ? { provider: options.provider } : {}),
  };
  const created = await apiFetch(hub, '/api/v1/agents', {
    method: 'POST',
    body: JSON.stringify(body),
  });
  if (created.status !== 200) {
    throw new Error(`create leader failed: HTTP ${created.status} ${JSON.stringify(created.body)}`);
  }
  const data = created.body.data;
  const agent = data.agent;
  const token = data.token || '';
  const roomId = data.roomId || '';
  if (!agent?.id) throw new Error(`create leader response missing agent: ${JSON.stringify(created.body)}`);
  const started = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(agent.id)}/start`, {
    method: 'POST',
    body: '{}',
  });
  if (started.status !== 200) {
    throw new Error(`start leader failed: HTTP ${started.status} ${JSON.stringify(started.body)}`);
  }
  return { agent, agentId: agent.id, token, roomId, created: data };
}

/** Creates a project as boss (POST /api/v1/projects). */
export async function createProjectApi(hub, name, description = '') {
  const data = await apiOK(hub, '/api/v1/projects', {
    method: 'POST',
    body: JSON.stringify({ name, description }),
  });
  const project = data.project || data;
  if (!project?.id) throw new Error(`create project response missing project: ${JSON.stringify(data)}`);
  return project;
}

/** Lists agents (boss API) with optional query string, e.g. `?role=niuma`. */
export async function listAgentsApi(hub, query = '') {
  const data = await apiOK(hub, `/api/v1/agents${query}`);
  return data.agents || [];
}

export async function getAgentApi(hub, agentId) {
  return apiOK(hub, `/api/v1/agents/${encodeURIComponent(agentId)}`);
}

export async function listSitesApi(hub) {
  const data = await apiOK(hub, '/api/v1/sites');
  if (Array.isArray(data)) return data;
  return data.sites || data.items || [];
}

export async function listRoomsApi(hub, query = '') {
  const data = await apiOK(hub, `/api/v1/rooms${query}`);
  return data.rooms || [];
}

export async function getRoomApi(hub, roomId) {
  return apiOK(hub, `/api/v1/rooms/${encodeURIComponent(roomId)}`);
}

export async function listMessagesApi(hub, roomId, query = '?afterSeq=0&limit=200') {
  const data = await apiOK(hub, `/api/v1/rooms/${encodeURIComponent(roomId)}/messages${query}`);
  return data.messages || [];
}

export async function listMeetingsApi(hub, status = '') {
  const data = await apiOK(hub, `/api/v1/meetings${status ? `?status=${encodeURIComponent(status)}` : ''}`);
  if (Array.isArray(data)) return data;
  return data.meetings || [];
}

export async function getMeetingApi(hub, meetingId) {
  return apiOK(hub, `/api/v1/meetings/${encodeURIComponent(meetingId)}`);
}

/** Boss posts a message (kind text, or decision) through the boss HTTP API. */
export async function postBossMessage(hub, roomId, payload) {
  const data = await apiOK(hub, `/api/v1/rooms/${encodeURIComponent(roomId)}/messages`, {
    method: 'POST',
    body: JSON.stringify(typeof payload === 'string' ? { text: payload } : payload),
  });
  return data.message || data;
}

export async function postBossDecision(hub, roomId, refMessageId, decision, note = '') {
  return postBossMessage(hub, roomId, {
    kind: 'decision',
    data: { refMessageId, decision, ...(note ? { note } : {}) },
  });
}

/** Boss closes a room through POST /api/v1/rooms/{id}/close. */
export async function closeRoomApi(hub, roomId) {
  return apiOK(hub, `/api/v1/rooms/${encodeURIComponent(roomId)}/close`, { method: 'POST', body: '{}' });
}

/* -------------------------------------------------------------------------- */
/* Polling                                                                     */
/* -------------------------------------------------------------------------- */

/**
 * Polls `fn` until it returns a truthy value (or the timeout elapses).
 * Uses Playwright's expect.poll so failures show the last value.
 */
export async function waitFor(fn, options = {}) {
  const timeout = options.timeout ?? 20_000;
  const intervals = options.intervals ?? [200, 400, 800, 1200];
  await expect
    .poll(fn, { timeout, intervals, message: options.message })
    .toBeTruthy();
}

/** Polls an API boolean predicate (returns the value for convenience). */
export async function waitUntilApi(fn, options = {}) {
  let last;
  const timeout = options.timeout ?? 20_000;
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    last = await fn();
    if (last) return last;
    await sleep(options.interval ?? 250);
  }
  throw new Error(`${options.message || 'condition'} not met within ${timeout}ms (last=${JSON.stringify(last)})`);
}

/* -------------------------------------------------------------------------- */
/* Isolated hub (pristine instance for first-run / gate / migration tests)     */
/* -------------------------------------------------------------------------- */

export function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const { port } = srv.address();
      srv.close(() => resolve(port));
    });
  });
}

/**
 * Starts a throwaway hub on its own free port + temp data dir. Used for tests
 * that need a pristine instance (first-run onboarding variants, legacy
 * instance, migration fixture). The web UI is the binary's embedded SPA.
 */
export async function startIsolatedHub(options = {}) {
  const bin = process.env.E2E_HUB_BIN || path.join(repoRoot, 'bin', 'agent-groups');
  if (!fs.existsSync(bin)) throw new Error(`hub binary not found at ${bin}; run "make build" first`);
  const dataDir = options.dataDir || fs.mkdtempSync(path.join(os.tmpdir(), 'ag-e2e-isolated-'));
  const ownsDataDir = !options.dataDir;
  const workspaceDir = path.join(dataDir, 'workspace');
  const nodeDataDir = `${dataDir}-node`;
  const port = options.port || (await freePort());
  const hub = spawn(bin, ['hub', '--data-dir', dataDir, '--port', String(port)], {
    cwd: repoRoot,
    stdio: ['ignore', 'pipe', 'pipe'],
    env: {
      ...process.env,
      AG_E2E_FAKE_RUNTIME: '1',
      AG_NODE_WORKSPACE_ROOT: workspaceDir,
    },
  });
  let output = '';
  hub.stdout.on('data', (c) => { output += c.toString(); });
  hub.stderr.on('data', (c) => { output += c.toString(); });

  const deadline = Date.now() + 30_000;
  let token = '';
  while (Date.now() < deadline) {
    const match = output.match(/[?&]token=([A-Za-z0-9_-]+)/);
    if (match) { token = match[1]; break; }
    // Restarted hub on an existing data dir does not print the token again.
    if (options.token) { token = options.token; break; }
    if (hub.exitCode !== null) break;
    await sleep(100);
  }
  if (!token) {
    try { hub.kill('SIGKILL'); } catch {}
    throw new Error(`isolated hub did not print a boss token. output:\n${output}`);
  }
  let healthy = false;
  while (Date.now() < deadline) {
    try {
      const resp = await fetch(`http://127.0.0.1:${port}/api/v1/health`);
      if (resp.ok) { healthy = true; break; }
    } catch {}
    if (hub.exitCode !== null) break;
    await sleep(100);
  }
  if (!healthy) {
    try { hub.kill('SIGKILL'); } catch {}
    throw new Error(`isolated hub never became healthy. output:\n${output}`);
  }

  const state = {
    dataDir,
    workspaceDir,
    nodeDataDir,
    port,
    baseURL: `http://127.0.0.1:${port}`,
    token,
    pid: hub.pid,
  };

  async function stop({ keepData = false } = {}) {
    try { hub.kill('SIGTERM'); } catch {}
    for (let i = 0; i < 25; i += 1) {
      if (hub.exitCode !== null) break;
      await sleep(100);
    }
    if (hub.exitCode === null) {
      try { hub.kill('SIGKILL'); } catch {}
      await sleep(200);
    }
    if (!keepData && ownsDataDir) {
      await sleep(200);
      for (const dir of [dataDir, nodeDataDir, workspaceDir]) {
        try { fs.rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }); } catch {}
      }
    }
  }

  return { hub: state, state, stop, output: () => output };
}
