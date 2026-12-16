import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  ensureSecretaryAlive,
  getSecretaryApi,
  hubState,
  listMessagesApi,
  listSitesApi,
  openShell,
  postBossMessage,
  sleep,
  uid,
  waitForStableSeq,
  waitUntilApi,
} from '../helpers.mjs';

async function siteMap(hub) {
  const rows = await listSitesApi(hub);
  return Object.fromEntries(rows.map((row) => [row.agentId, row]));
}

async function secretaryInfo(hub) {
  const info = await getSecretaryApi(hub);
  if (!info) throw new Error('secretary missing on the shared hub');
  return info;
}

// E-M7-01: Secretary entry / boss room. Secretary tab opens `/secretary`,
// unread badge appears for unseen replies and clears once the room is read;
// boss room has no avatar and no quick chips; opening the page does NOT move
// the boss site, sending a message does; the reply arrives live over SSE.
test('M7-01 Secretary tab, boss room, unread, no chips/avatar, site moves only on send', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('M7 秘书房') });
  await openShell(page);
  // E9 restarted the shared hub earlier in the suite; revive the Secretary
  // runtime so the boss room actually replies (real API restart).
  await ensureSecretaryAlive(hub);
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });

  // Put the boss into the leader room by sending a real message there.
  await page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`).click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct`), { timeout: 15_000 });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  await page.getByTestId('chat-composer').fill(`先在 leader 房说一句 ${uid('lead')}`);
  await page.getByTestId('chat-send').click();
  await waitUntilApi(async () => {
    const sites = await siteMap(hub);
    return sites.boss.currentRoomId === leader.roomId;
  }, { timeout: 15_000, message: 'boss site moved to leader room after send' });
  await waitForStableSeq(hub, leader.roomId, { quietMs: 1500, timeout: 12_000 });

  const sec = await secretaryInfo(hub);
  const bossRoomId = sec.roomId || sec.currentRoomId;
  expect(bossRoomId).toBeTruthy();
  expect((await siteMap(hub)).boss.currentRoomId).toBe(leader.roomId);

  // Secretary tab → `/secretary`.
  const secretaryRow = page.getByTestId('secretary-row');
  await expect(secretaryRow).toBeVisible({ timeout: 15_000 });
  await expect(secretaryRow).toContainText(sec.agent.name);
  await secretaryRow.click();
  await expect(page).toHaveURL(/\/secretary$/, { timeout: 15_000 });
  await expect(page.getByTestId('boss-room')).toBeVisible({ timeout: 25_000 });

  // Boss room chrome: no avatar in the header, no quick chips; site shown.
  const bossRoom = page.getByTestId('boss-room');
  await expect(bossRoom.locator('.boss-room-head h2')).toHaveText(sec.agent.name);
  await expect(bossRoom.locator('.boss-room-head')).toContainText('Secretary');
  await expect(bossRoom.locator('.boss-room-head .avatar')).toHaveCount(0);
  await expect(bossRoom.locator('.boss-room-head img')).toHaveCount(0);
  await expect(bossRoom.locator('.chip, .quick-chip, .quick-chips, .prompt-chips')).toHaveCount(0);
  await expect(bossRoom).not.toContainText('快捷');
  await expect(bossRoom.locator('[data-testid="chat-composer"]')).toBeVisible();

  // Opening `/secretary` must NOT move the boss site; topbar still reflects the leader room.
  await sleep(700);
  const afterOpen = await siteMap(hub);
  expect(afterOpen.boss.currentRoomId).toBe(leader.roomId);
  expect(afterOpen.secretary.currentRoomId).toBe(leader.roomId);
  const pill = page.getByTestId('site-pill');
  await expect(pill).toContainText(`${leader.agent.name} room`);
  await expect(bossRoom).toContainText(`${leader.agent.name} room`);

  // Leave the boss room, then create an unseen Secretary reply in the boss room.
  await page.getByTestId('nav-leaders').click();
  await expect(page).toHaveURL(/\/leaders$/, { timeout: 15_000 });
  await expect(page.getByTestId('leader-index')).toBeVisible({ timeout: 20_000 });

  const unreadBossText = `未读检查 ${uid('unread')}`;
  const posted = await postBossMessage(hub, bossRoomId, unreadBossText);
  expect(posted.id).toBeTruthy();
  // NOTE: do not poll boss GET /messages here — reading a room advances the
  // boss read cursor and would clear the very unread count we are waiting for.
  // GET /secretary is read-only and exposes unreadCount + the latest message.
  await waitUntilApi(async () => {
    const info = await secretaryInfo(hub);
    const latestReply = (info.agent?.lastMessage || '').includes('收到:');
    return latestReply && (info.unreadCount ?? 0) > 0;
  }, { timeout: 25_000, message: 'secretary reply + unread count' });

  // Reload the leader list: the Secretary row now shows the unread badge.
  await page.reload({ waitUntil: 'domcontentloaded' });
  const rowAfterReload = page.getByTestId('secretary-row');
  await expect(rowAfterReload).toBeVisible({ timeout: 25_000 });
  await expect(rowAfterReload).toHaveAttribute('data-unread', 'true', { timeout: 20_000 });
  await expect(rowAfterReload.getByTestId('secretary-unread')).toBeVisible({ timeout: 20_000 });

  // Opening the boss room reads the room → unread clears.
  await rowAfterReload.click();
  await expect(page).toHaveURL(/\/secretary$/, { timeout: 15_000 });
  await expect(page.getByTestId('boss-room')).toBeVisible({ timeout: 25_000 });
  await expect(page.getByTestId('message-item').filter({ hasText: unreadBossText }).first()).toBeVisible({ timeout: 20_000 });
  await waitUntilApi(async () => ((await secretaryInfo(hub)).unreadCount ?? 0) === 0, {
    timeout: 15_000,
    message: 'unread cleared after opening boss room',
  });
  await expect(page.getByTestId('secretary-unread')).toHaveCount(0, { timeout: 15_000 });

  // Send a real message in the boss room: site switches to boss room, reply
  // arrives live over SSE (no reload) and unread stays cleared.
  const bossText = `老板指令 ${uid('boss')}`;
  const beforeCount = await page.getByTestId('message-item').count();
  await page.getByTestId('chat-composer').fill(bossText);
  await page.getByTestId('chat-send').click();
  await expect(page.getByTestId('message-item').filter({ hasText: bossText }).first()).toBeVisible({ timeout: 20_000 });
  await expect.poll(async () => page.getByTestId('message-item').count(), { timeout: 25_000 }).toBeGreaterThan(beforeCount);
  await waitUntilApi(async () => {
    const msgs = await listMessagesApi(hub, bossRoomId);
    return msgs.some((m) => m.authorKind === 'boss' && (m.text || '').includes(bossText)) &&
      msgs.some((m) => m.authorKind === 'secretary' && (m.text || '').includes('收到:') && m.seq > (posted.seq || 0) + 2);
  }, { timeout: 25_000, message: 'boss room reply persisted' });
  await expect(page.getByTestId('message-item').filter({ hasText: '收到:' }).first()).toBeVisible({ timeout: 20_000 });

  // Only the send moved the boss + secretary sites into the boss room.
  await waitUntilApi(async () => {
    const sites = await siteMap(hub);
    return sites.boss.currentRoomId === bossRoomId && sites.secretary.currentRoomId === bossRoomId;
  }, { timeout: 15_000, message: 'boss + secretary site = boss room after send' });
  await expect(pill).toContainText('boss room', { timeout: 15_000 });
  await waitUntilApi(async () => ((await secretaryInfo(hub)).unreadCount ?? 0) === 0, {
    timeout: 10_000,
    message: 'unread stays 0 while viewing boss room',
  });
  // The old leader room did not receive the boss-room message.
  const leaderMsgs = await listMessagesApi(hub, leader.roomId);
  expect(leaderMsgs.some((m) => (m.text || '').includes(bossText))).toBe(false);
});

// E-M7-02: site / presence panel. `GET /sites` drives the panel (Secretary →
// leaders only, no boss/niuma); `site:` pill opens it; Esc and backdrop close;
// opening/searching/selecting never changes any site.
test('M7-02 site pill opens presence panel (Secretary→leaders), Esc/backdrop close, search never switches site', async ({ page }) => {
  const hub = hubState();
  const leaderA = await createLeaderApi(hub, { name: uid('M7 在场甲') });
  const leaderB = await createLeaderApi(hub, { name: uid('M7 在场乙') });
  await openShell(page);

  const target = page.locator(`[data-testid="leader-row"][data-agent-id="${leaderB.agentId}"]`);
  await expect(target).toBeVisible({ timeout: 25_000 });
  const before = await listSitesApi(hub);
  const beforeJson = JSON.stringify(before);
  const expectedVisible = before.filter((row) => row.role === 'secretary' || row.role === 'leader');

  // Open the presence panel from the topbar `site:` pill.
  await page.getByTestId('site-pill').click();
  await expect(page.getByTestId('site-panel')).toBeVisible({ timeout: 10_000 });
  const entries = page.getByTestId('site-entry');
  await expect(entries).toHaveCount(expectedVisible.length, { timeout: 10_000 });
  // Order: Secretary first, then leaders; boss and niuma never listed.
  await expect(entries.first()).toHaveAttribute('data-role', 'secretary');
  const roles = await entries.evaluateAll((els) => els.map((el) => el.getAttribute('data-role')));
  expect(roles[0]).toBe('secretary');
  expect(roles.every((role) => role === 'secretary' || role === 'leader')).toBe(true);
  expect(roles.includes('boss')).toBe(false);
  expect(roles.includes('niuma')).toBe(false);
  const entryIds = await entries.evaluateAll((els) => els.map((el) => el.getAttribute('data-agent-id')));
  expect(entryIds).toEqual(expectedVisible.map((row) => row.agentId));
  expect(entryIds).toEqual(expect.arrayContaining([leaderA.agentId, leaderB.agentId]));
  const panel = page.getByTestId('site-panel');
  await expect(panel).toContainText(leaderA.agent.name);
  await expect(panel).toContainText(leaderB.agent.name);
  await expect(panel.locator('[data-testid="site-entry"]').first()).toContainText('site:');
  // The API's real site values are shown (e.g. leader's room label).
  const rowB = before.find((r) => r.agentId === leaderB.agentId);
  const labelB = before.find((r) => r.role === 'leader');
  await expect(panel).toContainText(leaderB.agent.name);
  expect(rowB.currentRoomId).toBeTruthy();
  expect(labelB).toBeTruthy();

  // Opening the panel did not change sites.
  expect(JSON.stringify(await listSitesApi(hub))).toBe(beforeJson);

  // Esc closes.
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('site-panel')).toHaveCount(0, { timeout: 5_000 });
  // Reopen (entry click is read-only: no navigation, no site change), then backdrop closes.
  await page.getByTestId('site-pill').click();
  await expect(page.getByTestId('site-panel')).toBeVisible();
  const urlBeforeEntryClick = page.url();
  await page.locator(`[data-testid="site-entry"][data-agent-id="${leaderA.agentId}"]`).click();
  await expect(page.getByTestId('site-panel')).toBeVisible();
  expect(page.url()).toBe(urlBeforeEntryClick);
  await page.getByTestId('site-panel-backdrop').click({ position: { x: 8, y: 8 } });
  await expect(page.getByTestId('site-panel')).toHaveCount(0, { timeout: 5_000 });
  expect(JSON.stringify(await listSitesApi(hub))).toBe(beforeJson);

  // Cmd+K / search overlay: find the leader, open it; no site changes, and the
  // Secretary is never a search result.
  const sec = await secretaryInfo(hub);
  await page.getByTestId('search-trigger').click();
  await expect(page.getByTestId('search-overlay')).toBeVisible({ timeout: 10_000 });
  await page.getByTestId('search-input').fill(sec.agent.name);
  await sleep(400);
  await expect(page.locator('[data-testid="search-result"]').filter({ hasText: sec.agent.name })).toHaveCount(0);
  expect(JSON.stringify(await listSitesApi(hub))).toBe(beforeJson);

  await page.getByTestId('search-input').fill(leaderA.agent.name);
  const result = page.locator('[data-testid="search-result"][data-result-type="leader"]').filter({ hasText: leaderA.agent.name });
  await expect(result).toBeVisible({ timeout: 10_000 });
  await result.click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leaderA.agentId}/direct`), { timeout: 15_000 });
  await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
  await sleep(500);
  // Navigating from search (opening the room) never moves the boss site.
  expect(JSON.stringify(await listSitesApi(hub))).toBe(beforeJson);

  // Closing the search overlay without picking anything keeps sites untouched too.
  await page.getByTestId('search-trigger').click();
  await expect(page.getByTestId('search-overlay')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('search-overlay')).toHaveCount(0, { timeout: 5_000 });
  expect(JSON.stringify(await listSitesApi(hub))).toBe(beforeJson);
});
