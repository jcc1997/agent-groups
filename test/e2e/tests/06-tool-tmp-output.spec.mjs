import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import { createLeaderApi, hubState, mcpTool, uid } from '../helpers.mjs';

// E6: oversized tool results are materialized into the per-agent tmp dir under
// the hub data dir and the response only carries a path the agent can read
// with its own tools. Inline payloads stay inline.
test('E6 oversized tool result lands in the agent tmp dir and is readable from disk', async () => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E6 大输出') });
  const project = await mcpTool(hub, leader.token, 'project_create', { name: uid('E6 TMP 项目') });

  const marker = `E2E_TMP_MARKER_${Date.now().toString(36)}`;
  const content = `# 大文件\n${marker}\n${'x'.repeat(3000)}\n`;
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
  expect(read.tmpDir.startsWith(path.join(hub.dataDir, 'tmp'))).toBe(true);
  expect(read.bytes).toBeGreaterThan(1024);
  expect(typeof read.hint).toBe('string');
  expect(read.hint).toContain('output.txt');
  expect(read.content).toBeUndefined();

  const file = path.join(read.tmpDir, read.file);
  expect(fs.existsSync(file), `tmp file should exist: ${file}`).toBe(true);
  const text = fs.readFileSync(file, 'utf8');
  expect(text).toContain(marker);
  expect(text.length).toBeGreaterThan(3000);

  // A small document stays inline (no tmp spill).
  await mcpTool(hub, leader.token, 'kb_write', {
    projectId: project.id,
    path: 'small.md',
    content: '# small\ninline ok\n',
    mode: 'overwrite',
  });
  const small = await mcpTool(hub, leader.token, 'kb_read', { projectId: project.id, path: 'small.md' });
  expect(small.truncated).toBe(false);
  expect(small.content).toContain('inline ok');
});
