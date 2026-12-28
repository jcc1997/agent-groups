import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  ensureCoSAlive,
  getCoSApi,
  hideCosChat,
  hubState,
  listMessagesApi,
  openShell,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

function messageText(m) {
  if (typeof m?.text === 'string' && m.text) return m.text;
  if (!Array.isArray(m?.content)) return '';
  return m.content
    .map((part) => (typeof part === 'string' ? part : part?.text || ''))
    .join('');
}

// E-M7-04: composer `/skill` candidates come from the real shared skills repo
// (restricted to the room agent's selected skills), and the `@` mention picker
// lists the real room members (Leader/Niuma only — CoS is no longer an @
// candidate, feedback 072). The Boss opens the Leader room at
// `/rooms/{roomId}`, picks the Leader from the picker, sends the mention;
// `mentions: [leaderId]` is persisted and the Leader replies through the real
// runtime path while CoS sees the room unread in CoS Chat (fixed site).
test('M7-04 @leader mention (no CoS mention) + /skill candidates use real members and real skills', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('M7 提及') });
  const detail = await apiFetch(hub, `/api/v1/agents/${leader.agentId}`);
  const selectedSkills = detail.body.data.effectiveConfig?.skills || [];
  expect(selectedSkills.length).toBeGreaterThan(0);

  const repoRes = await apiFetch(hub, '/api/v1/skills');
  const repoSkills = (repoRes.body.data.skills || []).filter((s) => s.enabled !== false);
  const repoIds = new Set(repoSkills.map((s) => s.id));

  await openShell(page);
  // E9 restarted the shared hub earlier in the suite; make the CoS live again.
  await ensureCoSAlive(hub);
  const cosInfo = await getCoSApi(hub);
  const bossRoomId = cosInfo?.roomId || cosInfo?.agent?.roomId;
  expect(bossRoomId).toBeTruthy();
  // CoS Chat floats open over the page; collapse it so room controls are clickable.
  const cosChat = page.locator('[data-testid="cos-chat"]');
  await hideCosChat(page);
  const leaderRow = page.locator(
    `[data-testid="leader-row"][data-room-kind="leader"][data-leader-id="${leader.agentId}"]`,
  );
  await expect(leaderRow).toBeVisible({ timeout: 20_000 });
  await leaderRow.click();
  await expect(page).toHaveURL(new RegExp(`/rooms/${leader.roomId}$`), { timeout: 15_000 });
  const roomComposer = page.locator('.room [data-testid="chat-composer"]');
  await expect(roomComposer).toBeVisible({ timeout: 20_000 });

  /* ------------------------------ /skill picker ---------------------------- */
  await roomComposer.fill('/skill');
  const candidates = page.getByTestId('composer-candidates');
  await expect(candidates).toBeVisible({ timeout: 10_000 });
  const skillCandidates = page.locator('[data-testid="composer-candidate"][data-candidate-type="skill"]');
  await expect(skillCandidates.first()).toBeVisible({ timeout: 10_000 });
  const skillTokens = await skillCandidates.evaluateAll((els) => els.map((el) => el.getAttribute('data-candidate-token')));
  expect(skillTokens.length).toBeGreaterThan(0);
  // Every candidate is a real, enabled repository skill and one of the leader's selected skills.
  for (const id of skillTokens) {
    expect(repoIds.has(id), `skill candidate ${id} must exist in the real repo`).toBe(true);
    expect(selectedSkills.includes(id), `skill candidate ${id} must be selected for this leader`).toBe(true);
  }
  await expect(page.locator('[data-testid="composer-candidate"][data-candidate-token="write-frame"]')).toBeVisible();

  // Picking a candidate inserts a real skill token in the composer.
  await page.locator('[data-testid="composer-candidate"][data-candidate-token="write-frame"]').click();
  const skillToken = page.locator('[data-testid="composer-candidate-token"][data-token-type="skill"][data-token-id="write-frame"]');
  await expect(skillToken).toBeVisible({ timeout: 10_000 });
  await expect(candidates).toHaveCount(0);

  // Clear the draft and switch to @ mentions.
  await roomComposer.fill('');
  await expect(page.locator('[data-testid="composer-candidate-token"]')).toHaveCount(0);
  await roomComposer.fill('@');
  await expect(candidates).toBeVisible({ timeout: 10_000 });
  const mentionCandidates = page.locator('[data-testid="composer-candidate"][data-candidate-type="mention"]');
  await expect(mentionCandidates.first()).toBeVisible({ timeout: 10_000 });
  const mentionTokens = await mentionCandidates.evaluateAll((els) => els.map((el) => el.getAttribute('data-candidate-token')));
  expect(mentionTokens).not.toContain('cos');
  expect(mentionTokens).toContain(leader.agentId);
  await expect(page.locator('[data-testid="composer-candidate"][data-candidate-token="cos"]')).toHaveCount(0);
  await expect(page.locator(`[data-testid="composer-candidate"][data-candidate-token="${leader.agentId}"]`)).toContainText(leader.agent.name);

  await page.locator(`[data-testid="composer-candidate"][data-candidate-token="${leader.agentId}"]`).click();
  await expect(
    page.locator(`[data-testid="composer-candidate-token"][data-token-type="mention"][data-token-id="${leader.agentId}"]`),
  ).toBeVisible({ timeout: 10_000 });
  await expect(candidates).toHaveCount(0);

  // Append text after the mention token and send with the real send button.
  await page.keyboard.type(' 请看下当前进度');
  await expect(roomComposer).toContainText('请看下当前进度');
  const bossRoomBefore = await listMessagesApi(hub, bossRoomId);
  const bossRoomSeq = bossRoomBefore.reduce((max, m) => Math.max(max, m.seq || 0), 0);
  await page.locator('.room [data-testid="chat-send"]').click();

  const roomMessages = page.locator('.room [data-testid="message-item"]');
  await expect(roomMessages.filter({ hasText: '请看下当前进度' }).first()).toBeVisible({ timeout: 20_000 });
  const sent = await waitUntilApi(async () => {
    const msgs = await listMessagesApi(hub, leader.roomId);
    const found = msgs.find((m) => m.bossAuthored === true && messageText(m).includes('请看下当前进度'));
    return found && Array.isArray(found.mentions) ? found : null;
  }, { timeout: 15_000, message: 'boss message with mentions persisted' });
  expect(sent.mentions).toContain(leader.agentId);
  expect(sent.mentions).not.toContain('cos');
  expect(messageText(sent)).toContain('请看下当前进度');
  expect(messageText(sent)).toContain(leader.agent.name);

  // The Leader receives the mention message through the real delivery path and replies.
  await waitUntilApi(async () => {
    const msgs = await listMessagesApi(hub, leader.roomId);
    const leaderReply = msgs.some(
      (m) => m.authorKind === 'leader' && m.seq > sent.seq && messageText(m).includes('收到:'),
    );
    return leaderReply;
  }, { timeout: 25_000, message: 'leader reply after mention' });
  await expect(roomMessages.filter({ hasText: '收到:' }).first()).toBeVisible({ timeout: 20_000 });

  // CoS stays fixed in CoS Chat (its site never moves to the Leader room); the
  // Boss message in the Leader room shows up there as an unread notice.
  await waitUntilApi(async () => {
    const msgs = await listMessagesApi(hub, bossRoomId);
    return msgs.some(
      (m) => m.seq > bossRoomSeq && m.authorKind === 'cos' && messageText(m).includes('收到:'),
    );
  }, { timeout: 25_000, message: 'CoS notice reply in CoS Chat after leader-room mention' });
});
