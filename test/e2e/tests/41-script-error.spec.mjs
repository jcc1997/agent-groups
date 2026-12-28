import path from 'node:path';
import { test, expect } from '../fixtures/isolated-hub.mjs';
import {
  apiOK,
  ensureOnboardingCompleted,
  fakeScriptFailures,
  formatFakeScriptFailure,
  here,
  listMessagesApi,
  openApp,
  postBossMessage,
  readFakeScriptLog,
  waitForFakeScriptLog,
  waitUntilApi,
} from '../helpers.mjs';

// T2 error path: a tiny script whose second segment's first step calls a tool
// that does not exist (the first segment absorbs the onboarding kickoff). The
// step fails, the rest of the segment is skipped, the error names
// agent/segment/step/tool, lands in fake-script.log.jsonl in the readable
// `小周 第 2 段第 3 步 task_create：…` form, and reaches the Hub's normal
// runtime error path (agent.lastError + status `error`, shown as the topbar
// CoS status toggle switching to its error state).
const errorScript = path.join(here, 'scripts', 'error-unknown-tool.yaml');
const trigger = '你好，试试这个会报错的剧本。';

test('T2 script error: unknown tool fails step 1, logs readable error and surfaces on the agent status', async ({ page, isolatedHubs }) => {
  const iso = await isolatedHubs.start({
    env: {
      AG_FAKE_SCRIPT: errorScript,
      AG_FAKE_SCRIPT_SPEED: '0',
    },
  });
  const hub = iso.hub;
  try {
    const cos = await ensureOnboardingCompleted(hub);
    const agentId = cos.agent.id;
    const roomId = cos.roomId || cos.agent.roomId;
    expect(agentId).toBeTruthy();
    expect(roomId).toBeTruthy();

    // Onboarding completion wakes CoS once; script segment 1 absorbs it so the
    // error segment is only played for the Boss trigger below.
    await waitForFakeScriptLog(
      iso.state.nodeDataDir,
      (rows) => rows.some((row) => row.type === 'step' && row.ok === true && row.agent === 'CoS' && row.segment === 1 && row.tool === 'no_reply'),
      { timeout: 20_000, message: 'CoS absorbs the onboarding kickoff' },
    );

    // Open Settings first, so the browser proves the live error path arrives
    // over SSE: the topbar CoS status toggle flips from ok to error.
    await openApp(page, { hub, path: '/settings' });
    await expect(page.getByTestId('settings-panel')).toBeVisible({ timeout: 25_000 });
    const cosStatus = page.getByTestId('cos-status-toggle');
    await expect(cosStatus).toBeVisible({ timeout: 20_000 });
    await expect(cosStatus).toHaveAttribute('data-state', 'ok', { timeout: 20_000 });
    await expect(cosStatus).toHaveAttribute('aria-label', /^CoS 状态：.*正常/);

    await postBossMessage(hub, roomId, trigger);

    // Script log: exactly one failure, in the readable form, and no later step.
    const rows = await waitForFakeScriptLog(iso.state.nodeDataDir, (log) => log.some((row) => row.ok === false), {
      timeout: 20_000,
      message: 'unknown tool failure in script log',
    });
    const failures = rows.filter((row) => row.ok === false);
    expect(failures).toHaveLength(1);
    const failed = failures[0];
    expect(failed.type).toBe('step');
    expect(failed.agent).toBe('CoS');
    expect(failed.segment).toBe(2);
    expect(failed.step).toBe(1);
    expect(failed.tool).toBe('no_such_tool');
    expect(failed.error).toContain('TOOL_NOT_FOUND');
    expect(failed.error).toContain('no_such_tool');
    expect(formatFakeScriptFailure(failed)).toMatch(/^CoS 第 2 段第 1 步 no_such_tool：/);
    expect(fakeScriptFailures(iso.state.nodeDataDir)).toHaveLength(1);
    expect(rows.some((row) => row.type === 'step' && row.tool === 'room_say')).toBe(false);

    // The failed step stopped the segment: no room_say message was posted.
    const messages = await listMessagesApi(hub, roomId);
    expect(messages.some((m) => (m.text || '').includes('这一步不该执行'))).toBe(false);

    // Hub normal runtime error path: agent.lastError + status error (API).
    const detail = await waitUntilApi(async () => {
      const data = await apiOK(hub, `/api/v1/agents/${encodeURIComponent(agentId)}`);
      return data.agent?.lastError ? data : null;
    }, { timeout: 15_000, message: 'agent.lastError recorded' });
    expect(detail.agent.status).toBe('error');
    expect(detail.agent.lastError).toContain('FAKE_SCRIPT_FAILED');
    expect(detail.agent.lastError).toContain('CoS 第 2 段第 1 步 no_such_tool');
    expect(detail.agent.lastError).toContain('TOOL_NOT_FOUND');

    // Browser: the topbar status turns to its error state without a reload,
    // and its tooltip/aria-label carry the live lastError text. (The current
    // web UI has no agent page, so the readable error itself is asserted in
    // the log and agent.lastError above.)
    await expect(cosStatus).toHaveAttribute('data-state', 'error', { timeout: 20_000 });
    await expect(cosStatus).toHaveAttribute('aria-label', /CoS 状态：.*TOOL_NOT_FOUND/s, { timeout: 10_000 });
    await expect(cosStatus).toHaveAttribute('title', /TOOL_NOT_FOUND/, { timeout: 10_000 });

    // Still exactly one failed row; no success row was appended for the skipped step.
    expect(readFakeScriptLog(iso.state.nodeDataDir).filter((row) => row.ok === false)).toHaveLength(1);
  } finally {
    await iso.stop();
  }
});
