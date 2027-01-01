import fs from 'node:fs';
import path from 'node:path';
import { expect, test } from '@playwright/test';
import { openShell, showCosChat } from '../helpers.mjs';

// Feedback #003 (issue #142): the CoS window is persistent. Page entry paints
// the input-only bar; clicking outside falls back to that bar with or without
// a draft; only the project header's rightmost 「-」 fully closes it (persisted
// in localStorage); expanding and collapsing animate (none under
// prefers-reduced-motion). Phones keep the collapsed bar clear of MobileNav.
const EVIDENCE_DIR = process.env.COS_WINDOW_EVIDENCE_DIR || '';

async function shot(page, name) {
  if (!EVIDENCE_DIR) return;
  fs.mkdirSync(EVIDENCE_DIR, { recursive: true });
  await page.screenshot({ path: path.join(EVIDENCE_DIR, name) });
}

function outsideClick(page) {
  return page.evaluate(() => {
    document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
  });
}

function transitionOf(locator) {
  return locator.evaluate((el) => {
    const style = getComputedStyle(el);
    return { property: style.transitionProperty, duration: style.transitionDuration };
  });
}

test('issue 142: persistent CoS window — 「-」 closes, outside click collapses to input, expand/collapse animate', async ({ page }) => {
  test.setTimeout(90_000);
  await openShell(page);
  const chat = page.locator('[data-testid="cos-chat"]');

  /* 1) Page entry: persistent input-only bar, the dialog never auto-opens. */
  await expect(chat).toHaveAttribute('data-cos-chat-state', 'collapsed', { timeout: 20_000 });
  await expect(chat).toBeVisible();
  await expect(chat.locator('[data-testid="chat-composer"]')).toBeVisible();
  await expect(chat.locator('.cos-chat-body')).toHaveAttribute('aria-hidden', 'true');
  expect((await transitionOf(chat)).property).toContain('transform');
  await shot(page, '142-1-entry-collapsed.png');

  /* 2) Expand from the topbar toggle: full dialog, animated frame. */
  await page.getByTestId('cos-status-toggle').click();
  await expect(chat).toHaveAttribute('data-cos-chat-state', 'open', { timeout: 10_000 });
  await expect(chat).toHaveClass(/is-open/);
  const openTransition = await transitionOf(chat);
  expect(openTransition.property).toContain('transform');
  expect(openTransition.property).toContain('width');

  const header = chat.locator('[data-testid="cos-chat-project-header"]');
  const minimize = chat.locator('[data-testid="cos-chat-minimize"]');
  await expect(minimize).toBeVisible();
  await expect(minimize).toHaveAttribute('aria-label', '关闭 CoS 对话窗');
  await expect(minimize).toHaveAttribute('title', /关闭 CoS 对话窗/);
  const headerBox = await header.boundingBox();
  const minimizeBox = await minimize.boundingBox();
  expect(minimizeBox.x + minimizeBox.width).toBeGreaterThan(headerBox.x + headerBox.width - 16);
  await shot(page, '142-2-open.png');

  /* 3) Outside click with an empty composer collapses to the input bar. */
  await outsideClick(page);
  await expect(chat).toHaveAttribute('data-cos-chat-state', 'collapsed');
  await expect(chat).toBeVisible();
  await expect(chat.locator('[data-testid="chat-composer"]')).toBeVisible();
  await expect(chat.locator('.cos-chat-body')).toHaveAttribute('aria-hidden', 'true');
  await shot(page, '142-3-outside-collapsed.png');

  /* 4) With a draft: expand from the bar, type, outside click keeps the draft
        in the collapsed bar and never hides the window. */
  const DRAFT = '草稿：点外面不许丢我';
  await chat.locator('[data-testid="chat-composer"]').click();
  await expect(chat).toHaveAttribute('data-cos-chat-state', 'open');
  const composer = chat.locator('[data-testid="chat-composer"]');
  await composer.fill(DRAFT);
  await expect(composer).toContainText(DRAFT);
  await outsideClick(page);
  await expect(chat).toHaveAttribute('data-cos-chat-state', 'collapsed');
  await expect(chat).toBeVisible();
  await expect(composer).toContainText(DRAFT);

  /* 5) 「-」 fully closes and persists across reload; topbar reopens it. */
  await showCosChat(page);
  await chat.locator('[data-testid="cos-chat-minimize"]').click();
  await expect(chat).toHaveAttribute('data-cos-chat-state', 'hidden');
  await expect(chat).toBeHidden();
  expect(await page.evaluate(() => localStorage.getItem('ag.cosChat.closed.v1'))).toBe('1');
  await shot(page, '142-4-closed.png');

  await page.reload({ waitUntil: 'domcontentloaded' });
  await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
  await expect(chat).toHaveAttribute('data-cos-chat-state', 'hidden', { timeout: 20_000 });
  await expect(chat).toBeHidden();

  await page.getByTestId('cos-status-toggle').click();
  await expect(chat).toHaveAttribute('data-cos-chat-state', 'open', { timeout: 15_000 });
  expect(await page.evaluate(() => localStorage.getItem('ag.cosChat.closed.v1'))).toBeNull();
  await expect(composer).toContainText(DRAFT);

  /* 6) prefers-reduced-motion degrades the animation to none. */
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const reduced = await transitionOf(chat);
  expect(reduced.property === 'none' || reduced.duration === '0s').toBe(true);
  await page.emulateMedia({ reducedMotion: 'no-preference' });
});

test('issue 142: on phones the persistent bar clears MobileNav and the sheet animates', async ({ page }) => {
  test.setTimeout(90_000);
  await page.setViewportSize({ width: 390, height: 844 });
  await openShell(page);
  const chat = page.locator('[data-testid="cos-chat"]');
  const nav = page.getByTestId('mobile-nav');

  await expect(chat).toHaveAttribute('data-cos-chat-state', 'collapsed', { timeout: 20_000 });
  await expect(nav).toBeVisible();
  const barBox = await chat.boundingBox();
  const navBox = await nav.boundingBox();
  expect(barBox.y + barBox.height).toBeLessThanOrEqual(navBox.y);
  const phoneTransition = await transitionOf(chat);
  expect(phoneTransition.property).toContain('bottom');
  await shot(page, '142-m1-collapsed-above-mobilenav.png');

  await page.getByTestId('cos-status-toggle').click();
  await expect(chat).toHaveAttribute('data-cos-chat-state', 'open', { timeout: 10_000 });
  const sheetBox = await chat.boundingBox();
  expect(sheetBox.width).toBeGreaterThan(300);
  const minimize = chat.locator('[data-testid="cos-chat-minimize"]');
  const hitBox = await minimize.boundingBox();
  expect(hitBox.width).toBeGreaterThanOrEqual(43);
  expect(hitBox.height).toBeGreaterThanOrEqual(43);
  await shot(page, '142-m2-open-sheet.png');
});
