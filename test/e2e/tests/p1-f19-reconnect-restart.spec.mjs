import fs from 'node:fs';
import path from 'node:path';
import { execFileSync, spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { test, expect } from '../fixtures/isolated-hub.mjs';
import {
  apiFetch,
  assertNoFakeScriptFailures,
  createCoSApi,
  getAgentApi,
  getCoSApi,
  listAgentsApi,
  listMessagesApi,
  openShell,
  readFakeScriptLog,
  repoRoot,
  showCosChat,
  sleep,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// Issue 12 T8 — PRD 7.3 P1 F19: 干到一半断线、重启.
//
// Niuma is mid-task (fake script `wait`) → the local node process dies
// (machine disconnect) → node reconnects with the same data dir/session and
// the agent must not be reported as idle → Boss and CoS chat → the node drops
// while Boss sends a message (pending delivery) → the Hub is restarted on the
// same data dir/port/token → pending message is replayed once, CoS + Niuma
// resume their original sessions, and the issue finishes.
//
// Real isolated hub binary + real node process + real browser UI. The script is
// p1-f19-recovery.yaml.

const here = path.dirname(fileURLToPath(import.meta.url));
const scriptPath = path.resolve(here, '../scripts/p1-f19-recovery.yaml');
const bin = process.env.E2E_HUB_BIN || path.join(repoRoot, 'bin', 'agent-groups');

const MSG1 = '进度怎么样了？';
const MSG2 = '接着把 issue 走完，别再断了';

function messageText(message) {
  if (!message) return '';
  if (typeof message.text === 'string' && message.text.trim()) return message.text;
  const parts = Array.isArray(message.content) ? message.content : [];
  return parts
    .map((part) => {
      if (typeof part === 'string') return part;
      if (part && typeof part === 'object' && typeof part.text === 'string') return part.text;
      return '';
    })
    .join(' ')
    .trim();
}

function sqliteValue(dbPath, sql) {
  return execFileSync('sqlite3', ['-cmd', '.timeout 5000', dbPath, sql], { encoding: 'utf8' }).trim();
}

function sqliteRows(dbPath, sql) {
  const raw = execFileSync('sqlite3', ['-cmd', '.timeout 5000', '-separator', '|', dbPath, sql], {
    encoding: 'utf8',
  }).trim();
  if (!raw) return [];
  return raw.split('\n').map((line) => line.split('|'));
}

function stepCount(rows, agent, segment, tool) {
  return rows.filter(
    (row) =>
      row.type === 'step' &&
      row.ok === true &&
      row.agent === agent &&
      row.segment === segment &&
      row.tool === tool,
  ).length;
}

function wakeCount(rows, agent, segment) {
  return rows.filter((row) => row.type === 'wake' && row.ok === true && row.agent === agent && row.segment === segment).length;
}

function localNodePid(iso) {
  const match = iso.output().match(/local execution node started[^\n]*?pid=(\d+)/);
  if (match) return Number(match[1]);
  try {
    const out = execFileSync('pgrep', ['-P', String(iso.hub.pid)], { encoding: 'utf8' }).trim();
    const pids = out.split(/\s+/).filter(Boolean).map(Number).filter((n) => Number.isInteger(n) && n > 0);
    if (pids.length) return pids[0];
  } catch {
    // fall through
  }
  return 0;
}

function spawnManualNode(nodeDataDir, workspaceDir) {
  const child = spawn(bin, ['node', 'run', '--data-dir', nodeDataDir], {
    cwd: repoRoot,
    stdio: 'ignore',
    env: {
      ...process.env,
      AG_E2E_FAKE_RUNTIME: '1',
      AG_FAKE_SCRIPT: scriptPath,
      AG_FAKE_SCRIPT_SPEED: '1',
      AG_NODE_WORKSPACE_ROOT: workspaceDir,
    },
  });
  return child;
}

function killPid(pid) {
  if (!pid) return;
  try {
    process.kill(pid, 'SIGKILL');
  } catch {
    // already gone
  }
}

async function waitNodeStatus(hub, status, timeout = 20_000) {
  await waitUntilApi(
    async () => {
      const res = await apiFetch(hub, '/api/v1/nodes');
      const nodes = res.body?.data?.nodes || res.body?.data || [];
      return Array.isArray(nodes) && nodes.some((n) => n.local && n.status === status);
    },
    { timeout, message: `local node ${status}` },
  );
}

// The local node reports lifecycle=recovering for ~15s after its process
// starts (#56): its status goes online -> recovering -> online. A single
// `online` sample can be the brief window before hello/heartbeat carries
// lifecycle=recovering, so require two online samples 1.5s apart before
// creating agents (creating a CoS on a recovering node is 503 NODE_OFFLINE)
// or treating the node as settled.
async function waitLocalNodeReady(hub, timeout = 45_000) {
  const deadline = Date.now() + timeout;
  let onlineStreak = 0;
  while (Date.now() < deadline) {
    const res = await apiFetch(hub, '/api/v1/nodes');
    const nodes = res.body?.data?.nodes || res.body?.data || [];
    const online = Array.isArray(nodes) && nodes.some((n) => n.local && n.status === 'online');
    onlineStreak = online ? onlineStreak + 1 : 0;
    if (onlineStreak >= 2) return;
    await sleep(1500);
  }
  throw new Error(`local node did not stay online within ${timeout}ms (recovering window?)`);
}

async function waitAgentStatus(hub, agentId, wanted, timeout = 20_000) {
  return waitUntilApi(
    async () => {
      const detail = await getAgentApi(hub, agentId);
      return detail?.agent?.status === wanted ? detail : null;
    },
    { timeout, message: `agent ${agentId} status=${wanted}` },
  );
}

async function waitSession(hub, agentId, timeout = 15_000) {
  const detail = await waitUntilApi(
    async () => {
      const d = await getAgentApi(hub, agentId);
      return d?.agent?.sessionId ? d : null;
    },
    { timeout, message: `agent ${agentId} session id` },
  );
  return detail.agent.sessionId;
}

test('P1 F19 disconnect + hub restart: no false idle, pending messages replay once, sessions continue, issue finishes', async ({ page, isolatedHubs }) => {
  test.setTimeout(300_000);
  const pageErrors = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  const instanceEnv = {
    AG_E2E_FAKE_RUNTIME: '1',
    AG_FAKE_SCRIPT: scriptPath,
    AG_FAKE_SCRIPT_SPEED: '1',
  };
  let iso = await isolatedHubs.start({ env: instanceEnv });
  let hub = iso.hub;
  let manualNode = null;
  const spawnedNodes = [];

  try {
    const dataDir = iso.hub.dataDir;
    const nodeDataDir = iso.state.nodeDataDir;
    const workspaceDir = iso.state.workspaceDir;
    const dbPath = path.join(dataDir, 'hub.db');

    /* ----------------------------- prep + kickoff ---------------------------- */
    // Create CoS through the real API (so we also keep its agent token) and
    // finish onboarding → the scripted kickoff (CoS seg 1) builds project,
    // Leader 小周, issue; 小周 spawns 阿牛 and assigns the task (the 【派工】
    // anchor message task_create(ownerAgentId) inserts into 阿牛's office room
    // wakes 阿牛); 阿牛 starts working and parks in a long script wait.
    await waitLocalNodeReady(hub);
    const cosCreated = await createCoSApi(hub, { runtime: 'fake', name: '小智' });
    expect(cosCreated.token).toBeTruthy();
    const patched = await apiFetch(hub, '/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify({ onboarding: { completed: true }, autogit: { enabled: true } }),
    });
    expect(patched.status).toBe(200);
    await waitUntilApi(
      async () => (await apiFetch(hub, '/api/v1/meta')).body?.data?.onboardingCompleted === true,
      { timeout: 10_000, message: 'onboardingCompleted' },
    );

    await waitForFakeScriptLog(
      nodeDataDir,
      (rows) => {
        const wake = (agent, segment) => rows.some((r) => r.type === 'wake' && r.ok === true && r.agent === agent && r.segment === segment);
        const step = (agent, segment, tool) => stepCount(rows, agent, segment, tool) > 0;
        return (
          wake('CoS', 1) && step('CoS', 1, 'room_say') &&
          wake('小周', 1) && step('小周', 1, 'task_create') &&
          wake('阿牛', 1) && step('阿牛', 1, 'wait')
        );
      },
      { timeout: 30_000, message: 'F19 prep: CoS → 小周 → 阿牛 开工' },
    );
    assertNoFakeScriptFailures(nodeDataDir);

    // Discover the scripted entities through the real Boss API.
    const projects = (await apiFetch(hub, '/api/v1/projects')).body?.data?.projects || [];
    const project = projects.find((p) => p.name === '记账本');
    expect(project?.id).toBeTruthy();
    const issues = (await apiFetch(hub, `/api/v1/issues?projectId=${encodeURIComponent(project.id)}`)).body?.data?.issues || [];
    const issue = issues.find((i) => i.title === '断网也能记账');
    expect(issue?.id).toBeTruthy();
    const agents = await listAgentsApi(hub);
    const leader = agents.find((a) => a.name === '小周');
    const niuma = agents.find((a) => a.name === '阿牛');
    expect(leader?.id).toBeTruthy();
    expect(niuma?.id).toBeTruthy();
    const cosId = (await getCoSApi(hub)).agent.id;
    const bossRoomId = cosCreated.roomId || (await getCoSApi(hub)).roomId;

    // Let the prep deliveries settle (e.g. the 阿牛 progress room_say delivery to
    // 小周 must not still be in the 1s coalescing window when we cut the node).
    await waitUntilApi(
      async () => Number(sqliteValue(dbPath, "SELECT count(*) FROM deliveries WHERE status IN ('pending','dispatched');")) === 0,
      { timeout: 10_000, message: 'prep deliveries settled before disconnect' },
    );
    await sleep(1200);
    await waitUntilApi(
      async () => Number(sqliteValue(dbPath, "SELECT count(*) FROM deliveries WHERE status IN ('pending','dispatched');")) === 0,
      { timeout: 10_000, message: 'no pending deliveries right before disconnect' },
    );

    // Sessions that must survive disconnect + hub restart.
    const niumaSession = await waitSession(hub, niuma.id);
    const leaderSession = await waitSession(hub, leader.id);
    const cosSession = await waitSession(hub, cosId);
    await waitAgentStatus(hub, niuma.id, 'running');

    /* ------------------- 1) machine disconnect mid-task -------------------- */
    const firstNodePid = localNodePid(iso);
    expect(firstNodePid, 'local node pid from hub output / pgrep').toBeGreaterThan(0);
    killPid(firstNodePid);
    await waitNodeStatus(hub, 'offline');

    // Disconnect must not misreport the working Niuma as idle: Hub status stays
    // running and the Leader config team panel shows it busy, not 空闲.
    const during = await getAgentApi(hub, niuma.id);
    expect(during.agent.status).not.toBe('idle');
    expect(during.agent.status).toBe('running');
    expect(during.agent.nodeStatus).toBe('offline');
    await sleep(800);
    expect((await getAgentApi(hub, niuma.id)).agent.status).toBe('running');

    await openShell(page, { hub, path: `/agents/${encodeURIComponent(leader.id)}` });
    await expect(page.getByTestId('leader-config-panel')).toBeVisible({ timeout: 20_000 });
    await page.getByTestId('config-tab-team').click();
    const niumaRow = page.getByTestId('niuma-row').filter({ hasText: '阿牛' });
    await expect(niumaRow).toBeVisible({ timeout: 15_000 });
    await expect
      .poll(async () => niumaRow.getAttribute('data-status'), { timeout: 15_000 })
      .not.toBe('idle');
    await expect(niumaRow).not.toContainText('空闲');
    await expect(niumaRow).toContainText('忙碌');

    // The 15s script wait must not have finished / advanced while offline.
    const logDuringOffline = readFakeScriptLog(nodeDataDir);
    expect(wakeCount(logDuringOffline, '阿牛', 1)).toBe(1);
    expect(stepCount(logDuringOffline, '阿牛', 1, 'task_note')).toBe(1);

    /* --------------------- 2) machine comes back online -------------------- */
    manualNode = spawnManualNode(nodeDataDir, workspaceDir);
    spawnedNodes.push(manualNode);
    await waitLocalNodeReady(hub);

    // Process-gone hello reconcile: stalled (never idle), same DB session.
    const stalled = await waitUntilApi(
      async () => {
        const d = await getAgentApi(hub, niuma.id);
        return d?.agent?.status === 'stalled' ? d : null;
      },
      { timeout: 20_000, message: '阿牛 stalled after node reconnect (not idle)' },
    );
    expect(stalled.agent.sessionId).toBe(niumaSession);

    /* ------------------- 3) Boss and CoS are chatting ---------------------- */
    await openShell(page, { hub, path: '/rooms' });
    await showCosChat(page);
    const cosChat = page.locator('[data-testid="cos-chat"]');
    await expect(cosChat).toBeVisible({ timeout: 20_000 });
    const composer = cosChat.locator('[data-testid="chat-composer"]');
    const sendButton = cosChat.locator('[data-testid="chat-send"]');
    await expect(composer).toBeVisible({ timeout: 20_000 });
    const cosMsg = (text) => cosChat.locator('[data-testid="message-item"]').filter({ hasText: text }).first();

    await composer.fill(MSG1);
    await expect(sendButton).toBeEnabled();
    await sendButton.click();
    await expect(cosMsg(MSG1)).toBeVisible({ timeout: 15_000 });
    const COS_REPLY_1 = '阿牛正在做本地存储，小周盯着呢';
    await expect(cosMsg(COS_REPLY_1)).toBeVisible({ timeout: 20_000 });
    await waitForFakeScriptLog(nodeDataDir, (rows) => wakeCount(rows, 'CoS', 2) === 1, {
      timeout: 15_000,
      message: 'CoS seg2 replied to Boss',
    });
    await waitUntilApi(
      async () => Number(sqliteValue(dbPath, "SELECT count(*) FROM deliveries WHERE status IN ('pending','dispatched');")) === 0,
      { timeout: 10_000, message: 'CoS seg2 deliveries settled before node drop' },
    );
    await sleep(500);

    /* -------- 4) node drops while Boss sends a message, then Hub restarts --- */
    killPid(manualNode.pid);
    await waitNodeStatus(hub, 'offline');

    await composer.fill(MSG2);
    await expect(sendButton).toBeEnabled();
    await sendButton.click();
    await expect(cosMsg(MSG2)).toBeVisible({ timeout: 15_000 });

    const msg2 = await waitUntilApi(
      async () => {
        const list = await listMessagesApi(hub, bossRoomId);
        return list.find((m) => m.authorKind === 'boss' && messageText(m).includes(MSG2)) || null;
      },
      { timeout: 10_000, message: 'Boss Msg2 persisted in room while node offline' },
    );

    // The message is still undelivered (pending/dispatched row) before restart.
    const pendingRow = await waitUntilApi(
      async () => {
        const rows = sqliteRows(
          dbPath,
          `SELECT id, seq, status, message_ids FROM deliveries WHERE agent_id='${cosId}' AND status IN ('pending','dispatched') ORDER BY seq DESC LIMIT 10;`,
        );
        const hit = rows.find((r) => (r[3] || '').includes(msg2.id));
        return hit ? { id: hit[0], seq: Number(hit[1]), status: hit[2] } : null;
      },
      { timeout: 15_000, message: 'pending delivery row for Boss Msg2' },
    );

    // Restart the Hub on the same data dir / port / token; it auto-starts a
    // fresh local node which reconnects and replays the pending delivery.
    const first = iso.hub;
    const firstPid = first.pid;
    await iso.stop({ keepData: true });
    await sleep(600);
    iso = await isolatedHubs.start({ dataDir: dataDir, port: first.port, token: first.token, env: instanceEnv });
    hub = iso.hub;
    expect(hub.pid).not.toBe(firstPid);
    expect(path.resolve(hub.dataDir)).toBe(path.resolve(dataDir));

    await waitLocalNodeReady(hub);

    // Pending row is the SAME row, applied once after restart.
    await waitUntilApi(
      async () => sqliteValue(dbPath, `SELECT status FROM deliveries WHERE id='${pendingRow.id}';`) === 'applied',
      { timeout: 20_000, message: 'pending CoS delivery replayed after hub restart' },
    );

    const COS_REPLY_2 = '好，我让小周安排阿牛接着做，做完就交回来';
    const COS_FINAL = '第一个 issue「断网也能记账」验收通过';

    // The whole issue runs to completion after the restart.
    await waitUntilApi(
      async () => {
        const detail = await apiFetch(hub, `/api/v1/issues/${encodeURIComponent(issue.id)}`);
        return detail.body?.data?.issue?.status === 'accepted' ? detail.body.data : null;
      },
      { timeout: 40_000, message: 'issue accepted after hub restart recovery' },
    );
    await waitForFakeScriptLog(
      nodeDataDir,
      (rows) =>
        wakeCount(rows, 'CoS', 3) === 1 &&
        wakeCount(rows, '小周', 2) === 1 &&
        wakeCount(rows, '阿牛', 2) === 1 &&
        wakeCount(rows, '小周', 3) === 1 &&
        wakeCount(rows, 'CoS', 4) === 1 &&
        stepCount(rows, 'CoS', 4, 'room_say') === 2,
      { timeout: 30_000, message: 'F19 recovery: CoS/小周/阿牛 接着把 issue 走完' },
    );
    assertNoFakeScriptFailures(nodeDataDir);

    /* ------------------ 5) deliveries: no loss, no duplicate ---------------- */
    const finalRows = readFakeScriptLog(nodeDataDir);
    // Each scripted segment ran exactly once — no action was done twice.
    for (const [agent, segment] of [
      ['CoS', 1], ['CoS', 2], ['CoS', 3], ['CoS', 4],
      ['小周', 1], ['小周', 2], ['小周', 3],
      ['阿牛', 1], ['阿牛', 2],
    ]) {
        expect(wakeCount(finalRows, agent, segment), `${agent} 第 ${segment} 段 wake 次数`).toBe(1);
    }
    // 阿牛 seg1 (interrupted by the node kill) was not replayed after recovery.
    expect(stepCount(finalRows, '阿牛', 1, 'task_note')).toBe(1);
    expect(stepCount(finalRows, '阿牛', 1, 'wait')).toBe(1);
    expect(stepCount(finalRows, '阿牛', 1, 'room_say')).toBe(0);
    expect(stepCount(finalRows, '阿牛', 2, 'task_note')).toBe(1);
    expect(stepCount(finalRows, 'CoS', 3, 'room_say')).toBe(2);

    // The Msg2 delivery row is the single row for that message, applied once,
    // and no delivery failed or stayed pending.
    const msg2Rows = sqliteRows(dbPath, `SELECT id, status FROM deliveries WHERE message_ids LIKE '%${msg2.id}%';`);
    expect(msg2Rows).toEqual([[pendingRow.id, 'applied']]);
    expect(Number(sqliteValue(dbPath, "SELECT count(*) FROM deliveries WHERE status='failed';"))).toBe(0);
    expect(Number(sqliteValue(dbPath, "SELECT count(*) FROM deliveries WHERE status IN ('pending','dispatched');"))).toBe(0);

    /* ------------------ 6) chat history + same sessions --------------------- */
    const bossMessages = await listMessagesApi(hub, bossRoomId);
    const bossTexts = bossMessages.map(messageText);
    const countContaining = (needle) => bossTexts.filter((t) => t.includes(needle)).length;
    for (const needle of ['我建好了项目「记账本」', MSG1, COS_REPLY_1, MSG2, COS_REPLY_2, COS_FINAL]) {
      expect(countContaining(needle), `boss room 包含且只包含一次：${needle}`).toBe(1);
    }

    const officeRoomId = sqliteValue(dbPath, "SELECT id FROM rooms WHERE kind='office' LIMIT 1;");
    expect(officeRoomId).toBeTruthy();
    const officeMessages = await listMessagesApi(hub, officeRoomId);
    const officeTexts = officeMessages.map(messageText);
    expect(officeTexts.some((t) => t.includes('本地存储做完了，稍后交 Handback'))).toBe(false);
    expect(officeTexts.filter((t) => t.includes('对照 Brief，本地存储与断网写入都做完了')).length).toBe(1);

    const leaderRoomId = leader.roomId || (await getAgentApi(hub, leader.id)).agent.roomId;
    const leaderMessages = await listMessagesApi(hub, leaderRoomId);
    const leaderTexts = leaderMessages.map(messageText);
    expect(leaderTexts.filter((t) => t.includes('小周，机器断线已经恢复')).length).toBe(1);
    expect(leaderTexts.filter((t) => t.includes('记账本第一个 issue「断网也能记账」做完了')).length).toBe(1);

    // CoS and Niuma continue their original sessions.
    const cosAfter = await getCoSApi(hub);
    expect(cosAfter.agent.sessionId).toBe(cosSession);
    expect((await getAgentApi(hub, leader.id)).agent.sessionId).toBe(leaderSession);
    expect((await getAgentApi(hub, niuma.id)).agent.sessionId).toBe(niumaSession);

    /* ------------------- 7) final state visible in the UI ------------------- */
    await openShell(page, { hub, path: '/rooms' });
    await showCosChat(page);
    await expect(cosChat).toBeVisible({ timeout: 20_000 });
    await expect(cosMsg(MSG1)).toBeVisible({ timeout: 15_000 });
    await expect(cosMsg(MSG2)).toBeVisible({ timeout: 15_000 });
    await expect(cosMsg(COS_FINAL)).toBeVisible({ timeout: 20_000 });

    await openShell(page, { hub, path: `/projects/${encodeURIComponent(project.id)}/issues/${encodeURIComponent(issue.id)}` });
    await expect(page.getByTestId('issue-detail')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('issue-status')).toHaveText('已完成');
    const taskRow = page.getByTestId('task-row').first();
    await expect(taskRow).toBeVisible({ timeout: 15_000 });
    await expect(taskRow.getByTestId('task-status')).toHaveText('完成');

    expect(pageErrors).toEqual([]);
  } finally {
    for (const child of spawnedNodes) killPid(child?.pid);
    // The isolatedHubs fixture tears down every registered hub (including the
    // restarted one). Stop the extra handle explicitly for a clean pass path.
    try {
      await iso.stop();
    } catch {
      // fixture cleanup still runs
    }
  }
});
