import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import { createLeaderApi, hubState, mcpTool } from '../helpers.mjs';

// E6: oversized tool results are materialized into the agent cwd tmp dir and
// the response only carries a path the agent can read with its own tools.
test('E6 oversized tool result lands in the agent tmp dir', async () => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: 'E2E 大输出' });
  const project = await mcpTool(hub, leader.token, 'project_create', { name: 'E2E TMP' });

  const marker = 'E2E_TMP_MARKER_9f3c';
  const content = '# 大文件\n' + `${marker}\n` + 'x'.repeat(3000) + '\n';
  await mcpTool(hub, leader.token, 'kb_write', {
    projectId: project.id,
    path: 'big.md',
    content,
    mode: 'overwrite',
  });

  const read = await mcpTool(hub, leader.token, 'kb_read', { projectId: project.id, path: 'big.md' });
  expect(read.truncated).toBe(true);
  expect(read.file).toBe('output.txt');
  expect(read.tmpDir).toContain(path.join('.agent-groups', 'tmp'));
  expect(read.bytes).toBeGreaterThan(1024);

  const file = path.join(read.tmpDir, read.file);
  expect(fs.existsSync(file), `tmp file should exist: ${file}`).toBe(true);
  expect(fs.readFileSync(file, 'utf8')).toContain(marker);
});
