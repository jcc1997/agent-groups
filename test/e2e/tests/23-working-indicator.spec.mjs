import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import {
  createLeaderApi,
  ensureOnboardingCompleted,
  hideCosChat,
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

// #242 (was H3): the room page already shows the sidebar "N 个 Agent 工作中"
// count, so the message area must not render a duplicate in-room
// `working-indicator` pill ("<名字> 干活中…"). A dedicated isolated hub sets
// AG_FAKE_TURN_HOLD_MS so a fake turn holds between turn.started and its reply;
// this keeps the top count deterministically observable, lets us reload mid-turn
// (running → restored), and then watch it clear when the reply/turn.finished
// arrives (idle → gone). Legacy mobile pages were removed in the first batch
// (PRD 6.3/7.1); this spec covers the desktop room only.
const HOLD_MS = 30000;
const EVIDENCE_DIR = process.env.H3_EVIDENCE_DIR || '';

async function shot(page, name) {
  if (!EVIDENCE_DIR) return;
  fs.mkdirSync(EVIDENCE_DIR, { recursive: true });
  await page.screenshot({ path: path.join(EVIDENCE_DIR, name) });
}

test('#242 room working indicator: top count tracks a held turn and no duplicate in-room pill renders (desktop)', async ({ page }) => {
  const iso = await startIsolatedHub({ env: { AG_FAKE_TURN_HOLD_MS: String(HOLD_MS) } });
  try {
    const hub = iso.hub;
    await ensureOnboardingCompleted(hub);
    const leader = await createLeaderApi(hub, { name: uid('H3 Leader') });

    await openShell(page, { hub, path: `/rooms/${leader.roomId}` });
    const room = page.locator('section.room');
    await hideCosChat(page);
    await expect(room.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });

    const pill = page.getByTestId('working-agents-pill');
    await expect(pill).toContainText('0 个 Agent 工作中', { timeout: 15_000 });

    // ---- desktop: boss sends one message → held turn → top count = 1 ----
    const text = `H3 请开始干活 ${uid('work')}`;
    await room.getByTestId('chat-composer').fill(text);
    await room.getByTestId('chat-send').click();

    await expect(pill).toContainText('1 个 Agent 工作中', { timeout: 10_000 });
    // The top count is the single source of truth: no duplicate in-room pill.
    await expect(page.getByTestId('working-indicator')).toHaveCount(0);

    // Not a chat message: no message row with the working text and none persisted.
    await expect(page.locator('[data-testid="message-item"]').filter({ hasText: '干活中' })).toHaveCount(0);
    const beforeMsgs = await listMessagesApi(hub, leader.roomId);
    expect(beforeMsgs.some((m) => plainText(m).includes('干活中'))).toBe(false);
    expect(beforeMsgs.some((m) => plainText(m).includes(text))).toBe(true);
    await shot(page, 'h3-leader-desktop-working.png');

    // Reload mid-turn: the still-running turn is restored from the Hub's
    // read-only `working` projection (reconcile after GET /agents).
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await hideCosChat(page);
    await expect(room.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('working-agents-pill')).toContainText('1 个 Agent 工作中', { timeout: 12_000 });
    await expect(page.getByTestId('working-indicator')).toHaveCount(0);

    // After the held turn finishes (reply arrives + turn.finished), the top
    // count clears; the real reply is persisted and no indicator text ever is.
    // Wait past the full AG_FAKE_TURN_HOLD_MS hold plus scheduling margin.
    await expect(page.locator('[data-testid="message-item"]').filter({ hasText: '收到:' }).first()).toBeVisible({ timeout: HOLD_MS + 20_000 });
    await expect(page.getByTestId('working-agents-pill')).toContainText('0 个 Agent 工作中', { timeout: 30_000 });
    await expect(page.getByTestId('working-indicator')).toHaveCount(0);
    const afterMsgs = await listMessagesApi(hub, leader.roomId);
    expect(afterMsgs.some((m) => m.authorKind === 'leader' && plainText(m).includes('收到:'))).toBe(true);
    expect(afterMsgs.some((m) => plainText(m).includes('干活中'))).toBe(false);
    expect(afterMsgs.length).toBeLessThanOrEqual(6);

    // Reload while idle: the count stays 0 and no stale pill survives the reload.
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(room.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('working-agents-pill')).toContainText('0 个 Agent 工作中', { timeout: 15_000 });
    await expect(page.getByTestId('working-indicator')).toHaveCount(0);
  } finally {
    await iso.stop();
  }
});
