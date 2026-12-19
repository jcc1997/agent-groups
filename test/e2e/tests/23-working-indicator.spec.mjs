import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  ensureOnboardingCompleted,
  getAgentApi,
  listMessagesApi,
  mcpTool,
  openShell,
  sleep,
  startIsolatedHub,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

// H3 (req_20261217T140447_29e2b3b9): ephemeral in-room "干活中…" working
// indicator driven by the automatic Hub `agent.working` SSE signal — never a
// chat message. A dedicated isolated hub sets AG_FAKE_TURN_HOLD_MS so each fake
// turn holds between turn.started and its reply; this makes the indicator
// deterministically observable, lets us reload mid-turn (running → restored),
// and then watch it clear when the reply/turn.finished arrives (idle → gone).
const HOLD_MS = 7000;
const EVIDENCE_DIR = process.env.H3_EVIDENCE_DIR || '';

async function shot(page, name) {
  if (!EVIDENCE_DIR) return;
  fs.mkdirSync(EVIDENCE_DIR, { recursive: true });
  await page.screenshot({ path: path.join(EVIDENCE_DIR, name) });
}

test('H3 leader working indicator: current leader room, reload mid-turn, clears on reply, no message row (desktop + mobile)', async ({ page }) => {
  const iso = await startIsolatedHub({ env: { AG_FAKE_TURN_HOLD_MS: String(HOLD_MS) } });
  try {
    const hub = iso.hub;
    await ensureOnboardingCompleted(hub);
    const leader = await createLeaderApi(hub, { name: uid('H3 Leader') });

    await openShell(page, { hub, path: `/leaders/${leader.agentId}/direct` });
    await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });

    // ---- desktop: boss sends one message → held turn → indicator visible ----
    const text = `H3 请开始干活 ${uid('work')}`;
    await page.getByTestId('chat-composer').fill(text);
    await page.getByTestId('chat-send').click();

    const indicator = page.locator('[data-testid="working-indicator"]');
    await expect(indicator).toBeVisible({ timeout: 10_000 });
    await expect(indicator).toHaveAttribute('data-room-id', leader.roomId);
    const leaderPill = indicator.locator(`[data-testid="working-agent"][data-agent-id="${leader.agentId}"]`);
    await expect(leaderPill).toBeVisible({ timeout: 5000 });
    await expect(leaderPill).toContainText('干活中');
    await expect(leaderPill).toHaveAttribute('data-agent-role', 'leader');
    // Multiple agents in the same leader room (leader + secretary) show independently.
    await expect(indicator).toHaveAttribute('data-count', /\d+/);

    // Not a chat message: no message row with the pill text and none persisted.
    await expect(page.locator('[data-testid="message-item"]').filter({ hasText: '干活中' })).toHaveCount(0);
    const beforeMsgs = await listMessagesApi(hub, leader.roomId);
    expect(beforeMsgs.some((m) => (m.text || '').includes('干活中'))).toBe(false);
    expect(beforeMsgs.some((m) => m.authorKind === 'boss' && (m.text || '').includes(text))).toBe(true);
    await shot(page, 'h3-leader-desktop-working.png');

    // Reload mid-turn: the still-running turn is restored from the Hub's
    // read-only `working` projection (reconcile after GET /agents).
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
    const restored = page.locator(`[data-testid="working-indicator"] [data-testid="working-agent"][data-agent-id="${leader.agentId}"]`);
    await expect(restored).toBeVisible({ timeout: 8000 });

    // After the held turn finishes (reply arrives + turn.finished), the pill
    // clears; the real reply is persisted and no indicator text ever is.
    await expect(page.locator('[data-testid="message-item"]').filter({ hasText: '收到:' }).first()).toBeVisible({ timeout: 25_000 });
    await expect(page.locator('[data-testid="working-indicator"] [data-testid="working-agent"]')).toHaveCount(0, { timeout: 15_000 });
    const afterMsgs = await listMessagesApi(hub, leader.roomId);
    expect(afterMsgs.some((m) => m.authorKind === 'leader' && (m.text || '').includes('收到:'))).toBe(true);
    expect(afterMsgs.some((m) => (m.text || '').includes('干活中'))).toBe(false);
    expect(afterMsgs.length).toBeLessThanOrEqual(6);

    // Reload while idle: no stale pill survives the reload.
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('working-indicator')).toHaveCount(0);

    // ---- mobile (≤720): same indicator in the mobile leader room -----------
    await page.setViewportSize({ width: 390, height: 844 });
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
    const text2 = `H3 手机端干活 ${uid('mwork')}`;
    await page.getByTestId('chat-composer').fill(text2);
    await page.getByTestId('chat-send').click();
    const mobilePill = page.locator(`[data-testid="working-indicator"][data-room-id="${leader.roomId}"] [data-testid="working-agent"][data-agent-id="${leader.agentId}"]`);
    await expect(mobilePill).toBeVisible({ timeout: 10_000 });
    await expect(mobilePill).toContainText('干活中');
    await shot(page, 'h3-leader-mobile-working.png');
    // Clears when the reply / turn end arrives.
    await expect(page.locator('[data-testid="working-indicator"] [data-testid="working-agent"]')).toHaveCount(0, { timeout: 25_000 });
    await expect(page.locator('[data-testid="message-item"]').filter({ hasText: '收到:' }).first()).toBeVisible({ timeout: 15_000 });
    const mobileMsgs = await listMessagesApi(hub, leader.roomId);
    expect(mobileMsgs.some((m) => (m.text || '').includes('干活中'))).toBe(false);
  } finally {
    await iso.stop();
  }
});

test('H3 meeting room: leader + niuma working indicators show independently, survive reload, clear after replies, no message row', async ({ page }) => {
  const iso = await startIsolatedHub({ env: { AG_FAKE_TURN_HOLD_MS: String(HOLD_MS) } });
  try {
    const hub = iso.hub;
    await ensureOnboardingCompleted(hub);
    const leader = await createLeaderApi(hub, { name: uid('H3 Meet Leader') });

    // Leader spawns a niuma; niuma is sited in the hidden shared office.
    const spawned = await mcpTool(hub, leader.token, 'worker_spawn', {
      name: uid('H3 Niuma'),
      prompt: '负责执行并回报证据。',
    });
    const niumaId = spawned.agent.id;
    expect(niumaId).toBeTruthy();
    await waitUntilApi(async () => {
      const detail = await getAgentApi(hub, niumaId);
      return detail.agent?.status === 'idle' || detail.agent?.status === 'running';
    }, { timeout: 20_000, message: 'niuma started' });
    await sleep(300);

    // Boss opens a meeting with both leader + niuma as participants: the
    // meeting room is the boss-visible room where both are sited (niuma can
    // only be sited in office or meeting rooms; office stays boss-invisible).
    const meetingTitle = uid('H3 Sync');
    const created = await apiFetch(hub, '/api/v1/meetings', {
      method: 'POST',
      body: JSON.stringify({ title: meetingTitle, participantIds: [leader.agentId, niumaId] }),
    });
    expect(created.status).toBe(200);
    const meetingId = created.body.data.meetingId;
    const meetingRoomId = created.body.data.roomId;
    expect(meetingId).toBeTruthy();
    expect(meetingRoomId).toBeTruthy();

    await openShell(page, { hub, path: `/meetings/${meetingId}` });
    await expect(page.getByTestId('meeting-page')).toHaveAttribute('data-state', 'ready', { timeout: 25_000 });
    await expect(page.getByTestId('meeting-chat')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });

    // Boss posts in the meeting room → leader, niuma (+ secretary) turns start
    // and are held; each working in the same room shows its own pill.
    const text = `H3 会议开工 ${uid('mwork')}`;
    await page.getByTestId('chat-composer').fill(text);
    await page.getByTestId('chat-send').click();

    const indicator = page.locator(`[data-testid="working-indicator"][data-room-id="${meetingRoomId}"]`);
    await expect(indicator).toBeVisible({ timeout: 10_000 });
    const leaderPill = indicator.locator(`[data-testid="working-agent"][data-agent-id="${leader.agentId}"]`);
    const niumaPill = indicator.locator(`[data-testid="working-agent"][data-agent-id="${niumaId}"]`);
    await expect(leaderPill).toBeVisible({ timeout: 5000 });
    await expect(niumaPill).toBeVisible({ timeout: 5000 });
    await expect(leaderPill).toHaveAttribute('data-agent-role', 'leader');
    await expect(niumaPill).toHaveAttribute('data-agent-role', 'niuma');
    await expect(niumaPill).toContainText('干活中');
    await expect(leaderPill).toContainText('干活中');
    // Working pills are not message rows, and no indicator text is persisted.
    await expect(page.locator('[data-testid="message-item"]').filter({ hasText: '干活中' })).toHaveCount(0);
    const beforeMsgs = await listMessagesApi(hub, meetingRoomId);
    expect(beforeMsgs.some((m) => (m.text || '').includes('干活中'))).toBe(false);
    await shot(page, 'h3-meeting-desktop-leader-niuma-working.png');

    // Reload mid-turn: both running participants restore from the projection.
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('meeting-page')).toHaveAttribute('data-state', 'ready', { timeout: 25_000 });
    await expect(page.getByTestId('meeting-chat')).toBeVisible({ timeout: 20_000 });
    await expect(page.locator(`[data-testid="working-indicator"][data-room-id="${meetingRoomId}"] [data-testid="working-agent"][data-agent-id="${leader.agentId}"]`)).toBeVisible({ timeout: 8000 });
    await expect(page.locator(`[data-testid="working-indicator"][data-room-id="${meetingRoomId}"] [data-testid="working-agent"][data-agent-id="${niumaId}"]`)).toBeVisible({ timeout: 8000 });

    // After the held turns finish, replies arrive and all pills clear.
    await expect(page.locator('[data-testid="message-item"]').filter({ hasText: '收到:' }).first()).toBeVisible({ timeout: 25_000 });
    await expect(page.locator(`[data-testid="working-indicator"][data-room-id="${meetingRoomId}"] [data-testid="working-agent"]`)).toHaveCount(0, { timeout: 15_000 });
    await waitUntilApi(async () => {
      const msgs = await listMessagesApi(hub, meetingRoomId);
      return msgs.some((m) => m.authorKind === 'niuma' && (m.text || '').includes('收到:')) &&
        msgs.some((m) => m.authorKind === 'leader' && (m.text || '').includes('收到:'));
    }, { timeout: 25_000, message: 'leader + niuma replies persisted' });
    const afterMsgs = await listMessagesApi(hub, meetingRoomId);
    expect(afterMsgs.some((m) => (m.text || '').includes('干活中'))).toBe(false);

    // Reload while idle: no stale indicator in the meeting chat.
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('meeting-page')).toHaveAttribute('data-state', 'ready', { timeout: 25_000 });
    await expect(page.getByTestId('meeting-chat')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('working-indicator')).toHaveCount(0);
  } finally {
    await iso.stop();
  }
});
