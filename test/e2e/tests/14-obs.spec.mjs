import fs from 'node:fs';
import path from 'node:path';
import { test, expect } from '@playwright/test';
import { apiFetch, createLeaderApi, hubState, mcpTool } from '../helpers.mjs';

const readLines = (file) =>
  fs.existsSync(file)
    ? fs.readFileSync(file, 'utf8').split('\n').filter(Boolean).map((l) => JSON.parse(l))
    : [];

// B8/T4-OBS (D5): a real turn produces turn records, trace JSONL spans and a
// metrics snapshot under the data dir (obs-shape §1/§3/§4/§5).
test('T4-OBS turn records + traces + metrics are written for a real turn', async () => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: 'E2E 观测' });

  // one boss message -> delivery -> fake turn -> room_say replies
  await apiFetch(hub, `/api/v1/rooms/${leader.roomId}/messages`, {
    method: 'POST',
    body: JSON.stringify({ text: '观测链路检查' }),
  });

  await expect
    .poll(async () => {
      const read = await mcpTool(hub, leader.token, 'room_read', { roomId: leader.roomId, limit: 50 });
      return read.messages.length;
    }, { timeout: 20_000 })
    .toBeGreaterThanOrEqual(2);

  const turnsDir = path.join(hub.dataDir, 'logs', 'turns', leader.agentId);
  const tracesFile = path.join(hub.dataDir, 'obs', 'traces.jsonl');
  const metricsFile = path.join(hub.dataDir, 'obs', 'metrics.jsonl');

  await expect
    .poll(() => {
      if (!fs.existsSync(turnsDir)) return 0;
      return fs.readdirSync(turnsDir).filter((f) => f.endsWith('.jsonl')).length;
    }, { timeout: 20_000 })
    .toBeGreaterThan(0);

  const turnLines = readLines(
    path.join(turnsDir, fs.readdirSync(turnsDir).find((f) => f.endsWith('.jsonl'))),
  );
  const start = turnLines.find((l) => l.phase === 'start');
  const end = turnLines.find((l) => l.phase === 'end');
  expect(start, 'turn start record').toBeTruthy();
  expect(end, 'turn end record').toBeTruthy();
  expect(start.deliveryId).toBeTruthy();
  expect(JSON.stringify(start)).not.toContain('观测链路检查'); // no message body

  await expect
    .poll(
      () => {
        const names = new Set(readLines(tracesFile).map((s) => s.name));
        return ['delivery.flush', 'agent.turn', 'tool.call'].filter((n) => names.has(n)).length;
      },
      { timeout: 20_000 },
    )
    .toBeGreaterThan(0);
  const spans = readLines(tracesFile);
  const names = new Set(spans.map((s) => s.name));
  expect(names.has('http.request')).toBe(true);
  const traceIds = new Set(spans.map((s) => s.trace_id).filter(Boolean));
  expect(traceIds.size).toBeGreaterThan(0);

  await expect
    .poll(() => readLines(metricsFile).length, { timeout: 20_000 })
    .toBeGreaterThan(0);
  const lastMetric = readLines(metricsFile).at(-1);
  expect(lastMetric).toHaveProperty('agents');
  expect(lastMetric).toHaveProperty('deliveryQueueDepth');
  expect(lastMetric).toHaveProperty('sseConnections');
});
