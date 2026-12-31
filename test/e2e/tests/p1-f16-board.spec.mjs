import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  assertNoFakeScriptFailures,
  createCoSApi,
  listMessagesApi,
  mcpTool,
  openApp,
  showCosChat,
  sleep,
  startIsolatedHub,
  waitForFakeScriptLog,
} from '../helpers.mjs';

// PRD 7.3 P1 F16「用白板聊需求」: fresh isolated Hub + fake runtime script
// (`p1-f16-board.yaml`). CoS creates a project, writes a markdown whiteboard
// and opens it with page_router; Boss (real browser) then drives every
// remaining step: CoS edits one node and inserts a mermaid flowchart, Boss
// quotes a node into CoS Chat, Boss and CoS concurrently edit different nodes
// and then the same node (conflict keeps the Boss draft), and finally one
// whiteboard line is corrupted on disk and the page is reopened.

const here = path.dirname(fileURLToPath(import.meta.url));
const scriptPath = path.resolve(here, '../scripts/p1-f16-board.yaml');
const BOARD_PATH = 'prd.board.jsonl';
const COS_NAME = '小助';
const COS_HELLO = '白板写好了';
const BOSS_EDIT_REQUEST = '请把「目标」改得更具体，并在最后加一张流程图。';
const COS_EDIT_DONE = '改好了';
const QUOTE_NODE_PREFIX = '## 待定';
const BOSS_QUOTE_COMMENT = '冲突以最后修改时间为准';
const COS_QUOTE_REPLY = '收到你对「待定」那条的意见';
// Feedback 179–183: one block per line; Boss edits a single-line markdown
// block so the heading shortcut round-trips to one JSONL node.
const BOSS_NEXT_TEXT = '## 下一步：Boss 写的下一步，先做离线记账。';
const COS_EDGE_TEXT = '## 边界：CoS 改的边界，离线只追加写入，不覆盖已有账目。';
const BOSS_BG_TEXT = '## 背景：Boss 写的背景，外面常常没信号，断网也要能记一笔。';
const COS_BG_TEXT = '## 背景：CoS 刚改过的背景，断网时能记一笔，联网后补同步。';

function cosMessage(cosChat, text) {
  return cosChat.locator('[data-testid="message-item"]').filter({ hasText: text }).first();
}

async function sendInCosChat(cosChat, text) {
  const composer = cosChat.locator('[data-testid="chat-composer"]');
  const send = cosChat.locator('[data-testid="chat-send"]');
  await expect(composer).toBeVisible();
  await composer.fill(text);
  await expect(send).toBeEnabled();
  await send.click();
  await expect(cosMessage(cosChat, text)).toBeVisible({ timeout: 20_000 });
}

function boardFile(dataDir, projectId) {
  return path.join(dataDir, 'projects', projectId, 'knowledge', BOARD_PATH);
}

function readBoardLines(file) {
  return fs.readFileSync(file, 'utf8').split('\n').filter((line) => line !== '');
}

function parseLines(lines) {
  return lines.map((raw) => ({ raw, ...JSON.parse(raw) }));
}

async function fetchBoard(hub, projectId) {
  const res = await apiFetch(
    hub,
    `/api/v1/projects/${encodeURIComponent(projectId)}/board?path=${encodeURIComponent(BOARD_PATH)}`,
  );
  expect(res.status, JSON.stringify(res.body)).toBe(200);
  return res.body.data;
}

function nodeByText(board, needle) {
  const node = board.nodes.find((item) => (item.text ?? '').includes(needle));
  expect(node, `node containing ${needle} in ${JSON.stringify(board.nodes.map((n) => [n.id, n.text]))}`).toBeTruthy();
  return node;
}

function nodeLocator(page, id) {
  return page.locator(`[data-testid="board-node"][data-node-id="${id}"]`);
}

async function hoverNode(page, id) {
  const locator = nodeLocator(page, id);
  await expect(locator).toBeVisible({ timeout: 20_000 });
  await locator.scrollIntoViewIfNeeded();
  await locator.hover();
  const tools = page.locator('[data-testid="board-node-tools"]');
  await expect(tools).toHaveAttribute('data-node-id', id);
  // Feedback 180–182/201: one left toolbar with handler in the first column
  // and a stacked column (insert-above + on top, link/quote below) in the
  // gutter, vertically centered with the block text.
  await expect(tools.locator('[data-testid="board-node-handlers"] button')).toHaveCount(3);
  await expect(tools.locator('[data-testid="board-node-side-actions"]')).toHaveCount(0);
  await expect(tools.locator('[data-testid="board-node-move-up"]')).toHaveCount(0);
  await expect(tools.locator('[data-testid="board-node-handler"]')).toHaveAttribute('draggable', 'true');
  await expect(locator).not.toHaveAttribute('draggable', 'true');
  const quoteButton = tools.locator('[data-testid="board-node-quote"]');
  const plusButton = tools.locator('[data-testid="board-insert-before"]');
  await expect(quoteButton).toBeVisible();
  await expect(plusButton).toBeVisible();
  const handlerBox = await tools.locator('[data-testid="board-node-handler"]').boundingBox();
  const plusBox = await plusButton.boundingBox();
  const quoteBox = await quoteButton.boundingBox();
  const nodeBox = await locator.boundingBox();
  const boardBox = await page.getByTestId('board-view').boundingBox();
  expect(handlerBox, 'handler box').toBeTruthy();
  expect(plusBox, 'insert-above box').toBeTruthy();
  expect(quoteBox, 'quote box').toBeTruthy();
  expect(nodeBox, 'node box').toBeTruthy();
  expect(boardBox, 'board box').toBeTruthy();
  expect(handlerBox.x).toBeGreaterThanOrEqual(boardBox.x - 0.5);
  // Handler sits left of the stack; (+) and link share one column with (+) above.
  expect(handlerBox.x + handlerBox.width).toBeLessThanOrEqual(plusBox.x + 0.5);
  expect(Math.abs(plusBox.x - quoteBox.x), 'plus and link stacked in one column').toBeLessThanOrEqual(1);
  expect(plusBox.y + plusBox.height).toBeLessThanOrEqual(quoteBox.y + 0.5);
  expect(quoteBox.x + quoteBox.width).toBeLessThanOrEqual(nodeBox.x + 0.5);
  expect(
    Math.abs(handlerBox.y + handlerBox.height / 2 - (plusBox.y + quoteBox.y + quoteBox.height) / 2),
    'handler vertically centered with the stacked buttons',
  ).toBeLessThanOrEqual(4);
  expect(
    Math.abs((plusBox.y + quoteBox.y + quoteBox.height) / 2 - (nodeBox.y + nodeBox.height / 2)),
    'toolbar vertically centered with the row text',
  ).toBeLessThanOrEqual(4);
  return locator;
}

// Feedback 206 (P0): move the real mouse out of the block and across the
// gutter gap onto the toolbar; the toolbar must stay visible the whole way and
// the button must be clickable along the real pointer path.
async function verifyHoverToolbarReachable(page, id) {
  const node = nodeLocator(page, id);
  await expect(node).toBeVisible({ timeout: 20_000 });
  await node.scrollIntoViewIfNeeded();
  const tools = page.locator('[data-testid="board-node-tools"]');
  const plusButton = tools.locator('[data-testid="board-insert-before"]');
  const nodeBox = await node.boundingBox();
  expect(nodeBox, 'node box').toBeTruthy();
  const startX = nodeBox.x + Math.min(160, nodeBox.width * 0.4);
  const startY = nodeBox.y + nodeBox.height / 2;
  await page.mouse.move(startX, startY);
  await expect(tools).toHaveAttribute('data-node-id', id);
  const plusBox = await plusButton.boundingBox();
  expect(plusBox, 'insert-above box').toBeTruthy();
  const targetX = plusBox.x + plusBox.width / 2;
  const targetY = plusBox.y + plusBox.height / 2;
  const steps = 16;
  for (let i = 1; i <= steps; i += 1) {
    await page.mouse.move(
      startX + ((targetX - startX) * i) / steps,
      startY + ((targetY - startY) * i) / steps,
    );
    await expect(tools, `toolbar stays visible at step ${i}`).toHaveAttribute('data-node-id', id);
  }
  await expect(plusButton).toBeVisible();
  await plusButton.click();
  const form = page.getByTestId('board-insert-form');
  await expect(form).toBeVisible();
  await form.getByTestId('board-insert-cancel').click();
  await expect(form).toHaveCount(0);
  // Leaving both the block and the toolbar finally hides it.
  await page.mouse.move(12, 12);
  await expect(tools).toHaveCount(0, { timeout: 5_000 });
}

async function openBossEdit(page, id) {
  const node = nodeLocator(page, id);
  await expect(node).toBeVisible({ timeout: 20_000 });
  await node.scrollIntoViewIfNeeded();
  // Notion-style inline editing (feedback 121/122/169/170): clicking the block
  // opens a WYSIWYG rich-text editor directly on the rendered markdown; there
  // is no edit icon, no raw markdown textarea and no save/cancel chrome.
  await node.click();
  const editor = node.getByTestId('board-node-editor');
  await expect(editor).toBeVisible();
  await expect(editor).toHaveAttribute('contenteditable', 'true');
  await expect(node.getByTestId('board-node-save')).toHaveCount(0);
  await expect(node.getByTestId('board-node-cancel')).toHaveCount(0);
  return node;
}

// Type markdown blocks through the WYSIWYG editor the way a person does:
// "## " becomes a real heading via the editor input rule and Enter starts the
// next block paragraph, so raw markdown source is never shown or edited.
async function typeBlocks(page, editor, markdown) {
  await editor.click();
  await page.keyboard.press('ControlOrMeta+A');
  await page.keyboard.press('Backspace');
  const blocks = markdown.split('\n\n');
  for (let i = 0; i < blocks.length; i += 1) {
    if (i > 0) await page.keyboard.press('Enter');
    await page.keyboard.type(blocks[i]);
  }
}

async function startBossEdit(page, id, text) {
  const node = await openBossEdit(page, id);
  const editor = node.getByTestId('board-node-editor');
  await typeBlocks(page, editor, text);
  return node;
}

// Notion-style auto-save: leaving the block flushes the pending draft at once
// (the idle timer is the fallback while the caret stays in the block).
async function leaveBoardEditor(page) {
  await page.locator('[data-testid="docs-panel"] .docs-panel-head').click();
}

// Feedback 137: clicking outside an empty composer hides the whole window;
// with a draft it collapses to the compact bar. Either way the dialog stops
// covering the whiteboard while Boss works on it.
async function collapseCosChat(page) {
  const chat = page.locator('[data-testid="cos-chat"]');
  if ((await chat.getAttribute('data-cos-chat-state')) === 'open') {
    await page.evaluate(() => {
      document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
    });
  }
  await expect(chat).not.toHaveAttribute('data-cos-chat-state', 'open', { timeout: 5_000 });
}

async function quoteNodeToChat(page, id) {
  await collapseCosChat(page);
  await hoverNode(page, id);
  await page.locator('[data-testid="board-node-quote"]').click();
  // Clicking a board control outside the floating window collapses/hides it
  // (feedback 039/137); the quote waits in the inbox until Boss reopens the
  // chat from the compact bar or the topbar toggle.
  const chat = page.locator('[data-testid="cos-chat"]');
  const state = await chat.getAttribute('data-cos-chat-state');
  if (state === 'collapsed') {
    await chat.locator('[data-testid="chat-composer"]').click();
  } else if (state !== 'open') {
    await page.getByTestId('cos-status-toggle').click();
  }
  await expect(chat).toHaveAttribute('data-cos-chat-state', 'open', { timeout: 5_000 });
}

async function appendToComposer(page, composer, text) {
  await composer.evaluate((el) => {
    el.focus();
    const range = document.createRange();
    range.selectNodeContents(el);
    range.collapse(false);
    const selection = window.getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
  });
  await page.keyboard.type(text);
}

test('P1 F16 whiteboard conversation: auto-open, quote, concurrent edits, conflict and bad line', async ({ page }) => {
  test.setTimeout(180_000);
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  const iso = await startIsolatedHub({
    env: {
      AG_E2E_FAKE_RUNTIME: '1',
      AG_FAKE_SCRIPT: scriptPath,
      AG_FAKE_SCRIPT_SPEED: '1',
    },
  });
  const hub = iso.hub;
  const nodeDataDir = hub.nodeDataDir;

  try {
    // Create the singleton CoS through the real API (which returns its token),
    // then let the onboarding page finish and kick off the scripted CoS.
    const cos = await createCoSApi(hub, { runtime: 'fake', name: COS_NAME });
    expect(cos.token).toBeTruthy();

    await openApp(page, { hub, path: '/rooms' });
    await expect(page).toHaveURL(/\/rooms$/, { timeout: 30_000 });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    const cosChat = page.locator('[data-testid="cos-chat"]');
    // Feedback 174: page entry starts hidden; Boss opens CoS Chat explicitly.
    await showCosChat(page);
    await expect(cosChat).toBeVisible({ timeout: 20_000 });
    await expect(cosChat).toHaveAttribute('data-cos-chat-state', 'open');

    /* ---------------- CoS creates project, writes board, opens it ---------------- */
    await expect(cosMessage(cosChat, COS_HELLO)).toBeVisible({ timeout: 30_000 });
    await expect(page).toHaveURL(/\/projects\/[^/]+\/docs\/prd\.board\.jsonl$/, { timeout: 20_000 });
    const boardMatch = /^\/projects\/([^/]+)\/docs\/prd\.board\.jsonl$/.exec(new URL(page.url()).pathname);
    expect(boardMatch, `board URL ${page.url()}`).toBeTruthy();
    const projectId = decodeURIComponent(boardMatch[1]);
    const file = boardFile(hub.dataDir, projectId);

    await expect(page.getByTestId('docs-panel')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('docs-kind')).toHaveText('白板');
    await expect(page.getByTestId('docs-breadcrumbs')).toContainText('根目录');
    await expect(page.getByTestId('docs-breadcrumbs')).toContainText('prd');
    await expect(page.locator('[data-testid="docs-title"]')).toHaveCount(0);
    await expect(page.locator('[data-testid="board-node"]')).toHaveCount(5);
    await expect(page.getByTestId('docs-panel')).toContainText('记账本断网时也能记一笔');

    // Feedback 167: new nodes default to markdown — no type dropdown by the append line.
    await expect(page.getByTestId('board-append-input')).toBeVisible();
    await expect(page.getByTestId('board-append-type')).toHaveCount(0);

    // Feedback 128: no document dock specialization — the whiteboard keeps its
    // full width and CoS Chat floats centered in the viewport like on every page.
    await expect(page.getByTestId('knowledge-page')).not.toHaveClass(/is-cos-chat-docked/);
    await expect(page.getByTestId('knowledge-page')).not.toHaveAttribute('data-cos-chat-docked', 'true');
    expect(await page.getByTestId('knowledge-page').getAttribute('data-cos-chat-inset')).toBeNull();
    const chatBox = await cosChat.boundingBox();
    const viewport = page.viewportSize();
    expect(chatBox, 'chat box').toBeTruthy();
    expect(viewport, 'viewport').toBeTruthy();
    expect(
      Math.abs(chatBox.x + chatBox.width / 2 - viewport.width / 2),
      `CoS Chat is centered (chat=${JSON.stringify(chatBox)}, viewport=${JSON.stringify(viewport)})`,
    ).toBeLessThanOrEqual(2);

    const initialBoard = await fetchBoard(hub, projectId);
    expect(initialBoard.nodes).toHaveLength(5);
    expect(initialBoard.badLines).toHaveLength(0);
    expect(initialBoard.nodes.every((node) => node.type === 'markdown')).toBe(true);
    const targetNode = nodeByText(initialBoard, '# 记账本需求');
    const backgroundNode = nodeByText(initialBoard, '## 背景');
    const pendingNode = nodeByText(initialBoard, QUOTE_NODE_PREFIX);
    const nextNode = nodeByText(initialBoard, '## 下一步');
    const edgeNode = nodeByText(initialBoard, '## 边界');
    expect(fs.existsSync(file), `board file ${file}`).toBe(true);

    // Feedback 205: no TOC column is reserved; the board content grows to the
    // available width (left gutter + a small right safety padding only).
    const boardLayoutBox = await page.locator('.docs-board-layout').boundingBox();
    const boardMainBox = await page.getByTestId('board-nodes').boundingBox();
    const mainPaddingRight = await page
      .getByTestId('board-nodes')
      .evaluate((el) => getComputedStyle(el).paddingRight);
    expect(boardLayoutBox, 'board layout box').toBeTruthy();
    expect(boardMainBox, 'board main box').toBeTruthy();
    expect(mainPaddingRight).toBe('20px');
    expect(Math.abs(boardMainBox.x - (boardLayoutBox.x + 60))).toBeLessThanOrEqual(2);
    expect(Math.abs(boardMainBox.width - (boardLayoutBox.width - 60))).toBeLessThanOrEqual(2);
    const initialNodeBox = await nodeLocator(page, targetNode.id).boundingBox();
    expect(initialNodeBox, 'initial node box').toBeTruthy();
    expect(initialNodeBox.width).toBeGreaterThan(540);
    expect(Math.abs(initialNodeBox.width - (boardMainBox.width - 20))).toBeLessThanOrEqual(2);

    /* ---------------- Boss asks: edit one node + insert a flowchart ---------------- */
    // Compact rows (203) and the wider column (205) let this board fit a 900px
    // viewport; use a shorter one so reading-position preservation during the
    // live update below is actually exercised.
    await page.setViewportSize({ width: 1440, height: 600 });
    await sleep(100);
    // Boss is reading around the 「待定」 node; remember the scroll and its position.
    const pendingLocator = nodeLocator(page, pendingNode.id);
    await pendingLocator.scrollIntoViewIfNeeded();
    await sleep(250);
    const scrollBefore = await page.locator('.main').evaluate((el) => ({ top: el.scrollTop, height: el.scrollHeight, client: el.clientHeight }));
    expect(scrollBefore.height).toBeGreaterThan(scrollBefore.client);
    const pendingRectBefore = await pendingLocator.boundingBox();
    expect(pendingRectBefore).toBeTruthy();

    const linesBefore = readBoardLines(file);
    const recordsBefore = parseLines(linesBefore);
    expect(recordsBefore).toHaveLength(5);

    await sendInCosChat(cosChat, BOSS_EDIT_REQUEST);
    // The edit highlight is transient (~2s): start waiting for it in parallel
    // with the CoS completion message instead of after the mermaid asserts.
    const updatedTarget = nodeLocator(page, targetNode.id);
    await Promise.all([
      expect(cosMessage(cosChat, COS_EDIT_DONE)).toBeVisible({ timeout: 25_000 }),
      expect(updatedTarget).toHaveClass(/is-board-highlight/, { timeout: 25_000 }),
    ]);

    const mermaidNode = page.locator('[data-testid="board-node"][data-node-type="mermaid"]');
    await expect(mermaidNode).toHaveCount(1, { timeout: 20_000 });
    await expect(mermaidNode.locator('.md-mermaid-diagram svg')).toBeVisible({ timeout: 20_000 });
    await expect(mermaidNode.locator('.md-mermaid-fallback, .md-mermaid-error')).toHaveCount(0);
    await expect(mermaidNode).toContainText('打开记账本');
    await expect(mermaidNode).toContainText('有网络');

    // Feedback 204: the mermaid SVG fills the content width instead of
    // rendering tiny at the old fixed column width.
    const mermaidNodeBox = await mermaidNode.boundingBox();
    const mermaidSvgBox = await mermaidNode.locator('.md-mermaid-diagram svg').boundingBox();
    expect(mermaidNodeBox, 'mermaid node box').toBeTruthy();
    expect(mermaidSvgBox, 'mermaid svg box').toBeTruthy();
    expect(mermaidSvgBox.width).toBeGreaterThan(500);
    expect(mermaidSvgBox.width).toBeGreaterThanOrEqual(mermaidNodeBox.width - 2);
    expect(mermaidSvgBox.height).toBeGreaterThan(90);

    await expect(updatedTarget).toContainText('断网时也能记一笔、改一笔', { timeout: 20_000 });

    // Only the changed node lights up; other nodes stay as they were.
    for (const node of [backgroundNode, pendingNode, nextNode, edgeNode]) {
      await expect(nodeLocator(page, node.id)).not.toHaveClass(/is-board-highlight/);
    }

    // Boss's reading position did not move.
    const scrollAfter = await page.locator('.main').evaluate((el) => ({ top: el.scrollTop, height: el.scrollHeight, client: el.clientHeight }));
    expect(Math.abs(scrollAfter.top - scrollBefore.top)).toBeLessThanOrEqual(2);
    const pendingRectAfter = await pendingLocator.boundingBox();
    expect(Math.abs(pendingRectAfter.y - pendingRectBefore.y)).toBeLessThanOrEqual(2);

    // File-level diff: exactly the edited line changed, the mermaid line is the only addition.
    const linesAfter = readBoardLines(file);
    expect(linesAfter).toHaveLength(linesBefore.length + 1);
    const recordsAfter = parseLines(linesAfter);
    expect(recordsAfter).toHaveLength(recordsBefore.length + 1);
    const byIdBefore = new Map(recordsBefore.map((r) => [r.id, r]));
    const byIdAfter = new Map(recordsAfter.map((r) => [r.id, r]));
    for (const [id, before] of byIdBefore) {
      const after = byIdAfter.get(id);
      expect(after, `node ${id} kept in file`).toBeTruthy();
      if (id === targetNode.id) {
        expect(after.raw).not.toBe(before.raw);
        expect(after.rev).toBe(before.rev + 1);
        expect(after.text).toContain('断网时也能记一笔、改一笔');
      } else {
        expect(after.raw, `unchanged line for ${id}`).toBe(before.raw);
      }
    }
    const addedRecords = recordsAfter.filter((r) => !byIdBefore.has(r.id));
    expect(addedRecords).toHaveLength(1);
    expect(addedRecords[0].type).toBe('mermaid');
    expect(addedRecords[0].text).toContain('flowchart LR');
    expect(addedRecords[0].id).toBe((await fetchBoard(hub, projectId)).nodes.find((n) => n.type === 'mermaid').id);
    // Order: original nodes unchanged and in order, mermaid appended at the end.
    expect(recordsAfter.slice(0, recordsBefore.length).map((r) => r.id)).toEqual(recordsBefore.map((r) => r.id));
    expect(recordsAfter[recordsAfter.length - 1].type).toBe('mermaid');

    /* ---------------- Boss quotes a node into chat and comments ---------------- */
    const quoteNode = nodeByText(await fetchBoard(hub, projectId), QUOTE_NODE_PREFIX);
    const quoteUrl = `/projects/${encodeURIComponent(projectId)}/docs/${BOARD_PATH}#${quoteNode.id}`;
    await quoteNodeToChat(page, quoteNode.id);
    const composer = cosChat.locator('[data-testid="chat-composer"]');
    await expect(composer).toContainText(quoteNode.text.split('\n')[0]);
    await expect(cosChat.locator('[data-testid="composer-reference"]')).toBeVisible();
    await expect(cosChat.locator('[data-testid="composer-reference-label"]')).toContainText('prd');
    await appendToComposer(page, composer, BOSS_QUOTE_COMMENT);
    await expect(cosChat.locator('[data-testid="chat-send"]')).toBeEnabled();
    await cosChat.locator('[data-testid="chat-send"]').click();

    const bossQuoteMessage = cosMessage(cosChat, BOSS_QUOTE_COMMENT);
    await expect(bossQuoteMessage).toBeVisible({ timeout: 20_000 });
    await expect(bossQuoteMessage).toContainText(QUOTE_NODE_PREFIX);
    await expect(bossQuoteMessage).toContainText(quoteUrl);
    const quoteCard = bossQuoteMessage.locator('[data-testid="reference-card"]');
    await expect(quoteCard).toBeVisible();
    await expect(quoteCard).toHaveAttribute('data-reference-type', 'knowledge');
    await expect(quoteCard.getByTestId('reference-card-title')).toContainText('prd');

    const reply = cosMessage(cosChat, COS_QUOTE_REPLY);
    await expect(reply).toBeVisible({ timeout: 25_000 });

    // The stored message carries the quoted original text + canonical node link,
    // and the delivered wake to CoS carries both too.
    const roomId = cos.roomId || (await apiFetch(hub, '/api/v1/cos')).body.data.roomId;
    const messages = await listMessagesApi(hub, roomId);
    const storedQuote = messages.find((m) => m.authorKind === 'boss' && JSON.stringify(m.content).includes(BOSS_QUOTE_COMMENT));
    expect(storedQuote, 'stored Boss quote message').toBeTruthy();
    const storedText = (storedQuote.content || []).map((part) => (typeof part === 'string' ? part : JSON.stringify(part))).join('\n');
    expect(storedText).toContain(quoteNode.text);
    expect(storedText).toContain(quoteUrl);
    expect(storedQuote.data?.ref).toMatchObject({
      type: 'knowledge',
      root: 'project',
      projectId,
      path: BOARD_PATH,
      nodeId: quoteNode.id,
    });
    // CoS was woken by the quote message (the fake-script log keeps only the
    // first 120 chars of the wake text, so assert the quoted original text
    // starts the wake; the stored message and its ref carry the full node link).
    await waitForFakeScriptLog(
      nodeDataDir,
      (rows) =>
        rows.some(
          (row) =>
            row.type === 'wake' &&
            row.agent === 'CoS' &&
            row.segment === 3 &&
            typeof row.text === 'string' &&
            row.text.includes(QUOTE_NODE_PREFIX),
        ),
      { timeout: 15_000, message: 'CoS wake for quoted node carries the quoted original text' },
    );

    /* ---------------- Concurrent edit: two different nodes both save ---------------- */
    const beforeDifferent = await fetchBoard(hub, projectId);
    const nextNow = nodeByText(beforeDifferent, '## 下一步');
    const edgeNow = nodeByText(beforeDifferent, '## 边界');
    await collapseCosChat(page);
    // Feedback 206: with the chat panel out of the way, the real pointer path
    // from the block text to the left toolbar keeps the toolbar open and clickable.
    await verifyHoverToolbarReachable(page, nextNow.id);
    const nextLocator = await startBossEdit(page, nextNow.id, BOSS_NEXT_TEXT);
    // The rich editor shows rendered headings, never raw "## 下一步" source.
    await expect(nextLocator.getByTestId('board-node-editor')).toContainText('Boss 写的下一步');
    await expect(nextLocator.getByTestId('board-node-editor')).not.toContainText('## 下一步');

    const [, cosEditEdge] = await Promise.all([
      leaveBoardEditor(page),
      mcpTool(hub, cos.token, 'board_edit', {
        projectId,
        path: BOARD_PATH,
        ops: [{ op: 'update', id: edgeNow.id, rev: edgeNow.rev, text: COS_EDGE_TEXT }],
      }),
    ]);
    expect(cosEditEdge.changed[0].id).toBe(edgeNow.id);

    await expect(nodeLocator(page, nextNow.id)).toContainText('Boss 写的下一步', { timeout: 20_000 });
    await expect(nodeLocator(page, nextNow.id).getByTestId('board-node-editor')).toHaveCount(0);
    await expect(nodeLocator(page, edgeNow.id)).toContainText('CoS 改的边界', { timeout: 20_000 });
    await expect(page.getByTestId('board-conflict')).toHaveCount(0);
    const afterDifferent = await fetchBoard(hub, projectId);
    expect(afterDifferent.nodes.find((n) => n.id === nextNow.id).text).toBe(BOSS_NEXT_TEXT);
    expect(afterDifferent.nodes.find((n) => n.id === edgeNow.id).text).toBe(COS_EDGE_TEXT);
    const differentRecords = parseLines(readBoardLines(file));
    expect(differentRecords.find((r) => r.id === nextNow.id).text).toBe(BOSS_NEXT_TEXT);
    expect(differentRecords.find((r) => r.id === edgeNow.id).text).toBe(COS_EDGE_TEXT);

    /* ---------------- Concurrent edit: same node conflicts, Boss draft kept ---------------- */
    const beforeSame = await fetchBoard(hub, projectId);
    const bgNow = nodeByText(beforeSame, '## 背景');
    await collapseCosChat(page);
    // Boss opens the block (no draft yet); CoS then saves a newer revision of
    // the same node before Boss types, so the remote hint appears first.
    const bgLocator = await openBossEdit(page, bgNow.id);
    const bgEditor = bgLocator.getByTestId('board-node-editor');

    const cosEditBg = await mcpTool(hub, cos.token, 'board_edit', {
      projectId,
      path: BOARD_PATH,
      ops: [{ op: 'update', id: bgNow.id, rev: bgNow.rev, text: COS_BG_TEXT }],
    });
    expect(cosEditBg.changed[0].rev).toBe(bgNow.rev + 1);

    const remoteHint = bgLocator.getByTestId('board-node-remote-hint');
    await expect(remoteHint).toBeVisible({ timeout: 20_000 });
    await expect(remoteHint).toContainText('CoS 刚改过这里');
    await expect(bgLocator.getByTestId('board-node-remote-actual')).toContainText('CoS 刚改过的背景');

    // Boss types the new content: the idle auto-save commits with the stale
    // original rev -> conflict, newer CoS content shown, Boss draft kept.
    await typeBlocks(page, bgEditor, BOSS_BG_TEXT);
    const conflict = bgLocator.getByTestId('board-conflict');
    await expect(conflict).toBeVisible({ timeout: 20_000 });
    await expect(conflict).toContainText('CoS 刚改过这里');
    await expect(conflict.getByTestId('board-conflict-actual')).toContainText('CoS 刚改过的背景');
    await expect(bgEditor).toContainText('Boss 写的背景');
    await expect(bgEditor).not.toContainText('## 背景');
    const onDiskDuringConflict = parseLines(readBoardLines(file)).find((r) => r.id === bgNow.id);
    expect(onDiskDuringConflict.text).toBe(COS_BG_TEXT);

    // Boss explicitly retries with the latest revision; Boss text is saved.
    await conflict.getByTestId('board-conflict-retry').click();
    await expect(bgLocator.getByTestId('board-conflict')).toHaveCount(0, { timeout: 20_000 });
    // Wait for the retry save to finish and close the editor before reading disk.
    await expect(bgLocator.getByTestId('board-node-editor')).toHaveCount(0, { timeout: 20_000 });
    await expect(nodeLocator(page, bgNow.id)).toContainText('Boss 写的背景', { timeout: 20_000 });
    await expect
      .poll(() => parseLines(readBoardLines(file)).find((r) => r.id === bgNow.id)?.text, { timeout: 20_000 })
      .toBe(BOSS_BG_TEXT);
    const afterResolve = parseLines(readBoardLines(file)).find((r) => r.id === bgNow.id);
    expect(afterResolve.text).toBe(BOSS_BG_TEXT);
    expect(afterResolve.rev).toBe(bgNow.rev + 2);

    /* ---------------- Corrupt one line on disk, reopen the page ---------------- */
    const goodBoard = await fetchBoard(hub, projectId);
    const goodDocs = parseLines(readBoardLines(file));
    const corruptIndex = 3;
    const corruptLineNo = corruptIndex + 1;
    const brokenRaw = '{"id":"nbad","rev":1,"type":"markdown","text":"手工弄坏的一行"';
    const corrupted = [...goodDocs.map((r) => r.raw)];
    corrupted[corruptIndex] = brokenRaw;
    fs.writeFileSync(file, `${corrupted.join('\n')}\n`, 'utf8');

    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await expect(page).toHaveURL(/\/projects\/[^/]+\/docs\/prd\.board\.jsonl$/);
    await expect(page.getByTestId('docs-panel')).toBeVisible({ timeout: 20_000 });
    const badLine = page.getByTestId('board-bad-line');
    await expect(badLine).toHaveCount(1, { timeout: 20_000 });
    await expect(badLine).toHaveAttribute('data-line', String(corruptLineNo));
    await expect(badLine).toHaveAttribute('data-kind', 'invalid_json');
    await expect(badLine).toContainText(`第 ${corruptLineNo} 行无法显示`);
    await expect(badLine).toContainText('invalid JSON');
    await badLine.locator('summary').click();
    await expect(badLine.getByTestId('board-bad-line-raw')).toBeVisible();
    await expect(badLine.getByTestId('board-bad-line-raw')).toHaveText(brokenRaw);

    // Every remaining valid node still renders normally, including the flowchart.
    await expect(page.locator('[data-testid="board-node"]')).toHaveCount(goodBoard.nodes.length - 1);
    await expect(nodeLocator(page, targetNode.id)).toContainText('断网时也能记一笔、改一笔');
    await expect(nodeLocator(page, bgNow.id)).toContainText('Boss 写的背景');
    await expect(nodeLocator(page, pendingNode.id)).toContainText('同步冲突时以哪边为准');
    await expect(nodeLocator(page, edgeNode.id)).toContainText('CoS 改的边界');
    await expect(page.locator('[data-testid="board-node"][data-node-type="mermaid"]')).toHaveCount(1);
    await expect(page.locator('[data-testid="board-node"][data-node-type="mermaid"] .md-mermaid-diagram svg')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('board-error')).toHaveCount(0);

    const badBoard = await fetchBoard(hub, projectId);
    expect(badBoard.badLines).toHaveLength(1);
    expect(badBoard.badLines[0].line).toBe(corruptLineNo);
    expect(badBoard.nodes).toHaveLength(goodBoard.nodes.length - 1);

    /* ---------------- Single-block editing: markdown shortcut + Enter ---------------- */
    await collapseCosChat(page);
    const todoNow = nodeByText(badBoard, '## 待定');
    const todoLocator = nodeLocator(page, todoNow.id);
    await todoLocator.scrollIntoViewIfNeeded();
    await sleep(150);
    // Feedback 202: entering edit must not jump the page scroll or the block box.
    const editScrollBefore = await page.locator('.main').evaluate((el) => el.scrollTop);
    const editWindowBefore = await page.evaluate(() => window.scrollY);
    const editBoxBefore = await todoLocator.boundingBox();
    await openBossEdit(page, todoNow.id);
    await sleep(150);
    const editScrollAfter = await page.locator('.main').evaluate((el) => el.scrollTop);
    const editWindowAfter = await page.evaluate(() => window.scrollY);
    const editBoxAfter = await todoLocator.boundingBox();
    expect(editBoxBefore, 'node box before edit').toBeTruthy();
    expect(editBoxAfter, 'node box after edit').toBeTruthy();
    expect(Math.abs(editScrollAfter - editScrollBefore), 'entering edit keeps scrollTop').toBeLessThanOrEqual(1);
    expect(Math.abs(editWindowAfter - editWindowBefore), 'entering edit keeps window scroll').toBeLessThanOrEqual(1);
    expect(Math.abs(editBoxAfter.y - editBoxBefore.y), 'entering edit keeps node y').toBeLessThanOrEqual(1);
    expect(Math.abs(editBoxAfter.height - editBoxBefore.height), 'entering edit keeps node height').toBeLessThanOrEqual(1);
    const todoEditor = todoLocator.getByTestId('board-node-editor');
    await expect(todoEditor).toContainText('同步冲突时以哪边为准');
    await typeBlocks(page, todoEditor, '## 待定：Boss 新加');
    await expect(todoEditor).toContainText('待定：Boss 新加');
    await expect(todoEditor).not.toContainText('## 待定');

    // The inline editor autosaves ~450ms after typing and Enter is ignored
    // while that save is submitting (onEditorEnterEnd returns early). Wait for
    // the autosave to land and the editor to settle before pressing Enter.
    await expect
      .poll(async () => {
        const board = await fetchBoard(hub, projectId);
        const saved = board.nodes.find((node) => node.id === todoNow.id);
        return saved?.text === '## 待定：Boss 新加';
      }, { timeout: 15_000 })
      .toBe(true);
    await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));

    // Enter at the end opens a fresh block after this node; it becomes a new
    // single-line node once Boss types into it and leaves the block.
    await page.keyboard.press('Enter');
    const pending = page.getByTestId('board-node-pending');
    await expect(pending).toBeVisible();
    const pendingEditor = pending.getByTestId('board-node-editor');
    await pendingEditor.click();
    await page.keyboard.type('记录一条新的验收项');
    await leaveBoardEditor(page);
    await expect(pending).toHaveCount(0, { timeout: 20_000 });

    await expect
      .poll(async () => {
        const board = await fetchBoard(hub, projectId);
        return board.nodes.some((node) => node.text === '记录一条新的验收项');
      }, { timeout: 20_000 })
      .toBe(true);
    const afterBlocks = await fetchBoard(hub, projectId);
    const todoSaved = afterBlocks.nodes.find((node) => node.id === todoNow.id);
    expect(todoSaved.text).toBe('## 待定：Boss 新加');
    const newBlock = afterBlocks.nodes.find((node) => node.text === '记录一条新的验收项');
    expect(newBlock, 'new single-line block inserted after the edited node').toBeTruthy();
    expect(
      afterBlocks.nodes[afterBlocks.nodes.findIndex((node) => node.id === todoNow.id) + 1].id,
    ).toBe(newBlock.id);
    // New and edited blocks are stored as one line each (the fixture's older
    // legacy multi-line nodes stay untouched).
    expect(String(todoSaved.text)).not.toContain('\n');
    expect(String(newBlock.text)).not.toContain('\n');
    expect(String(afterBlocks.nodes.find((node) => node.id === bgNow.id).text)).not.toContain('\n');
    expect(String(afterBlocks.nodes.find((node) => node.id === edgeNow.id).text)).not.toContain('\n');
    expect(readBoardLines(file).some((line) => line.includes('"记录一条新的验收项"'))).toBe(true);

    /* ---------------- TOC: single-line headings only, fixed floating card + pill toggle (200) ---------------- */
    const toc = page.getByTestId('board-toc');
    await expect(toc).toBeVisible();
    await expect(toc).toHaveCSS('position', 'fixed');
    const tocItems = page.locator('[data-testid="board-toc-item"]');
    await expect(tocItems).toHaveText([
      '背景：Boss 写的背景，外面常常没信号，断网也要能记一笔。',
      '待定：Boss 新加',
      '边界：CoS 改的边界，离线只追加写入，不覆盖已有账目。',
    ]);
    // Expanded: header 「目录」 + round ghost chevron button on a floating card.
    await expect(toc.getByTestId('board-toc-title')).toHaveText('目录');
    await expect(toc.getByTestId('board-toc-title')).toHaveCSS('font-size', '10px');
    await expect(toc.locator('.board-toc-head')).toHaveCSS('border-bottom-style', 'solid');
    const tocToggle = page.getByTestId('board-toc-toggle');
    await expect(tocToggle.locator('svg')).toHaveCount(1);
    await expect(tocToggle).toHaveText('');
    const toggleBox = await tocToggle.boundingBox();
    expect(toggleBox, 'toc toggle box').toBeTruthy();
    expect(Math.abs(toggleBox.width - toggleBox.height)).toBeLessThanOrEqual(1);
    expect(toggleBox.width).toBeGreaterThanOrEqual(34);
    await expect(tocToggle).toHaveCSS('border-radius', '999px');
    // Collapsed: a 「目录」 pill with chevron, never a lone square arrow.
    await tocToggle.click();
    await expect(toc).toHaveClass(/is-collapsed/);
    await expect(tocToggle).toHaveAttribute('aria-expanded', 'false');
    await expect(tocToggle).toHaveAttribute('aria-label', '展开目录');
    await expect(tocToggle).toContainText('目录');
    await expect(tocToggle.locator('svg')).toHaveCount(1);
    const pillBox = await tocToggle.boundingBox();
    expect(pillBox, 'collapsed toc pill box').toBeTruthy();
    expect(pillBox.width).toBeGreaterThan(pillBox.height + 10);
    expect(pillBox.height).toBeGreaterThanOrEqual(32);
    await tocToggle.click();
    await expect(toc).not.toHaveClass(/is-collapsed/);
    await expect(tocToggle).toHaveAttribute('aria-expanded', 'true');
    await expect(tocToggle).toHaveText('');
    await expect(toc.getByTestId('board-toc-title')).toHaveText('目录');
    const tocBox = await toc.boundingBox();
    const tocViewport = page.viewportSize();
    expect(tocBox.x + tocBox.width).toBeLessThanOrEqual(tocViewport.width);
    expect(tocBox.x).toBeGreaterThanOrEqual((await page.getByTestId('board-view').boundingBox()).x);

    assertNoFakeScriptFailures(nodeDataDir);
    expect(pageErrors, `page errors: ${pageErrors.join(' | ')}`).toEqual([]);
  } finally {
    await iso.stop();
  }
});
