import { test, expect } from '@playwright/test';
import {
  createIssueApi,
  createLeaderApi,
  createProjectApi,
  ensureOnboardingCompleted,
  openShell,
  showCosChat,
  startIsolatedHub,
  uid,
} from '../helpers.mjs';

// #108: in CoS Chat `#` opens issue search (never team members), selecting an
// issue inserts `#number`, and the sent message renders a clickable issue-ref
// that points at the chosen project (cross-project safe). `@` stays the plain
// person reference trigger for team members.
test('#108 CoS Chat # searches issues, inserts #number and links cross-project; @ lists members', async ({ page }) => {
  const iso = await startIsolatedHub();
  try {
    const hub = iso.hub;
    await ensureOnboardingCompleted(hub);
    const leaderName = uid('108 Leader');
    await createLeaderApi(hub, { name: leaderName });
    const project = await createProjectApi(hub, uid('108 项目'));
    const title = `108搜索目标${uid('t')}`;
    const issue = await createIssueApi(hub, project.id, {
      title,
      goal: '用于 #108 e2e',
      frame: '搜索并插入 issue 引用',
    });

    await openShell(page, { hub, path: '/rooms' });
    await showCosChat(page);
    const chat = page.locator('[data-testid="cos-chat"]');
    const composer = chat.locator('[data-testid="chat-composer"]');
    await composer.click();

    // `#` lists issues (never people).
    await composer.fill('#');
    const list = page.getByTestId('composer-candidates');
    await expect(list).toBeVisible({ timeout: 15_000 });
    const first = list.getByTestId('composer-candidate').first();
    await expect(first).toHaveAttribute('data-candidate-type', 'issue', { timeout: 15_000 });
    await expect(list).not.toContainText(leaderName);

    // Keyword narrows to the created issue; Enter inserts `#number`.
    await composer.fill(`#${title}`);
    await expect(list.getByTestId('composer-candidate')).toHaveCount(1, { timeout: 10_000 });
    await expect(list).toContainText(`#${issue.number}`);
    await page.keyboard.press('Enter');
    await expect(composer).toContainText(`#${issue.number}`);
    await expect(composer.locator('[data-testid="composer-candidate-token"]')).toHaveAttribute(
      'data-token-type',
      'issue',
    );

    await chat.getByTestId('chat-send').click();
    const sent = chat.locator('[data-testid="message-item"]').filter({ hasText: `#${issue.number}` }).last();
    await expect(sent).toBeVisible({ timeout: 15_000 });
    const ref = sent.locator('[data-testid="issue-ref"]');
    await expect(ref).toHaveText(`#${issue.number}`);
    await expect(ref).toHaveAttribute(
      'href',
      `/projects/${encodeURIComponent(project.id)}/issues/${encodeURIComponent(issue.id)}`,
    );

    // `@` lists the real member (plain person-ref), not issues.
    await composer.fill('@');
    const members = page.getByTestId('composer-candidates');
    await expect(members).toBeVisible({ timeout: 10_000 });
    const memberOption = members.getByTestId('composer-candidate').filter({ hasText: leaderName });
    await expect(memberOption).toHaveAttribute('data-candidate-type', 'person-ref');
    await expect(members).not.toContainText(`#${issue.number}`);
  } finally {
    await iso.stop();
  }
});
