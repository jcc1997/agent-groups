import path from 'node:path';
import { test, expect } from '../fixtures/isolated-hub.mjs';
import {
  apiFetch,
  apiOK,
  assertNoFakeScriptFailures,
  getSecretaryApi,
  here,
  listAgentsApi,
  listMessagesApi,
  openApp,
  readFakeScriptLog,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// T2: AG_FAKE_SCRIPT=start.yaml on a pristine isolated hub. Only the agents'
// words/actions are scripted; the Hub, node, MCP tools, SQLite and web pages
// are real. The Boss goes through the real first-run onboarding, then chats
// two rounds with the scripted CoS; the CoS builds a project, a Leader and an
// issue, and the Leader creates a Niuma and assigns a task.
const startScript = path.join(here, 'scripts', 'start.yaml');
const bossFirst = '我想做一个记账本，断网的时候也能用。';
const bossSecond = '断网也要能记，回来再同步就行。';
const cosQuestion = '断网时只需要能看，还是也要能记？';
const cosSummary = '我已经建好项目「记账本」';
const leaderReply = '收到。我理解要做的是';
const niumaReply = '收到，Brief 看明白了';

const messageText = (m) => (m.text || m.content || '').trim();
const authorKind = (m) => m.authorKind || m.author || m.from;

test('T2 start.yaml: onboarding, two Boss rounds, project/issue/team and ordered persisted messages', async ({ page, isolatedHubs }) => {
  const iso = await isolatedHubs.start({
    env: {
      AG_FAKE_SCRIPT: startScript,
      AG_FAKE_SCRIPT_SPEED: '0',
    },
  });
  const hub = iso.hub;
  try {
    // Fresh first-run onboarding in the browser: skip intro, continue the
    // auto-joined node, create the fake Secretary, skip leader and project
    // (the scripted CoS creates those).
    await openApp(page, { hub });
    await expect(page.getByTestId('setup-page')).toBeVisible({ timeout: 25_000 });
    await page.getByTestId('setup-skip-intro').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '5');
    await expect(page.getByTestId('setup-node-continue')).toBeEnabled({ timeout: 25_000 });
    await page.getByTestId('setup-node-continue').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '6');
    await page.getByTestId('setup-secretary-name').fill('E2E 秘书');
    await page.getByTestId('setup-secretary-runtime').selectOption('fake');
    await expect(page.getByTestId('setup-secretary-create')).toBeEnabled();
    await page.getByTestId('setup-secretary-create').click();
    await expect(page.getByTestId('setup-secretary-created')).toBeVisible({ timeout: 30_000 });
    await page.getByTestId('setup-secretary-create').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '7');
    await page.getByTestId('setup-leader-skip').click();
    await expect(page.getByTestId('setup-page')).toHaveAttribute('data-step', '8');
    await page.getByTestId('setup-project-skip').click();
    await expect(page).toHaveURL(/\/secretary$/, { timeout: 30_000 });
    await expect(page.getByTestId('boss-room')).toBeVisible({ timeout: 25_000 });

    const secretary = await waitUntilApi(async () => {
      const info = await getSecretaryApi(hub);
      return info?.agent?.id && info.agent.status !== 'created' && info.agent.status !== 'stopped' ? info : null;
    }, { timeout: 20_000, message: 'secretary started' });
    const bossRoomId = secretary.roomId || secretary.agent.roomId;
    expect(bossRoomId).toBeTruthy();

    // Round 1: Boss states the idea; the scripted CoS asks one question with a recommendation.
    const composer = page.getByTestId('chat-composer');
    await expect(composer).toBeVisible({ timeout: 20_000 });
    await composer.fill(bossFirst);
    await page.getByTestId('chat-send').click();
    await expect(page.getByTestId('message-item').filter({ hasText: bossFirst })).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('message-item').filter({ hasText: cosQuestion })).toBeVisible({ timeout: 20_000 });

    // Round 2: Boss answers; CoS creates project, Leader, issue and hands it over.
    await composer.fill(bossSecond);
    await page.getByTestId('chat-send').click();
    await expect(page.getByTestId('message-item').filter({ hasText: cosSummary })).toBeVisible({ timeout: 25_000 });

    // Script log: every segment of CoS (2), 小周 (1) and 阿牛 (1) played with no errors.
    const log = await waitForFakeScriptLog(iso.state.nodeDataDir, (rows) => {
      const wake = (agent, segment) => rows.some(
        (row) => row.type === 'wake' && row.agent === agent && row.segment === segment && row.ok === true,
      );
      const stepOK = (agent, tool) => rows.some(
        (row) => row.type === 'step' && row.agent === agent && row.tool === tool && row.ok === true,
      );
      return wake('CoS', 1) && wake('CoS', 2) && wake('小周', 1) && wake('阿牛', 1)
        && stepOK('CoS', 'project_create') && stepOK('CoS', 'requirement_create')
        && stepOK('小周', 'worker_spawn') && stepOK('小周', 'task_create')
        && stepOK('阿牛', 'room_say')
        && rows.some((row) => row.type === 'wake' && row.agent === '小周' && row.note === 'no_segment');
    }, { timeout: 30_000, message: 'start.yaml 的 CoS / 小周 / 阿牛 都演完' });
    assertNoFakeScriptFailures(iso.state.nodeDataDir);
    expect(log.filter((row) => row.type === 'wake' && row.agent === 'CoS' && row.ok === true)).toHaveLength(2);
    expect(log.some((row) => row.type === 'wake' && row.agent === '小周' && row.note === 'no_segment')).toBe(true);

    // API truth: project 记账本, issue 断网也能记账 owned by 小周, task owned by 阿牛.
    const agents = await waitUntilApi(async () => {
      const list = await listAgentsApi(hub);
      const leader = list.find((agent) => agent.role === 'leader' && agent.name === '小周');
      const niuma = list.find((agent) => agent.role === 'niuma' && agent.name === '阿牛');
      if (!leader || !niuma) return null;
      if (leader.status !== 'idle' || niuma.status !== 'idle') return null;
      if (niuma.leaderId !== leader.id) return null;
      return { list, leader, niuma };
    }, { timeout: 20_000, message: '小周 与 阿牛 都在线（idle）' });
    expect(agents.leader.runtime).toBe('fake');
    expect(agents.niuma.runtime).toBe('fake');

    const project = await waitUntilApi(async () => {
      const data = await apiOK(hub, '/api/v1/projects');
      return (data.projects || []).find((item) => item.name === '记账本') || null;
    }, { timeout: 15_000, message: '项目 记账本 已创建' });
    const requirements = await apiOK(hub, `/api/v1/requirements?projectId=${encodeURIComponent(project.id)}`);
    const issue = (requirements.requirements || []).find((item) => item.title === '断网也能记账');
    expect(issue).toBeTruthy();
    expect(issue.goal).toContain('断网时也能记三笔账');
    expect(issue.ownerAgentId).toBe(agents.leader.id);

    const tasks = await apiOK(hub, `/api/v1/tasks?requirementId=${encodeURIComponent(issue.id)}`);
    const task = (tasks.tasks || []).find((item) => item.title === '实现断网记账和本地存储');
    expect(task).toBeTruthy();
    expect(task.ownerAgentId).toBe(agents.niuma.id);

    // Boss room messages: both rounds in order, in the API and on the page.
    const bossMessages = await waitUntilApi(async () => {
      const list = await listMessagesApi(hub, bossRoomId);
      const expected = [bossFirst, cosQuestion, bossSecond, cosSummary];
      const found = expected.map((needle) => list.findIndex((m) => messageText(m).includes(needle)));
      return found.every((index) => index >= 0) ? { list, found } : null;
    }, { timeout: 15_000, message: 'Boss 房间四段对话都在' });
    expect(bossMessages.found).toEqual([...bossMessages.found].sort((a, b) => a - b));
    expect(bossMessages.list.some((m) => authorKind(m) === 'boss' && messageText(m).includes(bossFirst))).toBe(true);
    expect(bossMessages.list.some((m) => authorKind(m) === 'secretary' && messageText(m).includes(cosSummary))).toBe(true);

    const orderedOnPage = async () => {
      const texts = await page.getByTestId('message-item').allInnerTexts();
      const joined = texts.map((text) => text.replace(/\s+/g, ' '));
      const found = [bossFirst, cosQuestion, bossSecond, cosSummary].map((needle) => joined.findIndex((text) => text.includes(needle)));
      expect(found.every((index) => index >= 0)).toBe(true);
      expect(found).toEqual([...found].sort((a, b) => a - b));
    };
    await orderedOnPage();

    // Reload: the same conversation is still there in the same order.
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page.getByTestId('boss-room')).toBeVisible({ timeout: 25_000 });
    await expect(page.getByTestId('message-item').filter({ hasText: cosSummary })).toBeVisible({ timeout: 20_000 });
    await orderedOnPage();
    const afterReload = await listMessagesApi(hub, bossRoomId);
    expect(afterReload.length).toBe(bossMessages.list.length);

    // Leader room: CoS handed the issue over and 小周 replied.
    // (go() targets the shared suite hub; isolated hubs must stay on their own origin.)
    const goHub = async (pathName) => {
      await page.goto(`${hub.baseURL}${pathName}`, { waitUntil: 'domcontentloaded' });
      await expect(page.getByTestId('app-shell')).toBeVisible({ timeout: 25_000 });
    };
    await goHub('/leaders');
    const leaderRow = page.locator(`[data-testid="leader-row"][data-agent-id="${agents.leader.id}"]`);
    await expect(leaderRow).toBeVisible({ timeout: 20_000 });
    await expect(leaderRow).toContainText('小周');
    await expect.poll(async () => leaderRow.getAttribute('data-presence'), { timeout: 15_000 }).toBe('idle');
    await leaderRow.click();
    await expect(page).toHaveURL(new RegExp(`/leaders/${agents.leader.id}/direct`), { timeout: 15_000 });
    await expect(page.getByTestId('message-item').filter({ hasText: '小周，先做这个 issue' }).first()).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('message-item').filter({ hasText: leaderReply }).first()).toBeVisible({ timeout: 20_000 });

    // Team panel: 阿牛 is online under 小周's team.
    await goHub(`/leaders/${agents.leader.id}/config`);
    await expect(page.getByTestId('leader-config-panel')).toBeVisible({ timeout: 20_000 });
    await page.getByTestId('config-tab-team').click();
    await expect(page.getByTestId('team-panel')).toBeVisible({ timeout: 15_000 });
    const niumaRow = page.locator(`[data-testid="niuma-row"][data-agent-id="${agents.niuma.id}"]`);
    await expect(niumaRow).toBeVisible({ timeout: 20_000 });
    await expect(niumaRow).toContainText('阿牛');
    await expect(niumaRow).toHaveAttribute('data-status', 'idle', { timeout: 20_000 });
    const statusText = (await niumaRow.locator('.niuma-status').innerText()).trim();
    expect(statusText).not.toContain('已停止');
    expect(statusText).not.toContain('异常');

    // Project page: project 记账本 and issue 断网也能记账 are shown.
    await goHub(`/projects/${project.id}`);
    await expect(page.getByTestId('project-page')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('project-title')).toContainText('记账本', { timeout: 15_000 });
    await expect(page.locator('[data-testid="requirement-tree-row"]').filter({ hasText: '断网也能记账' })).toBeVisible({ timeout: 20_000 });

    // The script log never recorded an error for the whole run.
    assertNoFakeScriptFailures(iso.state.nodeDataDir);
    expect(readFakeScriptLog(iso.state.nodeDataDir).filter((row) => row.ok === false)).toEqual([]);
  } finally {
    await iso.stop();
  }
});
