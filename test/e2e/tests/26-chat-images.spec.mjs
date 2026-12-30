import fs from 'node:fs';
import { test, expect } from '@playwright/test';
import {
  createLeaderApi,
  hideCosChat,
  hubState,
  listMessagesApi,
  openShell,
  roomReadText,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

// E11: chat images travel through the Hub image pool.
// Upload from the real composer -> the message stores only references ->
// the bubble renders a thumbnail (fetched with the bearer token) -> it
// survives a reload -> room_read stays small -> the agent delivery envelope
// carries the image URL and a node-local image_files path.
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

const PNG_1PX = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII=',
  'base64',
);

test('E11 chat images: upload, reference-only message, reload and agent-visible envelope', async ({ page }) => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E11 Image Leader') });

  await openShell(page);
  await hideCosChat(page);
  const row = page.locator(`[data-testid="leader-row"][data-room-kind="leader"][data-room-id="${leader.roomId}"]`);
  await expect(row).toBeVisible({ timeout: 25_000 });
  await row.click();
  await expect(page).toHaveURL(new RegExp(`/rooms/${leader.roomId}`), { timeout: 15_000 });
  const room = page.locator('section.room');
  await expect(room.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });

  // Attach through the composer's real file picker entry.
  const chooserPromise = page.waitForEvent('filechooser');
  await room.getByTestId('composer-attach').click();
  const chooser = await chooserPromise;
  await chooser.setFiles({ name: 'e2e-chat.png', mimeType: 'image/png', buffer: PNG_1PX });
  await expect(room.getByTestId('composer-attachment')).toHaveCount(1);

  const caption = `图片联调 ${uid('img')}`;
  await room.getByTestId('chat-composer').fill(caption);
  await room.getByTestId('chat-send').click();

  // Thumbnail appears and its src is a blob: URL (fetched with the bearer token).
  const thumb = page.getByTestId('msg-image').first();
  await expect(thumb).toBeVisible({ timeout: 20_000 });
  await expect.poll(() => thumb.locator('img').getAttribute('src'), { timeout: 15_000 }).toMatch(/^blob:/);

  // The persisted message stores references only, never image bytes.
  const messages = await listMessagesApi(hub, leader.roomId);
  const mine = messages.find((m) => m.bossAuthored === true && plainText(m).includes(caption));
  expect(mine).toBeTruthy();
  const refs = mine.data?.images;
  expect(Array.isArray(refs)).toBe(true);
  expect(refs).toHaveLength(1);
  expect(refs[0].id).toMatch(/^img_/);
  expect(refs[0].url).toContain('/api/v1/images/');
  expect(JSON.stringify(refs)).not.toContain('data:image');
  const imageId = refs[0].id;

  // room_read returns the reference, not a multi-hundred-KB base64 payload.
  // Read a deterministic window from the start: room_read defaults to unread,
  // which can already be consumed by the fake-runtime echo.
  const read = await roomReadText(hub, leader.token, leader.roomId, 50, { afterSeq: 0 });
  expect(read.text.length).toBeLessThan(100_000);
  expect(read.text).not.toContain('data:image');
  expect(read.text).toContain(imageId);

  // A reload re-reads the message from the Hub and still shows the image.
  await page.reload();
  await expect(page.getByTestId('msg-image').first()).toBeVisible({ timeout: 20_000 });
  await expect
    .poll(() => page.getByTestId('msg-image').first().locator('img').getAttribute('src'), { timeout: 15_000 })
    .toMatch(/^blob:/);

  // The fake runtime echoes the delivery envelope it received: it must carry
  // the absolute Hub image address and the node-materialized local file.
  await waitUntilApi(
    async () => {
      const list = await listMessagesApi(hub, leader.roomId);
      return list.find((m) => m.authorKind === 'leader' && plainText(m).includes('image_files'));
    },
    { timeout: 25_000, message: 'fake leader echo with image_files' },
  );
  const reply = (await listMessagesApi(hub, leader.roomId)).find(
    (m) => m.authorKind === 'leader' && plainText(m).includes('image_files'),
  );
  const replyText = plainText(reply);
  expect(replyText).toContain(`/api/v1/images/${imageId}`);
  expect(replyText).toContain('image_files (read them with the read tool)');
  const localPath = replyText.match(/(\/[^\s()]+\.agent-groups\/images\/img_[A-Za-z0-9_]+\.png)/)?.[1];
  expect(localPath).toBeTruthy();
  expect(fs.existsSync(localPath)).toBe(true);
  expect(fs.statSync(localPath).size).toBe(PNG_1PX.length);
});
