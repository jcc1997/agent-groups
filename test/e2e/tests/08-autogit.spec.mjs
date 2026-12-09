import { execFileSync } from 'node:child_process';
import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, hubState, mcpTool } from '../helpers.mjs';

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const git = (dataDir, args) =>
  execFileSync('git', ['-C', dataDir, ...args], { encoding: 'utf8' }).trim();

// E8: file writes are auto-committed by the data-dir git repo (file data only).
test('E8 auto-git commits knowledge file writes and ignores the DB', async () => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: 'E2E 自动git' });
  const project = await mcpTool(hub, leader.token, 'project_create', { name: 'E2E GIT' });

  const marker = `auto-git-${Date.now()}`;
  await mcpTool(hub, leader.token, 'kb_write', {
    projectId: project.id,
    path: 'e2e/autogit.md',
    content: `# autogit\n${marker}\n`,
    mode: 'overwrite',
  });

  const relPath = `projects/${project.id}/knowledge/e2e/autogit.md`;
  let files = '';
  for (let i = 0; i < 80; i += 1) {
    files = git(hub.dataDir, ['ls-files']);
    if (files.includes(relPath)) break;
    await sleep(200);
  }
  expect(files).toContain(relPath);
  expect(files).not.toContain('hub.db');

  const log = git(hub.dataDir, ['log', '--oneline', '-n', '10']);
  expect(log).toContain('auto:');

  // /autogit/status reports the last commit.
  const status = await apiFetch(hub, '/api/v1/autogit/status');
  expect(status.status).toBe(200);
});
