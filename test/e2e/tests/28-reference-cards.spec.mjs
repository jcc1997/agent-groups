import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  ensureOnboardingCompleted,
  mcpTool,
  openShell,
  postBossMessage,
  startIsolatedHub,
  uid,
  waitForStableSeq,
} from '../helpers.mjs';

// Reference cards (req_20261221T015421_2a3b665e) in a real browser:
// board / knowledge(project) / file(image) cards sent through the agent
// room_say API, plus the two compatibility cases that cannot be produced by
// the validated API: an unknown data.ref type and a legacy message without one.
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
  const sql = `
INSERT INTO messages (id, room_id, thread_root_id, seq, author_id, author_kind, text, kind, data, mentions, reference, client_msg_id, created_at)
VALUES (
  'msg_e2e_seed_${Date.now()}',
  '${sqlQuote(roomId)}',
  NULL,
  (SELECT COALESCE(MAX(seq), 0) + 1 FROM messages WHERE room_id = '${sqlQuote(roomId)}' AND thread_root_id IS NULL),
  '${sqlQuote(authorId)}',
  '${sqlQuote(authorKind)}',
  '${sqlQuote(text)}',
  'text',
  '${sqlQuote(JSON.stringify(data))}',
  '[]',
  NULL,
  NULL,
  '${now}'
);`;
  execFileSync('sqlite3', [path.join(hub.dataDir, 'hub.db')], { input: sql });
}

test('reference cards E2E: board/knowledge/file render+route, unknown ref falls back, legacy message unchanged', async ({ page }) => {
  const iso = await startIsolatedHub();
  const hub = iso.hub;
  try {
    await ensureOnboardingCompleted(hub);
    const leader = await createLeaderApi(hub, { name: uid('卡片 E2E Leader') });

    // Real targets: a requirement board block and a project knowledge file.
    const project = await mcpTool(hub, leader.token, 'project_create', { name: uid('卡片 E2E 项目') });
    const requirement = await mcpTool(hub, leader.token, 'requirement_create', {
      projectId: project.id,
      title: uid('卡片 E2E 需求'),
      goal: 'reference card target',
    });
    const inserted = await mcpTool(hub, leader.token, 'block_insert', {
      requirementId: requirement.id,
      text: `白板块 ${uid('blk')}`,
    });
    const blockId = inserted.block.id;
    const knowledgePath = `e2e-card-${Date.now()}.md`;
    const knowledgeMarker = `知识库标记 ${uid('kb')}`;
    await mcpTool(hub, leader.token, 'knowledge_write', {
      root: 'project',
      projectId: project.id,
      path: knowledgePath,
      content: `# 卡片 E2E\n\n${knowledgeMarker}\n`,
    });

    // Image uploaded by the boss and bound to the leader room through a real
    // image message, so the leader's file reference stays readable once the
    // backend permission check for data.ref lands.
    const upload = await apiFetch(hub, '/api/v1/images', {
      method: 'POST',
      body: PNG_1PX,
      headers: { 'Content-Type': 'image/png' },
    });
    expect(upload.status).toBe(200);
    const image = upload.body.data;
    expect(image.id).toMatch(/^img_/);
    await postBossMessage(hub, leader.roomId, {
      text: '绑定图片到房间',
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
          text: '看这个白板块',
          data: { ref: { type: 'board', requirementId: requirement.id, pageId: 'main', blockId, label: boardLabel } },
        },
        {
          text: '看这个知识文件',
          data: { ref: { type: 'knowledge', root: 'project', projectId: project.id, path: knowledgePath, label: knowledgeLabel } },
        },
        {
          text: '看这个附件',
          data: { ref: { type: 'file', id: image.id, label: fileLabel } },
        },
      ],
    });

    // Legacy message without data.ref (the pre-card shape).
    const legacyMarker = `旧消息 ${uid('legacy')}`;
    await postBossMessage(hub, leader.roomId, legacyMarker);

    await waitForStableSeq(hub, leader.roomId, { quietMs: 1800, timeout: 25_000 });

    // Unknown ref type: a foreign client row, seeded while the throwaway hub
    // is idle. The web must ignore the card and keep the text.
    const unknownMarker = `未知引用 ${uid('unknown')}`;
    seedMessage(hub, {
      roomId: leader.roomId,
      authorId: leader.agentId,
      authorKind: 'leader',
      text: unknownMarker,
      data: { ref: { type: 'hologram', id: 'not-a-target' } },
    });

    await openShell(page, { hub });
    await page.locator(`[data-testid="leader-row"][data-agent-id="${leader.agentId}"]`).click();
    await expect(page).toHaveURL(new RegExp(`/leaders/${leader.agentId}/direct`), { timeout: 15_000 });
    await expect(page.getByTestId('chat-composer')).toBeVisible({ timeout: 20_000 });

    const card = (label) => page.getByTestId('reference-card').filter({ hasText: label });

    // 1) Rendering: icon (svg), title and target summary for each type.
    const boardCard = card(boardLabel);
    await expect(boardCard).toBeVisible({ timeout: 20_000 });
    await expect(boardCard).toHaveAttribute('data-reference-type', 'board');
    await expect(boardCard.getByTestId('reference-card-title')).toHaveText(boardLabel);
    await expect(boardCard.getByTestId('reference-card-summary')).toContainText(`需求 ${requirement.id}`);
    await expect(boardCard.getByTestId('reference-card-summary')).toContainText(`块 ${blockId}`);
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
    const unknownItem = page.getByTestId('message-item').filter({ hasText: unknownMarker });
    await expect(unknownItem).toBeVisible();
    await expect(unknownItem.getByTestId('reference-card')).toHaveCount(0);
    await expect(unknownItem.getByTestId('message-text')).toContainText(unknownMarker);

    // 3) Legacy message without data.ref: unchanged text, no card.
    const legacyItem = page.locator('[data-testid="message-item"].boss').filter({ hasText: legacyMarker });
    await expect(legacyItem).toBeVisible();
    await expect(legacyItem.getByTestId('reference-card')).toHaveCount(0);
    await expect(legacyItem.getByTestId('message-text')).toContainText(legacyMarker);

    // 3b) The UI send entry: pasting an internal link attaches a reference chip
    // and sends data.ref from the real composer.
    const knowledgeLink = `/projects/${project.id}/knowledge/${encodeURIComponent(knowledgePath)}`;
    const editor = page.getByTestId('chat-composer');
    await editor.fill('引用知识文件');
    await editor.evaluate((el, text) => {
      const transfer = new DataTransfer();
      transfer.setData('text/plain', text);
      const event = new ClipboardEvent('paste', { bubbles: true, cancelable: true });
      Object.defineProperty(event, 'clipboardData', { value: transfer });
      el.dispatchEvent(event);
    }, knowledgeLink);
    const chip = page.getByTestId('composer-reference');
    await expect(chip).toBeVisible();
    await expect(chip).toContainText(path.basename(knowledgePath));
    await page.getByTestId('chat-send').click();
    const quotedCard = page
      .getByTestId('reference-card')
      .filter({ has: page.getByTestId('reference-card-title').filter({ hasText: path.basename(knowledgePath) }) });
    await expect(quotedCard).toHaveCount(1, { timeout: 20_000 });
    await expect(chip).toHaveCount(0);

    // 4) Board card → requirement board page, referenced block flashed.
    await boardCard.getByTestId('reference-card-open').click();
    await expect(page).toHaveURL(new RegExp(`/projects/${project.id}/requirement/${requirement.id}\\?`), { timeout: 20_000 });
    const boardUrl = new URL(page.url());
    expect(boardUrl.searchParams.get('view')).toBe('board');
    expect(boardUrl.searchParams.get('page')).toBe('main');
    expect(boardUrl.searchParams.get('block')).toBe(blockId);
    await expect(page.getByTestId('board-page')).toBeVisible({ timeout: 20_000 });
    const block = page.locator(`#board-block-${blockId}`);
    await expect(block).toBeVisible({ timeout: 20_000 });
    await expect(block).toHaveClass(/is-ref-target/, { timeout: 5_000 });

    // 5) Knowledge card → project knowledge reader.
    await page.goto(`${hub.baseURL}/leaders/${leader.agentId}/direct`);
    await expect(card(knowledgeLabel)).toBeVisible({ timeout: 20_000 });
    await card(knowledgeLabel).getByTestId('reference-card-open').click();
    await expect(page).toHaveURL(new RegExp(`/projects/${project.id}/knowledge/`), { timeout: 20_000 });
    const knowledgeView = page.getByTestId('knowledge-file-view');
    await expect(knowledgeView).toHaveAttribute('data-state', 'ready', { timeout: 20_000 });
    await expect(knowledgeView).toHaveAttribute('data-file-path', knowledgePath);
    await expect(page.getByTestId('knowledge-file-body')).toContainText(knowledgeMarker);

    // 6) File card → authenticated image opened in a new tab.
    await page.goto(`${hub.baseURL}/leaders/${leader.agentId}/direct`);
    await expect(card(fileLabel)).toBeVisible({ timeout: 20_000 });
    const popupPromise = page.waitForEvent('popup');
    await card(fileLabel).getByTestId('reference-card-open').click();
    const popup = await popupPromise;
    await expect.poll(() => popup.url(), { timeout: 15_000 }).toMatch(/^blob:/);
    await popup.close();
  } finally {
    await iso.stop();
  }
});
