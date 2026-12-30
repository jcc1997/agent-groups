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
  hideCosChat,
  listMessagesApi,
  mcpTool,
  mcpToolError,
  openApp,
  startIsolatedHub,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 12 T5 — PRD 7.3 P1 F14: Boss 在页面上直接改和批.
// Boss filters issues by status (进行中), raises an issue's priority, CoS
// changes that issue's title live (Boss sees it without refreshing), Boss and
// CoS approve the same Final Rollup request at the same time (only one takes
// effect and the other side sees the actual result), Boss rejects a Handback
// in a team-room thread (reason required, lands in that thread), then reloads:
// the status filter sticks and archived issues stay hidden by default.

const here = path.dirname(fileURLToPath(import.meta.url));
const f14Script = path.resolve(here, '../scripts/p1-f14-page-edit.yaml');

const PROJECT_NAME = '错题本';
const TARGET_TITLE = '前端按钮改版';
const NEW_TITLE = '按钮改版（已按优先级调整）';
const ROLLUP_TITLE = '后端接口整理';
const DRAFT_TITLE = '待处理一事';
const CANCELLED_TITLE = '取消一事';
const ARCHIVED_TITLE = '归档一事';
const ACCEPT_TITLE = '验收相关';
const ROLLUP_TEXT = '后端接口整理做完了，请验收。';
const THREAD_ROOT_TEXT = '阿牛，验收相关这个 task 做完请交回来。';
const HANDBACK_TEXT = '对照 Brief，验收相关已做完。';
const REJECT_REASON = '请补上重启验证和截图';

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

function issueRow(page, title) {
  return page.getByTestId('issue-row').filter({ hasText: title }).first();
}

function roomMessageItem(page, text) {
  return page.locator('.room-body [data-testid="message-item"]').filter({ hasText: text }).first();
}

function errorObject(rpc) {
  return rpc?.result?.structuredContent?.error || rpc?.error || {};
}

test('P1 F14 Boss edits + approves on pages: status filter, priority + live CoS title, concurrent approve once, reject with reason in thread, reload keeps filter', async ({ page }) => {
  test.setTimeout(150_000);
  const iso = await startIsolatedHub({
    env: {
      AG_E2E_FAKE_RUNTIME: '1',
      AG_FAKE_SCRIPT: f14Script,
      AG_FAKE_SCRIPT_SPEED: '1',
    },
  });
  const hub = iso.hub;
  const nodeDataDir = iso.state.nodeDataDir;
  const pageErrors = [];
  const pageDocs = [];
  page.on('pageerror', (err) => pageErrors.push(`boss page: ${err.message}`));
  page.on('request', (req) => {
    if (req.resourceType() === 'document') pageDocs.push(req.url());
  });

  try {
    /* ------------------------------- prep -------------------------------- */
    // All Boss writes happen before the CoS exists, so only the scripted
    // reactions after the CoS is started can wake it.
    const project = await createProjectApi(hub, PROJECT_NAME, '错题本页面和接口整理');
    const leader = await createLeaderApi(hub, { name: '小周' });
    const spawned = await mcpTool(hub, leader.token, 'worker_spawn', {
      name: '阿牛',
      prompt: '负责错题本前后端任务；按 Brief 做完并交回证据。',
    });
    const niuma = { agentId: spawned.agent.id, token: spawned.token, roomId: spawned.roomId };
    const officeRoomId = niuma.roomId;
    const leaderRoomId = leader.roomId;

    // Creation order fixes issue numbers: #1 target, #2 Final Rollup target,
    // #3 draft, #4 cancelled, #5 cancelled+archived, #6 Handback target.
    const target = await createIssueApi(hub, project.id, {
      title: TARGET_TITLE,
      goal: '把错题本页面按钮位置和文案整理清楚。',
      frame: '原始 Frame：按钮在顶部。',
      status: 'ready',
      ownerAgentId: leader.agentId,
      priority: 'medium',
    });
    const rollupIssue = await createIssueApi(hub, project.id, {
      title: ROLLUP_TITLE,
      goal: '整理错题本后端接口和返回结构。',
      frame: '接口清单整理完，返回结构统一。',
      status: 'ready',
      ownerAgentId: leader.agentId,
      priority: 'medium',
    });
    const draftIssue = await createIssueApi(hub, project.id, {
      title: DRAFT_TITLE,
      goal: '还没排期的一件事。',
      status: 'draft',
      priority: 'low',
    });
    const cancelledIssue = await createIssueApi(hub, project.id, {
      title: CANCELLED_TITLE,
      goal: '后来决定不做了。',
      status: 'cancelled',
    });
    const archivedIssue = await createIssueApi(hub, project.id, {
      title: ARCHIVED_TITLE,
      goal: '取消后归档。',
      status: 'cancelled',
    });
    const acceptIssue = await createIssueApi(hub, project.id, {
      title: ACCEPT_TITLE,
      goal: '验收相关的页面检查。',
      frame: '验收项逐条检查并交回。',
      status: 'ready',
      ownerAgentId: leader.agentId,
      priority: 'medium',
    });
    expect([target.number, rollupIssue.number, draftIssue.number, cancelledIssue.number, archivedIssue.number, acceptIssue.number])
      .toEqual([1, 2, 3, 4, 5, 6]);
    const archived = await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(archivedIssue.id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ archived: true }),
    });
    expect(archived.status).toBe(200);
    expect(archived.body.data.issue.archivedAt || '').not.toBe('');

    // A task owned by 阿牛 on #6, and a Handback request inside a team-room thread.
    const task = await mcpTool(hub, leader.token, 'task_create', {
      issueId: acceptIssue.id,
      title: '验收相关任务',
      completionCriteria: 'Handback 写明做到没有、在哪里看、哪些没验证。',
      brief: '做完在 thread 里交回 Handback，附验证结果。',
      ownerAgentId: niuma.agentId,
    });
    const rootRes = await mcpTool(hub, leader.token, 'room_say', {
      roomId: officeRoomId,
      messages: [{ kind: 'text', content: [THREAD_ROOT_TEXT] }],
    });
    const rootId = rootRes.messages[0].id;
    await mcpTool(hub, niuma.token, 'room_read', { roomId: officeRoomId });
    const hbRes = await mcpTool(hub, niuma.token, 'room_say', {
      roomId: officeRoomId,
      reply_to: rootId,
      messages: [
        {
          kind: 'text',
          content: [
            HANDBACK_TEXT,
            {
              type: 'request',
              kind: 'handback',
              taskId: task.id,
              url: `/projects/${project.id}/issues/${acceptIssue.id}`,
              body: '# Handback\n\n对照 Brief，验收相关已完成。',
            },
          ],
        },
      ],
    });
    const handbackReqId = hbRes.messages[0].id;

    // Create + start the CoS, complete onboarding (kickoff absorbed by segment 1).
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

    // Final Rollup request from 小周 in the Leader room. Its notice wake is
    // absorbed by CoS script segment 2, before the page interactions start.
    const reqRes = await mcpTool(hub, leader.token, 'room_say', {
      roomId: leaderRoomId,
      messages: [
        {
          kind: 'text',
          content: [
            ROLLUP_TEXT,
            {
              type: 'request',
              kind: 'final_rollup',
              issueIds: [rollupIssue.id],
              url: `/projects/${project.id}/issues/${rollupIssue.id}`,
              body: '# Final Rollup：后端接口整理\n\n接口清单和返回结构检查都通过。',
            },
          ],
        },
      ],
    });
    const finalReqId = reqRes.messages[0].id;
    await waitForFakeScriptLog(
      nodeDataDir,
      (rows) => rows.some((r) => r.type === 'wake' && r.agent === 'CoS' && r.segment === 2) && stepOk(rows, 'CoS', 2, 'no_reply'),
      { timeout: 15_000, message: 'CoS absorbs the Final Rollup request notice' },
    );
    await waitIdle(hub, 'cos');

    // Confirm the prepared pending requests through the Boss API.
    const officeThreadBefore = await apiFetch(
      hub,
      `/api/v1/rooms/${encodeURIComponent(officeRoomId)}/messages?afterSeq=0&limit=100&threadRootId=${encodeURIComponent(rootId)}`,
    );
    const handbackBefore = (officeThreadBefore.body.data.messages || []).find((m) => m.id === handbackReqId);
    expect(handbackBefore?.requests?.[0]?.status).toBe('pending');
    const leaderMsgsBefore = await listMessagesApi(hub, leaderRoomId);
    const finalReqBefore = leaderMsgsBefore.find((m) => m.id === finalReqId);
    expect(finalReqBefore?.requests?.[0]?.status).toBe('pending');

    /* ----------------------- Boss filters the issue list ------------------ */
    await openApp(page, { hub, path: `/projects/${project.id}/issues` });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('project-title')).toHaveText(PROJECT_NAME, { timeout: 15_000 });
    await hideCosChat(page);

    // Default (未完成): draft + ready issues show; cancelled and archived do not.
    await expect(page.getByTestId('issue-filter-status')).toHaveValue('incomplete');
    await expect(issueRow(page, TARGET_TITLE)).toBeVisible({ timeout: 15_000 });
    await expect(issueRow(page, ROLLUP_TITLE)).toBeVisible();
    await expect(issueRow(page, DRAFT_TITLE)).toBeVisible();
    await expect(issueRow(page, ACCEPT_TITLE)).toBeVisible();
    await expect(issueRow(page, CANCELLED_TITLE)).toHaveCount(0);
    await expect(issueRow(page, ARCHIVED_TITLE)).toHaveCount(0);

    // Filter 定稿待做: exactly the three ready issues.
    await page.getByTestId('issue-filter-status').selectOption('ready');
    await expect(page).toHaveURL(/[?&]status=ready/);
    await expect(page.getByTestId('issue-row')).toHaveCount(3, { timeout: 10_000 });
    await expect(issueRow(page, TARGET_TITLE)).toBeVisible();
    await expect(issueRow(page, ROLLUP_TITLE)).toBeVisible();
    await expect(issueRow(page, ACCEPT_TITLE)).toBeVisible();
    await expect(issueRow(page, DRAFT_TITLE)).toHaveCount(0);
    await expect(issueRow(page, CANCELLED_TITLE)).toHaveCount(0);
    await expect(issueRow(page, ARCHIVED_TITLE)).toHaveCount(0);

    // Open the target issue (#1) and pin "no reload happened" for the edits below.
    await issueRow(page, TARGET_TITLE).click();
    await expect(page).toHaveURL(new RegExp(`/projects/${project.id}/issues/${target.id}$`));
    await expect(page.getByTestId('issue-detail')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('issue-title')).toHaveText(`#1 ${TARGET_TITLE}`);
    const docsBeforeEdits = pageDocs.length;
    await page.evaluate(() => {
      window.__f14NoReload = 'issue-detail';
    });

    /* ------------------- Boss raises the priority to 高 ------------------- */
    const priorityTrigger = page.getByTestId('issue-priority-select');
    await expect(priorityTrigger).toBeVisible({ timeout: 10_000 });
    await expect(priorityTrigger).toContainText('中');
    await priorityTrigger.click();
    const highOption = page.locator('.ui-select-menu [role="option"][data-value="high"]');
    await expect(highOption).toBeVisible({ timeout: 5_000 });
    await highOption.click();
    await expect(priorityTrigger).toContainText('高', { timeout: 10_000 });
    await waitUntilApi(async () => {
      const res = await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(target.id)}`);
      return res.body?.data?.issue?.priority === 'high';
    }, { timeout: 10_000, message: 'issue #1 priority became high' });

    // The change log names Boss as the actor.
    const bossPriorityChange = page
      .getByTestId('issue-changes')
      .getByTestId('issue-change-row')
      .filter({ hasText: 'Boss 把 #1 的优先级改成高' });
    await expect(bossPriorityChange).toBeVisible({ timeout: 10_000 });
    await expect(bossPriorityChange.getByTestId('issue-change-actor')).toHaveText('Boss');

    // CoS received the notice and renamed the same issue; Boss sees the new
    // title live, without a reload or a new document request.
    const rowsAfterPriority = await waitForFakeScriptLog(
      nodeDataDir,
      (rows) =>
        rows.some((r) => r.type === 'wake' && r.agent === 'CoS' && r.segment === 3) &&
        stepOk(rows, 'CoS', 3, 'project_list') &&
        stepOk(rows, 'CoS', 3, 'issue_update'),
      { timeout: 20_000, message: 'CoS woken by the Boss priority notice and updates the title' },
    );
    const cosWake3 = rowsAfterPriority.find((r) => r.type === 'wake' && r.agent === 'CoS' && r.segment === 3);
    expect(String(cosWake3.text || '')).toContain('Boss 改了 issue #1');
    expect(String(cosWake3.text || '')).toContain('优先级');

    await expect(page.getByTestId('issue-title')).toHaveText(`#1 ${NEW_TITLE}`, { timeout: 15_000 });
    expect(await page.evaluate(() => window.__f14NoReload)).toBe('issue-detail');
    expect(pageDocs).toHaveLength(docsBeforeEdits);
    await waitUntilApi(async () => {
      const res = await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(target.id)}`);
      return res.body?.data?.issue?.title === NEW_TITLE;
    }, { timeout: 10_000, message: 'issue #1 title changed by CoS' });
    const cosTitleChange = page
      .getByTestId('issue-changes')
      .getByTestId('issue-change-row')
      .filter({ hasText: `CoS 把 #1 的标题改成『${NEW_TITLE}』` });
    await expect(cosTitleChange).toBeVisible({ timeout: 10_000 });
    await expect(cosTitleChange.getByTestId('issue-change-actor')).toHaveText('CoS');

    /* ------------- Boss and CoS approve the same request at once ---------- */
    await page.getByTestId('nav-leaders').click();
    await expect(page).toHaveURL(/\/rooms$/);
    const leaderRow = page.locator('[data-testid="leader-row"][data-room-kind="leader"]');
    await expect(leaderRow).toBeVisible({ timeout: 15_000 });
    await leaderRow.click();
    await expect(page.getByTestId('room-name')).toHaveText('小周', { timeout: 15_000 });

    const finalCard = page
      .locator(`.room-body [data-testid="request-card"][data-request-kind="final_rollup"][data-request-message-id="${finalReqId}"]`)
      .first();
    await expect(finalCard).toBeVisible({ timeout: 15_000 });
    await expect(finalCard).toHaveAttribute('data-request-status', 'pending');

    // CoS reviews the room first (room_say requires the sender to be caught up).
    await mcpTool(hub, cos.token, 'room_read', { roomId: leaderRoomId, limit: 50 });
    const approveButton = finalCard.getByTestId('request-approve');
    await expect(approveButton).toBeVisible();
    await expect(approveButton).toBeEnabled();

    // Real simultaneous requests: a DOM click on the page's 通过 button (runs
    // the Vue handler + Boss HTTP decision immediately) racing CoS's MCP
    // room_say decision. The DOM click avoids Playwright's actionability wait
    // so an SSE card update cannot make the two requests sequential.
    const [bossClicked, cosRace] = await Promise.all([
      page.evaluate(async (reqId) => {
        // The card can re-render between the visibility assert and this click;
        // wait (rAF loop) for an enabled approve button before clicking.
        const findCard = () => document.querySelector(
          `.room-body [data-testid="request-card"][data-request-message-id="${reqId}"]`,
        );
        const alreadyApproved = () => {
          const card = findCard();
          return card?.getAttribute('data-request-status') === 'approved';
        };
        const findButton = () => {
          const card = findCard();
          const button = card?.querySelector('[data-testid="request-approve"]');
          return button && !button.disabled ? button : null;
        };
        const deadline = performance.now() + 5_000;
        let button = findButton();
        while (!button && !alreadyApproved() && performance.now() < deadline) {
          await new Promise((resolve) => requestAnimationFrame(resolve));
          button = findButton();
        }
        // The concurrent CoS decision can land first and remove the button —
        // a legal race outcome (the card then already shows approved).
        if (!button) {
          if (alreadyApproved()) return false;
          throw new Error('approve button not found on the pending request card');
        }
        button.click();
        return true;
      }, finalReqId),
      mcpToolError(hub, cos.token, 'room_say', {
        roomId: leaderRoomId,
        clientRequestId: 'f14-race-cos-approve',
        messages: [
          {
            kind: 'text',
            content: [{ type: 'decision', request: finalReqId, approve: true }],
          },
        ],
      }),
    ]);

    await expect(finalCard).toHaveAttribute('data-request-status', 'approved', { timeout: 15_000 });
    await waitUntilApi(async () => {
      const list = await listMessagesApi(hub, leaderRoomId);
      const msg = list.find((m) => m.id === finalReqId);
      return msg?.requests?.[0]?.status === 'approved';
    }, { timeout: 10_000, message: 'Final Rollup request approved' });

    const leaderMsgsAfter = await listMessagesApi(hub, leaderRoomId);
    const finalReqAfter = leaderMsgsAfter.find((m) => m.id === finalReqId);
    const reqState = finalReqAfter.requests[0];
    expect(reqState.status).toBe('approved');

    // Exactly one decision message took effect (dedupe main + the request thread).
    const reqThread = await apiFetch(
      hub,
      `/api/v1/rooms/${encodeURIComponent(leaderRoomId)}/messages?afterSeq=0&limit=200&threadRootId=${encodeURIComponent(finalReqId)}`,
    );
    const decisionById = new Map();
    for (const m of [...leaderMsgsAfter, ...(reqThread.body.data.messages || [])]) {
      if (m.id && (m.decisions || []).some((d) => d.request === finalReqId)) {
        decisionById.set(m.id, m);
      }
    }
    const decisionMessages = [...decisionById.values()];
    expect(decisionMessages).toHaveLength(1);
    expect(decisionMessages[0].id).toBe(reqState.decisionMessageId);

    const errObj = errorObject(cosRace.raw);
    const cosWon = cosRace.ok === true;
    if (!cosWon) {
      expect(errObj.code).toBe('CONFLICT');
    }
    expect(cosRace.ok || errObj.code === 'CONFLICT').toBe(true);

    if (cosWon) {
      // CoS won; Boss's card shows the actual result in its conflict notice.
      expect(reqState.decidedBy?.id).toBe(cos.agentId);
      expect(reqState.decidedBy?.name).toBe('CoS');
      expect(reqState.decidedBy?.isBoss).not.toBe(true);
      if (bossClicked) {
        // Boss's click raced CoS and lost: the conflict notice explains it.
        await expect(finalCard.getByTestId('request-notice')).toContainText('CoS 已经通过了', { timeout: 10_000 });
        await expect(finalCard.getByTestId('request-decided-by')).toContainText('CoS 通过了');
      } else {
        // CoS decided before Boss's click landed (button already gone).
        await expect(finalCard.getByTestId('request-decided-by')).toContainText('CoS 通过了', { timeout: 10_000 });
      }
    } else {
      // Boss won; CoS's conflict error carries who decided and the result.
      expect(reqState.decidedBy?.id).toBe('boss');
      expect(reqState.decidedBy?.isBoss).toBe(true);
      const actual = errObj.details?.actual;
      expect(actual, `CoS conflict error: ${JSON.stringify(errObj)}`).toBeTruthy();
      expect(actual.status).toBe('approved');
      expect(actual.approve).toBe(true);
      expect(actual.decisionMessageId).toBe(reqState.decisionMessageId);
      expect(actual.decidedBy?.id).toBe(reqState.decidedBy.id);
      expect(actual.decidedBy?.isBoss).toBe(true);
      await expect(finalCard.getByTestId('request-decided-by')).toContainText('Boss');
      await expect(finalCard.getByTestId('request-decided-by')).toContainText('通过了');
    }

    // Approval happened exactly once: the rollup issue became accepted.
    await waitUntilApi(async () => {
      const res = await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(rollupIssue.id)}`);
      return res.body?.data?.issue?.status === 'accepted';
    }, { timeout: 10_000, message: 'rollup issue accepted exactly once' });

    /* -------- Boss rejects the Handback in the team-room thread ----------- */
    await page.getByTestId('nav-leaders').click();
    await expect(page).toHaveURL(/\/rooms$/);
    const teamRow = page.locator('[data-testid="leader-row"][data-room-kind="office"]');
    await expect(teamRow).toBeVisible({ timeout: 15_000 });
    await teamRow.click();
    await expect(page.getByTestId('room-name')).toHaveText('小周 的 Office', { timeout: 15_000 });

    const rootItem = roomMessageItem(page, THREAD_ROOT_TEXT);
    await expect(rootItem).toBeVisible({ timeout: 15_000 });
    await rootItem.getByTestId('thread-summary').click();
    const threadPanel = page.getByTestId('thread-panel');
    await expect(threadPanel).toBeVisible({ timeout: 10_000 });
    await expect(threadPanel.getByTestId('thread-root')).toContainText(THREAD_ROOT_TEXT);

    const threadCard = threadPanel
      .locator(`[data-testid="request-card"][data-request-kind="handback"][data-request-message-id="${handbackReqId}"]`)
      .first();
    await expect(threadCard).toBeVisible({ timeout: 15_000 });
    await expect(threadCard).toHaveAttribute('data-request-status', 'pending');

    // A rejection without a reason is refused by the Hub too (no state change).
    const badReject = await apiFetch(hub, `/api/v1/rooms/${encodeURIComponent(officeRoomId)}/messages`, {
      method: 'POST',
      body: JSON.stringify({
        kind: 'text',
        content: [{ type: 'decision', request: handbackReqId, approve: false }],
      }),
    });
    expect(badReject.status).toBeGreaterThanOrEqual(400);
    await expect(threadCard).toHaveAttribute('data-request-status', 'pending');

    // UI: 不通过 requires a reason before 发回去 enables.
    await threadCard.getByTestId('request-reject').click();
    const reasonBox = threadCard.getByTestId('request-reject-reason');
    const submitReject = threadCard.getByTestId('request-reject-submit');
    await expect(reasonBox).toBeVisible({ timeout: 5_000 });
    await expect(submitReject).toBeDisabled();
    await reasonBox.fill('   ');
    await expect(submitReject).toBeDisabled();
    await reasonBox.fill(REJECT_REASON);
    await expect(submitReject).toBeEnabled();
    await submitReject.click();

    await expect(threadCard).toHaveAttribute('data-request-status', 'rejected', { timeout: 10_000 });
    await expect(threadCard.getByTestId('request-reason')).toContainText(REJECT_REASON);
    // Both the rejected request card and the decision reply carry the reason
    // in this thread; the decision reply has the ✕ decision card.
    const reasonReply = threadPanel
      .locator('[data-testid="thread-reply"]')
      .filter({ has: page.locator('[data-testid="decision-card"]') })
      .filter({ hasText: REJECT_REASON });
    await expect(reasonReply).toHaveCount(1, { timeout: 10_000 });
    await expect(reasonReply.first()).toBeVisible();
    const decisionCard = threadPanel.locator('[data-testid="decision-card"]').first();
    await expect(decisionCard).toBeVisible({ timeout: 10_000 });
    await expect(decisionCard).toHaveAttribute('data-approve', 'false');

    // The reason lives in that thread: request state + decision message both
    // under the same thread root, never in the main timeline.
    const officeThreadAfter = await apiFetch(
      hub,
      `/api/v1/rooms/${encodeURIComponent(officeRoomId)}/messages?afterSeq=0&limit=100&threadRootId=${encodeURIComponent(rootId)}`,
    );
    const threadMsgsAfter = officeThreadAfter.body.data.messages || [];
    const handbackAfter = threadMsgsAfter.find((m) => m.id === handbackReqId);
    expect(handbackAfter?.requests?.[0]?.status).toBe('rejected');
    expect(handbackAfter?.requests?.[0]?.reason).toBe(REJECT_REASON);
    const rejectDecision = threadMsgsAfter.find((m) => (m.decisions || []).some((d) => d.request === handbackReqId));
    expect(rejectDecision, 'decision message in the thread').toBeTruthy();
    expect(rejectDecision.threadRootId).toBe(rootId);
    expect(plainText(rejectDecision)).toContain(REJECT_REASON);
    expect(rejectDecision.decisions.find((d) => d.request === handbackReqId).approve).toBe(false);

    /* ---------------------- Refresh: filters + archive -------------------- */
    await page.getByTestId('nav-projects').click();
    await expect(page).toHaveURL(/\/projects$/);
    const projectRow = page.locator('[data-testid="project-row"]').filter({ hasText: PROJECT_NAME }).first();
    await expect(projectRow).toBeVisible({ timeout: 15_000 });
    await projectRow.click();
    await expect(page).toHaveURL(new RegExp(`/projects/${project.id}/issues$`));
    await expect(page.getByTestId('project-title')).toHaveText(PROJECT_NAME, { timeout: 15_000 });
    await expect(page.getByTestId('issue-filter-status')).toHaveValue('incomplete');

    // Default view: ready + draft only (rollup accepted, cancelled and archived hidden).
    await expect(issueRow(page, NEW_TITLE)).toBeVisible({ timeout: 15_000 });
    await expect(issueRow(page, ACCEPT_TITLE)).toBeVisible();
    await expect(issueRow(page, DRAFT_TITLE)).toBeVisible();
    await expect(issueRow(page, ROLLUP_TITLE)).toHaveCount(0);
    await expect(issueRow(page, CANCELLED_TITLE)).toHaveCount(0);
    await expect(issueRow(page, ARCHIVED_TITLE)).toHaveCount(0);

    // Archived issues exist behind the explicit filter but never show by default.
    await page.getByTestId('issue-filter-status').selectOption('archived');
    const archivedRow = issueRow(page, ARCHIVED_TITLE);
    await expect(archivedRow).toBeVisible({ timeout: 10_000 });
    await expect(archivedRow.getByTestId('issue-row-archived')).toBeVisible();

    await page.getByTestId('issue-filter-status').selectOption('ready');
    await expect(page).toHaveURL(/[?&]status=ready/);
    await expect(page.getByTestId('issue-row')).toHaveCount(2, { timeout: 10_000 });
    await expect(issueRow(page, NEW_TITLE)).toBeVisible();
    await expect(issueRow(page, ACCEPT_TITLE)).toBeVisible();
    await expect(issueRow(page, ARCHIVED_TITLE)).toHaveCount(0);

    // Reload: URL/status filter survives and shows the same rows.
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    // Refresh keeps CoS Chat hidden (076); nothing to close here.
    await hideCosChat(page);
    await expect(page.getByTestId('project-title')).toHaveText(PROJECT_NAME, { timeout: 15_000 });
    expect(new URL(page.url()).searchParams.get('status')).toBe('ready');
    await expect(page.getByTestId('issue-filter-status')).toHaveValue('ready');
    await expect(page.getByTestId('issue-row')).toHaveCount(2, { timeout: 10_000 });
    const targetRowAfter = issueRow(page, NEW_TITLE);
    await expect(targetRowAfter).toBeVisible();
    await expect(targetRowAfter.getByTestId('issue-row-status-label')).toHaveText('定稿待做');
    await expect(targetRowAfter.getByTestId('issue-row-priority')).toHaveText('高');
    await expect(issueRow(page, ACCEPT_TITLE)).toBeVisible();
    await expect(issueRow(page, ARCHIVED_TITLE)).toHaveCount(0);

    // Clearing filters returns to 未完成 where the archived issue stays hidden.
    await page.getByTestId('issue-filter-clear').click();
    await expect(page.getByTestId('issue-filter-status')).toHaveValue('incomplete');
    await expect(issueRow(page, DRAFT_TITLE)).toBeVisible({ timeout: 10_000 });
    await expect(issueRow(page, ARCHIVED_TITLE)).toHaveCount(0);

    await waitForFakeScriptLog(
      nodeDataDir,
      (rows) =>
        stepOk(rows, 'CoS', 1, 'no_reply') &&
        rows.some((r) => r.type === 'wake' && r.agent === 'CoS' && r.segment === 2) &&
        stepOk(rows, 'CoS', 2, 'no_reply') &&
        stepOk(rows, 'CoS', 3, 'project_list') &&
        stepOk(rows, 'CoS', 3, 'issue_list') &&
        stepOk(rows, 'CoS', 3, 'issue_update'),
      { timeout: 5_000, message: 'F14 script segments completed' },
    );
    assertNoFakeScriptFailures(nodeDataDir);
    expect(pageErrors).toEqual([]);
  } finally {
    await iso.stop();
  }
});
