import fs from 'node:fs';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  apiOK,
  assertNoFakeScriptFailures,
  getCoSApi,
  hideCosChat,
  listAgentsApi,
  listMessagesApi,
  openApp,
  readFakeScriptLog,
  startIsolatedHub,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 12 T4 — PRD 7.3 P1 F12: Boss redirects in chat while CoS is working.
// From a pristine Hub (`p1-f12-redirect.yaml`): CoS prepares project/Leader/
// issue and is "working" (long wait), Leader writes Frame v1 and is working;
// Boss opens the synced issue page, sends 「这个先别做了」 in CoS Chat (real
// UI); the Boss message carries the viewed URL in the Boss UI/API site record,
// while CoS gets the text in the current turn without any page context (CoS
// reads the current site only through page_router current). CoS tells the busy
// Leader 「停下」 with interrupt, the Leader changes the Frame, CoS reviews and
// continues.

const here = path.dirname(fileURLToPath(import.meta.url));
const scriptPath = path.resolve(here, '../scripts/p1-f12-redirect.yaml');

const BOSS_NAME = '小智';
const BOSS_REDIRECT = '这个先别做了';
const ISSUE_TITLE = '断网也能记账';

function messageText(m) {
  if (typeof m?.text === 'string' && m.text) return m.text;
  if (!Array.isArray(m?.content)) return '';
  return m.content
    .map((part) => (typeof part === 'string' ? part : part?.text || ''))
    .join('');
}

function sqliteValue(dbPath, sql) {
  return execFileSync('sqlite3', ['-cmd', '.timeout 5000', dbPath, sql], { encoding: 'utf8' }).trim();
}

function deliveryModeFor(dbPath, agentId, msgId) {
  const raw = sqliteValue(
    dbPath,
    `SELECT requested_mode, coalesce(applied_mode,''), status FROM deliveries WHERE agent_id='${agentId}' AND message_ids LIKE '%"${msgId}"%' ORDER BY seq DESC LIMIT 1;`,
  );
  if (!raw) return null;
  const [requested_mode, applied_mode, status] = raw.split('|');
  return { requested_mode, applied_mode, status };
}

function interruptFlag(m) {
  let data = m?.data;
  if (typeof data === 'string') {
    try {
      data = JSON.parse(data);
    } catch {
      return false;
    }
  }
  return Boolean(data && data.interrupt === true);
}

function cosMessage(cosChat, text) {
  return cosChat.locator('[data-testid="message-item"]').filter({ hasText: text }).first();
}

function expectInOrder(texts, needles) {
  const indexes = needles.map((needle) => texts.findIndex((text) => text.includes(needle)));
  for (let i = 0; i < indexes.length; i += 1) {
    expect(indexes[i], `missing "${needles[i]}" in:\n${texts.join('\n---\n')}`).toBeGreaterThanOrEqual(0);
  }
  expect(indexes).toEqual([...indexes].sort((a, b) => a - b));
}

test('P1 F12 redirect: Boss redirects on the issue page while CoS/Leader are working; interrupt reaches the active turns', async ({ page }) => {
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
    // Feedback #003: the CoS window is persistent — page entry paints the
    // input-only bar and never auto-expands the full dialog (174).
    await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'collapsed', { timeout: 20_000 });
    await expect(cosChat).toBeVisible();

    /* ----------- script prep: project / Leader / issue + Frame v1 ----------- */
    const prep = await waitUntilApi(async () => {
      const projects = (await apiFetch(hub, '/api/v1/projects')).body?.data?.projects || [];
      const project = projects.find((item) => item.name === '记账本');
      if (!project) return null;
      const detail = (await apiFetch(hub, `/api/v1/projects/${encodeURIComponent(project.id)}`)).body?.data;
      const issue = detail?.issues?.find((item) => item.title === ISSUE_TITLE);
      if (!issue) return null;
      const issueDetail = (await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(issue.id)}`)).body?.data;
      const frame = issueDetail?.issue?.frame || '';
      if (!frame.includes('飞行模式下记三笔账')) return null;
      const agents = await listAgentsApi(hub);
      const leader = agents.find((agent) => agent.role === 'leader' && agent.name === '小周');
      if (!leader) return null;
      const cos = await getCoSApi(hub);
      return { project, issue: issueDetail.issue, leader, cos, bossRoomId: cos.roomId || cos.agent.roomId };
    }, { timeout: 20_000, message: '剧本已建好项目/Leader/issue 且小周写了第一版 Frame' });
    const { project, issue, leader, bossRoomId } = prep;
    const cosId = prep.cos.agent.id;
    expect(issue.status).toBe('in_progress');
    expect(issue.ownerAgentId).toBe(leader.id);
    expect(issue.frame).not.toContain('已按 Boss 新方向修改');

    /* ------- Boss opens the synced issue page through the real UI ----------- */
    // Collapse the floating CoS Chat first so it cannot cover the project /
    // issue rows; reopen it from the topbar once the issue page is open.
    await hideCosChat(page);
    await page.getByTestId('nav-projects').click();
    await expect(page).toHaveURL(/\/projects$/);
    await expect(page.getByTestId('projects-page')).toBeVisible({ timeout: 20_000 });
    const projectRow = page.locator('[data-testid="project-row"]').filter({ hasText: '记账本' }).first();
    await expect(projectRow).toBeVisible({ timeout: 15_000 });
    await projectRow.click();
    await expect(page).toHaveURL(new RegExp(`/projects/${project.id}/issues$`), { timeout: 15_000 });
    const issueRow = page.getByTestId('issue-row').filter({ hasText: ISSUE_TITLE }).first();
    await expect(issueRow).toBeVisible({ timeout: 20_000 });
    await issueRow.click();
    await expect(page).toHaveURL(new RegExp(`/projects/${project.id}/issues/${issue.id}$`), { timeout: 15_000 });
    const issuePagePath = new URL(page.url()).pathname;
    expect(issuePagePath).toBe(`/projects/${project.id}/issues/${issue.id}`);

    // The issue page is the synced view of the issue CoS is working on:
    // in progress, owned by 小周, first Frame visible.
    await expect(page.getByTestId('issue-detail')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('issue-title')).toHaveText(`#${issue.number} ${ISSUE_TITLE}`);
    await expect(page.getByTestId('issue-status')).toHaveText('进行中');
    await expect(page.getByTestId('issue-owner')).toContainText('小周');
    await expect(page.getByTestId('issue-frame')).toContainText('Frame：断网也能记账', { timeout: 15_000 });
    await expect(page.getByTestId('issue-frame')).toContainText('飞行模式下记三笔账');

    // CoS Chat carries the current page as context in the sent payload, but
    // feedback 134 removed the 「正在看」 composer chip.
    await page.getByTestId('cos-chat-toggle').click();
    await expect(cosChat).toBeVisible({ timeout: 10_000 });
    await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'open', { timeout: 10_000 });
    await expect(cosChat.locator('[data-testid="cos-chat-context-chip"]')).toHaveCount(0);
    await expect(cosChat.locator('[data-testid="cos-chat-context-label"]')).toHaveCount(0);
    await expect(cosChat.locator('[data-testid="chat-composer"]')).toBeVisible();

    /* -------- Boss says 「这个先别做了」 from the issue page -------------- */
    const cosComposer = cosChat.locator('[data-testid="chat-composer"]');
    await expect(cosComposer).toBeVisible();
    await cosComposer.fill(BOSS_REDIRECT);
    await cosChat.locator('[data-testid="chat-send"]').click();
    await expect(cosMessage(cosChat, BOSS_REDIRECT)).toBeVisible({ timeout: 20_000 });

    // Boss's message shows the site record (first site change) in the UI and
    // the Boss API view retains viewUrl for that record.
    await expect(
      cosChat.locator(`[data-testid="cos-chat-message-context"][data-view-url="${issuePagePath}"]`),
    ).toBeVisible({ timeout: 10_000 });
    const bossMsg = await waitUntilApi(async () => {
      const messages = await listMessagesApi(hub, bossRoomId);
      return (
        messages.find(
          (m) => m.authorKind === 'boss' && messageText(m).includes(BOSS_REDIRECT) && m.viewUrl === issuePagePath,
        ) || null
      );
    }, { timeout: 15_000, message: 'Boss 消息记录带当时的 issue 页 URL' });
    expect(bossMsg.viewUrl).toBe(issuePagePath);

    // Boss → CoS was delivered as an interrupt (steer) while CoS was busy;
    // the fake-script wake for CoS segment 2 received the Boss text but never
    // the Boss page context (no issue URL / "当时在看" in the envelope).
    const cosDelivery = await waitUntilApi(async () => {
      const row = deliveryModeFor(dbPath, cosId, bossMsg.id);
      return row && row.status === 'applied' ? row : null;
    }, { timeout: 20_000, message: 'Boss→CoS 中断投递已应用' });
    expect(cosDelivery.requested_mode).toBe('steer');
    expect(cosDelivery.applied_mode).toBe('steer');
    await waitForFakeScriptLog(
      iso.state.nodeDataDir,
      (rows) =>
        rows.some(
          (row) =>
            row.type === 'wake' &&
            row.agent === 'CoS' &&
            row.segment === 2 &&
            row.ok === true &&
            (row.text || '').includes(BOSS_REDIRECT) &&
            !(row.text || '').includes(issuePagePath) &&
            !(row.text || '').includes('当时在看'),
        ),
      { timeout: 30_000, message: 'CoS 第 2 段 wake 带 Boss 原文且不带页面上下文' },
    );

    /* ------ CoS sends an interrupt 「停下」 to the busy Leader ------------- */
    const stopMsg = await waitUntilApi(async () => {
      const messages = await listMessagesApi(hub, leader.roomId);
      return (
        messages.find(
          (m) =>
            m.authorKind === 'cos' &&
            interruptFlag(m) &&
            messageText(m).includes('停下') &&
            messageText(m).includes('这个先别做了'),
        ) || null
      );
    }, { timeout: 35_000, message: 'CoS 在 Leader 房间带 interrupt 说停下' });
    expect(interruptFlag(stopMsg)).toBe(true);

    // The stop reached the Leader's active turn: delivered as steer while the
    // Leader was busy (before its long working turn finished).
    const leaderDelivery = await waitUntilApi(async () => {
      const row = deliveryModeFor(dbPath, leader.id, stopMsg.id);
      return row && row.status === 'applied' ? row : null;
    }, { timeout: 20_000, message: 'CoS→Leader 中断投递已应用' });
    expect(leaderDelivery.requested_mode).toBe('steer');
    expect(leaderDelivery.applied_mode).toBe('steer');
    await waitForFakeScriptLog(
      iso.state.nodeDataDir,
      (rows) =>
        rows.some(
          (row) =>
            row.type === 'wake' &&
            row.agent === '小周' &&
            row.segment === 2 &&
            row.ok === true &&
            (row.text || '').includes('停下'),
        ) &&
        rows.some(
          (row) =>
            row.type === 'step' &&
            row.agent === '小周' &&
            row.segment === 2 &&
            row.tool === 'issue_update' &&
            row.ok === true,
        ),
      { timeout: 35_000, message: '小周第 2 段收到「停下」并修改 Frame' },
    );

    /* -------------------- Leader changes Frame, CoS continues ---------------- */
    await waitUntilApi(async () => {
      const detail = (await apiOK(hub, `/api/v1/issues/${encodeURIComponent(issue.id)}`)) || {};
      const frame = detail.issue?.frame || '';
      return frame.includes('已按 Boss 新方向修改') && frame.includes('导出为 CSV') && !frame.includes('飞行模式下记三笔账');
    }, { timeout: 20_000, message: 'Leader 按新方向改了 Frame（第二版）' });

    // The open issue page updates in place (no reload).
    await expect(page.getByTestId('issue-frame')).toContainText('已按 Boss 新方向修改', { timeout: 15_000 });
    await expect(page.getByTestId('issue-frame')).toContainText('导出为 CSV');
    await expect(page.getByTestId('issue-frame')).not.toContainText('飞行模式下记三笔账');

    // CoS reviews the changed Frame and continues; Boss sees the status in
    // CoS Chat and the leader room contains the ordered exchange.
    const cosReply = cosMessage(cosChat, '我看过没问题，让他继续了');
    await expect(cosReply).toBeVisible({ timeout: 30_000 });

    const leaderMessages = await waitUntilApi(async () => {
      const messages = await listMessagesApi(hub, leader.roomId);
      const texts = messages.map(messageText);
      return texts.some((text) => text.includes('就按这个继续')) ? messages : null;
    }, { timeout: 20_000, message: 'CoS 看过改好的 Frame 让小周继续' });
    expectInOrder(leaderMessages.map(messageText), [
      '小周，先做这个 issue「断网也能记账」',
      '停下。Boss 说「这个先别做了」',
      '收到，停下了。Boss 说这个先别做了',
      '就按这个继续',
    ]);

    await waitForFakeScriptLog(
      iso.state.nodeDataDir,
      (rows) =>
        ['room_read', 'issue_read', 'room_say'].every((tool) =>
          rows.some(
            (row) =>
              row.type === 'step' &&
              row.agent === 'CoS' &&
              row.segment === 3 &&
              row.tool === tool &&
              row.ok === true,
          ),
        ),
      { timeout: 20_000, message: 'CoS 第 3 段看过 Frame 并继续' },
    );
    assertNoFakeScriptFailures(iso.state.nodeDataDir);

    // Sanity: the scripted runs are bounded and the Leader never got an
    // unexpected early wake before the interrupt (segments 1 and 2 only).
    const leaderWakes = readFakeScriptLog(iso.state.nodeDataDir).filter(
      (row) => row.type === 'wake' && row.agent === '小周' && row.segment,
    );
    expect(leaderWakes.map((row) => row.segment)).toEqual([1, 2]);
    expect(pageErrors).toEqual([]);
  } finally {
    if (iso) await iso.stop();
  }
  expect(fs.existsSync(iso.state.dataDir)).toBe(false);
  expect(fs.existsSync(iso.state.nodeDataDir)).toBe(false);
});
