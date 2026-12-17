import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import {
  apiFetch,
  createLeaderApi,
  ensureOnboardingCompleted,
  hubState,
  listMessagesApi,
  uid,
  waitUntilApi,
} from '../helpers.mjs';

const readLines = (file) =>
  fs.existsSync(file)
    ? fs.readFileSync(file, 'utf8').split('\n').filter(Boolean).map((l) => JSON.parse(l))
    : [];

// B8/T4-OBS (D5, Stage 4): a real boss message → delivery → fake turn produces
// turn records, trace spans and metrics under the data dir. Uses the new
// onboarding/secretary setup: the shared hub must be onboarded first (boss
// room + secretary), then a leader room turn is triggered.
test('T4-OBS turn records + traces + metrics are written for a real turn', async () => {
  const hub = hubState();
  await ensureOnboardingCompleted(hub);
  const leader = await createLeaderApi(hub, { name: uid('T4 观测') });
  const marker = `观测链路检查-${Date.now()}`;

  // one boss message -> delivery -> fake turn -> room_say replies (leader +
  // secretary are both sited in the leader room)
  await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages`, {
    method: 'POST',
    body: JSON.stringify({ text: marker }),
  });

  await waitUntilApi(async () => {
    // Use the boss HTTP read here: a chatty room_read can exceed the 1KB MCP
    // inline cap and come back materialized instead of as message rows.
    const messages = await listMessagesApi(hub, leader.roomId);
    return messages.length >= 2;
  }, { timeout: 25_000, message: 'fake turn replies in the leader room' });

  const turnsDir = path.join(hub.dataDir, 'logs', 'turns', leader.agentId);
  // The start line is written after the delivery ack while the end line is
  // written on turn.finished, so the file can briefly hold only the end line.
  // Wait until both phases are on disk before asserting (record ordering itself
  // is tracked as an obs observation, not an M9 blocker).
  const readTurnLines = () => {
    if (!fs.existsSync(turnsDir)) return [];
    const files = fs.readdirSync(turnsDir).filter((f) => f.endsWith('.jsonl'));
    return files.flatMap((f) => readLines(path.join(turnsDir, f)));
  };
  let turnLines = [];
  await waitUntilApi(() => {
    turnLines = readTurnLines();
    return turnLines.some((l) => l.phase === 'start') && turnLines.some((l) => l.phase === 'end');
  }, { timeout: 20_000, message: 'turn start + end records for the leader' });

  const start = turnLines.find((l) => l.phase === 'start');
  const end = turnLines.find((l) => l.phase === 'end');
  expect(start, 'turn start record').toBeTruthy();
  expect(end, 'turn end record').toBeTruthy();
  expect(start.deliveryId).toBeTruthy();
  expect(Array.isArray(start.messages) && start.messages.length > 0).toBe(true);
  expect(JSON.stringify(start)).not.toContain(marker); // no message body in turn records
  expect(end.turn?.outcome).toBe('completed');

  // Trace spans: one HTTP request span exists, plus the turn/delivery/tool
  // span family. Trace ids are non-empty.
  const tracesFile = path.join(hub.dataDir, 'obs', 'traces.jsonl');
  await waitUntilApi(() => {
    const names = new Set(readLines(tracesFile).map((s) => s.name));
    return ['delivery.flush', 'agent.turn', 'tool.call'].some((n) => names.has(n));
  }, { timeout: 20_000, message: 'obs trace spans' });
  const spans = readLines(tracesFile);
  const names = new Set(spans.map((s) => s.name));
  expect(names.has('http.request')).toBe(true);
  expect(
    ['delivery.flush', 'agent.turn', 'tool.call'].filter((n) => names.has(n)).length,
  ).toBeGreaterThan(0);
  const traceIds = new Set(spans.map((s) => s.trace_id).filter(Boolean));
  expect(traceIds.size).toBeGreaterThan(0);

  // Metrics snapshot: written on startup and every 10s; must contain the
  // observability fields exposed by the refactored hub.
  const metricsFile = path.join(hub.dataDir, 'obs', 'metrics.jsonl');
  await waitUntilApi(() => readLines(metricsFile).length > 0, {
    timeout: 20_000,
    message: 'obs metrics snapshot',
  });
  const lastMetric = readLines(metricsFile).at(-1);
  expect(lastMetric).toHaveProperty('agents');
  expect(lastMetric).toHaveProperty('deliveryQueueDepth');
  expect(lastMetric).toHaveProperty('sseConnections');

  // /meta advertises obs wiring and the turn/log dirs the records live under.
  const meta = await apiFetch(hub, '/api/v1/meta');
  expect(meta.status).toBe(200);
  expect(meta.body.data.obs).toBeTruthy();
  expect(meta.body.data.obs.log_dir).toContain(path.join(hub.dataDir, 'logs'));
  expect(meta.body.data.obs.turns_dir).toContain(path.join('logs', 'turns'));
  expect(meta.body.data.obs.traces_file).toContain(path.join('obs', 'traces.jsonl'));
});
