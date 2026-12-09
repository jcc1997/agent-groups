import { test, expect } from '@playwright/test';
import { openApp } from '../helpers.mjs';

// E1: first run -> setup -> create leader (fake runtime) -> leader page.
test('E1 setup creates the first leader and lands on the leader page', async ({ page }) => {
  await openApp(page);
  await expect(page.getByTestId('setup-page')).toBeVisible({ timeout: 15_000 });

  await page.getByTestId('setup-name-input').fill('E2E 周');
  await page.getByTestId('setup-runtime-select').selectOption('fake');
  await page.getByTestId('setup-create-leader').click();

  await expect(page.getByTestId('leader-row').filter({ hasText: 'E2E 周' })).toBeVisible({ timeout: 20_000 });
});

// E2: boss message -> delivery -> fake runtime room_say -> SSE live update.
test('E2 direct chat receives the fake runtime reply', async ({ page }) => {
  await openApp(page);
  await page.getByTestId('leader-row').first().click();
  await expect(page.getByTestId('chat-composer')).toBeVisible();

  await page.getByTestId('chat-composer').fill('你好，报个到');
  await page.getByTestId('chat-send').click();

  await expect(page.getByTestId('message-item')).toHaveCount(2, { timeout: 20_000 });
  await expect(page.getByText('收到:')).toBeVisible({ timeout: 20_000 });
});
