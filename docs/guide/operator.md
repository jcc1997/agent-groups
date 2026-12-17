# 安装与运维（Operator Guide）

> 面向：把 Agent Groups 跑起来、升级、排障的人。产品使用见 [`boss-usage.md`](boss-usage.md)。

## 1. 安装形态（当前）

当前版本**从源码构建**（安装脚本 / 签名 / 公证 / 自动更新按 D5/D6 延后到对外发布前）：

```bash
# 依赖：Go 1.27+、Node 24 + pnpm、git
make build          # 构建前端 → 内嵌进 Go 二进制 → bin/agent-groups
make test           # 单元测试
```

产物是单文件 `bin/agent-groups`：包含 hub、内嵌 Web UI、DSH 插件的管理逻辑；运行时进程为 **hub 进程 + ag-node 执行节点进程 + agent 进程**（dsh / codex / claude / pi / opencode 本体由节点上的 runtime 拉起）。hub 是控制面；单机安装时 hub 会自动拉起本机节点（`agent-groups node run`），agent 仍由节点执行。

> 不要用裸 `go build`：前端没有内嵌时 hub 仍能启动，但 `GET /` 返回 503 `WEB_NOT_BUILT`。

## 2. 运行与停止

```bash
# 前台（推荐先用这种）
./bin/agent-groups --data-dir ./data

# 后台（hub 日志输出到 stderr，重定向保存）
nohup ./bin/agent-groups --data-dir ./data >> ./data/stdout.log 2>&1 &
```

- 默认数据目录：`--data-dir` > `$AG_HOME` > `~/.agent-groups`；
- 本机自动节点使用相邻数据目录 `<data>-node`（如默认 `~/.agent-groups-node`），与 hub 数据目录分开、不进 hub 自动 git；执行节点的工作区根默认 `~/.agent-groups-workspace`（可由 `AG_NODE_WORKSPACE_ROOT` 覆盖），每个 agent 的工作目录为 `<workspaceRoot>/<agentId>`；
- 启动参数：`--host`（默认 127.0.0.1）、`--port`（默认 4517）、`--data-dir`；均为启动覆盖，不写回 `config.toml`；
- 首次启动会生成 `config.toml`、初始化 `hub.db`，并打印**一次性 boss token URL**；之后启动不再打印 token（见 §4）；
- 停止：前台 `Ctrl+C`；后台 `kill <pid>`（SIGTERM 优雅退出）。

### 2.1 开发模式（Vite HMR + 热重载）

```bash
make dev        # Vite :5180 + hub :4517（改 .go 自动重建重启）
make dev-hub    # 只起 hub（热重载），不开 Vite
```

- 实现：`scripts/dev.sh` 用 0.5s 轮询 `cmd/`、`internal/**/*.go` 的 mtime，变化后 `go build` 并重启 hub；构建失败保留旧进程；
- 开发数据目录固定 `./.dev/data`（`DEV_DATA_DIR` 可覆盖），与 `make run` 的 `./data` 隔离；
- 开发界面走 `http://127.0.0.1:5180/`（`DEV_WEB_PORT` 可覆盖），Vite 代理 `/api/v1`、`/events`；token 只在 hub 首次启动打印，浏览器 sessionStorage 丢了就重置 `.dev/data`；
- 不开 Vite、只想验证构建产物时：`./bin/agent-groups --data-dir ./.dev/data --web-dir ./web/dist`（`--web-dir` 仅开发用；默认加载编译期 `go:embed` 的 SPA，不存在时返回 503 `WEB_NOT_BUILT`）。

### 2.2 分布式执行节点（ag-node）

Hub 与执行节点可以分机部署：Node 主动出站 `wss://<hub>/api/v1/nodes/ws`，Hub 只监听 loopback、由反向代理终结 TLS；Node 无入站端口、无 node↔node 通道。部署步骤、Caddy/Nginx TLS 反代示例、`node join/run`、systemd unit 与 launchd plist、端口/目录/权限、升级/回滚、撤销（revoke）与故障排查见 **[`distributed-node.md`](distributed-node.md)**。

- 远程节点使用自己的数据目录（默认 `~/.agent-groups-node`，`AG_NODE_HOME`）与 workspace 根（`~/.agent-groups-workspace`，`AG_NODE_WORKSPACE_ROOT`），不要与 Hub 数据目录混用；节点里的 `node.json`（node token）与 `agents/<agentId>/state.json` 均为 0600，绝不进 git/日志。
- 执行节点在 Hub「设置 → 执行节点」/ `GET /api/v1/nodes` 管理（状态、capabilities、重命名、撤销）；撤销后旧 node token 立即失效（401），该节点 agent → stopped（保留 session），pending dispatching 投递失败且不再 replay。
- 单机自动节点（`<data>-node`）与独立节点使用同一二进制/数据格式，见 [`distributed-node.md`](distributed-node.md) §1。

## 3. 数据目录

```text
<data>/
├─ config.toml          # 唯一配置源（0600，进自动 git）
├─ hub.db               # SQLite（WAL；不进 git）
├─ .git/                # 文件型数据自动 commit（无 remote）
├─ hub.sock             # hub ↔ agent 运行时控制通道（DSH）
├─ agents/<agentId>.json # agent token 文件（0600，不进 git；不再是 <id>/agent.json）
├─ tmp/<agentId>/.agent-groups/tmp/  # agent 临时输出（大输出走这里；不进 git）
├─ knowledge/agents/<agentId>/       # 自由文档：agent 自身开放项/简报等（进 git）
├─ knowledge/boss/                   # 自由文档：boss 偏好等；leader+secretary 可读/写/删（M9），niuma 不可（进 git）
├─ projects/<projectId>/knowledge/   # 项目知识库 markdown（进 git）
├─ projects/<projectId>/requirements/<requirementId>/board/<pageId>.md  # 需求白板（进 git；旧 boards/ 不迁）
├─ logs/                # hub/节点日志、turn 记录等（不进 git）
└─ obs/                 # traces/metrics（不进 git）
```

以上是 hub 数据目录；agent 的实际工作目录/会话由执行节点管理（默认见上 `<workspaceRoot>/<agentId>`），节点自身数据在 `<data>-node`（`node.json` 0600、`agents/<agentId>/state.json` 0600、runtime 目录/节点日志等；远程独立节点见 [`distributed-node.md`](distributed-node.md)）。Stage 4 重构不保留旧数据：旧 `agents/<id>/`、旧 `boards/`、旧 `todos`/`boss_memories` 等不迁移。

权限：数据目录 0700；`config.toml`/DB/agent 文件 0600。**只监听 127.0.0.1**，不要直接暴露公网；确需外部访问请自行反代 + HTTPS。

## 4. Token 管理

- **boss token**：首次启动打印一次，浏览器存 sessionStorage；设置页可轮换（旧 token 立即失效，浏览器会写入新 token）；
- **agent token**：创建 leader 时自动生成，供该 agent 调 MCP；运行时由平台注入环境变量，人不需要管；
- **token 丢失**：当前版本**没有 CLI 找回/重置**（只存哈希）；如果既无法登录也不记得 token，只能重置数据目录（见 §9）。Stage 5 会补 `agent-groups token` 命令。
- token 不进日志、不写进 config.toml；自动 git 也不会提交它。

## 5. 配置（config.toml）

```toml
[server]
host = "127.0.0.1"
port = 4517

[obs]
enabled = true
log_level = "info"     # debug|info|warn|error
retention_days = 7
max_total_mb = 500

[mcp]
tool_timeout_ms = 30000

[autogit]
enabled = true
debounce_ms = 5000

[delivery]
window_ms = 1000        # 投递合并窗口
batch_limit = 20        # 单次投递信封消息上限
retry_max = 3           # 投递失败重试次数
retry_backoff_ms = 200

[tmp]
retention_days = 7      # agent tmp 输出保留
max_per_agent_mb = 200  # 单 agent tmp 上限
```

- `[server]` 修改需重启；其余多数即时生效（设置页会提示是否需要重启）；
- 设置页修改 = 整文件重写（手工注释会丢），并用 tmp+rename 原子写；
- 未知字段会忽略并打警告；解析失败启动即报错。

## 5.1 团队（niuma）与工作区

- leader 是团队负责人，可通过 UI（Leader 配置 → 团队）或 MCP 工具 `worker_spawn/list/stop/config` 管理 niuma；niuma 继承 leader 的 runtime/model/权限（可覆盖），**skills 不继承**，由 leader 在创建/配置 niuma 时从共享仓库选择，人数上限 `max_niuma`（默认 5，1–20）；
- niuma 与 leader 的沟通在每个 leader 的共享 office 房间（kind=office，多 niuma 共处；boss/secretary 不可见、不可读，只可见 niuma 状态/任务）；
- 项目仓库：项目可配置 `repo_url/default_branch`，仅作为**元数据**（Hub 不 clone、不管理 repo/worktree/项目仓库目录）；agent 的工作目录由执行节点所有（节点工作区根默认 `~/.agent-groups-workspace`，每个 agent 为 `<workspaceRoot>/<agentId>`，见 [`distributed-node.md`](distributed-node.md)）；
- **角色层与 Skills（M9 起，2026-12-17；M10 追加 `project-playbook`、prompt-v6）**：固定 L0（平台介绍 + 协作流程 + hardRules + `Terms we use` glossary **prompt-v6**（M9 通过时 prompt-v5）：Frame / Brief / Swarm / Handback / Rollup / Playbook；**prompt-v6 追加**：Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族（不是同家族；独立性优先于大小/价格；无则说明+独立证据））→ 可编辑 Persona（5 内置模板，schema v9；leader 创建时选、可另存；secretary 默认 `secretary-default`，低自主助理/文书；niuma 不继承 leader 人格）→ 当前 skills（**7 内置**：`platform-model`、`managing-up`、`team-delivery`、`task-execution`、`task-framing`、**`project-playbook`**、`review-practice`；**leader 默认 6**（除 `review-practice`）、secretary 仅 `managing-up`、niuma 无默认；M9 通过时 6 内置 / leader 默认 5；退役 **6**：`secretary-duty` / `boss-alignment` / `team-roles` / `git-workflow` / `requirement-design` / `boss-communication` 旧别名）。权限：secretary 可改/删 platform 固定外一切；leader 可改/删 leader-created；`defaultSelected` 仅 boss；niuma 不可。`knowledge/boss/` 为 leader+secretary 可读/写/删（niuma 不可）。详见 [`m9-review.md`](../stage5/m9-review.md)（M9 已通过 boss 审阅，2026-12-17；M10 进行中）与 [`glossary.md`](../stage5/glossary.md)、[`project-playbook-skill.md`](../stage5/project-playbook-skill.md)；
- **M10 状态（2026-12-17）**：首批评测已收尾（frame-v0-pilot-subq / SubQ slim：4 valid / 2 timeout；judge t3 C0 偏好、t4 P 偏好；primary Δ0）→ **`inconclusive`（provisional；one-shot adapter；不 promote/reject）**；**boss 决定不再投入 prompt/skill 深度测评，Frame v0 留档为可选方法，后续以真实使用反馈为准**（[report](../stage5/evals/frame-v0-pilot-subq/report.md)）；**OpenCode 常驻整改进行中**（[runtime 接入标准](../stage5/runtime-integration-standard.md)；spike 尚无最终结果）；**M10 收口条件 = 常驻 adapter 通过 2-turn smoke**；M10 未完成，M11–M14 未开始。

## 6. Runtime 准备

平台在 `/api/v1/meta` 与 `/setup` 页展示检测结果（PATH + 常见安装位置，缓存 30s；设置页可重新检测）。至少装一个：

| runtime | 准备 | 备注 |
|---|---|---|
| **Claude Code** | 安装 `claude` CLI，并在终端完成登录（`claude` 首次登录） | 平台按 agent 隔离工作目录；使用本机已有登录态 |
| **Codex** | 安装 `codex` CLI，`codex login` | 每 agent 独立 `CODEX_HOME`；只读复制用户 `~/.codex/config.toml`（provider 路由）+ 登录态，不写用户目录 |
| **DSH** | 安装 `dsh` CLI；创建 leader 时默认继承本机 DSH 的 model/provider 与凭据（per-agent DSH_HOME 隔离）；也可显式覆盖 model/provider，并在 hub 环境提供 provider 凭据 | hub 直连 DSH Host + Node 插件（控制面）；provider 凭据环境变量：`opencode-go → OPENCODE_GO_API_KEY`、`opencode → OPENCODE_API_KEY`、`deepseek → DEEPSEEK_API_KEY`、`openai → OPENAI_API_KEY`、`anthropic → ANTHROPIC_API_KEY` 等；provider 可在创建/配置表单（model + provider）填写或 `PATCH /api/v1/agents/{id}/config` 设置 |
| **Pi** | 安装 `pi` CLI + 提供 provider 凭据环境变量 | 当前开发机未安装/未配置，真机回合待补验收 |
| **OpenCode** | 安装 `opencode` CLI（v2，`opencode --version` 应输出 `opencode v2.x`）；**免费模型无需登录/API Key** | 每 agent 隔离 OpenCode home（`<nodeData>/agents/<id>/opencode-home`）与 `opencode/opencode.json`（0600）；默认空 model 使用免费 `opencode/deepseek-v4.1-flash-free`，model 可写 `provider/model` 或裸模型名（provider 缺省 `opencode`）；**不读取**全局 `opencode auth login` 登录态，付费 provider 凭据用 hub/node 环境变量（如 `OPENCODE_API_KEY`、`DEEPSEEK_API_KEY`、`ANTHROPIC_API_KEY`）；非交互 turn 固定 `--auto`；细节/限制见 [stage5/opencode-runtime.md](../stage5/opencode-runtime.md)；**当前仍为每 turn `opencode run` 的 one-shot 例外，M10 常驻整改进行中**（[runtime 接入标准](../stage5/runtime-integration-standard.md)） |

模型选择：创建 leader 时可填 model（留空用 runtime 默认；OpenCode 留空 = 免费默认 `opencode/deepseek-v4.1-flash-free`）；每个 runtime 自己负责模型/provider 路由。

**开发/演示**：`AG_E2E_FAKE_RUNTIME=1` 会在 `/meta` 暴露一个 `fake` runtime（进程内假 agent，走完整消息/审批/验收链路，不调模型）。

## 8. 自动 git 与数据恢复

- 自动 git 覆盖**文件型数据**：`projects/`（项目知识库 + 白板新路径 `projects/<pid>/requirements/<rid>/board/`）、`knowledge/agents/`、`knowledge/boss/`、`config.toml`；**DB / workspaces / logs / tmp / 根 `agents/`（token 文件）/ `obs/` 全部 ignore**（`.gitignore` 用 anchored `/agents/`，确保 `knowledge/agents/**` 进入 git）；旧裸 `agents/` 规则会被自动修正为 `/agents/`；
- 触发：配置保存、知识库/白板写入、需求创建/更新、验收裁决、agent 创建、迁移前 checkpoint、每日快照；防抖 5s，commit message `auto: <trigger> <summary>`；
- 查看：`git -C <data> log --oneline`；状态：设置页或 `GET /api/v1/autogit/status`；
- 恢复文件型数据：`git -C <data> checkout -- <path>`；**DB 无备份**（ADR-0010），DB 恢复只能靠重装/迁移脚本；
- 依赖本机 `git`：缺失时自动 git 只记 `lastError`，业务不受影响。

## 9. 升级 / 回滚 / 重置

- **升级**：停 hub → 替换二进制 → 启动；DB 迁移 append-only、启动时自动执行，迁移前自动 git checkpoint + `hub.db.bak`（0600、不进 git）；自动 git 每日 snapshot + `git gc --auto`；
- **回滚**：旧二进制 + 文件型数据 `git checkout`；DB `.bak` 仅用于升级失败兜底（不是备份功能）；
- **重置**（会丢数据）：停 hub → `rm -rf <data>` → 重新启动，重新走首次 token；
- **单实例**：启动时对 `<data>/.lock` 加 flock；同一数据目录第二次启动会直接报错退出（不会损坏 DB）。

## 10. 日志与排障入口

- hub 结构化日志（JSON）**同时写 `<data>/logs/hub.log`（rotating：20MB×5、7 天、总上限 500MB）和 stderr**；后台运行时 stderr 可重定向（§2）；token/密钥/正文已脱敏；
- 观测文件（B5）：`<data>/obs/traces.jsonl`（span JSONL）、`<data>/obs/metrics.jsonl`（10s 快照）、`<data>/logs/turns/<agentId>/<date>.jsonl`（回合记录，不含正文）；runtime 日志 `<data>/logs/{adapter,dsh}-<agentId>.log`（OpenCode 的适配器日志同样写 `adapter-<agentId>.log`；OpenCode 自身的 `opencode.log` 在 `<nodeData>/agents/<id>/opencode-home/.local/share/opencode/log/`）；
- `/api/v1/meta` 提供 `data_dir`、`log_dir`、`logs: {hub, turns}`、runtime 检测结果、DB schema 版本；
- 异步构建/exec 日志：`<data>/logs/{images,execs}/<id>.log`；
- 排障顺序：找 agent/房间最近 turn 记录拿 traceId → 按 traceId grep hub.log/adapter 日志 → 看 tool.call/delivery 失败码；
- 清理：启动+每小时清理 agent tmp（7 天/单 agent 200MB）与过期 logs/obs；
- Node 日志：前台 stderr；systemd 用 `journalctl -u agent-groups-node`，launchd 见 plist 的 `StandardOutPath`；部署与排障见 [`distributed-node.md`](distributed-node.md)。

排障见 [`troubleshooting.md`](troubleshooting.md)。
