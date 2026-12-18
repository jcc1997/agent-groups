import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import { createLeaderApi, hubState, mcpTool, uid } from '../helpers.mjs';

// E6: oversized tool/knowledge results are written by the Node that executes
// the agent into the owning agent's node-local workspace tmp
// (<workspaceRoot>/<agentId>/.agent-groups/tmp/<tool>-<UTCstamp>-<rand>/output.txt).
// The tool result envelope only carries that node-local tmpDir/file + a
// bounded preview/hint; the full serialized JSON result is readable from disk
// with the agent's own read/bash tools. Explicit offsetLines/maxLines paging
// returns an inline window + nextOffset even for large files; small docs stay
// inline.
test('E6 oversized tool/knowledge result lands in node-local tmp and is readable from disk', async () => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: uid('E6 大输出') });
  const project = await mcpTool(hub, leader.token, 'project_create', { name: uid('E6 TMP 项目') });

  const marker = `E2E_TMP_MARKER_${Date.now().toString(36)}`;
  // 82 short lines (>1KB, >1KB serialized JSON) so default reads spill and
  // explicit windows page cleanly without long-line byte cutting.
  const lines = ['# 大文件', marker];
  for (let i = 0; i < 80; i += 1) {
    lines.push(`row-${String(i).padStart(3, '0')} ${'x'.repeat(24)}`);
  }
  const content = `${lines.join('\n')}\n`;
  await mcpTool(hub, leader.token, 'kb_write', {
    projectId: project.id,
    path: 'big.md',
    content,
    mode: 'overwrite',
  });

  const agentWorkspace = path.join(hub.workspaceDir, leader.agentId);
  const expectNodeTmpPrefix = path.join(agentWorkspace, '.agent-groups', 'tmp');
  const hubDataTmp = path.join(hub.dataDir, 'tmp');

  const read = await mcpTool(hub, leader.token, 'kb_read', { projectId: project.id, path: 'big.md' });
  expect(read.truncated).toBe(true);
  expect(read.file).toBe('output.txt');
  expect(typeof read.tmpDir).toBe('string');
  // Must be under the executing node's workspace agent dir, NOT the Hub data
  // dir tmp fallback and not the node's separate data dir.
  expect(read.tmpDir.startsWith(expectNodeTmpPrefix)).toBe(true);
  expect(read.tmpDir.startsWith(hubDataTmp)).toBe(false);
  expect(read.tmpDir.startsWith(path.join(hub.nodeDataDir, 'tmp'))).toBe(false);
  expect(path.dirname(read.tmpDir)).toBe(expectNodeTmpPrefix);
  expect(path.basename(read.tmpDir)).toMatch(/^kb_read-\d{8}-\d{6}-[0-9a-f]{8}$/);
  expect(read.bytes).toBeGreaterThan(1024);
  expect(read.lines).toBe(82); // real content lines, not the constant 1 from compact JSON
  expect(read.content).toBeUndefined();
  expect(typeof read.hint).toBe('string');
  expect(read.hint).toContain('output.txt');
  expect(read.hint).toContain('read/bash');
  expect(read.hint).toContain(read.tmpDir);
  expect(read.hint).not.toContain('Hub 本机');
  expect(read.hint).not.toContain('不可读');
  expect(typeof read.preview).toBe('string');
  expect(Buffer.byteLength(read.preview, 'utf8')).toBeGreaterThan(0);
  expect(Buffer.byteLength(read.preview, 'utf8')).toBeLessThanOrEqual(512);
  expect(read.preview).toContain(marker);

  const file = path.join(read.tmpDir, read.file);
  expect(fs.existsSync(file), `node-local tmp file should exist: ${file}`).toBe(true);
  expect(fs.existsSync(hubDataTmp), `hub-local tmp fallback must not be created: ${hubDataTmp}`).toBe(false);
  if (process.platform !== 'win32') {
    expect(fs.statSync(file).mode & 0o777).toBe(0o600);
    expect(fs.statSync(read.tmpDir).mode & 0o777).toBe(0o700);
  }
  const text = fs.readFileSync(file, 'utf8');
  expect(text).toContain(marker);
  expect(Buffer.byteLength(text, 'utf8')).toBe(read.bytes);
  const full = JSON.parse(text);
  expect(full.path).toBe('big.md');
  expect(full.content).toBe(content);
  expect(full.lines).toBe(82);
  expect(full.truncated).toBe(false);
  expect(full.bytes).toBe(Buffer.byteLength(content, 'utf8'));

  // Explicit pagination: a window that fits returns inline with nextOffset,
  // and no node-local spill even though the file is large.
  const page = await mcpTool(hub, leader.token, 'kb_read', {
    projectId: project.id,
    path: 'big.md',
    offsetLines: 0,
    maxLines: 5,
  });
  expect(page.tmpDir).toBeUndefined();
  expect(page.file).toBeUndefined();
  expect(page.truncated).toBe(true);
  expect(page.nextOffset).toBe(5);
  expect(typeof page.content).toBe('string');
  expect(page.content.split('\n')).toHaveLength(5);
  expect(page.content.startsWith(`# 大文件\n${marker}`)).toBe(true);
  expect(Buffer.byteLength(page.content, 'utf8')).toBeLessThanOrEqual(1024);
  expect(Buffer.byteLength(JSON.stringify(page), 'utf8')).toBeLessThanOrEqual(1024);

  // Last page fits entirely: inline, not truncated, no nextOffset.
  const last = await mcpTool(hub, leader.token, 'kb_read', {
    projectId: project.id,
    path: 'big.md',
    offsetLines: 80,
    maxLines: 100,
  });
  expect(last.tmpDir).toBeUndefined();
  expect(last.truncated).toBe(false);
  expect(last.nextOffset).toBeUndefined();
  expect(last.content.startsWith('row-078 ')).toBe(true);
  expect(last.content.endsWith('row-079 ' + 'x'.repeat(24))).toBe(true);

  // knowledge_read uses the same contract: default large read spills the full
  // JSON (including root) to node-local tmp; an explicit window stays inline.
  await mcpTool(hub, leader.token, 'knowledge_write', {
    root: 'agent',
    path: 'big-knowledge.md',
    content,
  });
  const kr = await mcpTool(hub, leader.token, 'knowledge_read', { root: 'agent', path: 'big-knowledge.md' });
  expect(kr.truncated).toBe(true);
  expect(kr.file).toBe('output.txt');
  expect(kr.root).toBeUndefined();
  expect(kr.content).toBeUndefined();
  expect(typeof kr.tmpDir).toBe('string');
  expect(kr.tmpDir.startsWith(expectNodeTmpPrefix)).toBe(true);
  expect(kr.tmpDir.startsWith(hubDataTmp)).toBe(false);
  expect(path.basename(kr.tmpDir)).toMatch(/^knowledge_read-\d{8}-\d{6}-[0-9a-f]{8}$/);
  expect(kr.hint).toContain('output.txt');
  expect(kr.hint).toContain('read/bash');
  expect(kr.lines).toBe(82);
  expect(Buffer.byteLength(kr.preview, 'utf8')).toBeGreaterThan(0);
  expect(Buffer.byteLength(kr.preview, 'utf8')).toBeLessThanOrEqual(512);
  const krFile = path.join(kr.tmpDir, kr.file);
  expect(fs.existsSync(krFile)).toBe(true);
  const krFull = JSON.parse(fs.readFileSync(krFile, 'utf8'));
  expect(krFull.root).toBe('agent');
  expect(krFull.content).toBe(content);
  expect(krFull.lines).toBe(82);
  expect(fs.existsSync(hubDataTmp), `hub-local tmp fallback must not be created: ${hubDataTmp}`).toBe(false);

  const krPage = await mcpTool(hub, leader.token, 'knowledge_read', {
    root: 'agent',
    path: 'big-knowledge.md',
    offsetLines: 0,
    maxLines: 5,
  });
  expect(krPage.tmpDir).toBeUndefined();
  expect(krPage.root).toBe('agent');
  expect(krPage.truncated).toBe(true);
  expect(krPage.nextOffset).toBe(5);
  expect(krPage.content.split('\n')).toHaveLength(5);
  expect(krPage.content.startsWith(`# 大文件\n${marker}`)).toBe(true);
  expect(Buffer.byteLength(JSON.stringify(krPage), 'utf8')).toBeLessThanOrEqual(1024);

  // Small documents stay inline (no tmp spill) for both knowledge tools.
  await mcpTool(hub, leader.token, 'kb_write', {
    projectId: project.id,
    path: 'small.md',
    content: '# small\ninline ok\n',
    mode: 'overwrite',
  });
  const small = await mcpTool(hub, leader.token, 'kb_read', { projectId: project.id, path: 'small.md' });
  expect(small.truncated).toBe(false);
  expect(small.content).toContain('inline ok');
  expect(small.tmpDir).toBeUndefined();
  await mcpTool(hub, leader.token, 'knowledge_write', {
    root: 'agent',
    path: 'small-knowledge.md',
    content: '# small\nknowledge inline ok\n',
  });
  const krSmall = await mcpTool(hub, leader.token, 'knowledge_read', { root: 'agent', path: 'small-knowledge.md' });
  expect(krSmall.truncated).toBe(false);
  expect(krSmall.root).toBe('agent');
  expect(krSmall.content).toContain('knowledge inline ok');
  expect(krSmall.tmpDir).toBeUndefined();
});
