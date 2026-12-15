import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import { apiFetch, hubState, openApp } from '../helpers.mjs';

// E1: first run -> setup -> create leader (fake runtime) -> leader page.
test('E1 setup creates the first leader and lands on the leader page', async ({ page }) => {
  await openApp(page);
  await expect(page.getByTestId('setup-page')).toBeVisible({ timeout: 15_000 });

  // 01–04 are intro slides.
  for (let step = 1; step <= 4; step += 1) {
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', String(step));
    await page.getByTestId('setup-next').click();
  }
  await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '5');
  // E1 uses the skip path for node onboarding; node API/UI is covered by N1.
  await expect(page.getByTestId('setup-node-step')).toBeVisible();
  // The hub auto-starts the local execution node; no manual join command.
  await expect(page.getByTestId('setup-node-continue')).toBeEnabled({ timeout: 20_000 });
  await page.getByTestId('setup-node-continue').click();
  await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '6');

  await page.getByTestId('setup-name-input').fill('E2E 周');
  await page.getByTestId('setup-runtime-select').selectOption('fake');
  await page.getByTestId('setup-create-leader').click();

  // 06: first project is optional; create it with defaults.
  await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '7', { timeout: 20_000 });
  await page.getByTestId('setup-create-project').click();

  await expect(page.getByTestId('leader-row').filter({ hasText: 'E2E 周' })).toBeVisible({ timeout: 20_000 });

  // D6 E1 assertions: config.toml generated, no-token 401, token can read /meta.
  const hub = hubState();
  expect(fs.existsSync(path.join(hub.dataDir, 'config.toml'))).toBe(true);
  expect(fs.existsSync(path.join(hub.dataDir, 'hub.db'))).toBe(true);
  const anon = await fetch(`${hub.baseURL}/api/v1/meta`);
  expect(anon.status).toBe(401);
  const health = await fetch(`${hub.baseURL}/api/v1/health`);
  expect(health.status).toBe(200);
  const meta = await apiFetch(hub, '/api/v1/meta');
  expect(meta.status).toBe(200);
  expect(meta.body.data.db_schema_version).toBeGreaterThanOrEqual(2);
});

// E2: boss message -> delivery -> fake runtime room_say -> SSE live update.
test('E2 direct chat receives the fake runtime reply', async ({ page }) => {
  await openApp(page);
  await page.getByTestId('leader-row').first().click();
  await expect(page.getByTestId('chat-composer')).toBeVisible();

  await page.getByTestId('chat-composer').fill('你好，报个到');
  await page.getByTestId('chat-send').click();

  await expect(page.getByTestId('message-item')).toHaveCount(2, { timeout: 20_000 });
  await expect(page.getByText('收到:')).toBeVisible({ timeout: 20_000 });

  // D6 E2 assertions: seq monotonic + persisted messages readable via API.
  const hub = hubState();
  const agents = await apiFetch(hub, '/api/v1/agents');
  const agent = agents.body.data.agents[0];
  expect(agent.lastMessage).toContain('收到:');
  const rooms = await apiFetch(hub, `/api/v1/rooms?agentId=${agent.id}`);
  const room = rooms.body.data.rooms.find((r) => r.room.kind === 'direct');
  const messages = await apiFetch(hub, `/api/v1/rooms/${room.room.id}/messages?afterSeq=0&limit=50`);
  const seqs = messages.body.data.messages.map((m) => m.seq);
  expect(seqs.length).toBeGreaterThanOrEqual(2);
  expect(seqs).toEqual([...seqs].sort((a, b) => a - b));
  expect(messages.body.data.messages.some((m) => m.authorKind === 'leader')).toBe(true);
});
