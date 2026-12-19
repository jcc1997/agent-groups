# 线上 skills / Playbook 同步与漂移校验（P1，lead 执行）

**仓库是唯一规范源。** 本文只写 **lead 合并 PR、部署新 Hub 之后** 的线上同步步骤；脚本不写生产，必须由 lead 显式执行。生产 token 只从环境变量读，不写文件、不进日志；本页所有命令都不回显 token。

> 2026-12-20：仓库 Playbook 已升到 v3.1（仅同步 G3 本地验证入口事实，规则未变）；线上仍是 v3.0，需由 lead 按 §3 生成 v3.1 payload 并 `kb_write` 后 `livecheck check` 才会全绿（本次无 Hub token，未操作线上）。

相关：

- `scripts/livecheck`：漂移检查 + skill 同步 + Playbook payload 生成（Go，`go test ./scripts/livecheck`）。
- `docs/engineering/playbook.md`：canonical Playbook v3.1（合并原仓库试行版 1 与 Hub 项目知识 v2.4 的规则；v3.1 仅同步 G3 本地验证入口事实）。
- `internal/domain/agents/skills/*.md`：7 个内置 platform skill 的 source of truth（H1 标题不进 body）。

## 0. 前置

- PR 已合并、新 Hub 二进制已部署（固定层 prompt-v8 需新二进制；无新二进制时 `prompt-preview` 仍是 prompt-v7）。
- 在干净的主干检出上执行（`git status --short` 只应有未跟踪的 `web/node_modules`）；记录 `git rev-parse HEAD`（下文 `<SHA>`）。
- 设置环境（**不要**把 token 写进 shell 历史/文件）：

```bash
export AG_HUB_URL="https://43-153-79-19.sslip.io"
# AG_BOSS_TOKEN 由环境注入（boss token）；不要 echo、不要写脚本
: "${AG_BOSS_TOKEN:?set AG_BOSS_TOKEN in the environment}"
```

- 先备份（只读备份；时间戳自行记录）：

```bash
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
ssh cloud "sqlite3 /var/lib/agent-groups/hub.db \".backup '/var/backups/agent-groups/hub-pre-p1-${STAMP}.db'\" && ls -l '/var/backups/agent-groups/hub-pre-p1-${STAMP}.db'"
```

## 1. 基线检查（read-only）

```bash
go run ./scripts/livecheck check
```

- 退出码 **1** = drift（预期：同步前会报 skill body / Playbook provenance 不全）；**2** = 配置/网络错误；**0** = 全绿。
- 每行 `SKILL <id> OK|DRIFT repo=<n>B sha256=<sha> live=<n>B sha256=<sha>` 给出 repo↔live 的字节数与哈希；Playbook 行给出 repo/live 的 sha256 与 provenance 字段（`source_commit` / `source_sha256` / `version`）；`ANCHOR` 行核对 prompt 版本与当前生产版本。
- 还应该 **0 条** `skill.publish` 审计（P1 前的基线）：

```bash
ssh cloud "sqlite3 'file:/var/lib/agent-groups/hub.db?mode=ro' \"SELECT count(*) FROM audit_log WHERE action='skill.publish';\""
```

## 2. 同步 platform skills（PATCH；会触达线上）

脚本只发送 `PATCH /api/v1/skills/{id}` `{"body":"<repo body>"}`（body 不含 H1，和 Hub 现有 body 一致；不改 name/enabled/defaultSelected）。由平台自己的 `createdByKind=platform` 更新路径自动发布：**只热更 idle 的选中 agent；running/starting/stalled 记 `deferred` 不打断**。

```bash
# 2a. 先看计划（不发送任何写请求）
go run ./scripts/livecheck sync-skills

# 2b. 显式确认后执行（lead-only；会 PATCH 每个 drifted skill）
go run ./scripts/livecheck sync-skills --apply
```

预期输出：每个 drift 一行 `PLAN PATCH /api/v1/skills/<id> ...` → `PATCHED <id> body_sha256=<sha> updated_at=...` → `RESULT: OK — all selected skill bodies now match the repo`。
若某 skill 报 `live skill missing`，脚本不会创建它（PATCH 不能新建）：按 `docs/collaboration.md` §4 的 platform skill 创建/发布流程人工处理后在重跑。
可选 `--skill id1,id2` 限制范围；默认全部 repo 内置 skill。

**验收审计（必须核对）**——每个有效 PATCH 应写一条 `skill.publish` 审计（基线 0；本轮应有 N 条，N = 本次 drifted skill 数）：

```bash
ssh cloud "sqlite3 'file:/var/lib/agent-groups/hub.db?mode=ro' \"SELECT id,created_at,action,target,substr(detail,1,500) FROM audit_log WHERE action IN ('skill.publish','skill.update') ORDER BY id DESC LIMIT 20;\""
```

`skill.publish` detail 应含 `skillId` / `changed`（含 `body`）/ `eligibleAgents` / `hotReloaded` / `deferred` / `skippedArchived` / `failed` / `warnings`；`deferred` 是安全预期（不打断 running）；若某 idle 选中 agent 失败会记 `failed`/`warnings` 但不回滚保存。

## 3. 同步项目知识 Playbook（lead 的 `kb_write`，一次）

canonical 文本 = `docs/engineering/playbook.md`（v3.1）；线上副本 = **provenance 注释 + canonical 正文**，由脚本生成，**不要手工改线上**。

```bash
go run ./scripts/livecheck playbook-payload \
  --source-commit "$(git rev-parse HEAD)" \
  --output /tmp/ag-playbook-sync.md
# stderr 打印：playbook payload: version=v3.1 source_commit=<SHA> repo_sha256=<sha256> bytes=<n> synced_at=<RFC3339>
```

然后由 lead 用 `kb_write` 写入（content 用上面的 `/tmp/ag-playbook-sync.md` 全文；建议先读回确认）：

```json
{"projectId":"proj_20261217T130611_7d231ba0","path":"playbook.md","content":"<contents of /tmp/ag-playbook-sync.md>","mode":"overwrite"}
```

- `projectId` 是 Agent Groups 项目 id（`proj_20261217T130611_7d231ba0`；也可用 `--project-id` 覆盖，`check` 会自动选唯一 active 项目）。
- payload 顶部：
  `<!-- agent-groups:playbook-source` / `source_path: docs/engineering/playbook.md` / `source_commit: <SHA>` / `source_sha256: <sha256 of repo file bytes>` / `playbook_version: v3.1` / `synced_at: <RFC3339>` / `-->`，其余是 canonical 正文（一致）。
- `kb_write` 成功后 `kb.write` 审计 + 自动 git 语义照旧。

## 4. 最终只读校验（必须全绿）

```bash
go run ./scripts/livecheck check
echo "exit=$?"      # 必须为 0，最后一行 RESULT: OK
```

再看 prompt-v8 可观测性（用 `AG_BOSS_TOKEN` 调 `GET /api/v1/agents/{id}/prompt-preview`；或前端 Prompt Preview）：

- `promptVersion == "prompt-v8"`；`collaborationWorkflow` 含 `for leaders and niuma alike`、`own-words restatement`、`purely informational or unrelated messages`、`working/thinking indicator`、`task-by-task status`、`acceptance Rollup`；
- 选中 `managing-up` 的 leader 的 `text` 含 `Reply first, then work`（判断 leader/niuma 同样适用）、`decision-first`、`in-your-own-words` 原文与 `working/thinking indicator`；
- 旧 session 重载后生效：固定层是二进制内嵌，deploy 后新 start/restart 的 agent 用 prompt-v8；技能更新按 §2 的 idle 热更/deferred 语义。

如需回滚：skill body 可从上一版备份 DB 或 git 历史取回再 PATCH；Playbook 用上一版 knowledge 文件覆盖（`kb_write` overwrite）。优先保留备份 `hub-pre-p1-*.db`。

## 5. 常见 drift 的处理

| drift 行 | 处理 |
|---|---|
| `SKILL x DRIFT body differs` | `sync-skills` dry-run 后 `--apply` → §2 审计 |
| `SKILL x DRIFT live skill missing` | 需按 platform skill 创建流程新建；PATCH 无法创建（脚本会拒绝 apply） |
| `PLAYBOOK DRIFT ... provenance=false` | §3 payload + `kb_write`（旧版无 provenance 正常） |
| `PLAYBOOK DRIFT ... source_sha256 does not match` | repo Playbook 改过但线上还是旧 hash：重跑 §3 |
| `ANCHOR ... prompt ... got=prompt-v7 want=prompt-v8` | 未部署新 Hub 或 docs 未更新；先 deploy / 修 docs |
| `ANCHOR ... release ... got=vX want=vY` | docs 的“当前生产”锚点落后于 live `/api/v1/health`；按 lead 的发布版本对 README / guide/deploy / guide/boss-usage 更新（operator 先核对） |
