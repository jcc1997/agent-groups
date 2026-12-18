// Assertions for the E1 isolation contract: each isolated hub must own a
// fresh temp data dir (plus sibling node data dir), an ephemeral port, and a
// real process tree distinct from the shared suite hub; cleanup must remove
// both the process tree and temp dirs.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { expect } from '@playwright/test';
import { hubState } from '../helpers.mjs';
import {
  isHarnessTempDir,
  isPidAlive,
  isProcessGroupAlive,
  listProcessesForDataDir,
  processTreeOwnedBy,
} from './harness-lifecycle.mjs';

export function readSharedHubState() {
  try {
    return hubState();
  } catch {
    return null;
  }
}

export function assertIsolatedHub(hub, { shared = readSharedHubState() } = {}) {
  const dataDir = path.resolve(hub.dataDir);
  expect(isHarnessTempDir(dataDir)).toBe(true);
  expect(path.dirname(dataDir)).toBe(path.resolve(os.tmpdir()));
  expect(path.resolve(hub.nodeDataDir)).toBe(`${dataDir}-node`);
  expect(path.resolve(hub.workspaceDir)).toBe(path.join(dataDir, 'workspace'));
  expect(hub.port).toBeGreaterThanOrEqual(1024);
  expect(hub.port).not.toBe(4517);
  expect(fs.existsSync(dataDir)).toBe(true);
  expect(isPidAlive(hub.pid)).toBe(true);
  expect(processTreeOwnedBy(hub)).toBe(true);
  if (process.platform !== 'win32') {
    expect(listProcessesForDataDir(dataDir, hub.nodeDataDir).length).toBeGreaterThan(0);
  }
  if (shared) {
    expect(hub.pid).not.toBe(shared.pid);
    expect(hub.port).not.toBe(shared.port);
    expect(dataDir).not.toBe(path.resolve(shared.dataDir));
    expect(path.resolve(hub.nodeDataDir)).not.toBe(path.resolve(shared.nodeDataDir));
    expect(path.resolve(hub.workspaceDir)).not.toBe(path.resolve(shared.workspaceDir));
  }
  return hub;
}

export function assertDistinctHubs(first, second) {
  expect(first.pid).not.toBe(second.pid);
  expect(first.port).not.toBe(second.port);
  expect(path.resolve(first.dataDir)).not.toBe(path.resolve(second.dataDir));
  expect(path.resolve(first.nodeDataDir)).not.toBe(path.resolve(second.nodeDataDir));
  expect(path.resolve(first.workspaceDir)).not.toBe(path.resolve(second.workspaceDir));
  expect(isPidAlive(first.pid)).toBe(true);
  expect(isPidAlive(second.pid)).toBe(true);
  expect(processTreeOwnedBy(first)).toBe(true);
  expect(processTreeOwnedBy(second)).toBe(true);
}

export function expectHubStopped(hub, { dataRemoved = true } = {}) {
  const dataDir = path.resolve(hub.dataDir);
  expect(isPidAlive(hub.pid)).toBe(false);
  expect(isProcessGroupAlive(hub.pid)).toBe(false);
  expect(processTreeOwnedBy(hub)).toBe(false);
  if (process.platform !== 'win32') {
    expect(listProcessesForDataDir(dataDir, hub.nodeDataDir)).toEqual([]);
  }
  if (dataRemoved) {
    expect(fs.existsSync(dataDir)).toBe(false);
    expect(fs.existsSync(hub.nodeDataDir)).toBe(false);
    expect(fs.existsSync(hub.workspaceDir)).toBe(false);
  } else {
    expect(fs.existsSync(dataDir)).toBe(true);
    expect(fs.existsSync(path.join(dataDir, 'hub.db'))).toBe(true);
    expect(fs.existsSync(hub.nodeDataDir)).toBe(true);
    expect(fs.existsSync(hub.workspaceDir)).toBe(true);
  }
}
