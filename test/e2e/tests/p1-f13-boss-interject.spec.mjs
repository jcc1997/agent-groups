import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  assertNoFakeScriptFailures,
  createCoSApi,
  createIssueApi,
  createLeaderApi,
  createProjectApi,
  getAgentApi,
  getCoSApi,
  listMessagesApi,
  mcpTool,
  openApp,
  startIsolatedHub,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 12 T5 — PRD 7.3 P1 F13: Boss 在房间里插话.
// Boss opens the team (Office) room, reads several threads, then says
// 「按钮放底部」 in the Leader room. The Leader receives it as CoS (no Boss
// trace), follows up (Frame change + reply), and CoS wakes from a notice that
// says Boss said it and follows up. The Boss page shows the small 「Boss」
// marker on the message.

const here = path.dirname(fileURLToPath(import.meta.url));
const f13Script = path.resolve(here, '../scripts/p1-f13-boss-interject.yaml');

const ROOT_A = '阿牛，错题本首页的提交按钮位置要再确认一下。';
const ROOT_B = '阿牛，错题详情页的返回按钮文案也统一一下。';
const REPLY_A = '首页现在是右上角按钮，我先按原样保留。';
const REPLY_B = '详情页返回按钮文案我改成「返回」了。';
const BOSS_LINE = '按钮放底部';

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

function stepOk(rows, agent, segment, tool) {
  return rows.some(
    (row) =>
      row.type === 'step' &&
      row.ok === true &&
      row.agent === agent &&
      row.segment === segment &&
      row.tool === tool,
  );
}

async function waitIdle(hub, agentId) {
  await waitUntilApi(async () => {
    if (agentId === 'cos') {
      const info = await getCoSApi(hub);
      return info?.agent?.status === 'idle';
    }
    const detail = await getAgentApi(hub, agentId);
    return detail?.agent?.status === 'idle';
  }, { timeout: 15_000, message: `agent ${agentId} idle` });
}

function roomItems(page) {
  return page.locator('.room-body [data-testid="message-item"]');
}

function roomItemText(page, text) {
  return roomItems(page).filter({ hasText: text }).first();
}

test('P1 F13 Boss interjects in a room: team threads visible, Leader sees CoS with no Boss trace, Boss badge, CoS notice + follow-up', async ({ page }) => {
  test.setTimeout(150_000);
  const iso = await startIsolatedHub({
    env: {
      AG_E2E_FAKE_RUNTIME: '1',
      AG_FAKE_SCRIPT: f13Script,
      AG_FAKE_SCRIPT_SPEED: '1',
    },
  });
  const hub = iso.hub;
  const nodeDataDir = iso.state.nodeDataDir;
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(`boss page: ${err.message}`));

  try {
    /* ------------------------------- prep -------------------------------- */
    // Prepared through the real Boss HTTP API + agent MCP tokens before the
    // CoS exists, so no prep action can wake the scripted CoS early.
    const project = await createProjectApi(hub, '错题本', '错题本页面改版');
    const leader = await createLeaderApi(hub, { name: '小周' });
    const spawned = await mcpTool(hub, leader.token, 'worker_spawn', {
      name: '阿牛',
      prompt: '负责错题本页面；按 Brief 做完并交回证据。',
    });
    const niuma = { agentId: spawned.agent.id, token: spawned.token, roomId: spawned.roomId };
    const officeRoomId = niuma.roomId;
    const leaderRoomId = leader.roomId;

    // Issue owned by 小周: creating it as Boss notifies the owner Leader, which
    // absorbs that wake (script segment 1) before we continue.
    const issue = await createIssueApi(hub, project.id, {
      title: '前端按钮改版',
      goal: '把错题本页面按钮位置和文案整理清楚。',
      frame: '原始 Frame：按钮在顶部。',
      status: 'open',
      ownerAgentId: leader.agentId,
      priority: 'medium',
    });
    await waitForFakeScriptLog(nodeDataDir, (rows) => stepOk(rows, '小周', 1, 'no_reply'), {
      timeout: 15_000,
      message: '小周 absorbs the issue-created notice',
    });
    await waitIdle(hub, leader.agentId);

    // Seed two team-room conversation threads between Leader and Niuma via
    // their real agent tokens. Niuma's replies arrive as one office-leader
    // delivery batch, absorbed by 小周 script segment 2.
    const roots = await mcpTool(hub, leader.token, 'room_say', {
      roomId: officeRoomId,
      messages: [
        { kind: 'text', content: [ROOT_A] },
        { kind: 'text', content: [ROOT_B] },
      ],
    });
    const rootA = roots.messages[0].id;
    const rootB = roots.messages[1].id;
    // Niuma reads the two roots first (its site is the office) so the
    // room_say overlap gate lets the thread replies through.
    await mcpTool(hub, niuma.token, 'room_read', { roomId: officeRoomId });
    await mcpTool(hub, niuma.token, 'room_say', {
      roomId: officeRoomId,
      messages: [
        { kind: 'text', reply_to: rootA, content: [REPLY_A] },
        { kind: 'text', reply_to: rootB, content: [REPLY_B] },
      ],
    });
    await waitForFakeScriptLog(nodeDataDir, (rows) => stepOk(rows, '小周', 2, 'no_reply'), {
      timeout: 15_000,
      message: '小周 absorbs the seeded team-room thread batch',
    });
    await waitIdle(hub, leader.agentId);

    // CoS creation + onboarding kickoff: script segment 1 absorbs the kickoff.
    const cos = await createCoSApi(hub, { runtime: 'fake' });
    const patched = await apiFetch(hub, '/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify({ onboarding: { completed: true } }),
    });
    expect(patched.status).toBe(200);
    await waitForFakeScriptLog(nodeDataDir, (rows) => stepOk(rows, 'CoS', 1, 'no_reply'), {
      timeout: 15_000,
      message: 'CoS absorbs the onboarding kickoff',
    });
    await waitIdle(hub, 'cos');

    /* ------------------------- Boss opens team room ---------------------- */
    await openApp(page, { hub, path: '/rooms' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('leader-index')).toBeVisible({ timeout: 15_000 });
    const collapse = page.locator('[data-testid="cos-chat"] [data-testid="cos-chat-collapse"]');
    if (await collapse.isVisible().catch(() => false)) await collapse.click();

    const teamRow = page.locator('[data-testid="leader-row"][data-room-kind="office"]');
    await expect(teamRow).toBeVisible({ timeout: 15_000 });
    await teamRow.click();
    await expect(page.getByTestId('room-name')).toHaveText('小周 的 Office', { timeout: 15_000 });
    await expect(roomItemText(page, ROOT_A)).toBeVisible({ timeout: 15_000 });
    await expect(roomItemText(page, ROOT_B)).toBeVisible({ timeout: 15_000 });

    // Boss reads both threads: every Leader/Niuma exchange is visible.
    await roomItemText(page, ROOT_A).getByTestId('thread-summary').click();
    const threadPanel = page.getByTestId('thread-panel');
    await expect(threadPanel).toBeVisible({ timeout: 10_000 });
    await expect(threadPanel.getByTestId('thread-root')).toContainText(ROOT_A);
    await expect(threadPanel.locator('.thread-reply').filter({ hasText: REPLY_A })).toBeVisible({ timeout: 10_000 });
    await page.getByTestId('thread-panel-close').click();
    await expect(threadPanel).toBeHidden({ timeout: 10_000 });

    await roomItemText(page, ROOT_B).getByTestId('thread-summary').click();
    await expect(threadPanel).toBeVisible({ timeout: 10_000 });
    await expect(threadPanel.getByTestId('thread-root')).toContainText(ROOT_B);
    await expect(threadPanel.locator('.thread-reply').filter({ hasText: REPLY_B })).toBeVisible({ timeout: 10_000 });
    await page.getByTestId('thread-panel-close').click();
    await expect(threadPanel).toBeHidden({ timeout: 10_000 });

    // Persisted: Boss API can read the whole team-room conversation.
    const officeMain = await listMessagesApi(hub, officeRoomId);
    expect(officeMain.some((m) => plainText(m).includes(ROOT_A))).toBe(true);
    expect(officeMain.some((m) => plainText(m).includes(ROOT_B))).toBe(true);
    const threadA = await apiFetch(hub, `/api/v1/rooms/${encodeURIComponent(officeRoomId)}/messages?afterSeq=0&limit=100&threadRootId=${encodeURIComponent(rootA)}`);
    expect(threadA.status).toBe(200);
    expect((threadA.body.data.messages || []).some((m) => plainText(m).includes(REPLY_A))).toBe(true);
    const threadB = await apiFetch(hub, `/api/v1/rooms/${encodeURIComponent(officeRoomId)}/messages?afterSeq=0&limit=100&threadRootId=${encodeURIComponent(rootB)}`);
    expect(threadB.status).toBe(200);
    expect((threadB.body.data.messages || []).some((m) => plainText(m).includes(REPLY_B))).toBe(true);

    /* --------------------- Boss speaks in Leader room -------------------- */
    await page.getByTestId('nav-leaders').click();
    await expect(page).toHaveURL(/\/rooms$/);
    const leaderRow = page.locator('[data-testid="leader-row"][data-room-kind="leader"]');
    await expect(leaderRow).toBeVisible({ timeout: 15_000 });
    await leaderRow.click();
    await expect(page.getByTestId('room-name')).toHaveText('小周', { timeout: 15_000 });

    const composer = page.locator('section.room [data-testid="chat-composer"]');
    const send = page.locator('section.room [data-testid="chat-send"]');
    await expect(composer).toBeVisible({ timeout: 15_000 });
    await composer.fill(BOSS_LINE);
    await expect(send).toBeEnabled();
    await send.click();

    // CoS is woken by the notice push; its wake row carries the rendered
    // notice text saying Boss said it. Pull notice_list while CoS is still in
    // its scripted wait to check the actual tool output too.
    const rowsAfterSend = await waitForFakeScriptLog(
      nodeDataDir,
      (rows) => rows.some((r) => r.type === 'wake' && r.agent === 'CoS' && r.segment === 2),
      { timeout: 12_000, message: 'CoS woken by the Boss-as-CoS notice' },
    );
    const cosWake = rowsAfterSend.find((r) => r.type === 'wake' && r.agent === 'CoS' && r.segment === 2);
    expect(String(cosWake.text || '')).toContain('Boss 说的');
    expect(String(cosWake.text || '')).toContain(BOSS_LINE);
    const notice = await mcpTool(hub, cos.token, 'notice_list', {});
    const noticeHit = (notice.rooms || []).find((room) => room.room === leaderRoomId);
    expect(noticeHit, `CoS notice rooms: ${JSON.stringify(notice.rooms)}`).toBeTruthy();
    expect(noticeHit.name).toContain('Boss 说的');
    expect(noticeHit.latest).toBe(BOSS_LINE);

    // Leader follows and replies; CoS reads the room and follows up.
    await waitForFakeScriptLog(
      nodeDataDir,
      (rows) =>
        stepOk(rows, '小周', 3, 'whoami') &&
        stepOk(rows, '小周', 3, 'issue_update') &&
        stepOk(rows, '小周', 3, 'room_say') &&
        stepOk(rows, 'CoS', 2, 'room_read') &&
        stepOk(rows, 'CoS', 2, 'room_say'),
      { timeout: 25_000, message: 'Leader reply + CoS follow-up steps' },
    );

    // Boss page (live, no reload): 「Boss」 badge on the Boss-authored message;
    // Leader reply and CoS follow-up arrive.
    const bossItem = roomItems(page)
      .filter({ has: page.locator('[data-testid="boss-authored-badge"]') })
      .filter({ hasText: BOSS_LINE });
    await expect(bossItem).toHaveCount(1, { timeout: 15_000 });
    await expect(bossItem.getByTestId('boss-authored-badge')).toHaveText('Boss');
    await expect(bossItem.locator('.msg-author-name')).toHaveText('Old Humpy');
    await expect(roomItemText(page, '收到，按钮放底部。我把 Frame 改了')).toBeVisible({ timeout: 15_000 });
    await expect(roomItemText(page, '收到，按钮放底部这条我也看到了')).toBeVisible({ timeout: 15_000 });

    // Boss REST view keeps the marker and CoS authorship.
    const leaderMsgs = await listMessagesApi(hub, leaderRoomId);
    const bossView = leaderMsgs.find((m) => plainText(m) === BOSS_LINE);
    expect(bossView, 'Boss message in leader room').toBeTruthy();
    expect(bossView.authorId).toBe(cos.agentId);
    expect(bossView.authorKind).toBe('cos');
    expect(bossView.bossAuthored).toBe(true);

    // Leader's own view: author is CoS; no Boss marker or wording anywhere.
    const leaderRead = await mcpTool(hub, leader.token, 'room_read', {
      roomId: leaderRoomId,
      afterSeq: 0,
      limit: 100,
    });
    const leaderView = (leaderRead.messages || []).find((m) => plainText(m) === BOSS_LINE);
    expect(leaderView, 'Leader room_read sees the interjection').toBeTruthy();
    expect(leaderView.authorId).toBe(cos.agentId);
    expect(leaderView.authorKind).toBe('cos');
    expect(Object.prototype.hasOwnProperty.call(leaderView, 'bossAuthored')).toBe(false);
    const leaderRaw = JSON.stringify(leaderRead.messages || []);
    expect(leaderRaw).not.toContain('Boss');
    expect(leaderRaw).not.toContain('bossAuthored');
    expect(leaderRaw).not.toContain('Boss 说的');
    const leaderWake = rowsAfterSend.find((r) => r.type === 'wake' && r.agent === '小周' && r.segment === 3);
    expect(leaderWake, 'Leader wake for the Boss interjection').toBeTruthy();
    expect(String(leaderWake.text || '')).toContain(BOSS_LINE);
    expect(String(leaderWake.text || '')).not.toContain('Boss');

    // Leader did what was asked: the issue Frame now puts the button at the bottom.
    const issueAfter = await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(issue.id)}`);
    expect(issueAfter.status).toBe(200);
    expect(issueAfter.body.data.issue.frame).toContain('主按钮移到页面底部');
    expect(issueAfter.body.data.issue.frame).not.toContain('按钮在顶部');

    assertNoFakeScriptFailures(nodeDataDir);
    expect(pageErrors).toEqual([]);
  } finally {
    await iso.stop();
  }
});
