import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  assertNoFakeScriptFailures,
  createCoSApi,
  createLeaderApi,
  createProjectApi,
  hideCosChat,
  listAgentsApi,
  listMessagesApi,
  listRoomsApi,
  listSitesApi,
  mcpTool,
  openApp,
  readFakeScriptLog,
  startIsolatedHub,
  waitFor,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 12 T2 — PRD 7.3 P1 F7「一位 Leader 同时带三位 Niuma」from a pristine Hub.
//
// Prep (project + open issue owned by Leader) is created through the Boss API;
// everything after Boss sends 「开始派活」 in the Leader room UI is the real
// cascade in `test/e2e/scripts/p1-f7-three-niuma.yaml` (Leader + three Niuma
// fake runtimes, real Hub routing). The test verifies:
//   - three separate threads in the team room (UI + persisted messages);
//   - each Niuma's visible history and wake log carry no other thread's words
//     and never wake each other (the third Niuma 阿强 is never pulled in);
//   - 阿牛's stuck message wakes Leader while its site is the Leader room, and
//     Leader reads the reason + thread before returning to solve it;
//   - @阿花 in 阿牛's thread delivers the mention + the assignment root, and
//     reading the thread shows the earlier back-and-forth;
//   - all three Handbacks approved; Leader's main broadcast reaches all three.

const here = path.dirname(fileURLToPath(import.meta.url));
const f7Script = path.resolve(here, '../scripts/p1-f7-three-niuma.yaml');

const T = {
  rootNiu: '@阿牛 做「本地存储」',
  rootHua: '@阿花 做「页面验收」',
  rootQiang: '@阿强 做「接口联调」',
  niuQuestion: '本地存储的格式用 JSONL 可以吗',
  niuAnswer: '先用 JSONL 按行追加',
  niuStuck: '卡住了：写进文件了，但重启后列表是空的',
  leaderSolve: '先 flush 再重建索引；@阿花 你复核一下存储写入',
  reviewReply: '看过 thread 了，写入逻辑没问题，复核通过',
  niuHandback: '对照 Brief，本地存储、重启恢复和离线提示都做到了',
  niuApprove: '通过，本地存储做完了',
  huaQuestion: '卡片要放底部吗',
  huaAnswer: '卡片放底部，先做页面的状态提示',
  huaHandback: '对照 Brief，页面状态提示和复核都完成了',
  huaApprove: '通过，页面验收做完了',
  qiangQuestion: '字段用账目名吗',
  qiangAnswer: '接口先按本地存储来，字段用账目名',
  qiangHandback: '对照 Brief，接口联调和测试都完成了',
  qiangApprove: '通过，接口联调做完了',
  broadcast: '三位都交回了，三个 task 都通过',
};

function readFakeState(nodeDataDir) {
  const file = path.join(nodeDataDir, 'fake-script-state.json');
  const raw = JSON.parse(fs.readFileSync(file, 'utf8'));
  const saved = raw.saved || {};
  const unwrap = (name) => {
    const value = saved[name];
    if (value && typeof value === 'object' && value.ok === true && value.data !== undefined) return value.data;
    return value;
  };
  return { raw, saved, unwrap };
}

function msgText(message) {
  return (message?.content || [])
    .map((part) => (typeof part === 'string' ? part : ''))
    .filter(Boolean)
    .join(' ');
}

function messageTexts(messages) {
  return (messages || []).map((m) => msgText(m)).join('\n');
}

function threadReplies(messages, rootId) {
  return (messages || []).filter((m) => m.threadRootId === rootId);
}

function expectInOrder(texts, needles) {
  const indexes = needles.map((needle) => texts.findIndex((text) => text.includes(needle)));
  for (let i = 0; i < indexes.length; i += 1) {
    expect(indexes[i], `missing "${needles[i]}" in:\n${texts.join('\n---\n')}`).toBeGreaterThanOrEqual(0);
  }
  expect(indexes).toEqual([...indexes].sort((a, b) => a - b));
}

test('P1 F7: one Leader runs three Niuma in separate threads — isolation, stuck wake, @阿花 review, three approvals, main broadcast', async ({ page }) => {
  test.setTimeout(150_000);
  const iso = await startIsolatedHub({
    env: {
      AG_E2E_FAKE_RUNTIME: '1',
      AG_FAKE_SCRIPT: f7Script,
      AG_FAKE_SCRIPT_SPEED: '1',
    },
  });
  const hub = iso.hub;
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  try {
    /* ------------------------------ preparation ------------------------------ */
    const cos = await createCoSApi(hub, { runtime: 'fake', name: 'E2E CoS' });
    const patched = await apiFetch(hub, '/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify({ onboarding: { completed: true }, autogit: { enabled: true } }),
    });
    expect(patched.status).toBe(200);
    await waitUntilApi(async () => {
      const meta = await apiFetch(hub, '/api/v1/meta');
      return meta.body?.data?.onboardingCompleted === true;
    }, { timeout: 10_000, message: 'onboarding completed' });

    const project = await createProjectApi(hub, '记账本', '三位 Niuma 并行');
    const leader = await createLeaderApi(hub, { name: '小周', slug: 'xiao-zhou', runtime: 'fake' });
    // Issue prep goes through the CoS (not Boss HTTP) so the owner-assignment
    // system notice does not add an unrelated wake to the Leader's script.
    const issue = await mcpTool(hub, cos.token, 'issue_create', {
      projectId: project.id,
      title: '断网也能记账',
      goal: '把断网记账拆给三位 Niuma 并行做完',
      ownerAgentId: leader.agentId,
    });
    await mcpTool(hub, cos.token, 'issue_update', { issueId: issue.id, status: 'in_progress' });

    /* --------------------------- Boss UI: start work ------------------------- */
    await openApp(page, { hub, path: '/rooms' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    const leaderRow = page
      .getByTestId('leader-row')
      .filter({ hasText: '小周' })
      .filter({ hasNotText: '团队' })
      .first();
    await expect(leaderRow).toBeVisible({ timeout: 20_000 });
    await leaderRow.click();
    await expect(page.getByTestId('room-name')).toHaveText('小周', { timeout: 15_000 });
    const mainPane = page.getByRole('main');
    const composer = mainPane.getByTestId('chat-composer');
    const send = mainPane.getByTestId('chat-send');
    await expect(composer).toBeVisible({ timeout: 20_000 });
    await composer.fill('开始派活');
    await expect(send).toBeEnabled();
    await send.click();
    await expect(
      page.locator('.room-body [data-testid="message-item"]').filter({ hasText: '开始派活' }).first(),
    ).toBeVisible({ timeout: 20_000 });
    // Collapse the floating CoS Chat so it does not cover the team room and
    // thread panel while Boss inspects the threads.
    const cosChat = page.getByTestId('cos-chat');
    await hideCosChat(page);

    /* --------------------- wait for the whole script playback ---------------- */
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
      const leaderBroadcasts = rows.filter(
        (row) =>
          row.type === 'step' &&
          row.ok === true &&
          row.agent === '小周' &&
          row.segment === 9 &&
          row.tool === 'room_say',
      );
      return (
        leaderBroadcasts.length >= 2 &&
        step('小周', 7, 'no_reply') &&
        step('阿牛', 4, 'room_read') &&
        step('阿花', 7, 'room_read') &&
        step('阿强', 4, 'room_read')
      );
    }, { timeout: 90_000, message: 'F7 全部演完（三次 Handback、Leader 广播、三位读回）' });
    // 阿牛 each wake after its own Handback reads its visible history; wait
    // until a read has captured the Leader's main broadcast (an extra wake
    // mid-way is tolerated by the 4-8 read segments in the script).
    await waitFor(() => {
      try {
        const state = readFakeState(iso.state.nodeDataDir);
        return messageTexts(state.unwrap('阿牛可见').messages).includes(T.broadcast);
      } catch {
        return false;
      }
    }, { timeout: 30_000, message: '阿牛可见 captures the Leader broadcast' });
    assertNoFakeScriptFailures(iso.state.nodeDataDir);

    /* ------------------------- persisted state & threads --------------------- */
    const agents = await listAgentsApi(hub);
    const byName = Object.fromEntries(agents.map((agent) => [agent.name, agent]));
    const niu = byName['阿牛'];
    const hua = byName['阿花'];
    const qiang = byName['阿强'];
    const zhou = byName['小周'];
    for (const [agent, label] of [[zhou, '小周'], [niu, '阿牛'], [hua, '阿花'], [qiang, '阿强']]) {
      expect(agent, `${label} agent missing`).toBeTruthy();
    }
    expect(niu.leaderId).toBe(zhou.id);
    expect(hua.leaderId).toBe(zhou.id);
    expect(qiang.leaderId).toBe(zhou.id);
    expect(zhou.status).not.toBe('error');
    for (const agent of [niu, hua, qiang]) expect(agent.status).not.toBe('error');

    const rooms = await listRoomsApi(hub);
    const officeSummary = rooms.find((summary) => summary.room?.kind === 'office' && summary.room?.title.includes('小周'));
    expect(officeSummary, `office room missing: ${JSON.stringify(rooms.map((s) => s.room))}`).toBeTruthy();
    const officeRoomId = officeSummary.room.id;
    const officeMessages = await listMessagesApi(hub, officeRoomId);

    const rootNiu = officeMessages.find((m) => m.authorId === zhou.id && msgText(m).includes(T.rootNiu));
    const rootHua = officeMessages.find((m) => m.authorId === zhou.id && msgText(m).includes(T.rootHua));
    const rootQiang = officeMessages.find((m) => m.authorId === zhou.id && msgText(m).includes(T.rootQiang));
    expect(rootNiu && rootHua && rootQiang, 'three assignment roots must exist').toBeTruthy();
    expect(new Set([rootNiu.id, rootHua.id, rootQiang.id]).size).toBe(3);
    for (const root of [rootNiu, rootHua, rootQiang]) expect(root.threadRootId || '').toBe('');

    // Three separate threads with only their own back-and-forth.
    const repliesNiu = threadReplies(officeMessages, rootNiu.id);
    const repliesHua = threadReplies(officeMessages, rootHua.id);
    const repliesQiang = threadReplies(officeMessages, rootQiang.id);
    expect(repliesNiu.length).toBeGreaterThanOrEqual(5);
    expect(repliesHua.length).toBeGreaterThanOrEqual(3);
    expect(repliesQiang.length).toBeGreaterThanOrEqual(2);
    const niuText = messageTexts(repliesNiu);
    const huaText = messageTexts(repliesHua);
    const qiangText = messageTexts(repliesQiang);
    for (const marker of [T.niuQuestion, T.niuAnswer, T.niuStuck, T.leaderSolve, T.reviewReply, T.niuHandback, T.niuApprove]) {
      expect(niuText).toContain(marker);
    }
    expect(niuText).not.toContain(T.huaHandback);
    expect(niuText).not.toContain(T.qiangHandback);
    for (const marker of [T.huaQuestion, T.huaAnswer, T.huaHandback, T.huaApprove]) {
      expect(huaText).toContain(marker);
    }
    expect(huaText).not.toContain(T.niuStuck);
    expect(huaText).not.toContain(T.qiangHandback);
    for (const marker of [T.qiangQuestion, T.qiangAnswer, T.qiangHandback, T.qiangApprove]) {
      expect(qiangText).toContain(marker);
    }
    expect(qiangText).not.toContain(T.niuStuck);
    expect(qiangText).not.toContain(T.reviewReply);
    expect(qiangText).not.toContain(T.huaHandback);

    // Handback approvals: all three tasks are done, each owned by its Niuma.
    const issueDetail = (await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(issue.id)}`)).body?.data;
    const tasks = issueDetail?.tasks || [];
    expect(tasks).toHaveLength(3);
    const taskByTitle = Object.fromEntries(tasks.map((task) => [task.title, task]));
    expect(taskByTitle['本地存储']).toMatchObject({ status: 'done', ownerAgentId: niu.id });
    expect(taskByTitle['页面验收']).toMatchObject({ status: 'done', ownerAgentId: hua.id });
    expect(taskByTitle['接口联调']).toMatchObject({ status: 'done', ownerAgentId: qiang.id });

    // Main conversation carries the broadcast everyone must know.
    const mainNiu = officeMessages.find((m) => msgText(m).includes(T.broadcast) && !m.threadRootId);
    expect(mainNiu, 'Leader main broadcast missing').toBeTruthy();
    expect(mainNiu.authorId).toBe(zhou.id);

    /* --------------------- fake-script saved / wake evidence ----------------- */
    const state = readFakeState(iso.state.nodeDataDir);

    // 阿牛 stuck while Leader was in the Leader room; Leader was still woken,
    // read the reason + the right thread, then returned to the team room.
    const leaderAtStuck = state.unwrap('卡住时Leader');
    expect(leaderAtStuck.currentRoomId).toBe(leader.roomId);
    expect(leaderAtStuck.currentRoomId).not.toBe(officeRoomId);
    const stuckThreadRead = state.unwrap('卡住线程');
    expect(messageTexts(stuckThreadRead.messages)).toContain(T.niuStuck);
    expect(messageTexts(stuckThreadRead.messages)).toContain(T.niuQuestion);
    const leaderAfterSolve = state.unwrap('解决后Leader');
    expect(leaderAfterSolve.currentRoomId).toBe(officeRoomId);

    // 阿花's invite thread read shows the earlier back-and-forth.
    const huaReadNiuThread = state.unwrap('阿花读牛线程');
    const huaReadText = messageTexts(huaReadNiuThread.messages);
    for (const marker of [T.rootNiu, T.niuQuestion, T.niuAnswer, T.niuStuck, T.leaderSolve]) {
      expect(huaReadText).toContain(marker);
    }

    // Each Niuma's visible history: never anything from another thread,
    // except 阿花 (invited into 阿牛's thread) who sees only 阿牛's.
    const niuVisible = messageTexts(state.unwrap('阿牛可见').messages);
    const huaVisible = messageTexts(state.unwrap('阿花可见').messages);
    const qiangVisible = messageTexts(state.unwrap('阿强可见').messages);
    for (const marker of [T.rootNiu, T.niuQuestion, T.niuStuck, T.leaderSolve, T.niuHandback, T.broadcast]) {
      expect(niuVisible).toContain(marker);
    }
    for (const foreign of [T.rootHua, T.huaQuestion, T.huaAnswer, T.huaHandback, T.rootQiang, T.qiangQuestion, T.qiangHandback]) {
      expect(niuVisible, `阿牛 must not see 阿花/阿强 thread content: ${foreign}`).not.toContain(foreign);
    }
    for (const marker of [T.rootHua, T.huaQuestion, T.huaHandback, T.rootNiu, T.niuStuck, T.leaderSolve, T.reviewReply, T.broadcast]) {
      expect(huaVisible).toContain(marker);
    }
    for (const foreign of [T.rootQiang, T.qiangQuestion, T.qiangAnswer, T.qiangHandback]) {
      expect(huaVisible, `阿花 must not see 阿强 thread content: ${foreign}`).not.toContain(foreign);
    }
    for (const marker of [T.rootQiang, T.qiangQuestion, T.qiangAnswer, T.qiangHandback, T.qiangApprove, T.broadcast]) {
      expect(qiangVisible).toContain(marker);
    }
    for (const foreign of [
      T.rootNiu, T.niuQuestion, T.niuAnswer, T.niuStuck, T.leaderSolve, T.reviewReply, T.niuHandback,
      T.rootHua, T.huaQuestion, T.huaAnswer, T.huaHandback,
    ]) {
      expect(qiangVisible, `阿强 must never receive another thread: ${foreign}`).not.toContain(foreign);
    }

    // Wake logs: exact segments played; 阿强 has only its own four wakes and
    // never woke for anyone else's thread message.
    const log = readFakeScriptLog(iso.state.nodeDataDir);
    const wakesFor = (agent) =>
      log.filter((row) => row.type === 'wake' && row.agent === agent).map((row) => row.segment);
    expect(wakesFor('小周')).toEqual([1, 2, 3, 4, 5, 6, 7, 8, 9]);
    const niuWakes = wakesFor('阿牛');
    if (niuWakes.length !== 6) {
      // Keep diagnostics for a tolerated extra wake (should be rare); the
      // trailing read segments absorb it without weakening visibility checks.
      console.warn('F7 阿牛 extra wakes:', JSON.stringify(log.filter((row) => row.type === 'wake' && row.agent === '阿牛')));
    }
    expect(niuWakes.length).toBeGreaterThanOrEqual(6);
    expect(niuWakes.length).toBeLessThanOrEqual(9);
    expect(niuWakes).toEqual(Array.from({ length: niuWakes.length }, (_, i) => i + 1));
    // The new 【派工】 dispatch anchor message may coalesce with the @派活 wake
    // (7/4 wakes) or arrive as its own wake (8/5 wakes), and a timing split can
    // add one more 阿强 wake (6). All of 4..6 are valid; the trailing
    // read+save segments make the broadcast visible in every case.
    const huaWakes = wakesFor('阿花');
    expect(huaWakes.length).toBeGreaterThanOrEqual(7);
    expect(huaWakes.length).toBeLessThanOrEqual(8);
    expect(huaWakes).toEqual(Array.from({ length: huaWakes.length }, (_, i) => i + 1));
    const qiangSegmentWakes = wakesFor('阿强');
    expect(qiangSegmentWakes.length).toBeGreaterThanOrEqual(4);
    expect(qiangSegmentWakes.length).toBeLessThanOrEqual(6);
    expect(qiangSegmentWakes).toEqual(Array.from({ length: qiangSegmentWakes.length }, (_, i) => i + 1));
    const qiangWakes = log.filter((row) => row.type === 'wake' && row.agent === '阿强');
    for (const row of qiangWakes) {
      expect(row.ok).toBe(true);
      for (const foreign of [T.niuStuck, 'JSONL', '复核', 'flush', T.rootNiu, T.rootHua]) {
        expect(row.text || '', `阿强 wake must not carry other thread: ${foreign}`).not.toContain(foreign);
      }
    }
    // 阿花's invite wake carried both the thread root and 阿花's mention batch
    // (2 messages), and she was not woken by other threads beyond that.
    const huaInviteWake = log.find(
      (row) => row.type === 'wake' && row.agent === '阿花' && String(row.text || '').includes('unread=2'),
    );
    expect(huaInviteWake && huaInviteWake.text).toContain('unread=2');
    // Leader's stuck wake (segment 5) was a thread-scoped delivery in the office.
    const leaderStuckWake = log.find((row) => row.type === 'wake' && row.agent === '小周' && row.segment === 5);
    expect(leaderStuckWake && leaderStuckWake.text).toContain(`thread=${rootNiu.id}`);
    for (const row of log) {
      if (row.type === 'wake' && ['小周', '阿牛', '阿花', '阿强'].includes(row.agent)) {
        expect(row.note, `${row.agent} must play every wake segment (note=${row.note})`).toBeUndefined();
      }
    }

    // Site: Leader ended back in the office after solving 阿牛's stuck point.
    const sites = await listSitesApi(hub);
    const siteById = Object.fromEntries(sites.map((row) => [row.agentId, row]));
    expect(siteById[zhou.id]?.currentRoomId).toBe(officeRoomId);

    /* --------------------------- Boss UI: threads ---------------------------- */
    await page.getByTestId('nav-leaders').click();
    await expect(page).toHaveURL(/\/rooms$/, { timeout: 10_000 });
    const teamRow = page.getByTestId('leader-row').filter({ hasText: '小周 的 Office' }).first();
    await expect(teamRow).toBeVisible({ timeout: 20_000 });
    await teamRow.click();
    await expect(page.getByTestId('room-name')).toHaveText('小周 的 Office', { timeout: 15_000 });

    const rootBubble = (marker) =>
      page.locator('.room-body [data-testid="message-item"]').filter({ hasText: marker }).first();
    for (const marker of [T.rootNiu, T.rootHua, T.rootQiang, T.broadcast]) {
      await expect(rootBubble(marker)).toBeVisible({ timeout: 20_000 });
    }
    for (const root of [rootNiu, rootHua, rootQiang]) {
      const bubble = page
        .locator('.room-body [data-testid="message-item"]')
        .filter({ hasText: msgText(root).split('\n')[0].slice(0, 12) })
        .first();
      await expect(bubble.getByTestId('thread-summary')).toBeVisible({ timeout: 15_000 });
    }

    // Open 阿牛's thread: ordered back-and-forth plus its Handback card.
    await rootBubble(T.rootNiu).getByTestId('thread-summary').click();
    const threadPanel = page.getByTestId('thread-panel');
    await expect(threadPanel).toBeVisible({ timeout: 10_000 });
    await expect(threadPanel.getByTestId('thread-root')).toContainText(T.rootNiu);
    const niuReplyTexts = await threadPanel.locator('[data-testid="thread-reply"]').allInnerTexts();
    expectInOrder(niuReplyTexts, [T.niuQuestion, T.niuAnswer, T.niuStuck, T.leaderSolve, T.niuHandback, T.niuApprove, T.reviewReply]);
    const niuHandbackCard = threadPanel.locator('[data-testid="request-card"][data-request-kind="handback"]');
    await expect(niuHandbackCard).toHaveCount(1);
    await expect(niuHandbackCard).toHaveAttribute('data-request-status', 'approved');
    await expect(threadPanel.locator('[data-testid="decision-card"][data-approve="true"]').first()).toBeVisible({ timeout: 10_000 });
    // Not the other threads' messages.
    const niuThreadFull = (await threadPanel.innerText()).toString();
    expect(niuThreadFull).not.toContain(T.huaHandback);
    expect(niuThreadFull).not.toContain(T.qiangHandback);

    // 阿花's thread is separate.
    await rootBubble(T.rootHua).getByTestId('thread-summary').click();
    await expect(threadPanel.getByTestId('thread-root')).toContainText(T.rootHua);
    const huaReplyTexts = await threadPanel.locator('[data-testid="thread-reply"]').allInnerTexts();
    expectInOrder(huaReplyTexts, [T.huaQuestion, T.huaAnswer, T.huaHandback, T.huaApprove]);
    const huaThreadFull = (await threadPanel.innerText()).toString();
    expect(huaThreadFull).not.toContain(T.niuStuck);
    expect(huaThreadFull).not.toContain(T.qiangHandback);

    // 阿强's thread is separate and has no trace of the others.
    await rootBubble(T.rootQiang).getByTestId('thread-summary').click();
    await expect(threadPanel.getByTestId('thread-root')).toContainText(T.rootQiang);
    const qiangReplyTexts = await threadPanel.locator('[data-testid="thread-reply"]').allInnerTexts();
    expectInOrder(qiangReplyTexts, [T.qiangQuestion, T.qiangAnswer, T.qiangHandback, T.qiangApprove]);
    const qiangThreadFull = (await threadPanel.innerText()).toString();
    expect(qiangThreadFull).not.toContain(T.niuStuck);
    expect(qiangThreadFull).not.toContain(T.reviewReply);
    expect(qiangThreadFull).not.toContain(T.huaHandback);

    expect(pageErrors).toEqual([]);
  } finally {
    await iso.stop();
  }
});
