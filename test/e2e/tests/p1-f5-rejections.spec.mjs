import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '../fixtures/isolated-hub.mjs';
import {
  apiFetch,
  assertNoFakeScriptFailures,
  here,
  hideCosChat,
  listAgentsApi,
  listMessagesApi,
  mcpToolError,
  openApp,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 12 T1 — PRD 7.3 P1 F5: 每一关都先被退回，再通过，从干净的 Hub 开始。
// Boss only completes the real first-run onboarding in the browser; the scripted
// CoS builds the project / Leader / Niuma / issue and every hand-off runs through
// the real Hub (delivery → MCP → SQLite → SSE). The test exercises two refusal
// paths through the real agent MCP endpoint:
//   - Niuma tries to approve its own Handback → FORBIDDEN (self_decision);
//   - Leader tries a reject with no text → BAD_ARGUMENT (reject_reason_required).
// Then the scripted rejections / resubmissions finish and the UI proves every
// request card, thread reason, Final Rollup and the revised Frame on the issue.

const scriptPath = path.join(here, 'scripts', 'p1-f5-rejections.yaml');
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

function readAgentToken(dataDir, agentId) {
  const raw = fs.readFileSync(path.join(dataDir, 'agents', `${agentId}.json`), 'utf8');
  return JSON.parse(raw).token || '';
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

test('P1 F5: every gate is rejected first, then approved (Frame, Handback, Final Rollup)', async ({ page, isolatedHubs }) => {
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
      const projectDetail = (await apiFetch(hub, `/api/v1/projects/${encodeURIComponent(project.id)}`)).body?.data;
      const issue = (projectDetail?.issues || []).find((i) => i.title === '断网也能记账');
      if (!issue || issue.status !== 'in_progress' || issue.ownerAgentId !== leader.id) return null;
      // Start polling as soon as onboarding kicks off (still in progress with
      // either Frame revision) so a slow UI render cannot miss a transient
      // state; the revision itself is asserted at the end (v2 present, v1 gone).
      const frame = String(issue.frame || '');
      if (!frame.includes('弹出报错并阻止') && !frame.includes('断网时能继续记账')) return null;
      return {
        project,
        leader,
        niuma,
        issue,
        leaderRoomId: leader.roomId,
        teamRoomId: niuma.roomId,
      };
    }, { timeout: 40_000, interval: 150, message: '项目、小周、阿牛、进行中 issue 和 Frame 就绪' });
    expect(setup.leaderRoomId).toBeTruthy();
    expect(setup.teamRoomId).toBeTruthy();

    /* ------------- Handback 1 pending: real MCP refusals ---------------- */
    const handback1 = await waitUntilApi(async () => {
      const msgs = await listMessagesApi(hub, setup.teamRoomId);
      const hbs = requestsOfKind(msgs, 'handback');
      if (hbs.length !== 1) return null;
      const st = requestState(hbs[0]);
      return st?.status === 'pending' ? { request: hbs[0], state: st } : null;
    }, { timeout: 25_000, interval: 100, message: '阿牛提交 Handback 1（待批）' });
    expect(plainText(handback1.request)).toContain('对照 Brief 做完了');

    const leaderToken = await waitUntilApi(async () => {
      try {
        return readAgentToken(iso.state.dataDir, setup.leader.id);
      } catch {
        return '';
      }
    }, { timeout: 10_000, interval: 100, message: '小周 agent token 文件' });
    const niumaToken = await waitUntilApi(async () => {
      try {
        return readAgentToken(iso.state.dataDir, setup.niuma.id);
      } catch {
        return '';
      }
    }, { timeout: 10_000, interval: 100, message: '阿牛 agent token 文件' });
    expect(leaderToken).not.toBe('');
    expect(niumaToken).not.toBe('');

    // 阿牛想自己批 Handback → 被拒绝（self_decision）。
    const selfApprove = await mcpToolError(hub, niumaToken, 'room_say', {
      roomId: setup.teamRoomId,
      messages: [{
        kind: 'text',
        content: ['通过。', { type: 'decision', request: handback1.request.id, approve: true }],
      }],
    });
    expect(selfApprove.ok).toBe(false);
    expect(selfApprove.code).toBe('FORBIDDEN');
    const selfErr = selfApprove.raw?.result?.structuredContent?.error || {};
    expect(String(selfErr.message)).toContain('cannot decide their own request');
    expect(selfErr.details?.reason).toBe('self_decision');

    // 不写原因的「不通过」发不出去（reject_reason_required）。
    const noReasonReject = await mcpToolError(hub, leaderToken, 'room_say', {
      roomId: setup.teamRoomId,
      messages: [{
        kind: 'text',
        content: [{ type: 'decision', request: handback1.request.id, approve: false }],
      }],
    });
    expect(noReasonReject.ok).toBe(false);
    expect(noReasonReject.code).toBe('BAD_ARG');
    const noReasonErr = noReasonReject.raw?.result?.structuredContent?.error || {};
    expect(String(noReasonErr.message)).toContain('requires non-empty text content in the same message');
    expect(noReasonErr.details?.reason).toBe('reject_reason_required');

    // Both refused attempts left the request pending and undecided.
    const afterAttempts = await listMessagesApi(hub, setup.teamRoomId);
    const stillPending = requestsOfKind(afterAttempts, 'handback').find((m) => m.id === handback1.request.id);
    expect(requestState(stillPending)?.status).toBe('pending');
    expect(afterAttempts.some((m) => (m.decisions || []).some((d) => d.request === handback1.request.id))).toBe(false);

    /* --------------- Handback 1 rejected: still in progress ------------- */
    const handback1Rejected = await waitUntilApi(async () => {
      const msgs = await listMessagesApi(hub, setup.teamRoomId);
      const hbs = requestsOfKind(msgs, 'handback');
      if (hbs.length < 1) return null;
      const st = requestState(hbs[0]);
      if (st?.status !== 'rejected') return null;
      return { request: hbs[0], state: st };
    }, { timeout: 20_000, interval: 100, message: '小周写明原因不通过 Handback 1' });
    expect(handback1Rejected.state.reason).toContain('缺重启后三笔账都还在的证据');
    expect(handback1Rejected.state.decidedBy?.name).toBe('小周');

    const afterH1Reject = await issueDetail(hub, setup.issue.id);
    expect(afterH1Reject.issue.status).toBe('in_progress');
    const task = afterH1Reject.tasks.find((t) => t.title === '实现断网记账和本地存储');
    expect(task).toBeTruthy();
    expect(task.status).toBe('in_progress');

    /* --------- Handback 2 is a new pending request; old stays rejected -- */
    const handback2Pending = await waitUntilApi(async () => {
      const msgs = await listMessagesApi(hub, setup.teamRoomId);
      const hbs = requestsOfKind(msgs, 'handback');
      if (hbs.length < 2) return null;
      const first = requestState(hbs[0]);
      const second = requestState(hbs[1]);
      if (first?.status !== 'rejected' || second?.status !== 'pending') return null;
      return { firstReq: hbs[0], secondReq: hbs[1] };
    }, { timeout: 20_000, interval: 100, message: '阿牛再次提交（新的 Handback 2 待批，旧的停在没通过）' });
    expect(handback2Pending.secondReq.id).not.toBe(handback1.request.id);
    expect(plainText(handback2Pending.secondReq)).toContain('重启后三笔账都还在');
    const midIssue = await issueDetail(hub, setup.issue.id);
    expect(midIssue.issue.status).toBe('in_progress');
    expect(midIssue.tasks.find((t) => t.id === task.id).status).toBe('in_progress');

    /* ------- Handback 2 approved: task done, issue still in progress ---- */
    const handback2Approved = await waitUntilApi(async () => {
      const msgs = await listMessagesApi(hub, setup.teamRoomId);
      const hbs = requestsOfKind(msgs, 'handback');
      if (hbs.length < 2) return null;
      if (requestState(hbs[0])?.status !== 'rejected') return null;
      const st2 = requestState(hbs[1]);
      if (st2?.status !== 'approved') return null;
      return { firstState: requestState(hbs[0]), secondState: st2 };
    }, { timeout: 20_000, interval: 100, message: '小周通过 Handback 2' });
    expect(handback2Approved.firstState.status).toBe('rejected');
    expect(handback2Approved.secondState.decidedBy?.name).toBe('小周');
    expect(handback2Approved.secondState.result?.label).toBe('task 已完成');

    const afterH2Approve = await issueDetail(hub, setup.issue.id);
    expect(afterH2Approve.tasks.find((t) => t.id === task.id).status).toBe('done');
    expect(afterH2Approve.issue.status).toBe('in_progress');

    /* -------------- Final Rollup 1 rejected: issue still in progress ---- */
    const rollup1Rejected = await waitUntilApi(async () => {
      const msgs = await listMessagesApi(hub, setup.leaderRoomId);
      const rollups = requestsOfKind(msgs, 'final_rollup');
      if (rollups.length < 1) return null;
      const st = requestState(rollups[0]);
      if (st?.status !== 'rejected') return null;
      return { request: rollups[0], state: st };
    }, { timeout: 20_000, interval: 100, message: 'CoS 写明原因不通过 Final Rollup 1' });
    expect(rollup1Rejected.state.reason).toContain('没写下一步和建议');
    expect(rollup1Rejected.state.decidedBy?.name).toBe('CoS');

    const afterRollupReject = await issueDetail(hub, setup.issue.id);
    expect(afterRollupReject.issue.status).toBe('in_progress');

    /* -------- Final Rollup 2 new request, approved: issue accepted ------ */
    const rollup2Approved = await waitUntilApi(async () => {
      const msgs = await listMessagesApi(hub, setup.leaderRoomId);
      const rollups = requestsOfKind(msgs, 'final_rollup');
      if (rollups.length < 2) return null;
      if (requestState(rollups[0])?.status !== 'rejected') return null;
      const st2 = requestState(rollups[1]);
      if (st2?.status !== 'approved') return null;
      return { firstReq: rollups[0], secondReq: rollups[1], secondState: st2 };
    }, { timeout: 20_000, interval: 100, message: 'CoS 通过 Final Rollup 2' });
    expect(rollup2Approved.secondReq.id).not.toBe(rollup1Rejected.request.id);
    expect(rollup2Approved.secondState.decidedBy?.name).toBe('CoS');
    expect(rollup2Approved.secondState.result?.label).toBe('issue 已完成');

    const finalIssue = await issueDetail(hub, setup.issue.id);
    expect(finalIssue.issue.status).toBe('accepted');
    expect(finalIssue.issue.frame).toContain('断网时能继续记账，并显示明确的离线提示');
    expect(finalIssue.issue.frame).not.toContain('弹出报错并阻止');
    expect(finalIssue.tasks.find((t) => t.id === task.id).status).toBe('done');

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
        step('CoS', 5, 'room_say') &&
        step('小周', 2, 'issue_update') &&
        step('小周', 4, 'room_say') &&
        step('小周', 6, 'room_say') &&
        step('小周', 7, 'no_reply') &&
        step('阿牛', 2, 'room_say') &&
        step('阿牛', 3, 'no_reply')
      );
    }, { timeout: 30_000, message: 'p1-f5-rejections.yaml 全部演完' });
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
    await expect(leaderMain.filter({ hasText: '下一步和重启证据都补好了' }).first()).toBeVisible({ timeout: 20_000 });
    const leaderTexts = await leaderMain.allInnerTexts();
    expectInOrder(leaderTexts, [
      '小周，先做这个 issue「断网也能记账」',
      'Frame 和 task 计划写好了',
      'Frame 第 2 条不行',
      '第 2 条改好了',
      '通过。Frame 没问题了，动手吧',
      '记账本第一个 issue「断网也能记账」做完了',
      '下一步和重启证据都补好了',
    ]);

    const rollupCards = page.locator('.room-body [data-testid="request-card"][data-request-kind="final_rollup"]');
    await expect(rollupCards).toHaveCount(2);
    const rejectedRollupCard = page.locator(
      `.room-body [data-testid="request-card"][data-request-message-id="${rollup1Rejected.request.id}"]`,
    );
    await expect(rejectedRollupCard).toHaveAttribute('data-request-status', 'rejected');
    await expect(rejectedRollupCard).toHaveAttribute('data-approve', 'false');
    await expect(rejectedRollupCard.getByTestId('request-decided-by')).toContainText('CoS 没通过');
    await expect(rejectedRollupCard.getByTestId('request-reason')).toContainText('没写下一步和建议');
    await expect(rejectedRollupCard.getByTestId('request-reason')).toContainText('重启后的证据');

    const approvedRollupCard = page.locator(
      `.room-body [data-testid="request-card"][data-request-message-id="${rollup2Approved.secondReq.id}"]`,
    );
    await expect(approvedRollupCard).toHaveAttribute('data-request-status', 'approved');
    await expect(approvedRollupCard).toHaveAttribute('data-approve', 'true');
    await expect(approvedRollupCard.getByTestId('request-decided-by')).toContainText('CoS 通过了');
    await expect(approvedRollupCard.getByTestId('request-result')).toContainText('issue 已完成');

    /* ------------------------------ UI: team thread --------------------- */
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
    expect(replyTexts).toHaveLength(4);
    expectInOrder(replyTexts, [
      '对照 Brief 做完了',
      '不通过。缺重启后三笔账都还在的证据',
      '改好了：补上重启验证',
      '通过。断网记账和重启后三笔都在的证据都齐了',
    ]);

    const handbackCards = threadPanel.locator('[data-testid="request-card"][data-request-kind="handback"]');
    await expect(handbackCards).toHaveCount(2);
    const handback1Card = threadPanel.locator(
      `[data-testid="request-card"][data-request-message-id="${handback1.request.id}"]`,
    );
    await expect(handback1Card).toHaveAttribute('data-request-status', 'rejected');
    await expect(handback1Card).toHaveAttribute('data-approve', 'false');
    await expect(handback1Card.getByTestId('request-decided-by')).toContainText('小周没通过');
    await expect(handback1Card.getByTestId('request-reason')).toContainText('缺重启后三笔账都还在的证据');

    const handback2Card = threadPanel.locator(
      `[data-testid="request-card"][data-request-message-id="${handback2Pending.secondReq.id}"]`,
    );
    await expect(handback2Card).toHaveAttribute('data-request-status', 'approved');
    await expect(handback2Card).toHaveAttribute('data-approve', 'true');
    await expect(handback2Card.getByTestId('request-decided-by')).toContainText('小周通过了');
    await expect(handback2Card.getByTestId('request-result')).toContainText('task 已完成');

    const decisionCards = threadPanel.locator('[data-testid="decision-card"]');
    await expect(decisionCards).toHaveCount(2);
    await expect(threadPanel.locator('[data-testid="decision-card"][data-approve="false"]')).toHaveCount(1);
    await expect(threadPanel.locator('[data-testid="decision-card"][data-approve="true"]')).toHaveCount(1);

    /* -------------------- UI: issue shows revised Frame ----------------- */
    await page.getByTestId('nav-projects').click();
    await expect(page).toHaveURL(/\/projects$/);
    const projectRow = page.locator('[data-testid="project-row"]').filter({ hasText: '断网记账本' }).first();
    await expect(projectRow).toBeVisible({ timeout: 15_000 });
    await projectRow.click();
    await expect(page).toHaveURL(new RegExp(`/projects/${setup.project.id}/issues$`));
    await expect(page.getByTestId('project-title')).toHaveText('断网记账本', { timeout: 15_000 });
    await page.getByTestId('issue-filter-status').selectOption('all');
    const issueRow = page.locator('[data-testid="issue-row"]').filter({ hasText: '断网也能记账' }).first();
    await expect(issueRow).toBeVisible({ timeout: 15_000 });
    await expect(issueRow.getByTestId('issue-row-status-label')).toHaveText('已完成');
    await expect(issueRow.getByTestId('issue-row-leader')).toHaveText('小周');
    await expect(issueRow.getByTestId('issue-row-tasks')).toHaveText('1/1');
    await issueRow.click();
    await expect(page.getByTestId('issue-detail')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('issue-title')).toHaveText('#1 断网也能记账');
    await expect(page.getByTestId('issue-status')).toHaveText('已完成');
    await expect(page.getByTestId('issue-owner')).toContainText('小周');
    const issueFrame = page.getByTestId('issue-frame');
    await expect(issueFrame).toContainText('断网时能继续记账，并显示明确的离线提示');
    await expect(issueFrame).toContainText('重启后三笔都在');
    await expect(issueFrame).not.toContainText('弹出报错并阻止');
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
