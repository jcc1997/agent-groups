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
import { DEV_HUB_PORT, resolveHubPort } from './fixtures/harness-config.mjs';
import {
  childExited,
  isHarnessTempDir,
  POSIX,
  redactHarnessOutput,
  removeHarnessTempDirs,
  stopHarnessInstance,
} from './fixtures/harness-lifecycle.mjs';
import { registerIsolatedInstance, unregisterIsolatedInstance } from './fixtures/harness-registry.mjs';

export const here = path.dirname(fileURLToPath(import.meta.url));
export const repoRoot = path.resolve(here, '../..');
const tmpDir = path.join(here, '.tmp');
// State is keyed by the hub port so two E2E runs on different ports (45995 /
// 45996) in the same checkout never clobber each other's hub.json.
export const stateKey = String(resolveHubPort(process.env));
export const stateFile = path.join(tmpDir, `hub-${stateKey}.json`);
const sharedFile = path.join(tmpDir, `shared-${stateKey}.json`);
const isolatedRegistryFile = path.join(tmpDir, `isolated-${stateKey}.json`);
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
/**
 * Ceiling for the browser-UI assertions inside the shared helpers (issue #68
 * T1 §3.1: 5s was the first thing to flake on a loaded machine). Keep it
 * bounded and overridable via E2E_UI_WAIT_MS; a broken state still fails.
 */
export const UI_WAIT_MS = Number(process.env.E2E_UI_WAIT_MS) || 10_000;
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
/* Cross-test shared state (things only available once, e.g. cos token)  */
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
 * would). The app is expected to move the token into localStorage, strip it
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
  // (single spec file) bootstrap the singleton CoS + onboarding via the
  // real API, exactly like an operator finishing first-run setup.
  if (options.ensureBase !== false) await ensureOnboardingCompleted(hub);
  await openApp(page, { ...options, hub, path: options.path || '/rooms' });
  await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
  return hub;
}

/** Wait until the hub's auto-started local execution node has connected. */
export async function waitForLocalNodeOnline(hub, message = 'local node online') {
  await waitUntilApi(async () => {
    const res = await apiFetch(hub, '/api/v1/nodes');
    const nodes = res.body?.data?.nodes || res.body?.data || [];
    return Array.isArray(nodes) && nodes.some((node) => node.status === 'online');
  }, { timeout: 20_000, message });
}

/**
 * Makes sure the singleton CoS is actually running on the current hub
 * process. Agent rows stay "idle" in SQLite across a hub restart even though
 * the old runtime process is gone, so a real restart through the public API is
 * needed before tests that expect CoS replies (E9 restarts the shared
 * hub earlier in the suite). Idempotent: restarting a live CoS is safe.
 */
export async function ensureCoSAlive(hub) {
  const info = await getCoSApi(hub);
  if (!info?.agent?.id) throw new Error('hub has no CoS to restart');
  await waitForLocalNodeOnline(hub, 'local node online before restarting CoS');
  const res = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(info.agent.id)}/restart`, {
    method: 'POST',
    body: '{}',
  });
  if (res.status !== 200) {
    throw new Error(`restart cos failed: HTTP ${res.status} ${JSON.stringify(res.body)}`);
  }
  await waitUntilApi(async () => {
    const next = await getCoSApi(hub);
    return Boolean(next) && next.agent.status !== 'stopped' && next.agent.status !== 'created';
  }, { timeout: 15_000, message: 'cos running after restart' });
  return getCoSApi(hub);
}

/**
 * Idempotently completes the base instance state used by the shared hub:
 * singleton CoS created+started, onboarding completed, autogit on.
 * Returns the CoS API info (agent etc.).
 */
export async function ensureOnboardingCompleted(hub) {
  const meta = await apiFetch(hub, '/api/v1/meta');
  if (meta.status !== 200) throw new Error(`GET /meta failed: ${JSON.stringify(meta.body)}`);
  if (meta.body.data?.onboardingCompleted === true) return getCoSApi(hub);
  let cosInfo = await getCoSApi(hub);
  if (!cosInfo) {
    await createCoSApi(hub, { runtime: 'fake', name: 'E2E CoS' });
    cosInfo = await getCoSApi(hub);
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
  return getCoSApi(hub);
}

/** Navigate inside the SPA without re-sending the token. */
export async function go(page, pathName) {
  await page.goto(`${hubState().baseURL}${pathName}`, { waitUntil: 'domcontentloaded' });
}

/**
 * Ensure the floating CoS Chat is expanded (hidden / collapsed → topbar toggle).
 * Every page entry starts hidden (feedback 076/174), so specs that need the
 * dialog open call this instead of assuming auto-open.
 */
export async function showCosChat(page) {
  const chat = page.locator('[data-testid="cos-chat"]');
  const state = await chat.getAttribute('data-cos-chat-state', { timeout: 10_000 });
  if (state !== 'open') {
    await page.getByTestId('cos-status-toggle').click();
  }
  await expect(chat).toHaveAttribute('data-cos-chat-state', 'open', { timeout: UI_WAIT_MS });
}

/**
 * Hide the floating CoS Chat so it stops covering page content (feedback
 * 076/137). An outside pointerdown hides the whole window when the composer is
 * empty; with a draft it collapses to the compact bottom bar, so the helper
 * clears any leftover draft before closing. There is no close button anymore.
 */
export async function hideCosChat(page) {
  const chat = page.locator('[data-testid="cos-chat"]');
  // Feedback 133: an explicit open requested while the boss-room data is still
  // loading stays pending (window hidden). Wait for it to settle so the helper
  // can hide the freshly opened chat.
  if (!(await chat.isVisible().catch(() => false))) {
    const pending = await chat.getAttribute('data-cos-chat-pending').catch(() => null);
    if (pending === 'true') {
      await expect(chat).not.toHaveAttribute('data-cos-chat-pending', 'true', { timeout: 10_000 });
    }
    if (!(await chat.isVisible().catch(() => false))) return;
  }
  const outsideClick = () =>
    page.evaluate(() => {
      document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
    });

  let state = await chat.getAttribute('data-cos-chat-state');
  if (state === 'collapsed') {
    // A collapsed bar only remains for a non-empty draft: reopen it first.
    await chat.locator('[data-testid="chat-composer"]').click();
    await expect(chat).toHaveAttribute('data-cos-chat-state', 'open', { timeout: UI_WAIT_MS });
    state = 'open';
  }
  if (state === 'open') {
    const empty = await chat.evaluate((root) => {
      const editor = root.querySelector('[data-testid="chat-composer"]');
      const text = (editor?.innerText || editor?.textContent || '').replace(/\u200b/g, '').trim();
      return (
        !text &&
        !root.querySelector('[data-testid="composer-attachment"]') &&
        !root.querySelector('[data-testid="composer-reference"]')
      );
    });
    if (!empty) {
      // Clear the draft so the outside click hides the window (137).
      const removals = chat.locator('[data-testid="composer-attachment-remove"]');
      while ((await removals.count()) > 0) await removals.first().click();
      const removeRef = chat.locator('[data-testid="composer-reference-remove"]');
      if ((await removeRef.count()) > 0) await removeRef.first().click();
      await chat.locator('[data-testid="chat-composer"]').fill('');
    }
    await outsideClick();
  }
  await expect(chat).toHaveAttribute('data-cos-chat-state', 'hidden', { timeout: UI_WAIT_MS });
  await expect(chat).toBeHidden({ timeout: UI_WAIT_MS });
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
export async function roomReadText(hub, agentToken, roomId, limit = 50, options = {}) {
  const args = { roomId, limit };
  // Default stays unread-based; callers that need a deterministic window pass
  // { afterSeq: 0 } explicitly.
  if (options.afterSeq !== undefined) args.afterSeq = options.afterSeq;
  const data = await mcpTool(hub, agentToken, 'room_read', args);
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
 * Creates the singleton CoS through the boss API when the instance does
 * not have one yet. Returns its agent / token (token is only returned at
 * creation) / boss room id.
 */
export async function createCoSApi(hub, options = {}) {
  // A fresh hub rejects agent creation until its local execution node connects.
  await waitForLocalNodeOnline(hub, 'local node online before creating cos');
  const payload = {
    runtime: options.runtime || 'fake',
    ...(options.name ? { name: options.name } : {}),
    ...(options.prompt ? { prompt: options.prompt } : {}),
    ...(options.model ? { model: options.model } : {}),
    ...(options.provider ? { provider: options.provider } : {}),
    ...(options.skills ? { skills: options.skills } : {}),
    ...(options.nodeId ? { nodeId: options.nodeId } : {}),
  };
  const created = await apiFetch(hub, '/api/v1/cos', {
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
    const existing = await apiFetch(hub, '/api/v1/cos');
    if (existing.status !== 200) {
      throw new Error(`create cos conflict then GET failed: ${JSON.stringify(existing.body)}`);
    }
    agent = existing.body.data.agent;
    roomId = existing.body.data.roomId || existing.body.data.currentRoomId || '';
  } else {
    throw new Error(`create cos failed: HTTP ${created.status} ${JSON.stringify(created.body)}`);
  }
  if (!agent?.id) throw new Error(`cos response missing agent: ${JSON.stringify(created.body)}`);
  // The raw agent token is returned once at creation; remember it in the
  // per-port harness state so later API/MCP assertions can use the real token.
  if (token) remember('cosToken', token);
  // POST /cos only creates; the 06 step explicitly starts it afterwards.
  // A fresh hub rejects start until its local execution node connects.
  await waitForLocalNodeOnline(hub, 'local node online before starting cos');
  const started = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(agent.id)}/start`, {
    method: 'POST',
    body: '{}',
  });
  if (started.status !== 200) {
    throw new Error(`start cos failed: HTTP ${started.status} ${JSON.stringify(started.body)}`);
  }
  return { agent, agentId: agent.id, token, roomId, created: created.status === 200 };
}

/** Raw cos agent token, only available when this run created the singleton. */
export function cosAgentToken() {
  return sharedState().cosToken || '';
}

/** GET /api/v1/cos (null when not created). */
export async function getCoSApi(hub) {
  const res = await apiFetch(hub, '/api/v1/cos');
  if (res.status === 404) return null;
  if (res.status !== 200) {
    throw new Error(`GET /cos failed: HTTP ${res.status} ${JSON.stringify(res.body)}`);
  }
  return res.body.data;
}

/**
 * Creates + starts a leader through the boss API. `nodeId` is optional (the
 * auto-started local execution node is the default placement).
 */
export async function createLeaderApi(hub, options = {}) {
  // A fresh hub rejects agent creation until its local execution node connects.
  await waitForLocalNodeOnline(hub, 'local node online before creating leader');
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
  await waitForLocalNodeOnline(hub, 'local node online before starting leader');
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

/** Creates an issue as boss (POST /api/v1/projects/{id}/issues). */
export async function createIssueApi(hub, projectId, input) {
  const data = await apiOK(hub, `/api/v1/projects/${encodeURIComponent(projectId)}/issues`, {
    method: 'POST',
    body: JSON.stringify(input),
  });
  const issue = data.issue || data;
  if (!issue?.id) throw new Error(`create issue response missing issue: ${JSON.stringify(data)}`);
  return issue;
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

/** Boss posts a message (content array with optional text/decision parts) through the boss HTTP API. */
export async function postBossMessage(hub, roomId, payload) {
  let body;
  if (typeof payload === 'string') {
    body = { content: [payload] };
  } else {
    const { text, content, ...rest } = payload || {};
    body = content !== undefined ? { ...rest, content } : text !== undefined ? { ...rest, content: [text] } : rest;
  }
  const data = await apiOK(hub, `/api/v1/rooms/${encodeURIComponent(roomId)}/messages`, {
    method: 'POST',
    body: JSON.stringify(body),
  });
  return data.message || data;
}

/** Boss decides a request message (new content-part flow) through the boss HTTP API. */
export async function postBossDecision(hub, roomId, requestMessageId, approve, text = '') {
  const content = [{ type: 'decision', request: requestMessageId, approve: Boolean(approve) }];
  if (text) content.push(text);
  return postBossMessage(hub, roomId, { kind: 'text', content });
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
/* Fake script log (AG_FAKE_SCRIPT playback records under nodeDataDir)         */
/* -------------------------------------------------------------------------- */

export const fakeScriptLogName = 'fake-script.log.jsonl';
export const fakeScriptStateName = 'fake-script-state.json';

export function fakeScriptLogPath(nodeDataDir) {
  return path.join(nodeDataDir, fakeScriptLogName);
}

/** Reads the fake script JSONL log; malformed lines become error rows. */
export function readFakeScriptLog(nodeDataDir) {
  const file = fakeScriptLogPath(nodeDataDir);
  if (!fs.existsSync(file)) return [];
  const rows = [];
  const lines = fs.readFileSync(file, 'utf8').split('\n');
  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i].trim();
    if (!line) continue;
    try {
      rows.push(JSON.parse(line));
    } catch {
      rows.push({ type: 'unreadable', ok: false, error: `log line ${i + 1} is not JSON: ${line}` });
    }
  }
  return rows;
}

/** One readable line for a failed log row, e.g. `小周 第 2 段第 3 步 task_create：…`. */
export function formatFakeScriptFailure(row) {
  const agent = row.agent || row.agentId || '未知 agent';
  const reason = row.error || row.note || '失败';
  if (row.type === 'load') return `加载剧本失败：${reason}`;
  if (row.segment && row.step) {
    const tool = row.tool ? ` ${row.tool}` : '';
    return `${agent} 第 ${row.segment} 段第 ${row.step} 步${tool}：${reason}`;
  }
  if (row.segment) return `${agent} 第 ${row.segment} 段：${reason}`;
  return `${agent}：${reason}`;
}

/** All failed rows from the script log, formatted for a test failure message. */
export function fakeScriptFailures(nodeDataDir) {
  return readFakeScriptLog(nodeDataDir)
    .filter((row) => row && row.ok === false)
    .map(formatFakeScriptFailure);
}

/** Throws with every failed script row when the log contains any failure. */
export function assertNoFakeScriptFailures(nodeDataDir) {
  const failures = fakeScriptFailures(nodeDataDir);
  if (failures.length) {
    throw new Error(`假运行时剧本出错：\n${failures.join('\n')}`);
  }
}

function describeFakeScriptLog(rows) {
  if (!rows.length) return '（没有日志）';
  return rows.slice(-30).map((row) => {
    if (row.ok === false) return `  ERROR ${formatFakeScriptFailure(row)}`;
    const parts = [row.type || '?', row.agent || row.agentId || ''];
    if (row.segment) parts.push(`第 ${row.segment} 段`);
    if (row.step) parts.push(`第 ${row.step} 步`);
    if (row.tool) parts.push(row.tool);
    if (row.note) parts.push(`(${row.note})`);
    return `  ${parts.join(' ')}`;
  }).join('\n');
}

/**
 * Polls the fake script log until `predicate(rows)` is truthy. On timeout the
 * thrown error carries every failed row in the readable format plus a trace.
 */
export async function waitForFakeScriptLog(nodeDataDir, predicate, options = {}) {
  const timeout = options.timeout ?? 20_000;
  const deadline = Date.now() + timeout;
  let rows = [];
  while (Date.now() < deadline) {
    rows = readFakeScriptLog(nodeDataDir);
    if (predicate(rows)) return rows;
    await sleep(options.interval ?? 150);
  }
  const failures = rows.filter((row) => row.ok === false).map(formatFakeScriptFailure);
  throw new Error(
    `${options.message || '假运行时剧本日志条件'} 未在 ${timeout}ms 内满足\n` +
    (failures.length ? `出错：\n${failures.join('\n')}\n` : '') +
    `日志：\n${describeFakeScriptLog(rows)}`,
  );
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
 * Starts a throwaway hub on its own free (ephemeral) port + temp data dir.
 * Used for tests that need a pristine instance (first-run onboarding,
 * restart, legacy instance, migration fixture). The web UI is the binary's
 * embedded SPA.
 *
 * Isolation contract:
 * - dataDir must be an `ag-e2e-*` directory directly under the OS temp dir
 *   (fresh mkdtemp when omitted); production dirs are rejected before spawn;
 * - the hub runs detached in its own process group, with fake runtimes only,
 *   a sibling `<dataDir>-node` node data dir and an in-temp workspace root;
 * - every started instance is registered in `.tmp/isolated-<portKey>.json`
 *   (no tokens) so stale cleanup can find it after a crashed runner;
 * - stop() terminates the whole group (hub + local node + helpers), verifies
 *   it is gone, removes harness temp dirs unless `keepData`, and unregisters;
 * - startup failure also tears down the process group and removes temp dirs.
 */
export async function startIsolatedHub(options = {}) {
  const bin = process.env.E2E_HUB_BIN || path.join(repoRoot, 'bin', 'agent-groups');
  if (!fs.existsSync(bin)) throw new Error(`hub binary not found at ${bin}; run "make build" first`);

  const detached = POSIX;
  let port;
  if (options.port !== undefined && options.port !== null && options.port !== '') {
    port = Number(options.port);
    if (!Number.isInteger(port) || port < 1024 || port > 65535) {
      throw new Error(`isolated hub port must be an integer between 1024 and 65535 (got ${JSON.stringify(options.port)})`);
    }
    if (port === DEV_HUB_PORT) throw new Error(`isolated hub may not use make dev port ${DEV_HUB_PORT}`);
  } else {
    port = await freePort();
  }

  let dataDir;
  if (options.dataDir) {
    dataDir = path.resolve(String(options.dataDir));
    if (!isHarnessTempDir(dataDir)) {
      throw new Error(
        `isolated hub dataDir must be an ag-e2e-* directory directly under ${os.tmpdir()} (got ${dataDir})`,
      );
    }
    if (fs.existsSync(dataDir) && fs.lstatSync(dataDir).isSymbolicLink()) {
      throw new Error(`isolated hub dataDir must not be a symlink (got ${dataDir})`);
    }
  } else {
    dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-e2e-isolated-'));
  }
  const workspaceDir = path.join(dataDir, 'workspace');
  const nodeDataDir = `${dataDir}-node`;
  const record = {
    dataDir,
    workspaceDir,
    nodeDataDir,
    port,
    pid: null,
    processGroup: detached,
  };

  let hub = null;
  let output = '';
  try {
    hub = spawn(bin, ['hub', '--data-dir', dataDir, '--port', String(port)], {
      cwd: repoRoot,
      stdio: ['ignore', 'pipe', 'pipe'],
      detached,
      env: {
        ...process.env,
        AG_E2E_FAKE_RUNTIME: '1',
        AG_NODE_WORKSPACE_ROOT: workspaceDir,
        // Optional per-instance test overrides (e.g. AG_FAKE_TURN_HOLD_MS for
        // deterministic H3 working-indicator observation); never shared-hub env.
        ...(options.env && typeof options.env === 'object' ? options.env : {}),
      },
    });
    record.pid = hub.pid;
    hub.stdout.on('data', (c) => { output += c.toString(); });
    hub.stderr.on('data', (c) => { output += c.toString(); });

    const deadline = Date.now() + 30_000;
    // Restarted hubs on an existing data dir do not print the token again;
    // the caller passes it in and we only wait for health below.
    let token = options.token ? String(options.token) : '';
    while (!token && Date.now() < deadline) {
      const match = output.match(/[?&]token=([A-Za-z0-9_-]+)/);
      if (match) {
        token = match[1];
        break;
      }
      if (childExited(hub)) break;
      await sleep(100);
    }
    if (!token) {
      throw new Error(`isolated hub did not print a boss token. output:\n${redactHarnessOutput(output)}`);
    }

    let healthy = false;
    while (Date.now() < deadline) {
      try {
        const resp = await fetch(`http://127.0.0.1:${port}/api/v1/health`, {
          signal: AbortSignal.timeout(1500),
        });
        if (resp.ok) {
          healthy = true;
          break;
        }
      } catch {
        // not listening yet
      }
      if (childExited(hub)) break;
      await sleep(100);
    }
    if (!healthy) {
      throw new Error(`isolated hub never became healthy on port ${port}. output:\n${redactHarnessOutput(output)}`);
    }

    const state = {
      ...record,
      baseURL: `http://127.0.0.1:${port}`,
      token,
      pid: hub.pid,
      startedAt: new Date().toISOString(),
    };
    // /api/v1/health can be OK before the auto-started local execution node
    // has connected; wait for it so the first agent/cos POST never races
    // NODE_OFFLINE.
    await waitForLocalNodeOnline(state, 'local node online before isolated hub is ready');
    registerIsolatedInstance(isolatedRegistryFile, state);

    async function stop({ keepData = false } = {}) {
      const result = await stopHarnessInstance(state, {
        child: hub,
        keepData,
        processGroup: state.processGroup,
      });
      if (!keepData) {
        try {
          unregisterIsolatedInstance(isolatedRegistryFile, state);
        } catch {
          // The registry is diagnostic; a leftover record is swept and
          // removed by the next global setup/teardown because the tree and
          // data dirs are already gone.
        }
      }
      return result;
    }

    return { hub: state, state, stop, output: () => output };
  } catch (err) {
    const cleanupErrors = [];
    if (hub) {
      try {
        await stopHarnessInstance(record, { child: hub, processGroup: detached });
      } catch (cleanupErr) {
        cleanupErrors.push(cleanupErr);
      }
    } else {
      try {
        removeHarnessTempDirs(record);
      } catch (cleanupErr) {
        cleanupErrors.push(cleanupErr);
      }
    }
    try {
      unregisterIsolatedInstance(isolatedRegistryFile, record);
    } catch {
      // Best effort; stale cleanup retries any remaining record.
    }
    const cleanupNote = cleanupErrors.length
      ? `; cleanup failed: ${cleanupErrors.map((e) => e?.message || String(e)).join('; ')}`
      : '';
    throw new Error(`startIsolatedHub failed: ${redactHarnessOutput(err?.message || String(err))}${cleanupNote}`);
  }
}
