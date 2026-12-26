import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import {
  createLeaderApi,
  ensureOnboardingCompleted,
  listMessagesApi,
  openShell,
  startIsolatedHub,
  uid,
} from '../helpers.mjs';

function plainText(message) {
  if (!message) return '';
  if (typeof message.text === 'string' && message.text.trim()) return message.text;
  const parts = Array.isArray(message.content) ? message.content : [];
  return parts
    .map((part) => {
      if (typeof part === 'string') return part;
      if (part && typeof part === 'object' && typeof part.text === 'string') return part.text;
      return '';
    })
    .join(' ')
    .trim();
}

// H3 (req_20261217T140447_29e2b3b9): ephemeral in-room "干活中…" working
// indicator driven by the automatic Hub `agent.working` SSE signal — never a
// chat message. A dedicated isolated hub sets AG_FAKE_TURN_HOLD_MS so each fake
// turn holds between turn.started and its reply; this makes the indicator
// deterministically observable, lets us reload mid-turn (running → restored),
// and then watch it clear when the reply/turn.finished arrives (idle → gone).
// Legacy mobile pages were removed in the first batch (PRD 6.3/7.1); this spec
// covers the desktop room only.
const HOLD_MS = 7000;
const EVIDENCE_DIR = process.env.H3_EVIDENCE_DIR || '';

async function shot(page, name) {
  if (!EVIDENCE_DIR) return;
  fs.mkdirSync(EVIDENCE_DIR, { recursive: true });
  await page.screenshot({ path: path.join(EVIDENCE_DIR, name) });
}

test('H3 leader working indicator: current leader room, reload mid-turn, clears on reply, no message row (desktop)', async ({ page }) => {
  const iso = await startIsolatedHub({ env: { AG_FAKE_TURN_HOLD_MS: String(HOLD_MS) } });
  try {
    const hub = iso.hub;
    await ensureOnboardingCompleted(hub);
    const leader = await createLeaderApi(hub, { name: uid('H3 Leader') });

    await openShell(page, { hub, path: `/rooms/${leader.roomId}` });
    const room = page.locator('section.room');
    const collapse = page.locator('[data-testid="cos-chat"] [data-testid="cos-chat-collapse"]');
    if (await collapse.isVisible().catch(() => false)) await collapse.click();
    await expect(room.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });

    // ---- desktop: boss sends one message → held turn → indicator visible ----
    const text = `H3 请开始干活 ${uid('work')}`;
    await room.getByTestId('chat-composer').fill(text);
    await room.getByTestId('chat-send').click();

    const indicator = page.locator('[data-testid="working-indicator"]');
    await expect(indicator).toBeVisible({ timeout: 10_000 });
    await expect(indicator).toHaveAttribute('data-room-id', leader.roomId);
    const leaderPill = indicator.locator(`[data-testid="working-agent"][data-agent-id="${leader.agentId}"]`);
    await expect(leaderPill).toBeVisible({ timeout: 5000 });
    await expect(leaderPill).toContainText('干活中');
    await expect(leaderPill).toHaveAttribute('data-agent-role', 'leader');
    await expect(indicator).toHaveAttribute('data-count', /\d+/);

    // Not a chat message: no message row with the pill text and none persisted.
    await expect(page.locator('[data-testid="message-item"]').filter({ hasText: '干活中' })).toHaveCount(0);
    const beforeMsgs = await listMessagesApi(hub, leader.roomId);
    expect(beforeMsgs.some((m) => plainText(m).includes('干活中'))).toBe(false);
    expect(beforeMsgs.some((m) => plainText(m).includes(text))).toBe(true);
    await shot(page, 'h3-leader-desktop-working.png');

    // Reload mid-turn: the still-running turn is restored from the Hub's
    // read-only `working` projection (reconcile after GET /agents).
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    const collapseAfterReload = page.locator('[data-testid="cos-chat"] [data-testid="cos-chat-collapse"]');
    if (await collapseAfterReload.isVisible().catch(() => false)) await collapseAfterReload.click();
    await expect(room.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
    const restored = page.locator(`[data-testid="working-indicator"] [data-testid="working-agent"][data-agent-id="${leader.agentId}"]`);
    await expect(restored).toBeVisible({ timeout: 8000 });

    // After the held turn finishes (reply arrives + turn.finished), the pill
    // clears; the real reply is persisted and no indicator text ever is.
    await expect(page.locator('[data-testid="message-item"]').filter({ hasText: '收到:' }).first()).toBeVisible({ timeout: 25_000 });
    await expect(page.locator('[data-testid="working-indicator"] [data-testid="working-agent"]')).toHaveCount(0, { timeout: 15_000 });
    const afterMsgs = await listMessagesApi(hub, leader.roomId);
    expect(afterMsgs.some((m) => m.authorKind === 'leader' && plainText(m).includes('收到:'))).toBe(true);
    expect(afterMsgs.some((m) => plainText(m).includes('干活中'))).toBe(false);
    expect(afterMsgs.length).toBeLessThanOrEqual(6);

    // Reload while idle: no stale pill survives the reload.
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(room.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('working-indicator')).toHaveCount(0);
  } finally {
    await iso.stop();
  }
});
