# ADR-0001：hub 运行时选型（Node vs Go）

- 日期：2026-12-04 · 状态：**已定（boss，2026-12-07）：采用 Go**
- 生效条件：S2 用真实 DSH 跑通 Go hub 的 adapter 链路。2026-12-07 状态：已用 **`dsh headless`** 路径跑通（Go hub + 真实 DSH 回合）；Host 插件路径（steer/approval）当时尚未在 Go hub 接，列为 Stage 3 第一项，不触发重议；**2026-12-09 更新：Go hub 已接 DSH Host 插件路径（`plugins/dsh` + HTTP MCP，M1 真机验证通过）**
- S1 证据：[`docs/stage2/spikes/S1-packaging-memory.md`](../spikes/S1-packaging-memory.md)
- 决策人：boss（**最终决策必须由 boss 给出；spike 只提供证据，不自动选择方案**）
- 硬约束：单二进制、不预装 Node、macOS + Linux 首发、开源自托管（`docs/stage1/02-product-form.md`）
- 决策依据：S1 实测（`../spikes/S1-packaging-memory.md`）——两边都能单二进制跑通；Go 运行内存低 ~29–41MB、体积约为 Node 的 1/12、启动更快；boss 判断性能优势明显
- 已排除：Rust（收益不确定、成本最高）；桌面壳已由产品定案不做（`ADR-0006`）

## 1. 方案一：继续用 Node/TypeScript

**做法**：hub 用 Node 24 + TypeScript，通过 Node SEA（Single Executable Application）打成单二进制。

**整体形态**：

- **hub**：SEA 单二进制（node 运行时 + JS + web dist 资源）；
- **前端**：Vue 构建产物嵌入 SEA，由 hub 静态服务；
- **DSH 插件**：Node/JS Host-only 插件，独立版本，hub 启动时安装 / 更新到 agent 的 DSH profile；
- **其他 runtime**：独立 adapter（Codex app-server / Pi rpc），Node 实现；
- **升级**：替换二进制 + DB 迁移 + 插件版本检查 / 重装；
- **进程**：hub 常驻 + 每 agent 一个 DSH Host 子进程。

**好处**：

- 与 DSH 插件、前端同语言，联调成本低；
- 可参考 MVP 已验证实现，迭代快；
- 生态成熟。

**问题**：

1. 单二进制完全依赖 SEA，而 SEA 官方仍标实验性（active development）；
2. 体积大：node 运行时本身 100MB 量级，产物预计 100–150MB；
3. 打包细节要逐个验：静态资源必须显式嵌入、`node:sqlite` 在 SEA 里能否用、spawn `dsh`、unix socket、SSE；
4. macOS 注入资源会破坏签名，必须重新签名，公证多一步；
5. 不能交叉编译，macOS / Linux 各打一次；
6. `node:sqlite` 是实验性 API，升级 Node 要回归；
7. **运行内存**：Node/V8 基线高（需实测），hub 常驻内存可能明显高于 Go；
8. 进程管理 / 守护 / 信号处理可行，但不如 Go 直接。

**容易误判的点**：产品代码本来就要重写（MVP 代码冻结、不作产品基础），所以 Node 的优势**不是“省掉重写”**，而是同语言、可参考已验证实现、迭代快。

## 2. 方案二：改用 Go

**做法**：hub + 领域模块用 Go 重写，DSH Host 插件保持 Node/JS。

**整体形态**：

- **hub**：Go 静态单二进制（`go:embed` web dist）；
- **前端**：同一份 Vue 构建产物嵌入二进制；
- **DSH 插件**：不变，仍是 Node/JS Host-only 插件；
- **其他 runtime**：adapter（Go 侧做进程管理，驱动 Codex / Pi 原生协议）；
- **升级**：替换二进制 + DB 迁移 + 插件版本检查 / 重装（交叉编译更简单）；
- **进程**：hub 常驻 + 每 agent 一个 DSH Host 子进程。

**能解决什么**：

1. 真单二进制：静态链接、无运行时依赖，体积约 20–40MB，启动快；
2. **运行内存低（需实测对比）**——单机常驻 + 多 agent 场景下直接影响可承载的 agent 数；
3. 交叉编译容易：macOS arm64 / Linux x64 一条命令出包；
4. 进程管理、并发、信号、守护是 Go 强项；
5. 服务器模式 / 容器部署更轻；
6. 签名 / 公证流程更直接（少“注入后重签”一步，但仍需要签名）。

**代价**：

1. 产品代码同样要重写；Go 侧从零开始（语言生态、测试、迁移框架都要重建）；
2. DSH 插件仍是 Node/JS（DSH 要求），系统变成 Go hub + JS 插件双语言；
3. SQLite 驱动换 Go 生态（pure-Go 或 cgo），WAL / 迁移机制需要重做验证；
4. 项目里没有 Go 资产，产出速度和可维护性要重新评估。

## 3. 整体架构形态对比（不只是语言）

| 维度 | 方案 A：Node | 方案 B：Go |
|---|---|---|
| hub 产物 | SEA 单二进制（~100–150MB） | 静态单二进制（~20–40MB） |
| hub 运行内存 | 待实测（V8 基线高） | 待实测（预期低） |
| 前端形态 | web dist 嵌入 SEA assets | web dist `go:embed` |
| DSH 插件 | Node/JS Host-only 插件，独立版本，hub 自动安装 / 更新 | 同左（不变） |
| 其他 runtime | Node adapter（Codex app-server / Pi rpc） | Go adapter，驱动同一批原生协议 |
| 升级 | 替换二进制 + DB 迁移 + 插件版本检查 / 重装 | 同左，交叉编译更简单 |
| 进程模型 | hub + 每 agent 一个 DSH Host 子进程 | 同左 |
| 签名 | SEA 注入后重签 + 公证 | 普通签名 + 公证 |
| 数据 | `~/.agent-groups` + SQLite | 同左 |

**DSH 插件是否应该外部化**：不能完全外部化。steer 只能从 DSH Host 内的插件调用 `agent.steer()`（ACP 无 steer；SDK prompt 是 followup；DSH 网关已否决）。可做的是“薄化 + 独立版本 + 协议协商 + hub 自动安装 / 升级”，业务逻辑（房间 / 工具 / 审批路由）留在 hub。**两种方案下插件形态相同**，所以它不决定 hub 语言，但决定升级设计。

**前端形态**：两种方案都建议把 web dist 嵌入 hub 二进制，升级时前端与 hub 原子一致；不采用 MVP 的磁盘 `web/dist`。

**升级**：替换 hub 二进制 + DB 迁移 + 插件版本检查；失败回滚旧二进制 + 旧 DB。插件与 hub 握手带协议版本，不兼容给结构化错误。

## 4. 尚不明确 / 需要 spike（S1）

**重点：Node vs Go 的运行内存对比（boss 明确关注）**

- hub 进程 RSS：空载 / 1 agent / 3 agents / 10 SSE 连接 / 1000 条消息后 / 峰值；
- 同时记录：体积、启动时间、空闲 CPU；
- 两者都用“最小可运行 hub 基线”（HTTP + SSE + SQLite + unix socket + 静态资源 + spawn DSH），同一批场景测。

**其他不确定**：

1. Node SEA 能否产出可运行单文件（assets / `node:sqlite` / spawn / socket / SSE）；
2. macOS 注入后重签名是否可行（无 Developer ID 账号时先验 ad-hoc）；
3. 前端嵌入形态（SEA assets / `go:embed`）验证；
4. DSH 插件独立版本化 + hub 自动安装 / 更新验证；
5. Go 最小 hub 的工程量（同时作为迁 Go 的成本证据）。

不在本 spike 范围：正式签名 / 公证账号、CI 发布流水线、跨平台安装包（随 `ADR-0007`）。

## 5. 决策材料与规则（决策已作出，见第 6 节）

- spike 只产出数据与结论，**不自动选择方案**；
- 你会拿到：运行内存对比表、体积 / 启动数据、关键链路通过情况、插件 / 前端 / 升级形态验证；
- **最终由你决定用 Node 还是 Go**；即使 Node 不达标，是否迁 Go 也由你决定，我不自行切换；
- 建议比较优先级：运行内存 > 单二进制可行性 > 升级 / 插件形态复杂度 > 体积 / 启动 > 签名成本。

## 6. 决策

- **决策：hub + 领域模块改用 Go 重写**（boss，2026-12-07）。
- 依据：S1 实测（[`S1-packaging-memory.md`](../spikes/S1-packaging-memory.md)）：Node / Go 都能产出单二进制并在 macOS + Linux 跑通；Go 运行内存低约 29–41MB、体积约 1/12、启动更快。
- 生效条件：S2 用真实 DSH 插件跑通 Go hub 的 adapter 链路（hello / ready / deliver steer+followup / tool_call / 事件 / resume / 重连）。若 S2 跑不通，回到本 ADR 重议。
- 后果：
  1. hub + 领域模块 + 工具面用 Go 重写；Go 资产从零建（测试 / 迁移 / 发布）。
  2. DSH Host 插件保持 Node/JS（steer 只能在插件内调用）；unix socket JSONL 协议保留。
  3. SQLite 用 Go 驱动；S1 已验证 `modernc.org/sqlite`（CGO_ENABLED=0）可跑，生产选型 Stage 3 定（pure-Go vs cgo）。
  4. 前端 web dist 用 `go:embed` 嵌入二进制；升级按 ADR-0007 / 插件形态走。
  5. 其他 runtime（Codex / Pi）的 adapter 也在 Go 侧，驱动各自原生协议。
