// Shared helpers for E2E specs.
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

// Agent MCP helper: acts as an agent (room_say / cards / acceptance tools) using
// the agent token created by the backend when the agent was created.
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
