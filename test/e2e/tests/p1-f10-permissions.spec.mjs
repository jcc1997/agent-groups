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
  listMessagesApi,
  mcpCall,
  mcpTool,
  openApp,
  sleep,
  startIsolatedHub,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 12 T3 — PRD 7.3 P1 F10「不该动的人来动」.
//
// From a pristine Hub. 甲 (Leader A) and 乙 (Leader B) exist; 乙 owns an issue in
// 权限项目. Every illegal action is sent through the real MCP tools with the
// actor's real agent token, and the spec asserts the rejection code/message and
// that state did not move:
//   1. 甲 changes 乙's issue Frame            → FORBIDDEN (not their issue)
//   2. 甲 approves 乙's Final Rollup          → FORBIDDEN (甲 is not in 乙's room)
//   3. CoS approves 乙's Proposal             → allowed, exactly one issue created
//   4. CoS approves the same Proposal again   → CONFLICT already_decided, still one issue
//   5. 甲 sets 乙's issue directly to 完成    → FORBIDDEN, issue stays 进行中
// Only CoS's first approval succeeds.

const here = path.dirname(fileURLToPath(import.meta.url));
const scriptPath = path.resolve(here, '../scripts/p1-f10-permissions.yaml');

/** Calls one MCP tool and returns { ok, code, message, error, rpc }. */
async function callToolOutcome(hub, agentToken, name, args = {}) {
  for (let attempt = 0; attempt < 10; attempt += 1) {
    const rpc = await mcpCall(hub, agentToken, 'tools/call', { name, arguments: args });
    const sc = rpc.result?.structuredContent;
    if (sc?.error?.code === 'RATE_LIMITED' || rpc.error?.code === 'RATE_LIMITED') {
      await sleep(250 * (attempt + 1));
      continue;
    }
    if (sc?.ok === true) {
      return { ok: true, code: '', message: '', error: null, rpc };
    }
    const err = sc?.error || rpc.error || {};
    return {
      ok: false,
      code: err.code || '',
      message: err.message || '',
      error: err,
      rpc,
    };
  }
  throw new Error(`tool ${name} still rate limited after retries`);
}

function issueRow(page, title) {
  return page.getByTestId('issue-row').filter({ hasText: title }).first();
}

test('P1 F10 wrong-people permissions: only CoS approves the first Proposal; aliases/state stay put', async ({ page }) => {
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
    // Clean Hub base: CoS + two Leaders (甲=小周, 乙=小李); onboarding complete
    // so the SPA opens normally.
    const cos = await createCoSApi(hub, { runtime: 'fake', name: '阿智' });
    const leaderA = await createLeaderApi(hub, { name: '小周', slug: 'xiaozhou', runtime: 'fake' });
    const leaderB = await createLeaderApi(hub, { name: '小李', slug: 'xiaoli', runtime: 'fake' });
    const patched = await apiFetch(hub, '/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify({ onboarding: { completed: true } }),
    });
    expect(patched.status, `PATCH settings: ${JSON.stringify(patched.body)}`).toBe(200);

    const project = await createProjectApi(hub, '权限项目', 'F10 权限验证项目');
    const issue = await createIssueApi(hub, project.id, {
      title: '乙的 issue',
      goal: '验证不该动的人不能动乙的 issue',
      frame: '乙写的 Frame',
      ownerAgentId: leaderB.agentId,
      status: 'open',
    });
    expect(issue.status).toBe('open');
    expect(issue.frame).toBe('乙写的 Frame');

    const getIssue = async () => (await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(issue.id)}`)).body?.data;
    const listProjectIssues = async () => {
      const detail = (await apiFetch(hub, `/api/v1/projects/${encodeURIComponent(project.id)}`)).body?.data;
      return detail?.issues || [];
    };

    /* ---- 1. 甲改 Leader 乙的 issue 的 Frame → rejected ---- */
    const frameAttempt = await callToolOutcome(hub, leaderA.token, 'issue_update', {
      issueId: issue.id,
      frame: '甲篡改的 Frame',
    });
    expect(frameAttempt.ok, `甲 frame update should fail: ${JSON.stringify(frameAttempt.rpc)}`).toBe(false);
    expect(frameAttempt.code).toBe('FORBIDDEN');
    expect(frameAttempt.message).toMatch(/leaders can only update the Frame of an issue they own/i);
    let current = await getIssue();
    expect(current.issue.frame).toBe('乙写的 Frame');
    expect(current.issue.status).toBe('open');

    /* ---- 2. 乙发 Final Rollup → 甲批准 → rejected ---- */
    const rollupSent = await mcpTool(hub, leaderB.token, 'room_say', {
      roomId: leaderB.roomId,
      messages: [
        {
          kind: 'text',
          content: [
            '项目「权限项目」的 issue「乙的 issue」做完了，请验收。',
            {
              type: 'request',
              kind: 'final_rollup',
              url: `/projects/${project.id}/issues/${issue.id}`,
              issueIds: [issue.id],
              body: '# Final Rollup：乙的 issue\n\n## 对照 Frame\n1. 乙写的 Frame：做到，证据齐全。\n',
            },
          ],
        },
      ],
    });
    const rollupRequestId = rollupSent.messages?.[0]?.id;
    expect(rollupRequestId, `rollup room_say response: ${JSON.stringify(rollupSent)}`).toBeTruthy();

    const approveRollupAttempt = await callToolOutcome(hub, leaderA.token, 'room_say', {
      roomId: leaderB.roomId,
      messages: [
        {
          kind: 'text',
          content: [
            '甲批准这个 Final Rollup。',
            { type: 'decision', request: rollupRequestId, approve: true },
          ],
        },
      ],
    });
    expect(approveRollupAttempt.ok, `甲 approving 乙's rollup should fail: ${JSON.stringify(approveRollupAttempt.rpc)}`).toBe(false);
    expect(approveRollupAttempt.code).toBe('FORBIDDEN');
    expect(approveRollupAttempt.message).toMatch(/not a member of this room/i);

    let roomMessages = await listMessagesApi(hub, leaderB.roomId);
    expect(roomMessages.find((m) => m.id === rollupRequestId)?.requests?.[0]?.status).toBe('pending');
    current = await getIssue();
    expect(current.issue.status).toBe('open');

    /* ---- 3. 乙发 Proposal → CoS 第一次批准 → allowed, creates one issue ---- */
    const proposalSent = await mcpTool(hub, leaderB.token, 'room_say', {
      roomId: leaderB.roomId,
      messages: [
        {
          kind: 'text',
          content: [
            '顺便提一个后续建议：多设备同步还没做。',
            {
              type: 'request',
              kind: 'proposal',
              url: `/projects/${project.id}/issues`,
              title: '多设备同步',
              background: '现在只支持单设备使用。',
              desiredResult: '两台设备修改同一份数据时不冲突。',
              projectId: project.id,
              body: '# Proposal：多设备同步\n\n## 背景\n现在只支持单设备使用。\n\n## 方案\n按修改时间合并。\n\n## 推荐结论\n下一批做。\n',
            },
          ],
        },
      ],
    });
    const proposalRequestId = proposalSent.messages?.[0]?.id;
    expect(proposalRequestId, `proposal room_say response: ${JSON.stringify(proposalSent)}`).toBeTruthy();

    // CoS catches up in 乙's room before deciding.
    await mcpTool(hub, cos.token, 'room_read', { roomId: leaderB.roomId, limit: 50 });
    const firstApproval = await callToolOutcome(hub, cos.token, 'room_say', {
      roomId: leaderB.roomId,
      messages: [
        {
          kind: 'text',
          content: [
            '同意提案，按它新建一个 issue。',
            { type: 'decision', request: proposalRequestId, approve: true },
          ],
        },
      ],
    });
    expect(firstApproval.ok, `CoS first proposal approval: ${JSON.stringify(firstApproval.rpc)}`).toBe(true);

    const afterFirst = await waitUntilApi(async () => {
      const issues = await listProjectIssues();
      if (issues.length !== 2) return null;
      const created = issues.find((item) => item.title === '多设备同步');
      return created ? { issues, created } : null;
    }, { timeout: 10_000, message: 'CoS first Proposal approval creates exactly one issue' });
    expect(afterFirst.issues.filter((item) => item.title === '多设备同步')).toHaveLength(1);
    expect(afterFirst.created.projectId).toBe(project.id);
    expect(afterFirst.created.status).toBe('draft');
    expect(afterFirst.created.ownerAgentId || '').toBe('');
    expect(afterFirst.created.goal).toContain('背景：');
    expect(afterFirst.created.goal).toContain('现在只支持单设备使用。');
    expect(afterFirst.created.goal).toContain('想要的结果：');
    expect(afterFirst.created.goal).toContain('两台设备修改同一份数据时不冲突。');

    roomMessages = await listMessagesApi(hub, leaderB.roomId);
    const proposalAfterApprove = roomMessages.find((m) => m.id === proposalRequestId);
    expect(proposalAfterApprove?.requests?.[0]?.status).toBe('approved');
    expect(proposalAfterApprove?.requests?.[0]?.decidedBy?.role).toBe('cos');
    expect(proposalAfterApprove?.requests?.[0]?.result?.label || '').toContain('已新建 issue');

    /* ---- 4. CoS 又批一次 → rejected, still only one issue ---- */
    await mcpTool(hub, cos.token, 'room_read', { roomId: leaderB.roomId, limit: 50 });
    const secondApproval = await callToolOutcome(hub, cos.token, 'room_say', {
      roomId: leaderB.roomId,
      messages: [
        {
          kind: 'text',
          content: [
            '再批一次同一个 Proposal。',
            { type: 'decision', request: proposalRequestId, approve: true },
          ],
        },
      ],
    });
    expect(secondApproval.ok, `CoS second proposal approval should fail: ${JSON.stringify(secondApproval.rpc)}`).toBe(false);
    expect(secondApproval.code).toBe('CONFLICT');
    expect(secondApproval.message).toMatch(/already been approved/i);
    expect(secondApproval.error?.details?.reason).toBe('already_decided');
    expect(secondApproval.error?.details?.actual?.status).toBe('approved');

    let issuesNow = await listProjectIssues();
    expect(issuesNow).toHaveLength(2);
    expect(issuesNow.filter((item) => item.title === '多设备同步')).toHaveLength(1);

    /* ---- 5. 甲把 issue 直接改成完成 → rejected, state unchanged ---- */
    const completeAttempt = await callToolOutcome(hub, leaderA.token, 'issue_update', {
      issueId: issue.id,
      status: 'accepted',
    });
    expect(completeAttempt.ok, `甲 direct-complete should fail: ${JSON.stringify(completeAttempt.rpc)}`).toBe(false);
    expect(completeAttempt.code).toBe('FORBIDDEN');
    expect(completeAttempt.message).toMatch(/leaders can only update the Frame of an issue they own/i);

    /* ---- final state: nothing moved except the one Proposal issue ---- */
    current = await getIssue();
    expect(current.issue.status).toBe('open');
    expect(current.issue.frame).toBe('乙写的 Frame');
    expect(current.issue.ownerAgentId).toBe(leaderB.agentId);

    roomMessages = await listMessagesApi(hub, leaderB.roomId);
    const finalRollupMsg = roomMessages.find((m) => m.id === rollupRequestId);
    expect(finalRollupMsg?.requests?.[0]?.status).toBe('pending');
    expect(finalRollupMsg?.requests?.[0]?.decidedBy ?? null).toBeNull();
    const finalProposalMsg = roomMessages.find((m) => m.id === proposalRequestId);
    expect(finalProposalMsg?.requests?.[0]?.status).toBe('approved');

    issuesNow = await listProjectIssues();
    expect(issuesNow).toHaveLength(2);
    expect(issuesNow.filter((item) => item.title === '多设备同步')).toHaveLength(1);

    // Fake script quiet turns played and no step failed.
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
      return step('CoS', 1, 'no_reply') && step('小李', 1, 'no_reply');
    }, { timeout: 30_000, message: 'p1-f10-permissions.yaml 的安静回合演完' });
    assertNoFakeScriptFailures(iso.state.nodeDataDir);

    /* ---- real UI: issue state, frame and single Proposal issue ---- */
    await openApp(page, { hub });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    // Collapse the floating CoS Chat so it cannot cover project rows.
    const cosChat = page.getByTestId('cos-chat');
    if (await cosChat.isVisible().catch(() => false)) {
      await cosChat.locator('[data-testid="cos-chat-collapse"]').click();
      await expect(cosChat).toBeHidden();
    }
    await page.getByTestId('nav-projects').click();
    await expect(page).toHaveURL(/\/projects$/);
    await expect(page.getByTestId('projects-page')).toBeVisible({ timeout: 20_000 });
    const projectRow = page.locator('[data-testid="project-row"]').filter({ hasText: '权限项目' }).first();
    await expect(projectRow).toBeVisible({ timeout: 15_000 });
    await projectRow.click();
    await expect(page).toHaveURL(new RegExp(`/projects/${project.id}/issues$`));
    await expect(page.getByTestId('project-title')).toHaveText('权限项目', { timeout: 15_000 });
    const originalRow = issueRow(page, '乙的 issue');
    const proposalRow = issueRow(page, '多设备同步');
    await expect(originalRow).toBeVisible({ timeout: 15_000 });
    await expect(proposalRow).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('issue-row')).toHaveCount(2);
    await expect(originalRow.getByTestId('issue-row-status-label')).toHaveText('进行中');
    await expect(proposalRow.getByTestId('issue-row-status-label')).toHaveText('待处理');

    await originalRow.click();
    await expect(page.getByTestId('issue-detail')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('issue-title')).toContainText('乙的 issue');
    await expect(page.getByTestId('issue-status')).toHaveText('进行中');
    await expect(page.getByTestId('issue-owner')).toContainText('小李');
    await expect(page.getByTestId('issue-frame')).toContainText('乙写的 Frame');
    await expect(page.getByTestId('issue-frame')).not.toContainText('甲篡改的 Frame');

    await page.getByTestId('project-back').click();
    await expect(page).toHaveURL(new RegExp(`/projects/${project.id}/issues$`));
    await issueRow(page, '多设备同步').click();
    await expect(page.getByTestId('issue-detail')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('issue-title')).toContainText('多设备同步');
    await expect(page.getByTestId('issue-status')).toHaveText('待处理');
    await expect(page.getByTestId('issue-goal')).toContainText('背景：');
    await expect(page.getByTestId('issue-goal')).toContainText('现在只支持单设备使用。');
    await expect(page.getByTestId('issue-goal')).toContainText('想要的结果：');
    await expect(page.getByTestId('issue-goal')).toContainText('两台设备修改同一份数据时不冲突。');

    expect(pageErrors).toEqual([]);
  } finally {
    await iso.stop();
  }
});
