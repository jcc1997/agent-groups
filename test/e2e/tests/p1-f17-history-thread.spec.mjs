import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  assertNoFakeScriptFailures,
  createLeaderApi,
  ensureOnboardingCompleted,
  here,
  hideCosChat,
  listMessagesApi,
  mcpTool,
  openApp,
  postBossMessage,
  sleep,
  startIsolatedHub,
  waitUntilApi,
} from '../helpers.mjs';

// P1 F17: 在房间里翻旧消息、用 thread 聊 (PRD 7.3).
// Team room with 300 seeded messages. Open the deep link to #100, page older
// and newer in both directions without gaps/duplicates or scroll jumps, open
// a thread under #100 with rich replies (nested list, long code, wide table,
// image, literal <script>), restart the Hub, follow a ?thread=<reply> link
// back to a reply, verify main-conversation count/time, then receive a big
// image at the bottom and a new message while reading older history.

function crc32(buffer) {
  let crc = 0xffffffff;
  for (let i = 0; i < buffer.length; i += 1) {
    crc ^= buffer[i];
    for (let bit = 0; bit < 8; bit += 1) {
      crc = (crc >>> 1) ^ (0xedb88320 & -(crc & 1));
    }
  }
  return (crc ^ 0xffffffff) >>> 0;
}

function pngChunk(type, data) {
  const typeBuf = Buffer.from(type, 'ascii');
  const len = Buffer.alloc(4);
  len.writeUInt32BE(data.length, 0);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(Buffer.concat([typeBuf, data])), 0);
  return Buffer.concat([len, typeBuf, data, crc]);
}

function makePng(width, height, rgb = [210, 120, 60]) {
  const stride = width * 3 + 1;
  const raw = Buffer.alloc(stride * height);
  for (let y = 0; y < height; y += 1) {
    const row = y * stride;
    raw[row] = 0;
    for (let x = 0; x < width; x += 1) {
      const offset = row + 1 + x * 3;
      raw[offset] = (rgb[0] + x) % 256;
      raw[offset + 1] = (rgb[1] + y) % 256;
      raw[offset + 2] = rgb[2];
    }
  }
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8;
  ihdr[9] = 2;
  ihdr[10] = 0;
  ihdr[11] = 0;
  ihdr[12] = 0;
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    pngChunk('IHDR', ihdr),
    pngChunk('IDAT', zlib.deflateSync(raw)),
    pngChunk('IEND', Buffer.alloc(0)),
  ]);
}

function formatClock(ts) {
  if (!ts) return '';
  const date = new Date(ts);
  if (Number.isNaN(date.getTime())) return ts;
  return new Intl.DateTimeFormat('zh-CN', {
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  }).format(date);
}

async function uploadImage(hub, buffer) {
  const res = await fetch(`${hub.baseURL}/api/v1/images`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${hub.token}` },
    body: buffer,
  });
  const body = await res.json();
  if (!res.ok || body?.ok !== true) {
    throw new Error(`upload image failed: HTTP ${res.status} ${JSON.stringify(body)}`);
  }
  return body.data;
}

async function setAgentStopped(hub, agentId, stopped) {
  const res = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(agentId)}/${stopped ? 'stop' : 'start'}`, {
    method: 'POST',
    body: '{}',
  });
  expect(res.status).toBe(200);
}

async function mainMessages(page) {
  return page.locator('.room-body [data-testid="message-item"][data-message-id]');
}

async function renderedMainIds(page) {
  return page
    .locator('.room-body [data-testid="message-item"][data-message-id]')
    .evaluateAll((els) => els.map((el) => el.getAttribute('data-message-id')));
}

async function scrollRoomTo(page, mode) {
  await page.evaluate((target) => {
    const body = document.querySelector('.room-body');
    if (!body) return;
    if (target === 'top') body.scrollTop = 0;
    else if (target === 'bottom') body.scrollTop = body.scrollHeight;
    else body.scrollTop = Math.max(0, body.scrollHeight - body.clientHeight - Number(target));
    body.dispatchEvent(new Event('scroll'));
  }, mode);
}

async function collapseCosChat(page) {
  await hideCosChat(page);
}

// Clicks the transient "load earlier/later" control without hanging when the
// message list re-renders or something overlays the button mid-click: retries
// briefly and then invokes the current DOM node's own click handler.
async function clickLoadMore(page, testId) {
  const deadline = Date.now() + 15_000;
  let lastErr;
  while (Date.now() < deadline) {
    const locator = page.getByTestId(testId);
    if ((await locator.count()) === 0) return false;
    const btn = locator.first();
    if (await btn.isDisabled().catch(() => true)) {
      await page.waitForTimeout(50);
      continue;
    }
    try {
      await btn.click({ timeout: 2_500 });
      return true;
    } catch (err) {
      lastErr = err;
      // Re-render/overlay raced the pointer click; click the live DOM node.
      // Use a bare DOM lookup (no locator auto-wait): the control may already
      // be gone because the click landed and the page loaded to the start.
      const clicked = await page.evaluate((id) => {
        const el = document.querySelector(`[data-testid="${id}"]`);
        if (!el || el.disabled) return false;
        el.click();
        return true;
      }, testId);
      if (clicked) return true;
      await page.waitForTimeout(50);
    }
  }
  // The control vanishing mid-click means there is nothing more to load.
  if ((await page.getByTestId(testId).count()) === 0) return false;
  throw new Error(`click ${testId} failed: ${lastErr?.message || lastErr}`);
}

async function roomScrollMetrics(page) {
  return page.evaluate(() => {
    const body = document.querySelector('.room-body');
    const doc = document.documentElement;
    return {
      scrollTop: body.scrollTop,
      scrollHeight: body.scrollHeight,
      clientHeight: body.clientHeight,
      distanceFromBottom: body.scrollHeight - body.scrollTop - body.clientHeight,
      bodyTop: body.getBoundingClientRect().top,
      bodyBottom: body.getBoundingClientRect().bottom,
      viewport: window.innerWidth,
      documentWidth: doc.scrollWidth,
    };
  });
}

async function expectNoHorizontalOverflow(page, scope) {
  const doc = await page.evaluate(() => ({
    viewport: window.innerWidth,
    documentWidth: document.documentElement.scrollWidth,
  }));
  expect(doc.documentWidth).toBeLessThanOrEqual(doc.viewport + 1);
  const box = await scope.evaluate((element) => {
    const rect = element.getBoundingClientRect();
    return { left: rect.left, right: rect.right, width: rect.width, viewport: window.innerWidth };
  });
  expect(box.width).toBeGreaterThan(0);
  expect(box.left).toBeGreaterThanOrEqual(-1);
  expect(box.right).toBeLessThanOrEqual(box.viewport + 1);
}

test('P1 F17 history paging, thread rich content, Hub restart deep link and live arrivals', async ({ page }) => {
  test.setTimeout(240_000);
  const scriptPath = path.join(here, 'scripts', 'p1-f17.yaml');
  const env = { AG_FAKE_SCRIPT: scriptPath, AG_FAKE_SCRIPT_SPEED: '1' };
  let instance = await startIsolatedHub({ env });
  let hub = instance.hub;
  const dataDir = hub.dataDir;
  const port = hub.port;
  const token = hub.token;
  const nodeDataDir = `${dataDir}-node`;
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(String(err?.stack || err)));

  try {
    /* ------------------------------ setup ------------------------------ */
    await ensureOnboardingCompleted(hub);
    const leader = await createLeaderApi(hub, { name: '小周' });
    const who = await mcpTool(hub, leader.token, 'whoami', {});
    const office = (who.rooms || []).find((room) => String(room.kind).toLowerCase() === 'office');
    expect(office?.id).toBeTruthy();
    const officeId = office.id;
    const spawned = await mcpTool(hub, leader.token, 'worker_spawn', {
      name: '阿牛',
      prompt: '负责团队房间里的复核与富内容回复。',
    });
    const niumaId = spawned.agent?.id;
    const niumaToken = spawned.token;
    expect(niumaId).toBeTruthy();
    expect(niumaToken).toBeTruthy();
    expect(spawned.roomId).toBe(officeId);

    // Leader sits in the team room so scripted room_read/room_say use it.
    await mcpTool(hub, leader.token, 'room_enter', { roomId: officeId });

    // Stop both runtimes while seeding so the 300 historical messages do not
    // consume the fake-script reply segments.
    await setAgentStopped(hub, leader.agentId, true);
    await setAgentStopped(hub, niumaId, true);
    await waitUntilApi(async () => {
      const a = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(leader.agentId)}`);
      const b = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(niumaId)}`);
      return a.body?.data?.agent?.status === 'stopped' && b.body?.data?.agent?.status === 'stopped';
    }, { timeout: 15_000, message: 'leader and niuma stopped for seeding' });

    const seeded = [];
    for (let i = 1; i <= 300; i += 1) {
      const text = `历史消息 #${i} F17-${String(i).padStart(3, '0')}`;
      // #100 mentions both members so Niuma can read it as the thread root.
      const msg = await postBossMessage(
        hub,
        officeId,
        i === 100 ? { text, mentions: [leader.agentId, niumaId] } : text,
      );
      seeded.push(msg);
    }
    expect(seeded).toHaveLength(300);
    expect(seeded.map((m) => m.seq)).toEqual(Array.from({ length: 300 }, (_, i) => i + 1));
    const msg100 = seeded[99];
    expect(msg100.seq).toBe(100);
    // Let the delivery coalescing window flush while both agents are stopped,
    // so the seed history is never replayed as wakes when they start again.
    await sleep(1600);

    // Mark the seeded history read for both agents before starting them, so
    // the restart does not replay the backlog and consume script segments.
    for (let pageNo = 0; pageNo < 5; pageNo += 1) {
      const read = await mcpTool(hub, leader.token, 'room_read', { limit: 100 });
      if (!(read.messages || []).length) break;
    }
    for (let pageNo = 0; pageNo < 5; pageNo += 1) {
      const read = await mcpTool(hub, niumaToken, 'room_read', { limit: 100 });
      if (!(read.messages || []).length) break;
    }

    await setAgentStopped(hub, leader.agentId, false);
    await setAgentStopped(hub, niumaId, false);
    await waitUntilApi(async () => {
      const a = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(leader.agentId)}`);
      const b = await apiFetch(hub, `/api/v1/agents/${encodeURIComponent(niumaId)}`);
      return ['idle', 'busy'].includes(a.body?.data?.agent?.status)
        && ['idle', 'busy'].includes(b.body?.data?.agent?.status);
    }, { timeout: 15_000, message: 'leader and niuma started after seeding' });

    /* ---------------------- 1. deep link to #100 ----------------------- */
    await openApp(page, { hub, path: '/rooms' });
    await page.goto(
      `${hub.baseURL}/rooms/${encodeURIComponent(officeId)}#msg-${encodeURIComponent(msg100.id)}`,
      { waitUntil: 'domcontentloaded' },
    );
    const roomBody = page.locator('.room-body');
    const target100 = page.locator(`.room-body [data-message-id="${msg100.id}"]`);
    // The #msg-<id> deep-link flash class lasts only ~1.4s and can expire
    // while the shell loads and the CoS chat collapses; start waiting for it
    // right away instead of after those awaits.
    const targetFlash = expect(target100).toHaveClass(/is-msg-target/, { timeout: 25_000 });
    await expect(page.getByTestId('chat-composer').filter({ visible: true }).first()).toBeVisible({ timeout: 25_000 });
    await collapseCosChat(page);
    await expect(target100).toBeVisible({ timeout: 25_000 });
    await targetFlash;

    const items = await mainMessages(page);
    await expect(items).toHaveCount(51, { timeout: 15_000 });
    expect(await renderedMainIds(page)).toEqual(seeded.slice(74, 125).map((m) => m.id));

    // The target is scrolled into view (smooth scroll), not left off-screen.
    const targetGeom = () => page.evaluate((id) => {
      const body = document.querySelector('.room-body');
      const el = document.querySelector(`.room-body [data-message-id="${id}"]`);
      const b = body.getBoundingClientRect();
      const r = el.getBoundingClientRect();
      return { bodyTop: b.top, bodyBottom: b.bottom, top: r.top, bottom: r.bottom };
    }, msg100.id);
    await expect.poll(async () => {
      const g = await targetGeom();
      return g.top >= g.bodyTop - 1 && g.bottom <= g.bodyBottom + 1;
    }, { timeout: 10_000 }).toBe(true);

    /* -------------------- 2. page towards both ends -------------------- */
    const anchorId = seeded[74].id; // seq 75, first message of the around window
    // Scroll to the top like a reader would; the native scroll event asks for
    // one earlier page and the message under the top edge must not move.
    const beforeTop = await roomBody.evaluate((body, anchor) => {
      body.scrollTop = 0;
      const el = document.querySelector(`.room-body [data-message-id="${anchor}"]`);
      return el.getBoundingClientRect().top;
    }, anchorId);

    // Wait for one earlier page (seq 25..74) to arrive.
    await expect(page.locator(`.room-body [data-message-id="${seeded[24].id}"]`)).toBeAttached({ timeout: 15_000 });
    await expect
      .poll(async () => Math.abs(
        await page.locator(`.room-body [data-message-id="${anchorId}"]`).evaluate((el) => el.getBoundingClientRect().top) - beforeTop,
      ), { timeout: 10_000 })
      .toBeLessThan(2);
    expect(await renderedMainIds(page)).toEqual(seeded.slice(24, 125).map((m) => m.id));

    // Second earlier page reaches seq 1 and settles.
    const anchor25 = seeded[24].id;
    const beforeTop25 = await roomBody.evaluate((body, anchor) => {
      body.scrollTop = 0;
      const el = document.querySelector(`.room-body [data-message-id="${anchor}"]`);
      return el.getBoundingClientRect().top;
    }, anchor25);
    await expect(page.locator(`.room-body [data-message-id="${seeded[0].id}"]`)).toBeAttached({ timeout: 15_000 });
    await expect
      .poll(async () => Math.abs(
        await page.locator(`.room-body [data-message-id="${anchor25}"]`).evaluate((el) => el.getBoundingClientRect().top) - beforeTop25,
      ), { timeout: 10_000 })
      .toBeLessThan(2);
    await expect(page.getByTestId('load-earlier')).toHaveCount(0, { timeout: 10_000 });
    let ids = await renderedMainIds(page);
    expect(ids).toEqual(seeded.slice(0, 125).map((m) => m.id));

    // Newer direction: load later pages until the room end.
    for (let guard = 0; guard < 10; guard += 1) {
      const beforeCount = await items.count();
      if (!(await clickLoadMore(page, 'load-later'))) break;
      await expect
        .poll(async () => (await items.count()) > beforeCount || (await page.getByTestId('load-later').count()) === 0, { timeout: 15_000 })
        .toBeTruthy();
      await sleep(200);
    }
    await expect(page.getByTestId('load-later')).toHaveCount(0, { timeout: 10_000 });
    ids = await renderedMainIds(page);
    expect(ids).toHaveLength(300);
    expect(new Set(ids).size).toBe(300);
    expect(ids).toEqual(seeded.map((m) => m.id));

    /* ------------------- 3. open thread under #100 --------------------- */
    await target100.scrollIntoViewIfNeeded();
    await target100.hover();
    await target100.getByTestId('message-reply').click();
    await expect(page).toHaveURL(new RegExp(`[?&]thread=${encodeURIComponent(msg100.id)}`));
    const thread = page.getByTestId('thread-panel');
    await expect(thread).toBeVisible({ timeout: 15_000 });
    await expect(thread.getByTestId('thread-root-text')).toContainText('历史消息 #100');

    const bossThreadText = [
      '@阿牛 看一下这条 thread F17-BOSS-THREAD：<script>window.__agF17Xss = 1</script> 这段脚本只是文字。',
    ].join('');
    const threadComposer = thread.getByTestId('chat-composer');
    await expect(threadComposer).toBeVisible({ timeout: 15_000 });
    await threadComposer.fill(bossThreadText);
    await thread.getByTestId('chat-send').click();

    const replies = thread.locator('[data-testid="thread-reply"]');
    // Scripted Leader/Niuma replies may already have arrived by the time the
    // Boss reply renders; assert the Boss reply itself rather than total count.
    const bossReply = replies.filter({ hasText: 'F17-BOSS-THREAD' });
    await expect(bossReply).toHaveCount(1, { timeout: 15_000 });
    await expect(bossReply).toBeVisible({ timeout: 15_000 });
    await expect(bossReply.getByTestId('thread-reply-text')).toContainText('<script>window.__agF17Xss = 1</script>');
    await expect(bossReply.locator('script')).toHaveCount(0);
    expect(await page.evaluate(() => window.__agF17Xss)).toBeUndefined();

    // Fake-script replies from Leader (nested list + long code) and Niuma (wide table).
    const leaderReply = replies.filter({ hasText: 'F17-LEADER-RICH' });
    const niumaReply = replies.filter({ hasText: 'F17-NIUMA-RICH' });
    await expect(leaderReply).toBeVisible({ timeout: 25_000 });
    await expect(niumaReply).toBeVisible({ timeout: 25_000 });

    const leaderBody = leaderReply.getByTestId('thread-reply-text');
    await expect(leaderBody.locator('ul ul li').first()).toBeVisible();
    await expect(leaderBody.locator('ul ul ul li')).toContainText('第三层要点一');
    await expect(leaderBody.locator('pre code')).toContainText('veryLongThreadIdentifier');
    const codeBox = await leaderBody.locator('pre').evaluate((el) => {
      const r = el.getBoundingClientRect();
      return {
        left: r.left,
        right: r.right,
        width: r.width,
        scrollWidth: el.scrollWidth,
        clientWidth: el.clientWidth,
        viewport: window.innerWidth,
      };
    });
    expect(codeBox.width).toBeGreaterThan(0);
    expect(codeBox.left).toBeGreaterThanOrEqual(-1);
    expect(codeBox.right).toBeLessThanOrEqual(codeBox.viewport + 1);
    expect(codeBox.scrollWidth).toBeGreaterThan(codeBox.clientWidth);

    const niumaBody = niumaReply.getByTestId('thread-reply-text');
    const tableBox = await niumaBody.locator('.md-table').evaluate((el) => {
      const r = el.getBoundingClientRect();
      return {
        left: r.left,
        right: r.right,
        scrollWidth: el.scrollWidth,
        clientWidth: el.clientWidth,
        viewport: window.innerWidth,
        columns: el.querySelectorAll('thead th').length,
      };
    });
    expect(tableBox.columns).toBe(8);
    expect(tableBox.left).toBeGreaterThanOrEqual(-1);
    expect(tableBox.right).toBeLessThanOrEqual(tableBox.viewport + 1);
    expect(tableBox.scrollWidth).toBeGreaterThan(tableBox.clientWidth);
    await expectNoHorizontalOverflow(page, thread);

    // Selecting text inside a reply must not trigger any thread/message action.
    const selectionBox = await leaderBody.boundingBox();
    expect(selectionBox).toBeTruthy();
    await page.mouse.move(selectionBox.x + 8, selectionBox.y + 10);
    await page.mouse.down();
    await page.mouse.move(selectionBox.x + Math.min(selectionBox.width - 8, 240), selectionBox.y + 10, { steps: 6 });
    await page.mouse.up();
    const selected = await page.evaluate(() => window.getSelection()?.toString() ?? '');
    expect(selected.length).toBeGreaterThan(0);
    await expect(thread).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`[?&]thread=${encodeURIComponent(msg100.id)}`));
    await expect(replies).toHaveCount(3);
    await page.evaluate(() => window.getSelection()?.removeAllRanges());

    // A thread image sent through the real composer file picker.
    const threadPng = makePng(360, 240, [40, 150, 200]);
    const chooserPromise = page.waitForEvent('filechooser');
    await thread.getByTestId('composer-attach').click();
    const chooser = await chooserPromise;
    await chooser.setFiles({ name: 'thread-shot.png', mimeType: 'image/png', buffer: threadPng });
    await expect(thread.getByTestId('composer-attachment')).toHaveCount(1);
    await threadComposer.fill('thread 图片 F17-THREAD-IMAGE');
    await thread.getByTestId('chat-send').click();
    await expect(replies).toHaveCount(4, { timeout: 15_000 });
    const imageReply = replies.filter({ hasText: 'F17-THREAD-IMAGE' });
    await expect(imageReply.getByTestId('msg-image')).toBeVisible({ timeout: 20_000 });
    await expect.poll(
      () => imageReply.getByTestId('msg-image').locator('img').getAttribute('src'),
      { timeout: 15_000 },
    ).toMatch(/^blob:/);
    await expectNoHorizontalOverflow(page, thread);

    // Persisted thread replies match the four UI replies.
    const afterThread = await listMessagesApi(hub, officeId, '?afterSeq=300&limit=100');
    const threadReplyRows = afterThread.filter((m) => m.threadRootId === msg100.id);
    expect(threadReplyRows).toHaveLength(4);
    const rowText = (m) => (Array.isArray(m.content) ? m.content.filter((part) => typeof part === 'string').join('\n') : '') || m.text || '';
    const targetReply = threadReplyRows.find((m) => rowText(m).includes('F17-LEADER-RICH'));
    expect(targetReply).toBeTruthy();
    expect(threadReplyRows[0].seq).toBe(301);
    expect(threadReplyRows[3].seq).toBe(304);
    for (const row of threadReplyRows) {
      await expect(thread.locator(`[data-reply-id="${row.id}"]`)).toHaveCount(1);
    }

    /* ----------------------- 4. restart the Hub ------------------------ */
    await instance.stop({ keepData: true });
    instance = await startIsolatedHub({ dataDir, port, token, env });
    hub = instance.hub;
    expect(hub.token).toBe(token);

    // Refresh the app, then follow the ?thread=<reply> link to a reply.
    await page.goto(`${hub.baseURL}/rooms/${encodeURIComponent(officeId)}`, { waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('chat-composer').filter({ visible: true }).first()).toBeVisible({ timeout: 25_000 });

    await page.goto(
      `${hub.baseURL}/rooms/${encodeURIComponent(officeId)}?thread=${encodeURIComponent(targetReply.id)}`,
      { waitUntil: 'domcontentloaded' },
    );
    // The thread-target highlight is transient (~1.4s) and can appear while
    // the CoS chat is still being collapsed, so start waiting immediately.
    const focusedReply = page.locator(
      `[data-testid="thread-panel"] [data-reply-id="${targetReply.id}"]`,
    );
    const threadTargetHighlight = expect(focusedReply).toHaveClass(/is-thread-target/, { timeout: 25_000 });
    await collapseCosChat(page);
    const thread2 = page.getByTestId('thread-panel');
    await expect(thread2).toBeVisible({ timeout: 25_000 });
    await expect(thread2.getByTestId('thread-missing')).toHaveCount(0);
    await expect(thread2.getByTestId('thread-root-text')).toContainText('历史消息 #100');
    await expect(thread2.locator('[data-testid="thread-reply"]')).toHaveCount(4, { timeout: 20_000 });
    await threadTargetHighlight;
    await expect(focusedReply.getByTestId('thread-reply-text')).toContainText('F17-LEADER-RICH');
    await expect(thread2.locator('[data-testid="thread-reply"]').filter({ hasText: 'F17-BOSS-THREAD' })).toBeVisible();
    await expect(thread2.locator('[data-testid="thread-reply"]').filter({ hasText: 'F17-NIUMA-RICH' })).toBeVisible();
    await expect(thread2.getByTestId('msg-image')).toBeVisible({ timeout: 20_000 });
    await expect(thread2.locator('script')).toHaveCount(0);
    expect(await page.evaluate(() => window.__agF17Xss)).toBeUndefined();

    // The linked reply scrolled into the viewport and highlighted.
    const focusedGeom = await focusedReply.evaluate((el) => {
      const r = el.getBoundingClientRect();
      return { top: r.top, bottom: r.bottom, height: window.innerHeight };
    });
    expect(focusedGeom.top).toBeGreaterThanOrEqual(-1);
    expect(focusedGeom.bottom).toBeLessThanOrEqual(focusedGeom.height + 1);
    await expectNoHorizontalOverflow(page, thread2);

    // Close the thread, load the whole main conversation and verify 300
    // top-level messages (thread replies excluded) with correct times.
    await thread2.getByTestId('thread-panel-close').click();
    await expect(thread2).toHaveCount(0, { timeout: 15_000 });
    await expect(page).not.toHaveURL(/[?&]thread=/);
    const items2 = await mainMessages(page);
    await expect.poll(async () => items2.count(), { timeout: 15_000 }).toBeGreaterThan(0);
    for (let guard = 0; guard < 10; guard += 1) {
      const before = await items2.count();
      if (!(await clickLoadMore(page, 'load-earlier'))) break;
      await expect
        .poll(async () => (await items2.count()) > before || (await page.getByTestId('load-earlier').count()) === 0, { timeout: 15_000 })
        .toBeTruthy();
    }
    for (let guard = 0; guard < 10; guard += 1) {
      const before = await items2.count();
      if (!(await clickLoadMore(page, 'load-later'))) break;
      await expect
        .poll(async () => (await items2.count()) > before || (await page.getByTestId('load-later').count()) === 0, { timeout: 15_000 })
        .toBeTruthy();
    }
    await expect(page.getByTestId('load-earlier')).toHaveCount(0, { timeout: 10_000 });
    await expect(page.getByTestId('load-later')).toHaveCount(0, { timeout: 10_000 });
    await expect(items2).toHaveCount(300, { timeout: 15_000 });
    const mainRows = await page
      .locator('.room-body [data-testid="message-item"][data-message-id]')
      .evaluateAll((els) => els.map((el) => ({
        id: el.getAttribute('data-message-id'),
        time: (el.querySelector('.msg-time')?.textContent || '').trim(),
      })));
    expect(mainRows.map((row) => row.id)).toEqual(seeded.map((m) => m.id));
    expect(new Set(mainRows.map((row) => row.id)).size).toBe(300);
    for (let i = 0; i < seeded.length; i += 1) {
      const expected = formatClock(seeded[i].createdAt || seeded[i].ts);
      if (expected) expect(mainRows[i].time).toBe(expected);
    }
    const rootItem = page.locator(`.room-body [data-message-id="${msg100.id}"]`);
    await expect(rootItem.getByTestId('thread-summary')).toContainText('4 条回复');

    /* --------------- 5. live: big image at the bottom ----------------- */
    await scrollRoomTo(page, 'bottom');
    await expect.poll(async () => (await roomScrollMetrics(page)).distanceFromBottom, { timeout: 10_000 }).toBeLessThanOrEqual(2);

    const bigPng = makePng(1200, 900, [200, 80, 40]);
    const bigImage = await uploadImage(hub, bigPng);
    const bigMarker = `大图消息 F17-BIG-IMAGE`;
    const bigMsg = await postBossMessage(hub, officeId, {
      content: [bigMarker],
      data: { images: [{ id: bigImage.id, url: bigImage.url }] },
    });
    const bigItem = page.locator(`.room-body [data-message-id="${bigMsg.id}"]`);
    await expect(bigItem).toBeVisible({ timeout: 20_000 });
    await expect(bigItem.getByTestId('msg-image')).toBeVisible({ timeout: 20_000 });
    await expect.poll(
      () => bigItem.getByTestId('msg-image').locator('img').getAttribute('src'),
      { timeout: 15_000 },
    ).toMatch(/^blob:/);
    // The newest message (with its big image) is fully visible while sitting at the bottom.
    await expect.poll(async () => page.evaluate((id) => {
      const body = document.querySelector('.room-body');
      const el = document.querySelector(`.room-body [data-message-id="${id}"]`);
      const b = body.getBoundingClientRect();
      const r = el.getBoundingClientRect();
      const img = el.querySelector('[data-testid="msg-image"] img');
      return r.top >= b.top - 1 && r.bottom <= b.bottom + 1 && Boolean(img?.getAttribute('src')?.startsWith('blob:'));
    }, bigMsg.id), { timeout: 15_000 }).toBe(true);
    await expectNoHorizontalOverflow(page, page.locator('.room-body'));

    /* ------------- 6. reading older history: new message -------------- */
    await scrollRoomTo(page, '400');
    await sleep(150);
    const beforeReading = await roomScrollMetrics(page);
    expect(beforeReading.distanceFromBottom).toBeGreaterThan(80);
    const anchor = await page.evaluate(() => {
      const body = document.querySelector('.room-body');
      const bodyRect = body.getBoundingClientRect();
      const els = Array.from(document.querySelectorAll('.room-body [data-testid="message-item"][data-message-id]'));
      const visible = els.filter((el) => {
        const r = el.getBoundingClientRect();
        return r.bottom > bodyRect.top + 1 && r.top < bodyRect.bottom;
      });
      const pick = visible.find((el) => el.getBoundingClientRect().top >= bodyRect.top) || visible[0];
      return {
        id: pick.getAttribute('data-message-id'),
        top: pick.getBoundingClientRect().top,
        scrollTop: body.scrollTop,
      };
    });
    expect(anchor.id).toBeTruthy();
    await expect(page.getByTestId('new-messages')).toHaveCount(0);

    const laterMsg = await postBossMessage(hub, officeId, '往上翻时新消息 F17-NEW-WHILE-READING');
    await expect(page.locator(`.room-body [data-message-id="${laterMsg.id}"]`)).toBeAttached({ timeout: 15_000 });
    const pill = page.getByTestId('new-messages');
    await expect(pill).toBeVisible({ timeout: 15_000 });
    await expect(pill).toContainText('1 条新消息');
    await sleep(300);
    const afterReading = await page.evaluate((anchorId) => {
      const body = document.querySelector('.room-body');
      const el = document.querySelector(`.room-body [data-message-id="${anchorId}"]`);
      return { top: el.getBoundingClientRect().top, scrollTop: body.scrollTop };
    }, anchor.id);
    // Reading position stays put; the hint tells the reader about the new message.
    expect(Math.abs(afterReading.top - anchor.top)).toBeLessThan(2);
    expect(Math.abs(afterReading.scrollTop - anchor.scrollTop)).toBeLessThan(2);

    expect(pageErrors).toEqual([]);
    assertNoFakeScriptFailures(nodeDataDir);
  } finally {
    try {
      await instance.stop();
    } catch {
      // best effort cleanup
    }
    for (const dir of [dataDir, nodeDataDir]) {
      try {
        fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
      } catch {
        // best effort cleanup
      }
    }
  }
});
