import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  ensureOnboardingCompleted,
  getMeetingApi,
  getRoomApi,
  hubState,
  listMeetingsApi,
  listMessagesApi,
  listSitesApi,
  mcpTool,
  openShell,
  postBossMessage,
  uid,
  waitForStableSeq,
  waitUntilApi,
} from '../helpers.mjs';

async function siteMap(hub) {
  const rows = await listSitesApi(hub);
  return Object.fromEntries(rows.map((row) => [row.agentId, row]));
}

async function ensureLeaderAtHome(hub, leader) {
  await mcpTool(hub, leader.token, 'room_enter', { roomId: leader.roomId });
  await waitUntilApi(async () => {
    const sites = await siteMap(hub);
    return sites[leader.agentId]?.currentRoomId === leader.roomId;
  }, { timeout: 10_000, message: 'leader at home room' });
}

// E10 + M7-03: leader requests a meeting → boss confirms the card in the
// leader room → automatic navigation to `/meetings/:meetingId` → multiple
// leaders + secretary enter the meeting room (sites) → chat → close without
// minutes → closed read-only history → sites return to pre-meeting rooms.
test('M7-03 / E10 meeting request → confirm → auto-navigate → multi-leader enter → close → sites return', async ({ page }) => {
  const hub = hubState();
  // Both tests may run first on a fresh shard hub: the meeting participants
  // include the singleton Secretary and the Boss site needs its initial row.
  await ensureOnboardingCompleted(hub);
  const leader1 = await createLeaderApi(hub, { name: uid('会议甲') });
  const leader2 = await createLeaderApi(hub, { name: uid('会议乙') });
  const title = uid('E2E 周会');
  await ensureLeaderAtHome(hub, leader1);
  await ensureLeaderAtHome(hub, leader2);
  const sitesBefore = await siteMap(hub);
  const bossPre = sitesBefore.boss.currentRoomId;

  // Request: no room, no site change, card pending in the leader room.
  const requested = await mcpTool(hub, leader1.token, 'meeting_request', {
    title,
    agenda: '同步进度与风险',
    participantIds: [leader2.agentId],
  });
  expect(requested.meetingId).toBeTruthy();
  expect(requested.status).toBe('requested');
  const mid = requested.meetingId;

  const detail = await getMeetingApi(hub, mid);
  expect(detail.status).toBe('requested');
  expect(detail.roomId || '').toBe('');
  const participantIds = detail.participants.map((p) => p.agentId);
  expect(participantIds).toEqual(expect.arrayContaining(['boss', 'secretary', leader1.agentId, leader2.agentId]));
  const roomMessages = await listMessagesApi(hub, leader1.roomId);
  const requestCard = roomMessages.find((m) => m.kind === 'meeting_request' && m.card?.meetingId === mid);
  expect(requestCard).toBeTruthy();
  expect(requestCard.card.kind).toBe('meeting_request');
  expect(requestCard.card.status).toBe('pending');
  expect(requestCard.card.title).toContain(title);
  expect(requestCard.card.participantIds).toEqual(expect.arrayContaining([leader2.agentId]));
  const cardId = requestCard.id;

  const roomsBeforeConfirm = await apiFetch(hub, '/api/v1/rooms');
  expect((roomsBeforeConfirm.body.data.rooms || []).some((r) => r.room.kind === 'meeting')).toBe(false);
  const sitesAfterRequest = await siteMap(hub);
  expect(sitesAfterRequest.boss.currentRoomId).toBe(bossPre);
  expect(sitesAfterRequest[leader1.agentId].currentRoomId).toBe(leader1.roomId);

  // Boss confirms the meeting_request card in the leader room.
  await openShell(page);
  await page.locator(`[data-testid="leader-row"][data-agent-id="${leader1.agentId}"]`).click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader1.agentId}/direct`));
  const card = page.locator(`[data-testid="meeting-request-card"][data-card-id="${cardId}"]`);
  await expect(card).toBeVisible({ timeout: 25_000 });
  await expect(card).toHaveAttribute('data-status', 'pending');
  await expect(card).toContainText(title);
  await expect(card).toContainText('同步进度与风险');
  await card.getByTestId('meeting-request-confirm').click();

  // Auto navigation happens only after the confirm call succeeds.
  await expect(page).toHaveURL(new RegExp(`/meetings/${mid}$`), { timeout: 25_000 });
  await expect(page.getByTestId('meeting-page')).toHaveAttribute('data-state', 'ready', { timeout: 25_000 });
  const room = page.getByTestId('meeting-room');
  await expect(room).toHaveAttribute('data-room-status', 'open', { timeout: 20_000 });
  // No linked requirement → discussion-only (no board), chat is available.
  await expect(page.getByTestId('meeting-chat')).toBeVisible({ timeout: 20_000 });
  await expect(page.locator('[data-testid="meeting-chat"][data-discussion-only="true"]')).toBeVisible();
  await expect(page.getByTestId('meeting-board')).toHaveCount(0);
  // Multi-leader participants are shown.
  await expect(room).toContainText(leader1.agent['name'] || leader1.agent.name || '');
  await expect(room).toContainText(leader2.agent.name || '');

  // Server moved every participant's site into the meeting room.
  const confirmed = await getMeetingApi(hub, mid);
  expect(confirmed.status).toBe('open');
  const meetingRoomId = confirmed.roomId;
  expect(meetingRoomId).toBeTruthy();
  await waitUntilApi(async () => {
    const sites = await siteMap(hub);
    return ['boss', 'secretary', leader1.agentId, leader2.agentId].every(
      (id) => sites[id]?.currentRoomId === meetingRoomId && sites[id]?.room?.kind === 'meeting',
    );
  }, { timeout: 15_000, message: 'all participants entered meeting room (sites)' });

  // Boss chats in the meeting room; message is persisted and rendered live.
  const chatText = `会议开始，同步进度 ${uid('chat')}`;
  await page.getByTestId('chat-composer').fill(chatText);
  await page.getByTestId('chat-send').click();
  await expect(page.getByTestId('message-item').filter({ hasText: chatText }).first()).toBeVisible({ timeout: 20_000 });
  await waitUntilApi(async () => {
    const messages = await listMessagesApi(hub, meetingRoomId);
    return messages.some((m) => m.authorKind === 'boss' && (m.text || '').includes(chatText));
  }, { timeout: 15_000, message: 'meeting chat persisted' });

  // Let any fake replies settle before closing (room gets closed afterwards).
  await waitForStableSeq(hub, meetingRoomId, { quietMs: 2200, timeout: 15_000 });

  // Close without minutes: inline confirm → closed → read-only history.
  await page.getByTestId('meeting-close').click();
  await expect(page.getByTestId('meeting-close-confirm')).toBeVisible();
  await page.getByTestId('meeting-close-submit').click();
  await expect(page.getByTestId('meeting-closed')).toBeVisible({ timeout: 25_000 });
  await expect(room).toHaveAttribute('data-room-status', 'closed', { timeout: 15_000 });
  await expect(page.getByTestId('meeting-close')).toHaveCount(0);
  await expect(page.getByTestId('chat-composer')).toHaveCount(0, { timeout: 15_000 });
  await expect(page.getByTestId('message-item').filter({ hasText: chatText }).first()).toBeVisible();
  // Site-return is reported from the server-driven sites store, not local state.
  await expect(page.getByTestId('meeting-closed')).toContainText('你的 site 已回到', { timeout: 20_000 });

  const closed = await getMeetingApi(hub, mid);
  expect(closed.status).toBe('closed');
  expect(closed.closedAt).toBeTruthy();
  const closedRoom = await getRoomApi(hub, meetingRoomId);
  expect(closedRoom.room.status).toBe('closed');

  // Every participant is back at its pre-meeting site.
  await waitUntilApi(async () => {
    const sites = await siteMap(hub);
    return (
      sites.boss.currentRoomId === bossPre &&
      sites.secretary.currentRoomId === sites.boss.currentRoomId &&
      sites[leader1.agentId].currentRoomId === leader1.roomId &&
      sites[leader2.agentId].currentRoomId === leader2.roomId
    );
  }, { timeout: 15_000, message: 'sites returned after close' });

  // Global meetings list: closed section shows the meeting; history is read-only.
  await page.getByTestId('nav-meetings').click();
  await expect(page).toHaveURL(/\/meetings$/, { timeout: 15_000 });
  await expect(page.getByTestId('meetings-page')).toBeVisible({ timeout: 20_000 });
  const closedSection = page.getByTestId('meeting-section-closed');
  await expect(closedSection.locator(`[data-testid="meeting-row"][data-meeting-id="${mid}"]`)).toBeVisible({ timeout: 20_000 });
  await expect(closedSection).toContainText(title);
  await expect(page.locator(`[data-testid="meeting-section-open"] [data-testid="meeting-row"][data-meeting-id="${mid}"]`)).toHaveCount(0);
  await closedSection.locator(`[data-testid="meeting-row"][data-meeting-id="${mid}"]`).click();
  await expect(page).toHaveURL(new RegExp(`/meetings/${mid}$`), { timeout: 15_000 });
  await expect(page.getByTestId('meeting-closed')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByTestId('chat-composer')).toHaveCount(0);
  await expect(page.getByTestId('message-item').filter({ hasText: chatText }).first()).toBeVisible({ timeout: 15_000 });
});

// M7-03 (defer / cancel branch): a pending meeting_request can be declined
// from the card; no meeting room is created and sites do not move.
test('M7-03 meeting request can be deferred from the card and from the meetings list', async ({ page }) => {
  const hub = hubState();
  await ensureOnboardingCompleted(hub);
  const leader = await createLeaderApi(hub, { name: uid('会议暂缓') });
  await ensureLeaderAtHome(hub, leader);
  const sitesBefore = await siteMap(hub);
  const meetingRoomsBefore = (await apiFetch(hub, '/api/v1/rooms')).body.data.rooms
    .filter((r) => r.room.kind === 'meeting')
    .map((r) => r.room.id);
  const title = uid('E2E 暂缓会');

  const requested = await mcpTool(hub, leader.token, 'meeting_request', { title });
  const mid = requested.meetingId;
  expect(requested.status).toBe('requested');

  await openShell(page);
  // The global meetings list surfaces the pending request and links to the leader room.
  await page.goto(`${hub.baseURL}/meetings`, { waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('meetings-page')).toBeVisible({ timeout: 25_000 });
  const pendingSection = page.getByTestId('meeting-section-pending');
  await expect(pendingSection).toBeVisible({ timeout: 20_000 });
  const pendingRow = pendingSection.locator(`[data-testid="meeting-request-row"][data-meeting-id="${mid}"]`);
  await expect(pendingRow).toBeVisible({ timeout: 20_000 });
  await expect(pendingRow).toContainText(title);
  await pendingRow.getByTestId('meeting-request-go').click();
  await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct`), { timeout: 15_000 });

  const card = page.getByTestId('meeting-request-card').filter({ hasText: title });
  await expect(card).toBeVisible({ timeout: 25_000 });
  await expect(card).toHaveAttribute('data-status', 'pending');
  await card.getByTestId('meeting-request-defer').click();
  await expect(card).toHaveAttribute('data-status', 'declined', { timeout: 20_000 });
  await expect(card).toContainText('已暂缓');

  // Meeting is cancelled, no room was ever created, sites are untouched.
  const detail = await waitUntilApi(async () => {
    const d = await getMeetingApi(hub, mid);
    return d.status === 'cancelled' ? d : null;
  }, { timeout: 15_000, message: 'meeting cancelled' });
  expect(detail.roomId || '').toBe('');
  const rooms = await apiFetch(hub, '/api/v1/rooms');
  const meetingRoomsAfter = (rooms.body.data.rooms || [])
    .filter((r) => r.room.kind === 'meeting')
    .map((r) => r.room.id);
  expect(meetingRoomsAfter).toEqual(meetingRoomsBefore);
  const sitesAfter = await siteMap(hub);
  expect(sitesAfter.boss.currentRoomId).toBe(sitesBefore.boss.currentRoomId);
  expect(sitesAfter[leader.agentId].currentRoomId).toBe(leader.roomId);

  // Default list hides cancelled; explicit status=cancelled finds it.
  const defaultList = await listMeetingsApi(hub);
  expect(defaultList.some((m) => m.id === mid)).toBe(false);
  const cancelled = await listMeetingsApi(hub, 'cancelled');
  expect(cancelled.some((m) => m.id === mid)).toBe(true);

  // The card stays declined after reload; the pending list no longer offers it.
  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('meeting-request-card').filter({ hasText: title })).toHaveAttribute('data-status', 'declined', { timeout: 25_000 });
  await page.goto(`${hub.baseURL}/meetings`, { waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('meetings-page')).toBeVisible({ timeout: 20_000 });
  await expect(page.locator(`[data-testid="meeting-request-row"][data-meeting-id="${mid}"]`)).toHaveCount(0);
  await expect(page.locator(`[data-testid="meeting-row"][data-meeting-id="${mid}"]`)).toHaveCount(0);

  // The meeting_request tool response message carries the derived card too.
  expect(requested.meetingId).toBe(mid);
  const msgs = await listMessagesApi(hub, leader.roomId);
  const declinedCard = msgs.find((m) => m.kind === 'meeting_request' && m.card?.meetingId === mid);
  expect(declinedCard.card.status).toBe('declined');
});
