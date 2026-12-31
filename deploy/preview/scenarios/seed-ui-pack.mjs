#!/usr/bin/env node
// ui-pack scenario seed for unified acceptance previews (issue #91 / T91-2).
//
// Env:
//   PREVIEW_URL    preview base URL, without ?token= (e.g. https://host:9000)
//   PREVIEW_TOKEN  boss token from the preview access link
//
// Node 24 built-in fetch only (no third-party deps). Idempotent: re-running
// reuses the same project, skips board nodes that already exist (matched by
// type + text/url), and overwrites the knowledge files. Message rooms /
// request cards / activity rows are NOT seeded — the Hub has no Boss API to
// create rooms — the fake script (p0) plays them.

import { pathToFileURL } from 'node:url';

const BODY_SNIPPET_MAX = 300;

export const SCENARIO = {
  projectName: 'ui-pack 体验项目',
  projectDescription: '统一 UI 预览场景：白板 5 节点、知识树与项目页演示数据',
  boardPath: 'prd.board.jsonl',
  boardNodes: [
    {
      type: 'markdown',
      text: [
        '# ui-pack 体验白板',
        '',
        '这是统一 UI 预览的演示白板，由 `seed-ui-pack.mjs` 写入，用来验收白板的渲染与编辑。',
        '',
        '## 目标',
        '',
        '- 一份场景数据覆盖白板、Markdown 表格、项目页和知识树。',
        '- 消息房间、请求卡与活动行由 fake script（p0）演出，不在这里伪造。',
      ].join('\n'),
    },
    {
      type: 'mermaid',
      text: [
        'flowchart LR',
        '  A[preview.sh up] --> B[seed-ui-pack.mjs]',
        '  B --> C[项目 / 白板 / 知识文件]',
        '  B --> D[fake script p0]',
        '  D --> E[消息房间 / 请求卡 / 活动行]',
      ].join('\n'),
    },
    {
      type: 'markdown',
      text: [
        '## 角色与入口',
        '',
        '| 角色 | 职责 | 页面 |',
        '| --- | --- | --- |',
        '| Boss | 看预览、验收 | /projects |',
        '| CoS | 接需求、拆 issue | /rooms |',
        '| Leader | 写 Frame、验收 Handback | /agents/<id> |',
        '| Niuma | 做 task、交 Handback | /agents/<id> |',
      ].join('\n'),
    },
    {
      type: 'markdown',
      text: [
        '## 验收清单',
        '',
        '- [x] 白板节点渲染：多段 Markdown、Mermaid、Markdown 表格、链接',
        '- [x] 项目页与知识树有可看的演示数据',
        '- [ ] 消息房间、请求卡、活动行由 fake script（p0）演出',
      ].join('\n'),
    },
    {
      type: 'link',
      url: 'https://github.com/jcc1997/agent-groups',
    },
  ],
  knowledgeFiles: [
    {
      path: 'docs/ui-pack-guide.md',
      content: [
        '# ui-pack 体验指南',
        '',
        '这个预览由 `deploy/preview/scenarios/seed-ui-pack.mjs` 填充，用来验收白板、项目页和知识树。',
        '',
        '## 场景内容',
        '',
        '- 白板 `prd.board.jsonl`：5 个节点（多段 Markdown、Mermaid、Markdown 表格、链接）',
        '- 知识树：`docs/ui-pack-guide.md`（本文件）与 `docs/notes/knowledge-tree.md`',
        '- 消息房间 / 请求卡 / 活动行：由 fake script（p0）演出',
        '',
        '## 重新 seed',
        '',
        '`PREVIEW_URL=https://<host>:<port> PREVIEW_TOKEN=<token> node deploy/preview/scenarios/seed-ui-pack.mjs`',
        '',
        '重复执行是幂等的：已有同名项目和同样的白板节点会直接复用。',
      ].join('\n'),
    },
    {
      path: 'docs/notes/knowledge-tree.md',
      content: [
        '# 知识树嵌套文档',
        '',
        '用于验收项目文档页左侧知识树的多级目录与引导线。',
        '',
        '## 目录层级',
        '',
        '| 层级 | 路径 |',
        '| --- | --- |',
        '| 1 | docs |',
        '| 2 | docs/notes |',
      ].join('\n'),
    },
  ],
};

export function bodySnippet(text, max = BODY_SNIPPET_MAX) {
  return String(text ?? '')
    .replace(/\r?\n/g, ' ')
    .trim()
    .slice(0, max);
}

export function normalizeBaseUrl(raw) {
  const value = String(raw ?? '').trim();
  if (!value) {
    throw new Error('PREVIEW_URL is required (the preview base URL, without ?token=)');
  }
  let url;
  try {
    url = new URL(value);
  } catch {
    throw new Error(`PREVIEW_URL is not a valid URL: ${value}`);
  }
  if (url.search || url.hash) {
    throw new Error(
      'PREVIEW_URL must be the base URL without ?token= or #; pass the boss token in PREVIEW_TOKEN',
    );
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') {
    throw new Error(`PREVIEW_URL must be http(s): ${value}`);
  }
  return url.toString().replace(/\/$/, '');
}

/**
 * Tiny JSON client for the preview Hub boss API. Every failure includes the
 * HTTP status and the first 300 characters of the raw body.
 */
export function createClient({ base, token, fetchImpl = fetch, log = () => {} }) {
  const baseUrl = normalizeBaseUrl(base);
  const bossToken = String(token ?? '').trim();
  if (!bossToken) {
    throw new Error('PREVIEW_TOKEN is required (the boss token from the preview access link)');
  }

  async function request(method, pathname, { body, allow = [], step } = {}) {
    const label = step || `${method} ${pathname}`;
    const headers = { Authorization: `Bearer ${bossToken}`, Accept: 'application/json' };
    const init = { method, headers };
    if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    let res;
    try {
      res = await fetchImpl(`${baseUrl}${pathname}`, init);
    } catch (err) {
      throw new Error(`${label} failed: network error — ${err?.message || err}`);
    }
    const text = await res.text();
    if (!res.ok && !allow.includes(res.status)) {
      throw new Error(`${label} failed: HTTP ${res.status} — ${bodySnippet(text)}`);
    }
    let payload = null;
    if (text) {
      try {
        payload = JSON.parse(text);
      } catch {
        if (res.ok) {
          throw new Error(`${label} failed: HTTP ${res.status}, non-JSON body — ${bodySnippet(text)}`);
        }
      }
    }
    return { status: res.status, ok: res.ok, payload, text };
  }

  function dataOf(res, label) {
    if (res.payload && res.payload.ok === true && 'data' in res.payload) {
      return res.payload.data;
    }
    throw new Error(`${label} failed: HTTP ${res.status}, unexpected body — ${bodySnippet(res.text)}`);
  }

  return { baseUrl, request, dataOf, log };
}

export const NODE_ONLINE_TIMEOUT_MS = Number(process.env.PREVIEW_NODE_ONLINE_TIMEOUT_MS || 60_000);
const NODE_ONLINE_POLL_MS = Number(process.env.PREVIEW_NODE_ONLINE_POLL_MS || 500);

function defaultSleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function describeNodes(nodes) {
  const parts = (nodes ?? [])
    .map((node) => `${node?.name || node?.id || '?'}=${node?.status || '?'}`)
    .filter(Boolean);
  return parts.length > 0 ? parts.join(', ') : 'none';
}

/**
 * Wait until the Hub reports at least one node as `status === 'online'`.
 *
 * #56 N3: a freshly started node advertises lifecycle=recovering for ~15s and
 * the Hub projects `status=recovering` (online=false); agent creation (POST
 * /api/v1/cos, POST /api/v1/agents) is rejected with NODE_OFFLINE until the
 * node is online again. The preview workflow starts a brand-new Hub and seeds
 * immediately, so the seed waits for the auto-started local node here rather
 * than relaxing the Hub's recovering protection.
 */
export async function waitForOnlineNode(client, {
  timeoutMs = NODE_ONLINE_TIMEOUT_MS,
  pollMs = NODE_ONLINE_POLL_MS,
  sleepImpl = defaultSleep,
  now = () => Date.now(),
  log = () => {},
} = {}) {
  const deadline = now() + timeoutMs;
  let announced = false;
  for (;;) {
    const res = await client.request('GET', '/api/v1/nodes', { step: 'GET /api/v1/nodes' });
    const nodes = client.dataOf(res, 'GET /api/v1/nodes')?.nodes ?? [];
    const online = nodes.find((node) => node && node.status === 'online');
    if (online) {
      const local = online.local ? ' [local]' : '';
      log(`[nodes] online: ${online.name || online.id} (${online.id})${local}`);
      return online;
    }
    if (!announced) {
      log(`[nodes] waiting for a node to leave the recovering window (${describeNodes(nodes)})`);
      announced = true;
    }
    if (now() >= deadline) {
      throw new Error(
        `no node became online within ${timeoutMs}ms (last statuses: ${describeNodes(nodes)}); ` +
          'the Hub rejects agent creation while its local node is recovering',
      );
    }
    await sleepImpl(pollMs);
  }
}

function errorCode(res) {
  return res?.payload?.error?.code || '';
}

function boardNodeMatches(node, spec) {
  if (!node || node.type !== spec.type) return false;
  if (spec.type === 'link') return node.url === spec.url;
  return node.text === spec.text;
}

function formatBoardOp(spec) {
  const op = { op: 'insert', type: spec.type };
  if (spec.type === 'link') op.url = spec.url;
  else op.text = spec.text;
  return op;
}

/**
 * Seed onboarding, one project, the 5-node prd.board.jsonl and the knowledge
 * files. Returns a summary; re-running reuses the same project and skips board
 * nodes that already exist.
 */
export async function seedUiPack({
  base = process.env.PREVIEW_URL,
  token = process.env.PREVIEW_TOKEN,
  fetchImpl = fetch,
  log = (line) => console.log(line),
  nodeOnlineTimeoutMs = NODE_ONLINE_TIMEOUT_MS,
  nodeOnlinePollMs = NODE_ONLINE_POLL_MS,
  sleepImpl = defaultSleep,
} = {}) {
  const client = createClient({ base, token, fetchImpl, log });
  const { request, dataOf } = client;
  const summary = {
    base: client.baseUrl,
    version: null,
    cosCreated: false,
    cosId: null,
    projectId: null,
    projectCreated: false,
    boardNodeIds: [],
    knowledgePaths: [],
  };

  // 0. Reachability + version, and fail early when the preview was started
  // without the fake runtime (ui-pack uses --script p0, which provides it).
  const meta = dataOf(await request('GET', '/api/v1/meta', { step: 'GET /api/v1/meta' }), 'GET /api/v1/meta');
  summary.version = meta?.version ?? null;
  log(`[meta] version=${summary.version ?? '?'} onboardingCompleted=${Boolean(meta?.onboardingCompleted)}`);
  const fakeRuntime = meta?.runtimes?.fake;
  if (fakeRuntime && fakeRuntime.available === false) {
    throw new Error(
      'the preview does not advertise runtime "fake": start it with preview.sh --script p0 (ui-pack) so the seed can create the fake CoS',
    );
  }

  // 0b. A brand-new Hub's auto-started local node reports lifecycle=recovering
  // for ~15s (#56 N3) and the Hub rejects agent creation until it is online.
  // Wait for an online node before POST /api/v1/cos creates the fake CoS.
  await waitForOnlineNode(client, { timeoutMs: nodeOnlineTimeoutMs, pollMs: nodeOnlinePollMs, sleepImpl, log });

  // 1. CoS (fake) — 409 COS_EXISTS is the idempotent repeat case.
  const cosRes = await request('POST', '/api/v1/cos', {
    body: { runtime: 'fake' },
    allow: [409],
    step: 'POST /api/v1/cos',
  });
  if (cosRes.status === 409 && errorCode(cosRes) === 'COS_EXISTS') {
    log('[onboarding] CoS already exists — reuse (idempotent)');
    const cosInfo = dataOf(await request('GET', '/api/v1/cos', { step: 'GET /api/v1/cos' }), 'GET /api/v1/cos');
    summary.cosId = cosInfo?.agent?.id ?? null;
  } else if (cosRes.status === 409) {
    throw new Error(`POST /api/v1/cos failed: HTTP 409 — ${bodySnippet(cosRes.text)}`);
  } else {
    const cosData = dataOf(cosRes, 'POST /api/v1/cos');
    summary.cosCreated = true;
    summary.cosId = cosData?.agent?.id ?? null;
    log(`[onboarding] created CoS ${summary.cosId ?? '(unknown id)'}`);
  }

  // 2. Complete onboarding (idempotent PATCH), then confirm via meta.
  dataOf(
    await request('PATCH', '/api/v1/settings', {
      body: { onboarding: { completed: true } },
      step: 'PATCH /api/v1/settings',
    }),
    'PATCH /api/v1/settings',
  );
  const metaAfter = dataOf(await request('GET', '/api/v1/meta', { step: 'GET /api/v1/meta' }), 'GET /api/v1/meta');
  if (metaAfter?.onboardingCompleted !== true) {
    throw new Error(
      `onboarding did not complete: GET /api/v1/meta onboardingCompleted=${metaAfter?.onboardingCompleted}`,
    );
  }
  log('[onboarding] completed');

  // 3. Project — reuse a project with the same name, otherwise create one.
  const projectsData = dataOf(await request('GET', '/api/v1/projects', { step: 'GET /api/v1/projects' }), 'GET /api/v1/projects');
  const projects = Array.isArray(projectsData?.projects) ? projectsData.projects : [];
  let project = projects.find((p) => p && p.name === SCENARIO.projectName && !p.archivedAt);
  if (project) {
    log(`[project] reuse ${project.id} (${SCENARIO.projectName})`);
  } else {
    const created = dataOf(
      await request('POST', '/api/v1/projects', {
        body: { name: SCENARIO.projectName, description: SCENARIO.projectDescription },
        step: 'POST /api/v1/projects',
      }),
      'POST /api/v1/projects',
    );
    project = created?.project;
    summary.projectCreated = true;
    log(`[project] created ${project?.id ?? '(unknown id)'} (${SCENARIO.projectName})`);
  }
  if (!project?.id) throw new Error('project response missing id');
  summary.projectId = project.id;

  // 4. Whiteboard prd.board.jsonl — one op per request (small responses).
  //    Existing nodes are matched by type + text/url so a re-run adds nothing.
  const boardPath = encodeURIComponent(SCENARIO.boardPath);
  const boardUrl = `/api/v1/projects/${project.id}/board?path=${boardPath}`;
  const boardData = dataOf(await request('GET', boardUrl, { step: 'GET project board' }), 'GET project board');
  const existingNodes = Array.isArray(boardData?.nodes) ? boardData.nodes : [];
  for (const [index, spec] of SCENARIO.boardNodes.entries()) {
    const label = `board node ${index + 1}/${SCENARIO.boardNodes.length} (${spec.type})`;
    if (existingNodes.some((node) => boardNodeMatches(node, spec))) {
      log(`[board] ${label} already present — skip`);
      continue;
    }
    const edited = dataOf(
      await request('POST', `/api/v1/projects/${project.id}/board/ops`, {
        body: { path: SCENARIO.boardPath, ops: [formatBoardOp(spec)] },
        step: `POST board/ops ${label}`,
      }),
      `POST board/ops ${label}`,
    );
    const changed = Array.isArray(edited?.changed) ? edited.changed[0] : null;
    summary.boardNodeIds.push(changed?.id ?? null);
    log(`[board] ${label} → ${changed?.id ?? '(unknown id)'}`);
  }

  // 5. Knowledge files — PUT overwrites whole files, so re-runs stay idempotent.
  for (const file of SCENARIO.knowledgeFiles) {
    dataOf(
      await request('PUT', `/api/v1/projects/${project.id}/knowledge/file`, {
        body: { path: file.path, content: file.content },
        step: `PUT knowledge ${file.path}`,
      }),
      `PUT knowledge ${file.path}`,
    );
    summary.knowledgePaths.push(file.path);
    log(`[knowledge] wrote ${file.path}`);
  }

  log(
    `[seed] done: project=${summary.projectId} boardNodes=${summary.boardNodeIds.length} knowledge=${summary.knowledgePaths.length}`,
  );
  log(
    '[seed] message rooms / request cards / activity rows are played by the fake script (p0), not seeded (the Hub has no Boss room API)',
  );
  return summary;
}

async function main() {
  try {
    const summary = await seedUiPack();
    console.log(JSON.stringify(summary));
  } catch (err) {
    console.error(`seed-ui-pack failed: ${err?.message || err}`);
    console.error(
      'usage: PREVIEW_URL=https://<host>:<port> PREVIEW_TOKEN=<boss-token> node deploy/preview/scenarios/seed-ui-pack.mjs',
    );
    process.exitCode = 1;
  }
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  await main();
}
