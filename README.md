# Agent Groups

> 一个人管理一支 AI 团队的自托管平台。**Stage 4 已于 2026-12-17 验收关闭；Stage 5 进行中（M8 完成：OpenCode 第 5 runtime；M9 已通过 boss 审阅（2026-12-17）；M10 进行中（2026-12-17 开始；首批评测收尾 inconclusive、暂停深评；OpenCode 常驻整改进行中））**。验收记录：[`docs/stage4/acceptance.md`](docs/stage4/acceptance.md)；Stage 5 里程碑与遗留：[`docs/stage5/README.md`](docs/stage5/README.md) §0.1。v1 对外文档重建在 M11，本 README 仍是过渡版。

## 它是什么

- 你是 boss：在浏览器里给 leader 派活、看汇报、做离散决策（审批 / 验收），不需要盯着 agent 执行过程；
- 团队：Secretary（全局幕僚长）+ 多个 leader（每个带若干 niuma）+ 房间（boss room / leader room / 共享 office / 会议 / 验收）；
- **5 种 runtime**：DSH / Codex / Claude Code / Pi / **OpenCode**（自带免费模型，适合评测），按 agent 选择；
- 可单机运行，也可 Hub + Node 跨机执行；数据、日志、自动 git 默认留在本机，无云依赖、不上传。

## 环境要求

| 依赖 | 用途 | 说明 |
|---|---|---|
| Go 1.27+ | 构建 hub | `go version` |
| Node 24 + pnpm | 构建内嵌前端 | `pnpm --version`；首次构建会装依赖 |
| git | 自动 git、代码工作区 | `git --version` |
| 至少一个 runtime | 真实 agent 回合 | DSH / Codex / Claude Code / Pi / OpenCode 按官方方式安装并登录/配置（OpenCode 免费模型免登录，见 [`opencode-runtime.md`](docs/stage5/opencode-runtime.md)） |

## 快速开始

```bash
make build                         # 构建前端 + Go，产出 bin/agent-groups
./bin/agent-groups --data-dir ./data
# 输出示例：
#   agent-groups 0.1.0-dev listening at http://127.0.0.1:4517
#   open: http://127.0.0.1:4517/?token=agb_xxx   ← 只显示一次，请保存
```

1. 浏览器打开打印的 URL（token 会存入浏览器 sessionStorage，URL 自动清掉）；
2. `/setup` 选 runtime、填名字、创建 leader（会自动启动）；
3. 进入直聊发消息，leader 回复通过 SSE 实时出现；
4. 审批 / 知会以卡片出现在直聊；验收在验收房间；项目 / 知识库 / 白板 / 会议在左侧导航；
5. `/settings` 可看 runtime 状态、数据目录/日志路径、日志级别、自动 git、轮换 token。

停止：`Ctrl+C`。数据在 `--data-dir` 指定的目录（不传时默认 `$AG_HOME` 或 `~/.agent-groups`）。

**没有可用 runtime 时（演示/开发）**：

```bash
AG_E2E_FAKE_RUNTIME=1 AG_FAKE_DOCKER=1 ./bin/agent-groups --data-dir ./data
```

`fake` 是一个进程内假 agent，会正常收发消息、走审批/验收链路，但不会真的调用模型。

## 常用命令

```bash
make build      # 构建（前端 + Go 单二进制）
make test       # 单元测试（go test ./...）
make web        # 只构建前端并复制进内嵌目录
make run        # 构建后以 ./data 启动
./bin/agent-groups version
./bin/agent-groups hub --data-dir <dir> --host 127.0.0.1 --port 4517   # hub 为默认子命令

# 端到端测试（先 make build）
cd test/e2e && E2E_HUB_PORT=45990 npx playwright test
```

## 开发期（Vite HMR + 后端热重载）

```bash
make dev        # Vite :5180（前端 HMR）+ hub :4517（改 .go 自动重建重启）
make dev-hub    # 只起 hub，热重载同上；不开 Vite
```

- 浏览器开发时访问 `http://127.0.0.1:5180/`：Vite 把 `/api/v1`、`/events` 代理到 hub，前端改动即时生效（端口冲突时用 `DEV_WEB_PORT` 覆盖）；
- 后端改动（`cmd/`、`internal/**/*.go`）由 `scripts/dev.sh` 每 0.5s 轮询检测，自动 `go build` 并重启 hub；构建失败时保留上一个 hub 进程，只打印错误；
- 开发数据目录是 `./.dev/data`（已 gitignore），首次启动会打印一次性 `?token=` URL；把它换到 5180 端口（或复制 token 参数）即可登录开发界面；
- 不想开 Vite 时，可用 `--web-dir` 让 hub 从磁盘直出 SPA（默认仍用 `go:embed` 的生产产物）：

```bash
./bin/agent-groups --data-dir ./.dev/data --web-dir ./web/dist
```

## 数据与配置

- 默认数据目录：`--data-dir` > `$AG_HOME` > `~/.agent-groups`；目录 0700、配置/DB 0600；
- 数据目录关键内容：`config.toml`（唯一配置源）、`hub.db`（SQLite）、`.git`（文件型数据自动 commit）、`agents/<id>/`（agent 工作目录/会话/日志）、`projects/<id>/knowledge/`（知识库 markdown）、`boards/<requirementId>/`（白板 markdown）、`logs/`（异步构建/exec 日志）；
- `config.toml`：`[server]`（host/port）、`[obs]`（日志级别/保留）、`[mcp]`、`[autogit]`；UI 修改会整文件重写并触发自动 git；
- **无备份**（ADR-0010）：文件型数据可用 `git -C <data> checkout` 回滚；DB 不在 git 里；
- token：首次启动只显示一次；登录后可在设置页轮换。**丢失且无法登录时目前只能重置数据目录**（Stage 5 会补 token 命令）。

## 文档

- 使用手册（boss 视角）：[`docs/guide/boss-usage.md`](docs/guide/boss-usage.md)
- 安装与运维：[`docs/guide/operator.md`](docs/guide/operator.md)
- 排障：[`docs/guide/troubleshooting.md`](docs/guide/troubleshooting.md)
- 产品定义：[`docs/stage1/`](docs/stage1/README.md)；架构决策：[`docs/stage2/decisions/README.md`](docs/stage2/decisions/README.md)
- 技术方案：[`docs/stage3/`](docs/stage3/README.md)；Stage 4 交付记录：[`docs/stage4/`](docs/stage4/README.md)
- 阶段进度 / handoff：[`ROADMAP.md`](ROADMAP.md)

## 当前状态与已知限制

**Stage 4 已验收关闭（2026-12-17）；Stage 5 进行中（M8 完成；M9 已通过 boss 审阅（2026-12-17）；M10 进行中（2026-12-17 开始）；M11–M14 未开始）。**

- 已交付：M6.3b–M6.7（Node 分布式执行：sleep/wake、schema v8 seq/replay、reconcile/revoke、跨机验证）、M7 SECRETARY、CR-004 卡片即消息、Stage 1 原型前端还原；`make check` / `go test ./...` 绿、E2E 29/29、distributed F1–F11 本地/远程 ALL PASS、F12 真实 Claude smoke PASS（详见 [`docs/stage4/acceptance.md`](docs/stage4/acceptance.md)、[`docs/stage4/evidence/README.md`](docs/stage4/evidence/README.md)）；
- Stage 5 **M8 已完成（2026-12-17）**：接入 OpenCode 第 5 个 runtime（提交 `82e3ea8`；真实免费模型 smoke 2 个 PASS；最终门禁 make check / E2E 29/29 / distributed F1–F11 ALL PASS 63.0s），见 [`docs/stage5/opencode-runtime.md`](docs/stage5/opencode-runtime.md)；
- **M9 已通过 boss 审阅（2026-12-17）；M10 进行中（2026-12-17 开始）**：schema v9 `persona_templates`（5 内置人格）、固定 L0 含 `Terms we use` glossary（M9 通过时 **prompt-v5**；**当前 prompt-v6**：追加 Brief 后信任 niuma、不反复 check-in、等 Handback 再 review，以及跨模型家族 review 规范）（Frame / Brief / Swarm / Handback / Rollup / Playbook）、**当前 7 内置 skills（leader 默认 6；`project-playbook` 已落；M9 通过时 6/5）**：`managing-up` 改名、`task-framing` 替代 `requirement-design`、`project-playbook` 新增 / 默认矩阵 / 权限、`knowledge/boss/` leader+secretary 读写、Secretary 低自主定位；最终门禁 lead clean 复跑：`make check` PR gate OK、E2E **32/32 passed**（1.3m）、distributed **F1–F11 ALL PASS 65.1s**、`go test ./... -count=1` 全绿；审核包 [`docs/stage5/m9-review.md`](docs/stage5/m9-review.md)（[内置人格](docs/stage5/m9-builtin-personas.md)、[术语表](docs/stage5/glossary.md)、[managing-up](docs/stage5/managing-up-skill.md)、[task-framing](docs/stage5/task-framing-skill.md)、[候选 01](docs/stage5/prompt-skill-candidate-01.md)、[project-playbook](docs/stage5/project-playbook-skill.md)）；**M10 进行中**：`project-playbook` 已落为第 7 内置（leader 默认 6；当前 7/6）、**prompt-v6**（Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族，独立性优先于大小/价格，无则说明+独立证据）、**首批评测已收尾（SubQ slim：4 valid / 2 timeout；judge t3 C0 偏好、t4 P 偏好；primary Δ0 → `inconclusive`，provisional；one-shot adapter；不 promote/reject）**——**boss 决定暂停 prompt/skill 深度测评，Frame v0 留档为可选方法**（[report](docs/stage5/evals/frame-v0-pilot-subq/report.md)）；**OpenCode 常驻整改进行中**（[runtime 标准](docs/stage5/runtime-integration-standard.md)；spike 尚无最终结果）；M10 收口条件 = 常驻 adapter 通过 2-turn smoke；M10 未完成；**M11–M14 未开始**；M14 自举由 boss 实操，工程侧交付自举 skill（见 [`docs/stage5/README.md`](docs/stage5/README.md) §0.1）；
- 已知边界与后置（公网直连 TLS/部署硬化、远程 tmp 跨机传输、真实 runtime 覆盖、偶发 SQLite 锁等）随 Stage 4 验收接受，由 Stage 5 M8–M14 处理，见 [`docs/stage5/README.md`](docs/stage5/README.md) §0.1；
- `make build` 才会内嵌前端；token 丢失当前只能重置数据目录（Stage 5 补 CLI）；容器/镜像/exec 已移出 v1（Stage Extra）。
