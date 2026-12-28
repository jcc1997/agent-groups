#!/usr/bin/env bash
# Self-tests for the trial harness (test/trials/) and the frame-v0 path guards.
# Fake local commands only: no Hub, no model calls, no real credentials, no
# writes under ~/.agent-groups or ~/.agent-groups-node.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"

node --check test/trials/lib.mjs
node --check test/trials/run-trial.mjs
node --check test/trials/trial-harness.test.mjs
for f in test/eval/frame-v0/*.mjs; do
  node --check "$f"
done
bash -n test/trials/run-tests.sh

node test/trials/trial-harness.test.mjs
