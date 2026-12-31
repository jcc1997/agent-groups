import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  createProjectApi,
  ensureOnboardingCompleted,
  hideCosChat,
  listMessagesApi,
  mcpTool,
  openShell,
  postBossMessage,
  startIsolatedHub,
  uid,
  waitForStableSeq,
} from '../helpers.mjs';

// Reference cards (req_20261221T015421_2a3b665e) in a real browser:
// knowledge(project, including a `.board.jsonl` whiteboard with a preserved
// `nodeId` anchor) / knowledge(markdown) / file(image) cards sent through the
// agent room_say API, plus the two compatibility cases that cannot be produced
// by the validated API: an unknown data.ref type and a legacy message without
// one. The old `board` data.ref type is gone from the send contract; project
// whiteboards are referenced as `knowledge` and open on `/projects/:id/docs/...`.
//
// The whole run uses one throwaway isolated hub (fresh ag-e2e-* dir under the OS
// temp dir, fake runtimes, embedded SPA). It never touches ~/.agent-groups.
const PNG_1PX = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII=',
  'base64',
);

function sqlQuote(value) {
  return String(value).replace(/'/g, "''");
}

/**
 * Seed a message row directly into the throwaway hub DB. Only used for shapes
 * the public API deliberately rejects (an unknown ref type from a foreign
 * client). The hub is a disposable temp instance, never a real data dir.
 */
function seedMessage(hub, { roomId, authorId, authorKind, text, data }) {
  const now = new Date().toISOString();
  const id = `msg_e2e_seed_${Date.now()}`;
  const sql = `
INSERT INTO messages (id, room_id, thread_root_id, seq, author_id, author_kind, content, kind, data, mentions, client_msg_id, created_at)
VALUES (
  '${id}',
  '${sqlQuote(roomId)}',
  NULL,
  (SELECT COALESCE(MAX(seq), 0) + 1 FROM messages WHERE room_id = '${sqlQuote(roomId)}' AND thread_root_id IS NULL),
  '${sqlQuote(authorId)}',
  '${sqlQuote(authorKind)}',
  '${sqlQuote(JSON.stringify([text]))}',
  'text',
  '${sqlQuote(JSON.stringify(data))}',
  '[]',
  NULL,
  '${now}'
);`;
  execFileSync('sqlite3', [path.join(hub.dataDir, 'hub.db')], { input: sql });
  return id;
}

test('reference cards E2E: knowledge/whiteboard/file render+route, unknown ref falls back, legacy message unchanged', async ({ page }) => {
  const iso = await startIsolatedHub();
  const hub = iso.hub;
  try {
    await ensureOnboardingCompleted(hub);
    const leader = await createLeaderApi(hub, { name: uid('卡片 E2E Leader') });

    // Real targets: a project whiteboard (.board.jsonl written through
    // board_edit), a project markdown knowledge file, and an uploaded image.
    const project = await createProjectApi(hub, uid('卡片 E2E 项目'));
    const boardPath = `e2e-board-${Date.now()}.board.jsonl`;
    const whiteboardMarker = `白板节点 ${uid('node')}`;
    const edited = await mcpTool(hub, leader.token, 'board_edit', {
      projectId: project.id,
      path: boardPath,
      ops: [{ op: 'insert', type: 'markdown', text: `# 白板\n\n${whiteboardMarker}` }],
    });
    expect(edited.projectId).toBe(project.id);
    expect(edited.path).toBe(boardPath);
    const nodeId = edited.changed?.[0]?.id;
    expect(nodeId, 'board_edit created node id').toBeTruthy();

    const knowledgePath = `e2e-card-${Date.now()}.md`;
    const knowledgeMarker = `知识库标记 ${uid('kb')}`;
    await mcpTool(hub, leader.token, 'knowledge_write', {
      root: 'project',
      projectId: project.id,
      path: knowledgePath,
      content: `# 卡片 E2E\n\n${knowledgeMarker}\n`,
    });

    // Image uploaded by the boss and bound to the leader room through a real
    // image message, so the leader's file reference stays readable.
    const upload = await apiFetch(hub, '/api/v1/images', {
      method: 'POST',
      body: PNG_1PX,
      headers: { 'Content-Type': 'image/png' },
    });
    expect(upload.status).toBe(200);
    const image = upload.body.data;
    expect(image.id).toMatch(/^img_/);
    await postBossMessage(hub, leader.roomId, {
      content: ['绑定图片到房间'],
      data: { images: [{ id: image.id, url: image.url }] },
    });
    // Let the fake runtimes consume the delivery so the leader is caught up
    // before its next room_say (the hub rejects a speaking agent with unread
    // messages in the room).
    await waitForStableSeq(hub, leader.roomId, { quietMs: 1500, timeout: 25_000 });

    const boardLabel = `E2E 白板 ${uid('card')}`;
    const knowledgeLabel = `E2E 知识 ${uid('card')}`;
    const fileLabel = `E2E 文件 ${uid('card')}`;
    await mcpTool(hub, leader.token, 'room_say', {
      roomId: leader.roomId,
      messages: [
        {
          kind: 'text',
          content: ['看这个白板'],
          data: {
            ref: {
              type: 'knowledge',
              root: 'project',
              projectId: project.id,
              path: boardPath,
              nodeId,
              label: boardLabel,
            },
          },
        },
        {
          kind: 'text',
          content: ['看这个知识文件'],
          data: {
            ref: {
              type: 'knowledge',
              root: 'project',
              projectId: project.id,
              path: knowledgePath,
              label: knowledgeLabel,
            },
          },
        },
        {
          kind: 'text',
          content: ['看这个附件'],
          data: { ref: { type: 'file', id: image.id, label: fileLabel } },
        },
      ],
    });

    // The stored whiteboard reference preserves the node anchor.
    const stored = await listMessagesApi(hub, leader.roomId);
    const storedBoard = stored.find(
      (m) => m.authorKind === 'leader' && (m.content || []).some((part) => part === '看这个白板'),
    );
    expect(storedBoard, 'stored whiteboard reference message').toBeTruthy();
    expect(storedBoard.data?.ref).toMatchObject({
      type: 'knowledge',
      root: 'project',
      projectId: project.id,
      path: boardPath,
      nodeId,
      label: boardLabel,
    });

    // Legacy message without data.ref (the pre-card shape). In a leader room
    // the Boss speaks through the CoS identity (boss-authorized badge).
    const legacyMarker = `旧消息 ${uid('legacy')}`;
    const legacyMessage = await postBossMessage(hub, leader.roomId, legacyMarker);

    await waitForStableSeq(hub, leader.roomId, { quietMs: 1800, timeout: 25_000 });

    // Unknown ref type: a foreign client row, seeded while the throwaway hub
    // is idle. The web must ignore the card and keep the text.
    const unknownMarker = `未知引用 ${uid('unknown')}`;
    const unknownId = seedMessage(hub, {
      roomId: leader.roomId,
      authorId: leader.agentId,
      authorKind: 'leader',
      text: unknownMarker,
      data: { ref: { type: 'hologram', id: 'not-a-target' } },
    });

    await openShell(page, { hub, path: `/rooms/${leader.roomId}` });
    const room = page.locator('.room');
    await expect(room.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
    // The floating CoS chat overlaps room content; collapse it like a user.
    const collapseCosChat = () => hideCosChat(page);
    const openRoom = async () => {
      await page.goto(`${hub.baseURL}/rooms/${leader.roomId}`, { waitUntil: 'domcontentloaded' });
      await expect(room.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });
      await collapseCosChat();
    };
    await collapseCosChat();

    const card = (label) => room.getByTestId('reference-card').filter({ hasText: label });

    // 1) Rendering: icon (svg), title and target summary for each type.
    const boardCard = card(boardLabel);
    await expect(boardCard).toBeVisible({ timeout: 20_000 });
    await expect(boardCard).toHaveAttribute('data-reference-type', 'knowledge');
    await expect(boardCard.getByTestId('reference-card-title')).toHaveText(boardLabel);
    await expect(boardCard.getByTestId('reference-card-summary')).toContainText('项目知识库');
    await expect(boardCard.getByTestId('reference-card-summary')).toContainText(boardPath);
    await expect(boardCard.locator('.reference-card-icon svg')).toBeVisible();

    const knowledgeCard = card(knowledgeLabel);
    await expect(knowledgeCard).toBeVisible();
    await expect(knowledgeCard).toHaveAttribute('data-reference-type', 'knowledge');
    await expect(knowledgeCard.getByTestId('reference-card-summary')).toContainText('项目知识库');
    await expect(knowledgeCard.getByTestId('reference-card-summary')).toContainText(knowledgePath);

    const fileCard = card(fileLabel);
    await expect(fileCard).toBeVisible();
    await expect(fileCard).toHaveAttribute('data-reference-type', 'file');
    await expect(fileCard.getByTestId('reference-card-summary')).toContainText(`附件 · ${image.id}`);
    // The attachment itself is fetched with the bearer token and previewed.
    await expect(fileCard.getByTestId('msg-image').first()).toBeVisible({ timeout: 20_000 });

    // 2) Unknown type: no card, text kept.
    const unknownItem = room.locator(`[data-testid="message-item"][data-message-id="${unknownId}"]`);
    await expect(unknownItem).toBeVisible();
    await expect(unknownItem.getByTestId('reference-card')).toHaveCount(0);
    await expect(unknownItem.getByTestId('message-text')).toContainText(unknownMarker);

    // 3) Legacy message without data.ref: unchanged text, no card.
    const legacyItem = room.locator(`[data-testid="message-item"][data-message-id="${legacyMessage.id}"]`);
    await expect(legacyItem).toBeVisible();
    await expect(legacyItem.getByTestId('reference-card')).toHaveCount(0);
    await expect(legacyItem.getByTestId('message-text')).toContainText(legacyMarker);

    // 3b) The UI send entry: pasting an internal docs link attaches a reference
    // chip and sends data.ref from the real composer.
    const knowledgeLink = `/projects/${project.id}/docs/${encodeURIComponent(knowledgePath)}`;
    const editor = room.getByTestId('chat-composer');
    await editor.fill('引用知识文件');
    await editor.evaluate((el, text) => {
      const transfer = new DataTransfer();
      transfer.setData('text/plain', text);
      const event = new ClipboardEvent('paste', { bubbles: true, cancelable: true });
      Object.defineProperty(event, 'clipboardData', { value: transfer });
      el.dispatchEvent(event);
    }, knowledgeLink);
    const chip = room.getByTestId('composer-reference');
    await expect(chip).toBeVisible();
    await expect(chip).toContainText(path.basename(knowledgePath));
    await room.getByTestId('chat-send').click();
    const quotedCard = room
      .getByTestId('reference-card')
      .filter({ has: page.getByTestId('reference-card-title').filter({ hasText: path.basename(knowledgePath) }) });
    await expect(quotedCard).toHaveCount(1, { timeout: 20_000 });
    await expect(chip).toHaveCount(0);

    // 4) Whiteboard knowledge card → project docs route, preserving the node anchor.
    await boardCard.getByTestId('reference-card-open').click();
    await expect(page).toHaveURL(
      new RegExp(`/projects/${project.id}/docs/${encodeURIComponent(boardPath)}(#|$)`),
      { timeout: 20_000 },
    );
    const boardUrl = new URL(page.url());
    expect(boardUrl.pathname).toBe(`/projects/${project.id}/docs/${boardPath}`);
    expect(decodeURIComponent(boardUrl.hash.replace(/^#/, ''))).toBe(nodeId);
    const boardPanel = page.getByTestId('docs-panel');
    await expect(boardPanel).toBeVisible({ timeout: 20_000 });
    // The anchor highlight is transient (~2s): assert it as soon as the board
    // node renders, before waiting on the slower panel-chrome fields.
    const boardNode = page.locator(`[data-testid="board-node"][data-node-id="${nodeId}"]`);
    await expect(boardNode).toBeVisible({ timeout: 20_000 });
    await expect(boardNode).toHaveClass(/is-board-highlight/, { timeout: 20_000 });
    await expect(boardPanel).toHaveAttribute('data-file-path', boardPath);
    await expect(page.getByTestId('docs-kind')).toHaveText('白板');
    await expect(page.getByTestId('docs-breadcrumbs')).toContainText(boardPath.replace(/\.board\.jsonl$/, ''));
    await expect(page.locator('[data-testid="docs-title"]')).toHaveCount(0);
    await expect(boardNode).toContainText(whiteboardMarker);

    // 5) Markdown knowledge card → project docs route.
    await openRoom();
    await expect(card(knowledgeLabel)).toBeVisible({ timeout: 20_000 });
    await card(knowledgeLabel).getByTestId('reference-card-open').click();
    await expect(page).toHaveURL(
      new RegExp(`/projects/${project.id}/docs/${encodeURIComponent(knowledgePath)}$`),
      { timeout: 20_000 },
    );
    const docPanel = page.getByTestId('docs-panel');
    await expect(docPanel).toHaveAttribute('data-state', 'ready', { timeout: 20_000 });
    await expect(docPanel).toHaveAttribute('data-file-path', knowledgePath);
    await expect(page.getByTestId('knowledge-file-body')).toContainText(knowledgeMarker);

    // 6) File card → authenticated image opens in the CURRENT window (#119):
    // the card resolves the bytes with the bearer token and navigates this page
    // to the blob: URL (no popup/new tab under PWA standalone).
    await openRoom();
    await expect(card(fileLabel)).toBeVisible({ timeout: 20_000 });
    let popupOpened = false;
    page.once('popup', () => {
      popupOpened = true;
    });
    await card(fileLabel).getByTestId('reference-card-open').click();
    await page.waitForURL(/^blob:/, { timeout: 15_000 });
    expect(popupOpened, 'file card must open in the current window (no popup)').toBe(false);
    // The blob: document really decodes the uploaded 1x1 PNG (file open works).
    await expect
      .poll(
        () =>
          page.evaluate(() => {
            const img = document.querySelector('img');
            return [document.contentType, img?.naturalWidth ?? 0, img?.naturalHeight ?? 0].join('|');
          }),
        { timeout: 15_000 },
      )
      .toBe('image/png|1|1');
  } finally {
    await iso.stop();
  }
});
