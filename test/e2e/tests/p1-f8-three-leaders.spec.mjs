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
  getCoSApi,
  listMessagesApi,
  listRoomsApi,
  listSitesApi,
  mcpTool,
  mcpToolError,
  openApp,
  readFakeScriptLog,
  sleep,
  startIsolatedHub,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 12 T2 — PRD 7.3 P1 F8「CoS 同时应付三位 Leader」from a pristine Hub.
//
// The script (`test/e2e/scripts/p1-f8-three-leaders.yaml`) plays the busy CoS
// (asks three Leaders, waits) and the three Leaders (two reply directly, one
// seats in its team room so CoS's ask reaches it as a notice); Boss drives a
// real browser: sends the busy message in CoS Chat and switches pages while
// CoS is busy. The post-notice CoS overlap (对方补了一句 -> NOT_CAUGHT_UP ->
// retry succeeds) is driven with CoS's real MCP token because the fake script
// has no branch/retry step.

const here = path.dirname(fileURLToPath(import.meta.url));
const f8Script = path.resolve(here, '../scripts/p1-f8-three-leaders.yaml');

const BOSS_BUSY = '你先忙一下，我翻翻页面';
const ZHOU_SUPPLEMENT = '刚才忘了说，测试也过了';
const CHEN_SECOND = '补充：三家都验收了';

function msgText(message) {
  return (message?.content || [])
    .map((part) => (typeof part === 'string' ? part : ''))
    .filter(Boolean)
    .join(' ');
}

function collapse(value) {
  return String(value).replace(/\s+/g, ' ').trim();
}

function renderNotice(summary) {
  const lines = [];
  const rooms = summary?.rooms || [];
  const system = summary?.system || [];
  if (rooms.length) {
    lines.push(`unread - ${rooms.length}`);
    for (const room of rooms) lines.push(`- ${room.name} (${room.unread}): ${room.latest}`);
  }
  if (system.length) {
    lines.push(`system - ${system.length}`);
    for (const line of system) lines.push(`- ${line}`);
  }
  return lines.join('\n');
}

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

function cosWakes(nodeDataDir) {
  return readFakeScriptLog(nodeDataDir).filter((row) => row.type === 'wake' && row.agent === 'CoS');
}

async function sendInCosChat(page, text) {
  const cosChat = page.locator('[data-testid="cos-chat"]');
  if (!(await cosChat.isVisible().catch(() => false))) {
    await page.getByTestId('cos-chat-toggle').click();
  }
  await expect(cosChat).toBeVisible({ timeout: 20_000 });
  const composer = cosChat.locator('[data-testid="chat-composer"]');
  const send = cosChat.locator('[data-testid="chat-send"]');
  await expect(composer).toBeVisible();
  await composer.fill(text);
  await expect(send).toBeEnabled();
  await send.click();
  await expect(
    cosChat.locator('[data-testid="message-item"]').filter({ hasText: text }).first(),
  ).toBeVisible({ timeout: 20_000 });
  return cosChat;
}

test('P1 F8: CoS busy with three Leaders — one notice, notice_list matches, overlap retry, unread reminder only on new message', async ({ page }) => {
  test.setTimeout(150_000);
  const iso = await startIsolatedHub({
    env: {
      AG_E2E_FAKE_RUNTIME: '1',
      AG_FAKE_SCRIPT: f8Script,
      AG_FAKE_SCRIPT_SPEED: '1',
    },
  });
  const hub = iso.hub;
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  try {
    /* ------------------------------ preparation ------------------------------ */
    const cos = await createCoSApi(hub, { runtime: 'fake', name: '小秘' });
    expect(cos.token).toBeTruthy();
    const patched = await apiFetch(hub, '/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify({ onboarding: { completed: true }, autogit: { enabled: true } }),
    });
    expect(patched.status).toBe(200);
    await waitUntilApi(async () => {
      const meta = await apiFetch(hub, '/api/v1/meta');
      return meta.body?.data?.onboardingCompleted === true;
    }, { timeout: 10_000, message: 'onboarding completed' });
    // Onboarding kickoff wakes CoS segment 1 (greeting); wait for it.
    await waitForFakeScriptLog(iso.state.nodeDataDir, (rows) =>
      rows.some((row) => row.type === 'step' && row.ok === true && row.agent === 'CoS' && row.segment === 1 && row.tool === 'room_say'),
    { timeout: 20_000, message: 'CoS kickoff greeting' });

    const project = await createProjectApi(hub, '三个房间项目', '给 Boss 翻页面用');
    const zhou = await createLeaderApi(hub, { name: '小周', slug: 'xiao-zhou', runtime: 'fake' });
    const lin = await createLeaderApi(hub, { name: '小林', slug: 'xiao-lin', runtime: 'fake' });
    const chen = await createLeaderApi(hub, { name: '小陈', slug: 'xiao-chen', runtime: 'fake' });
    expect(zhou.token && lin.token && chen.token).toBeTruthy();

    // 小陈 is seated in its team room (office): CoS's ask in 小陈's Leader room
    // is not direct-delivered; idle 小陈 gets a notice.
    const chenRooms = await listRoomsApi(hub, `?agentId=${encodeURIComponent(chen.agentId)}`);
    const officeRoom = chenRooms.find((summary) => summary.room?.kind === 'office');
    expect(officeRoom, `小陈 office room missing: ${JSON.stringify(chenRooms.map((s) => s.room))}`).toBeTruthy();
    await mcpTool(hub, chen.token, 'room_enter', { roomId: officeRoom.room.id });
    await waitUntilApi(async () => {
      const sites = await listSitesApi(hub);
      const byId = Object.fromEntries(sites.map((row) => [row.agentId, row]));
      return (
        byId[chen.agentId]?.currentRoomId === officeRoom.room.id &&
        byId.cos?.currentRoomId === cos.roomId
      );
    }, { timeout: 10_000, message: '小陈 seated in office; CoS fixed in CoS Chat' });

    /* -------------------------- Boss UI while CoS busy ------------------------ */
    await openApp(page, { hub, path: '/rooms' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });

    // Boss sends the busy trigger in CoS Chat (real UI input), then collapses
    // the floating window so page switching is not blocked by it.
    const cosChat = await sendInCosChat(page, BOSS_BUSY);
    await cosChat.locator('[data-testid="cos-chat-collapse"]').click();
    await expect(cosChat).toBeHidden({ timeout: 5_000 });
    // Boss keeps switching pages while CoS is busy; CoS site must stay CoS Chat.
    await page.getByTestId('nav-projects').click();
    await expect(page).toHaveURL(/\/projects$/, { timeout: 5_000 });
    await page.locator('[data-testid="project-row"]').filter({ hasText: '三个房间项目' }).first().click();
    await expect(page).toHaveURL(new RegExp(`/projects/${project.id}/issues$`), { timeout: 5_000 });
    await expect(page.getByTestId('project-title')).toHaveText('三个房间项目', { timeout: 10_000 });
    await page.getByTestId('nav-leaders').click();
    await expect(page).toHaveURL(/\/rooms$/, { timeout: 5_000 });
    await page.getByTestId('leader-row').filter({ hasText: '小周' }).filter({ hasNotText: '团队' }).first().click();
    await expect(page.getByTestId('room-name')).toHaveText('小周', { timeout: 5_000 });
    await page.getByTestId('nav-projects').click();
    await expect(page).toHaveURL(/\/projects$/, { timeout: 5_000 });
    await page.getByTestId('nav-leaders').click();
    await expect(page).toHaveURL(/\/rooms$/, { timeout: 5_000 });

    // While CoS is still busy: all three Leaders have replied, CoS is running,
    // and nobody pushed a notice/interrupted CoS.
    await waitUntilApi(async () => {
      const [zhouMsgs, linMsgs, chenMsgs] = await Promise.all([
        listMessagesApi(hub, zhou.roomId),
        listMessagesApi(hub, lin.roomId),
        listMessagesApi(hub, chen.roomId),
      ]);
      return (
        zhouMsgs.some((m) => msgText(m).includes('进度正常')) &&
        linMsgs.some((m) => msgText(m).includes('格式定了吗')) &&
        chenMsgs.some((m) => msgText(m).includes('五家看完三家'))
      );
    }, { timeout: 8_000, message: 'three Leader replies while CoS busy' });
    const cosWhileBusy = await getCoSApi(hub);
    expect(cosWhileBusy?.agent?.status, 'CoS must still be busy while Leaders reply').toBe('running');
    const wakesWhileBusy = cosWakes(iso.state.nodeDataDir);
    expect(wakesWhileBusy.some((row) => (row.text || '').startsWith('unread -')), 'busy CoS must not be interrupted by a notice').toBe(false);
    expect(wakesWhileBusy).toHaveLength(2);

    // Site stays CoS Chat after CoS spoke in all three Leader rooms, even while
    // Boss kept switching pages.
    const sitesBusy = await listSitesApi(hub);
    const siteById = Object.fromEntries(sitesBusy.map((row) => [row.agentId, row]));
    expect(siteById.cos?.currentRoomId).toBe(cos.roomId);

    /* -------------------- one notice after CoS becomes idle ------------------- */
    await waitForFakeScriptLog(iso.state.nodeDataDir, (rows) => {
      const notice = rows.find(
        (row) => row.type === 'wake' && row.agent === 'CoS' && (row.text || '').startsWith('unread - 3'),
      );
      const noticeListStep = rows.some(
        (row) => row.type === 'step' && row.ok === true && row.agent === 'CoS' && row.segment === 3 && row.tool === 'notice_list',
      );
      const reads = rows.filter(
        (row) => row.type === 'step' && row.ok === true && row.agent === 'CoS' && row.segment === 3 && row.tool === 'room_read',
      );
      return Boolean(notice) && noticeListStep && reads.length >= 2;
    }, { timeout: 30_000, message: 'CoS notice push + notice_list + two room reads' });

    const allWakes = cosWakes(iso.state.nodeDataDir);
    const noticeWakes = allWakes.filter((row) => (row.text || '').startsWith('unread - 3'));
    expect(noticeWakes).toHaveLength(1);
    const noticePush = noticeWakes[0];

    // notice_list output (saved by the script) and the pushed notice are the
    // exact same unified Notice, rendered by the same code.
    const state = readFakeState(iso.state.nodeDataDir);
    const noticeList = state.unwrap('通知');
    expect(noticeList.rooms).toHaveLength(3);
    expect(collapse(renderNotice(noticeList))).toBe(noticePush.text);
    expect(noticePush.text).not.toContain('system -');

    const latestByName = Object.fromEntries(noticeList.rooms.map((room) => [room.name, room]));
    expect(Object.keys(latestByName).sort()).toEqual(['小周', '小林', '小陈'].sort());
    expect(latestByName['小周']).toMatchObject({ room: zhou.roomId, unread: 1, latest: '进度正常' });
    expect(latestByName['小林']).toMatchObject({ room: lin.roomId, unread: 1, latest: '格式定了吗' });
    expect(latestByName['小陈']).toMatchObject({ room: chen.roomId, unread: 1, latest: '五家看完三家' });
    for (const room of noticeList.rooms) {
      // latest is plain text under 10 characters and never a card placeholder.
      expect(Array.from(room.latest).length, `latest for ${room.name}`).toBeLessThan(10);
      expect(room.latest).not.toMatch(/[\[\]{}]/);
      expect(room.latest).not.toContain('link');
    }
    // notice_list after reading two rooms drops them; only 小陈 remains unread.
    const noticeAfterReads = await mcpTool(hub, cos.token, 'notice_list', {});
    expect(noticeAfterReads.rooms).toHaveLength(1);
    expect(noticeAfterReads.rooms[0]).toMatchObject({ room: chen.roomId, name: '小陈', unread: 1, latest: '五家看完三家' });
    expect(noticeAfterReads.rooms.map((r) => r.room)).not.toContain(zhou.roomId);
    expect(noticeAfterReads.rooms.map((r) => r.room)).not.toContain(lin.roomId);

    // 小陈 (in its team room) was woken by a notice, not a direct delivery;
    // 小周/小林 were direct-delivered in their Leader room.
    const chenWakes = readFakeScriptLog(iso.state.nodeDataDir).filter((row) => row.type === 'wake' && row.agent === '小陈');
    expect(chenWakes.length).toBeGreaterThanOrEqual(1);
    expect(chenWakes[0].text).toContain('unread - 1');
    expect(chenWakes[0].text).toContain('小秘 (1): 汇报一下');
    const zhouWakes = readFakeScriptLog(iso.state.nodeDataDir).filter((row) => row.type === 'wake' && row.agent === '小周');
    expect(zhouWakes[0].text.startsWith('[agent-groups delivery]')).toBe(true);

    /* ------------------ overlap: 小周 added one more sentence ---------------- */
    const supplement = await waitUntilApi(async () => {
      const msgs = await listMessagesApi(hub, zhou.roomId);
      return msgs.find((m) => msgText(m).includes(ZHOU_SUPPLEMENT)) || null;
    }, { timeout: 20_000, message: '小周 supplement arrives while CoS is about to reply' });
    const beforeBlocked = await listMessagesApi(hub, zhou.roomId);
    const seqBeforeBlocked = Math.max(...beforeBlocked.map((m) => m.seq));

    const blocked = await mcpToolError(hub, cos.token, 'room_say', {
      roomId: zhou.roomId,
      messages: [{ kind: 'text', content: ['以最后改的为准，测试结果也发我。'] }],
    });
    expect(blocked.ok).toBe(false);
    expect(blocked.code).toBe('NOT_CAUGHT_UP');
    const errPayload = blocked.raw?.result?.structuredContent?.error;
    expect(errPayload?.code).toBe('NOT_CAUGHT_UP');
    const detailMessages = errPayload?.details?.messages || [];
    const returnedSupplement = detailMessages.find((m) => (m.text || '').includes(ZHOU_SUPPLEMENT));
    expect(returnedSupplement, `NOT_CAUGHT_UP must return 小周's new sentence: ${JSON.stringify(errPayload)}`).toBeTruthy();
    expect(returnedSupplement.seq).toBe(supplement.seq);

    // The blocked batch was NOT sent.
    const afterBlocked = await listMessagesApi(hub, zhou.roomId);
    expect(afterBlocked).toHaveLength(beforeBlocked.length);
    expect(Math.max(...afterBlocked.map((m) => m.seq))).toBe(seqBeforeBlocked);

    // Retry the same message: now it succeeds.
    const retried = await mcpTool(hub, cos.token, 'room_say', {
      roomId: zhou.roomId,
      messages: [{ kind: 'text', content: ['以最后改的为准，测试结果也发我。'] }],
    });
    expect(retried.messages).toHaveLength(1);
    expect(msgText(retried.messages[0])).toContain('以最后改的为准，测试结果也发我。');
    const afterRetry = await listMessagesApi(hub, zhou.roomId);
    const replyMsg = afterRetry.find((m) => m.id === retried.messages[0].id);
    expect(replyMsg).toBeTruthy();
    expect(replyMsg.authorKind).toBe('cos');
    expect(replyMsg.seq).toBeGreaterThan(supplement.seq);

    // Reading/replying off-site never moved CoS away from CoS Chat.
    const sitesAfterReply = await listSitesApi(hub);
    const siteAfterById = Object.fromEntries(sitesAfterReply.map((row) => [row.agentId, row]));
    expect(siteAfterById.cos?.currentRoomId).toBe(cos.roomId);

    // After the reply, notice_list has only 小陈 left.
    const noticeAfterReply = await mcpTool(hub, cos.token, 'notice_list', {});
    expect(noticeAfterReply.rooms.map((r) => r.room)).toEqual([chen.roomId]);

    /* --------- unread room does not re-notify; new message notifies once ------ */
    await waitForFakeScriptLog(iso.state.nodeDataDir, (rows) =>
      rows.some((row) => row.type === 'step' && row.ok === true && row.agent === 'CoS' && row.segment === 3 && row.tool === 'no_reply'),
    { timeout: 25_000, message: 'CoS finishes the notice turn and goes idle' });
    const wakeCountIdle = cosWakes(iso.state.nodeDataDir).length;
    await sleep(2500);
    expect(cosWakes(iso.state.nodeDataDir).length, 'unread 小陈 must not be reminded again on idle').toBe(wakeCountIdle);

    await waitUntilApi(async () => {
      const msgs = await listMessagesApi(hub, chen.roomId);
      return msgs.some((m) => msgText(m).includes(CHEN_SECOND));
    }, { timeout: 20_000, message: '小陈 sends a new message later' });

    const rowsAfter = await waitForFakeScriptLog(iso.state.nodeDataDir, (rows) => {
      const cosRows = rows.filter((row) => row.type === 'wake' && row.agent === 'CoS');
      return cosRows.some((row) => (row.text || '').startsWith('unread - 1') && (row.text || '').includes(CHEN_SECOND));
    }, { timeout: 20_000, message: 'new notice push for 小陈 only' });
    const finalNotice = rowsAfter
      .filter((row) => row.type === 'wake' && row.agent === 'CoS')
      .find((row) => (row.text || '').includes(CHEN_SECOND));
    expect(finalNotice.text).toBe(collapse(`unread - 1 - 小陈 (2): ${CHEN_SECOND}`));
    expect(Array.from(CHEN_SECOND).length).toBeLessThan(10);
    const finalWakeCount = cosWakes(iso.state.nodeDataDir).length;
    expect(finalWakeCount).toBe(wakeCountIdle + 1);
    // The scripted CoS pulls notice_list again on the new-message wake: same
    // unified Notice as the push, only 小陈 (2) left.
    await waitForFakeScriptLog(iso.state.nodeDataDir, (rows) =>
      rows.some((row) => row.type === 'step' && row.ok === true && row.agent === 'CoS' && row.segment === 4 && row.tool === 'no_reply'),
    { timeout: 10_000, message: 'CoS finishes the new-message notice turn' });
    const noticeList2 = readFakeState(iso.state.nodeDataDir).unwrap('通知2');
    expect(noticeList2.rooms).toHaveLength(1);
    expect(noticeList2.rooms[0]).toMatchObject({ room: chen.roomId, name: '小陈', unread: 2, latest: CHEN_SECOND });
    expect(collapse(renderNotice(noticeList2))).toBe(finalNotice.text);
    await sleep(1500);
    expect(cosWakes(iso.state.nodeDataDir).length, 'a repeated notice on idle is not allowed').toBe(finalWakeCount);

    // Boss UI still shows the leader room conversation (real UI read-back).
    await page.getByTestId('leader-row').filter({ hasText: '小周' }).filter({ hasNotText: '团队' }).first().click();
    await expect(page.getByTestId('room-name')).toHaveText('小周', { timeout: 10_000 });
    await expect(page.locator('.room-body [data-testid="message-item"]').filter({ hasText: '报一下进度' }).first()).toBeVisible({ timeout: 10_000 });
    await expect(page.locator('.room-body [data-testid="message-item"]').filter({ hasText: ZHOU_SUPPLEMENT }).first()).toBeVisible({ timeout: 10_000 });
    await expect(page.locator('.room-body [data-testid="message-item"]').filter({ hasText: '以最后改的为准' }).first()).toBeVisible({ timeout: 10_000 });

    assertNoFakeScriptFailures(iso.state.nodeDataDir);
    expect(pageErrors).toEqual([]);
  } finally {
    await iso.stop();
  }
});
