import path from 'node:path';
import { test, expect } from '../fixtures/isolated-hub.mjs';
import {
  apiFetch,
  assertNoFakeScriptFailures,
  here,
  hideCosChat,
  listAgentsApi,
  listMessagesApi,
  openApp,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 12 T1 — PRD 7.3 P1 F6: Leader 提两个 Proposal，从干净的 Hub 开始。
// Boss only completes the real first-run onboarding in the browser; the scripted
// CoS builds project / Leader / Niuma / issue, Leader has real work in flight
// (task assigned to 阿牛 + Frame), then sends two Proposals. CoS answers in ONE
// message: approves one, rejects the other with a reason, and dispatches the
// auto-created issue. The test proves the approved issue matches the request,
// the rejected one was not created, Leader received both results, and the work
// already in flight kept going to completion.

const scriptPath = path.join(here, 'scripts', 'p1-f6-proposals.yaml');
const BOSS_NAME = '小智';

const plainText = (m) =>
  (m.content || [])
    .filter((part) => typeof part === 'string')
    .join('');

const requestPart = (m) =>
  (m.content || []).find((part) => part && typeof part === 'object' && part.type === 'request');

const requestKind = (m) => requestPart(m)?.kind;
const requestState = (m) => (m.requests || [])[0] || null;

function requestsOfKind(messages, kind) {
  return messages.filter((m) => requestKind(m) === kind);
}

function expectInOrder(texts, needles) {
  const indexes = needles.map((needle) => texts.findIndex((text) => text.includes(needle)));
  for (let i = 0; i < indexes.length; i += 1) {
    expect(indexes[i], `missing "${needles[i]}" in:\n${texts.join('\n---\n')}`).toBeGreaterThanOrEqual(0);
  }
  expect(indexes).toEqual([...indexes].sort((a, b) => a - b));
}

async function issueDetail(hub, issueId) {
  const res = await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(issueId)}`);
  if (res.status !== 200) throw new Error(`GET issue failed: HTTP ${res.status} ${JSON.stringify(res.body)}`);
  return res.body.data;
}

async function projectIssues(hub, projectId) {
  const res = await apiFetch(hub, `/api/v1/projects/${encodeURIComponent(projectId)}`);
  if (res.status !== 200) throw new Error(`GET project failed: HTTP ${res.status} ${JSON.stringify(res.body)}`);
  return res.body.data.issues || [];
}

test('P1 F6: Leader sends two Proposals; CoS approves one and rejects the other in one message, dispatches the new issue', async ({ page, isolatedHubs }) => {
  test.setTimeout(150_000);
  const iso = await isolatedHubs.start({
    env: {
      AG_FAKE_SCRIPT: scriptPath,
      AG_FAKE_SCRIPT_SPEED: '1',
    },
  });
  const hub = iso.hub;
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  try {
    /* ------------------- clean Hub, real onboarding UI ------------------- */
    await openApp(page, { hub });
    await expect(page.getByTestId('setup-page')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('setup-local-node')).toContainText('在线', { timeout: 20_000 });
    const fakeRuntime = page.locator('[data-testid="setup-runtime-row"][data-runtime-id="fake"]');
    await expect(fakeRuntime).toContainText('可用', { timeout: 20_000 });
    await expect(page.getByTestId('setup-next')).toBeEnabled({ timeout: 20_000 });
    await page.getByTestId('setup-next').click();
    await expect(page.getByTestId('setup-step-label')).toHaveText('2 / 2');
    await page.getByTestId('setup-cos-name').fill(BOSS_NAME);
    await page.getByTestId('setup-cos-runtime').selectOption('fake');
    await expect(page.getByTestId('setup-cos-create')).toBeEnabled({ timeout: 15_000 });
    await page.getByTestId('setup-cos-create').click();

    /* ------------------- prep built by scripted CoS --------------------- */
    const setup = await waitUntilApi(async () => {
      const projects = (await apiFetch(hub, '/api/v1/projects')).body?.data?.projects || [];
      const project = projects.find((p) => p.name === '断网记账本');
      if (!project) return null;
      const agents = await listAgentsApi(hub);
      const leader = agents.find((a) => a.role === 'leader' && a.name === '小周');
      const niuma = agents.find((a) => a.role === 'niuma' && a.name === '阿牛');
      if (!leader || !niuma) return null;
      const detail = (await apiFetch(hub, `/api/v1/projects/${encodeURIComponent(project.id)}`)).body?.data;
      const issue = (detail?.issues || []).find((i) => i.title === '断网也能记账');
      if (!issue || issue.status !== 'in_progress' || issue.ownerAgentId !== leader.id) return null;
      if (!String(issue.frame || '').includes('Frame：断网也能记账')) return null;
      return {
        project,
        leader,
        niuma,
        issue1: issue,
        leaderRoomId: leader.roomId,
        teamRoomId: niuma.roomId,
      };
    }, { timeout: 40_000, interval: 100, message: '项目、小周、阿牛、进行中 issue 和 Frame 就绪' });
    expect(setup.leaderRoomId).toBeTruthy();
    expect(setup.teamRoomId).toBeTruthy();

    /* -------- Leader has work in flight and sends two Proposals --------- */
    const proposalsPending = await waitUntilApi(async () => {
      const msgs = await listMessagesApi(hub, setup.leaderRoomId);
      const props = requestsOfKind(msgs, 'proposal');
      if (props.length !== 2) return null;
      const states = props.map(requestState);
      if (!states.every((s) => s?.status === 'pending')) return null;
      return { props, states };
    }, { timeout: 25_000, interval: 100, message: 'Leader 连发两个待 CoS 批的 Proposal' });

    expect(requestPart(proposalsPending.props[0]).title).toBe('新增月度报表导出');
    expect(requestPart(proposalsPending.props[1]).title).toBe('多设备实时同步');
    expect(requestPart(proposalsPending.props[0]).projectId).toBe(setup.project.id);
    expect(requestPart(proposalsPending.props[1]).projectId).toBe(setup.project.id);
    expect(proposalsPending.states[0].pendingWith?.name).toBe('CoS');

    const workInFlight = await issueDetail(hub, setup.issue1.id);
    expect(workInFlight.issue.status).toBe('in_progress');
    expect(workInFlight.issue.ownerAgentId).toBe(setup.leader.id);
    const inFlightTask = workInFlight.tasks.find((t) => t.title === '实现断网记账和本地存储');
    expect(inFlightTask).toBeTruthy();
    expect(inFlightTask.status).toBe('in_progress');
    expect(inFlightTask.ownerAgentId).toBe(setup.niuma.id);

    /* ----- CoS: one message, approve one + reject the other ------------- */
    const decided = await waitUntilApi(async () => {
      const msgs = await listMessagesApi(hub, setup.leaderRoomId);
      const props = requestsOfKind(msgs, 'proposal');
      if (props.length !== 2) return null;
      const st0 = requestState(props[0]);
      const st1 = requestState(props[1]);
      if (st0?.status !== 'approved' || st1?.status !== 'rejected') return null;
      if (!st0.result?.refId) return null;
      const decMsg = msgs.find((m) => (m.decisions || []).length === 2);
      if (!decMsg) return null;
      return { props, st0, st1, decMsg };
    }, { timeout: 25_000, interval: 100, message: 'CoS 一条消息批准一个 Proposal、不通过另一个' });

    const decisionsByRequest = new Map((decided.decMsg.decisions || []).map((d) => [d.request, d]));
    expect(decisionsByRequest.size).toBe(2);
    expect(decisionsByRequest.get(decided.props[0].id)?.approve).toBe(true);
    expect(decisionsByRequest.get(decided.props[1].id)?.approve).toBe(false);
    expect(plainText(decided.decMsg)).toContain('两个 Proposal 都看了');
    expect(plainText(decided.decMsg)).toContain('范围太大');
    expect(decided.st0.decisionMessageId).toBe(decided.decMsg.id);
    expect(decided.st1.decisionMessageId).toBe(decided.decMsg.id);

    // Approved: issue created from the request content and dispatched.
    expect(decided.st0.result.label).toBe('已新建 issue #2');
    expect(decided.st0.result.url).toBe(
      `/projects/${setup.project.id}/issues/${decided.st0.result.refId}`,
    );
    const newIssueId = decided.st0.result.refId;

    // Rejected: reason recorded, no result, no issue.
    expect(decided.st1.reason).toContain('不通过');
    expect(decided.st1.reason).toContain('范围太大');
    expect(decided.st1.result).toBeUndefined();

    const newIssue = await waitUntilApi(async () => {
      const detail = await issueDetail(hub, newIssueId);
      if (!detail?.issue) return null;
      if (detail.issue.status !== 'in_progress' || detail.issue.ownerAgentId !== setup.leader.id) return null;
      return detail;
    }, { timeout: 20_000, interval: 100, message: 'CoS 把批准新建的 issue 派给小周' });

    expect(newIssue.issue.number).toBe(2);
    expect(newIssue.issue.title).toBe('新增月度报表导出');
    expect(newIssue.issue.status).toBe('in_progress');
    expect(newIssue.issue.ownerAgentId).toBe(setup.leader.id);
    expect(newIssue.issue.priority).toBe('medium');
    expect(newIssue.issue.goal).toContain('Boss 需要每月导出账目做对账。');
    expect(newIssue.issue.goal).toContain('在记账本里支持按月份导出 CSV 和 PDF。');
    expect(newIssue.issue.frame || '').toBe('');

    const issuesAfter = await projectIssues(hub, setup.project.id);
    expect(issuesAfter).toHaveLength(2);
    expect(issuesAfter.map((i) => i.title).sort()).toEqual(['断网也能记账', '新增月度报表导出'].sort());
    expect(issuesAfter.some((i) => i.title === '多设备实时同步')).toBe(false);
    expect(issuesAfter.some((i) => String(i.goal || '').includes('多设备实时同步'))).toBe(false);

    /* ---- Leader received both results; in-flight work kept going ------- */
    await waitUntilApi(async () => {
      const msgs = await listMessagesApi(hub, setup.leaderRoomId);
      const ack = msgs.find((m) => plainText(m).includes('两个结果都收到了'));
      return ack || null;
    }, { timeout: 20_000, interval: 100, message: 'Leader 确认收到两个 Proposal 的结果' });

    const handbackApproved = await waitUntilApi(async () => {
      const msgs = await listMessagesApi(hub, setup.teamRoomId);
      const hbs = requestsOfKind(msgs, 'handback');
      if (hbs.length !== 1) return null;
      const st = requestState(hbs[0]);
      return st?.status === 'approved' ? { request: hbs[0], state: st } : null;
    }, { timeout: 25_000, interval: 100, message: '手上的 task 继续做完并 Handback 通过' });
    expect(handbackApproved.state.result?.label).toBe('task 已完成');

    const finalIssue1 = await issueDetail(hub, setup.issue1.id);
    expect(finalIssue1.issue.status).toBe('in_progress');
    expect(finalIssue1.issue.ownerAgentId).toBe(setup.leader.id);
    expect(finalIssue1.issue.frame).toContain('Frame：断网也能记账');
    const finalTask = finalIssue1.tasks.find((t) => t.id === inFlightTask.id);
    expect(finalTask.status).toBe('done');
    expect(finalTask.ownerAgentId).toBe(setup.niuma.id);

    /* --------------------- script played to the end --------------------- */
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
        step('CoS', 2, 'room_say') &&
        step('CoS', 3, 'no_reply') &&
        step('小周', 1, 'room_say') &&
        step('小周', 2, 'room_read') &&
        step('小周', 3, 'room_say') &&
        step('阿牛', 1, 'no_reply') &&
        step('阿牛', 2, 'room_say') &&
        step('阿牛', 3, 'no_reply')
      );
    }, { timeout: 30_000, message: 'p1-f6-proposals.yaml 全部演完' });
    assertNoFakeScriptFailures(iso.state.nodeDataDir);

    /* -------------------- UI landed after onboarding --------------------- */
    await expect(page).toHaveURL(/\/rooms$/, { timeout: 30_000 });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    const cosChat = page.locator('[data-testid="cos-chat"]');
    // Feedback #003: CoS Chat is persistent — page entry paints the input-only
    // bar, so the helper fully closes it from the header 「-」 before page work.
    await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'collapsed', { timeout: 20_000 });
    await hideCosChat(page);

    /* ------------------------------ UI: Leader room --------------------- */
    await page.getByTestId('nav-leaders').click();
    await expect(page).toHaveURL(/\/rooms$/);
    await expect(page.getByTestId('leader-index')).toBeVisible({ timeout: 15_000 });
    const leaderRoomRow = page.locator('[data-testid="leader-row"][data-room-kind="leader"]').filter({ hasText: '小周' });
    await expect(leaderRoomRow).toBeVisible({ timeout: 20_000 });
    await leaderRoomRow.click();
    await expect(page.getByTestId('room-name')).toHaveText('小周', { timeout: 15_000 });

    const leaderMain = page.locator('.room-body [data-testid="message-item"]');
    await expect(leaderMain.filter({ hasText: '两个结果都收到了' }).first()).toBeVisible({ timeout: 20_000 });
    const leaderTexts = await leaderMain.allInnerTexts();
    expectInOrder(leaderTexts, [
      '小周，先做这个 issue「断网也能记账」',
      '新增月度报表导出',
      '多设备实时同步',
      '两个 Proposal 都看了',
      '批准的新 issue「新增月度报表导出」',
      '两个结果都收到了',
    ]);

    const proposalCards = page.locator('.room-body [data-testid="request-card"][data-request-kind="proposal"]');
    await expect(proposalCards).toHaveCount(2);
    const approvedPropCard = page.locator(
      `.room-body [data-testid="request-card"][data-request-message-id="${decided.props[0].id}"]`,
    );
    await expect(approvedPropCard).toHaveAttribute('data-request-status', 'approved');
    await expect(approvedPropCard).toHaveAttribute('data-approve', 'true');
    await expect(approvedPropCard.getByTestId('request-decided-by')).toContainText('CoS 通过了');
    await expect(approvedPropCard.getByTestId('request-result')).toContainText('已新建 issue #2');
    await expect(approvedPropCard.getByTestId('request-result-link')).toHaveAttribute(
      'href',
      `/projects/${setup.project.id}/issues/${newIssueId}`,
    );

    const rejectedPropCard = page.locator(
      `.room-body [data-testid="request-card"][data-request-message-id="${decided.props[1].id}"]`,
    );
    await expect(rejectedPropCard).toHaveAttribute('data-request-status', 'rejected');
    await expect(rejectedPropCard).toHaveAttribute('data-approve', 'false');
    await expect(rejectedPropCard.getByTestId('request-decided-by')).toContainText('CoS 没通过');
    await expect(rejectedPropCard.getByTestId('request-reason')).toContainText('范围太大');

    // The single CoS message carries both decisions (decision cards live only
    // in that message; the rejected card also echoes the same text as reason).
    const decisionMsg = leaderMain.filter({
      has: page.locator('[data-testid="decision-card"]'),
    });
    await expect(decisionMsg).toHaveCount(1);
    await expect(decisionMsg).toContainText('两个 Proposal 都看了');
    await expect(decisionMsg.locator('[data-testid="decision-card"]')).toHaveCount(2);
    await expect(
      decisionMsg.locator(
        `[data-testid="decision-card"][data-request-id="${decided.props[0].id}"][data-approve="true"]`,
      ),
    ).toHaveCount(1);
    await expect(
      decisionMsg.locator(
        `[data-testid="decision-card"][data-request-id="${decided.props[1].id}"][data-approve="false"]`,
      ),
    ).toHaveCount(1);

    /* --------------- UI: team thread shows the in-flight work done ------ */
    await page.getByTestId('nav-leaders').click();
    await expect(page).toHaveURL(/\/rooms$/);
    await page.locator('[data-testid="leader-row"][data-room-kind="office"]').filter({ hasText: '小周' }).click();
    await expect(page.getByTestId('room-name')).toHaveText('小周 的 Office', { timeout: 15_000 });
    const teamRoot = page
      .locator('.room-body [data-testid="message-item"]')
      .filter({ hasText: '【派工】实现断网记账和本地存储' })
      .first();
    await expect(teamRoot).toBeVisible({ timeout: 20_000 });
    await expect(teamRoot.getByTestId('thread-summary')).toBeVisible({ timeout: 15_000 });
    await teamRoot.getByTestId('thread-summary').click();
    const threadPanel = page.getByTestId('thread-panel');
    await expect(threadPanel).toBeVisible({ timeout: 10_000 });
    await expect(threadPanel.getByTestId('thread-root')).toContainText('【派工】实现断网记账和本地存储');
    const replyTexts = await threadPanel.locator('[data-testid="thread-reply"]').allInnerTexts();
    expect(replyTexts).toHaveLength(2);
    expectInOrder(replyTexts, [
      '对照 Brief，断网记三笔',
      '通过。断网记账和重启恢复我都看过了',
    ]);
    const handbackCard = threadPanel.locator('[data-testid="request-card"][data-request-kind="handback"]');
    await expect(handbackCard).toHaveCount(1);
    await expect(handbackCard).toHaveAttribute('data-request-status', 'approved');
    await expect(handbackCard.getByTestId('request-decided-by')).toContainText('小周通过了');
    await expect(handbackCard.getByTestId('request-result')).toContainText('task 已完成');
    await expect(threadPanel.locator('[data-testid="decision-card"][data-approve="true"]')).toHaveCount(1);

    /* ----------------------- UI: project issues page -------------------- */
    await page.getByTestId('nav-projects').click();
    await expect(page).toHaveURL(/\/projects$/);
    const projectRow = page.locator('[data-testid="project-row"]').filter({ hasText: '断网记账本' }).first();
    await expect(projectRow).toBeVisible({ timeout: 15_000 });
    await projectRow.click();
    await expect(page).toHaveURL(new RegExp(`/projects/${setup.project.id}/issues$`));
    await expect(page.getByTestId('project-title')).toHaveText('断网记账本', { timeout: 15_000 });

    const issue1Row = page.locator('[data-testid="issue-row"]').filter({ hasText: '断网也能记账' }).first();
    const issue2Row = page.locator('[data-testid="issue-row"]').filter({ hasText: '新增月度报表导出' }).first();
    await expect(issue1Row).toBeVisible({ timeout: 15_000 });
    await expect(issue2Row).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('issue-row')).toHaveCount(2);
    await expect(page.locator('[data-testid="issue-row"]').filter({ hasText: '多设备实时同步' })).toHaveCount(0);
    await expect(issue1Row.getByTestId('issue-row-status-label')).toHaveText('进行中');
    await expect(issue1Row.getByTestId('issue-row-leader')).toHaveText('小周');
    await expect(issue1Row.getByTestId('issue-row-tasks')).toHaveText('1/1');
    await expect(issue2Row.getByTestId('issue-row-number')).toHaveText('#2');
    await expect(issue2Row.getByTestId('issue-row-title')).toHaveText('新增月度报表导出');
    await expect(issue2Row.getByTestId('issue-row-status-label')).toHaveText('进行中');
    await expect(issue2Row.getByTestId('issue-row-leader')).toHaveText('小周');
    await expect(issue2Row.getByTestId('issue-row-tasks')).toHaveText('0/0');

    // New issue detail: content matches the approved Proposal.
    await issue2Row.click();
    await expect(page.getByTestId('issue-detail')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('issue-title')).toHaveText('#2 新增月度报表导出');
    await expect(page.getByTestId('issue-status')).toHaveText('进行中');
    await expect(page.getByTestId('issue-owner')).toContainText('小周');
    const newGoal = page.getByTestId('issue-goal');
    await expect(newGoal).toContainText('背景：');
    await expect(newGoal).toContainText('Boss 需要每月导出账目做对账。');
    await expect(newGoal).toContainText('想要的结果：');
    await expect(newGoal).toContainText('在记账本里支持按月份导出 CSV 和 PDF。');
    await expect(page.getByTestId('issue-frame-empty')).toHaveText('—');
    await expect(page.getByTestId('issue-tasks-empty')).toBeVisible();

    // Original issue: still open and in flight, Frame intact, task done.
    await page.getByTestId('project-back').click();
    await expect(page).toHaveURL(new RegExp(`/projects/${setup.project.id}/issues$`));
    await expect(issue1Row).toBeVisible({ timeout: 15_000 });
    await issue1Row.click();
    await expect(page.getByTestId('issue-detail')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('issue-title')).toHaveText('#1 断网也能记账');
    await expect(page.getByTestId('issue-status')).toHaveText('进行中');
    await expect(page.getByTestId('issue-owner')).toContainText('小周');
    const originalFrame = page.getByTestId('issue-frame');
    await expect(originalFrame).toContainText('Frame：断网也能记账');
    await expect(originalFrame).toContainText('断网时能继续记账，并显示明确的离线提示');
    const taskRow = page.getByTestId('task-row').first();
    await expect(taskRow.getByTestId('task-title')).toHaveText('实现断网记账和本地存储');
    await expect(taskRow.getByTestId('task-status')).toHaveText('完成');
    await expect(taskRow.getByTestId('task-owner')).toContainText('阿牛');

    assertNoFakeScriptFailures(iso.state.nodeDataDir);
    expect(pageErrors).toEqual([]);
  } finally {
    // The isolatedHubs fixture stops the hub and requires cleanup to succeed.
  }
});
