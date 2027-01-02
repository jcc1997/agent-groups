import { test, expect } from '@playwright/test';
import {
  apiFetch,
  assertNoFakeScriptFailures,
  createCoSApi,
  createIssueApi,
  createLeaderApi,
  createProjectApi,
  mcpCall,
  mcpTool,
  openApp,
  startIsolatedHub,
  uid,
} from '../helpers.mjs';

// Issue 12 T6 — PRD 7.3 P1 F22「旧的都不在了」.
//
// From a pristine Hub this spec:
// 1. lists every MCP tool as CoS, Leader and Niuma (`tools/list`) and checks
//    that the seven removed meeting/acceptance tools are gone;
// 2. checks the removed old HTTP endpoints are gone (404 for GET, 404/405 for POST);
// 3. walks every current page in the real browser and asserts there is no
//    entry for Secretary, meetings, the acceptance page or legacy approval
//    cards anywhere (test ids, sidebar, links, buttons);
// 4. opens the old addresses and asserts each one stays on its address and
//    renders the not-found page with「没有这一页」.

const LEGACY_TOOL_NAMES = [
  'meeting_request',
  'meeting_confirm',
  'meeting_create',
  'meeting_close',
  'acceptance_submit',
  'acceptance_withdraw',
  'acceptance_supersede',
];

const LEGACY_TESTIDS = [
  'acceptances-page',
  'acceptance-queue',
  'acceptance-queue-item',
  'acceptance-queue-refresh',
  'meetings-page',
  'meetings-loading',
  'meeting-row',
  'meeting-request-row',
  'meeting-section-pending',
  'meeting-section-open',
  'approval-card',
  'secretary-row',
];

const LEGACY_ENTRY_LABELS = [
  'Secretary',
  '秘书',
  '会议',
  '验收',
  '验收页',
  '审批卡',
  '新建会议',
  '发起会议',
  '提交验收',
];

// Old addresses from the router contract (removed pages / renamed URLs).
const OLD_ADDRESSES = [
  '/leaders',
  '/leaders/leader-a/direct',
  '/leaders/leader-a/acceptance',
  '/leaders/leader-a/config',
  '/acceptances',
  '/cos',
  '/meetings',
  '/meetings/m-1',
  '/meetings/m-1/chat',
  '/rooms/acceptance/room-a',
  '/rooms/meeting/m-1',
  '/projects/proj-1',
  '/projects/proj-1/board/iss-1',
];
// The router unit test also lists '/projects/proj-1/knowledge/docs%2Fguide.md'.
// A direct browser GET of that address ends in a `.md` filename, so the Hub's
// static asset guard answers 404 before the SPA boots; it is verified at the
// router layer, not as a browser old-address page.

function normalizeText(value) {
  return (value || '').replace(/\s+/g, ' ').trim();
}

async function assertNoLegacyEntries(page, where) {
  await expect(page.getByTestId('app-shell'), `${where}: app shell`).toBeVisible({ timeout: 20_000 });

  for (const id of LEGACY_TESTIDS) {
    expect(
      await page.locator(`[data-testid="${id}"]`).count(),
      `${where}: legacy [data-testid="${id}"]`,
    ).toBe(0);
  }

  // Sidebar has exactly the current sections (dashboard added by #99).
  const navIds = await page
    .locator('.global-nav [data-testid^="nav-"]')
    .evaluateAll((els) => els.map((el) => el.getAttribute('data-testid')).sort());
  expect(navIds, `${where}: sidebar entries`).toEqual(['nav-dashboard', 'nav-leaders', 'nav-projects', 'nav-settings']);
  expect(normalizeText(await page.locator('.global-nav').innerText()), `${where}: sidebar labels`).not.toMatch(
    /Secretary|秘书|会议|验收/i,
  );

  // No link or button leads to / is a removed entry.
  const entries = await page.locator('a, button, [role="button"], [role="tab"]').evaluateAll((els) =>
    els.map((el) => ({
      text: (el.innerText || el.getAttribute('aria-label') || '').replace(/\s+/g, ' ').trim(),
      href: el.getAttribute('href') || '',
    })),
  );
  for (const entry of entries) {
    expect(entry.href, `${where}: legacy link ${entry.href}`).not.toMatch(
      /^\/(?:leaders|meetings|acceptances|cos|secretary)(?:\/|$|[?#])/i,
    );
    expect(LEGACY_ENTRY_LABELS.includes(entry.text), `${where}: legacy entry "${entry.text}"`).toBe(false);
  }

  // Secretary was renamed to CoS everywhere.
  const bodyText = await page.evaluate(() => document.body.innerText);
  expect(bodyText, `${where}: Secretary visible`).not.toMatch(/Secretary/);
}

test('P1 F22 legacy is gone: every page, all role tool lists and old addresses show no legacy entries', async ({ page }) => {
  test.setTimeout(180_000);
  const iso = await startIsolatedHub({
    env: { AG_E2E_FAKE_RUNTIME: '1' },
  });
  const hub = iso.hub;
  const nodeDataDir = iso.state.nodeDataDir;
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  try {
    // Clean Hub base: CoS, one Leader, one Niuma, one project and one issue.
    const cos = await createCoSApi(hub, { runtime: 'fake', name: '阿智' });
    const leader = await createLeaderApi(hub, { name: '小周', slug: 'xiaozhou', runtime: 'fake' });
    const spawned = await mcpTool(hub, leader.token, 'worker_spawn', {
      name: '阿牛',
      prompt: 'F22 旧入口检查用的 Niuma。',
    });
    const niuma = { agentId: spawned.agent?.id, token: spawned.token, roomId: spawned.roomId };
    expect(cos.token, 'CoS token').toBeTruthy();
    expect(leader.token, 'Leader token').toBeTruthy();
    expect(niuma.token, 'Niuma token').toBeTruthy();

    // Finish first-run onboarding through the real boss API so the app opens
    // on its normal pages instead of the setup flow.
    const patched = await apiFetch(hub, '/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify({ onboarding: { completed: true } }),
    });
    expect(patched.status, `PATCH settings: ${JSON.stringify(patched.body)}`).toBe(200);
    await expect
      .poll(async () => (await apiFetch(hub, '/api/v1/meta')).body?.data?.onboardingCompleted, {
        timeout: 10_000,
      })
      .toBe(true);

    // ---- 1. all MCP tools per role: no legacy meeting/acceptance tools ----
    const roles = [
      ['cos', cos.token],
      ['leader', leader.token],
      ['niuma', niuma.token],
    ];
    const namesByRole = {};
    for (const [role, token] of roles) {
      const who = await mcpTool(hub, token, 'whoami', {});
      expect(who.role, `${role} whoami role`).toBe(role);

      const rpc = await mcpCall(hub, token, 'tools/list', {});
      expect(rpc.error, `${role} tools/list error`).toBeUndefined();
      const tools = rpc.result?.tools;
      expect(Array.isArray(tools), `${role} tools/list tools`).toBe(true);
      const names = tools.map((tool) => tool.name);
      expect(names.length, `${role} tool count`).toBe(93);
      expect(new Set(names).size, `${role} tool names unique`).toBe(names.length);

      for (const legacy of LEGACY_TOOL_NAMES) {
        expect(names, `${role} tools/list contains ${legacy}`).not.toContain(legacy);
      }
      expect(
        names.filter((name) => /^(?:meeting|acceptance)(?:_|$)|secretary/i.test(name)),
        `${role} legacy tool names`,
      ).toEqual([]);
      for (const current of ['whoami', 'room_say', 'page_router', 'issue_create', 'board_edit', 'work_overview', 'hub_search', 'lead_time', 'patrol_status', 'patrol_run_start', 'patrol_run_end']) {
        expect(names, `${role} tools/list missing ${current}`).toContain(current);
      }
      namesByRole[role] = [...names].sort();
    }
    expect(namesByRole.leader).toEqual(namesByRole.cos);
    expect(namesByRole.niuma).toEqual(namesByRole.cos);

    // ---- 2. removed old HTTP endpoints are gone (404) ----
    const oldEndpoints = [
      ['GET', '/api/v1/meetings'],
      ['POST', '/api/v1/meetings'],
      ['GET', '/api/v1/meetings/m-1'],
      ['POST', '/api/v1/meetings/m-1/confirm'],
      ['POST', '/api/v1/meetings/m-1/close'],
      ['GET', '/api/v1/acceptances'],
      ['GET', '/api/v1/acceptances/a-1/audits'],
      ['POST', '/api/v1/acceptances/a-1/approve'],
      ['POST', '/api/v1/acceptances/a-1/reject'],
      ['POST', '/api/v1/acceptances/a-1/supersede'],
    ];
    for (const [method, oldPath] of oldEndpoints) {
      const res = await apiFetch(hub, oldPath, {
        method,
        ...(method === 'POST' ? { body: '{}' } : {}),
      });
      // Unknown GET fall through to the SPA/API guard (404); unknown POST hits
      // the GET/HEAD-only static catch-all (405). Neither old endpoint exists.
      expect([404, 405], `${method} ${oldPath} = ${res.status}`).toContain(res.status);
    }

    // ---- 3. walk every current page in the real browser ----
    const project = await createProjectApi(hub, uid('F22 项目'));
    const issue = await createIssueApi(hub, project.id, {
      title: uid('F22 issue'),
      goal: '检查页面上的旧入口',
      ownerAgentId: leader.agentId,
    });

    await openApp(page, { hub, path: '/rooms' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });

    const pages = [
      { path: '/rooms', ready: 'leader-index' },
      { path: `/rooms/${encodeURIComponent(leader.roomId)}`, ready: 'room-name' },
      { path: `/agents/${encodeURIComponent(leader.agentId)}`, ready: 'leader-config-panel' },
      { path: '/projects', ready: 'projects-page' },
      { path: `/projects/${encodeURIComponent(project.id)}/issues`, ready: 'project-page' },
      { path: `/projects/${encodeURIComponent(project.id)}/issues/${encodeURIComponent(issue.id)}`, ready: 'issue-detail' },
      { path: `/projects/${encodeURIComponent(project.id)}/playbook`, ready: 'project-page' },
      { path: `/projects/${encodeURIComponent(project.id)}/docs`, ready: 'knowledge-page' },
      { path: `/projects/${encodeURIComponent(project.id)}/settings`, ready: 'project-settings-readonly' },
      { path: '/settings', ready: 'settings-panel' },
      { path: '/settings/cos', ready: 'settings-panel', section: 'cos' },
      { path: '/settings/nodes', ready: 'settings-panel', section: 'nodes' },
      { path: '/settings/prompts', ready: 'settings-panel', section: 'prompts' },
      { path: '/settings/skills', ready: 'settings-panel', section: 'skills' },
      { path: '/settings/appearance', ready: 'settings-panel', section: 'appearance' },
      { path: '/settings/notifications', ready: 'settings-panel', section: 'notifications' },
      { path: '/settings/data', ready: 'settings-panel', section: 'data' },
    ];

    for (const entry of pages) {
      await page.goto(`${hub.baseURL}${entry.path}`, { waitUntil: 'domcontentloaded' });
      await expect(page.getByTestId(entry.ready), `${entry.path}: ready ${entry.ready}`).toBeVisible({
        timeout: 20_000,
      });
      expect(new URL(page.url()).pathname, `${entry.path}: stays on page`).toBe(entry.path);
      await expect(page.getByTestId('not-found-page'), `${entry.path}: not the not-found page`).toHaveCount(0);
      if (entry.section) {
        await expect(
          page.getByTestId(`settings-link-${entry.section}`),
          `${entry.path}: active settings section`,
        ).toHaveAttribute('aria-current', 'true', { timeout: 10_000 });
      }
      await assertNoLegacyEntries(page, entry.path);
    }

    // ---- 4. old addresses explain「没有这一页」----
    for (const addr of OLD_ADDRESSES) {
      await page.goto(`${hub.baseURL}${addr}`, { waitUntil: 'domcontentloaded' });
      const notFound = page.getByTestId('not-found-page');
      await expect(notFound, `${addr}: not-found page`).toBeVisible({ timeout: 20_000 });
      await expect(notFound).toContainText('没有这一页');
      expect(new URL(page.url()).pathname, `${addr}: address kept`).toBe(new URL(`${hub.baseURL}${addr}`).pathname);
      await assertNoLegacyEntries(page, `old ${addr}`);
    }

    assertNoFakeScriptFailures(nodeDataDir);
    expect(pageErrors).toEqual([]);
  } finally {
    await iso.stop();
  }
});
