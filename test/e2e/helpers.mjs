import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect } from '@playwright/test';

const here = path.dirname(fileURLToPath(import.meta.url));
const stateFile = path.join(here, '.tmp', 'hub.json');

export function hubState() {
  return JSON.parse(fs.readFileSync(stateFile, 'utf8'));
}

// Opens the app with the first-run token so the frontend stores it in
// sessionStorage and strips it from the URL.
export async function openApp(page) {
  const hub = hubState();
  await page.goto(`/?token=${hub.token}`);
  await expect(page.getByTestId('app-root')).toBeVisible();
  return hub;
}

// Boss API helper (bearer token) for assertions that are not UI-driven.
export async function apiFetch(hub, pathName, options = {}) {
  const resp = await fetch(`${hub.baseURL}${pathName}`, {
    ...options,
    headers: {
      Authorization: `Bearer ${hub.token}`,
      'Content-Type': 'application/json',
      ...(options.headers || {}),
    },
  });
  const body = await resp.json();
  return { status: resp.status, body };
}

// Agent MCP helper: acts as the agent (room_say / cards / acceptance tools).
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

// Calls one MCP tool and returns its `data` (throws on business error).
export async function mcpTool(hub, agentToken, name, args = {}) {
  for (let attempt = 0; attempt < 5; attempt += 1) {
    const rpc = await mcpCall(hub, agentToken, 'tools/call', { name, arguments: args });
    const sc = rpc.result?.structuredContent;
    if (sc?.error?.code === 'RATE_LIMITED' || rpc.error?.code === 'RATE_LIMITED') {
      await new Promise((r) => setTimeout(r, 150 * (attempt + 1)));
      continue;
    }
    if (!sc || sc.ok !== true) {
      throw new Error(`tool ${name} failed: ${JSON.stringify(rpc)}`);
    }
    return sc.data;
  }
  throw new Error(`tool ${name} still rate limited after retries`);
}

// Creates + starts a leader through the boss API (returns agentId/roomId/agent token).
export async function createLeaderApi(hub, { name, runtime = 'fake' } = {}) {
  const created = await apiFetch(hub, '/api/v1/agents', {
    method: 'POST',
    body: JSON.stringify({ name, runtime }),
  });
  if (created.status !== 200) {
    throw new Error(`create leader failed: ${JSON.stringify(created.body)}`);
  }
  const { agent, roomId, token } = created.body.data;
  const started = await apiFetch(hub, `/api/v1/agents/${agent.id}/start`, { method: 'POST' });
  if (started.status !== 200) {
    throw new Error(`start leader failed: ${JSON.stringify(started.body)}`);
  }
  return { agentId: agent.id, roomId, token };
}
