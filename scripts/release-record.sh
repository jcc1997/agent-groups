#!/usr/bin/env bash
# Generate a release record (release-record.md + release-record.json) from the
# verify log, the deploy log and dist/build-info.json.
#
# Inputs are all optional: missing files or missing fields are recorded as
# 未知 / 未验证 instead of failing. Every input log is redacted before parsing
# and every output value is redacted again, so private key blocks, aga_/ghs_/
# ghp_/gho_/github_pat_/AKIA tokens, AG_AGENT_TOKEN=..., open: links and
# token=/password=/Authorization values never reach the Markdown or JSON.
#
# Usage:
#   scripts/release-record.sh \
#     --version <label> --commit <sha> --run-url <url|local-emergency> \
#     --verify-log verify.log --deploy-log deploy.log \
#     --build-info dist/build-info.json --out-dir <dir>
#
# Options (all optional):
#   --version LABEL      release version label (fallback: build-info.json, deploy log)
#   --commit SHA         release commit SHA (fallback: build-info.json)
#   --run-url URL        workflow run URL; omitted/empty or --local-emergency -> local-emergency
#   --verify-log PATH    verify log (release-verify-log artifact; ends with VERIFY OK on pass)
#   --deploy-log PATH    deploy log (stdout+stderr of scripts/deploy.sh)
#   --build-info PATH    dist/build-info.json (default: dist/build-info.json)
#   --out-dir DIR        output directory (default: dist/release-record)
#   --md PATH            explicit Markdown output path (overrides --out-dir)
#   --json PATH          explicit JSON output path (overrides --out-dir)
#   --local-emergency    force runUrl to "local-emergency" (local emergency deploy)
#   -h, --help           show this help
#
# Output fields:
#   version, commit, runUrl, status (success|failed|unknown), generatedAt,
#   verify{logSha256,result(passed|failed|未验证)},
#   build{binarySha256,size,commit,goVersion},
#   deploy{backupArchive,backupSha256,backupSchema,healthVersion,healthSchema,
#          nodeDistStatus(installed|skipped|failed|未知),compensation}
#
# Exit code: 0 when the record was written (even for a failed deploy or missing
# inputs); 2 on usage error or missing python3.
set -euo pipefail

if ! command -v python3 >/dev/null 2>&1; then
  echo "release-record.sh: python3 is required" >&2
  exit 2
fi

exec python3 - "$@" <<'PY'
import datetime
import hashlib
import json
import os
import re
import sys

UNKNOWN = "未知"
UNVERIFIED = "未验证"
REDACTED = "[REDACTED]"

USAGE = """usage: scripts/release-record.sh [options]
  --version LABEL      release version label
  --commit SHA         release commit SHA
  --run-url URL        workflow run URL; omitted -> local-emergency
  --verify-log PATH    verify log (release-verify-log artifact)
  --deploy-log PATH    deploy log (stdout+stderr of scripts/deploy.sh)
  --build-info PATH    dist/build-info.json (default: dist/build-info.json)
  --out-dir DIR        output directory (default: dist/release-record)
  --md PATH            Markdown output path (overrides --out-dir)
  --json PATH          JSON output path (overrides --out-dir)
  --local-emergency    force runUrl to "local-emergency"
  -h, --help           show this help
"""

VALUE_OPTS = {
    "--version": "version",
    "--commit": "commit",
    "--run-url": "run_url",
    "--verify-log": "verify_log",
    "--deploy-log": "deploy_log",
    "--build-info": "build_info",
    "--out-dir": "out_dir",
    "--md": "md",
    "--json": "json",
}


def parse_args(argv):
    opts = {
        "version": None,
        "commit": None,
        "run_url": None,
        "verify_log": None,
        "deploy_log": None,
        "build_info": "dist/build-info.json",
        "out_dir": "dist/release-record",
        "md": None,
        "json": None,
        "local_emergency": False,
    }
    i = 0
    while i < len(argv):
        arg = argv[i]
        if arg in ("-h", "--help"):
            sys.stdout.write(USAGE)
            sys.exit(0)
        if arg == "--local-emergency":
            opts["local_emergency"] = True
            i += 1
            continue
        key = None
        val = None
        if arg.startswith("--") and "=" in arg:
            name, val = arg.split("=", 1)
            if name in VALUE_OPTS:
                key = VALUE_OPTS[name]
        elif arg in VALUE_OPTS:
            key = VALUE_OPTS[arg]
            if i + 1 >= len(argv):
                sys.stderr.write("release-record.sh: missing value for %s\n%s" % (arg, USAGE))
                sys.exit(2)
            val = argv[i + 1]
            i += 1
        if key is None:
            sys.stderr.write("release-record.sh: unknown argument: %s\n%s" % (arg, USAGE))
            sys.exit(2)
        opts[key] = val
        i += 1
    return opts


# --- redaction -------------------------------------------------------------
# Order matters: private key blocks and URLs first, then token prefixes, then
# generic key=value secrets. Applied to input logs before parsing and to every
# emitted string (defense in depth).
SECRET_RULES = [
    (
        re.compile(r"-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)", re.S),
        "[REDACTED PRIVATE KEY]",
    ),
    (re.compile(r"-----END [A-Z0-9 ]*PRIVATE KEY-----"), "[REDACTED PRIVATE KEY]"),
    (re.compile(r"\bopen:[^\s'\"<>]+"), "open:[REDACTED]"),
    (re.compile(r"\b(?:aga|ghs|ghp|gho|ghu|ghr|ghm|github_pat)_[A-Za-z0-9_\-]{4,}"), REDACTED),
    (re.compile(r"\bAKIA[0-9A-Z]{8,}"), REDACTED),
    (
        re.compile(
            r"(?i)\b(AG_AGENT_TOKEN|AG_BOSS_TOKEN|DEPLOY_SSH_KEY|DEPLOY_KNOWN_HOSTS|GITHUB_TOKEN|GH_TOKEN"
            r"|OPENCODE_API_KEY|OPENCODE_GO_API_KEY|ANTHROPIC_API_KEY|AUTHORIZATION)(\s*[=:]\s*)(\S+)"
        ),
        lambda m: m.group(1) + m.group(2) + REDACTED,
    ),
    (re.compile(r"(?i)\b(token|password|passwd|secret|api[_-]?key|access[_-]?key)(\s*[=:]\s*)([^\s&'\"]+)"),
     lambda m: m.group(1) + m.group(2) + REDACTED),
    (re.compile(r"(?i)\bBearer\s+[A-Za-z0-9._~+/\-]+=*"), "Bearer " + REDACTED),
]


def redact(text):
    if text is None:
        return None
    out = str(text)
    for pattern, replacement in SECRET_RULES:
        out = pattern.sub(replacement, out)
    return out


def read_text(path):
    if not path or not os.path.isfile(path):
        return None
    try:
        with open(path, "rb") as fh:
            raw = fh.read()
    except OSError:
        return None
    return raw.decode("utf-8", "replace")


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


# --- parsers ---------------------------------------------------------------
def parse_verify(path):
    info = {"logSha256": UNKNOWN, "result": UNVERIFIED}
    if not path or not os.path.isfile(path):
        return info
    try:
        info["logSha256"] = sha256_file(path)
    except OSError:
        return info
    text = redact(read_text(path) or "")
    clean_lines = [ln.strip() for ln in text.splitlines() if ln.strip()]
    passed = bool(clean_lines) and clean_lines[-1] == "VERIFY OK"
    if not passed and any(ln == "VERIFY OK" for ln in clean_lines[-5:]):
        passed = True
    info["result"] = "passed" if passed else "failed"
    return info


def parse_build_info(path):
    info = {
        "binarySha256": UNKNOWN,
        "size": UNKNOWN,
        "commit": UNKNOWN,
        "goVersion": UNKNOWN,
    }
    if not path or not os.path.isfile(path):
        return info
    text = read_text(path)
    if text is None:
        return info
    try:
        data = json.loads(text)
    except ValueError:
        return info
    if not isinstance(data, dict):
        return info
    binary = data.get("binary") if isinstance(data.get("binary"), dict) else {}
    if isinstance(binary.get("sha256"), str) and binary.get("sha256"):
        info["binarySha256"] = redact(binary["sha256"])
    size = binary.get("size")
    if isinstance(size, bool):
        size = None
    if isinstance(size, int):
        info["size"] = size
    elif isinstance(size, str) and size.strip().isdigit():
        info["size"] = int(size.strip())
    if isinstance(data.get("commit"), str) and data.get("commit"):
        info["commit"] = redact(data["commit"])
    if isinstance(data.get("go_version"), str) and data.get("go_version"):
        info["goVersion"] = redact(data["go_version"])
    return info


DEPLOYING_RE = re.compile(r"^deploying\s+(\S+)\s+\(sha256=([0-9a-fA-F]+)\)\s+to\s+(.*)$")
BACKUP_RE = re.compile(r"^backup:\s+archive=(\S+)\s+sha256=(\S+)\s+schema_user_version=(\S+)$")
HEALTH_OK_RE = re.compile(r"^health OK:\s+version=(\S+)\s+schema_user_version=(\S+)")
NODE_DIST_INSTALLED_RE = re.compile(r"^node-dist installed:\s+(\S+)")
NODE_DIST_SKIPPED_RE = re.compile(r"^node-dist for\s+\S+\s+not found under\s+(.*?)\s*\(skipping")
DEPLOYED_RE = re.compile(r"^deployed\s+\S+;")


def parse_deploy(path):
    info = {
        "present": False,
        "nonEmpty": False,
        "deployingVersion": None,
        "backupArchive": UNKNOWN,
        "backupSha256": UNKNOWN,
        "backupSchema": UNKNOWN,
        "healthVersion": UNKNOWN,
        "healthSchema": UNKNOWN,
        "nodeDistStatus": UNKNOWN,
        "compensation": UNKNOWN,
        "status": "unknown",
    }
    if not path or not os.path.isfile(path):
        return info
    text = read_text(path)
    if text is None:
        return info
    info["present"] = True
    red = redact(text)
    lines = [ln.rstrip("\r") for ln in red.splitlines()]
    stripped = [ln.strip() for ln in lines if ln.strip()]
    info["nonEmpty"] = bool(stripped)

    compensation_lines = []
    manual_recovery = False
    saw_error = False
    saw_health_failed = False
    saw_deployed = False
    node_dist_installed = False
    node_dist_skipped = False

    for raw_line in lines:
        line = raw_line.strip()
        if not line:
            continue
        m = DEPLOYING_RE.match(line)
        if m:
            info["deployingVersion"] = m.group(1)
            continue
        m = BACKUP_RE.match(line)
        if m:
            info["backupArchive"] = m.group(1)
            info["backupSha256"] = m.group(2)
            info["backupSchema"] = m.group(3)
            continue
        m = HEALTH_OK_RE.match(line)
        if m:
            info["healthVersion"] = m.group(1)
            info["healthSchema"] = m.group(2)
            continue
        m = NODE_DIST_INSTALLED_RE.match(line)
        if m:
            node_dist_installed = True
            continue
        m = NODE_DIST_SKIPPED_RE.match(line)
        if m:
            node_dist_skipped = True
            continue
        if DEPLOYED_RE.match(line):
            saw_deployed = True
            continue
        if line.startswith("Compensation:"):
            compensation_lines.append(line)
            continue
        if "ACTION REQUIRED" in line:
            manual_recovery = True
            compensation_lines.append(line)
            continue
        if line.startswith("DATA MIGRATED:"):
            compensation_lines.append(line)
            continue
        if line.startswith("health check failed"):
            saw_health_failed = True
            compensation_lines.append(line)
            continue
        if line.startswith("ERROR:"):
            saw_error = True
            compensation_lines.append(line)
            continue

    if node_dist_installed:
        info["nodeDistStatus"] = "installed"
    elif node_dist_skipped:
        info["nodeDistStatus"] = "skipped"
    elif any("node-dist" in ln for ln in compensation_lines):
        info["nodeDistStatus"] = "failed"

    if compensation_lines:
        info["compensation"] = "\n".join(compensation_lines)
    elif info["nonEmpty"]:
        info["compensation"] = "无"

    if info["nonEmpty"]:
        failed = bool(compensation_lines) or saw_error or saw_health_failed or manual_recovery
        if saw_deployed and not failed:
            info["status"] = "success"
        elif failed:
            info["status"] = "failed"
        else:
            info["status"] = "unknown"
    return info


def redact_record(obj):
    if isinstance(obj, dict):
        return {k: redact_record(v) for k, v in obj.items()}
    if isinstance(obj, list):
        return [redact_record(v) for v in obj]
    if isinstance(obj, str):
        return redact(obj)
    return obj


def render_md(record):
    status_zh = {"success": "成功", "failed": "失败", "unknown": "未知"}.get(record["status"], record["status"])
    verify_zh = {"passed": "通过", "failed": "失败"}.get(record["verify"]["result"], record["verify"]["result"])
    build = record["build"]
    deploy = record["deploy"]
    size = build["size"]
    size_text = "%s bytes" % size if isinstance(size, int) else str(size)
    compensation = deploy["compensation"]
    if isinstance(compensation, str):
        compensation_display = compensation.replace("\n", " / ")
    else:
        compensation_display = str(compensation)
    lines = [
        "# 发布记录：%s" % record["version"],
        "",
        "> 由 `scripts/release-record.sh` 自动生成（草稿，人工核对后归档到 `docs/engineering/release.md`）。"
        "输入日志已脱敏；缺项记为「未知 / 未验证」。",
        "",
        "- **版本**：`%s`" % record["version"],
        "- **提交**：`%s`" % record["commit"],
        "- **Run**：%s" % record["runUrl"],
        "- **状态**：`%s`（%s）" % (record["status"], status_zh),
        "- **生成时间（UTC）**：`%s`" % record["generatedAt"],
        "",
        "## 同 SHA 验证证据",
        "",
        "- **verify.log sha256**：`%s`" % record["verify"]["logSha256"],
        "- **验证结果**：`%s`（%s）" % (record["verify"]["result"], verify_zh),
        "",
        "## 构建",
        "",
        "- **二进制 sha256**：`%s`" % build["binarySha256"],
        "- **大小**：%s" % size_text,
        "- **构建 commit**：`%s`" % build["commit"],
        "- **Go 版本**：`%s`" % build["goVersion"],
        "",
        "## 部署",
        "",
        "- **部署前备份**：archive=`%s` sha256=`%s` schema_user_version=`%s`"
        % (deploy["backupArchive"], deploy["backupSha256"], deploy["backupSchema"]),
        "- **健康检查**：version=`%s` schema_user_version=`%s`"
        % (deploy["healthVersion"], deploy["healthSchema"]),
        "- **node-dist**：`%s`" % deploy["nodeDistStatus"],
        "- **补偿 / 恢复指引**：%s" % compensation_display,
        "",
        "## 发布检查表（人工补全，模板见 `docs/engineering/release.md`「发布检查表」）",
        "",
        "- [ ] 版本与范围：目标主机、上一稳定版本、操作者、回退人",
        "- [ ] 授权：Boss 已同意版本、环境和回退边界",
        "- [ ] 同 SHA 验证证据（上方 verify.log sha256 与结果）",
        "- [ ] 改动范围（runtime / schema / 部署脚本）",
        "- [ ] 真实 runtime 证据或逐条未做项",
        "- [ ] 备份与退路（上方备份路径 / sha256 / schema）",
        "- [ ] 真实环境测不到项",
        "- [ ] node-dist",
        "- [ ] 发布后核对：health version、Hub 健康、Node、最短路径",
        "- [ ] 记录归档到 `docs/engineering/release.md`",
        "",
    ]
    return "\n".join(lines)


def main(argv):
    opts = parse_args(argv)
    verify = parse_verify(opts["verify_log"])
    build = parse_build_info(opts["build_info"])
    deploy = parse_deploy(opts["deploy_log"])

    version = opts["version"] or deploy["deployingVersion"] or UNKNOWN
    if version == UNKNOWN:
        try:
            with open(opts["build_info"], "rb") as fh:
                bi = json.loads(fh.read().decode("utf-8", "replace"))
            if isinstance(bi, dict) and isinstance(bi.get("version"), str) and bi["version"]:
                version = bi["version"]
        except (OSError, ValueError):
            pass
    commit = opts["commit"] or build["commit"] or UNKNOWN

    if opts["local_emergency"] or not opts["run_url"]:
        run_url = "local-emergency"
    else:
        run_url = opts["run_url"]

    status = deploy["status"]
    if not deploy["present"]:
        status = "unknown"

    generated_at = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")

    record = {
        "version": version,
        "commit": commit,
        "runUrl": run_url,
        "status": status,
        "verify": {"logSha256": verify["logSha256"], "result": verify["result"]},
        "build": {
            "binarySha256": build["binarySha256"],
            "size": build["size"],
            "commit": build["commit"],
            "goVersion": build["goVersion"],
        },
        "deploy": {
            "backupArchive": deploy["backupArchive"],
            "backupSha256": deploy["backupSha256"],
            "backupSchema": deploy["backupSchema"],
            "healthVersion": deploy["healthVersion"],
            "healthSchema": deploy["healthSchema"],
            "nodeDistStatus": deploy["nodeDistStatus"],
            "compensation": deploy["compensation"],
        },
        "generatedAt": generated_at,
    }
    record = redact_record(record)

    md_path = opts["md"] or os.path.join(opts["out_dir"], "release-record.md")
    json_path = opts["json"] or os.path.join(opts["out_dir"], "release-record.json")
    for path in (md_path, json_path):
        parent = os.path.dirname(os.path.abspath(path))
        if parent:
            os.makedirs(parent, exist_ok=True)
    with open(md_path, "w", encoding="utf-8") as fh:
        fh.write(render_md(record))
    with open(json_path, "w", encoding="utf-8") as fh:
        fh.write(json.dumps(record, ensure_ascii=False, indent=2) + "\n")
    sys.stdout.write("release-record: wrote %s and %s (status=%s)\n" % (md_path, json_path, record["status"]))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
PY
