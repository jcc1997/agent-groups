# Agent Groups Roadmap

- 状态：执行中 · 逐 stage 推进
- 更新：2026-12-07
- 原则：MVP 只产出认知，不产出产品；每个 stage 完成并经确认后才进入下一个。

## 总览

| Stage | 内容 | 状态 | 目录 |
|---|---|---|---|
| 0 | MVP 收口 | ✅ 已完成（2026-11-27） | `mvp/`（冻结） |
| 1 | 产品定义 | ✅ 已完成（2026-12-04，boss 验收） | `docs/stage1/` |
| 2 | 架构与选型 | ✅ 已完成（2026-12-07，ADR 全部定稿） | `docs/stage2/` |
| 3 | 技术方案与工程架构设计 | ✅ 已完成（2026-12-09，boss 确认 D7） | `docs/stage3/` |
| 4 | 按里程碑重建 | 🔧 **整改完成（2026-12-10）+ Skills v2 + agent slug 命名（2026-12-12），待 boss review**：review 缺项已按 gap register 补齐；E2E 20 用例绿 + Claude/Codex/Docker 真机 PASS；DSH/Pi 凭据外部阻塞 | 代码仓库根目录（`cmd/` `internal/` `web/` …） |
| 5 | 真实使用与发布 | 未开始 | — |

## 当前 Handoff（Stage 4 → Stage 5）

### 你在哪

- Stage 1 已验收，Vue 原型冻结，不再改交互；
- **Stage 2 已完成（2026-12-07）**：ADR-0001–0010 全部定稿并经 boss 确认；S1（单二进制/内存）、S2（4 runtime adapter 真机矩阵）证据在 `docs/stage2/spikes/`；
- **Stage 3 已完成（2026-12-09）**：D1–D7 全部确认（架构 / runtime / 工具面 / 存储 / 观测 / 测试 / 汇总评审）。
- **Stage 4 整改完成（2026-12-10），2026-12-12 追加 Skills v2 + agent slug 命名，待 boss review**：按 [`docs/stage4/remediation/gap-register.md`](docs/stage4/remediation/gap-register.md) 补齐 D1–D6 缺项（团队/workspace/工具面/硬化/观测/测试门禁）；Skills v2 落地（DB v4 仓库 + HTTP/MCP + 选择/热更 + 前端）；agent id 改为 slug（`brave-otter`）+ 展示名（`Brave Otter`）；E2E 20 用例绿 + Claude/Codex/Docker 真机 PASS；review 材料已更新（`docs/stage4/review/`）。外部阻塞：DSH provider 凭据、Pi CLI/凭据；远端 CI 未接入（本地 `make check`/`make e2e`）。

### 先读什么

1. 本文件；
2. 使用与运维：[`docs/guide/operator.md`](docs/guide/operator.md)、[`docs/guide/boss-usage.md`](docs/guide/boss-usage.md)、[`docs/guide/troubleshooting.md`](docs/guide/troubleshooting.md)；
3. [`docs/stage3/README.md`](docs/stage3/README.md)（设计 D1–D7）；
4. [`docs/stage2/decisions/README.md`](docs/stage2/decisions/README.md)（已定 ADR）；
5. 需要 MVP 证据时读 [`mvp/README.md`](mvp/README.md) 和 [`mvp/docs/mvp-final/decisions/MVP-BASELINE.md`](mvp/docs/mvp-final/decisions/MVP-BASELINE.md)。

- **代码 review 材料（2026-12-10）**：`docs/stage4/review/` 23 篇（结构/架构/构建/共享底座 + 9 domain + 8 flow + 文档与测试），对应提交 `beedc49`；包含设计 vs 实现偏差与全部已知问题。

### 下一步（Stage 5）

- Stage 4 已完成（M0–M5，2026-12-09）：`docs/stage4/README.md`；`make build` 产出单二进制，运行后浏览器访问即可使用（fake runtime 可跑通全流程）。
- Stage 5：真实使用与发布——用真实 runtime/模型跑真实工作；补 Pi 真机凭据 smoke；对外前补签名/公证/分发渠道/升级演练/nightly（D5/D6 延后清单）；
- 完成标准：PR 单元测试绿 + main E2E E1–E10 全绿 = ready to use；4 runtime 真机 smoke 里程碑手工跑；
- 设计依据：[`docs/stage3/README.md`](docs/stage3/README.md)（D1–D7 已确认）+ [`docs/stage2/decisions/README.md`](docs/stage2/decisions/README.md)（ADR-0001–0010 已定）。

### 决策日志（Stage 2）

- 2026-12-04：单二进制是硬条件；首版不做成本能力（ADR-0009）；10 份 ADR 收敛到评审版。
- 2026-12-04：S1 spike 完成（Node SEA vs Go 最小 hub：内存 / 体积 / 启动 / 插件形态，见 `docs/stage2/spikes/S1-packaging-memory.md`）。
- 2026-12-07：ADR-0001 定：hub 用 **Go**（生效条件：S2 用真实 DSH 跑通 adapter 链路）。
- 2026-12-07：ADR-0002 范围定：v1 支持 **DSH / Codex / Claude Code / Pi** 4 种 runtime；S2 用各自最便宜模型验证 adapter 契约。
- 2026-12-07：S2 完成：4 runtime × 最便宜模型 × 统一 adapter 契约全部真机跑通（`docs/stage2/spikes/S2-adapter-matrix.md`）；DSH 插件路径留 Stage 3 第一项；审批移出 adapter 契约，改为平台 approval MCP。
- 2026-12-07：ADR-0004 定 SQLite；ADR-0005 定本地 OTel（无云遥测；“健康摘要”一词删除，/api/health 仅存活探针，运行状态用 OTel metrics）。
- 2026-12-07：ADR-0006 不做桌面壳；ADR-0007 方案 A（单二进制+安装脚本）；ADR-0008 token-only；ADR-0010 改为自动 git 保存整个数据目录，无手动备份（取代 Stage 1 的 C1 开关/C4 backup 命令）。

### 决策日志（Stage 3）

- 2026-12-07：D1–D4 设计评审通过（D1/D2 已确认；D3/D4 按 boss review 修订）：
  - 工具面收敛：取消**通用 job 概念**（保留 sync/async 工具；async 仅 `image_build`/`container_exec`，返回领域句柄，状态用 `image_list`/`container_logs` 查）；取消 artifact 工具（大输出 = agent cwd 下 tmp 目录、runtime 原生工具读）；
  - 审批/知会合并进 `room_say` 消息卡（回归 Stage 1「审批是直聊时间线里的消息卡」；无 approvalId/status/list；裁决 = boss 的 `decision` 消息）；
  - `room_say` 支持一次多条消息 + `threadRootId`（`thread_say` 合并）；
  - 平台不提供 bash/通用文件/exec 工具；容器/镜像工具保留（其中 2 个 async）；repo 类工具（tree/log/read/search/diff/merge）全部移出 v1（agent 原生 git；boss 不看 diff）；
  - SQLite 去掉 jobs/artifacts/approvals 表（容器/镜像/exec 用领域表），待办派生自卡片消息；
  - 恢复 agent inbox：`notice_list` / `notice_read` + `notices` 表（平台→agent 跨房间通知，不占房间 seq/水位；delivery 合并推送）；`notice_to_boss` 仍并进 `room_say` 知会卡。

- 2026-12-08：**D3 通过**（工具面 51 个：sync/async、`room_say` 卡片消息、tmp 输出目录、agent inbox；无 job/artifact/repo 工具）；D4 进入评审。
- 2026-12-08：**D4 通过**（27 张普通表 + 1 个 FTS5 索引；`config.toml` 为配置唯一真源；白板/知识库内容真源在 markdown，不建 DB 索引表）。
- 2026-12-09：**D5 通过**（排障优先：trace + 结构化日志 + turn 记录 + 5 个排障计数；不做性能采集/指标平台）；D6（测试/CI/前端）设计中。
- 2026-12-09：**D6 通过**（只有单元测试 + E2E；main E2E 通过 = ready to use；前端无单测；nightly/release 延后到对外前）；D7 汇总评审材料提交。
- 2026-12-09：**D7 通过，Stage 3 完成**；boss 确认 4 项：①Stage 4 真机资源用现有 4 runtime + 最便宜模型；②v1 容器工具依赖本机 docker，缺 docker 报 `CONTAINER_UNAVAILABLE` 可接受；③E2E 绿后 boss 手工走查 M2–M5 = ready to use；④签名/分发/升级演练/nightly 延后到 Stage 5。
- 2026-12-09：**Stage 4 开始并完成 M0**：Go 工程骨架、config.toml、SQLite 27 表 + FTS5 迁移、boss/agent token 鉴权、/health、/meta、MCP endpoint 骨架；`make test` 绿。
- 2026-12-10：**Stage 4 整改完成**：gap register 全部条目落地（团队/workspace/工具面/可靠性/观测/E2E 16 用例/文档 as-built），review 材料按最终实现重出，待 boss review；DSH/Pi 真机凭据外部阻塞。
- 2026-12-10：**Stage 4 判定不通过**：review 发现 D1–D6 规格未实现（niuma/workspace/硬化/观测/工具面等）；建立 gap register，按批次整改。
- 2026-12-12：**Skills v2 + agent slug 实现**：DB v4 `skills` 仓库、boss HTTP CRUD、leader MCP 5 工具（工具面 61）、每 leader 已选独立、niuma 创建/修改选 skills 并热更、删除/停用跳过、Markdown 编辑前端；agent id 改为 slug（`brave-otter`）+ 展示名（`Brave Otter`）；E2E 扩到 20 用例，`make check` 绿。
- 2026-12-10：**代码 review 材料产出**：`docs/stage4/review/`（23 篇，对应提交 beedc49），Stage 4 待 boss review 通过。
- 2026-12-09：**进程边界修订（v0.3）**：取消 adapter 子进程/子命令，进程统一为 hub + agent 两类；driver 改为 hub 内 goroutine（D2 v0.3 §1.1.1、ADR-0003 修订）；单测/E2E E1–E10 重跑全绿。
- 2026-12-09：**M4–M5 完成 + Stage 4 完成**：项目/需求/任务/知识库/白板/容器工具与前端页面、会议、自动 git、tmp 输出策略、SPA 内嵌单二进制；E2E E1–E10 全绿 = ready to use。
- 2026-12-09：**M1–M3 完成**：agents/rooms/delivery/SSE + MCP 工具面（whoami/room_read/room_say/no_reply/notice_*/acceptance_submit/work 工具）、审批/知会/验收卡与裁决、通知 inbox、Vue 前端（setup/直聊/验收/设置）；runtime manager + DSH 控制面（真实 DSH + plugins/dsh + HTTP MCP 验证通过）+ codex/claude/pi adapter；E2E E1/E2/E4/E5 绿。

### 不要做什么

- 不要继续扩 Stage 1 原型；
- 不要把 MVP 代码当产品底座；
- 不要把已经否决的 DSH Web 网关重新引入；
- 不要在 ADR 未定前写生产代码。

## 目录

```text
ROADMAP.md
mvp/                  冻结的 MVP 代码、文档、证据
docs/stage1/          Stage 1 产品定义、Vue 原型、交互规范
docs/stage2/          Stage 2 计划、当前 ADR
docs/stage3/          Stage 3 工程底座计划
```

## 历史

- Stage 0 结论：`mvp/docs/mvp-final/`
- Stage 1 验收：`docs/stage1/acceptance.md`
- Stage 2 计划：`docs/stage2/plan.md`
