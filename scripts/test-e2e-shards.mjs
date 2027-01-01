#!/usr/bin/env node
// Self-test for the weighted E2E sharding planner in test/e2e/run-shards.mjs
// (issue #4 T1). Pure Node, seconds, no browser/Hub/network; only throwaway
// temp files.
//
// Covers: 4/2-shard balance, determinism (same input -> same plan), unlisted
// specs using defaultSeconds, missing weights falling back to the legacy
// Playwright --shard=i/N split, weights parsing/validation, spec discovery.
//
// Run: node scripts/test-e2e-shards.mjs
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  DEFAULT_SPEC_WEIGHT_SECONDS,
  discoverSpecFiles,
  loadShardWeights,
  planShards,
  shardTestArgs,
} from '../test/e2e/run-shards.mjs';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const REPO = path.resolve(HERE, '..');
const REAL_TESTS = path.join(REPO, 'test/e2e/tests');
const REAL_WEIGHTS = path.join(REPO, 'test/e2e/shard-weights.json');

const failures = [];
let checks = 0;

function check(name, fn) {
  checks += 1;
  try {
    fn();
    console.log(`ok: ${name}`);
  } catch (err) {
    failures.push(name);
    console.error(`FAIL: ${name}: ${err.message || err}`);
  }
}

const specs = (names) => names.map((name) => ({ name, file: `tests/${name}` }));
const weightsFrom = (map, defaultSeconds = 30) => ({ source: 'selftest', defaultSeconds, specs: map });
const withTempDir = (fn) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-e2e-shards-'));
  try {
    return fn(dir);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
};

check('4 shards: greedy LPT balances specs by weight', () => {
  const files = specs([
    'heavy1.spec.mjs', 'heavy2.spec.mjs', 'a.spec.mjs', 'b.spec.mjs',
    'c.spec.mjs', 'd.spec.mjs', 'e.spec.mjs', 'f.spec.mjs',
  ]);
  const weights = weightsFrom({
    'heavy1.spec.mjs': 100, 'heavy2.spec.mjs': 90, 'a.spec.mjs': 70, 'b.spec.mjs': 60,
    'c.spec.mjs': 50, 'd.spec.mjs': 40, 'e.spec.mjs': 30, 'f.spec.mjs': 20,
  });
  const plan = planShards(files, weights, 4);
  assert.equal(plan.length, 4);
  assert.deepEqual(plan.map((s) => s.weight), [120, 120, 110, 110]);
  const max = Math.max(...plan.map((s) => s.weight));
  const avg = plan.reduce((sum, s) => sum + s.weight, 0) / plan.length;
  assert.ok(max / avg <= 1.3, `max/avg = ${(max / avg).toFixed(3)} should be <= 1.3`);
  const assigned = plan.flatMap((s) => s.specs.map((x) => x.name)).sort();
  assert.deepEqual(assigned, files.map((f) => f.name).sort());
});

check('2 shards: greedy LPT balances specs by weight', () => {
  const files = specs(['s1.spec.mjs', 's2.spec.mjs', 's3.spec.mjs', 's4.spec.mjs']);
  const weights = weightsFrom({ 's1.spec.mjs': 100, 's2.spec.mjs': 80, 's3.spec.mjs': 70, 's4.spec.mjs': 50 });
  const plan = planShards(files, weights, 2);
  assert.deepEqual(plan.map((s) => s.weight), [150, 150]);
});

check('deterministic: same inputs (any order) give the same plan', () => {
  const names = Array.from({ length: 64 }, (_, i) => `p${String(i + 1).padStart(2, '0')}-case.spec.mjs`);
  const files = specs(names);
  const weights = weightsFrom(Object.fromEntries(names.map((n, i) => [n, 10 + (i % 7) * 15])));
  const a = planShards(files, weights, 4);
  const b = planShards(files, weights, 4);
  assert.deepEqual(a, b);
  const reversed = planShards([...files].reverse(), weights, 4);
  assert.deepEqual(a, reversed);
  // A single shard gets everything.
  const one = planShards(files, weights, 1);
  assert.equal(one.length, 1);
  assert.equal(one[0].specs.length, files.length);
});

check('unlisted specs use defaultSeconds (and are counted)', () => {
  const files = specs(['big.spec.mjs', 'small.spec.mjs', 'other.spec.mjs']);
  const weights = weightsFrom({ 'big.spec.mjs': 100 }, 25);
  const plan = planShards(files, weights, 2);
  assert.deepEqual(plan.map((s) => s.weight), [100, 50]);
  assert.equal(plan[1].defaultCount, 2);
  assert.ok(plan[1].specs.every((x) => !x.weighted && x.seconds === 25));
});

check('defaultSeconds missing falls back to 30', () => {
  const plan = planShards(specs(['x.spec.mjs']), { source: '', specs: {} }, 1);
  assert.equal(plan[0].weight, DEFAULT_SPEC_WEIGHT_SECONDS);
  assert.equal(plan[0].specs[0].seconds, DEFAULT_SPEC_WEIGHT_SECONDS);
});

check('missing weights file returns null and args fall back to --shard=i/N', () => {
  withTempDir((dir) => {
    assert.equal(loadShardWeights(path.join(dir, 'shard-weights.json')), null);
    const base = { cli: 'cli.js', shardIndex: 2, shardCount: 4 };
    assert.deepEqual(
      shardTestArgs({ ...base, specFiles: null }),
      ['cli.js', 'test', '--shard=2/4', '--reporter=list,json'],
    );
    assert.deepEqual(
      shardTestArgs({ ...base, specFiles: ['tests/a.spec.mjs', 'tests/b.spec.mjs'] }),
      ['cli.js', 'test', 'tests/a.spec.mjs', 'tests/b.spec.mjs', '--reporter=list,json'],
    );
  });
});

check('loadShardWeights parses source/defaultSeconds/specs', () => {
  withTempDir((dir) => {
    const file = path.join(dir, 'shard-weights.json');
    fs.writeFileSync(file, JSON.stringify({
      source: 'make verify baseline abc123',
      defaultSeconds: 12,
      specs: { 'a.spec.mjs': 42.5 },
    }));
    const loaded = loadShardWeights(file);
    assert.equal(loaded.source, 'make verify baseline abc123');
    assert.equal(loaded.defaultSeconds, 12);
    assert.equal(loaded.specs['a.spec.mjs'], 42.5);
  });
});

check('malformed weights file throws clearly', () => {
  withTempDir((dir) => {
    const file = path.join(dir, 'shard-weights.json');
    fs.writeFileSync(file, '{not json');
    assert.throws(() => loadShardWeights(file), /invalid shard weights/);
    fs.writeFileSync(file, JSON.stringify({ specs: { 'a.spec.mjs': -5 } }));
    assert.throws(() => loadShardWeights(file), /invalid shard weight/);
    fs.writeFileSync(file, JSON.stringify({ specs: [] }));
    assert.throws(() => loadShardWeights(file), /"specs" must be an object/);
  });
});

check('discoverSpecFiles filters *.spec.* and sorts by name', () => {
  withTempDir((dir) => {
    for (const name of ['b.spec.mjs', 'a.spec.mjs', 'helpers.mjs', 'c.spec.ts']) {
      fs.writeFileSync(path.join(dir, name), '');
    }
    const found = discoverSpecFiles(dir);
    assert.deepEqual(found.map((f) => f.name), ['a.spec.mjs', 'b.spec.mjs', 'c.spec.ts']);
    assert.deepEqual(found.map((f) => f.file), ['tests/a.spec.mjs', 'tests/b.spec.mjs', 'tests/c.spec.ts']);
  });
});

check('real shard-weights.json balances 4/2 shards (unweighted specs use defaultSeconds)', () => {
  const realSpecs = discoverSpecFiles(REAL_TESTS);
  assert.ok(realSpecs.length > 0, 'no specs discovered under test/e2e/tests');
  const weights = loadShardWeights(REAL_WEIGHTS);
  assert.ok(weights, 'test/e2e/shard-weights.json is missing');
  assert.ok(weights.source.length > 0, 'weights source should name its baseline');
  // ci.md「E2E 分片权重」: an unlisted spec still runs at defaultSeconds, so a
  // new spec without a weight must not turn main red — warn only; the plan
  // below still has to balance and assign every spec exactly once.
  const listed = new Set(Object.keys(weights.specs));
  const unlisted = realSpecs.filter((s) => !listed.has(s.name)).map((s) => s.name);
  if (unlisted.length > 0) {
    console.warn(
      `warn: ${unlisted.length} spec(s) have no recorded weight (using defaultSeconds=${weights.defaultSeconds}s): ${unlisted.join(', ')}`,
    );
  }
  for (const shardCount of [4, 2]) {
    const plan = planShards(realSpecs, weights, shardCount);
    const avg = plan.reduce((sum, s) => sum + s.weight, 0) / shardCount;
    const max = Math.max(...plan.map((s) => s.weight));
    assert.ok(max / avg <= 1.3, `${shardCount}-shard max/avg = ${(max / avg).toFixed(3)} should be <= 1.3`);
    assert.ok(plan.every((s) => s.specs.length > 0), `${shardCount}-shard plan left a shard empty`);
    const assigned = plan.flatMap((s) => s.specs.map((x) => x.name)).sort();
    assert.deepEqual(assigned, realSpecs.map((s) => s.name).sort(), `${shardCount}-shard plan must assign every spec once`);
  }
  // Same plan regardless of discovery order.
  assert.deepEqual(
    planShards(realSpecs, weights, 4),
    planShards([...realSpecs].reverse(), weights, 4),
  );
});

if (failures.length > 0) {
  console.error(`\ne2e-shards tests: ${checks - failures.length}/${checks} passed, ${failures.length} failed`);
  process.exit(1);
}
console.log(`\ne2e-shards tests: all ${checks} checks passed`);
