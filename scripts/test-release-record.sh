#!/usr/bin/env bash
# Isolated, fast self-test for scripts/release-record.sh.
#
# No network, no real deploy, no reading of real secrets: every case runs the
# generator against static fixtures under scripts/fixtures/release-record and
# writes outputs into a throwaway temp dir.
#
# Covers: successful release, failed + compensation, failed with manual
# recovery (ACTION REQUIRED), missing inputs/fields, secret redaction, and a
# local emergency deploy (runUrl omitted / "local-emergency").
#
# Run: bash scripts/test-release-record.sh
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT="$REPO_ROOT/scripts/release-record.sh"
FIXTURES="$REPO_ROOT/scripts/fixtures/release-record"
TMPBASE="${TMPDIR:-/tmp}"
TMPBASE="${TMPBASE%/}"
T="$(mktemp -d "$TMPBASE/ag-release-record-test.XXXXXX")"
T="$(cd "$T" && pwd -P)"
cleanup() { rm -rf "$T"; }
trap cleanup EXIT

if ! command -v python3 >/dev/null 2>&1; then
  echo "SKIP: python3 not found; release-record.sh needs it" >&2
  exit 0
fi

fail() { printf 'FAIL: %s\n' "$1" >&2; exit 1; }

run_gen() {
  # run_gen NAME <args...> ; writes release-record.{md,json} to $T/NAME.
  local name="$1"; shift
  mkdir -p "$T/$name"
  bash "$SCRIPT" --out-dir "$T/$name" "$@" >/dev/null \
    || fail "generator exited nonzero for case '$name'"
  [ -f "$T/$name/release-record.json" ] || fail "$name: release-record.json not written"
  [ -f "$T/$name/release-record.md" ] || fail "$name: release-record.md not written"
}

echo "== release-record self-test =="

# --- 1. successful release ------------------------------------------------
run_gen success \
  --version v0.2.0-alpha.4 \
  --commit 33af730e6aa163de16a58be675354e8ffcf6a7cf \
  --run-url https://github.com/jcc1997/agent-groups/actions/runs/12345 \
  --verify-log "$FIXTURES/success/verify.txt" \
  --deploy-log "$FIXTURES/success/deploy.txt" \
  --build-info "$FIXTURES/success/build-info.json"

# --- 2a. failed + Compensation (node-dist upload failed) ------------------
run_gen failed-compensation \
  --run-url local-emergency \
  --verify-log "$FIXTURES/failed-compensation/verify.txt" \
  --deploy-log "$FIXTURES/failed-compensation/deploy.txt" \
  --build-info "$FIXTURES/failed-compensation/build-info.json"

# --- 2b. failed + ACTION REQUIRED (schema migrated, manual recovery) ------
run_gen failed-migration \
  --run-url local-emergency \
  --verify-log "$FIXTURES/failed-migration/verify.txt" \
  --deploy-log "$FIXTURES/failed-migration/deploy.txt" \
  --build-info "$FIXTURES/failed-migration/build-info.json"

# --- 3. missing inputs / missing fields -----------------------------------
run_gen missing-all \
  --verify-log "$T/does-not-exist/verify.log" \
  --deploy-log "$T/does-not-exist/deploy.log" \
  --build-info "$T/does-not-exist/build-info.json"

run_gen partial-build --build-info "$FIXTURES/partial/build-info.json"

# --- 4. secret redaction --------------------------------------------------
run_gen secrets \
  --run-url https://github.com/jcc1997/agent-groups/actions/runs/999 \
  --verify-log "$FIXTURES/secrets/verify.txt" \
  --deploy-log "$FIXTURES/secrets/deploy.txt" \
  --build-info "$FIXTURES/secrets/build-info.json"

# --- 5. local emergency (runUrl omitted / forced) -------------------------
run_gen local-default \
  --verify-log "$FIXTURES/success/verify.txt" \
  --deploy-log "$FIXTURES/success/deploy.txt" \
  --build-info "$FIXTURES/success/build-info.json"

run_gen local-forced \
  --run-url https://github.com/jcc1997/agent-groups/actions/runs/1 \
  --local-emergency \
  --verify-log "$FIXTURES/success/verify.txt" \
  --deploy-log "$FIXTURES/success/deploy.txt" \
  --build-info "$FIXTURES/success/build-info.json"

# node-dist skipped path (no dist/node/<version> built for this release).
cat > "$T/skip-deploy.log" <<'LOG'
deploying v0.2.0-alpha.4 (sha256=1187cf885bc659f67a5f151b798cb2c6487f368f7524d9faa1d84de6ba0f3cfd) to root@host:/opt/agent-groups/releases/20261229T101500Z-v0.2.0-alpha.4
backup: archive=/var/backups/agent-groups/data-20261229T101500Z.tgz sha256=34d7b21f1959537580bc9876990679accb9e2cbbb2823d5b80539135495f213e schema_user_version=100
health OK: version=v0.2.0-alpha.4 schema_user_version=101 (pre-deploy v100)
node-dist for v0.2.0-alpha.4 not found under dist/node (skipping node update artifacts)
deployed v0.2.0-alpha.4; https://43-153-79-19.sslip.io
LOG
run_gen local-skip \
  --deploy-log "$T/skip-deploy.log" \
  --build-info "$FIXTURES/success/build-info.json"

# --- assertions (single python process) -----------------------------------
python3 - "$T" "$FIXTURES" <<'PY'
import hashlib
import json
import os
import re
import sys

T, FIXTURES = sys.argv[1], sys.argv[2]
checks = 0

def load(case):
    with open(os.path.join(T, case, "release-record.json"), encoding="utf-8") as fh:
        return json.load(fh)

def md(case):
    with open(os.path.join(T, case, "release-record.md"), encoding="utf-8") as fh:
        return fh.read()

def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()

def eq(got, want, what):
    global checks
    checks += 1
    if got != want:
        sys.exit("FAIL: %s (expected %r, got %r)" % (what, want, got))

def contains(hay, needle, what):
    global checks
    checks += 1
    if needle not in hay:
        sys.exit("FAIL: %s (missing %r)" % (what, needle))

def absent(hay, needle, what):
    global checks
    checks += 1
    if needle in hay:
        sys.exit("FAIL: %s (unexpected %r)" % (what, needle))

# 1. successful release
d = load("success")
eq(d["version"], "v0.2.0-alpha.4", "success: version")
eq(d["commit"], "33af730e6aa163de16a58be675354e8ffcf6a7cf", "success: commit")
eq(d["runUrl"], "https://github.com/jcc1997/agent-groups/actions/runs/12345", "success: runUrl")
eq(d["status"], "success", "success: status")
eq(d["verify"]["logSha256"], sha256(os.path.join(FIXTURES, "success", "verify.txt")), "success: verify.logSha256")
eq(d["verify"]["result"], "passed", "success: verify.result")
eq(d["build"]["binarySha256"], "1187cf885bc659f67a5f151b798cb2c6487f368f7524d9faa1d84de6ba0f3cfd", "success: build.binarySha256")
eq(d["build"]["size"], 22036640, "success: build.size")
eq(d["build"]["commit"], "33af730e6aa163de16a58be675354e8ffcf6a7cf", "success: build.commit")
eq(d["build"]["goVersion"], "go1.24.4", "success: build.goVersion")
eq(d["deploy"]["backupArchive"], "/var/backups/agent-groups/data-20261229T101500Z.tgz", "success: deploy.backupArchive")
eq(d["deploy"]["backupSha256"], "34d7b21f1959537580bc9876990679accb9e2cbbb2823d5b80539135495f213e", "success: deploy.backupSha256")
eq(d["deploy"]["backupSchema"], "100", "success: deploy.backupSchema")
eq(d["deploy"]["healthVersion"], "v0.2.0-alpha.4", "success: deploy.healthVersion")
eq(d["deploy"]["healthSchema"], "101", "success: deploy.healthSchema")
eq(d["deploy"]["nodeDistStatus"], "installed", "success: deploy.nodeDistStatus")
eq(d["deploy"]["compensation"], "无", "success: deploy.compensation")
eq(bool(re.fullmatch(r"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z", d["generatedAt"])), True, "success: generatedAt format")
m = md("success")
contains(m, "# 发布记录：v0.2.0-alpha.4", "success: md title")
contains(m, "1187cf885bc659f67a5f151b798cb2c6487f368f7524d9faa1d84de6ba0f3cfd", "success: md binary sha")
contains(m, "发布检查表", "success: md checklist")
contains(m, "node-dist", "success: md node-dist")

# 2a. failed + Compensation
d = load("failed-compensation")
eq(d["status"], "failed", "failed-compensation: status")
eq(d["deploy"]["nodeDistStatus"], "failed", "failed-compensation: nodeDistStatus")
contains(d["deploy"]["compensation"], "Compensation:", "failed-compensation: json compensation")
contains(md("failed-compensation"), "Compensation:", "failed-compensation: md compensation")

# 2b. failed + ACTION REQUIRED
d = load("failed-migration")
eq(d["status"], "failed", "failed-migration: status")
contains(d["deploy"]["compensation"], "ACTION REQUIRED", "failed-migration: json compensation")
contains(d["deploy"]["compensation"], "DATA MIGRATED", "failed-migration: json data migrated")
contains(md("failed-migration"), "ACTION REQUIRED", "failed-migration: md compensation")

# 3. missing inputs / fields
d = load("missing-all")
eq(d["version"], "未知", "missing-all: version")
eq(d["commit"], "未知", "missing-all: commit")
eq(d["status"], "unknown", "missing-all: status")
eq(d["runUrl"], "local-emergency", "missing-all: runUrl default")
eq(d["verify"]["logSha256"], "未知", "missing-all: verify.logSha256")
eq(d["verify"]["result"], "未验证", "missing-all: verify.result")
eq(d["build"]["binarySha256"], "未知", "missing-all: build.binarySha256")
eq(d["build"]["size"], "未知", "missing-all: build.size")
eq(d["build"]["goVersion"], "未知", "missing-all: build.goVersion")
eq(d["deploy"]["backupArchive"], "未知", "missing-all: deploy.backupArchive")
eq(d["deploy"]["healthVersion"], "未知", "missing-all: deploy.healthVersion")
eq(d["deploy"]["nodeDistStatus"], "未知", "missing-all: deploy.nodeDistStatus")
contains(md("missing-all"), "未知", "missing-all: md records 未知")

d = load("partial-build")
eq(d["version"], "v0.2.0-alpha.4", "partial-build: version from build-info")
eq(d["build"]["binarySha256"], "未知", "partial-build: missing binary sha")
eq(d["build"]["size"], "未知", "partial-build: missing size")
eq(d["verify"]["result"], "未验证", "partial-build: no verify log")

# 4. secret redaction
d = load("secrets")
eq(d["status"], "success", "secrets: still parses success")
eq(d["verify"]["result"], "passed", "secrets: verify result preserved")
eq(d["verify"]["logSha256"], sha256(os.path.join(FIXTURES, "secrets", "verify.txt")), "secrets: raw log hash")
blob = open(os.path.join(T, "secrets", "release-record.json"), encoding="utf-8").read() + md("secrets")
for secret in [
    "aga_FAKEfakeFAKEfakeFAKEfake1234",
    "ghs_FAKEghsFAKEghsFAKEghsFAKE1234",
    "github_pat_FAKEpat_FAKEpat_1234",
    "ghp_FAKEghpFAKEghpFAKEghp1234",
    "AKIAFAKEFAKEFAKE1234",
    "FAKEbearerTOKEN123",
    "FAKEOPEN123",
    "super-secret-token-value",
    "FAKE-PRIVATE-KEY-MATERIAL-DO-NOT-LEAK",
    "-----BEGIN",
]:
    absent(blob, secret, "secrets: leaked %r" % secret)

# 5. local emergency
d = load("local-default")
eq(d["runUrl"], "local-emergency", "local-default: runUrl omitted -> local-emergency")
eq(d["status"], "success", "local-default: status")
d = load("local-forced")
eq(d["runUrl"], "local-emergency", "local-forced: --local-emergency overrides run-url")
d = load("local-skip")
eq(d["deploy"]["nodeDistStatus"], "skipped", "local-skip: nodeDistStatus=skipped")
eq(d["status"], "success", "local-skip: status=success")

print("equals/contains/absent assertions passed: %d" % checks)
PY

echo "PASS: successful release -> json/md fields correct"
echo "PASS: failed deploy with Compensation -> status=failed, compensation captured"
echo "PASS: failed deploy with ACTION REQUIRED -> status=failed, manual-recovery guidance captured"
echo "PASS: missing files/fields -> no crash, 未知/未验证 written"
echo "PASS: secrets in inputs -> absent from md/json (redacted)"
echo "PASS: local emergency deploy -> runUrl=local-emergency, node-dist skipped handled"
echo
echo "ALL PASS"
