import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  apiOK,
  assertNoFakeScriptFailures,
  createCoSApi,
  createIssueApi,
  createLeaderApi,
  getAgentApi,
  hideCosChat,
  listMessagesApi,
  mcpTool,
  openApp,
  sleep,
  startIsolatedHub,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 12 T9 — PRD 7.3 P1 F20: Niuma commits code.
//
// A repo project (local bare git repo as repoUrl) and a task are dispatched by
// Leader 小周 (fake runtime script) from a Boss message in the Leader room.
// Niuma 阿牛 runs on the real claude adapter with a test-only `claude` CLI
// stand-in placed first on PATH: on the delivered task message it clones the
// project repo into its own node-local workspace, edits README.md, commits and
// pushes with real git, then sends a Handback request (MCP room_say) carrying
// the commit SHA and author. The commit therefore proves the whole identity
// chain: Hub buildAgentSpec → nodewire → Node runtimeSpec env → adapter child
// process env → real `git commit` author/committer.
//
// F20 passes when the commit succeeds and its author is Niuma's own name, and
// the Handback carries that commit.

const here = path.dirname(fileURLToPath(import.meta.url));
const scriptPath = path.resolve(here, '../scripts/p1-f20-repo-commit.yaml');

const BOSS_MSG = '把「欢迎页文案」这个 task 派给阿牛，做完交 Handback。';
const COMMIT_SUBJECT = 'feat: add welcome line to README';
const README_LINE = '欢迎语：欢迎使用记账本（阿牛提交）。';

function gitOut(repoDir, args) {
  return execFileSync('git', ['-C', repoDir, ...args], {
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  }).trim();
}

function seedRepo() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-e2e-repo-'));
  const work = path.join(root, 'work');
  const bare = path.join(root, 'repo.git');
  fs.mkdirSync(work);
  execFileSync('git', ['init', '-b', 'main', work], { stdio: 'ignore' });
  fs.writeFileSync(path.join(work, 'README.md'), '# 记账本\n\n初始版本。\n');
  execFileSync('git', ['-C', work, 'add', 'README.md'], { stdio: 'ignore' });
  execFileSync(
    'git',
    ['-C', work, '-c', 'user.name=Fixture', '-c', 'user.email=fixture@example.invalid', 'commit', '-m', 'chore: initial commit'],
    { stdio: 'ignore' },
  );
  execFileSync('git', ['clone', '--bare', work, bare], { stdio: 'ignore' });
  return { root, work, bare, repoUrl: bare };
}

// Test-only Claude Code CLI stand-in speaking the stream-json subset the
// claude adapter drives. It deliberately uses the real git CLI with the
// inherited environment and its cwd (the node-local agent workspace).
function writeClaudeStub(stubPath, repoUrl, resultPath) {
  const source = `#!/usr/bin/env node
'use strict';
const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const readline = require('node:readline');

const REPO_URL = ${JSON.stringify(repoUrl)};
const RESULT_PATH = ${JSON.stringify(resultPath)};

const argv = process.argv.slice(2);
if (argv.includes('--version')) {
  process.stdout.write('2.1.333 (Claude Code)\\n');
  process.exit(0);
}
function argValue(flag) {
  const idx = argv.indexOf(flag);
  return idx >= 0 && idx + 1 < argv.length ? argv[idx + 1] : '';
}
const sessionId = argValue('--session-id') || 'sess-f20';
const mcpConfigPath = argValue('--mcp-config');

function emit(obj) { process.stdout.write(JSON.stringify(obj) + '\\n'); }
function writeResult(obj) {
  try { fs.writeFileSync(RESULT_PATH, JSON.stringify(obj)); } catch (e) {}
}
function git(cwd, args) {
  return execFileSync('git', args, { cwd: cwd, encoding: 'utf8', env: process.env, stdio: ['ignore', 'pipe', 'pipe'] }).trim();
}
function mcpUrl() {
  if (!mcpConfigPath) throw new Error('no --mcp-config argument');
  const cfg = JSON.parse(fs.readFileSync(mcpConfigPath, 'utf8'));
  const server = cfg && cfg.mcpServers && cfg.mcpServers.platform;
  if (!server || !server.url) throw new Error('platform MCP url missing');
  return server.url;
}
async function mcpCall(tool, toolArgs) {
  const token = process.env.AG_AGENT_TOKEN;
  if (!token) throw new Error('AG_AGENT_TOKEN missing');
  const resp = await fetch(mcpUrl(), {
    method: 'POST',
    headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json' },
    body: JSON.stringify({ jsonrpc: '2.0', id: Date.now(), method: 'tools/call', params: { name: tool, arguments: toolArgs || {} } }),
  });
  const rpc = await resp.json();
  const sc = rpc && rpc.result && rpc.result.structuredContent;
  if (!sc || sc.ok !== true) {
    throw new Error('mcp ' + tool + ' failed: ' + JSON.stringify(rpc).slice(0, 600));
  }
  return sc.data;
}

async function doWork(text) {
  const taskMatch = text.match(/taskId[:：]\\s*(task_[A-Za-z0-9_]+)/);
  if (!taskMatch) throw new Error('taskId not found in delivered message: ' + text.slice(0, 400));
  const taskId = taskMatch[1];
  const linkMatch = text.match(/\\[link:\\s*([^\\]]+)\\]/);
  const linkUrl = linkMatch ? linkMatch[1].trim() : '';
  const repoDir = path.resolve(process.cwd(), 'repo');
  if (fs.existsSync(path.join(repoDir, '.git'))) {
    git(repoDir, ['pull', '--ff-only', 'origin', 'main']);
  } else {
    git(process.cwd(), ['clone', REPO_URL, repoDir]);
  }
  const readme = path.join(repoDir, 'README.md');
  let current = fs.readFileSync(readme, 'utf8');
  if (!current.endsWith('\\n')) current += '\\n';
  fs.writeFileSync(readme, current + '\\n${README_LINE}\\n');
  git(repoDir, ['add', 'README.md']);
  git(repoDir, ['commit', '-m', ${JSON.stringify(COMMIT_SUBJECT)}]);
  git(repoDir, ['push', 'origin', 'main']);
  const sha = git(repoDir, ['rev-parse', 'HEAD']);
  const authorName = git(repoDir, ['log', '-1', '--format=%an']);
  const authorEmail = git(repoDir, ['log', '-1', '--format=%ae']);
  const who = await mcpCall('whoami', {});
  const roomId = who.currentRoomId || who.roomId;
  if (!roomId) throw new Error('whoami returned no roomId');
  await mcpCall('room_read', { roomId: roomId });
  const body = [
    '# Handback：欢迎页文案',
    '',
    '## 提交',
    '- ' + sha + ' ' + ${JSON.stringify(COMMIT_SUBJECT)},
    '- 作者：' + authorName + ' <' + authorEmail + '>',
  ].join('\\n');
  const req = { type: 'request', kind: 'handback', taskId: taskId, body: body };
  if (linkUrl) req.url = linkUrl;
  await mcpCall('room_say', {
    roomId: roomId,
    messages: [{ kind: 'text', content: ['对照 Brief，把欢迎语加到 README 并提交了。', req] }],
  });
  return { sha: sha, authorName: authorName, authorEmail: authorEmail, taskId: taskId };
}

let busy = false;
const queue = [];
async function playTurn(text) {
  emit({ type: 'system', subtype: 'init', session_id: sessionId, claude_code_version: '2.1.333', model: 'sonnet', tools: [], mcp_servers: [] });
  try {
    const out = await doWork(text);
    writeResult({ ok: true, env: { GIT_AUTHOR_NAME: process.env.GIT_AUTHOR_NAME || '', GIT_AUTHOR_EMAIL: process.env.GIT_AUTHOR_EMAIL || '' }, result: out });
    const reply = '已提交 ' + out.sha + '，作者 ' + out.authorName + ' <' + out.authorEmail + '>，taskId ' + out.taskId + '。';
    emit({ type: 'assistant', session_id: sessionId, message: { role: 'assistant', content: [{ type: 'text', text: reply }] } });
    emit({ type: 'result', subtype: 'success', is_error: false, result: reply, session_id: sessionId, duration_ms: 1, num_turns: 1, total_cost_usd: 0, terminal_reason: 'completed' });
  } catch (err) {
    const msg = err && err.stack ? String(err.stack) : String(err);
    writeResult({ ok: false, error: msg, env: { GIT_AUTHOR_NAME: process.env.GIT_AUTHOR_NAME || '', GIT_AUTHOR_EMAIL: process.env.GIT_AUTHOR_EMAIL || '' } });
    emit({ type: 'assistant', session_id: sessionId, message: { role: 'assistant', content: [{ type: 'text', text: 'failed: ' + msg }] } });
    emit({ type: 'result', subtype: 'error_during_execution', is_error: true, result: msg, errors: [msg], session_id: sessionId, duration_ms: 1, num_turns: 1, total_cost_usd: 0 });
  }
}
function pump() {
  if (busy || queue.length === 0) return;
  busy = true;
  const text = queue.shift();
  playTurn(text).finally(function () { busy = false; pump(); });
}
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', function (line) {
  const trimmed = line.trim();
  if (!trimmed) return;
  let msg;
  try { msg = JSON.parse(trimmed); } catch (e) { return; }
  if (!msg || msg.type !== 'user') return;
  const blocks = (msg.message && msg.message.content) || [];
  const text = blocks.map(function (b) { return b && typeof b === 'object' && typeof b.text === 'string' ? b.text : ''; }).join('\\n');
  queue.push(text);
  pump();
});
rl.on('close', function () { setTimeout(function () { process.exit(0); }, 30); });
`;
  fs.writeFileSync(stubPath, source, { mode: 0o755 });
}

function stepOk(rows, agent, segment, tool) {
  return rows.some(
    (row) =>
      row.type === 'step' &&
      row.ok === true &&
      row.agent === agent &&
      row.segment === segment &&
      row.tool === tool,
  );
}

test('P1 F20 Niuma commits code: repo task is cloned, changed, committed in Niuma own name and handed back with the commit', async ({ page }) => {
  test.setTimeout(180_000);
  const repo = seedRepo();
  const stubDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-e2e-claude-'));
  const stubPath = path.join(stubDir, 'claude');
  const resultPath = path.join(stubDir, 'f20-result.json');
  writeClaudeStub(stubPath, repo.repoUrl, resultPath);
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));
  let iso = null;

  try {
    iso = await startIsolatedHub({
      env: {
        AG_E2E_FAKE_RUNTIME: '1',
        AG_FAKE_SCRIPT: scriptPath,
        AG_FAKE_SCRIPT_SPEED: '2',
        // Put the test-only `claude` CLI stand-in first on PATH so the local
        // node detects runtime claude and the adapter spawns the stub.
        PATH: `${stubDir}:${process.env.PATH || ''}`,
      },
    });
    const hub = iso.hub;
    const nodeDataDir = iso.state.nodeDataDir;

    /* ------------------------------- prep -------------------------------- */
    // Repo project metadata (repoUrl + defaultBranch) prepared through the
    // real Boss HTTP API; no repo clone happens in the Hub.
    const createdProject = await apiOK(hub, '/api/v1/projects', {
      method: 'POST',
      body: JSON.stringify({
        name: '记账本',
        description: 'F20 repo 项目',
        repoUrl: repo.repoUrl,
        defaultBranch: 'main',
      }),
    });
    const project = createdProject.project || createdProject;
    expect(project.repoUrl).toBe(repo.repoUrl);
    expect(project.defaultBranch).toBe('main');

    const leader = await createLeaderApi(hub, { name: '小周', runtime: 'fake' });
    // Niuma created through the Leader's real MCP worker_spawn on runtime
    // claude (real adapter + stub CLI) and model sonnet.
    const spawned = await mcpTool(hub, leader.token, 'worker_spawn', {
      name: '阿牛',
      runtime: 'claude',
      model: 'sonnet',
      prompt: '按 Brief 做完并交回 Handback。',
    });
    const niumaId = spawned.agent.id;
    const officeRoomId = spawned.roomId;
    expect(niumaId).toBeTruthy();
    expect(spawned.token).toBeTruthy();
    expect(officeRoomId).toBeTruthy();
    expect(spawned.agent.runtime).toBe('claude');
    expect(spawned.agent.model).toBe('sonnet');
    await waitUntilApi(async () => {
      const detail = await getAgentApi(hub, niumaId);
      return detail?.agent?.status === 'idle';
    }, { timeout: 20_000, message: 'Niuma claude runtime ready (idle)' });

    const issue = await createIssueApi(hub, project.id, {
      title: '欢迎页改版',
      goal: '给欢迎页加一句欢迎语。',
      frame: '原始 Frame：欢迎页还没有欢迎语。',
      status: 'ready',
      ownerAgentId: leader.agentId,
      priority: 'medium',
    });
    await waitForFakeScriptLog(nodeDataDir, (rows) => stepOk(rows, '小周', 1, 'no_reply'), {
      timeout: 15_000,
      message: 'Leader absorbs issue-created notice',
    });
    await waitUntilApi(async () => (await getAgentApi(hub, leader.agentId))?.agent?.status === 'idle', {
      timeout: 15_000,
      message: 'Leader idle after issue notice',
    });

    await createCoSApi(hub, { runtime: 'fake', name: '小智' });
    const patched = await apiFetch(hub, '/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify({ onboarding: { completed: true } }),
    });
    expect(patched.status).toBe(200);
    await waitForFakeScriptLog(nodeDataDir, (rows) => stepOk(rows, 'CoS', 1, 'no_reply'), {
      timeout: 15_000,
      message: 'CoS absorbs onboarding kickoff',
    });
    await sleep(200);
    expect(gitOut(repo.bare, ['rev-list', '--count', 'main'])).toBe('1');

    /* --------------------- Boss dispatches from UI ----------------------- */
    await openApp(page, { hub, path: '/rooms' });
    await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    await hideCosChat(page);
    const leaderRow = page.locator('[data-testid="leader-row"][data-room-kind="leader"]').filter({ hasText: '小周' }).first();
    await expect(leaderRow).toBeVisible({ timeout: 15_000 });
    await leaderRow.click();
    await expect(page.getByTestId('room-name')).toHaveText('小周', { timeout: 15_000 });

    const composer = page.locator('section.room [data-testid="chat-composer"]');
    const send = page.locator('section.room [data-testid="chat-send"]');
    await expect(composer).toBeVisible({ timeout: 15_000 });
    await composer.fill(BOSS_MSG);
    await expect(send).toBeEnabled();
    await send.click();
    await expect(
      page.locator('.room-body [data-testid="message-item"]').filter({ hasText: BOSS_MSG }).first(),
    ).toBeVisible({ timeout: 15_000 });

    await waitForFakeScriptLog(
      nodeDataDir,
      (rows) => stepOk(rows, '小周', 2, 'task_create') && stepOk(rows, '小周', 2, 'room_say'),
      { timeout: 20_000, message: 'Leader created task and mentioned Niuma' },
    );

    /* ------------- Niuma clones, edits, commits, hands back ------------- */
    let handbackMessage = null;
    await waitUntilApi(async () => {
      let stubResult = null;
      try {
        stubResult = JSON.parse(fs.readFileSync(resultPath, 'utf8'));
      } catch {
        // not written yet
      }
      if (stubResult && stubResult.ok === false) {
        throw new Error(`Niuma stub reported failure: ${stubResult.error}`);
      }
      const detail = await getAgentApi(hub, niumaId);
      if (detail?.agent?.status === 'error') {
        throw new Error(`Niuma agent is error: ${JSON.stringify(detail.agent)}`);
      }
      const msgs = await listMessagesApi(hub, officeRoomId);
      const found = msgs.find(
        (m) =>
          Array.isArray(m.content) &&
          m.content.some((p) => p && typeof p === 'object' && p.type === 'request' && p.kind === 'handback'),
      );
      if (found) {
        handbackMessage = found;
        return true;
      }
      return false;
    }, { timeout: 60_000, message: 'Niuma Handback request with commit' });

    // The commit is really in the remote repo and its author/committer is
    // Niuma's own display name and per-agent email.
    expect(gitOut(repo.bare, ['rev-list', '--count', 'main'])).toBe('2');
    expect(gitOut(repo.bare, ['log', '-1', '--format=%s'])).toBe(COMMIT_SUBJECT);
    expect(gitOut(repo.bare, ['log', '-1', '--format=%an'])).toBe('阿牛');
    expect(gitOut(repo.bare, ['log', '-1', '--format=%ae'])).toBe(`${niumaId}@agents.local`);
    expect(gitOut(repo.bare, ['log', '-1', '--format=%cn'])).toBe('阿牛');
    expect(gitOut(repo.bare, ['log', '-1', '--format=%ce'])).toBe(`${niumaId}@agents.local`);
    const sha = gitOut(repo.bare, ['log', '-1', '--format=%H']);
    expect(gitOut(repo.bare, ['show', 'main:README.md'])).toContain(README_LINE);

    // Handback message is authored by Niuma and carries the commit.
    expect(handbackMessage.authorId).toBe(niumaId);
    const reqPart = handbackMessage.content.find(
      (p) => p && typeof p === 'object' && p.type === 'request' && p.kind === 'handback',
    );
    expect(reqPart.taskId).toMatch(/^task_/);
    expect(reqPart.body).toContain(sha);
    expect(reqPart.body).toContain(`作者：阿牛 <${niumaId}@agents.local>`);

    const issueView = (await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(issue.id)}`)).body?.data;
    const task = (issueView?.tasks || []).find((t) => t.id === reqPart.taskId);
    expect(task, `task ${reqPart.taskId} missing on issue`).toBeTruthy();
    expect(task.ownerAgentId).toBe(niumaId);
    expect(task.status).toBe('in_progress');
    expect(task.brief || '').toContain('README.md');

    /* ---------------- Boss sees the Handback in Office room -------------- */
    const officeRow = page.locator('[data-testid="leader-row"][data-room-kind="office"]').filter({ hasText: '小周' }).first();
    await expect(officeRow).toBeVisible({ timeout: 15_000 });
    await officeRow.click();
    await expect(page.getByTestId('room-name')).toHaveText('小周 的 Office', { timeout: 15_000 });
    const card = page.locator('.room-body [data-testid="request-card"][data-request-kind="handback"]').first();
    await expect(card).toBeVisible({ timeout: 15_000 });
    await expect(card).toHaveAttribute('data-request-status', 'pending');
    await expect(card.getByTestId('request-kind')).toHaveText('HANDBACK');
    await expect(card.getByTestId('request-body')).toContainText(sha);
    await expect(card.getByTestId('request-body')).toContainText('作者：阿牛');
    await expect(
      page
        .locator('.room-body [data-testid="message-item"]')
        .filter({ hasText: '把欢迎语加到 README 并提交了' })
        .first(),
    ).toBeVisible({ timeout: 15_000 });

    assertNoFakeScriptFailures(nodeDataDir);
    expect(pageErrors).toEqual([]);
  } finally {
    if (iso) await iso.stop();
    fs.rmSync(stubDir, { recursive: true, force: true });
    fs.rmSync(repo.root, { recursive: true, force: true });
  }
});
