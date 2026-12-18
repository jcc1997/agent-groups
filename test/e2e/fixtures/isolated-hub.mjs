// Playwright test fixture that manages isolated hubs for a single test.
// Every hub started through `isolatedHubs.start()` is tracked and always torn
// down after the test — including when an assertion throws — removing its
// process tree (hub + local node) and harness temp dirs. Specs 01/09/11 use
// this instead of the shared global-setup hub.
import { test as base, expect } from '@playwright/test';
import { startIsolatedHub } from '../helpers.mjs';

export const test = base.extend({
  isolatedHubs: async ({}, use, testInfo) => {
    const handles = [];
    const manager = {
      get all() {
        return handles.slice();
      },
      async start(options = {}) {
        const iso = await startIsolatedHub(options);
        handles.push(iso);
        return iso;
      },
    };
    await use(manager);
    const errors = [];
    for (const iso of [...handles].reverse()) {
      try {
        await iso.stop();
      } catch (err) {
        errors.push(err);
      }
    }
    handles.length = 0;
    if (errors.length) {
      throw new Error(
        `isolated hub cleanup failed in "${testInfo.title}": ${errors.map((e) => e?.message || e).join('; ')}`,
      );
    }
  },
});

export { expect };
