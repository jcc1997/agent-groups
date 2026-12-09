import { test, expect } from '@playwright/test';
import { createLeaderApi, hubState, mcpTool } from '../helpers.mjs';

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// E7: async container tools with the deterministic fake docker runner
// (hub runs with AG_FAKE_DOCKER=1 in the E2E harness).
test('E7 async image build + container exec reach terminal states', async () => {
  const hub = hubState();
  const leader = await createLeaderApi(hub, { name: 'E2E 容器' });
  const project = await mcpTool(hub, leader.token, 'project_create', { name: 'E2E 容器项目' });

  const build = await mcpTool(hub, leader.token, 'image_build', {
    projectId: project.id,
    tag: 'e2e:dev',
  });
  expect(build.imageId).toBeTruthy();
  expect(build.status).toBe('building');

  let image = null;
  for (let i = 0; i < 50; i += 1) {
    const list = await mcpTool(hub, leader.token, 'image_list', { projectId: project.id });
    image = (list.images || []).find((item) => item.id === build.imageId);
    if (image && image.status !== 'building') break;
    await sleep(100);
  }
  expect(image?.status).toBe('ready');

  const container = await mcpTool(hub, leader.token, 'container_create', {
    projectId: project.id,
    imageId: build.imageId,
  });
  expect(container.id).toBeTruthy();
  const containerId = container.id;

  await mcpTool(hub, leader.token, 'container_start', { containerId });
  const exec = await mcpTool(hub, leader.token, 'container_exec', {
    containerId,
    command: 'echo hi',
  });
  expect(exec.execId).toBeTruthy();
  expect(exec.status).toBe('running');

  let logs = null;
  for (let i = 0; i < 50; i += 1) {
    logs = await mcpTool(hub, leader.token, 'container_logs', { containerId, execId: exec.execId });
    if (logs.status !== 'running') break;
    await sleep(100);
  }
  expect(logs.status).toBe('succeeded');
  expect(logs.exitCode).toBe(0);
  expect((logs.lines || []).join('\n')).toContain('fake exec output');
});
