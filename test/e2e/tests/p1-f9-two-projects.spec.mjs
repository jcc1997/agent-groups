import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  assertNoFakeScriptFailures,
  createCoSApi,
  createLeaderApi,
  hideCosChat,
  listAgentsApi,
  mcpTool,
  openApp,
  startIsolatedHub,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 12 T3 — PRD 7.3 P1 F9「两个项目同时走」.
//
// From a pristine Hub: the fake script (`test/e2e/scripts/p1-f9-two-projects.yaml`)
// prepares two projects with different locations, different Playbooks and
// different Tracks, assigns one issue from each project to the same Leader 小周,
// then acts out the whole flow: 小周 writes Frame A + dispatches task A, then
// Frame B + task B; each task goes Handback → 小周 approve → Final Rollup → CoS
// approve. The spec then re-reads every issue and task through the real MCP
// `issue_read` / `task_read` tools and checks each one carries its own project's
// location and Playbook (never the other project's), and clicks through both
// projects in the real UI.

const here = path.dirname(fileURLToPath(import.meta.url));
const scriptPath = path.resolve(here, '../scripts/p1-f9-two-projects.yaml');

const ALPHA = {
  name: '阿尔法',
  repoUrl: 'git@example.com:team/alpha.git',
  branch: 'main',
  marker: 'ALPHA-PLAYBOOK-MARKER',
  otherMarker: 'BETA-PLAYBOOK-MARKER',
  track: '阿尔法后端',
  otherTrack: '贝塔前端',
  issueTitle: '阿尔法登录',
  taskTitle: '实现阿尔法登录',
  frameText: 'Frame：阿尔法登录',
  briefText: 'Brief：实现阿尔法登录',
  otherProject: '贝塔',
};

const BETA = {
  name: '贝塔',
  repoUrl: 'git@example.com:team/beta.git',
  branch: 'release-2',
  marker: 'BETA-PLAYBOOK-MARKER',
  otherMarker: 'ALPHA-PLAYBOOK-MARKER',
  track: '贝塔前端',
  otherTrack: '阿尔法后端',
  issueTitle: '贝塔报表',
  taskTitle: '实现贝塔报表',
  frameText: 'Frame：贝塔报表',
  briefText: 'Brief：实现贝塔报表',
  otherProject: '阿尔法',
};

function projectRow(page, name) {
  return page.locator('[data-testid="project-row"]').filter({ hasText: name }).first();
}

function issueRow(page, title) {
  return page.getByTestId('issue-row').filter({ hasText: title }).first();
}

/** Unwraps the node-local tmp envelope for tool results above the 1KB inline cap. */
function fullToolData(data) {
  if (data?.truncated === true && data.tmpDir && data.file) {
    return JSON.parse(fs.readFileSync(path.join(data.tmpDir, data.file), 'utf8'));
  }
  return data;
}

test('P1 F9 two projects at once: same Leader, each issue/task read returns its own project location and Playbook', async ({ page }) => {
  test.setTimeout(150_000);
  const iso = await startIsolatedHub({
    env: {
      AG_E2E_FAKE_RUNTIME: '1',
      AG_FAKE_SCRIPT: scriptPath,
      AG_FAKE_SCRIPT_SPEED: '2',
    },
  });
  const hub = iso.hub;
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  try {
    // Clean Hub base: CoS + the single shared Leader 小周. Completing onboarding
    // triggers the onboarding kickoff that wakes CoS segment 1.
    await createCoSApi(hub, { runtime: 'fake', name: '阿智' });
    const leader = await createLeaderApi(hub, { name: '小周', slug: 'xiaozhou', runtime: 'fake' });
    const patched = await apiFetch(hub, '/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify({ onboarding: { completed: true } }),
    });
    expect(patched.status, `PATCH settings: ${JSON.stringify(patched.body)}`).toBe(200);

    // Both issues must reach accepted via their own Handback + Final Rollup.
    const finalState = await waitUntilApi(async () => {
      const projectsRes = await apiFetch(hub, '/api/v1/projects');
      const projects = projectsRes.body?.data?.projects || [];
      const alpha = projects.find((item) => item.name === ALPHA.name);
      const beta = projects.find((item) => item.name === BETA.name);
      if (!alpha || !beta) return null;
      const alphaDetail = (await apiFetch(hub, `/api/v1/projects/${encodeURIComponent(alpha.id)}`)).body?.data;
      const betaDetail = (await apiFetch(hub, `/api/v1/projects/${encodeURIComponent(beta.id)}`)).body?.data;
      const issueA = alphaDetail?.issues?.find((item) => item.title === ALPHA.issueTitle);
      const issueB = betaDetail?.issues?.find((item) => item.title === BETA.issueTitle);
      if (!issueA || !issueB) return null;
      if (issueA.status !== 'accepted' || issueB.status !== 'accepted') return null;
      if (issueA.ownerAgentId !== leader.agentId || issueB.ownerAgentId !== leader.agentId) return null;
      const issueADetail = (await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(issueA.id)}`)).body?.data;
      const issueBDetail = (await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(issueB.id)}`)).body?.data;
      const taskA = issueADetail?.tasks?.find((item) => item.title === ALPHA.taskTitle);
      const taskB = issueBDetail?.tasks?.find((item) => item.title === BETA.taskTitle);
      if (!taskA || !taskB) return null;
      if (taskA.status !== 'done' || taskB.status !== 'done') return null;
      const agents = await listAgentsApi(hub);
      const niuma = agents.find((item) => item.role === 'niuma' && item.name === '阿牛');
      if (!niuma || niuma.leaderId !== leader.agentId) return null;
      if (taskA.ownerAgentId !== niuma.id || taskB.ownerAgentId !== niuma.id) return null;
      return { alpha, beta, issueA, issueB, taskA, taskB, niuma };
    }, {
      timeout: 60_000,
      message: 'F9 final state: 两个项目的 issue 都完成（accepted），各有一个由阿牛负责且已 done 的 task',
    });

    // The scripted flow finished every segment with no failed step.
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
        step('CoS', 1, 'room_say') &&
        step('小周', 2, 'room_say') &&
        step('CoS', 2, 'room_say') &&
        step('小周', 4, 'room_say') &&
        step('CoS', 3, 'room_say') &&
        step('小周', 5, 'room_say') &&
        step('CoS', 4, 'no_reply') &&
        step('阿牛', 4, 'no_reply')
      );
    }, { timeout: 30_000, message: 'p1-f9-two-projects.yaml 全部演完' });
    assertNoFakeScriptFailures(iso.state.nodeDataDir);

    // ---- issue_read / task_read through the real MCP tools ----
    // Read both projects' issues as the shared Leader: each result must carry
    // its own project's location, Playbook and Tracks, never the other one's.
    for (const [expectation, issue, task] of [
      [ALPHA, finalState.issueA, finalState.taskA],
      [BETA, finalState.issueB, finalState.taskB],
    ]) {
      const issueRead = fullToolData(await mcpTool(hub, leader.token, 'issue_read', { issueId: issue.id }));
      expect(issueRead.issue.id, `issue_read ${expectation.name} issue id`).toBe(issue.id);
      expect(issueRead.issue.title).toBe(expectation.issueTitle);
      expect(issueRead.issue.status).toBe('accepted');
      expect(issueRead.project.id, `issue_read ${expectation.name} project id`).toBe(issue.projectId);
      expect(issueRead.project.name).toBe(expectation.name);
      expect(issueRead.project.repoUrl).toBe(expectation.repoUrl);
      expect(issueRead.project.defaultBranch).toBe(expectation.branch);
      expect(issueRead.playbook, `issue_read ${expectation.name} playbook`).toContain(expectation.marker);
      expect(issueRead.playbook).not.toContain(expectation.otherMarker);
      expect(issueRead.tracks, `issue_read ${expectation.name} tracks`).toContain(expectation.track);
      expect(issueRead.tracks).not.toContain(expectation.otherTrack);
      expect(issueRead.tasks.map((item) => item.title)).toContain(expectation.taskTitle);

      // task_read omits the inline Playbook by default (playbookInfo only);
      // ask for it explicitly to verify it carries this task's own project.
      const taskRead = fullToolData(await mcpTool(hub, leader.token, 'task_read', { taskId: task.id, includePlaybook: true }));
      expect(taskRead.id, `task_read ${expectation.name} task id`).toBe(task.id);
      expect(taskRead.issueId).toBe(issue.id);
      expect(taskRead.title).toBe(expectation.taskTitle);
      expect(taskRead.project.id, `task_read ${expectation.name} project id`).toBe(issue.projectId);
      expect(taskRead.project.name).toBe(expectation.name);
      expect(taskRead.project.repoUrl).toBe(expectation.repoUrl);
      expect(taskRead.project.defaultBranch).toBe(expectation.branch);
      expect(taskRead.playbook, `task_read ${expectation.name} playbook`).toContain(expectation.marker);
      expect(taskRead.playbook).not.toContain(expectation.otherMarker);
      expect(taskRead.issue.id).toBe(issue.id);
      expect(taskRead.issue.title).toBe(expectation.issueTitle);
    }

    // ---- real UI: both projects show their own location, Playbook, issue and task ----
    await openApp(page, { hub });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    // Collapse the floating CoS Chat so it cannot cover project rows.
    const cosChat = page.getByTestId('cos-chat');
    await hideCosChat(page);
    await page.getByTestId('nav-projects').click();
    await expect(page).toHaveURL(/\/projects$/);
    await expect(page.getByTestId('projects-page')).toBeVisible({ timeout: 20_000 });
    await expect(projectRow(page, ALPHA.name)).toBeVisible({ timeout: 15_000 });
    await expect(projectRow(page, BETA.name)).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('project-row')).toHaveCount(2);

    for (const [expectation, project, issue, task] of [
      [ALPHA, finalState.alpha, finalState.issueA, finalState.taskA],
      [BETA, finalState.beta, finalState.issueB, finalState.taskB],
    ]) {
      if (!new URL(page.url()).pathname.endsWith('/projects')) {
        await page.getByTestId('nav-projects').click();
        await expect(page).toHaveURL(/\/projects$/);
      }
      await projectRow(page, expectation.name).click();
      await expect(page).toHaveURL(new RegExp(`/projects/${project.id}/issues$`));
      await expect(page.getByTestId('project-title')).toHaveText(expectation.name, { timeout: 15_000 });
      await expect(page.getByTestId('project-location')).toHaveCount(0);
      await expect(page.getByTestId('project-issue-list')).toBeVisible();
      await expect(
        page.locator('[data-testid="project-back"], [data-testid="project-back-to-list"]'),
      ).toHaveCount(1);
      // Feedback 172/208: back arrow with the destination caption underneath
      // (one clickable column) + title to its right; no create button.
      const listBack = page.getByTestId('project-back-to-list');
      await expect(listBack).toBeVisible();
      const listCaption = page.getByTestId('project-back-caption');
      await expect(listCaption).toHaveText('项目列表');
      const listBackBox = await listBack.boundingBox();
      const listCaptionBox = await listCaption.boundingBox();
      const projectPageBox = await page.getByTestId('project-page').boundingBox();
      expect(listBackBox?.height ?? 0).toBeGreaterThanOrEqual(40);
      expect(listBackBox?.x ?? 0).toBeLessThan(
        (projectPageBox?.x ?? 0) + (projectPageBox?.width ?? 0) / 2,
      );
      // 208: caption sits inside the back button below the arrow.
      expect(listCaptionBox?.x ?? 0).toBeGreaterThanOrEqual(listBackBox?.x ?? 0);
      expect((listCaptionBox?.x ?? 0) + (listCaptionBox?.width ?? 0)).toBeLessThanOrEqual(
        (listBackBox?.x ?? 0) + (listBackBox?.width ?? 0) + 1,
      );
      expect(listCaptionBox?.y ?? 0).toBeGreaterThanOrEqual((listBackBox?.y ?? 0) + 10);
      await expect(page.getByTestId('projects-create')).toHaveCount(0);
      await expect(page.getByTestId('project-menu')).toBeVisible();

      // Playbook card: this project's markers/tracks only.
      await page.getByTestId('project-tab-playbook').click();
      await expect(page).toHaveURL(new RegExp(`/projects/${project.id}/playbook$`));
      await expect(page.getByTestId('project-locator')).toHaveText(`${expectation.name} - Playbook`);
      await expect(
        page.locator('[data-testid="project-back"], [data-testid="project-back-to-list"]'),
      ).toHaveCount(1);
      const playbookBody = page.getByTestId('playbook-body');
      await expect(playbookBody).toContainText(expectation.marker, { timeout: 15_000 });
      await expect(playbookBody).toContainText(expectation.track);
      await expect(playbookBody).not.toContainText(expectation.otherMarker);
      await expect(playbookBody).not.toContainText(expectation.otherTrack);

      // Back to project home, then open the issue detail: completed issue with
      // the right Frame and task. 186: clicking the caption text goes back too.
      await page.getByTestId('project-back-caption').click();
      await expect(page).toHaveURL(new RegExp(`/projects/${project.id}/issues$`));
      // Accepted issues are hidden by the default 未完成 filter.
      await page.getByTestId('issue-filter-status').selectOption('all');
      const row = issueRow(page, expectation.issueTitle);
      await expect(row).toBeVisible({ timeout: 15_000 });
      await expect(row.getByTestId('issue-row-status-label')).toHaveText('已完成');
      await expect(row.getByTestId('issue-row-tasks')).toHaveText('1/1');
      // Feedback 115: columns stay in header order with fixed widths and the
      // spare width on the title.
      const columns = await page.evaluate(() => {
        const head = document.querySelector('[data-testid="issue-list-head"]');
        const headerCells = head ? [...head.children] : [];
        const r1 = (value) => Math.round(value * 10) / 10;
        const rows = [...document.querySelectorAll('[data-testid="issue-row"]')].map((rowEl) => {
          const cells = [...rowEl.children];
          return {
            ids: cells.map((el) => el.getAttribute('data-testid')),
            lefts: cells.map((el) => r1(el.getBoundingClientRect().left)),
            statusWidth: cells[2] ? r1(cells[2].getBoundingClientRect().width) : 0,
            titleWidth: cells[1] ? r1(cells[1].getBoundingClientRect().width) : 0,
          };
        });
        return {
          labels: headerCells.map((el) => el.textContent.trim()),
          headerLefts: headerCells.map((el) => r1(el.getBoundingClientRect().left)),
          rows,
        };
      });
      expect(columns.labels).toEqual(['#', '标题', '状态', '负责 Leader', '任务', '优先级', '最近动静']);
      expect(columns.rows.length).toBeGreaterThan(0);
      for (const columnRow of columns.rows) {
        expect(columnRow.ids).toEqual([
          'issue-row-number',
          'issue-row-title',
          'issue-row-status',
          'issue-row-leader',
          'issue-row-tasks',
          'issue-row-priority',
          'issue-row-updated',
        ]);
        columnRow.lefts.forEach((left, index) => {
          expect(Math.abs(left - columns.headerLefts[index])).toBeLessThanOrEqual(2);
        });
        expect(columnRow.statusWidth).toBeLessThanOrEqual(140);
        expect(columnRow.titleWidth).toBeGreaterThan(columnRow.statusWidth);
      }
      await row.click();
      await expect(page).toHaveURL(new RegExp(`/projects/${project.id}/issues/${issue.id}$`));
      await expect(page.getByTestId('issue-detail')).toBeVisible({ timeout: 15_000 });
      await expect(page.getByTestId('issue-title')).toContainText(expectation.issueTitle);
      await expect(page.getByTestId('issue-status')).toHaveText('已完成');
      await expect(page.getByTestId('issue-owner')).toContainText('小周');
      // Feedback 172: issue detail uses the same unified project header; no Track hint.
      // 138: the locator title carries the issue number; the in-content h2 is gone.
      await expect(page.getByTestId('project-locator')).toHaveText(
        `${expectation.name} - #${issue.number} ${expectation.issueTitle}`,
      );
      await expect(page.getByTestId('issue-track-source-hint')).toHaveCount(0);
      await expect(page.getByTestId('project-location')).toHaveCount(0);
      await expect(page.getByTestId('issue-goal')).not.toContainText(expectation.otherProject);
      await expect(page.getByTestId('issue-frame')).toContainText(expectation.frameText);
      await expect(page.getByTestId('task-row')).toHaveCount(1);
      const taskRow = page.getByTestId('task-row').first();
      await expect(taskRow.getByTestId('task-title')).toHaveText(expectation.taskTitle);
      await expect(taskRow.getByTestId('task-status')).toHaveText('完成');
      await expect(taskRow.getByTestId('task-owner')).toContainText('阿牛');
      await taskRow.getByTestId('task-toggle').click();
      const taskDetail = page.getByTestId('task-detail');
      await expect(taskDetail).toBeVisible({ timeout: 10_000 });
      await expect(taskDetail.getByTestId('task-brief')).toContainText(expectation.briefText);
      await expect(taskDetail.getByTestId('task-completion-criteria')).not.toBeEmpty();
    }

    expect(pageErrors).toEqual([]);
  } finally {
    await iso.stop();
  }
});
