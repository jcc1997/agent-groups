import { test, expect } from '@playwright/test';
import {
  apiOK,
  createCoSApi,
  createIssueApi,
  createLeaderApi,
  createProjectApi,
  ensureOnboardingCompleted,
  hideCosChat,
  hubState,
  listAgentsApi,
  mcpTool,
  openApp,
  openShell,
  showCosChat,
  startIsolatedHub,
  uid,
} from '../helpers.mjs';

// #99 T3 — Dashboard (Boss/CoS) on the real hub + fake runtime. These specs read
// the same /api/v1/dashboard/* endpoints the page uses, so each assertion compares
// the DOM with the API instead of hard-coded counts (the shared hub's data
// depends on which earlier specs ran).
//
// Needs the dashboard backend (#203): until it lands, the endpoints 404 and the
// data-driven tests fail on purpose.

const MARKER = '__dashboardSpecMarker';

function unwrapList(data, ...keys) {
  if (Array.isArray(data)) return data;
  for (const key of keys) {
    if (Array.isArray(data?.[key])) return data[key];
  }
  return [];
}

async function dashboardLeaders(hub, query = '') {
  return unwrapList(await apiOK(hub, `/api/v1/dashboard/leaders${query}`), 'leaders', 'items');
}

async function dashboardPending(hub, query = '') {
  const data = await apiOK(hub, `/api/v1/dashboard/pending${query}`);
  return { items: unwrapList(data, 'items', 'requests'), total: data?.total ?? null };
}

/** Marks the window so a later check can prove the page was not reloaded. */
async function markWindow(page) {
  await page.evaluate((key) => {
    window[key] = 'alive';
  }, MARKER);
}

async function expectNoReload(page) {
  await expect.poll(() => page.evaluate((key) => window[key] ?? null, MARKER)).toBe('alive');
}

/** Opens the app at `/` and waits for the Dashboard shell (not for its data). */
async function openDashboard(page) {
  const hub = await openShell(page, { path: '/' });
  await expect(page.getByTestId('dashboard-page')).toBeVisible({ timeout: 25_000 });
  await expect(page.getByTestId('dash-status')).toBeVisible();
  return hub;
}

/** Waits until every section has finished its first load (data or its own error). */
async function waitForFirstLoad(page) {
  await expect(page.locator('[data-testid="dash-status"] .dash-stat__value').first()).toBeVisible({
    timeout: 20_000,
  });
}

test('登录后 / 直接进入 Dashboard，并出现在导航里', async ({ page }) => {
  await openDashboard(page);
  await expect(page).toHaveURL(/\/dashboard$/);
  await expect(page.getByTestId('nav-dashboard')).toBeVisible();
  await expect(page.getByTestId('dash-charts')).toBeVisible();
  await expect(page.getByTestId('dash-pending')).toBeVisible();
});

test('各区块数据与 dashboard 接口一致，Leader 面板只列 Leader', async ({ page }) => {
  const hub = hubState();
  await createLeaderApi(hub, { name: uid('E-dash 数据 Leader') });
  await openDashboard(page);
  await waitForFirstLoad(page);

  const summary = await apiOK(hub, '/api/v1/dashboard/summary');
  for (const key of ['working', 'idle', 'error', 'stalled']) {
    await expect(
      page.locator(`[data-testid="dash-status-${key}"] .dash-stat__value`),
    ).toHaveText(String(summary[key] ?? 0));
  }

  const leaders = await dashboardLeaders(hub);
  expect(leaders.length, 'seeded Leaders are listed').toBeGreaterThan(0);
  const leaderIds = new Set((await listAgentsApi(hub, '?role=leader')).map((agent) => agent.id));
  const rows = page.getByTestId('dash-leader-row');
  await expect(rows).toHaveCount(leaders.length);
  for (const row of await rows.all()) {
    const agentId = await row.getAttribute('data-agent-id');
    expect(leaderIds.has(agentId), `row ${agentId} is a Leader`).toBe(true);
  }

  // Charts draw from the series endpoint; the token chart shows its own start caption when set.
  await expect(page.getByTestId('dash-chart-issue')).toBeVisible();
  await expect(page.getByTestId('dash-chart-task')).toBeVisible();
  await expect(page.getByTestId('dash-chart-token')).toBeVisible();

  const pending = await dashboardPending(hub);
  await expect(page.getByTestId('dash-pending-row')).toHaveCount(pending.items.length);
});

test('项目筛选：选中项目后，项目维度的接口带 projectId，全局计数不变', async ({ page }) => {
  const hub = await openDashboard(page);
  await waitForFirstLoad(page);
  const project = await createProjectApi(hub, uid('E-dash 项目'));

  const leadersReq = page.waitForRequest(
    (req) => req.url().includes('/api/v1/dashboard/leaders') && req.url().includes(`projectId=${project.id}`),
  );
  const seriesReq = page.waitForRequest(
    (req) => req.url().includes('/api/v1/dashboard/series') && req.url().includes(`projectId=${project.id}`),
  );
  const summaryAfter = [];
  page.on('request', (req) => {
    if (req.url().includes('/api/v1/dashboard/summary')) summaryAfter.push(req.url());
  });

  await hideCosChat(page);
  await page.getByTestId('dash-project-select').click();
  await page.locator(`[role="option"][data-value="${project.id}"]`).click();
  await leadersReq;
  await seriesReq;
  await expect(page.getByTestId('dash-project-select')).toContainText(project.name);
  const scoped = await dashboardLeaders(hub, `?projectId=${project.id}`);
  await expect(page.getByTestId('dash-leader-row')).toHaveCount(scoped.length);
  // Agent status is global: picking a project must not re-request the summary with a project filter.
  expect(summaryAfter.filter((url) => url.includes('projectId='))).toEqual([]);
});

test('自动更新不闪骨架，也不清掉项目筛选', async ({ page }) => {
  const hub = hubState();
  const project = await createProjectApi(hub, uid('E-dash 筛选保持'));
  await openDashboard(page);
  await waitForFirstLoad(page);
  await hideCosChat(page);
  await page.getByTestId('dash-project-select').click();
  await page.locator(`[role="option"][data-value="${project.id}"]`).click();
  await expect(page.getByTestId('dash-project-select')).toContainText(project.name);

  // Count skeleton placeholders that appear from now on (the status skeleton is aria-hidden).
  await page.evaluate(() => {
    window.__dashSkeletonSeen = 0;
    new MutationObserver((records) => {
      for (const record of records) {
        for (const node of record.addedNodes) {
          if (node instanceof HTMLElement && node.matches?.('.dash-stats[aria-hidden="true"]')) window.__dashSkeletonSeen += 1;
        }
      }
    }).observe(document.body, { childList: true, subtree: true });
  });
  const before = await dashboardLeaders(hub);
  await createLeaderApi(hub, { name: uid('E-dash 自动 Leader') });
  await expect.poll(async () => (await dashboardLeaders(hub)).length).toBe(before.length + 1);
  await expect(page.getByTestId('dash-leader-row')).toHaveCount(before.length + 1, { timeout: 30_000 });
  expect(await page.evaluate(() => window.__dashSkeletonSeen)).toBe(0);
  await expect(page.getByTestId('dash-project-select')).toContainText(project.name);
});

test('待审批：多张 Final Rollup 合成一行，Proposal 按项目筛选出现，点击跳到消息', async ({ page }) => {
  const hub = hubState();
  // Request cards need the singleton CoS as recipient even when this spec runs alone.
  await ensureOnboardingCompleted(hub);
  const leader = await createLeaderApi(hub, { name: uid('E-dash 待审批 Leader') });
  const project = await createProjectApi(hub, uid('E-dash 待审批项目'));
  const first = await createIssueApi(hub, project.id, { title: uid('E-dash 待审批 A'), goal: 'g', frame: 'f', ownerAgentId: leader.agentId });
  const second = await createIssueApi(hub, project.id, { title: uid('E-dash 待审批 B'), goal: 'g', frame: 'f', ownerAgentId: leader.agentId });
  const rollupBody = uid('E-dash 合并验收');
  await mcpTool(hub, leader.token, 'room_say', {
    roomId: leader.roomId,
    messages: [{ kind: 'text', content: [{ type: 'request', kind: 'final_rollup', body: rollupBody, issueIds: [first.id, second.id] }] }],
  });
  const proposalTitle = uid('E-dash 提案');
  await mcpTool(hub, leader.token, 'room_say', {
    roomId: leader.roomId,
    messages: [{ kind: 'text', content: [{ type: 'request', kind: 'proposal', title: proposalTitle, background: 'bg', desiredResult: 'dr', body: 'pb' }] }],
  });

  await openDashboard(page);
  await waitForFirstLoad(page);
  const rollupRows = page.getByTestId('dash-pending-row').filter({ hasText: rollupBody });
  await expect(rollupRows).toHaveCount(1);
  await expect(rollupRows.getByTestId('dash-pending-target')).toContainText('#1');
  await expect(rollupRows.getByTestId('dash-pending-target')).toContainText('#2');

  await hideCosChat(page);
  await page.getByTestId('dash-project-select').click();
  await page.locator(`[role="option"][data-value="${project.id}"]`).click();
  await expect(page.getByTestId('dash-pending-row').filter({ hasText: proposalTitle })).toHaveCount(1);
  await expect(page.getByTestId('dash-pending-row').filter({ hasText: rollupBody })).toHaveCount(1);

  await rollupRows.click();
  await expect(page).toHaveURL(/\/rooms\/[^#]+#msg-/, { timeout: 15_000 });
});

test('页面开着时：新 Leader 与新请求卡自己出现，不整页刷新', async ({ page }) => {
  const hub = hubState();
  await ensureOnboardingCompleted(hub);
  await openDashboard(page);
  await waitForFirstLoad(page);
  await markWindow(page);
  const before = await dashboardLeaders(hub);
  const beforeCount = before.length;

  const leader = await createLeaderApi(hub, { name: uid('E-dash Leader') });
  await expect(
    page.locator(`[data-testid="dash-leader-row"][data-agent-id="${leader.agentId}"]`),
  ).toBeVisible({ timeout: 30_000 });
  await expect(page.getByTestId('dash-leader-row')).toHaveCount(beforeCount + 1);
  await expectNoReload(page);

  // A Final Rollup from that Leader is a pending approval; it should appear without a reload.
  const project = await createProjectApi(hub, uid('E-dash 验收项目'));
  const issue = await createIssueApi(hub, project.id, {
    title: uid('E-dash 验收 issue'),
    goal: 'g',
    frame: 'f',
    ownerAgentId: leader.agentId,
  });
  const body = uid('E-dash 需要验收');
  await mcpTool(hub, leader.token, 'room_say', {
    roomId: leader.roomId,
    messages: [{ kind: 'text', content: [{ type: 'request', kind: 'final_rollup', body, issueIds: [issue.id] }] }],
  });
  await expect(
    page.getByTestId('dash-pending-row').filter({ hasText: body }),
  ).toBeVisible({ timeout: 30_000 });
  await expectNoReload(page);
});

test('一个接口失败只让它自己的区块显示错误，其余区块照常', async ({ page }) => {
  // Route before navigating so the very first load sees the failure.
  await page.route('**/api/v1/dashboard/pending*', (route) =>
    route.fulfill({
      status: 500,
      contentType: 'application/json',
      body: JSON.stringify({ ok: false, error: { code: 'INTERNAL', message: 'pending 接口失败（e2e）' } }),
    }),
  );
  const hub = await openDashboard(page);
  await waitForFirstLoad(page);

  await expect(page.getByTestId('dash-error-pending')).toContainText('pending 接口失败（e2e）');
  await expect(page.getByTestId('dash-pending-empty')).toHaveCount(0);
  await expect(page.getByTestId('dash-pending-row')).toHaveCount(0);

  const summary = await apiOK(hub, '/api/v1/dashboard/summary');
  await expect(
    page.locator('[data-testid="dash-status-working"] .dash-stat__value'),
  ).toHaveText(String(summary.working ?? 0));
  await expect(page.getByTestId('dash-error-summary')).toHaveCount(0);
  await expect(page.getByTestId('dash-error-leaders')).toHaveCount(0);
  await expect(page.getByTestId('dash-error-series')).toHaveCount(0);
});

test('没有数据时：空态文字，不把 0 当作真实数据画出来', async ({ page }) => {
  await page.route('**/api/v1/dashboard/leaders*', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ ok: true, data: [] }) }),
  );
  await page.route('**/api/v1/dashboard/pending*', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ ok: true, data: { items: [], total: 0 } }),
    }),
  );
  await page.route('**/api/v1/dashboard/series*', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ ok: true, data: { range: '7d', granularitySeconds: 10800, points: [], tokenDataStart: null } }),
    }),
  );
  await openDashboard(page);
  await waitForFirstLoad(page);

  await expect(page.getByTestId('dash-leaders-empty')).toBeVisible();
  await expect(page.getByTestId('dash-pending-empty')).toBeVisible();
  await expect(page.getByTestId('dash-chart-token-empty')).toBeVisible();
  await expect(page.getByTestId('dash-chart-token-note')).toContainText('从第一次产生用量起开始记录');
});

test('Lead time 区块：自带 7d|30d|all，切范围只重取 lead-time；项目筛选也带上 projectId', async ({ page }) => {
  const hub = await openDashboard(page);
  await waitForFirstLoad(page);
  await expect(page.getByTestId('dash-leadtime')).toBeVisible();
  await expect(page.getByTestId('dash-leadtime-p50')).toBeVisible();
  await expect(page.getByTestId('dash-leadtime-trend')).toBeVisible();

  const seriesRequests = [];
  page.on('request', (req) => {
    if (req.url().includes('/api/v1/dashboard/series')) seriesRequests.push(req.url());
  });

  const rangeReq = page.waitForRequest(
    (req) => req.url().includes('/api/v1/metrics/lead-time') && req.url().includes('range=7d'),
  );
  await page.getByTestId('dash-leadtime-range-7d').click();
  await rangeReq;
  await expect(page.getByTestId('dash-leadtime-range-7d')).toHaveClass(/is-active/);
  // The charts range (24h|7d|30d|all) is independent: switching lead-time alone must not refetch series.
  expect(seriesRequests).toEqual([]);

  const project = await createProjectApi(hub, uid('E-dash LT 项目'));
  const scopedReq = page.waitForRequest(
    (req) => req.url().includes('/api/v1/metrics/lead-time') && req.url().includes(`projectId=${project.id}`),
  );
  await hideCosChat(page);
  await page.getByTestId('dash-project-select').click();
  await page.locator(`[role="option"][data-value="${project.id}"]`).click();
  await scopedReq;
  await expect(page.getByTestId('dash-leadtime-range-7d')).toHaveClass(/is-active/);
});

test('Lead time 空数据显示空态，接口失败只影响本区块', async ({ page }) => {
  await page.route('**/api/v1/metrics/lead-time*', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        ok: true,
        data: {
          range: '30d',
          bucket: 'day',
          leadTime: { count: 0, buckets: [] },
          stages: { queue: {}, deliver: {} },
          approvals: { pendingTop: [] },
          taskCycle: {},
          slowest: [],
          basis: {
            issuesTotal: 0,
            acceptedWithClosedAt: 0,
            missingStages: 0,
            requestsDecided: 0,
            tasksTotal: 0,
            tasksWithDoneAt: 0,
          },
        },
      }),
    }),
  );
  await openDashboard(page);
  await waitForFirstLoad(page);
  await expect(page.getByTestId('dash-leadtime-empty')).toContainText('样本 0');
  await expect(page.getByTestId('dash-leadtime-trend-empty')).toBeVisible();

  await page.unroute('**/api/v1/metrics/lead-time*');
  await page.route('**/api/v1/metrics/lead-time*', (route) =>
    route.fulfill({
      status: 500,
      contentType: 'application/json',
      body: JSON.stringify({ ok: false, error: { code: 'INTERNAL', message: 'lead-time 接口失败（e2e）' } }),
    }),
  );
  await page.getByTestId('dash-refresh').click();
  await expect(page.getByTestId('dash-error-leadtime')).toContainText('lead-time 接口失败（e2e）');
  // Other sections keep working.
  await expect(page.getByTestId('dash-chart-issue')).toBeVisible();
  await expect(page.getByTestId('dash-error-series')).toHaveCount(0);
});

const DASHBOARD_PATHS = [
  '/api/v1/dashboard/summary',
  '/api/v1/dashboard/leaders',
  '/api/v1/dashboard/series',
  '/api/v1/dashboard/pending',
];

test('dashboard 接口：没有 token 返回 401，Leader 的 token 返回 403', async () => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E-dash 权限 Leader') });
  for (const pathName of DASHBOARD_PATHS) {
    const anonymous = await fetch(`${hub.baseURL}${pathName}`);
    expect(anonymous.status, `${pathName} without a token`).toBe(401);
    const asLeader = await fetch(`${hub.baseURL}${pathName}`, {
      headers: { Authorization: `Bearer ${leader.token}` },
    });
    expect(asLeader.status, `${pathName} with a Leader token`).toBe(403);
  }
});

test('Leader 的 token 打开 /dashboard 看不到 Dashboard 内容', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E-dash 页面权限 Leader') });
  // Open the app as the Leader would: with the Leader's token instead of the Boss token.
  await openApp(page, { hub: { ...hub, token: leader.token }, path: '/dashboard' });
  await expect(page.getByTestId('dashboard-page')).toHaveCount(0);
  await expect(page.getByTestId('dash-status')).toHaveCount(0);
  await expect(page.getByTestId('nav-dashboard')).toHaveCount(0);
});

test('待审批与 CoS 工具 pending_requests 条目一致', async () => {
  // Own isolated hub: the CoS token is only returned when the CoS is created in this run.
  const iso = await startIsolatedHub({
    env: { AG_E2E_FAKE_RUNTIME: '1' },
  });
  try {
    const hub = iso.hub;
    const cos = await createCoSApi(hub, { runtime: 'fake', name: 'E2E CoS' });
    expect(cos.token, 'CoS token from this run').toBeTruthy();
    const leader = await createLeaderApi(hub, { name: uid('E-dash 一致 Leader') });
    const project = await createProjectApi(hub, uid('E-dash 一致项目'));
    const issue = await createIssueApi(hub, project.id, {
      title: uid('E-dash 一致 issue'),
      goal: 'g',
      frame: 'f',
      ownerAgentId: leader.agentId,
    });
    await mcpTool(hub, leader.token, 'room_say', {
      roomId: leader.roomId,
      messages: [{ kind: 'text', content: [{ type: 'request', kind: 'final_rollup', body: uid('E-dash 一致'), issueIds: [issue.id] }] }],
    });

    const page = await dashboardPending(hub);
    expect(page.items.length).toBeGreaterThan(0);
    const tool = await mcpTool(hub, cos.token, 'pending_requests', {});
    const toolItems = unwrapList(tool, 'items', 'requests', 'pending');
    const ids = (list) => list.map((item) => item.requestMessageId || item.messageId || item.id).sort();
    expect(ids(page.items)).toEqual(ids(toolItems));
    if (page.total !== null && tool?.total !== undefined) expect(page.total).toBe(tool.total);
  } finally {
    await iso.stop();
  }
});

// #134 — the Dashboard project filter and the CoS Chat project switcher both
// remember the last choice in localStorage across a reload.
test('项目筛选：刷新后恢复上次选择的项目（切回全部项目也被记住）', async ({ page }) => {
  const hub = await openDashboard(page);
  await waitForFirstLoad(page);
  const project = await createProjectApi(hub, uid('E-dash 记住项目'));

  await hideCosChat(page);
  await page.getByTestId('dash-project-select').click();
  await page.locator(`[role="option"][data-value="${project.id}"]`).click();
  await expect(page.getByTestId('dash-project-select')).toContainText(project.name);
  await expect.poll(() => page.evaluate(() => localStorage.getItem('ag.dashboard.projectId'))).toBe(project.id);

  const leadersReq = page.waitForRequest(
    (req) => req.url().includes('/api/v1/dashboard/leaders') && req.url().includes(`projectId=${project.id}`),
  );
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('dashboard-page')).toBeVisible({ timeout: 25_000 });
  await leadersReq;
  await expect(page.getByTestId('dash-project-select')).toContainText(project.name);

  // 切回「全部项目」也是一个选择：空串落盘，刷新后不再回到项目过滤。
  await hideCosChat(page);
  await page.getByTestId('dash-project-select').click();
  await page.locator('[role="option"][data-value=""]').click();
  await expect(page.getByTestId('dash-project-select')).toContainText('全部项目');
  await expect.poll(() => page.evaluate(() => localStorage.getItem('ag.dashboard.projectId'))).toBe('');
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('dashboard-page')).toBeVisible({ timeout: 25_000 });
  await expect(page.getByTestId('dash-project-select')).toContainText('全部项目');
});

test('CoS 对话项目选择：刷新后恢复上次选择', async ({ page }) => {
  const hub = await openDashboard(page);
  await waitForFirstLoad(page);
  const project = await createProjectApi(hub, uid('E-dash CoS 项目'));

  await showCosChat(page);
  await page.getByTestId('cos-chat-project-select').selectOption(project.id);
  await expect.poll(() => page.evaluate(() => localStorage.getItem('ag.cosChat.projectId'))).toBe(project.id);

  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('dashboard-page')).toBeVisible({ timeout: 25_000 });
  await showCosChat(page);
  await expect(page.getByTestId('cos-chat-project-select')).toHaveValue(project.id);
});
