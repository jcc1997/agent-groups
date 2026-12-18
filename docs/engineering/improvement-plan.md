# 持续迭代整改计划与任务清单

2026-12-18 · 基线 `251c1c3` · [评审结论与代码证据](architecture-review.md) · [仓库约定](../../AGENTS.md)

**2026-12-18 初稿；执行状态见下方更新块（初稿“16 项均未派发”已过期）。** 我负责整合、合并顺序和工程验收。表内负责人是建议的唯一写入角色，认领时换成具体执行人。可见 UI 变化及产品行为变化由 Boss 验收。此计划不改变 M14 的启动条件，也不授权发布、跨机操作或使用付费模型。

> **执行状态更新（2026-12-18 17:35，main 含 `0f3a14c` + 后续文档提交）**
>
> - **已合入 main**（独立复核通过或有 follow-ups 记录，PR 均 closed/merged）：**W1**（#2）、**G2**（#4）、**A1**（#5）、**E1**（#7）、**N1**（#8）、**R1**（#9）；另完成计划外基础修复 **SQLite 517**（#6）与 **node-local tool output / retention / OpenCode ask 守卫**（#1），以及 delivery auto-drain、node keep-awake、tool-output 初版。
> - **尚未开工/待做**：**G1、G3、W2、W3、R2、R3、R4、A2、N2、N3**；仓库当前仍只有 `release.yml`，没有 PR/main CI（G1），`make check` 也尚未接入 `pnpm test:unit`（G3）。项目级 skill（Playbook/自举/开发-测试流程）也仍未落地。
> - **复核 follow-ups / 负责人裁决**（不作“已完全达标”宣称；详见 [self-bootstrap-case.md §7](self-bootstrap-case.md)）：W1（G3 接线、test/config 进 typecheck）；G2（F10 dial 目标绑定、execution-plane 白名单两项假阴性）；A1（F1 ownerless 不认领 owner 的产品决策）；E1（teardown/exit 路径 ownership 校验、预启动临时目录清理、09 共享 token 状态）；N1（O1 负责人裁决：接受 wire at-least-once + Node 持久化 Seq 去重，不宣称“落盘后绝不重发 wire”；O2/O3 后续可靠性项）；R1（stage PASS 日志门控、steer 窗口/payload、测试 seams）；SQLite（bundled SQLite 3.51.2/传递依赖升版、既有 app `-race` timing flake）；node-local（真实 Mac OpenCode `permission.asked→reply→ReadTool` 与 symlink 拒绝待真机验收、retention 仅写触发）。
> - **已验证的合并后基线**：在 `0f3a14c` 上 `make check` → PR gate OK；完整 `make e2e` → **40 passed (2.5m)**（E1 新增隔离/并发用例、E6 node-local 新契约、08 SQLite 回归均通过）。生产已部署 `v1.0.1-m14fix7`（2026-12-18），详见 [self-bootstrap-case.md](self-bootstrap-case.md)。
> - **未自动继承的后续**：GitHub 私有仓仍无可用分支保护/必需检查，合并由负责人人工把关；真实 runtime/model R4 未做；本轮执行人、证据与状态以 PR/Handback 为准。

## 一、今天如何开工

优先把现有测试变成合并反馈。第二步用两个独立试点验证扩展成本。分布式执行先测故障窗口再决定改动范围。假设有四个执行席位，负责人另外承担集成。席位不足时按下表从左至右取已解除依赖的任务。每项一个独立 PR，按依赖合并，无需等待全批结束。

| 调度轮次 | 席位 1 | 席位 2 | 席位 3 | 席位 4 |
|---|---|---|---|---|
| 首批，立即可做 | G1 自动回归 | W1 前端框架 | R1 Driver 契约 | A1 验收行为基线 |
| 第二批 | G2 依赖检查 | E1 浏览器隔离 | R2 注册描述 | A2 验收模块 |
| 第三批 | G3 发布前验证 | W3 房间状态 | R3 元数据 API | N1 故障窗口 |
| 第四批 | N3 协议兼容 | W2 配置复用 | R4 真实两轮入口 | N2 生命周期 |

**首批交付点**：同一提交有可重复的 Go、前端、Driver 和验收行为结果。G1 先接现有命令，W1 合并后由 G3 接入新增命令。G1 与 G3 之间的前端测试由每个相关 PR 单独附结果。首批结束即可开始低风险自举任务。

**依赖以任务表为准。** 分批仅是四席位示例。G2、E1、N1、N3 没有技术前置，空闲时可提前。N1 与 N3 共用分布式测试资源时分配独立端口与临时目录。粗估总投入 25–44 人日，不含真实账号等待、历史环境修复和外部审批。前两批结束按实测返工率重估，避免把人日直接换算为交付日期。

## 二、任务、写入边界与验收

所有路径均相对仓库根目录。新文件和新命令是交付要求。每项都需执行文末通用检查。表中列出额外的最小验证与通过条件。未列出的共享文件由负责人协调后再修改。

### G · 让失败在发布前暴露

| ID / 优先级 / 人日 | 负责人、前置 | 独占写入范围与交付 | 验收方法与反例 |
|---|---|---|---|
| G1 · P0 · 1–2 | CI 工程师 · 无 | 新增 `.github/workflows/ci.yml`、`docs/engineering/ci.md`。PR 执行 check 与核心浏览器冒烟，main 跑完整 E2E 和分布式严格模式。固定依赖，安装 Chromium、sqlite3，隔离临时数据 | 在干净环境执行下方基线命令。用临时分支的失败断言验证对应 job 变红，修复后同路径全绿。无凭据 PR 可跑，不触发部署。提供运行记录及耗时 |
| G2 · P0 · 1–2 | 架构测试工程师 · 无 | 新增 `test/architecture/*`。用 Go import 信息检查 domain 禁止依赖 hub、infra、app，限制控制面直接调用执行进程入口。沿用 F10/F11 的边界定义，明确允许的 Port 和本机 Node 启动点 | `go test ./test/architecture -count=1`。合法 fixture 通过，反向依赖和违规启动 fixture 各自被定位到文件与规则。既有例外逐条注明理由，不能整包跳过 |
| G3 · P0 · 2–3 | 集成负责人 · G1、G2、W1、R1、E1 | 独占 `Makefile`、`.github/workflows/{ci,release}.yml`、`CONTRIBUTING.md`、G1 的 ci.md。新增 test-web、test-contract、test-distributed、test-race、verify。check 包含前端测试，verify 串联完整回归。发布候选按同一 SHA 验证 | 从干净检出运行 `make check`、`make verify`。独立无部署演练中令 E2E 失败，下游发布 job 必须被阻断。恢复后检查验证 SHA 与候选一致。不得通过推送正式标签试验。另列远端 required checks 的实际配置状态 |

### W / E · 前端快速反馈与浏览器隔离

| ID / 优先级 / 人日 | 负责人、前置 | 独占写入范围与交付 | 验收方法与反例 |
|---|---|---|---|
| W1 · P0 · 1–2 | 前端测试工程师 · 无 | `web/package.json`、`web/pnpm-lock.yaml`、`web/vitest.config.ts`、`web/test/setup.ts`、`web/test/smoke/*`。引入 Vitest、Vue Test Utils、Pinia 隔离和 DOM 环境。至少一条真实 Store 用例和一条组件交互测试 | 在 web 下冻结安装后执行 `pnpm test:unit` 两次。无需 Hub、浏览器或模型凭据。两次挂载无状态泄漏，反转预期必失败，typecheck 保持通过 |
| W2 · P0 · 2–4 | 配置界面工程师 · W1、R3 | `web/src/components/{Onboarding.vue,leader/CreateLeaderDialog.vue,settings/SecretaryCreateDialog.vue,settings/SecretarySection.vue}`、新增 `web/src/components/runtime/*`、`web/test/runtime/*`。复用配置组件和默认值解析，保持各入口已有交互 | 五种 Runtime × 创建与编辑路径，覆盖空值、用户覆盖、切换后恢复、旧 Hub、节点不可用。注入第六个测试描述即可展示标准配置。执行单测和完整 E2E，附桌面及移动预览给 Boss |
| W3 · P1 · 1–2 | 房间前端工程师 · W1 | `web/test/rooms/*`、`web/src/stores/{events,rooms}.ts`、`web/src/composables/useLeaderRoom.ts`。先记录已有合并规则，再按需提取纯函数。保持事件协议不变 | `pnpm test:unit` 覆盖重复消息、分页交叠、断线重同步和切换房间后的迟到响应。对照 API 最终快照验证顺序、唯一性和房间归属。未知产品语义列为待决，不在重构中默改 |
| E1 · P1 · 2–3 | 浏览器测试工程师 · 无 | `test/e2e/{helpers.mjs,global-setup.mjs,global-teardown.mjs,playwright.config.ts}`、新增 fixtures 与测试、01/09/11 三个 Spec。复用 startIsolatedHub，隔离首次设置、重启与升级。保留其他 Spec 的默认串行路径 | 三个 Spec 分别单跑、整套跑、两个独立端口组合并发跑。验证 PID、数据目录、端口互异，失败退出后子进程清理。其余共享状态未消除前禁止全局开启 fullyParallel |

### R · 新增 Runtime 时缩小改动范围

| ID / 优先级 / 人日 | 负责人、前置 | 独占写入范围与交付 | 验收方法与反例 |
|---|---|---|---|
| R1 · P0 · 2–4 | Driver 测试工程师 · 无 | 新增 `internal/runtime/conformance*_test.go` 和 `internal/runtime/testdata/conformance/*`。从 Manager 可见行为统一断言，复用各家 Fake CLI 和 DSH 模拟控制面。保留厂商协议特有测试 | `go test ./internal/runtime -run TestRuntimeConformance -count=3 -v`。五行结果逐项列示，不能仅测 fake runtime。模拟第二轮换进程、无声降级分别应失败。缺失必测能力视为问题，交对应 Adapter 单独修复 |
| R2 · P0 · 2–3 | Runtime 核心工程师 · R1 | 新增 `internal/runtimecatalog/*` 纯数据包，修改 `internal/domain/shared/types.go`、`internal/runtime/{detect,manager}.go`、`internal/runtime/adapters/adapters.go` 及邻近测试。统一枚举、顺序、默认值与能力。工厂留在执行面，DSH 明确单列 | `go test ./internal/runtimecatalog ./internal/runtime/... ./internal/domain/... ./internal/node/...`。重复 ID、漏注册、未知值应失败。五种实现通过 R1，普通生产清单排除 fake。用测试描述验证通用枚举无需再改列表 |
| R3 · P0 · 1–2 | API 工程师 · R2 | Hub 现有 meta 处理文件及邻近测试、`web/src/api/{meta,types}.ts`、`web/test/meta/*`。扩展可选字段，分开平台支持、节点已安装与当前可用。认领时在 PR 中锁定具体 handler 路径 | 旧响应配新客户端、新响应配旧字段读取、节点能力未知、节点明确缺失均有 fixture。断言无环境变量、密钥或本机路径。执行 `go test ./internal/hub/...` 和 Web 类型检查，W1 可用后运行前端用例 |
| R4 · P1 · 2–3 | Runtime 集成工程师 · R1、R2 | `internal/runtime/{driver_integration,dsh_integration}_test.go`、新增 `internal/runtime/real_*_test.go`、`docs/runtime-integration-standard.md`。提供统一真实双轮入口和脱敏结果模板 | 默认无网络调用，显式选择某实现时缺凭据须报告 BLOCKED。经授权后按实现记录版本、两轮关联、进程或连接复用、Session、工具事件与清理。入口可合并，五种真实结果未齐时不得宣称全部验收 |

**R1 公共契约**：启动就绪 → 连续两轮 → followup → steer 或显式降级 → cancel 后再发送 → 超时与恢复 → stop 清理。分别验证事件先后、单 Agent 单 Turn、恢复能力、Prompt/MCP 注入及凭据隔离。每项注明证据来自模拟进程、协议 fixture 还是真实 CLI。R2 注册后增加测试，任何新正式 ID 缺少 R1 fixture 都要失败。

### A · 验收领域试点

| ID / 优先级 / 人日 | 负责人、前置 | 独占写入范围与交付 | 验收方法与反例 |
|---|---|---|---|
| A1 · P0 · 1–2 | 业务测试工程师 · 无 | 新增 `internal/app/acceptance_contract_test.go` 与专用测试数据。通过已有工具入口固定行为，不改生产文件。区分角色、归属、状态和持久化副作用 | `go test ./internal/app -run TestAcceptanceContract -count=3`。覆盖所属 Leader、无主需求、其他 Leader、Secretary、已关闭需求。成功检查成员、卡片、审计、事件和 Site 不变。拒绝与事务失败检查无残留写入及成功事件 |
| A2 · P0 · 2–3 | 领域工程师 · A1 | `internal/app/tools_work.go`、新增 `internal/app/acceptance_service.go`、`internal/domain/work/acceptance*.go`。纯策略处理角色、归属和终态，服务编排窄存储接口、事务与提交后发布。保持原 MCP Schema、错误码和提示 | 不改 A1 断言，重跑 A1、`go test ./internal/domain/work ./internal/app` 及 05-acceptance E2E。策略测试无需 DB 或 Hub。对比重构前后工具响应、房间成员、事件次序及回滚行为。无新增角色、迁移或流程 |

### N · 执行可靠性与兼容

| ID / 优先级 / 人日 | 负责人、前置 | 独占写入范围与交付 | 验收方法与反例 |
|---|---|---|---|
| N1 · P1 · 2–3 | 可靠性测试工程师 · 无 | 新增 `internal/node/delivery_window_test.go`、`test/distributed/delivery-windows.mjs`、`docs/engineering/delivery-semantics.md`。用测试替身和进程屏障控制故障时点，先记录当前保证 | 覆盖接收前退出、Runtime 接收后落盘前退出、落盘后 ACK 前退出。每项记录发送次数、持久化 Seq、重连 ACK 和最终状态。落盘后不得重复发送，未落盘窗口明确不确定性。无法控制的窗口标记缺口，禁止用固定 sleep 代替证据 |
| N2 · P1 · 2–4 | Node 工程师 · N1 | `internal/node/executor.go`、新增 `internal/node/lifecycle_machine*.go`。只提取显式停止、休眠、唤醒与运行中的状态转换。保留原持久化格式、锁与协议边界 | `go test -race ./internal/node -count=3`、N1 和 F1–F11。生成可复现操作序列并记录失败 seed。显式停止不自动唤醒，休眠接收新投递时复用 Session，重复 Seq 不唤醒，队列非空不休眠 |
| N3 · P1 · 1–2 | 协议工程师 · 无 | 新增 `internal/nodewire/compat_test.go`、`internal/nodewire/testdata/*`、`docs/engineering/node-compatibility.md`。冻结 v1.0.0 脱敏样本，列出 hello、delivery、ACK、snapshot 的字段兼容规则 | `go test ./internal/nodewire -count=1`。旧报文可解析、新可选字段可忽略、缺关键字段有明确处理。用历史二进制另做新 Hub/旧 Node 及反向实验。无历史二进制时只报告 fixture 覆盖，不承诺跨版本支持 |

## 三、合并与验证规则

1. 认领时记录 ID、基线 SHA、唯一执行人、写入文件和前置 PR。一个文件同一时刻一名写入者。新增共享文件需求先拆出小 PR，其他任务基于合入后的接口继续。
2. 所有改动跑 `make check`，涉及 UI 或流程再跑 `make e2e`。G3 之前前端项目在 web 目录额外执行 W1 提供的 `pnpm test:unit`。测试仅使用临时目录或仓库指定开发目录，不读写正式数据，凭据、截图中的令牌和原始日志不入库。
3. 相互独立的 PR 可任意合并。G1 → G3、R1 → R2 → R3 → W2、A1 → A2、N1 → N2 严格顺序。G3 合入后触发一次完整回归。后续 PR 更新到最新 main 再跑相关测试。发布候选重新验证准确 SHA。
4. 失败时先保留最小复现。实现改动可单独 revert，保留已合入的行为测试。涉及兼容性时先保留旧字段读取再回退消费者。上述任务不包含破坏性数据迁移。需要改变既有权限、数据格式或重放保证时另开决策项。
5. 工程验收由负责人核对同一 SHA 的证据。UI 变化附固定预览及操作路径交 Boss。测试因依赖缺失而跳过时单列原因。外部真实验证未完成的项目单独保留，不能由模拟测试代签。

### 基线命令

在仓库根目录、临时测试环境中执行。CI 应先准备 Go、Node、pnpm、Git、sqlite3 和浏览器系统依赖。以下为当前入口，新增命令见任务表。

```bash
(cd web && pnpm install --frozen-lockfile)
(cd test/e2e && npm ci && npx playwright install chromium)
make check
(cd web && pnpm test:unit)
(cd web && pnpm typecheck)
make e2e
go test ./test/architecture -count=1
go test ./internal/runtime -run TestRuntimeConformance -count=3 -v
node test/distributed/delivery-windows.mjs --bin ./bin/agent-groups --timeout 25
node test/distributed/run.mjs --strict --bin ./bin/agent-groups
go test -race ./internal/node ./internal/runtime/...
```

> 当前 `make check` = gofmt / vet / Go 全测 / web typecheck，**尚不含** `pnpm test:unit`（G3 待接）。`make e2e` 现为 40 tests（含 E1 隔离的 01/09/11）；`test/distributed/run.mjs` 与 `delivery-windows.mjs` 需先 `make build` 出同一 SHA 的 `bin/agent-groups`。未实现 G1 前，PR 没有自动 CI，需作者/复核人本地执行并记录命令与结果；发布/部署按 [Playbook](playbook.md) §7 与 Boss 授权。

### 交付报告模板

```text
ID / 执行人 / 基线 SHA / 验证 SHA / PR
结果 DONE | ISSUES | BLOCKED
改动文件及接口变化
验证命令 / 用例数 / 失败与跳过 / 耗时 / 脱敏证据链接
反例如何触发 / 实际观察
回退方法 / 未验证范围 / 需要决策的事项
验收人 / 验收结果（由验收人填写）
```

## 四、阶段退出条件

| 检查点 | 可以继续的证据 | 未达标的处置 |
|---|---|---|
| 自动回归可用 | G1–G3、W1、E1 完成。一次故意失败被捕获，一次修复全绿。首次记录 PR 与 main 耗时 | 先拆慢用例或修隔离，不靠无限重试取得绿灯 |
| 模块化有效 | A1/A2 行为一致。R1–R3、W2 完成。测试用第六个标准描述无需修改角色表单，W3 状态可独立验证 | 如仍有跨层枚举或需完整 Hub 才可测，暂停复制到其他模块 |
| 可靠性结论可信 | N1–N3 完成，重放窗口、兼容范围有实测记录。R4 按实现列出真实验证缺口 | 将未知窗口与未验证版本留在风险清单，不扩大兼容或可靠性承诺 |

负责人每周统计最近 20 次同类运行的 P95、首次失败后同 SHA 重跑通过的比例、跳过项与跨模块修改文件数。样本不足时报告样本数和原始耗时。初始目标为 PR 小于 5 分钟、main 小于 15 分钟、非确定性失败比例低于 1%。积累至少 100 次运行再评估 1% 目标。目标用于调整测试调度，不作为当前性能实测结论。
