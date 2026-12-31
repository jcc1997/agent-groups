# 架构依赖边界测试（G2）

本目录实现架构边界检查 **G2**：用 Go 包图（`go list -json ./...`）和非测试 Go 源码 AST，检查仓库的实际 import 边与 F10/F11 边界，违规时同时报告**文件**（可带行号）、**规则 ID** 和违规 import。

边界依据：

- [架构总览](../../docs/architecture.md)、[历史资料归档](../../docs/history.md)（架构评审初稿已移出工作树；当前执行状态见整改计划顶部）
- 分布式节点边界（§1/§5）：Hub 是控制面，不保存 agent workspace、不直接运行 agent；Node 只出站连 Hub，没有 node↔node 通道
- [分布式流程覆盖矩阵 F10/F11](../../test/distributed/README.md)：F10 Hub-only 协作与静态协议检查；F11 代码/数据目录边界

运行：

```bash
go test ./test/architecture -count=1 -v
```

当前基线（本提交实测）：分析 **40** 个生产包 = domain **8** + 控制面 **22** + 执行面 **10**；另有 2 个仓库内非 `internal/`/`cmd/` 包（`test/architecture` 自身、`scripts/livecheck`）计入 out-of-scope；F10 观察到 **16** 个帧类型常量、**1** 处 `websocket.Dial`；**7** 条例外/允许边全部在现有代码图中命中（没有陈旧条目、没有整包跳过）。

## 规则

控制面/执行面规则只分析 `go list -json ./...` 给出的**非测试** Go 文件（`GoFiles`）；测试替身、临时 DB、fake 与夹具会合法使用 OS/执行组件，因此不纳入这两类规则。`domain-isolation` 额外扫描 `internal/domain/**` 的 `TestGoFiles`/`XTestGoFiles`（纯 domain 测试同样只应依赖 domain 与标准库；当前基线全部符合）。`internal/**` 与 `cmd/**` 下的每个生产包都被归入以下三类之一，不设整包跳过：

| 分类 | 包 | 规则 |
|---|---|---|
| domain | `internal/domain/**` | `domain-isolation` |
| 执行面 | `internal/node/**`、`internal/runtime/**`（含 adapters 与 testutil） | `execution-plane-isolation`、`f10-hub-only-protocol` |
| 控制面 | 其余 `internal/**` 与 `cmd/**`：`hub`、`app`、`infra`、`platform`、`nodedist`、`protocol`、`nodewire`、`version`、`cmd/agent-groups` | `control-plane-no-exec`、`control-plane-no-execution`、`control-plane-port-symbols` |

`test/architecture` 等 `internal/`、`cmd/` 之外的包只计数、不套用生产边界；`testdata/` 下的嵌套 fixture module 不进入主模块的 `go list ./...`，由 fixture 测试单独加载。

| 规则 ID | 范围 | 禁止 / 要求 | 报告 |
|---|---|---|---|
| `domain-isolation` | `internal/domain/**` 生产与测试文件的 import | 禁止依赖任何**模块内非 domain 包**：`internal/hub`、`internal/infra`、`internal/app`、`internal/runtime/**`（含 adapters）、`internal/node`、`internal/platform` 等。只允许模块内 `internal/domain/**`（含 `domain/shared` 与 Port 定义 `domain/ports`）。 | 文件:行 + 规则 + import |
| `control-plane-no-exec` | 控制面生产文件 | 禁止 import `os/exec`；禁止直接调用 `syscall.Exec`、`syscall.ForkExec`、`syscall.StartProcess`、`os.StartProcess`。允许的进程边界只有执行面、本机 Node 启动点（见 allowlist）以及两条带理由的基础设施工具例外。 | 文件:行 + 规则 + import / 调用 |
| `control-plane-no-execution` | 控制面生产 import | 禁止依赖 `internal/node/**` 或 `internal/runtime/**`（`runtime.Port`/`AgentRuntime` 的 `app → runtime` 允许边与 `cmd/agent-groups` 的本机 Node 启动/入口文件逐条列在 allowlist）。 | 文件:行 + 规则 + import |
| `control-plane-port-symbols` | 任何 import `internal/runtime` 的控制面文件 | 只允许使用 `internal/runtime/port.go` 导出的 Port/AgentRuntime 契约符号（28 个）：`Port`、`AgentRuntime`、`AsAgentRuntime`、`ErrUnsupported`、`AgentSpec`、`Skill`、`Mode`、`ModeSteer`、`ModeFollowup`、`Event`、`EventType`、`EventReady`、`EventTurnStarted`、`EventTurnText`、`EventTurnFinished`、`EventStatus`、`EventFatal`、`DeliveryResult`、`ToolOutput`、`State`、`StateRunning`、`CodeOf`、`CodeModelUnavailable`、`CodeAuthRequired`、`CodeRuntimeNotFound`、`CodeRuntimeVersionUnsupported`、`CodeSpawnFailed`、`CodeReadyTimeout`。禁止 `runtime.NewManager`、`runtime.Manager`、dot/blank import 等执行实现。 | 文件:行 + 规则 + 违规符号 |
| `execution-plane-isolation` | `internal/node/**`、`internal/runtime/**` 的生产 import | 禁止依赖 Hub 控制面/状态：`internal/hub`、`internal/app`、`internal/infra/{sqlite,files,boards,autogit}`、`internal/infra/detect`（仅 `internal/node → detect` 为已登记例外）、除 `internal/domain/shared` 外的 Hub 业务 domain 包。共享协议/工具（`protocol`、`nodewire`、`nodedist`、`platform/dshconfig`、`version`、`domain/shared`）与执行面内部互相依赖（`node → runtime`、`runtime → adapters`）不在禁止之列。 | 文件:行 + 规则 + import |
| `f10-hub-only-protocol` | `internal/nodewire` 与 `internal/node`（两者都存在时；本仓库恒成立） | ① 所有 `Type*` 字符串常量值只能是 `node.*`（Node→Hub）或 `hub.*`（Hub→Node），且不含 `peer`/`p2p`/`node2node`/`direct`/`relay`/`forward` 语义；② `nodewire.AgentSpec`（含其嵌入的中立 DTO，如 `internal/protocol.AgentSpec`，递归检查）的字段名/JSON tag 不得携带 node/peer 地址；③ `internal/node` 非测试代码必须有且仅有 1 处 `websocket.Dial`，它位于 `internal/node/ws.go` 且 URL 来自 `nodeWSURL(cfg.HubURL)`。 | 文件:行 + 规则 |

### 与 F10/F11 的对应

- **F10（Hub-only 协作）**：`f10-hub-only-protocol` 复刻 F10 的三条静态断言（帧类型、`AgentSpec` 地址字段、单出站 `websocket.Dial` 来自 `cfg.HubURL`）；`execution-plane-isolation` 保证 Node/Runtime 不直接依赖 Hub/App 控制面代码；`control-plane-no-execution` 保证控制面不直接拉起执行面。F10 的跨节点动态证据仍由 `test/distributed` 的 F10 提供，本测试不重复启动进程。
- **F11（代码/数据边界）**：import 层保证控制面不拥有执行面（不能 import `internal/node`、runtime adapters 或 `os/exec`；workspace/进程生命周期只在 `internal/node`），执行面不依赖 Hub 状态与业务 domain。Hub 数据目录不能出现 `workspaces/`、`wt`、`repo`、嵌套 `.git` 或 agent runtime 目录的**运行期落盘断言**仍由 `test/distributed` F11 承担；本测试不读取或创建 Hub 数据目录。

## 明确允许的 Port 与本机 Node 启动点

### Port

1. **`internal/domain/ports`**：domain 层定义的持久化/基础设施 Port 契约。它属于 `internal/domain/**`，domain 包可以 import（或与 `domain/shared` 组合成纯策略）；外层 `app`/`infra` 实现或消费它。这是正常分层，不是例外。
2. **`internal/app → internal/runtime`（`G2-EX-01`）**：by design 的 `runtime.Port` / `runtime.AgentRuntime` 契约边。**只允许** `internal/app` 包 import `internal/runtime`（不能 import `internal/runtime/adapters/**`），且文件内只能引用上表 28 个 `port.go` 契约符号；`control-plane-port-symbols` 单独校验。当前 `internal/runtime` 同时放契约与执行实现，`app` 只通过 `Port` / `AgentRuntime` 接口调用；`Manager` 与 `nodeBroker` 都显式实现 `AgentRuntime`，旧 `Port` 测试 fake 由 `AsAgentRuntime` 适配层保持未知/回退语义，生产二进制中 `runtime.Manager` 由 `internal/node` 使用。这是 as-built 共享包，不在 G2 改生产代码；若未来拆出独立 `runtimeport` 包，可同步收紧此条。

### 本机 Node 启动点

- **`cmd/agent-groups/localnode.go`**：唯一获准由 Hub 自动拉起本机 Node 的生产位置。`startLocalNode` 执行 `<self> node run --data-dir <hubData>-node`（`G2-EX-02` 允许该文件的 `os/exec`；`G2-EX-03` 允许该文件的 `internal/node` import）。其他文件（例如 fixture 中的 `cmd/agent-groups/other.go`）直接 `os/exec` 或 import `internal/node` 会被 `control-plane-no-exec`/`control-plane-no-execution` 定位报错。
- **`cmd/agent-groups/node.go`**：`agent-groups node` 子命令本身是 Node 执行进程入口，不是 Hub 控制流；`G2-EX-04` 仅允许该文件 import `internal/node`（不含 `os/exec`）。

## 例外与允许边（完整 allowlist）

每条例外都有稳定 ID、规则、`From` 包、`Import`、可选的精确 `File`、理由与 owner，定义在 `checker.go` 的 `allowances`。`Check` 启动时校验必填字段/规则 ID/唯一性；仓库测试要求**每条在当前包图真实命中**，否则报 stale。新增例外必须带完整理由与 owner 并经复核，不能通过跳过包或扩大规则范围绕过。

| ID | 规则 | From → Import | 限定文件 | 理由 / 现有依据 | Owner |
|---|---|---|---|---|---|
| `G2-EX-01` | `control-plane-no-execution` | `internal/app` → `internal/runtime` | 包级（符号另限） | `runtime.Port` / `runtime.AgentRuntime` 契约边；只允许 `port.go` 导出符号，不允许执行实现/adapters；见上节 | app/runtime |
| `G2-EX-02` | `control-plane-no-exec` | `cmd/agent-groups` → `os/exec` | `cmd/agent-groups/localnode.go` | 唯一批准的本机 Node 自动启动点：`startLocalNode` 启动 `<self> node run --data-dir <hubData>-node` | cmd/agent-groups |
| `G2-EX-03` | `control-plane-no-execution` | `cmd/agent-groups` → `internal/node` | `cmd/agent-groups/localnode.go` | 同一批准启动点需要 `node.LoadConfig/SaveConfig/Config` 等本地配置 helper；执行仍在子进程 | cmd/agent-groups |
| `G2-EX-04` | `control-plane-no-execution` | `cmd/agent-groups` → `internal/node` | `cmd/agent-groups/node.go` | `node` 子命令是执行进程入口本身，不属于 Hub 控制面 | cmd/agent-groups |
| `G2-EX-05` | `control-plane-no-exec` | `internal/infra/autogit` → `os/exec` | `internal/infra/autogit/autogit.go` | 只为本地文件型数据自动提交调用 `git`（ADR-0010），不启动 agent/runtime 进程 | infra/autogit |
| `G2-EX-06` | `control-plane-no-exec` | `internal/infra/detect` → `os/exec` | `internal/infra/detect/detect.go` | `/api/v1/meta` 能力探测用只读 `<runtime> --version`，不是启动 agent runtime | infra/detect |
| `G2-EX-07` | `execution-plane-isolation` | `internal/node` → `internal/infra/detect` | 包级 | Node 通过共享 detect 能力探测并上报 `node.hello` capabilities；不依赖 Hub 状态/持久化/workspace | infra/detect（node 消费方） |

这些是现存代码的窄例外，不是新架构决定：控制面 `hub`/`app`/`infra` 没有“整包 os/exec 允许”之类豁免；每条例外仅覆盖其上表范围。`internal/runtime/**`、`internal/node/**` 内部允许 `os/exec` 与互相 import（执行面职责），不当作例外。

## Fixture 自测

`testdata/fixtures/<name>/` 是独立 Go module（无第三方依赖、离线 `go list`），测试只读加载，不写仓库：

| Fixture | 预期 | 覆盖点 |
|---|---|---|
| `legal` | 0 违规，7 条例外全部命中 | 合法 domain→domain/ports（含纯 domain 测试）、app→runtime Port、全部批准本地启动/基础设施/探测例外、合法 nodewire + 单 dial |
| `bad-domain-import` | 恰好 5 条 `domain-isolation`（`internal/domain/work/bad.go` → hub / app / infra/sqlite / runtime/adapters；`bad_test.go` → infra/sqlite） | 反向依赖 domain→hub/infra/app/runtime adapters，且 domain 测试也被检查 |
| `bad-control-plane-call` | 恰好 8 条：`internal/app/bad.go` → os/exec + internal/node + runtime/adapters；`internal/app/bad_port.go` 违规 runtime 符号；`internal/hub/bad.go` → os/exec + internal/node；`cmd/agent-groups/other.go`（未批准启动点）→ os/exec + internal/node | 直接 os/exec、执行面入口、Port 符号越界、非批准启动点 |
| `bad-f10-boundary` | 恰好 6 条：nodewire 的 peer 帧类型 + AgentSpec peerUrl + 嵌入的 `internal/protocol.AgentSpec` peerUrl（`f10-hub-only-protocol`）；node 两处 `websocket.Dial`（ws.go、extra.go）；`internal/node` → `internal/hub`（`execution-plane-isolation`） | F10 协议静态边界（含嵌入 DTO 递归检查）+ Node 不依赖 Hub |
| `bad-f11-execution-plane` | 恰好 4 条 `execution-plane-isolation`：`internal/node/node.go` → app / domain/work / hub / infra/sqlite | F11 执行面不引用 Hub 控制面/状态/业务 domain |

每条违规的 `Violation.String()` 形如 `internal/node/extra.go:5: rule f10-hub-only-protocol: ...`，即同时含文件与规则；自测断言每个违规都有非空文件与规则，并验证 fixture 内容哈希在 `Check` 前后不变（只读）。

## 维护与扩展

- 新增合法边界（Port、启动点、工具例外）时，在 `checker.go` 的 `allowances` 加一条**最小范围**记录（优先精确 `File`），写清 `Reason`/`Owner`，更新本 README 与 fixture/期望计数；评审应确认不是把整包或整个层加入允许。
- 新增 `runtime.Port` / `runtime.AgentRuntime` 契约符号时，显式更新 `allowedRuntimePortSymbols`（定义在 `checker.go` 顶部，来源 `internal/runtime/port.go`）并评审；这样 `internal/app` 不会意外使用 `runtime.Manager` 等执行实现。
- 包移动/重命名会让 allowlist stale，`TestRepositoryBoundaries` 报错提示更新；这是有意的。
- 运行环境：`checker` 以 `GOWORK=off`、`GOTOOLCHAIN=local`、`GOPROXY=off`、`GOSUMDB=off`、`GOFLAGS=`、`go list -mod=readonly` 只读运行，需要本机有与 `go.mod` 兼容的 Go（当前 1.27+）。
- **Workflow 静态检查（ENG-01 / ENG-02）**：`workflows_test.go` 用 `gopkg.in/yaml.v3` 解析 `.github/workflows/*.yml`（及 `.yaml`）的每个 `run:` 标量，禁止其中出现任何 `${{ ... }}` 表达式，避免 `github.*` / `inputs.*` / `steps.*` 等值在 shell 看到脚本前被展开造成命令注入；需要传入脚本的值必须写在步骤 `env:` 中，在 shell 里加引号并校验后再使用。`TestFindRunInterpolationsDetectsBadWorkflow` 用坏样例自测扫描器；`go test ./test/architecture` 与 `make check` / `make test-contract` 都会运行。
- **CI/发布门禁结构（ENG-02，`ci_gates_test.go`）**：按解析后的 YAML 结构断言 `.github/workflows/ci.yml` 存在并在 `pull_request`（`pr-gate`：安装 sqlite3 后跑 `make check` + `make test-contract`，即 `go test ./test/architecture -count=1` 与 R1 runtime conformance）和手动 `workflow_dispatch`（`main-verify`：完整 `make verify`，含 `umask 022` 与 e2e 所需的 sqlite3 / `npm ci` / Playwright Chromium 环境；#104 起不再 `push` 到 main 自动触发）运行，权限只读且不引用 secrets。`.github/workflows/release.yml` 的 `deploy` 必须（直接或传递）依赖 `ancestry`、`verify`、`build`：`ancestry` 检出完整历史并断言 `github.sha` 是 `origin/main` 的祖先（SHA 经 `env:` 传入）；`verify` 在同一 SHA 跑完整 `make verify`；`build` 上传含 `bin/agent-groups` 的 artifact；`deploy` 声明 `environment: production`、下载同名 artifact、校验 `sha256sum -c` 与 `release-sha.txt == github.sha`、不重新 build、SSH secrets 仅出现在 deploy job；所有 job 固定 `ref: ${{ github.sha }}` 且设置 `timeout-minutes`。这些断言防止门禁被悄悄移除；远端 required checks / `production` environment 审批仍需仓库管理员在 GitHub 配置（见 [ci.md](../../docs/engineering/ci.md)）。
- **Makefile 门禁覆盖（ENG-12，`makefile_gates_test.go`）**：断言 `make check` 依赖 `test-architecture`（`go test ./test/architecture -count=1`）、`test-helpers`（bootstrap-watch / check-job / deploy-backup / dev-watch / dev-task-scripts / trials 自测，且带读取 `.nvmrc` 的 Node 版本预检）与 `test-preview`；`fmt-check` 通过 `git ls-files` 检查全仓 Go 文件；`test-race` 包含 `internal/app`、`internal/hub`、`internal/infra/sqlite` 与 node/runtime。防止门禁覆盖被悄悄缩窄。
- 检查是静态/import 级：不做运行时数据目录断言（仍由 distributed F11 负责），不做类型检查；`go list ./...` 忽略嵌套 module 与 `testdata`，所以 fixture module 由自测显式加载。`f10-hub-only-protocol` 仅在 `internal/nodewire` 与 `internal/node` 同时存在时运行；仓库测试另断言当前观察到 16 个帧类型和 1 个 dial，缺包会让统计为 0 并使测试失败，避免静默跳过。
