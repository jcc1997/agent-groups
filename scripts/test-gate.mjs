#!/usr/bin/env node
// Self-test for scripts/gate.mjs (issue #67 T67k): classifyCheckResult maps
// heavy-gate exit codes to the records.tsv `classify` column, so a queue
// timeout (124) is recorded as gate-timeout instead of product-fail.
//
// Run: node scripts/test-gate.mjs
import assert from 'node:assert/strict';
import { classifyCheckResult } from './gate.mjs';

const cases = [
  [0, 'clean'],
  [124, 'gate-timeout'], // heavy-gate max-wait timeout
  [75, 'gate-busy'], // heavy-gate --no-wait rejected while busy
  [1, 'product-fail'],
  [2, 'product-fail'],
  [127, 'product-fail'],
  [null, 'product-fail'],
  [undefined, 'product-fail'],
];

let failed = 0;
for (const [code, want] of cases) {
  try {
    assert.equal(classifyCheckResult(code), want, `classifyCheckResult(${String(code)})`);
    console.log(`ok: classifyCheckResult(${String(code)}) = ${want}`);
  } catch (err) {
    failed += 1;
    console.error(`FAIL: ${err.message}`);
  }
}

console.log(`test-gate: ${cases.length - failed}/${cases.length} checks passed`);
if (failed > 0) process.exit(1);
