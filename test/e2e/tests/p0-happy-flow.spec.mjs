import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  assertNoFakeScriptFailures,
  hideCosChat,
  listAgentsApi,
  openApp,
  showCosChat,
  sleep,
  startIsolatedHub,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 10 T2 — PRD 7.3 P0 happy flow (F1–F4) from a pristine Hub, driven by
// the Boss in a real browser against the real hub binary + fake runtime
// (`test/e2e/scripts/p0.yaml`). Boss only talks in F1–F3 (F2 two messages,
// F3 「开工」); everything after 「开工」 is the automatic cascade.
//
// The main Boss page stays on `/rooms` and receives the whole cascade live:
// after sending 「开工」 the test performs ZERO interactions on it (assertions
// read the DOM only). A second page opened before 「开工」 is used as the UI
// observer for the F3 intermediate checks (rooms, issue in 进行中, runtime/model
// info, 阿牛 in the team) and the final F4 states (rooms, thread, issue/task
// details). Both pages prove they never full-reload: a window marker survives
// and no additional document request is made after their initial load.

const here = path.dirname(fileURLToPath(import.meta.url));
const p0Script = path.resolve(here, '../scripts/p0.yaml');

const BOSS_NAME = '小智';
const BOSS_IDEA = '我想做一个记账本，断网的时候也能用。';
const BOSS_ANSWER = '断网时也要能记，回来再同步就行。';
const COS_QUESTION = '断网时只能查看，还是也要能新增和修改？';
const COS_BOARD = '我先写了一版白板';
const COS_SUMMARY = '白板你看过了';
const COS_FINAL = '第一个 issue「断网也能记账」已经验收通过';

function cosMessage(cosChat, text) {
  return cosChat.locator('[data-testid="message-item"]').filter({ hasText: text }).first();
}

async function sendInCosChat(cosChat, text) {
  const composer = cosChat.locator('[data-testid="chat-composer"]');
  const send = cosChat.locator('[data-testid="chat-send"]');
  await expect(composer).toBeVisible();
  await composer.fill(text);
  await expect(send).toBeEnabled();
  await send.click();
  await expect(cosMessage(cosChat, text)).toBeVisible({ timeout: 20_000 });
}

function leaderRoomRow(page) {
  return page
    .locator('[data-testid="leader-row"][data-room-kind="leader"]')
    .filter({ hasText: '小周' });
}

function teamRoomRow(page) {
  return page.getByTestId('leader-row').filter({ hasText: '小周 的 Office' });
}

function roomMessage(page, text) {
  return page
    .locator('.room-body [data-testid="message-item"]')
    .filter({ hasText: text })
    .first();
}

function roomMessages(page) {
  return page.locator('.room-body [data-testid="message-item"]');
}

function issueRow(page, title) {
  return page.getByTestId('issue-row').filter({ hasText: title }).first();
}

function expectInOrder(texts, needles) {
  const indexes = needles.map((needle) => texts.findIndex((text) => text.includes(needle)));
  for (let i = 0; i < indexes.length; i += 1) {
    expect(indexes[i], `missing "${needles[i]}" in:\n${texts.join('\n---\n')}`).toBeGreaterThanOrEqual(0);
  }
  expect(indexes).toEqual([...indexes].sort((a, b) => a - b));
}

test('P0 happy flow (F1–F4): fresh Hub setup, CoS chat/board/project, 开工 cascade, accept + second issue', async ({ page }) => {
  // The F1-F4 UI walk is ~130s on an idle machine; 150s left no headroom for a
  // loaded host (repeat-each runs) and surfaced as "Test timeout" mid-assert.
  test.setTimeout(240_000);
  const iso = await startIsolatedHub({
    env: {
      AG_E2E_FAKE_RUNTIME: '1',
      AG_FAKE_SCRIPT: p0Script,
      AG_FAKE_SCRIPT_SPEED: '1',
    },
  });
  const hub = iso.hub;
  const pageErrors = [];
  const pageDocs = [];
  let observer = null;
  page.on('pageerror', (err) => pageErrors.push(`boss page: ${err.message}`));
  page.on('request', (req) => {
    if (req.resourceType() === 'document') pageDocs.push(req.url());
  });

  try {
    /* ------------------------------ F1 ------------------------------- */
    // Fresh two-step setup (not the old 8-step flow, no legacy /leaders URL).
    await openApp(page, { hub });
    await expect(page.getByTestId('setup-page')).toBeVisible({ timeout: 25_000 });
    await expect(page).not.toHaveURL(/\/leaders/);
    await expect(page.getByTestId('setup-step-label')).toHaveText('1 / 2');
    await expect(page.getByTestId('setup-step-label')).not.toContainText('/ 8');
    await expect(page.getByTestId('setup-node-step')).toBeVisible();
    await expect(page.getByTestId('setup-local-node')).toContainText('在线', { timeout: 20_000 });
    const fakeCapability = page.locator('[data-testid="setup-runtime-row"][data-runtime-id="fake"]');
    await expect(fakeCapability).toBeVisible({ timeout: 20_000 });
    await expect(fakeCapability).toContainText('可用');
    await expect(page.getByTestId('setup-next')).toBeEnabled({ timeout: 20_000 });

    await page.getByTestId('setup-next').click();
    await expect(page.getByTestId('setup-step-label')).toHaveText('2 / 2');
    await expect(page.getByTestId('setup-cos-step')).toBeVisible();
    await expect(page.getByTestId('setup-cos-machine')).toContainText('在线');
    await page.getByTestId('setup-cos-name').fill(BOSS_NAME);
    await page.getByTestId('setup-cos-runtime').selectOption('fake');
    const setupModel = page.getByTestId('setup-cos-model');
    await expect(setupModel).toBeVisible();
    await expect(setupModel).toHaveAttribute('placeholder', /runtime 默认/);
    await expect(page.getByTestId('setup-cos-model-hint')).toContainText('不支持自动获取模型列表');
    await expect(page.getByTestId('setup-cos-create')).toBeEnabled();

    const docsBeforeFlow = pageDocs.length;
    await page.evaluate(() => {
      window.__p0NoReload = 'boss-f1';
    });

    await page.getByTestId('setup-cos-create').click();
    await expect(page).toHaveURL(/\/rooms$/, { timeout: 30_000 });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    const cosChat = page.locator('[data-testid="cos-chat"]');
    // Feedback #003: the CoS window is persistent — page entry paints the
    // input-only bar, and the full dialog only opens on an explicit action
    // (showCosChat clicks cos-status-toggle).
    await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'collapsed', { timeout: 20_000 });
    await showCosChat(page);
    await expect(cosChat).toBeVisible({ timeout: 20_000 });
    await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'open');
    await expect(cosChat).toContainText(BOSS_NAME);
    // The scripted CoS speaks first after onboarding kickoff.
    const greeting = cosMessage(cosChat, '你好，我是 CoS');
    await expect(greeting).toBeVisible({ timeout: 20_000 });
    await expect(greeting).toContainText('第一次见面，先说说你想做成什么事');

    /* ------------------------------ F2 ------------------------------- */
    // Boss chats the idea; CoS asks a question with a recommendation.
    await sendInCosChat(cosChat, BOSS_IDEA);
    const question = cosMessage(cosChat, COS_QUESTION);
    await expect(question).toBeVisible({ timeout: 20_000 });
    await expect(question).toContainText('我建议也要能记');

    await sendInCosChat(cosChat, BOSS_ANSWER);
    const boardNotice = cosMessage(cosChat, COS_BOARD);
    await expect(boardNotice).toBeVisible({ timeout: 20_000 });
    const boardLink = boardNotice.locator('[data-testid="link-card"]').first();
    await expect(boardLink).toBeVisible();
    await expect(boardLink).toHaveAttribute('data-kind', 'doc');
    await expect(boardLink).not.toHaveAttribute('data-unavailable', 'true');
    await expect(boardLink.getByTestId('link-card-title')).toHaveText('prd');
    await expect(boardLink.getByTestId('link-card-meta')).toContainText('prd.board.jsonl');

    // Boss clicks the link: the real board page opens inside the SPA.
    await boardLink.click();
    await expect(page).toHaveURL(/\/projects\/[^/]+\/docs\/prd\.board\.jsonl$/, { timeout: 20_000 });
    const boardMatch = /^\/projects\/([^/]+)\/docs\/prd\.board\.jsonl$/.exec(new URL(page.url()).pathname);
    expect(boardMatch, `board URL ${page.url()}`).toBeTruthy();
    const projectId = decodeURIComponent(boardMatch[1]);
    await expect(page.getByTestId('docs-panel')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('docs-kind')).toHaveText('白板');
    await expect(page.getByTestId('docs-breadcrumbs')).toContainText('根目录');
    await expect(page.getByTestId('docs-breadcrumbs')).toContainText('prd');
    await expect(page.locator('[data-testid="docs-title"]')).toHaveCount(0);

    // Feedback 179/191: one line is one node — the whiteboard is a long list
    // of single-line blocks (plus the flowchart), enough to scroll the page.
    const markdownNode = page.locator('[data-testid="board-node"][data-node-type="markdown"]');
    await expect(markdownNode).toHaveCount(20);
    const boardNodes = page.getByTestId('board-nodes');
    await expect(boardNodes).toContainText('记账本 issue 白板');
    await expect(boardNodes).toContainText('目标');
    await expect(boardNodes).toContainText('记账本断网时也能新增和修改账目');
    await expect(boardNodes).toContainText('待定');
    await expect(boardNodes).toContainText('同步冲突时以哪边为准');
    await expect(boardNodes).toContainText('报表这次做不做');
    await expect(boardNodes).toContainText('关键流程');
    await expect(boardNodes).toContainText('验收');

    const mermaidNode = page.locator('[data-testid="board-node"][data-node-type="mermaid"]');
    await expect(mermaidNode).toHaveCount(1);
    await expect(mermaidNode.locator('.md-mermaid-diagram svg')).toBeVisible({ timeout: 20_000 });
    await expect(mermaidNode.locator('.md-mermaid-fallback, .md-mermaid-error')).toHaveCount(0);
    await expect(mermaidNode).toContainText('打开记账本');
    await expect(mermaidNode).toContainText('有网络');
    await expect(mermaidNode).toContainText('写入本地存储');
    await expect(mermaidNode).toContainText('联网后补同步');

    // SPA back (no full reload): the F2 summary is waiting in CoS Chat.
    await page.goBack();
    await expect(page).toHaveURL(/\/rooms$/);
    const summary = cosMessage(cosChat, COS_SUMMARY);
    await expect(summary).toBeVisible({ timeout: 25_000 });
    await expect(summary).toContainText('Playbook');
    await expect(summary).toContainText('断网也能记账');
    await expect(summary).toContainText('同步不重复');
    await expect(summary).toContainText('草稿');

    // Project / Playbook / both issues appear through SPA navigation, with no
    // reload (the board-page stale-cache defect is covered by the web unit
    // tests and exercised by clicking the board before the issues exist).
    await page.getByTestId('nav-projects').click();
    await expect(page).toHaveURL(/\/projects$/);
    await expect(page.getByTestId('projects-page')).toBeVisible({ timeout: 20_000 });
    // Centered CoS Chat covers page content; collapse and close it like Boss would.
    await hideCosChat(page);
    const projectRow = page.locator('[data-testid="project-row"]').filter({ hasText: '记账本' }).first();
    await expect(projectRow).toBeVisible({ timeout: 15_000 });
    await expect(projectRow.getByTestId('project-row-counts')).toContainText('2 个 issue · 0 进行中 · 2 未处理 · 0 位 Leader');
    await projectRow.click();
    await expect(page).toHaveURL(new RegExp(`/projects/${projectId}/issues$`));
    await expect(page.getByTestId('project-title')).toHaveText('记账本', { timeout: 15_000 });
    await expect(page.getByTestId('project-description')).toContainText('断网也能记账');
    await expect(page.getByTestId('project-location')).toHaveCount(0);
    await expect(page.getByTestId('project-issue-list')).toBeVisible();
    await expect(page.getByTestId('project-tab-playbook')).toBeVisible();
    await expect(page.getByTestId('project-tab-docs')).toBeVisible();
    await expect(
      page.locator('[data-testid="project-back"], [data-testid="project-back-to-list"]'),
    ).toHaveCount(1);
    const issue1Row = issueRow(page, '断网也能记账');
    const issue2Row = issueRow(page, '同步不重复');
    await expect(issue1Row).toBeVisible({ timeout: 15_000 });
    await expect(issue2Row).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('issue-row')).toHaveCount(2);
    await expect(issue1Row.getByTestId('issue-row-number')).toHaveText('#1');
    await expect(issue1Row.getByTestId('issue-row-title')).toHaveText('断网也能记账');
    await expect(issue1Row.getByTestId('issue-row-status-label')).toHaveText('草稿');
    await expect(issue1Row.getByTestId('issue-row-leader')).toHaveText('未指派');
    await expect(issue1Row.getByTestId('issue-row-priority')).toHaveText('高');
    await expect(issue2Row.getByTestId('issue-row-number')).toHaveText('#2');
    await expect(issue2Row.getByTestId('issue-row-title')).toHaveText('同步不重复');
    await expect(issue2Row.getByTestId('issue-row-status-label')).toHaveText('草稿');
    await expect(issue2Row.getByTestId('issue-row-leader')).toHaveText('未指派');
    await expect(issue2Row.getByTestId('issue-row-priority')).toHaveText('中');

    await page.getByTestId('project-tab-playbook').click();
    await expect(page).toHaveURL(new RegExp(`/projects/${projectId}/playbook$`));
    await expect(page.getByTestId('playbook-page')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('project-locator')).toHaveText('记账本 - Playbook');
    await expect(
      page.locator('[data-testid="project-back"], [data-testid="project-back-to-list"]'),
    ).toHaveCount(1);
    const playbookBody = page.getByTestId('playbook-body');
    for (const expected of [
      '同步与存储',
      '产品与体验',
      '断网时能新增、修改账目',
      '要的结果：断网时能记 3 笔账',
      '对照 Brief 逐条写做到没有',
      'Final Rollup',
      'Proposal',
    ]) {
      await expect(playbookBody).toContainText(expected);
    }

    await page.getByTestId('project-back').click();
    await expect(page).toHaveURL(new RegExp(`/projects/${projectId}/issues$`));
    await expect(issueRow(page, '断网也能记账')).toBeVisible({ timeout: 15_000 });
    await issueRow(page, '断网也能记账').click();
    await expect(page).toHaveURL(new RegExp(`/projects/${projectId}/issues/iss_`));
    await expect(page.getByTestId('issue-detail')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('issue-title')).toHaveText('#1 断网也能记账');
    await expect(page.getByTestId('issue-status')).toHaveText('草稿');
    await expect(page.getByTestId('issue-owner')).toContainText('未指派');
    await expect(page.getByTestId('issue-goal')).toContainText('背景：用户在外面记账时经常没有网络');
    await expect(page.getByTestId('issue-goal')).toContainText('想要的结果：断网时也能记三笔账');
    await expect(page.getByTestId('issue-frame-empty')).toHaveText('—');

    await page.getByTestId('nav-leaders').click();
    await expect(page).toHaveURL(/\/rooms$/);
    await expect(page.getByTestId('leader-index')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('cos-status-toggle').click();
    await expect(cosChat).toBeVisible({ timeout: 10_000 });
    expect(await page.evaluate(() => window.__p0NoReload)).toBe('boss-f1');
    expect(pageDocs).toHaveLength(docsBeforeFlow);

    /* --------------------- observer page (opened pre-开工) ------------------ */
    observer = await page.context().newPage();
    observer.on('pageerror', (err) => pageErrors.push(`observer page: ${err.message}`));
    const observerDocs = [];
    observer.on('request', (req) => {
      if (req.resourceType() === 'document') observerDocs.push(req.url());
    });
    await openApp(observer, { hub, path: '/rooms' });
    await expect(observer.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(observer.getByTestId('leader-index')).toBeVisible({ timeout: 15_000 });
    await observer.evaluate(() => {
      window.__p0NoReload = 'observer-f3';
    });
    const observerDocsStart = observerDocs.length;
    await hideCosChat(observer);

    /* ------------------------------ F3 ------------------------------- */
    // Boss says 「开工」 on the main page. From this moment the main page gets
    // no further interactions (reads only); the observer verifies F3 UI.
    await sendInCosChat(cosChat, '开工');

    // First issue flips to 进行中 / owner 小周 before the final acceptance.
    // Check this before the room-row waits below: the automatic cascade can
    // reach Final Rollup acceptance within ~20s of 「开工」, and the default
    // 未完成 filter would then hide the accepted issue from this check.
    await observer.getByTestId('nav-projects').click();
    await expect(observer).toHaveURL(/\/projects$/);
    await observer.locator('[data-testid="project-row"]').filter({ hasText: '记账本' }).first().click();
    await expect(observer).toHaveURL(new RegExp(`/projects/${projectId}/issues$`));
    await expect(observer.getByTestId('issue-list')).toBeVisible({ timeout: 40_000 });
    const obsIssue1 = issueRow(observer, '断网也能记账');
    await expect(obsIssue1).toBeVisible({ timeout: 40_000 });
    await expect(obsIssue1.getByTestId('issue-row-status-label')).toHaveText('进行中', { timeout: 30_000 });
    await expect(obsIssue1.getByTestId('issue-row-leader')).toHaveText('小周');
    await obsIssue1.click();
    await expect(observer.getByTestId('issue-detail')).toBeVisible({ timeout: 15_000 });
    await expect(observer.getByTestId('issue-title')).toHaveText('#1 断网也能记账');
    await expect(observer.getByTestId('issue-status')).toHaveText('进行中');
    await expect(observer.getByTestId('issue-owner')).toContainText('小周');
    await expect(observer.getByTestId('issue-owner')).toHaveAttribute('title', /Fake \(dev\/E2E\)/);
    await expect(observer.getByTestId('issue-goal')).toContainText('背景：');
    await expect(observer.getByTestId('issue-goal')).toContainText('想要的结果：');
    // Feedback 172: issue detail uses the same unified project header; no crumb/Track hint.
    // 138: the page header carries the issue number too (single title, no h2).
    await expect(observer.getByTestId('project-locator')).toHaveText('记账本 - #1 断网也能记账');
    await expect(observer.getByTestId('issue-track-source-hint')).toHaveCount(0);
    await expect(observer.getByTestId('project-location')).toHaveCount(0);
    // Leader's Frame shows up on the open issue detail through SSE.
    await expect(observer.getByTestId('issue-frame')).toContainText('Frame：断网也能记账', { timeout: 20_000 });
    await expect(observer.getByTestId('issue-frame')).toContainText('怎样算完成');

    // Leader and team rooms appear live in the list (both pages, no reload).
    await observer.getByTestId('nav-leaders').click();
    await expect(observer).toHaveURL(/\/rooms$/);
    await expect(leaderRoomRow(observer)).toBeVisible({ timeout: 25_000 });
    await expect(teamRoomRow(observer)).toBeVisible({ timeout: 25_000 });
    await expect(leaderRoomRow(page)).toBeVisible({ timeout: 25_000 });
    await expect(teamRoomRow(page)).toBeVisible({ timeout: 25_000 });

    // Leader room: 小周 answers the assignment; CoS says 动手吧.
    await leaderRoomRow(observer).click();
    await expect(observer.getByTestId('room-name')).toHaveText('小周', { timeout: 15_000 });
    await expect(roomMessage(observer, '小周，先做这个 issue「断网也能记账」')).toBeVisible({ timeout: 15_000 });
    await expect(roomMessage(observer, '收到。我理解要做的是')).toBeVisible({ timeout: 15_000 });
    await expect(roomMessage(observer, '动手吧')).toBeVisible({ timeout: 15_000 });

    // Runtime/model info on the leader config page (fake runtime badge + model
    // default hint) and 阿牛 in the leader's team panel. The observer already
    // collapsed its own CoS Chat window (the main Boss window is never touched).
    await expect(observer.locator('[data-testid="cos-chat"]')).toBeHidden();
    await observer.locator('.room-head [data-testid="room-info"]').click();
    await expect(observer.getByTestId('leader-config-panel')).toBeVisible({ timeout: 15_000 });
    await expect(observer).toHaveURL(/\/agents\/[^/]+$/);
    await expect(observer.getByTestId('config-runtime-select')).toHaveValue('fake');
    const configBasic = observer.getByTestId('config-section-basic');
    const configModel = configBasic.getByTestId('config-model-input');
    await expect(configModel).toHaveAttribute('placeholder', 'runtime 默认（可留空）');
    await expect(configModel).toHaveValue('');
    await expect(configBasic).toContainText('该 runtime 暂不支持自动获取模型列表');
    await expect(configBasic).toContainText('可留空使用默认');
    await observer.getByTestId('config-tab-team').click();
    await expect(observer.getByTestId('team-panel')).toBeVisible({ timeout: 10_000 });
    const niumaRow = observer.locator('[data-testid="niuma-row"]').filter({ hasText: '阿牛' });
    await expect(niumaRow).toBeVisible({ timeout: 15_000 });
    await expect(niumaRow).not.toHaveAttribute('data-status', /stopped|error|archived/i);
    await expect(niumaRow).toContainText('Fake (dev/E2E)');
    await expect(niumaRow.getByTestId('niuma-slug')).toBeVisible();

    // Team room: task_create(ownerAgentId) posted the 【派工】 dispatch anchor
    // (thread root with taskId, issue, owner and the reply_to hint).
    await observer.getByTestId('nav-leaders').click();
    await expect(observer).toHaveURL(/\/rooms$/);
    await teamRoomRow(observer).click();
    await expect(observer.getByTestId('room-name')).toHaveText('小周 的 Office', { timeout: 15_000 });
    const teamRoot = roomMessage(observer, '【派工】实现断网记账和本地存储');
    await expect(teamRoot).toBeVisible({ timeout: 20_000 });
    await expect(teamRoot).toContainText('taskId: task_');
    await expect(teamRoot).toContainText('issue：#1 断网也能记账');
    await expect(teamRoot).toContainText('负责人：阿牛');
    await expect(teamRoot).toContainText('回复与交 Handback 用 room_say reply_to=');

    /* ------------------------------ F4 ------------------------------- */
    // Main Boss page: zero interactions since 「开工」; wait for the automatic
    // cascade to reach the Boss in CoS Chat, live over SSE.
    const finalMessage = cosMessage(cosChat, COS_FINAL);
    await expect(finalMessage).toBeVisible({ timeout: 45_000 });
    await expect(finalMessage).toContainText('我让小周接着做「同步不重复」了');
    await expect(page).toHaveURL(/\/rooms$/);
    expect(await page.evaluate(() => window.__p0NoReload)).toBe('boss-f1');
    expect(pageDocs).toHaveLength(docsBeforeFlow);

    // Final persisted state: issue1 accepted, issue2 in_progress owned by 小周, task done.
    const finalState = await waitUntilApi(async () => {
      const projects = (await apiFetch(hub, '/api/v1/projects')).body?.data?.projects || [];
      const project = projects.find((item) => item.name === '记账本');
      if (!project) return null;
      const detail = (await apiFetch(hub, `/api/v1/projects/${encodeURIComponent(project.id)}`)).body?.data;
      const first = detail?.issues?.find((item) => item.title === '断网也能记账');
      const second = detail?.issues?.find((item) => item.title === '同步不重复');
      const agents = await listAgentsApi(hub);
      const leader = agents.find((agent) => agent.role === 'leader' && agent.name === '小周');
      const niuma = agents.find((agent) => agent.role === 'niuma' && agent.name === '阿牛');
      if (!first || !second || !leader || !niuma) return null;
      if (first.status !== 'accepted' || second.status !== 'in_progress') return null;
      if (first.ownerAgentId !== leader.id || second.ownerAgentId !== leader.id) return null;
      if (niuma.leaderId !== leader.id) return null;
      const issueDetail = (await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(first.id)}`)).body?.data;
      const task = issueDetail?.tasks?.find((item) => item.title === '实现断网记账和本地存储');
      if (!task || task.status !== 'done' || task.ownerAgentId !== niuma.id) return null;
      return { project, first, second, issueDetail, leader, niuma, task };
    }, { timeout: 45_000, message: 'P0 最终状态：issue1 accepted，issue2 in_progress 且负责人是小周，task done' });
    expect(finalState.leader.runtime).toBe('fake');
    expect(finalState.niuma.runtime).toBe('fake');
    expect(finalState.leader.status).not.toBe('error');
    expect(finalState.niuma.status).not.toBe('error');
    // The dispatch anchor names the real task id (the old task link card is
    // replaced by the automatic 【派工】 message).
    await expect(teamRoot).toContainText(finalState.task.id);

    // Script playback finished with no failed step (including terminal no_reply).
    await waitForFakeScriptLog(iso.state.nodeDataDir, (rows) => {
      const step = (agent, segment, tool) =>
        rows.some(
          (row) =>
            row.type === 'step' &&
            row.ok === true &&
            row.agent === agent &&
            row.segment === segment &&
            row.tool === tool,
        );
      return (
        step('CoS', 6, 'room_say') &&
        step('小周', 5, 'room_say') &&
        step('CoS', 7, 'no_reply') &&
        step('阿牛', 3, 'no_reply')
      );
    }, { timeout: 30_000, message: 'p0.yaml 全部演完（小周回应、CoS/阿牛 no_reply）' });
    assertNoFakeScriptFailures(iso.state.nodeDataDir);

    // ---- final UI verification on the observer via SPA navigation only ----
    // Team room: thread root + ordered replies (阿牛 asks, 小周 answers,
    // 阿牛 Handback approved by 小周).
    await expect(teamRoot.getByTestId('thread-summary')).toBeVisible({ timeout: 20_000 });
    await teamRoot.getByTestId('thread-summary').click();
    const threadPanel = observer.getByTestId('thread-panel');
    await expect(threadPanel).toBeVisible({ timeout: 10_000 });
    await expect(threadPanel.getByTestId('thread-root')).toContainText('【派工】实现断网记账和本地存储');
    const replyTexts = await threadPanel.locator('[data-testid="thread-reply"]').allInnerTexts();
    expect(replyTexts).toHaveLength(4);
    expectInOrder(replyTexts, [
      '确认一下：本地存储用 JSONL 文件按行追加可以吗？',
      '可以，就用 JSONL；每条带 id 和修改时间',
      '对照 Brief，断网记三笔、重启后三笔都在、离线提示都做到了',
      '通过。断网记账和重启恢复我都看过了',
    ]);
    const handbackCard = threadPanel.locator(
      '[data-testid="request-card"][data-request-kind="handback"]',
    );
    await expect(handbackCard).toHaveCount(1);
    await expect(handbackCard).toHaveAttribute('data-request-status', 'approved');
    await expect(handbackCard).toContainText('小周通过了');
    await expect(handbackCard).toContainText('task 已完成');
    const handbackDecision = threadPanel.locator('[data-testid="decision-card"]');
    await expect(handbackDecision).toHaveCount(1);
    await expect(handbackDecision).toHaveAttribute('data-approve', 'true');

    // Leader room: ordered messages, Final Rollup approved by CoS, second
    // issue assignment and 小周's acknowledgement.
    await observer.getByTestId('nav-leaders').click();
    await expect(observer).toHaveURL(/\/rooms$/);
    await leaderRoomRow(observer).click();
    await expect(observer.getByTestId('room-name')).toHaveText('小周', { timeout: 15_000 });
    await expect(roomMessage(observer, '收到，第二个 issue「同步不重复」我先写 Frame')).toBeVisible({ timeout: 20_000 });
    const leaderTexts = await roomMessages(observer).allInnerTexts();
    expectInOrder(leaderTexts, [
      '小周，先做这个 issue「断网也能记账」',
      '收到。我理解要做的是',
      '动手吧',
      '记账本第一个 issue「断网也能记账」做完了',
      '小周，接着做第二个 issue「同步不重复」',
      '收到，第二个 issue「同步不重复」我先写 Frame',
    ]);
    const rollupCard = observer.locator(
      '.room-body [data-testid="request-card"][data-request-kind="final_rollup"]',
    );
    await expect(rollupCard).toHaveCount(1);
    await expect(rollupCard).toHaveAttribute('data-request-status', 'approved');
    await expect(rollupCard).toHaveAttribute('data-approve', 'true');
    await expect(rollupCard).toContainText('CoS 通过了');

    // Project issue list final: 完成 / 进行中 owners 小周, task progress.
    await observer.getByTestId('nav-projects').click();
    await expect(observer).toHaveURL(/\/projects$/);
    const finalProjectRow = observer.locator('[data-testid="project-row"]').filter({ hasText: '记账本' }).first();
    await expect(finalProjectRow).toBeVisible({ timeout: 15_000 });
    await expect(finalProjectRow.getByTestId('project-row-counts')).toContainText('2 个 issue · 1 进行中 · 0 未处理 · 1 位 Leader');
    await finalProjectRow.click();
    await expect(observer).toHaveURL(new RegExp(`/projects/${projectId}/issues$`));
    await expect(observer.getByTestId('project-title')).toHaveText('记账本', { timeout: 15_000 });
    // The default list filter is 未完成: accepted issue1 is hidden, in_progress issue2 shows.
    await expect(issueRow(observer, '同步不重复')).toBeVisible({ timeout: 15_000 });
    await expect(issueRow(observer, '断网也能记账')).toHaveCount(0);
    await observer.getByTestId('issue-filter-status').selectOption('all');
    const finalIssue1 = issueRow(observer, '断网也能记账');
    const finalIssue2 = issueRow(observer, '同步不重复');
    await expect(finalIssue1).toBeVisible({ timeout: 15_000 });
    await expect(finalIssue2).toBeVisible({ timeout: 15_000 });
    await expect(finalIssue1.getByTestId('issue-row-status-label')).toHaveText('已完成');
    await expect(finalIssue1.getByTestId('issue-row-leader')).toHaveText('小周');
    await expect(finalIssue1.getByTestId('issue-row-tasks')).toHaveText('1/1');
    await expect(finalIssue2.getByTestId('issue-row-status-label')).toHaveText('进行中');
    await expect(finalIssue2.getByTestId('issue-row-leader')).toHaveText('小周');
    await expect(finalIssue2.getByTestId('issue-row-tasks')).toHaveText('0/0');

    // Issue 1 detail final: accepted, Frame + done task with Brief.
    await finalIssue1.click();
    await expect(observer.getByTestId('issue-detail')).toBeVisible({ timeout: 15_000 });
    await expect(observer.getByTestId('issue-title')).toHaveText('#1 断网也能记账');
    await expect(observer.getByTestId('issue-status')).toHaveText('已完成');
    await expect(observer.getByTestId('issue-owner')).toContainText('小周');
    await expect(observer.getByTestId('issue-owner')).toHaveAttribute('title', /Fake \(dev\/E2E\)/);
    await expect(observer.getByTestId('issue-goal')).toContainText('背景：用户在外面记账时经常没有网络');
    await expect(observer.getByTestId('issue-goal')).toContainText('想要的结果：断网时也能记三笔账');
    await expect(observer.getByTestId('issue-frame')).toContainText('Frame：断网也能记账');
    await expect(observer.getByTestId('issue-frame')).toContainText('怎样算完成');
    await expect(observer.getByTestId('issue-frame')).toContainText('飞行模式下记三笔账');
    await expect(observer.getByTestId('task-row')).toHaveCount(1);
    const taskRow = observer.getByTestId('task-row').first();
    await expect(taskRow).toHaveAttribute('data-anchor', 'task-1');
    await expect(taskRow.getByTestId('task-title')).toHaveText('实现断网记账和本地存储');
    await expect(taskRow.getByTestId('task-status')).toHaveText('完成');
    await expect(taskRow.getByTestId('task-owner')).toContainText('阿牛');
    await taskRow.getByTestId('task-toggle').click();
    const taskDetail = observer.getByTestId('task-detail');
    await expect(taskDetail).toBeVisible({ timeout: 10_000 });
    await expect(taskDetail.getByTestId('task-brief')).toContainText('Brief：实现断网记账和本地存储');
    await expect(taskDetail.getByTestId('task-brief')).toContainText('要什么结果');
    await expect(taskDetail.getByTestId('task-brief')).toContainText('只改哪里');
    await expect(taskDetail.getByTestId('task-brief')).toContainText('不能动什么');
    await expect(taskDetail.getByTestId('task-completion-criteria')).toContainText('断网记三笔账');
    await expect(taskDetail.getByTestId('task-dependencies-empty')).toHaveText('无');

    // Issue 2 detail final: 进行中 owned by 小周, no Frame/tasks yet.
    await observer.getByTestId('project-back').click();
    await expect(observer).toHaveURL(new RegExp(`/projects/${finalState.project.id}/issues$`));
    await expect(issueRow(observer, '同步不重复')).toBeVisible({ timeout: 15_000 });
    await issueRow(observer, '同步不重复').click();
    await expect(observer.getByTestId('issue-detail')).toBeVisible({ timeout: 15_000 });
    await expect(observer.getByTestId('issue-title')).toHaveText('#2 同步不重复');
    await expect(observer.getByTestId('issue-status')).toHaveText('进行中');
    await expect(observer.getByTestId('issue-owner')).toContainText('小周');
    await expect(observer.getByTestId('issue-goal')).toContainText('背景：断网期间记的账');
    await expect(observer.getByTestId('issue-frame-empty')).toHaveText('—');
    await expect(observer.getByTestId('issue-tasks-empty')).toBeVisible();

    expect(await observer.evaluate(() => window.__p0NoReload)).toBe('observer-f3');
    expect(observerDocs).toHaveLength(observerDocsStart);
    expect(pageErrors).toEqual([]);
  } finally {
    if (observer) await observer.close().catch(() => {});
    await iso.stop();
  }
});
