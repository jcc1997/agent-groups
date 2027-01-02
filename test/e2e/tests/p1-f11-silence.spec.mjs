import fs from 'node:fs';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import {
  apiOK,
  assertNoFakeScriptFailures,
  createLeaderApi,
  getCoSApi,
  hideCosChat,
  listMessagesApi,
  openApp,
  readFakeScriptLog,
  showCosChat,
  sleep,
  startIsolatedHub,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 12 T4 — PRD 7.3 P1 F11: a silent agent gets reminded once and stops;
// two agents that both end with no_reply are never reminded and never wake
// each other. Runs from a pristine Hub driven through the real setup UI +
// real chat UI against the real hub binary + fake runtime script
// (`p1-f11-silence.yaml`).

const here = path.dirname(fileURLToPath(import.meta.url));
const scriptPath = path.resolve(here, '../scripts/p1-f11-silence.yaml');

const BOSS_NAME = '小智';
const BOSS_PING = '在吗？有空回一句吗？';
const TEAM_NOTICE = '知会一下：这条不用回复';

function sqliteValue(dbPath, sql) {
  return execFileSync('sqlite3', ['-cmd', '.timeout 5000', dbPath, sql], { encoding: 'utf8' }).trim();
}

function reminderAuditCount(dbPath, agentId) {
  return Number(
    sqliteValue(
      dbPath,
      `SELECT count(*) FROM audit_log WHERE action='turn.no_reply_reminder' AND target='${agentId}';`,
    ),
  );
}

function appliedDeliveryCount(dbPath, agentId) {
  return Number(
    sqliteValue(dbPath, `SELECT count(*) FROM deliveries WHERE agent_id='${agentId}' AND status='applied';`),
  );
}

function wakeRows(nodeDataDir, agent) {
  return readFakeScriptLog(nodeDataDir).filter((row) => row.type === 'wake' && row.agent === agent);
}

test('P1 F11 silence: one reminder then stop; no_reply pair not reminded and does not wake each other', async ({ page }) => {
  test.setTimeout(120_000);
  const iso = await startIsolatedHub({
    env: {
      AG_E2E_FAKE_RUNTIME: '1',
      AG_FAKE_SCRIPT: scriptPath,
      AG_FAKE_SCRIPT_SPEED: '1',
    },
  });
  const hub = iso.hub;
  const dbPath = path.join(hub.dataDir, 'hub.db');
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  try {
    /* ---------------------------- fresh Hub setup --------------------------- */
    await openApp(page, { hub });
    await expect(page.getByTestId('setup-page')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('setup-step-label')).toHaveText('1 / 2');
    await expect(page.getByTestId('setup-local-node')).toContainText('在线', { timeout: 20_000 });
    await expect(page.getByTestId('setup-next')).toBeEnabled({ timeout: 20_000 });
    await page.getByTestId('setup-next').click();
    await expect(page.getByTestId('setup-step-label')).toHaveText('2 / 2');
    await page.getByTestId('setup-cos-name').fill(BOSS_NAME);
    await page.getByTestId('setup-cos-runtime').selectOption('fake');
    await expect(page.getByTestId('setup-cos-create')).toBeEnabled();
    await page.getByTestId('setup-cos-create').click();
    await expect(page).toHaveURL(/\/rooms$/, { timeout: 30_000 });

    const cosChat = page.locator('[data-testid="cos-chat"]');
    // Feedback #003: CoS Chat is persistent — page entry paints the input-only
    // bar; the full dialog only opens on an explicit action.
    await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'collapsed', { timeout: 20_000 });
    await showCosChat(page);
    await expect(cosChat).toBeVisible({ timeout: 20_000 });
    await expect(
      cosChat.locator('[data-testid="message-item"]').filter({ hasText: '你好，我是 CoS' }).first(),
    ).toBeVisible({ timeout: 20_000 });

    const cos = await getCoSApi(hub);
    const cosId = cos.agent.id;
    const bossRoomId = cos.roomId || cos.agent.roomId;
    expect(cosId).toBeTruthy();
    expect(bossRoomId).toBeTruthy();

    /* -------- Part 1: silent turn -> one reminder -> silent -> stop -------- */
    // Prepare Leader + Niuma through the Boss API (PRD prep), before driving
    // the silent CoS turn from the real CoS Chat UI.
    const leader = await createLeaderApi(hub, { runtime: 'fake', name: '小周' });
    const worker = await apiOK(hub, `/api/v1/leaders/${encodeURIComponent(leader.agentId)}/workers`, {
      method: 'POST',
      body: JSON.stringify({ name: '阿牛', runtime: 'fake', prompt: '听 Leader 安排。' }),
    });
    const niuma = worker.agent;
    expect(niuma?.id).toBeTruthy();
    expect(worker.roomId).toBeTruthy();
    expect(niuma.leaderId).toBe(leader.agentId);

    // Reload so the room list and member picker pick up the Leader/Niuma
    // created through the API after the page booted.
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page).toHaveURL(/\/rooms$/, { timeout: 15_000 });
    // Refresh keeps CoS Chat to the persistent input bar (#003); Boss expands
    // it from the topbar toggle.
    await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'collapsed', { timeout: 20_000 });
    await page.getByTestId('cos-status-toggle').click();
    await expect(cosChat).toBeVisible({ timeout: 20_000 });
    await expect(
      cosChat.locator('[data-testid="message-item"]').filter({ hasText: '你好，我是 CoS' }).first(),
    ).toBeVisible({ timeout: 20_000 });

    const cosComposer = cosChat.locator('[data-testid="chat-composer"]');
    await expect(cosComposer).toBeVisible();
    await cosComposer.fill(BOSS_PING);
    await cosChat.locator('[data-testid="chat-send"]').click();
    await expect(
      cosChat.locator('[data-testid="message-item"]').filter({ hasText: BOSS_PING }).first(),
    ).toBeVisible({ timeout: 20_000 });

    // CoS segment 1 = kickoff greeting, 2 = Boss ping (silent), 3 = reminder
    // (silent). No segment 4 ever runs.
    await waitForFakeScriptLog(
      iso.state.nodeDataDir,
      (rows) => {
        const wake = (segment) =>
          rows.some((row) => row.type === 'wake' && row.agent === 'CoS' && row.segment === segment && row.ok === true);
        const waitStep = (segment) =>
          rows.some(
            (row) =>
              row.type === 'step' &&
              row.agent === 'CoS' &&
              row.segment === segment &&
              row.step === 1 &&
              row.tool === 'wait' &&
              row.ok === true,
          );
        return wake(1) && wake(2) && waitStep(2) && wake(3) && waitStep(3);
      },
      { timeout: 30_000, message: 'CoS：Boss 消息后静默一轮 + 一次提醒后仍静默' },
    );
    assertNoFakeScriptFailures(iso.state.nodeDataDir);

    // Exactly one reminder wake; it carries the platform reminder text.
    const cosWakes = wakeRows(iso.state.nodeDataDir, 'CoS');
    expect(cosWakes).toHaveLength(3);
    expect(cosWakes[2].text).toContain('你刚才没有向房间发送可见消息');
    expect(cosWakes[2].text).toContain('平台只提醒这一次');

    // No loop: after the second silent turn the Hub stops reminding.
    await sleep(2500);
    expect(wakeRows(iso.state.nodeDataDir, 'CoS')).toHaveLength(3);
    expect(wakeRows(iso.state.nodeDataDir, 'CoS').some((row) => row.note === 'no_segment')).toBe(false);
    expect(reminderAuditCount(dbPath, cosId)).toBe(1);

    // The silent turns posted no visible message: CoS Chat only has the
    // greeting + the Boss ping.
    const bossMessages = await listMessagesApi(hub, bossRoomId);
    expect(bossMessages.filter((m) => m.authorKind === 'cos')).toHaveLength(1);
    expect(bossMessages.filter((m) => m.authorKind === 'boss')).toHaveLength(1);
    const cosDetail = await waitUntilApi(async () => {
      const data = await apiOK(hub, `/api/v1/agents/${encodeURIComponent(cosId)}`);
      return data.agent?.lastTurn?.status === 'deliveredNoReply' ? data : null;
    }, { timeout: 15_000, message: 'CoS lastTurn=deliveredNoReply' });
    expect(cosDetail.agent.lastTurn.status).toBe('deliveredNoReply');
    expect(cosDetail.agent.status).not.toBe('error');

    /* ------- Part 2: two agents end with no_reply, neither wakes other ------ */
    // Collapse the floating CoS Chat so it cannot cover the team room composer.
    await hideCosChat(page);

    const teamRow = page.getByTestId('leader-row').filter({ hasText: '小周 的 Office' });
    await expect(teamRow).toBeVisible({ timeout: 15_000 });
    await teamRow.click();
    await expect(page.getByTestId('room-name')).toHaveText('小周 的 Office', { timeout: 15_000 });

    const room = page.locator('.room');
    const composer = room.locator('[data-testid="chat-composer"]');
    await expect(composer).toBeVisible({ timeout: 15_000 });
    await composer.click();

    // Mention both 小周 and 阿牛 through the real @ picker, then send.
    await page.keyboard.type('@');
    await expect(page.getByTestId('composer-candidates')).toBeVisible({ timeout: 10_000 });
    await page
      .locator(
        `[data-testid="composer-candidate"][data-candidate-type="mention"][data-candidate-token="${leader.agentId}"]`,
      )
      .click();
    await page.keyboard.type(' @');
    await expect(page.getByTestId('composer-candidates')).toBeVisible({ timeout: 10_000 });
    await page
      .locator(
        `[data-testid="composer-candidate"][data-candidate-type="mention"][data-candidate-token="${niuma.id}"]`,
      )
      .click();
    await page.keyboard.type(` ${TEAM_NOTICE}`);
    await expect(composer).toContainText(TEAM_NOTICE);
    await room.locator('[data-testid="chat-send"]').click();
    await expect(
      page.locator('.room-body [data-testid="message-item"]').filter({ hasText: TEAM_NOTICE }).first(),
    ).toBeVisible({ timeout: 20_000 });

    // Both agents ran exactly one turn (the Boss mention) and ended no_reply.
    await waitForFakeScriptLog(
      iso.state.nodeDataDir,
      (rows) => {
        const done = (agent) =>
          rows.some((row) => row.type === 'wake' && row.agent === agent && row.segment === 1 && row.ok === true) &&
          rows.some(
            (row) =>
              row.type === 'step' &&
              row.agent === agent &&
              row.segment === 1 &&
              row.tool === 'no_reply' &&
              row.ok === true,
          );
        return done('小周') && done('阿牛');
      },
      { timeout: 25_000, message: '小周 与 阿牛 都用 no_reply 结束' },
    );
    assertNoFakeScriptFailures(iso.state.nodeDataDir);

    const states = await waitUntilApi(async () => {
      const l = await apiOK(hub, `/api/v1/agents/${encodeURIComponent(leader.agentId)}`);
      const n = await apiOK(hub, `/api/v1/agents/${encodeURIComponent(niuma.id)}`);
      if (l.agent?.lastTurn?.status !== 'no_reply' || n.agent?.lastTurn?.status !== 'no_reply') return null;
      return { leader: l.agent, niuma: n.agent };
    }, { timeout: 15_000, message: '小周 与 阿牛 lastTurn=no_reply' });
    expect(states.leader.lastTurn.status).toBe('no_reply');
    expect(states.niuma.lastTurn.status).toBe('no_reply');

    // No reminder and no second wake (neither the Hub nor the other agent
    // woke them): each fake agent has exactly one wake, one applied delivery.
    await sleep(2500);
    expect(wakeRows(iso.state.nodeDataDir, '小周')).toHaveLength(1);
    expect(wakeRows(iso.state.nodeDataDir, '阿牛')).toHaveLength(1);
    expect(reminderAuditCount(dbPath, leader.agentId)).toBe(0);
    expect(reminderAuditCount(dbPath, niuma.id)).toBe(0);
    expect(appliedDeliveryCount(dbPath, leader.agentId)).toBe(1);
    expect(appliedDeliveryCount(dbPath, niuma.id)).toBe(1);

    // No agent message was posted in the team room, so nobody was woken by a
    // reply: only the Boss notice is there.
    const teamMessages = await listMessagesApi(hub, worker.roomId);
    expect(teamMessages).toHaveLength(1);
    expect(teamMessages[0].mentions || []).toEqual(expect.arrayContaining([leader.agentId, niuma.id]));
    await expect(page.locator('.room-body [data-testid="message-item"]')).toHaveCount(1);

    expect(pageErrors).toEqual([]);
  } finally {
    if (iso) await iso.stop();
  }
  expect(fs.existsSync(iso.state.dataDir)).toBe(false);
  expect(fs.existsSync(iso.state.nodeDataDir)).toBe(false);
});
