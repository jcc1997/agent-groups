import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, hubState, mcpTool, uid } from '../helpers.mjs';

const gitOut = (dataDir, args) => {
  try {
    return execFileSync('git', ['-C', dataDir, ...args], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    }).trim();
  } catch {
    return '';
  }
};

// E8 (Stage 4): file writes are auto-committed by the data-dir git repo.
// Knowledge lives under `projects/<pid>/knowledge/` and
// `knowledge/agents/<agentId>/`; requirement boards moved to
// `projects/<pid>/requirements/<rid>/board/`. Runtime state (`/agents/`,
// tmp/, DBs) must stay untracked: /agents/ is anchored in .gitignore while
// nested knowledge/agents/** remains tracked.
test('E8 auto-git commits knowledge + board writes and ignores runtime agents dir and DB', async () => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E8 自动git') });
  const project = await mcpTool(hub, leader.token, 'project_create', { name: uid('E8 GIT') });
  const requirement = await mcpTool(hub, leader.token, 'requirement_create', {
    projectId: project.id,
    title: uid('E8 自动git 需求'),
    goal: '验证自动提交',
    acceptance: '文件入 git',
  });

  const marker = `auto-git-${Date.now()}`;
  await mcpTool(hub, leader.token, 'kb_write', {
    projectId: project.id,
    path: 'e2e/autogit.md',
    content: `# autogit\n${marker}\n`,
    mode: 'overwrite',
  });
  await mcpTool(hub, leader.token, 'knowledge_write', {
    root: 'agent',
    path: 'e2e/autogit-agent.md',
    content: `# agent knowledge\n${marker}\n`,
    mode: 'overwrite',
  });
  await mcpTool(hub, leader.token, 'block_insert', {
    requirementId: requirement.id,
    text: `白板自动提交 ${marker}`,
  });

  const kbRel = `projects/${project.id}/knowledge/e2e/autogit.md`;
  const agentKbRel = `knowledge/agents/${leader.agentId}/e2e/autogit-agent.md`;
  const boardRel = `projects/${project.id}/requirements/${requirement.id}/board/main.md`;

  // Debounced auto-git (default 5s): wait for the commit that includes all
  // three file kinds. Polling `ls-files` avoids depending on exact timings.
  await expect
    .poll(() => gitOut(hub.dataDir, ['ls-files']), { timeout: 40_000, intervals: [500, 1000, 2000] })
    .toContain(kbRel);
  const tracked = gitOut(hub.dataDir, ['ls-files']);
  expect(tracked).toContain(agentKbRel);
  expect(tracked).toContain(boardRel);
  expect(tracked).not.toContain('hub.db');
  expect(tracked.split('\n').filter((f) => f.startsWith('agents/'))).toEqual([]);

  // The new per-agent runtime JSON exists but must never be committed
  // (it contains the agent token).
  const agentJson = path.join(hub.dataDir, 'agents', `${leader.agentId}.json`);
  expect(fs.existsSync(agentJson), `agent runtime file should exist: ${agentJson}`).toBe(true);
  expect(tracked).not.toContain(`agents/${leader.agentId}.json`);
  const ignore = fs.readFileSync(path.join(hub.dataDir, '.gitignore'), 'utf8');
  expect(ignore).toContain('/agents/');

  const log = gitOut(hub.dataDir, ['log', '--oneline', '-n', '20']);
  expect(log).toContain('auto:');

  // /autogit/status reports the initialized repo + last commit.
  const status = await apiFetch(hub, '/api/v1/autogit/status');
  expect(status.status).toBe(200);
  expect(status.body.data.initialized).toBe(true);
  expect(status.body.data.lastCommitMessage || '').toContain('auto:');
});
