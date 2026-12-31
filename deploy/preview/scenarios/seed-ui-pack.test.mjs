// Offline tests for seed-ui-pack.mjs (node --test). Uses a stub fetch — no
// preview, Hub host, network, or third-party dependency is touched.
//
//   node --test deploy/preview/scenarios/seed-ui-pack.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { normalizeBaseUrl, SCENARIO, seedUiPack } from './seed-ui-pack.mjs';

function jsonResponse(status, body) {
  const text = typeof body === 'string' ? body : JSON.stringify(body);
  return { ok: status >= 200 && status < 300, status, text: async () => text };
}

function makeStubHub({
  cosExists = false,
  existingProject = null,
  existingBoardNodes = [],
  failAt = null,
  failStatus = 500,
  failBody = 'boom',
  nodeStatuses = ['online'],
} = {}) {
  const requests = [];
  let project = existingProject;
  let cosCreated = false;
  let onboarded = false;
  let nodeSeq = 0;
  let nodePolls = 0;
  const boardNodes = [...existingBoardNodes];

  async function fetchImpl(url, init) {
    const method = init?.method || 'GET';
    const parsed = new URL(url);
    const path = parsed.pathname;
    const body = init?.body ? JSON.parse(init.body) : undefined;
    const key = `${method} ${path}`;
    requests.push({ method, path, query: parsed.search, body, headers: init?.headers || {} });

    if (failAt && (failAt === key || failAt === path)) {
      return jsonResponse(failStatus, failBody);
    }
    if (key === 'GET /api/v1/meta') {
      return jsonResponse(200, {
        ok: true,
        data: {
          version: 'preview-abc1234',
          onboardingCompleted: onboarded,
          runtimes: { fake: { available: true } },
        },
      });
    }
    if (key === 'GET /api/v1/nodes') {
      const status = nodeStatuses[Math.min(nodePolls, nodeStatuses.length - 1)];
      nodePolls += 1;
      return jsonResponse(200, {
        ok: true,
        data: { nodes: [{ id: 'local-node', name: 'local', local: true, status }] },
      });
    }
    if (key === 'POST /api/v1/cos') {
      if (cosExists && !cosCreated) {
        return jsonResponse(409, { ok: false, error: { code: 'COS_EXISTS', message: 'cos already exists' } });
      }
      cosCreated = true;
      return jsonResponse(200, { ok: true, data: { agent: { id: 'cos' }, token: 't', roomId: 'room_1' } });
    }
    if (key === 'GET /api/v1/cos') {
      return jsonResponse(200, { ok: true, data: { agent: { id: 'cos' } } });
    }
    if (key === 'PATCH /api/v1/settings') {
      onboarded = true;
      return jsonResponse(200, { ok: true, data: { settings: {}, restartRequired: false } });
    }
    if (key === 'GET /api/v1/projects') {
      return jsonResponse(200, { ok: true, data: { projects: project ? [project] : [] } });
    }
    if (key === 'POST /api/v1/projects') {
      project = { id: 'proj_seed', name: body?.name, description: body?.description };
      return jsonResponse(200, { ok: true, data: { project } });
    }
    if (key === 'GET /api/v1/projects/proj_seed/board') {
      return jsonResponse(200, { ok: true, data: { nodes: boardNodes, badLines: [] } });
    }
    if (key === 'POST /api/v1/projects/proj_seed/board/ops') {
      const op = body?.ops?.[0];
      nodeSeq += 1;
      const id = `n000${nodeSeq}`;
      boardNodes.push({ id, type: op?.type, text: op?.text, url: op?.url });
      return jsonResponse(200, {
        ok: true,
        data: { changed: [{ id, type: op?.type, text: op?.text, url: op?.url }] },
      });
    }
    if (key === 'PUT /api/v1/projects/proj_seed/knowledge/file') {
      return jsonResponse(200, { ok: true, data: { path: body?.path } });
    }
    return jsonResponse(404, { ok: false, error: { code: 'NOT_FOUND', message: `unexpected ${key}` } });
  }

  return { fetchImpl, requests };
}

const keys = (requests) => requests.map((r) => `${r.method} ${r.path}`);

test('normalizeBaseUrl requires a bare http(s) base URL', () => {
  assert.equal(normalizeBaseUrl('https://host:9000/'), 'https://host:9000');
  assert.equal(normalizeBaseUrl('http://127.0.0.1:4517'), 'http://127.0.0.1:4517');
  assert.throws(() => normalizeBaseUrl(''), /PREVIEW_URL is required/);
  assert.throws(() => normalizeBaseUrl('https://host:9000/?token=abc'), /without \?token=/);
  assert.throws(() => normalizeBaseUrl('https://host:9000/#x'), /without \?token=/);
});

test('fresh ui-pack seed: onboarding -> project -> 5 board nodes -> knowledge files', async () => {
  const hub = makeStubHub();
  const logs = [];
  const summary = await seedUiPack({
    base: 'https://preview.test:9000/',
    token: 'boss-token',
    fetchImpl: hub.fetchImpl,
    log: (line) => logs.push(line),
  });

  assert.equal(summary.projectId, 'proj_seed');
  assert.equal(summary.projectCreated, true);
  assert.equal(summary.cosCreated, true);
  assert.equal(summary.boardNodeIds.length, 5);
  assert.deepEqual(summary.knowledgePaths, ['docs/ui-pack-guide.md', 'docs/notes/knowledge-tree.md']);

  assert.deepEqual(keys(hub.requests), [
    'GET /api/v1/meta',
    'GET /api/v1/nodes',
    'POST /api/v1/cos',
    'PATCH /api/v1/settings',
    'GET /api/v1/meta',
    'GET /api/v1/projects',
    'POST /api/v1/projects',
    'GET /api/v1/projects/proj_seed/board',
    'POST /api/v1/projects/proj_seed/board/ops',
    'POST /api/v1/projects/proj_seed/board/ops',
    'POST /api/v1/projects/proj_seed/board/ops',
    'POST /api/v1/projects/proj_seed/board/ops',
    'POST /api/v1/projects/proj_seed/board/ops',
    'PUT /api/v1/projects/proj_seed/knowledge/file',
    'PUT /api/v1/projects/proj_seed/knowledge/file',
  ]);

  // Every request carries the boss bearer token and targets the base URL.
  for (const req of hub.requests) {
    assert.equal(req.headers.Authorization, 'Bearer boss-token');
  }
  assert.equal(hub.requests[0].query, '');

  // Every board op is sent one at a time (small responses) in the expected order.
  const boardOps = hub.requests.filter((r) => r.method === 'POST' && r.path.endsWith('/board/ops'));
  assert.equal(boardOps.length, 5);
  assert.deepEqual(
    boardOps.map((r) => r.body.ops.map((op) => op.type)),
    [['markdown'], ['mermaid'], ['markdown'], ['markdown'], ['link']],
  );
  for (const req of boardOps) {
    assert.equal(req.body.path, 'prd.board.jsonl');
    assert.equal(req.body.ops.length, 1);
  }
  assert.equal(boardOps[0].body.ops[0].op, 'insert');
  assert.ok(boardOps[0].body.ops[0].text.includes('# ui-pack 体验白板'));
  assert.ok(boardOps[1].body.ops[0].text.includes('flowchart LR'));
  assert.ok(boardOps[2].body.ops[0].text.includes('| --- | --- |'));
  assert.equal(boardOps[4].body.ops[0].url, 'https://github.com/jcc1997/agent-groups');
  assert.equal(boardOps[4].body.ops[0].text, undefined);

  // Knowledge payloads use the project knowledge file route.
  const puts = hub.requests.filter((r) => r.method === 'PUT');
  assert.deepEqual(puts.map((r) => r.body.path), ['docs/ui-pack-guide.md', 'docs/notes/knowledge-tree.md']);
  assert.ok(puts[0].body.content.includes('# ui-pack 体验指南'));

  assert.ok(logs.some((line) => line.includes('message rooms / request cards / activity rows')));
});

test('repeat run is idempotent: existing CoS, project and board nodes are reused', async () => {
  const existingProject = { id: 'proj_seed', name: SCENARIO.projectName, description: '' };
  const existingBoardNodes = SCENARIO.boardNodes.map((spec, i) => ({
    id: `n000${i + 1}`,
    type: spec.type,
    ...(spec.type === 'link' ? { url: spec.url } : { text: spec.text }),
  }));
  const hub = makeStubHub({ cosExists: true, existingProject, existingBoardNodes });
  const summary = await seedUiPack({
    base: 'https://preview.test:9000',
    token: 'boss-token',
    fetchImpl: hub.fetchImpl,
    log: () => {},
  });

  assert.equal(summary.cosCreated, false);
  assert.equal(summary.projectCreated, false);
  assert.equal(summary.projectId, 'proj_seed');
  assert.deepEqual(summary.boardNodeIds, []);
  assert.equal(
    hub.requests.filter((r) => r.method === 'POST' && r.path === '/api/v1/projects').length,
    0,
  );
  assert.equal(hub.requests.filter((r) => r.path.endsWith('/board/ops')).length, 0);
  assert.deepEqual(keys(hub.requests).slice(0, 7), [
    'GET /api/v1/meta',
    'GET /api/v1/nodes',
    'POST /api/v1/cos',
    'GET /api/v1/cos',
    'PATCH /api/v1/settings',
    'GET /api/v1/meta',
    'GET /api/v1/projects',
  ]);
  // Knowledge files are overwritten via PUT (idempotent full-file writes).
  assert.equal(hub.requests.filter((r) => r.method === 'PUT').length, 2);
});

test('failure message includes HTTP status and at most the first 300 body chars', async () => {
  const body = `{"ok":false,"error":{"message":"${'x'.repeat(400)}"}}`;
  const hub = makeStubHub({ failAt: 'POST /api/v1/projects', failStatus: 400, failBody: body });
  await assert.rejects(
    seedUiPack({
      base: 'https://preview.test:9000',
      token: 'boss-token',
      fetchImpl: hub.fetchImpl,
      log: () => {},
    }),
    (err) => {
      assert.match(err.message, /POST \/api\/v1\/projects failed: HTTP 400/);
      assert.ok(err.message.includes(body.slice(0, 300)));
      assert.ok(!err.message.includes(body.slice(0, 301)));
      return true;
    },
  );
});

test('a 409 that is not COS_EXISTS fails instead of being treated as idempotent', async () => {
  const hub = makeStubHub();
  const original = hub.fetchImpl;
  const fetchImpl = async (url, init) => {
    const parsed = new URL(url);
    if (init?.method === 'POST' && parsed.pathname === '/api/v1/cos') {
      return jsonResponse(409, { ok: false, error: { code: 'CONFLICT', message: 'something else' } });
    }
    return original(url, init);
  };
  await assert.rejects(
    seedUiPack({ base: 'https://preview.test:9000', token: 'boss-token', fetchImpl, log: () => {} }),
    /POST \/api\/v1\/cos failed: HTTP 409/,
  );
});

test('waits for the local node to leave the recovering window before seeding', async () => {
  const hub = makeStubHub({ nodeStatuses: ['recovering', 'recovering', 'online'] });
  const logs = [];
  const summary = await seedUiPack({
    base: 'https://preview.test:9000',
    token: 'boss-token',
    fetchImpl: hub.fetchImpl,
    sleepImpl: async () => {},
    log: (line) => logs.push(line),
  });

  assert.equal(summary.cosCreated, true);
  const nodePolls = hub.requests.filter((r) => r.method === 'GET' && r.path === '/api/v1/nodes');
  assert.equal(nodePolls.length, 3);
  // No POST /api/v1/cos happens until the node reported online.
  const firstCos = hub.requests.findIndex((r) => r.method === 'POST' && r.path === '/api/v1/cos');
  const lastNodePoll = hub.requests.map((r) => `${r.method} ${r.path}`).lastIndexOf('GET /api/v1/nodes');
  assert.ok(lastNodePoll >= 0 && lastNodePoll < firstCos);
  assert.ok(logs.some((line) => line.includes('waiting for a node to leave the recovering window')));
  assert.ok(logs.some((line) => line.includes('[nodes] online: local (local-node)')));
});

test('fails with a clear error when no node becomes online before the timeout', async () => {
  const hub = makeStubHub({ nodeStatuses: ['recovering'] });
  await assert.rejects(
    seedUiPack({
      base: 'https://preview.test:9000',
      token: 'boss-token',
      fetchImpl: hub.fetchImpl,
      nodeOnlineTimeoutMs: 0,
      sleepImpl: async () => {},
      log: () => {},
    }),
    /no node became online within 0ms \(last statuses: local=recovering\)/,
  );
  assert.equal(hub.requests.filter((r) => r.method === 'POST' && r.path === '/api/v1/cos').length, 0);
});
