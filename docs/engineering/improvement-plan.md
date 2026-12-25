# 工程质量待办（自举 backlog）

2026-12-18 · 由 [持续迭代整改计划初稿](../history.md) 收敛而来 · 配套 [Playbook](../project/playbook.md) · [自举案例与复核裁决](self-bootstrap-case.md) · [架构总览](../architecture.md)

> 自举开始后，本页只保留**尚未完成的工程质量事项**与其验收口径；已交付基线的完成证据、复核意见与 follow-ups 在 [self-bootstrap-case.md](self-bootstrap-case.md) §7，历史计划/评测在 git（[history.md](../history.md)）。每项仍需一个明确 owner、写入边界、基线 SHA、独立复核与同 SHA 证据；不要因为某基线已合并就宣称其 follow-ups 已关闭。

## 一、已交付基线（不再列为待办；follow-ups 仍见案例 §7）

- **W1**（PR #2）：`web` Vitest + Vue Test Utils + Pinia/jsdom 单测层（16 tests）。
- **A1**（PR #5）：验收行为契约基线（84 checks×3；含回滚/零残留）。
- **G2**（PR #4）：Go 架构依赖边界检查（6 规则、7 允许项、5 fixtures）。
- **E1**（PR #7）：01/09/11 浏览器测试隔离（套件交付时 40 tests；2026-12-20 现 **45 tests**；08 由 SQLite 修复稳定）。
- **N1**（PR #8）：W1–W3 投递窗口矩阵 + `delivery-semantics.md`。
- **R1**（PR #9）：五 runtime × 8 阶段 Manager-visible conformance。
- **G3 本地验证入口切片**（LEAD-20261220-03，2026-12-20）：`make check` 纳入 web `pnpm test:unit`；新增 `test-web`/`test-contract`/`test-distributed`/`test-race`/`verify`；说明见 [ci.md](ci.md)。**未完成**：G1 `ci.yml`、`release.yml` 接入 `make verify`/同 SHA 门禁、远端 required checks。
- **F4 分布式 harness 漂移修复**（LEAD-20261220-10，2026-12-20；2026-12-25 同步 T2a 离线创建契约，待分布式环境执行）：`test/distributed/run.mjs` F4 已改为断言产品创建时校验——离线 node3 上 `POST /agents` 返回 503 `NODE_OFFLINE`（无 agent 残留、node3 仍 offline），无 fake runtime 的 node4 上 `POST /agents` 返回 503 `RUNTIME_UNAVAILABLE`、无 agent 残留、node4 仍 online。T2a 离线创建断言已同步（`node --check` 通过），尚未重跑 `make test-distributed`，待分布式环境执行验证（见 [ci.md](ci.md)）。
- **LEAD-20261220-07 preview 脚本注入修复**（2026-12-20，Round 3 换手交付，见 [lead-round3-2026-12-20.md](../history.md)）：`preview.sh` 不再在 Hub 主机 source state 或经未引用 heredoc 写 state；校验 `scenario`/state 字段/token；新增 `make test-preview`（8 用例）并纳入 `make check`。
- **计划外基础修复**：SQLite 517（modernc v1.46.1 + 回归测试）、node-local tool output / retention / OpenCode ask 守卫、delivery auto-drain、node 内置 keep-awake、tool-output 内联/分页初版。
- **合并后门禁（2026-12-18）**：`0f3a14c` 上 `make check` PR gate OK；完整 `make e2e` **40 passed (2.5m)**。

**已知 follow-ups（不作为“已完全达标”宣称；按需另立任务）**：G2 F10 dial 目标绑定与 execution-plane 白名单两项假阴性；A1 F1 ownerless requirement 不认领 owner 的产品决策；E1 cleanup ownership/预启动临时目录/09 shared token；N1 O1 已裁决为 wire at-least-once + Node 去重、O2/O3 后续；R1 stage PASS 日志门控/steer 窗口与 payload/测试 seams（2026-12-20 另见 `dsh/cancel_then_send` 与 `dsh/two_consecutive_turns` 偶发 `state=running` want idle，见 [ci.md](ci.md)）；W1 的 G3 接线已完成（见上）；node-local 真实 Mac `permission.asked→reply→ReadTool` 端到端与 symlink 拒绝；SQLite 传递依赖升版与既有 app `-race` timing 观察。逐条证据见 [self-bootstrap-case.md §7](self-bootstrap-case.md)。

## 二、尚未开工 / 待做

### P0 · 让失败在合并/发布前暴露

| ID | 交付与写入范围 | 验收 / 反例 |
|---|---|---|
| **G1 自动回归 CI** | 新增 `.github/workflows/ci.yml`（`docs/engineering/ci.md` 已由 G3 本地入口切片提供）。PR 执行 `make check` 与核心浏览器冒烟；main 跑完整 E2E 与分布式严格模式；固定依赖，安装 Chromium、sqlite3，隔离临时数据/端口；不触发部署 | 干净环境按基线命令执行；用临时分支失败断言验证对应 job 变红，修复后同路径全绿；无凭据 PR 可跑；记录运行证据与耗时 |
| **G3 验证入口串联** | **本地入口已交付（2026-12-20，LEAD-20261220-03）**：`Makefile`、`docs/engineering/ci.md`、`CONTRIBUTING.md`/`README.md`/Playbook 同步；`check` 纳入 `pnpm test:unit`，新增 `test-web`/`test-contract`/`test-distributed`/`test-race`/`verify`（见 [ci.md](ci.md)）。**仍待**：`.github/workflows/ci.yml`（G1）、`.github/workflows/release.yml` 接入 `make verify`/同 SHA 发布门禁、远端 required checks；F4 漂移（LEAD-20261220-10）已修复；T2a 前基线为 `make test-distributed` 11/11、`make verify` 全绿，T2a 离线段断言同步后待分布式环境复跑 | 从干净检出跑 `make check`、`make verify`（F4 修复后全绿）；隔离演练 E2E 失败必须阻断下游发布 job；恢复后确认验证 SHA 与候选一致；不推正式 tag 试验；记录远端 required checks 实际状态（私有仓目前无分支保护） |

### P1 · 测试覆盖与模块化

| ID | 交付与写入范围 | 验收 / 反例 |
|---|---|---|
| **W3 房间状态单测** | 依赖 W1。`web/test/rooms/*`、`web/src/stores/{events,rooms}.ts`、`web/src/composables/useLeaderRoom.ts`。先记录已有合并规则，再按需提取纯函数；事件协议不变 | `pnpm test:unit` 覆盖重复消息、分页交叠、断线重同步、切换房间后的迟到响应；对照 API 最终快照验证顺序/唯一性/房间归属；未知语义列为待决，不在重构中默改 |
| **R2 Runtime 目录纯数据** | 依赖 R1。`internal/runtimecatalog/*`、`internal/domain/shared/types.go`、`internal/runtime/{detect,manager}.go`、适配器注册及测试。统一枚举/顺序/默认值/能力；工厂留执行面；fake 显式排除生产清单 | `go test ./internal/runtimecatalog ./internal/runtime/... ./internal/domain/... ./internal/node/...`；重复 ID/漏注册/未知值失败；五实现过 R1；测试描述验证通用枚举无需改列表 |
| **R3 Meta 能力 API** | 依赖 R2。`internal/hub` meta 处理与测试、`web/src/api/{meta,types}.ts`、`web/test/meta/*`；可选能力字段区分平台支持/节点已安装/当前可用；认领时锁定具体 handler 路径 | 旧响应配新客户端、新响应配旧字段、节点能力未知/明确缺失均有 fixture；断言无环境变量/密钥/本机路径；`go test ./internal/hub/...` + web 类型检查 + Vitest |
| **R4 真实双轮入口** | 依赖 R1/R2。`internal/runtime/{driver_integration,dsh_integration}_test.go`、真实实现测试、`docs/runtime-integration-standard.md`。统一真实双轮入口与脱敏结果模板 | 默认无网络调用；显式选择实现且缺凭据时报告 BLOCKED；授权后记录版本、两轮关联、进程/连接复用、Session、工具事件与清理；五实现真实结果未齐不得宣称全部验收 |
| **A2 验收领域重构** | 依赖 A1。`internal/app/tools_work.go`、`internal/app/acceptance_service.go`、`internal/domain/work/acceptance*.go`。纯策略处理角色/归属/终态；窄存储接口、事务、提交后发布；保持 MCP Schema/错误码/提示；**先解决 F1 ownerless 产品决策**（当前 A1 固定的是“不认领”，若改为认领须显式更新契约） | 不改 A1 既有断言（除已批准的 F1 契约变更外），重跑 A1、`go test ./internal/domain/work ./internal/app`、05-acceptance E2E；策略测试无需 DB/Hub；对比重构前后响应/成员/事件顺序/回滚；无新角色/迁移 |
| **N2 生命周期状态机** | 依赖 N1。`internal/node/executor.go`、`internal/node/lifecycle_machine*.go`。只提取显式停止/休眠/唤醒/运行状态转换；保留持久化格式、锁与协议边界；先处理 O2/O3 验证 | `go test -race ./internal/node -count=3`、N1、F1–F11；可复现操作序列与失败 seed；显式停止不自动唤醒，休眠收到新投递复用 Session，重复 Seq 不唤醒，队列非空不休眠 |
| **N3 协议兼容测试** | 无强前置。`internal/nodewire/compat_test.go`、`internal/nodewire/testdata/*`、`docs/engineering/node-compatibility.md`。冻结 v1.0.0 脱敏样本，列 hello/delivery/ACK/snapshot 字段兼容规则 | `go test ./internal/nodewire -count=1`；旧报文可解析、新可选字段可忽略、缺关键字段明确处理；用历史二进制做新旧互测；无历史二进制时只报告 fixture 覆盖，不承诺跨版本支持 |

## 三、当前基线命令

```bash
(cd web && pnpm install --frozen-lockfile)
(cd test/e2e && npm ci && npx playwright install chromium)
make check                # gofmt / vet / Go 全测 / web typecheck / web 单测（64 tests）/ preview 脚本回归
make test-web             # 仅 cd web && pnpm test:unit（已含于 check）
make test-preview         # 仅 bash test/preview/preview_test.sh（本地 stub；已含于 check）
make test-contract        # ./test/architecture + ./internal/runtime TestRuntimeConformance×3 + ./internal/app TestAcceptanceContract
make test-race            # go test -race ./internal/node ./internal/runtime/... -count=1
make test-distributed     # make build → node test/distributed/run.mjs --strict --bin ./bin/agent-groups
make e2e                  # make build → Playwright 45 tests（端口 45990，单 runner）
make verify               # 顺序执行 check → test-contract → test-race → test-distributed → e2e
node test/distributed/delivery-windows.mjs --bin ./bin/agent-groups --timeout 25  # N1 窗口（按需追加）
```

> G3 起 `make check` = gofmt / vet / Go 全测 / web typecheck / web `pnpm test:unit`（64 tests）；LEAD-20261220-07 起另含 `preview` 脚本回归（8 用例，本地 stub）。`make e2e` 现为 45 tests（含 E1 隔离 01/09/11）；`make test-distributed` 先 build 同一 SHA 的 `bin/agent-groups`，F4 漂移（LEAD-20261220-10）已修复；T2a 前基线为 `make test-distributed` 11/11 通过、`make verify` 全绿，T2a 离线段断言同步后待分布式环境复跑。仍无 PR/main 自动 CI（G1 待做）：作者/复核人/集成人本地执行并记录命令、通过与耗时（各目标依赖、跳过语义见 [ci.md](ci.md)）。

## 四、合并与验收规则

1. 一个可独立回退的改动对应一个 worktree/分支/PR；登记 ID、基线 SHA、写入文件、owner；同一文件同一时刻一个写入者；新增共享文件需求先拆小 PR。流程按 [ship-change](../../.agents/skills/ship-change/SKILL.md) 与负责人审计。
2. 每个 mergeable 改动有一个作者与一位独立复核人；复核结论 `APPROVE / APPROVE WITH FOLLOW-UPS / ISSUES / BLOCKED`。**follow-ups 必须显式记录**，不得把通过当作全部关闭；作者不得自批。
3. 涉及 UI/流程跑 `make e2e`；涉及协议/数据/权限按 [ci.md](ci.md#按改动范围追加检查) 追加；所有改动 `git diff --check`、gofmt、vet、相关测试；禁止弱化断言换绿、隐藏跳过或把未测说成已测。
4. 主干合并由负责人审计证据后执行；发布/部署/数据操作按 [release.md](release.md) 取得 Boss 对版本/环境/回退边界的授权；生产变更后保留同 SHA 冒烟与回滚记录。
5. 交接/阻塞按 [release.md](release.md#事故)：BLOCKED 必须带时间、节点、需求 ID、下一步与下次检查时间；失败先保留最小复现；不靠无限重试或静默绕过。
6. 报告模板（每项交付回 Handback / Rollup 时）：`DONE | DONE WITH GAPS | BLOCKED`、PR/分支/验证 SHA、改动文件、命令与通过/失败/跳过数、未验证范围、风险/回退、follow-ups/待裁决项。

## 五、退出条件（质量侧）

| 检查点 | 可继续的证据 |
|---|---|
| 自动回归可用 | G1–G3 完成（2026-12-20：G3 本地验证入口已交付，G1 自动 CI 与发布门禁仍待做）；失败断言能让对应 job 变红、修复后全绿；记录 PR/main 耗时 |
| 模块化可验证 | A1/A2 行为契约一致；R1–R3 与 W2/W3 完成；测试无需完整 Hub 即可验证 |
| 可靠性结论可信 | N1–N3 有实测记录；未验证窗口与版本单列风险；R4 按实现列真实验证缺口 |

> 负责人每周按本轮实测统计（样本不足时报告样本数与原始耗时）：PR 检查耗时、main/verify 耗时、首次失败后同 SHA 重跑通过比例、跳过项；目标用于调整测试调度，不作为已达成结论。历史计划中的目标基线保留在 git（[history.md](../history.md)）。
