# Restart 全局静态 review 大报告

- **日期**：2026-12-27
- **基线 commit**：`ce38abc4`（`issue/10-integration`，工作树只读审阅）
- **报告文件**：`docs/project/static-reviews/2026-12-27-global-review.md`
- **原始分层报告**：`docs/project/static-reviews/2026-12-27-global-sections/`（7 份，见文末附录）

## 范围

本次全局静态 review 覆盖 Restart 候选基线 `ce38abc4` 的七个横切面，每个横切面由独立子代理（subagent）并行做只读静态审查，本报告负责汇总、统计、分级和去重，不产生原始分层报告之外的新发现：

| 编号 | 层 | 覆盖范围 |
|---|---|---|
| 01 | 产品需求与功能（PRD-01..08） | PRD、strategy、agent-as-user、trials、architecture、collaboration、runtime、glossary、concepts、playbook、ci、release 与实现/测试/记录的一致性 |
| 02 | UI 设计（UI-01..21） | `web/src` 组件、页面、路由、Pinia store、CSS/design tokens、单测与 PRD 第 6 章 UI/交互要求 |
| 03 | 代码实现/缺陷（CODE-01..13） | `internal/app`、`internal/hub`、`internal/domain`、`internal/infra/{sqlite,files,boards}`、`internal/platform`、`internal/nodewire` 协议校验 |
| 04 | Runtime / Node / 适配器（RT-01..20） | `internal/runtime`、`internal/runtime/adapters/*`、`internal/node`、`internal/nodewire`、`internal/app` 节点/运行时协议面、DSH 插件帧契约 |
| 05 | 性能·安全·可靠性（SEC-1..7、REL-1..5、PERF-1..6） | 鉴权入口与连接器、外部部署面、SQLite 查询/事务/增长、SSE/事件总线、部署备份/回滚、资源限制、运维与浏览器资源 |
| 06 | 面向 Agent 分析（AG-01..16，增量） | 工具描述/inputSchema、提示词/skill、工具返回/hint、权限与可发现性；前次专项 H-1..H-24 / A-1..A-7 状态复核 |
| 07 | 项目工程 / DevOps / CI-CD（ENG-01..18） | Makefile、`scripts/**`、`deploy/**`、`.github/**`、`test/**`、`docs/engineering/**`、开发脚本、发布分发与运维文档 |

## 非目标

- 不修改基线代码、配置或数据；本报告只整理审查结论。
- 不做动态验证：未运行 `make check` / `make verify` / `make e2e` / `make test-distributed`，未启动 Hub/Node/真实 runtime/浏览器，未做压测、故障注入或攻击复现。
- 不触碰或检查 `~/.agent-groups` 及正式数据目录；未做任何 commit/push。
- 不重复把旧静态 review（`2026-12-27-agent-surface.md` 的 H-1..H-24、A-1..A-7）计为新 findings；仅作状态引用。
- 不做依赖供应链 CVE 审计、真实公网渗透、法律判断（LICENSE 仅记录为工程项）。
- 不做 token 用量/金额统计；本报告未统计成本，只引用 token 用量功能相关的代码/文档发现。

## 方法说明

1. **分层并行**：7 个独立子代理在基线 `ce38abc4` 上各自只读审查，形成 01–07 共 7 份原始 section，每条发现带 ID、严重级别、标题、证据、影响、建议与 confidence。
2. **级别定义**：**P0** 阻塞发布；**P1** 发布前应修；**P2** 后续改进；**P3** 观察。
3. **本报告汇总**：读取全部 7 份 section；按严重级别重新核对总量与各层统计；按主题做跨层归组，并标注真实重叠与主 ID；保留每个原始 ID 的索引与证据位置。
4. **Leader 复核**：对 3 个 P0 的事实证据做了核对：
   - **CODE-01**：已读 `internal/platform/events/bus.go` 确认，`Publish` 在锁内拷贝 `subs` 后解锁发送，`cancel` 在锁内删除后锁外 `close(out)`，存在 send-on-closed-channel 竞态。
   - **ENG-01**：已读 `.github/workflows/release.yml:47-58,76-94` 确认，`inputs.version` / `github.ref_name` 直接插值进 `run:`，之后才校验，随后写部署私钥并执行部署脚本。
   - **PRD-01**：已复核，确认为**验收门禁/记录缺口（发布就绪阻断）**，**不是实现 bug**；详见 §7。
5. **不新增发现**：报告中所有 ID 均来自 7 份 section；汇总中的概括只用于分组、排序与去重，不改变原始级别与 confidence。

## 局限

- 本报告是**静态报告**：7 份原始 section 均未做运行时动态验证；所有并发、竞态、性能、安全触发概率均基于代码路径与常量静态推演，未运行 race/故障注入/真实 runtime/真实浏览器复核。
- 各层由**独立子代理并行审查**：覆盖深度和未读文件范围以各 section 的“局限”为准（例如 03 未完整通读部分辅助文件，04 未完整审计 DSH 插件全部 JS，05 未做压测/依赖 CVE，07 未实际运行完整 verify/CI）；因此可能存在各层都未覆盖的遗漏。
- 部分严重级别与产品决策相关（例如页面上下文是否保留 `viewUrl`、`⌘K` 归属、模型变更是否自动排队重启、部署是否维持 root、是否接受 preview token 约定）；决策改变后相关条目需重新定级。
- 已知旧项与前置分支状态以 `2026-12-27-agent-surface.md` 和本报告 §11 为准；`feat/manager-continue` 的 H-18 功能不在基线 `ce38abc4`，本报告只标注其潜在部分缓解，不算作基线已完成。
- 本报告未对任何发现做二次代码复核（除 Leader 复核的 3 个 P0 事实外），也未验证所有 `file:line` 之外的上下文；原始 sections 保留为证据附录。

## 执行摘要

- **总体结论**：**不建议直接发布**。基线 `ce38abc4` 存在 3 个 P0（1 个进程级崩溃竞态、1 个发布流水线命令注入/私钥泄露、1 个验收门禁与记录缺口），且发布前还需补齐 P1 级安全、备份回滚、并发状态一致性和 Agent 可见面问题；建议按下方 4 个批次修复并补齐同 SHA 验证后再进入发布候选。
- **总量**：共 **114** 条新发现：**P0 3 条、P1 29 条、P2 62 条、P3 20 条**；分层统计见 §6（7 层合计与原始 section 核对一致）。
- **最危险的跨层主题**：① 发布与回滚链条（REL-2 / ENG-03 / ENG-04 / ENG-05 / ENG-02 与 PRD-01）；② 安全边界与凭据（SEC-1 root 运行、SEC-2 token 进 URL、SEC-3 运行数据/二进制进数据目录 git）；③ Hub 并发与状态一致性（CODE-01 EventBus 崩溃、CODE-02/03/04/05、RT-02/05/12）；④ runtime/node 可靠性（RT-01/02/03/04/05、RT-13/14/15）；⑤ Agent 可发现性与工具契约（AG-01/02/03，H-5/H-6 的修复因 notice 未透传而 Agent 不可见）。
- **值得肯定的面**：token 只存 SHA-256 且有 kind 绑定；`ValidateRelPath`/`os.Root`/`Lstat` 对知识库、白板与 Node 工具输出做了较完整的路径与 symlink 防护；delivery 持久化/重放与 per-agent 锁设计；迁移版本拒绝与旧格式拒绝不改盘；e2e/distributed 使用一次性隔离目录；Markdown `html:false` + link 白名单 + Composer 粘贴纯文本；前端 SSE 指数退避与 outbox 恢复。详见各层“已核对良好项”。
- **发布就绪阻断（P0）**：`PRD-01`（验收门禁/记录缺口，非实现 bug）、`CODE-01`（EventBus panic）、`ENG-01`（release.yml 直接插值）。
- **修复批次**：第一批 P0/发布门禁；第二批 P1 安全/发布/崩溃/并发/数据一致性；第三批 P1 产品/UI/Agent 可发现性；第四批 P2 工程与体验（含可合并 issue 建议，见 §12）。
- **已知/前置状态**：H-1..H-16、H-19、A-1..A-4、A-6 已修；H-18（manager runtime controls）在 `feat/manager-continue`，不在 `ce38abc4`，对 PRD-03/AG-07 只是“部分缓解，合并后需复核”；A-5、A-7、H-20/H-21/H-22/H-24 等仍按旧状态记录，不重复计为新 findings。

## 统计表

| 层 | 原始报告 | P0 | P1 | P2 | P3 | 合计 |
|---|---|---:|---:|---:|---:|---:|
| 01 产品需求与功能 | [01-product.md](2026-12-27-global-sections/01-product.md) | 1 | 4 | 2 | 1 | 8 |
| 02 UI 设计 | [02-ui.md](2026-12-27-global-sections/02-ui.md) | 0 | 3 | 15 | 3 | 21 |
| 03 代码实现/缺陷 | [03-code-backend.md](2026-12-27-global-sections/03-code-backend.md) | 1 | 4 | 6 | 2 | 13 |
| 04 Runtime / Node / 适配器 | [04-runtime-node.md](2026-12-27-global-sections/04-runtime-node.md) | 0 | 5 | 10 | 5 | 20 |
| 05 性能·安全·可靠性 | [05-perf-security-reliability.md](2026-12-27-global-sections/05-perf-security-reliability.md) | 0 | 6 | 10 | 2 | 18 |
| 06 面向 Agent 分析（增量） | [06-agent-user.md](2026-12-27-global-sections/06-agent-user.md) | 0 | 3 | 9 | 4 | 16 |
| 07 项目工程 / DevOps / CI-CD | [07-engineering.md](2026-12-27-global-sections/07-engineering.md) | 1 | 4 | 10 | 3 | 18 |
| **合计** | | **3** | **29** | **62** | **20** | **114** |

## 发布前阻断（P0）

### PRD-01 [P0] T1–T5 验收记录不全、T3 不在当前候选版本，§7.5 完成定义未满足

- **性质**：**发布就绪阻断（验收门禁/记录缺口），不是实现 bug**。Leader 复核确认。
- **证据**：
  - `docs/project/trials/` 只有 `2026-12-27-t1.md`、`2026-12-27-t2.md`、`2026-12-27-t3.md`，没有 T4、T5 记录；`docs/project/trials/2026-12-27-t1.md:3`、`t2.md:3` 记录版本为 `398222d2`；`t3.md:11` 记录尝试 1/2 用 `398222d2`、尝试 3 用 `77af3fb1`。
  - `docs/project/prd.md:2593-2595`（T4、T5 定义及“同一个版本上跑通一次；中途改了代码或 skill，就要重跑”）、`docs/project/prd.md:2601-2602`（P0/P1 连跑三次；T1–T5 都有记录且 T3 通过）。
  - `docs/engineering/ci.md:36-37`：最近完整 `make verify` 全绿为 `398222d2`（9:07），最近全量 e2e 64/64 为 `fad94ebd`；`ci.md:94` 的“连续三次全部通过”是 2026-12-26 旧基线；`ci.md:139` 集成态 `make verify` 记录停在 `398222d2`。
  - `git log 77af3fb1..ce38abc4` 包含代码/skill/提示词改动（`f76e7e5c`、`4f683232`、`c062c1cc`、`86e7f684`、`b9d3f6ba`、`4e1295ba` 等），T3 通过后又改了内置提示词/工具指引与 token usage。
  - `docs/runtime.md:9`（Pi 已接入常驻 driver，但真机回合尚未补齐验收）、`docs/runtime.md:66`（Codex/Pi/OpenCode/DSH 的忙时 steer/cancel 仅 adapter/fake/fixture 证据，仅 Claude 做了真实 CLI 验证；Claude cancel 也仅 fake 覆盖）。
- **影响**：发布门槛在记录层面不成立；T3 之后的提示词/skill/tool 改动没有经过真实模型复验；T4（Boss 中途改方向）与 T5（逐条核对 §4.14 skill 约束）未做，无法回答 Boss 改方向后 Team 是否跟着变、内置 skill 约束是否守住；Pi 真机回合验收未补齐。旧 SHA 的 T1–T3 记录不能作为当前候选 `ce38abc4` 的通过证据。
- **修复建议**：固定候选 SHA → 同 SHA 完整跑 `make verify`（含 e2e，P0+P1 连跑三次）→ 同 SHA 重跑 T3 及受影响的 T1/T2 → 补 T4/T5 记录并更新 `docs/project/trials/`、`docs/engineering/ci.md`；对 Pi 按 §7.5 第 4 条补齐真机回合验收，或明确记录未做项和限制；发布前不得以旧 SHA 记录替代当前候选证据。
- **confidence**：fact
- **Leader 复核状态**：已复核，确认为验收门禁/记录缺口（发布就绪阻断），非代码实现缺陷。

### CODE-01 [P0] EventBus 的 Publish 与 SSE 取消存在 send-on-closed-channel 竞态，可让整个 Hub 进程 panic

- **证据**：`internal/platform/events/bus.go:54-64`（`Publish` 在锁内拷贝 `subs` 切片后立即解锁，再循环 `select { case ch <- ev: ... }`）、`internal/platform/events/bus.go:88-96`（`cancel()` 锁内 `delete(b.subs, id)` 后解锁，锁外 `close(out)`）、`internal/hub/sse.go:113-118`（每条 SSE 连接 `Subscribe` 并在 `defer` 中 `cancel()`）。
- **触发条件与影响**：任意 Boss 页面 SSE 连接刷新/关闭/网络断开，同时任意 goroutine 调用 `bus.Publish`（房间消息、`agent.status`、delivery、`site.changed` 等几乎所有写操作都会发布事件）。时序为 `Publish` 持锁拿到含 `ch` 的快照 → 解锁；SSE handler 的 `cancel()` 删除并 `close(out)`；`Publish` 执行 `case ch <- ev`（向已关闭 channel 发送，`select` 的 `default` 不能避免 panic）。若 panic 发生在 HTTP handler goroutine，net/http 最多断掉该请求；若发生在后台 goroutine（`consumeRuntimeEvents`、delivery flush、node broker 事件消费者、reconciler 等均无 `recover`），整个 Hub 进程直接崩溃。SSE 断线是高频事件，正常使用中即可触发。
- **修复建议**：不要在 `cancel` 中 `close(out)`（订阅者停止读取后由 GC 回收即可），或把“从订阅表删除 + 关闭”与“发送”放到同一把锁下并保证发送时受锁保护且不向已关闭 channel 发送；同时给后台 goroutine 加顶层 recover 兜底；补充并发 cancel/publish 的 `-race` 回归测试（现有 `bus_test.go` 仅测串行 cancel）。
- **confidence**：高（是否已核对代码：是，`bus.go:54-64,88-96`、`sse.go:113-118`）
- **Leader 复核状态**：已读 `internal/platform/events/bus.go` 确认上述竞态窗口；属实。

### ENG-01 [P0] release.yml 在校验前把 tag/输入直接插值进 `run:` shell，存在命令注入与部署私钥泄露

- **证据**：
  - `.github/workflows/release.yml:47-58`：`V="${{ inputs.version }}"` / `V="${{ github.ref_name }}"` 直接写在 `run:` 脚本里，**之后**才用 `case` 做字符集校验。
  - `.github/workflows/release.yml:76-94`：同一 job 随后写入 `DEPLOY_SSH_KEY` 到 `~/.ssh/deploy_key` 并执行 `bash scripts/deploy.sh`。
  - git 允许 tag 名含 `$()` 与反引号（`git check-ref-format 'refs/tags/v$(id)'` 与 ``refs/tags/v`id` `` 均合法），`push: tags: 'v*'` 可注入；`workflow_dispatch` 的 `inputs.version` 更是任意字符串。
- **影响**：拥有 tag push 权限的协作者（或任何能触发手动 dispatch 的写权限用户）可用 tag 名在 runner 上执行任意 shell。注入发生在写 deploy key 之前，但脚本可改写后续步骤会执行的 `scripts/deploy.sh`/`ssh`/`scp`、设置 `$GITHUB_ENV`/`$GITHUB_PATH`，或后台驻留进程在后续步骤读取 `~/.ssh/deploy_key`，导致以 root 部署到生产主机的 SSH 私钥被窃取，甚至直接以生产凭据横向操作。
- **修复建议**：把不可信输入通过 `env:` 传给步骤（例如 `VERSION_INPUT: ${{ github.ref_name || inputs.version }}`），在 shell 里用 `"$VERSION_INPUT"` 并先校验再使用，绝不在 `run:` 中直接插值 `github.*` / `inputs.*`；部署步骤使用最小权限、独立 job，并给生产部署加 environment 保护（见 ENG-02）；校验后输出到 `$GITHUB_OUTPUT` 的值只含白名单字符，后续引用可保留。
- **confidence**：高
- **Leader 复核状态**：已读 `.github/workflows/release.yml:47-58,76-94` 确认直接插值存在；属实。

## 关键 P1 主题分组

> 分组用于修复排序与 issue 拆分；**每条 ID 仍保留在 §9 对应层的原始索引中**，不合并、不删除。主 ID 选择与重叠说明见 §10。

### A. 发布/回滚/备份与发布门禁

- **ENG-02**：发布流程无需 verify/分支追溯/审批即可从任意提交部署生产，PR #main 自动 CI（`ci.yml`）缺失。
- **ENG-03**：健康检查失败只回滚二进制，不回滚已前向迁移的数据；旧二进制会拒绝新 schema。
- **ENG-04**：部署前备份是运行中 SQLite+WAL 的非一致性 tar，备份目录/文件权限可被本机其他用户读取。
- **ENG-05**：干净机器无法按文档完成安装/升级/备份恢复/凭据注入，`release.md` 缺少可执行 runbook。
- **REL-2**：部署备份与回滚不可靠：活库 tar、包含整个 workspaces/node-dist/images、schema 升级后回滚必然启动失败（与 ENG-03/ENG-04 重叠）。
- **SEC-3**：auto-git 把 `obs/traces.jsonl`、`obs/metrics.jsonl` 和 `node-dist` 二进制提交进数据目录 git（同时属发布产物清理问题）。
- **关联 P0**：PRD-01（同 SHA 验收门禁缺口）；关联旧项 A-7、A-5、H-21。
- **相关 P2**：REL-4（Node 自更新无回滚）、ENG-06（真实 runtime smoke 默认 skip）、ENG-14（无 LICENSE/版本来源不统一）。

### B. 安全边界与凭据

- **SEC-1**：官方部署以 root 运行 Hub、本地 Node 和所有 Agent runtime（与 ENG-15 的 systemd 加固重叠）。
- **SEC-2**：Boss token 进入 URL query：SSE 每次连接都带 `?token=`，且服务端所有路由接受 query token。
- **SEC-3**：运行日志/二进制进入数据目录 git（与 §A 重复引用，归发布产物清理时以 SEC-3 为主）。
- **相关 P2/P3**：SEC-4（缺安全头/CSP、token 存 localStorage、两处 innerHTML 面）、SEC-5（MCP session 永不清理/可省略）、SEC-6（忽略 rand 错误）、SEC-7（缺 body/空闲超时）；CODE-09（图片引用越权）、RT-10（Node 图片写入 symlink 逃逸）、UI? 无。

### C. Hub 崩溃/并发/状态一致性

- **P0 CODE-01**：EventBus send-on-closed-channel 可导致 Hub 进程 panic。
- **CODE-02**：`updateIssueBy` 事务外读 issue + 事务内整行覆盖，并发丢更新、绕过陈旧归属校验。
- **CODE-03**：agent 启动/停止状态写缺 CAS 与互斥：并发重复 Spawn、迟到 ack 复活已停/已归档 agent、停止失败仍报成功（与 RT-12 上下层关联）。
- **CODE-04**：`BossConfigRollback` 回滚到不同 runtime 时不清 session/内存会话，空 model 会清空 `agents.model`。
- **CODE-05**：delivery 内存合并批次在优雅关闭和站点解析出错时静默丢弃，已入库消息永久漏投（与 REL-1 部分重叠）。
- **相关 P2**：CODE-06/REL-5/RT-19（事件通道满丢 `turn.finished`）、CODE-07/RT-15（reconciler 无 token cancel）、CODE-10（站点变更与在途发送竞态）、CODE-11（max_niuma 限额与创建非原子）。

### D. Runtime / Node 可靠性

- **RT-01**：DSH 旧连接 `detachConn` 失败新连接在途请求并伪造 disconnected，旧连接可重新接管。
- **RT-02**：Node `state.json` 并发写共享 `.tmp` 且锁外快照可回退，重启后 seq/session 回退导致重复投递。
- **RT-03**：`turn.finished.usage` 只有 OpenCode 产出，Claude/Codex/Pi/DSH 的 `token_usage` 恒为 0（与 H-19/AG-09 关联，非重复）。
- **RT-04**：Codex `error` 通知的 `willRetry:true` 被当不可恢复 error，瞬时可重试错误把 Agent 钉死在 error。
- **RT-05**：runtime 崩溃后自动重启成功，但 Hub 状态 / Node `turnActive` 不收敛（stuck running/error、永不 idle sleep）。
- **相关 P2/P3**：RT-06..RT-20、CODE-06/07/13、REL-1/REL-3/REL-5。

### E. 产品与 UI 可用性缺口

- **PRD-02**：Boss 页面上下文未送达 CoS，CoS 也没有“主动取当前页”的提示；PRD §4.9/F12 与实现/测试矛盾（产品决策项）。
- **PRD-03**：换模型/Runtime 后没有可用重启闭环；`agent_start` 对 idle/running 是 no-op，`worker_config` 口径矛盾，“等它空下来”无实现（**H-18 分支部分缓解，合并后需复核**）。
- **PRD-04**：第一批“消息流体验”若干明确交互未实现：长消息折叠、5 分钟合并、跨天日期分隔、`#11` 自动链接与悬浮信息、CoS 翻页小字（与 UI-08/UI-09 重叠）。
- **PRD-05**：全局搜索（项目/issue/task/房间/Agent/文档）未实现，`⌘K` 被 CoS Chat 占用，PRD 自身键位冲突。
- **UI-01**：深色模式下设置页局部浅色变量覆盖主题变量，文字/按钮对比度失效。
- **UI-02**：四个高频弹窗缺少 dialog 语义、Escape 关闭和焦点陷阱（与 UI-15 同属弹窗可访问性）。
- **UI-15**：全局确认框没有备注时焦点不进入弹窗，Escape 失效、Tab 可穿透背景。
- **相关 P2**：UI-03/04/05/06/07/08/09/10/11/12/13/14/16/17/18；PRD-06/07。

### F. Agent 可发现性与工具契约

- **AG-01**：请求卡片发送时不校验目标字段 → 静默“死请求”不进 `work_overview`、批准必失败（与 H-20 相关但不同）。
- **AG-02**：notice payload 的 `hint` 与结构化字段从未给到 Agent（H-5/H-6 的修复对 Agent 不可见）。
- **AG-03**：`worker_config` schema 的 `projectId`、`inherit` 被静默丢弃（参数名与存储字段不一致；H-10 后续发现）。
- **相关 P2/P3**：AG-04..AG-16；H-7、H-22、H-24、H-18（旧项状态见 §11）。

### G. 验收/文档/CI 门禁

- **PRD-01 [P0]**：T1–T5 验收记录不全、T3 不在当前候选版本、§7.5 未满足。
- **ENG-02**：发布流程无 verify/分支追溯/审批，且缺少 PR/main 自动 CI。
- **ENG-05**：release.md 无可执行 runbook（安装/升级/备份恢复/凭据注入）。
- **相关 P2**：ENG-06（真实 runtime smoke 跳过）、ENG-12（架构契约/race/gofmt 门禁缺口）、ENG-13（flake/umask 无机制化）、ENG-16（文档计数漂移）；旧项 A-5/A-7、H-21。

### H. 运行时运维与可观测性

- **REL-1**：优雅关闭路径失效：SSE 阻塞 10s 预算，本地 Node/runtime 被 SIGKILL 成孤儿进程。
- **REL-3**：日志/trace 无界增长且 `obs.enabled=false` 仍写 trace；每请求同步打开/关闭 trace 文件。
- **相关 P2/P3**：ENG-15（监控/告警/日志轮转/备份/非版本健康检查缺失）、PERF-4、REL-4、REL-5、ENG-18。

## 分层详细结果

### 01 产品需求与功能（PRD-01..08）

统计：**P0 1 / P1 4 / P2 2 / P3 1，合计 8**。

#### PRD-01 [P0] T1–T5 验收记录不全、T3 不在当前候选版本，§7.5 完成定义未满足

- **类型说明**：发布就绪阻断（验收门禁/记录缺口），**不是实现 bug**。
- **证据**：`docs/project/trials/` 无 T4/T5；`t1.md:3`/`t2.md:3` 版本为 `398222d2`，`t3.md:11` 尝试 3 为 `77af3fb1`；`prd.md:2593-2595,2601-2602`；`ci.md:36-37,94,139` 完整 verify 停在 `398222d2`、全量 e2e 为 `fad94ebd`；`git log 77af3fb1..ce38abc4` 仍有提示词/skill/tool 改动；`runtime.md:9,66` 显示 Pi 真机回合与其余 runtime 忙时控制仅 adapter/fake 证据。
- **影响**：§7.5 完成定义第 1、2、4 条缺同 SHA 可核对记录；T4/T5 未跑，无法验证 Boss 改方向与内置 skill 约束；旧 SHA 记录不能替代当前候选证据。
- **建议**：固定候选 SHA，同 SHA 跑 `make verify`（含 e2e、P0+P1 连跑三次）与 T1–T5/T3 重跑，补记录并对 Pi 真机回合验收给出结论或明确限制。
- **confidence**：fact

#### PRD-02 [P1] Boss 页面上下文未送达 CoS，CoS 也没有“主动取当前页”的提示；PRD §4.9/F12 与实现/测试矛盾

- **证据**：需求 `docs/project/prd.md:1040-1062,2497,1791`（页面上下文随 Boss 消息送达）；实现 `internal/app/cards.go:42-52`、`internal/app/delivery_replay.go:619-625` 对所有 agent 清空 `ViewID`/`ViewURL`；`docs/architecture.md:43`、`docs/collaboration.md:36` 明确 CoS 只能通过 `page_router action=current` 取当前 site；`test/e2e/tests/p1-f12-redirect.spec.mjs:22-29,200-224` 断言 CoS 不带页面上下文；`internal/domain/agents/prompts/common.md:22` 仅列工具、`skills/show-boss-page.md:7`/`skills/chat-requirements.md:10` 与 `page_router.go:522-528` 无“先调 current”规则。
- **影响**：核心体验“Boss 说「这个先做」时 CoS 知道是哪个项目/issue”退化为猜测/追问；跨项目易改错对象；PRD、architecture、collaboration 与测试给出相反规格，后续验收无法判定。
- **建议**：先做产品决策并统一文档：① 若按 PRD，给 CoS 投递/`room_read` 增加仅 CoS 可见的发送时上下文（至少 `viewUrl` 及解析项目/issue，继续对 Leader/Niuma 剥离），CoS prompt/skill 加“先用上下文或以 `page_router action=current` 兜底”，同步修改三份文档与 F12 测试；② 若维持剥离，更新 PRD §4.9/F12/1791，并在 CoS prompt/skill 明确先调 current 再行动，增加 fake script 断言。
- **confidence**：fact（代码/文档/测试矛盾）；impact 程度为 inference

#### PRD-03 [P1] 换模型/Runtime 后没有可用的重启闭环：`agent_start` 对 idle/running 是 no-op，`worker_config` 声称“下一次对话生效”，“等它空下来”无实现

- **证据**：`internal/app/agents.go:460-462` 注释称顶层 runtime/model 变更“effective on the next turn”，`:470-660` 的 `UpdateAgentConfigBy` 只写 config/agents 行、runtime 变化清 session，未停止/重启运行中 driver；`agents.go:282-284` `startAgent` 对 idle/running 直接返回，`agent_tools_m7.go:66` 的 `agent_start` 幂等，CoS 无 `agent_restart`（`internal/hub/m7_agent_handlers.go:14-15` 的 `RestartAgent` 仅 HTTP `POST /api/v1/agents/{id}/restart`）；`agent_error_events.go:140-147` 提示 CoS 用 `agent_update`+`agent_start` 会误导；`team.go:34` `worker_config` 写“下一次对话生效”，`web/src/components/leader/TeamPanel.vue:244-248` toast“下一次启动生效”；`LeaderConfig.vue:524-538` 选“等它空下来”只设提示文字，仓库无 `pendingRestart`/`deferredRestart`/`restartWhenIdle` 机制；`docs/runtime.md:19` 8-T3 纯 runtime/model 不改变指纹。
- **影响**：PRD §4.7 ⑨与 §6.2 的模型切换/“现在重启或等空下来”无法按预期完成；限流/模型不可用时 CoS 换模型可能“假成功”，Agent 继续报同一错误；选择“等它空下来”后长期不生效。
- **建议**：定义模型/Runtime 变更生效语义；为 CoS 管理面提供 `agent_restart`（stop→start）或让 `agent_start` 区分启动/重启，修正 `agent_error_events.go` 与 `agent_update`/`worker_config` 描述；实现待重启意图与 `turn.finished`/idle 自动 stop→start（仅限需重启字段，考虑 Hub 重启恢复），Leader/Niuma 配置统一确认；增加 fake/真实 driver 测试覆盖“运行中/空闲改 model 后下一轮使用新模型”与排队路径。
- **confidence**：fact（机制缺失/提示矛盾）；是否自动排队重启属产品决定（inference）
- **前置分支标注**：**H-18 分支部分缓解，合并后需复核**（`feat/manager-continue` 不在基线 `ce38abc4`）。

#### PRD-04 [P1] 第一批“消息流体验”若干明确交互未实现：长消息折叠、5 分钟合并、跨天日期分隔、`#11` 自动链接与悬浮信息、CoS 翻页小字

- **证据**：需求 `docs/project/prd.md:2005-2011,1793,2238,2334`；`web/src/components/ui/MessageBubble.vue:1-260` 无折叠/同作者合并/日期分隔/issue 引用解析，`:168` 时间无完整日期 `title`；`MessageContent.vue`、`web/src/lib/markdown.ts` 无 `#11`→issue 链接；`DesktopLeaderPage.vue:889-920`、`CoSChat.vue` 直接遍历 `MessageBubble`；`format.ts:38-52` 仅有 `formatMeetingTime`；`CoSChat.vue` 无翻页“打开了…”小字/回到原位置，`rg "打开了"` 仅命中 skill 文本；已实现的消息分页 50 条、锚点 25 条、新消息分隔、thread 摘要不重复报缺失。
- **影响**：长 Handback/Final Rollup/Frame 铺满屏幕；无跨天锚点、连续发言重复头像、issue 号不可点击、CoS 翻页后无法一键返回，削弱“CoS 带 Boss 看页面”体验；属第一批承诺范围缺口。
- **建议**：在共享消息渲染层实现长消息折叠（约 20 行、渐隐、最新一条不折叠）、同作者 5 分钟合并、跨天分隔、时间 `title`、`#11` 链接与 hover 状态（按项目解析避免歧义）；CoS Chat 记录 `page_router push/replace` 成功回执的可点击“打开了 …”小字并保存原 URL；若延期需从 PRD 第一批移出并同步验收口径；补组件/ e2e 测试。
- **confidence**：fact（功能缺失）；优先级为 inference
- **关联**：UI-08（长消息折叠）、UI-09（`#11` 链接）为 UI 层详细证据。

#### PRD-05 [P1] 全局搜索（项目/issue/task/房间/Agent/文档）未实现，`⌘K` 被 CoS Chat 占用，PRD 自身键位冲突

- **证据**：需求 `docs/project/prd.md:2234,2883,2904`；PRD 内部冲突 `prd.md:1758`（`⌘K` 顶栏 CoS 状态开关）与 `prd.md:1791,1796`（`⌘K` 唤起 CoS Chat、`⌘J` 开关）；实现 `web/src/components/CoSChat.vue:585-606` 将 `⌘K`/`Ctrl+K` 绑定 `chatStore.openAndFocus()`，`web/src/stores/cosChat.ts:117-124`、`AppTopbar.vue:80-81`；`web/src` 无全局搜索组件/路由，`internal/hub` 无 `/api/v1/search`；只有 MCP `hub_search`（`internal/app/hub_search.go:29`）与 Leader 局部房间筛选。
- **影响**：第一批页面框架承诺的 `⌘K` 搜索不可用；用户只能逐页导航或依赖 Agent；PRD 键位归属不清。
- **建议**：产品统一键位（保留 `⌘K` 给 CoS Chat 或改 CoS 为 `⌘J` 把 `⌘K` 还给搜索），同步 PRD 三处；如需第一批交付，补 Boss 侧搜索 API（权限过滤）+ 全局搜索浮层覆盖项目/issue/task/房间/Agent/文档并支持跳转；否则明确移出第一批；补 e2e/前端测试。
- **confidence**：fact

#### PRD-06 [P2] 请求撤回/取消联动只在存储层存在，无任何产品入口；取消 issue/task 后请求卡片不会变成“不用批了”

- **证据**：需求 `docs/project/prd.md:2112`、`docs/architecture.md:57`、`docs/collaboration.md:58`、`docs/glossary.md:33`；`internal/app/request_decisions.go:63-77` `WithdrawRequest` 无生产调用方（仅定义/测试）；无 MCP 工具/HTTP/UI 入口；`internal/app/task_truth.go:297-342` 取消/验收只收敛 task 状态不撤回 pending 请求；`internal/app/pending_requests.go:197-199` 仅读 issue 投影时不投影；`RequestCard.vue:17,86,567-576` 有 withdrawn 展示分支但无法产生。
- **建议**：在 issue 取消/归档、task 取消的收敛事务中撤回关联未决请求并发布 `message.updated`/更新投影；需要 Agent 主动撤回时增加工具或消息协议并写清文档；补 e2e 断言卡片显示“不用批了”、按钮消失、pendingRequest 清空。
- **confidence**：fact

#### PRD-07 [P2] 首次设置中断续跑依赖 `sessionStorage`，关闭浏览器/换 tab 后回到第 1 步

- **证据**：需求 `docs/project/prd.md:760`；`web/src/components/Onboarding.vue:56-59,72-105,110-112` 使用 `sessionStorage`（`ag.onboarding.progress.v2`），仅恢复 `step===2`，否则回第 1 步。
- **建议**：按服务端/已有配置恢复，或至少使用 `localStorage` 并验证读写失败降级；若只保证刷新不丢，在 PRD 限定“中途关掉”为同标签页刷新；补重新打开场景单测。
- **confidence**：fact

#### PRD-08 [P3] 文档与遗留 UI 口径残留：`concepts.md` 写“团队只看到一个 Boss”；历史条文与死组件保留已废能力术语

- **证据**：`docs/concepts.md:13` 写 CoS“以 Boss 的身份工作，团队只看到一个 Boss”，与 `docs/glossary.md:13`、`docs/collaboration.md:26,35`、`internal/app/cards.go:42-60`、`delivery_replay.go:626-632`（团队只看到 CoS、剥离 `bossAuthored`）矛盾；`docs/collaboration.md:77` 历史 prompt-v7 条文仍写“`issue_update` 不能改 owner”，与 `collaboration.md:60` 相反；`web/src/components/leader/LeaderConfigPanel.vue:509,614` 保留已删的“默认项目”“危险操作需审批”文案且 `web/src` 零引用（实际用 `LeaderConfig.vue`）。
- **建议**：修正 `concepts.md:13`；给历史条文加醒目标注或删除过时规则；清理未引用 `LeaderConfigPanel.vue`（或标注 deprecated）。
- **confidence**：fact

---

### 02 UI 设计（UI-01..21）

统计：**P0 0 / P1 3 / P2 15 / P3 3，合计 21**。

#### UI-01 [P1] 深色模式下设置页局部浅色变量覆盖主题变量，文字/按钮对比度失效

- **证据**：`web/src/styles/settings.css:7-11` 在 `.settings-page` 重定义 `--copper-ink: #8c3f23`、`--sheet-3: #efebe2`（使用处 `settings.css:94,128,279,369,860,898,1003,1031,1039,1069,1094`）；全局深色变量仅在 `web/src/styles/app.css:434-441` 的 `html[data-theme="dark"]`，无设置页深色覆盖；`SettingsPage.vue:442` 包住整个设置页。
- **影响**：深色下 `--copper-ink` 作为激活序号/kicker/按钮 hover 与深色底对比度约 2.39:1；`--sheet-3` 使 `.btn:active` 文字继承 `--ink`（`#efeae0`）对浅底对比度约 1.01:1，开关轨道变亮；明显主题回归。
- **建议**：删掉 `.settings-page` 冲突的局部覆盖或补 `html[data-theme="dark"] .settings-page` 覆盖，统一用全局 token；补深色设置页对比度检查。
- **confidence**：static

#### UI-02 [P1] 四个高频弹窗缺少 dialog 语义、Escape 关闭和焦点陷阱

- **证据**：`web/src/components/leader/CreateLeaderDialog.vue:268-270`、`leader/CreateWorkerDialog.vue:191-192`、`skills/NiumaDialog.vue:197-205`、`skills/SkillEditorDialog.vue:177-179` 根节点仅 `.create-backdrop`/`form.create-dialog`，无 `role="dialog"`/`aria-modal`/`aria-labelledby`/`keydown`/Escape/Tab 循环/焦点归还（`SkillEditorDialog.vue:157-173` 仅初始聚焦）；对照 `IssueEditDialog.vue:52-133,142-144`、`CreateIssueDialog.vue:166` 已有完整模式。
- **影响**：键盘/读屏用户无法识别弹窗、Escape 失效、Tab 穿透到背景，且与已完成弹窗体验不一致。
- **建议**：抽出统一弹窗基础组件/`useModalFocus`（dialog/aria-modal/labelledby/初始聚焦/Tab 陷阱/Escape/焦点归还），四类弹窗复用；补 Escape 与初始聚焦单测。
- **confidence**：static

#### UI-15 [P1] 全局确认框没有备注时焦点不进入弹窗，Escape 失效、Tab 可穿透背景

- **证据**：`web/src/components/ui/ConfirmHost.vue:10-18` 仅尝试聚焦 `[data-confirm-autofocus]`，但只有带 `note` 的 textarea 有该属性（`:57-68`）；Escape 绑定在 backdrop `@keydown`（`:34-39,53`），焦点在背景触发按钮时事件不会冒泡到 Teleport 的 backdrop；无 Tab 陷阱/焦点归还；`ui.confirm(` 共 17 处调用，仅少数带 `note`，覆盖未保存离开、归档/取消 issue、重启/停止/删除等。
- **影响**：最常见的确认/危险操作无法按 Escape 取消、焦点跑向背景、读屏不感知模态，误操作风险增加；这是全局 17 处确认流程的基础弹窗。
- **建议**：打开时优先聚焦 `[data-confirm-autofocus]`，否则聚焦弹窗内首个可聚焦元素；在弹窗容器/document 层处理 Escape；加 Tab 陷阱与关闭后焦点归还；补无备注确认框键盘单测。
- **confidence**：static

#### P2 / P3 清单

| ID | 级别 | 标题 | 证据位置 | 建议（一句话） |
|---|---|---|---|---|
| UI-03 | P2 | 深色模式仍有硬编码白色文字/白底错误层，局部对比度不达标 | `room/RequestCard.vue:660-663`；`docs/BoardView.vue:2703-2712`；`styles/composer.css:172-186`；`styles/app.css:434-441` | 改用主题 token（新增 `--on-copper` 等），错误层改用 `var(--red-soft)`/`var(--sheet)` 组合。 |
| UI-04 | P2 | 多个 CSS 变量未定义：卡片背景变透明、线程输入区 padding 归零 | `RequestCard.vue:594,671`；`DecisionCard.vue:234`；`styles/thread.css:366`；`styles/app.css:1622`；`PersonaTemplatePicker.vue:293`；`PersonaTemplateEditorDialog.vue:208` | 定义 `--sheet-0`/`--sheet-1` 深色值或改用现有 token，`--safe-bottom` 加 fallback，全局排查未定义 token。 |
| UI-05 | P2 | 顶栏连接状态在 idle/connecting 显示「已连接」，首次加载造成假绿 | `App.vue:76-77`；`AppTopbar.vue:140`；`stores/events.ts:46`；`api/sse.ts:121` | `connected` 收窄为 `status === 'live'`，connecting/idle 显示“连接中…”，更新 `sse-status.test.ts`。 |
| UI-06 | P2 | 离线/鉴权失败时连接条仍写「正在重连」且没有可用的手动重试入口 | `ConnectionBanner.vue:11-16,27`；`stores/events.ts:61-72,147-151`；`api/sse.ts:146-152` | 连接条加“重试”按钮调用 `events.restart()`，区分 offline/reconnecting/鉴权失败文案，补 smoke 测试。 |
| UI-07 | P2 | 图片查看器不能左右切换同条消息的其他图，缩略图未按原始比例预留高度 | `ui/MessageImages.vue:24,57-60,102-113,127-133`；PRD `prd.md:2150-2152` | viewer 保存图片数组/索引，支持左右按钮与方向键；缩略图按宽高比预留位置；补单测。 |
| UI-08 | P2 | 聊天长消息超过约 20 行不折叠，无「展开全文」 | `MessageBubble.vue:178-187`；`MessageContent.vue:58-68`；`styles/message-width.css`；PRD `prd.md:2008` | 增加 `line-clamp`/高度测量、渐隐与展开/收起（`aria-expanded`），最新一条不折叠。 |
| UI-09 | P2 | 消息里的 `#11` issue 引用没有自动变成可点击链接 | `web/src/lib/markdown.ts:225-251`；`lib/linkCards.ts:96-114,141`；`messageParts.ts`；PRD `prd.md:2011` | 增加安全的 `#数字` inline 规则与 issue 解析 tooltip/状态，点击走 SPA 路由，解析不到保留纯文本，补 `markdown.test.ts`。 |
| UI-10 | P2 | 代码块只复制不显示语言，PRD 要求的“右上角语言 + 复制”未落实 | `markdown.ts:271-281`；`enhanceMarkdown.ts:69-87`；`styles/app.css:855-858`；PRD `prd.md:2143` | fence 保留规范化语言名，复制按钮旁加非交互语言标签，处理无语言与 mermaid。 |
| UI-11 | P2 | Issue 详情直接编辑区块吞掉键盘 Enter/Space，内嵌链接无法用键盘打开 | `project/IssueDetail.vue:297-301,359-363,897-904,955-962` | keydown 判断 `event.target === event.currentTarget`（或排除 `a, button`）再进入编辑；补键盘冒泡单测。 |
| UI-12 | P2 | Issue 操作失败后的「重试」按钮实际只刷新数据，不会重试原操作 | `IssueDetail.vue:833-839`；`DesktopProjectPage.vue:670`；`useProjectWorkspace.ts:615-623,339-341,651-653,677-678` | 保存失败动作的 retry 闭包供 ErrorBanner 调用，或把按钮改为“刷新”，分离加载与操作错误，补单测。 |
| UI-13 | P2 | CoS 更新正在查看的 Markdown 文档时先清空内容，出现骨架闪烁和阅读位置跳动 | `useProjectWorkspace.ts:732-753`（`:741,748`）；`docs/DocsPanel.vue:298-309,388-397`；PRD `prd.md:2310` | 后台刷新保留旧 `fileContent` 并原位替换，骨架仅首次加载显示；补 SSE 更新单测。 |
| UI-14 | P2 | 仅 query 变化也把 `.main` 滚回顶部（issue 筛选、thread 深链） | `App.vue:148-157`；`useProjectWorkspace.ts:144-153`；`useLeaderRoom.ts:337-356`；`router.ts:156-159` | 滚动重置只监听 path/params 变化，排除 query/hash；页面自行保持筛选/thread 滚动。 |
| UI-16 | P2 | 知识库文件树声明为 tree 但缺少层级/方向键语义，每个节点都是 Tab 停靠点 | `project/KnowledgeTree.vue:208-236` | 改为扁平列表语义，或实现 ARIA tree 的 `aria-level`、方向键/Home/End、roving tabindex；补键盘测试。 |
| UI-17 | P2 | Issue 列表行的 aria-label 覆盖了状态、负责人、任务进度等可见信息 | `project/IssueList.vue:58,59-112` | 移除行 `aria-label`，用可见文本计算可访问名称，必要时 `aria-describedby`/sr-only 补充；补断言测试。 |
| UI-18 | P2 | 模型搜索框与消息输入区缺少可访问名称 | `ui/ModelPicker.vue:142-149,162,166-181,123`；`ui/Composer.vue:908-918`；调用方 `CoSChat.vue:834-837` 等 | 给搜索框与 Composer 显式 `aria-label`/`aria-labelledby`，为 listbox 加 `aria-controls`/`aria-activedescendant`。 |
| UI-19 | P3 | `/projects` 根页与 PRD 的“自动打开上次项目 / 项目设置按钮”要求不一致，需确认口径 | `prd.md:1714,1884,1888`；`DesktopProjectPage.vue:43-49,353`；`useProjectWorkspace.ts:113-125,80,117,563` | 产品确认根页最终形态：保留列表则更新 PRD 并明确“上次看”逻辑去留，按 PRD 则加根路由自动打开/设置按钮。 |
| UI-20 | P3 | Toast 统一 2.6 秒消失且无悬停暂停；toast/加载动画未跟进 reduced-motion | `stores/ui.ts:73-80`；`ToastHost.vue:9-21,26-60`；`Button.vue:41-47` | error/info toast 延长或手动关闭、悬停/聚焦暂停计时；为 toast/spinner 添加 `prefers-reduced-motion` 分支。 |
| UI-21 | P3 | 存在两套分叉的 Icon 实现、未引用组件及与 PRD 相悖的死判断 | `components/Icon.vue`（旧）与 `components/ui/Icon.vue`（新）；`useLeaderRoom.ts:657-663`；PRD `prd.md:2266`；未引用 `CoSRow.vue`/`SitePanel.vue`/`PageStub.vue`/`LeaderConfigPanel.vue`/`KnowledgeFileView.vue` 等 | 合并为 `ui/Icon.vue` 单一源；清理未引用组件与 smoke 测试；删除或对齐 `unreplied` 死逻辑并补测试。 |

---

### 03 代码实现/缺陷（CODE-01..13）

统计：**P0 1 / P1 4 / P2 6 / P3 2，合计 13**。

#### CODE-01 [P0] EventBus 的 Publish 与 SSE 取消存在 send-on-closed-channel 竞态，可让整个 Hub 进程 panic

- **证据**：`internal/platform/events/bus.go:54-64`（锁内拷贝 `subs` 后解锁再发送）、`bus.go:88-96`（`delete` 后锁外 `close(out)`）、`internal/hub/sse.go:113-118`（SSE `Subscribe` + `defer cancel()`）。
- **影响**：SSE 刷新/断线并发任意 `Publish` 即可触发向已关闭 channel 发送 panic；后台 goroutine 无 recover 时整个 Hub 崩溃。
- **建议**：`cancel` 不关闭 channel，或把删除/关闭/发送统一在同一把锁保护下；后台 goroutine 加顶层 recover；补 `-race` 并发 cancel/publish 回归测试。
- **confidence**：高（已核对 `bus.go:54-64,88-96`、`sse.go:113-118`）

#### CODE-02 [P1] updateIssueBy 在事务外读 issue 且在事务内整行覆盖，并发下丢失更新、绕过陈旧归属校验

- **证据**：`internal/app/issues.go:334` 事务外 `GetIssue`、`:347-350` Leader 归属校验基于旧快照、`:451-459` owner 修改、`:533-541` `WithTx` 内直接 `q.UpdateIssue(ctx, r)` 不重读；`internal/infra/sqlite/work_acceptance.go:176-180` 整行 `UPDATE issues SET ...` 无版本/CAS；对照 `issue_owner.go:281-356` 事务内重读，`task_tools.go:57-59,400,681,794,890` 有 recheck 防护。
- **影响**：并发 `issue_owner transfer` 后旧快照把 `owner_agent_id` 写回旧 owner，归属变更被静默回滚；CoS 改 goal 与 Boss cancel/reopen/归档并发会覆盖 `status`/`closed_at`/`acceptance_round`/`archived_at`（已取消被改回 open、归档撤销、任务按陈旧状态收敛）；陈旧授权下 L1 仍写入一次 frame。
- **建议**：`GetIssue`、角色/归属校验、字段校验与写入全部放进同一 `WithTx`（`q.GetIssue` 重读），只更新实际变更列；`UPDATE issues` 增加 `WHERE id=? AND updated_at=?`（或 version）CAS，冲突返回 `CONFLICT`；参照 `task_tools` 增加并发 recheck 测试 hook 覆盖 transfer/cancel。
- **confidence**：高（已核对 `issues.go:325-547`、`work_acceptance.go:176-180`、`issue_owner.go:281-356`、`task_tools.go:25-59`）

#### CODE-03 [P1] agent 启动/停止状态写缺少 CAS 与互斥：并发重复 Spawn、迟到 ack 复活已停/已归档 agent、停止失败仍报成功

- **证据**：`internal/app/agents.go:273-286`（仅凭一次 `GetAgent` 判断，无锁）、`:373-375` 无条件写 `starting`、`:376-402` ack 后无条件写 `idle`、`:384` Spawn 失败无条件写 `error`、`:417-437` `StopAgent` 忽略 `runtime.Stop` 错误仍写 `stopped` 返回成功；`internal/infra/sqlite/agents_rooms.go:115-117` `UpdateAgentStatus` 无前驱条件；`node_broker.go:26-28` ack 超时 3 分钟、`:1312-1350` `autoWakeAgent` 与 `startAgent` 锁不共享；`m7_agents.go:244-265` `DeleteAgent` 先 Stop 再写 archived 且撤销 token；`agent_view.go:365-378` 缺失 token 会重写 `ReplaceAgentToken`。
- **影响**：并发 start 造成重复 Spawn 与 ack 竞争；等待 ack 期间 Stop/Delete 被迟到 ack 覆盖回 `idle`（归档失效、进程用已撤销 token、MCP 全 401）；Stop 失败仍报成功，node 上进程继续跑而 DB 认为已停，reconciler 对 stopped 不再处理（`node_reconciler.go:442-445`）。
- **建议**：每 agent 生命周期锁；所有状态迁移改 CAS（`UpdateAgentStatusFrom` 仅允许预期前驱），Spawn 只允许 `starting→idle`/`starting→error`；Stop 失败返回错误或进入 `stopping` 重试；`archived` 作为终态禁止后续覆盖。
- **confidence**：高（已核对 `agents.go:273-438`、`agents_rooms.go:115-117`、`m7_agents.go:244-265`、`node_broker.go:26-28,1312-1350`）

#### CODE-04 [P1] BossConfigRollback 回滚到不同 runtime 时不清 session/内存会话，且空 model 会清空 agents.model

- **证据**：`internal/app/admin.go:543-587`（`newRuntime := firstNonEmpty(cfg.Runtime, agent.Runtime)`、`newModel := cfg.Model`，事务只 `PutAgentConfig` 与 `UpdateAgentRuntimeModel`）；对照 `agents.go:570-577`（空 model 保留旧值）、`:608-618`（runtimeChanged 清 `session_id`）、`:647-654`（`ForgetSession` + `recordSwitchModelAttempt`）；`agents.go:465-469`、`node_broker.go:1337-1342` 注释说明跨 runtime session 会被新 runtime 拒绝（Claude UUID 给 OpenCode 触发 400 循环）。
- **影响**：切到 runtime B 后再审计回滚到 runtime A 时保留 B 的 session id，下次 start 注入旧 session 复现已修复过的跨 runtime 报错；空 `cfg.Model` 直接写空 `agents.model`；回滚切换 runtime/model 不写 `recordSwitchModelAttempt`，审计缺失。
- **建议**：复刻 `UpdateAgentConfigBy`：空 model 回退旧值；计算含继承后的有效 runtime，runtimeChanged 时事务内 `SetAgentSession("", now)`、事务外 `ForgetSession`，并调用 `recordSwitchModelAttempt`；增加回滚跨 runtime 与旧 session 残留单测。
- **confidence**：高（已核对 `admin.go:543-587`、`agents.go:570-577,608-654`）

#### CODE-05 [P1] delivery 内存合并批次在优雅关闭和站点解析出错时被静默丢弃，已入库消息永久漏投

- **证据**：`internal/app/delivery.go:61-71`（`dispatcher.stop()` 直接清空 `d.batches`，不 flush 不落 pending）、`:358-364`（`resolveSiteRoomID` 任意 `serr != nil` 记日志后丢弃整批 `b.messages`）、`:367-371`（`messageDeliverableTo` 出错时 `continue` 丢弃该消息且不落行）、`:811-820`（`recoverQueuedDeliveries` 仅重放已有 pending DB 行）；`internal/app/app.go:425-447`（Shutdown 调 `dispatcher.stop()`）。
- **影响**：Shutdown 发生在 1 秒合并窗口内时，已写 `messages` 表但未生成 `deliveries` 行的消息永远漏投（游标未推进，recover/hello replay 均不补）；瞬态 SQLite/ctx 错误被误报“无当前站点”并丢整批；单条路由检查出错被跳过且无 pending 记录。
- **建议**：`stop()` 前将未 flush 批次同步持久化为 pending delivery 或同步 flush 等待；区分永久不可投与瞬态错误，瞬态保留批次/落 pending 由 auto-drain/replay；严禁未落 delivery 行前丢弃消息。
- **confidence**：高（已核对 `delivery.go:61-71,355-389,811-820`、`app.go:425-447`）

#### P2 / P3 清单

| ID | 级别 | 标题 | 证据位置 | 建议（一句话） |
|---|---|---|---|---|
| CODE-06 | P2 | nodeBroker 运行时事件 channel 满时静默丢弃 turn.finished/error 等关键事件 | `internal/app/node_broker.go:45,119,722-745`；`runtime_events.go:15,88-90` | 关键事件阻塞背压/优先队列或每 agent 队列，增量文本单独不可靠通道；记录丢弃并触发对账。 |
| CODE-07 | P2 | reconciler 的无 token Cancel 可能取消刚启动的新 turn，且同步动作会阻塞整个对账循环 | `node_reconciler.go:79-94,144-152,411-415,490-496`；`node_broker.go:312-328,26-28,1312-1350` | 使用 digest 的 `TurnToken` 调 `CancelWithToken`（无 token 不取消）；各 agent/node 动作异步/带超时子任务。 |
| CODE-08 | P2 | kb_write/kb_delete 用未规范化路径刷新 FTS，导致重复与陈旧索引；append 非原子且不限制扩展名 | `knowledge_tools.go:311-324,347-356,736-754`；`files/docs.go:170-187,235-248`；`sqlite/m4.go:27-38`；`files/files.go:128`；对照 `knowledge_docs.go:240-250,277` | 入口 `ValidateRelPath`/`filepath.ToSlash` 规范化并统一用于写入/审计/FTS/返回；append 加锁原子读改写；限制扩展名；去掉 `absPath`。 |
| CODE-09 | P2 | normalizeMessageImages 缺少图片访问校验，first-reference-wins 绑定可被任意 agent 用来接管未绑定图片 | `image_pool.go:217-265,267-276,185-207`；`sqlite/images.go:55-62`；对照 `refs.go:222-241` | 传入 actor 对每图调用 `imageAccessAllowed`，仅上传者可引用未绑定图片，已绑定其他房间直接拒绝；补越权测试。 |
| CODE-10 | P2 | 站点变更取消投递与在途发送竞态，可能用 applied 覆盖 failed；取消标记表只增不减 | `delivery_replay.go:374-399,80-93`；`sites.go:411-428`；`delivery.go:632-667,581`；`nodes.go:199-211` | 站点取消与发送/重放共用 per-agent 锁或在 `FinalizeDelivery` 加终态守卫；`deliveryCancelled` 随终态清理或 TTL。 |
| CODE-11 | P2 | max_niuma 限额检查与创建/启动非原子，并发 worker_spawn 可越过限额并留下 created 孤儿占用配额 | `team.go:84-90,202-248,266-293`；`agents.go:319-337,289-313,373-375` | 计数与插入同 immediate 事务/条件校验，超额回滚；`created` 不占运行槽；失败回滚或返回 agent id；`writeAgentFile` 失败补偿。 |
| CODE-12 | P3 | 错误文本与知识上下文按字节截断，可能切坏 UTF-8 | `agent_error_events.go:46-48,94-96`；`last_error.go:55-57`；`knowledge_tools.go:258-263` | 按 rune 边界截断并统一用 rune 计数；修正 `kb_context` 截断后 `files` 与实际内容不一致。 |
| CODE-13 | P3 | 若干只增不减的内存状态与未结束 span | `internal/hub/server.go:54-55,373-380`；`delivery_replay.go:80-93`；`turns.go:241-250,109-110,129-134`；`tools.go` `rateWindows` | MCP session 加 TTL/LRU；`deliveryCancelled` 清理；`noteTurnSpan` 覆盖前结束旧 span；`rateWindows` 随归档清理。 |

---

### 04 Runtime / Node / 适配器（RT-01..20）

统计：**P0 0 / P1 5 / P2 10 / P3 5，合计 20**。

#### RT-01 [P1] DSH 旧连接 `detachConn` 会失败新连接的在途请求并伪造 disconnected，且旧连接可重新接管

- **证据**：`internal/runtime/supervisor.go:872-885`（`detachConn`）、`:889-900`（`attachConn`）、`:112-127`（`handleDSHFrame` ready 分支）；`internal/runtime/manager.go:752-759`（连接 reader 退出无条件 `c.sup.detachConn(c)`）。
- **影响**：新连接 `attachConn` 关闭旧连接后，旧 reader 退出调用 `detachConn(old)`，只保护了不清空 `s.conn`，却仍广播假 `disconnected` 并把新连接在途 `deliver`/`cancel` pending 全部失败为 `DELIVER_TIMEOUT`，Hub 重试可能造成重复 turn；旧连接迟到帧/ready 会再次 `attachConn(old)` 踢掉新连接，并并发写无锁 `retryableTimeoutStreak`（`supervisor.go:82,1004-1006`）。
- **建议**：`detachConn` 仅在 `s.conn == conn` 时清空、emit disconnected、failPending；`handleDSHFrame` 入口校验连接仍是当前连接（首次握手除外），ready 仅允许当前连接或显式顶替并关闭旧连接；per-agent reader 状态加锁或保证单 reader。
- **confidence**：high（已静态核对；未跑真实重连复现）

#### RT-02 [P1] Node `state.json` 并发写共享 `.tmp` 且锁外快照可回退，重启后 seq/session 回退导致重复投递

- **证据**：`internal/node/executor.go:1330-1374`（`persistState` 锁内仅拷贝到局部 `p`，解锁后在 `:1364-1372` 固定写 `state.json.tmp` 再 rename）；并发调用者 `executor.go:1568-1570`（`observeEvent` 事件循环）、`:1153-1155,945,1200,1483`（per-agent worker）、`:548-550`（`StopAll`）。
- **影响**：同 agent worker 与事件循环/`StopAll` 同时写同一 tmp 文件可能 rename `ENOENT`/读到半截混合 JSON/留旧内容；锁外写盘顺序不受锁约束，旧快照可在新快照后覆盖导致 `state.json` 回退，Node 重启后 `lastAppliedSeq` 回退，Hub 重放同一个 seq，Node 再次 `Manager.Send` → 重复 turn/消息，破坏 M6.5 “at most once”；session 回退同理。
- **建议**：per-agent（或全局）state 写序列化，同一临界区完成快照 + 唯一临时文件名（`os.CreateTemp`）+ rename，或用单调版本号拒绝旧快照覆盖。
- **confidence**：high（已静态核对；未构造竞态复现）

#### RT-03 [P1] `turn.finished.usage` 只有 OpenCode 产出，Claude/Codex/Pi/DSH 的 `token_usage` 恒为 0

- **证据**：消费端 `internal/app/runtime_events.go:42-55` 已读 `ev.Usage`；唯一生产者 `internal/runtime/adapters/opencode/opencode.go:1557-1559`；Claude `claude.go:66-84` 的 `claudeEvent` 无 `usage` 字段（CLI `result` 自带 `usage`/`modelUsage`）、`:1143-1151` `turn.end` 无 `usage`；Codex `codex.go:1069-1108` `onTurnCompleted` 不写 usage 也未处理 usage 通知；Pi `pi.go:672-689,705-721` 不写 usage；DSH `plugins/dsh/lib/host-bridge.js:703-716` `turn/end` 无 usage。
- **影响**：Claude/Codex/Pi/DSH agent 运行后 H-19 引入的 `agent_token_usage`/turn record usage/MCP `token_usage` 返回 0；按 runtime 的用量观测与 Agent 自查系统性失真（看起来像 0 token）。
- **建议**：按各 runtime 真实协议补齐 usage 并由 adapter 放进 `turn.end.data.usage`（Claude `result.usage` 含 cache_read/cache_creation；Codex token usage 通知/turn 结果；Pi 消息 usage 或会话累计差值+持久化；DSH `turn/end` 带 usage）；为各 adapter 补 usage 契约测试；文档不要把该功能写成“所有 runtime 已支持”。
- **confidence**：high（已 grep 全仓确认；未跑真实 CLI 校验字段）

#### RT-04 [P1] Codex `error` 通知的 `willRetry:true` 被当不可恢复 error，瞬时可重试错误把 Agent 钉死在 error

- **证据**：`internal/runtime/adapters/codex/codex.go:1188-1207`（解析 `willRetry` 但只放 data，仍发 `error` 事件，无 `retryable`）；`internal/runtime/supervisor.go:1034-1072`（`error` 分支只读 `data["retryable"]` 默认 false，`ErrorRecoverable=false`）；`internal/domain/agents/agents.go:80-81`（`error` 只能转 `starting/stopped/archived`）。
- **影响**：Codex app-server 流式失败先发 `willRetry:true` 再自行重试，adapter 把 agent 写成 `error`；之后即使重试成功 turn 完成，`turn.started`/`turn.finished` 触发的 `running`/`idle` 不在 `error` 合法迁移中（`agents.go:63-86`），Agent 被钉死 `error`，自动投递/唤醒（`autoWakeStatus` 不含 error）全部拒绝，需人工 retry/restart。
- **建议**：`willRetry=true` 不发 `error` 事件（或发 `retryable:true` 非终态信号/进度），仅 `willRetry=false` 发不可恢复 error；核对 Pi `agent_end willRetry` 语义；补 codex fake 测试。
- **confidence**：high（已静态核对；未真实复现）

#### RT-05 [P1] runtime 崩溃后自动重启成功，但 Hub 状态 / Node `turnActive` 不收敛（stuck running/error、永不 idle sleep）

- **证据**：`internal/runtime/supervisor.go:419-457`（`runOnce` 失败后仅 `failPending`、`setState(Spawning)`、`emit(EventStatus{Status:"restarting"})`，不补发 `turn.finished`）、`:571-608`（重启后 `handleReady` 因 `readyOnce` 已用只发 `EventStatus{Status:"ready"}`，非 `EventReady`）；`internal/app/agents.go:102-117` + `internal/domain/shared/types.go:69-78`（`restarting`/`ready` 映射为空，DB `running` 不收敛到 `idle`；若崩溃路径发 terminal error，如 Codex `RUNTIME_EXITED`、Pi `onChildExit`、OpenCode `handleServerExit`，DB 变 `error` 后即使重启成功也不接受投递）；`internal/node/executor.go:1532-1558`（`observeEvent` 只在 `EventTurnStarted`/`EventTurnFinished`/`EventFatal` 维护 `turnActive`，崩溃重启过程不处理，`turnActive` 永久 true，`maybeArmIdle`（`:1400`）/`runIdleSleep`（`:1451`）要求 `!turnActive` 导致永不 idle sleep；`HealthDigest`/`Snapshot` 一直 busy）。
- **影响**：turn 进行中 driver/外部进程崩溃并成功重启后，Hub DB 仍 running 或 error，Node 认为 turn 活跃，不再自动休眠，健康/工作指示错误，严重时 Agent 停摆需人工恢复。
- **建议**：`runOnce` 返回错误时合成 turn 终止或明确状态事件（`turn.finished reason=error` + 可自动重启时发可恢复 `stalled` 而非终态 error）；非首次 `handleReady` 触发 Hub 状态收敛/重算；Node `observeEvent` 在 `EventStatus error/stalled/fatal/restarting/ready` 按后端 State 校正 `turnActive`；adapter 崩溃发出但会被 supervisor 自动重启的错误不要标成不可恢复 terminal。
- **confidence**：medium-high（已静态核对；未跑真实崩溃重启）

#### P2 / P3 清单

| ID | 级别 | 标题 | 证据位置 | 建议（一句话） |
|---|---|---|---|---|
| RT-06 | P2 | Codex 子进程未 `Setpgid`，`kill(-pid)` 失效，崩溃/杀进程时子进程树泄漏 | `codex/codex.go:515-537,312-325,332-341`；`runtime/manager.go:853-863`；对照 `claude.go:642`、`pi.go:460`、`opencode.go:855`、`dsh.go:307` | 设置 `SysProcAttr{Setpgid:true}` 并核对所有 `Kill(-pid)` 调用点；补进程组测试。 |
| RT-07 | P2 | in-process driver reader 遇 >8MiB 行或读错误静默退出，supervisor 不知情，Agent 卡死 | `adapterproto/adapterproto.go:219-243`；`runtime/driverproc.go:242-257,146-186`；`codex.go:1242-1248`、`claude.go:1017-1023,1137-1139` | reader 退出视同 driver 失败（cancel/failPending/重启）；截断/限制事件大文本；统一上报 scanner 错误。 |
| RT-08 | P2 | Claude 旧进程 stdout 行未按进程代际隔离，cancel/超时后旧 `result` 可提前结束新 turn | `claude/claude.go:566-668,671-686,981-993,1155-1165,1226-1233,1048-1111`；对照 `:1168` gen 检查 | stdout 行带进程 gen，`handleClaudeLine`/`handleClaudeResult` 丢弃旧 gen 行，旧进程退出前不复用其输出。 |
| RT-09 | P2 | DSH unix socket 写无 deadline，`stop`/`Close` 可能永久阻塞；`Close` 不主动关活跃连接 | `runtime/manager.go:688-695,491-520`；`runtime/dsh.go:215,259-265`；`supervisor.go:750-760` | 每次写设置 `SetWriteDeadline`（按 ctx/RequestTimeout）；stop 写帧短超时不阻塞；`Manager.Close` 主动关闭活跃 `dshConn`。 |
| RT-10 | P2 | Node 图片落盘走 `MkdirAll`+`Rename` 跟随 symlink，agent 可把写入重定向到 workspace 外 | `internal/node/images.go:87-121,46-83`；对照 `tool_output.go:162-192,354-372` | 复用 `os.Root`/`ensurePrivateRootDir` 模式写图片，禁止 images 目录及组件为 symlink；加图片保留策略与下载超时。 |
| RT-11 | P2 | `handleReady` 绕过终态守卫，迟到的 ready 可把 stopped/crashed supervisor 复活为 idle | `supervisor.go:511-521,571-598`；`manager.go:295-301` | `handleReady` 走 `setState`/终态守卫并检查 `stopping`，与 stop 串行化；`Spawn` 校验 alive supervisor 有有效运行代。 |
| RT-12 | P2 | `Manager.Spawn` check-then-act 并发可建两个 supervisor；alive 时静默忽略新 spec/session | `runtime/manager.go:295-309`；`driverproc.go:31-80`；`internal/node/executor.go:919-944` | `Spawn` 加 per-agent 单飞锁/占位 supervisor，冲突返回明确错误或先 stop；比对 spec 关键字段决定 reuse/restart；Node `handleStart` spec 变化显式处理。 |
| RT-13 | P2 | OpenCode 在事件循环里同步 `postPrompt`（30s，`context.Background`），阻塞 cancel/timeout/stop，超时预算 > Hub/Manager 20s | `opencode/opencode.go:1137-1142,1418-1434,1238-1247,1163-1190`；`node_broker.go:29-30`；`manager.go:228-230` | 改为异步 goroutine 回投结果、ctx 可取消、超时 ≤ 上游 ack 预算；明确 prompt 幂等键。 |
| RT-14 | P2 | Codex 可重试 TURN_TIMEOUT 后紧跟 `interrupted` 的 `turn.end`，把 supervisor 连续超时计数清零，永不升级 | `codex/codex.go:629-651,1069-1108`；`supervisor.go:1001-1006` | timeout 结束事件带明确 timeout 标记或不按 `reason` 字面值清零 streak；补 conformance 覆盖“超时后 interrupted 三次升级”。 |
| RT-15 | P2 | Reconciler 自动取消走无条件 `runtime.Cancel`，未绑定 turn token，可能取消新 turn | `node_reconciler.go:490-496`；`internal/node/executor.go:1251-1271,1223-1249`；`node_broker.go:324-328`；`nodewire/nodewire.go:215-225` | 在 `AgentDigest` 增加 `TurnToken`/`TurnRev`（或从 broker projection 取），改 `CancelWithToken`；无 token/旧节点不自动 cancel。 |
| RT-16 | P3 | `nodeBroker.CancelTurn` 丢弃 ack 的 `Cancelled` 字段，永远返回 `cancelled=true` | `node_broker.go:308-317,339-373`；`executor.go:1223-1249`；`dsh.go:719-721`；`supervisor.go:713-732`；`delivery_interrupt.go:394-400` | `controlCommandToken` 返回 ack，`CancelTurn` 解析 `Cancelled`（false 必须返回 false）；补单测。 |
| RT-17 | P3 | Pi 会话 hint 文件 + 退化到固定 `--session-id <agentId>`，reset-session 可能恢复旧会话 | `pi/pi.go:362-379,381-402`；`app/m7_agents.go:84-91` | hint 按 `SessionID` 校验/清理，空 session 生成随机 id 而非 AgentID 常量；真实 Pi 上跑 reset-session 两轮 smoke。 |
| RT-18 | P3 | Node Executor 对未校验/未知 agentId 先建队列与常驻 worker，且 `e.queues`/`e.agents` 从不回收 | `executor.go:585-633,748-769` | `Dispatch` 解析后先校验 agentId 格式/归属再入队；worker 空闲回收并删除 map entry。 |
| RT-19 | P3 | Manager / Node Executor / Hub broker 三层事件通道满即静默丢弃（含 turn.finished） | `runtime/manager.go:258-269`；`executor.go:1492-1501`；`node_broker.go:741-745` | 控制面关键事件与可丢进度事件分级；关键事件阻塞带背压/持久重放，丢弃触发快照对账并打 error 指标。 |
| RT-20 | P3 | 平台：整个 runtime/node 依赖 unix `Setpgid`/`syscall.Kill` 且无 build tag，Windows 不可编译且未声明 | `runtime/manager.go:824-863`；各 adapters；`runtime/dsh.go:307`；`node/update.go:60` | 文档明确仅支持 darwin/linux，或抽平台实现加构建矩阵/build tag 清晰报错。 |

---

### 05 性能·安全·可靠性（SEC-1..7、REL-1..5、PERF-1..6）

统计：**P0 0 / P1 6 / P2 10 / P3 2，合计 18**。

#### SEC-1 [P1] 官方部署以 root 运行 Hub、本地 Node 和所有 Agent runtime

- **证据**：`deploy/agent-groups-hub.service:8-13`（`User=root`、`Group=root`、`HOME=/root`、`AG_NODE_WORKSPACE_ROOT=/var/lib/agent-groups/workspaces`）；`cmd/agent-groups/localnode.go:64-66`（Hub 派生子进程 `agent-groups node run`，同 OS 用户）；`claude.h:627-643`、`codex/codex.go:515-538`、`opencode/opencode.go:844-869`、`pi/pi.go:445-467` 在 Node 进程内再派生真实 agent CLI；`SECURITY.md` 明确 leader/niuma 默认 `danger-full-access`；`scripts/deploy.sh` 默认 root SSH/root 服务。
- **影响**：agent shell/工具调用/prompt injection 以 root 执行，可读写 `/root/.ssh`、系统文件、其他用户数据，Host 级 bypass 爆炸半径扩大到整台主机；`HOME=/root` 还会让 runtime 回退读取 root 全局凭据目录。
- **建议**：拆专用非 root 用户（至少 `agent-groups` 运行 Hub/Node，数据目录、Node 数据目录、workspace 归其所有；Node 与 Hub 可再分用户）；systemd 加 `User=`/`ProtectSystem`/`NoNewPrivileges`/`PrivateTmp` 等基础加固；不要在 root `HOME` 下运行 runtime；部署脚本不默认 `root@`；若产品决策确为 root，须在 `SECURITY.md` 明确风险与限制。
- **confidence**：high

#### SEC-2 [P1] Boss token 进入 URL query：SSE 每次连接都带 `?token=`，且服务端所有路由都接受 query token

- **证据**：`web/src/api/sse.ts:127-136`（同时设 `Authorization` 头并在 query `params.set('token', authToken.value)`）；`internal/hub/server.go:270-282` `bearerToken()` 无 `Authorization` 时回退 `r.URL.Query().Get("token")`，中间件覆盖 Boss API、图片下载、节点分发与 SSE 全部路由；`SECURITY.md` 要求外部访问不记录 Authorization、token 不进日志；`deploy/preview/preview.sh:296-299` 还把含 token 的截图/状态保存到远端 `state/*.env`。
- **影响**：Boss 每次打开 UI，SSE 重连就把长期 Boss token 放进请求行，Caddy/Nginx/CDN/Sentry/浏览器网络导出/企业代理记录 URL 即明文落盘，也易通过复制 URL/日志扩散；服务端还允许 POST 等写接口使用 `?token=`，任何 URL 日志即完整 Boss 凭据；SSE 已用 fetch+Authorization，无需 query token。
- **建议**：客户端 SSE 去掉 query token（保留 `Authorization` 头）；服务端 `bearerToken()` 只从 `Authorization` 读取（如确需兼容，仅对 `GET /api/v1/events` 接受一次性短时 ticket，不接受长期 Boss token）；访问日志禁止记录 query/Authorization；preview state 文件权限收紧 0600。
- **confidence**：high

#### SEC-3 [P1] auto-git 把 `obs/traces.jsonl`、`obs/metrics.jsonl` 和 `node-dist` 二进制提交进数据目录 git

- **证据**：`internal/infra/autogit/autogit.go:25-39` 的 `.gitignore` 只有 `logs/`、`workspaces/`、`/agents/`、`tmp/`、`cache/`、`/images/`，无 `obs/` 与 `node-dist/`；`:275-283` 每次 debounce 提交执行 `git add -A`；`internal/platform/obs/tracer.go:48` 写 `<data>/obs/traces.jsonl`；`internal/app/metrics.go` 写 `<data>/obs/metrics.jsonl`；`scripts/deploy.sh:105-123` 把 node 二进制发布到 `<DATA_DIR>/node-dist/<version>/`；`docs/architecture.md:104` 明确写 obs 等不进 git。
- **影响**：任意 auto-git 触发都会 stage 持续增长的 trace/metrics 与 `node-dist` 二进制，仓库体积与本地 `.git`/部署前 tar 备份膨胀；运行时 trace/运维元数据进入 git 历史且无清理路径；修复 `.gitignore` 只影响新仓库，已有仓需迁移。
- **建议**：`ignoreFile` 增加 `/obs/`、`/node-dist/`（必要时 `*.tmp`/`*.partial`）；`repairGitignore` 修复已有仓库；增加 auto-git 测试断言 obs/node-dist 永不进入提交；部署脚本考虑把 node-dist 放到数据目录外或明确排除。
- **confidence**：high

#### REL-1 [P1] 优雅关闭路径失效：SSE 阻塞 10s 预算，本地 Node/runtime 被 SIGKILL 成孤儿进程

- **证据**：`cmd/agent-groups/main.go:209` `signal.NotifyContext` 的 `ctx`，`:229-232` 传给 `startLocalNode`；`localnode.go:64` 用 `exec.CommandContext(ctx,...)` 启动 Node（ctx 取消时 Go `Process.Kill()` SIGKILL），`:94-97` defer 再次 `cmd.Process.Kill()`；`node.go:146-158` 的 SIGTERM handler 与 `exec.Close()` 无法执行；agent CLI（`claude.go:642`/`opencode.go:855`/`pi.go:460` 有 `Setpgid:true` 但无 `Pdeathsig`；`codex.go:515-538` 无 `Setpgid`）在 Node 被杀后成为孤儿；`main.go:245-251` 先 `httpSrv.Shutdown(10s)`，`internal/hub/sse.go:138-170` SSE handler 只在 `r.Context().Done()`/连接断开时返回，活跃 SSE 阻塞到超时，之后共用已过期的 `shutdownCtx` 调 `application.Shutdown`；`internal/app/delivery.go:61-71` `dispatcher.stop()` 直接清空未 flush 批次。
- **影响**：重启/部署时大概率有 SSE 在连：每次等满 10s 被强杀；`application.Shutdown` 拿不到剩余时间，后台循环/DB 关闭不等待完成；本地 Node 被 SIGKILL，运行中的 agent CLI 成孤儿（可能继续占端口/写 workspace/持锁），未完成回合丢失且 H-18 不会自动续跑；合并窗口内已落库未生成 delivery 行的消息批次被丢弃（另见 CODE-05）。
- **建议**：SSE 纳入可取消 base context，shutdown 时先广播结束再等待；HTTP 与 app shutdown 分配独立充足预算；不要用信号 ctx 作子进程 `CommandContext`，显式优雅停止 Node 并等待（5–10s），必要时 `Pdeathsig`/进程组清理；`dispatcher.stop()` 前持久化 pending delivery 或等待 flush；对齐 systemd `TimeoutStopSec`。
- **confidence**：high

#### REL-2 [P1] 部署备份与回滚不可靠：活库 tar、包含整个 workspaces/node-dist/images、schema 升级后回滚必然启动失败

- **证据**：`scripts/deploy.sh:35` 在旧 Hub 运行时直接 `tar -czf /var/backups/agent-groups/data-<STAMP>.tgz` 整个 `DATA_DIR`（含 `hub.db`、`-wal`/`-shm`，无 SQLite backup API，未停服务/`VACUUM INTO`）；同一 tar 打包 `deploy/agent-groups-hub.service:12` 的 workspaces、`images/`、`node-dist/`，同机仅保留 10 份；`deploy.sh:68-76` 健康检查失败只回滚 `current` 符号链接并 restart，不恢复数据快照；`internal/infra/sqlite/version.go:108-110`、`db.go:143-148` 新版本应用 migration 后旧二进制遇到 `schema vN > supported` 直接拒绝启动；`docs/architecture.md:36,104` 说明 DB 不在 auto-git、无备份功能。
- **影响**：一旦 release 追加 migration（v101+）且健康检查失败/上线后严重问题，回滚旧二进制但旧版拒绝打开新 DB，服务起不来，需人工解压 tar；活跃 WAL 普通 tar 非原子快照可能损坏/丢事务；备份体积含 workspaces/二进制/图片/obs，同盘保留 10 份有三磁盘/时长风险，tar 失败（`set -e`）直接中断发布。
- **建议**：用 SQLite 在线备份 API（`VACUUM INTO`/`.backup`）在停写或一致读事务下生成 `hub.db` 快照，单备份 `config.toml`、`knowledge/`、`projects/` 等；排除 `workspaces/`、`node-dist/`、`obs/`、`images/`（按需另备）；回滚策略与 migration 策略绑定（expand/contract、双写或自动恢复快照并验证）；把备份/恢复做成可测试脚本并定期演练；部署期间停服务/短暂冻结写入。
- **confidence**：high

#### REL-3 [P1] 日志/trace 无界增长且 `obs.enabled=false` 仍写 trace；每请求同步打开/关闭 trace 文件

- **证据**：`cmd/agent-groups/main.go:168-177` 无论 `cfg.Obs.Enabled` 真假都无条件 `obs.NewTracer(dataDir)`；`internal/platform/obs/tracer.go:46-56` `AlwaysSample` + `SimpleSpanProcessor`，`:163-193` 每次导出 `os.OpenFile(O_APPEND)` 写后关闭；`internal/hub/server.go:484-500` 每个 HTTP 请求（含静态/SSE 握手）建 span；`internal/app/maintenance.go:51-53,128-146` `cleanFilesByAge` 仅按 mtime 删 7 天前文件，而 `obs/traces.jsonl`、`metrics.jsonl` 持续 append mtime 永远新鲜永不删；`records.go:29-50` 写 `logs/turns/<agent>/<date>.jsonl`，维护只扫 `tmp/` 与 `obs/` 从不清 turns；`localnode.go:51-58` Node stdout/stderr 追加 `logs/node.log` 无轮转；`deploy/preview/entrypoint.sh:16-30` 设 `obs.enabled=false` 但 tracer 仍写 trace。
- **影响**：长时间运行实例的 trace/metrics/turns/node.log 无限增长直至磁盘满导致 SQLite 写入/日志/上传失败；每请求/工具调用/回合在请求线程同步 open+write+close 全局锁文件，延迟随并发放大；预览实例违背“quiet”配置。
- **建议**：tracer 遵循 `cfg.Obs.Enabled`（或独立配置）；改 `BatchSpanProcessor` 或常驻句柄 + 按大小轮转与总量上限；为 `obs/`、`logs/turns/`、`logs/node.log` 增加按大小/天数/总容量清理（参考 `RotatingWriter`）；`logs/turns` 按日期删除；`maintenance.go` 不只看 mtime。
- **confidence**：high

#### P2 / P3 清单

| ID | 级别 | 标题 | 证据位置 | 建议（一句话） |
|---|---|---|---|---|
| SEC-4 | P2 | 缺少安全响应头/CSP；长期 Boss token 存 localStorage，页面仍有两处 `innerHTML` 注入面 | `ui/MarkdownView.vue:75`；`lib/enhanceMarkdown.ts:155`；`ui/Composer.vue:350,363`；`api/auth.ts:15-20`；`internal/hub/static.go:47-85`；`deploy/Caddyfile` | 加 CSP/nosniff/Referrer-Policy/frame-ancestors；草稿不直接 `innerHTML`；mermaid 输出 DOMPurify/SVG 白名单；考虑短期 session token。 |
| SEC-5 | P2 | MCP `initialize` 每次分配 session 且永不清理，session 绑定可被省略 | `internal/hub/mcp.go:53-62,45-50`；`server.go:374-379,382-397`；`app/tools.go:136-153` | sessions 加 LRU/TTL/每 agent 上限或复用；`initialize`/`tools/list` 限流/并发上限；明确是否强制绑定，否则移除内存表。 |
| SEC-6 | P3 | `token.Generate` 忽略 `crypto/rand.Read` 错误 | `internal/platform/token/token.go:37-40` | 检查 `rand.Read` 错误并返回 error/panic，长度不足补读或失败。 |
| SEC-7 | P3 | HTTP Server 只设 `ReadHeaderTimeout`，缺少 body 读超时/空闲超时 | `cmd/agent-groups/main.go:219-223`；`internal/hub/server.go:90,436-446` | 非流式请求加 `ReadTimeout`/`IdleTimeout` 或 `TimeoutHandler`，`/nodes/join` 限流，SSE 路由独立处理写超时。 |
| REL-4 | P2 | Node 自更新没有备份与回滚/健康检查，坏版本会把远程 Node 变砖 | `internal/node/update.go:150-166,118-125` | 安装前保留 `.prev`（版本目录+符号链接），启动失败/未能连 Hub 自动回退；提供 `ag node update --rollback` 与旧 artifact。 |
| REL-5 | P2 | Node → Hub 运行时事件在队满时被静默丢弃（含 `turn.finished`/`fatal`） | `node_broker.go:45,118-119,741-745`；`runtime_events.go:15-31,41-79` | 控制类事件与流式 `turn.text` 分流/持久重试；text 合并限流；队列满时关键事件背压或持久化并在重连后重放。 |
| PERF-1 | P2 | `hub_search` 聊天搜索全量扫描所有可见房间，逐条消息做可见性/作者查询并累积全部命中 | `internal/app/hub_search.go:193-242,205,213,217-240,237-240,355-392`；`office_routing.go:350-365,19-37,75-136`；`rooms.go:32-45`；`files/docs.go:432-503` | 消息建 FTS5/倒排并下推可见性过滤，早停；请求内缓存房间角色/thread follower；批量作者；限制文档遍历/预算。 |
| PERF-2 | P2 | Agent/Room 列表接口 N+1 与全量未读扫描，消息/卡片装饰逐条查库 | `app/agents.go:223-231`；`agent_view.go:295-356,317-320`；`office_routing.go:372-407`；`admin.go:325-347`；`rooms.go:76-94,281`；`cards.go:36-40`；`request_decisions.go:723-773` | 未读数下沉 SQL 聚合/游标增量；列表批量 IN 查询/预加载；决策状态按消息 ID 批量查询；缓存或分页返回。 |
| PERF-3 | P2 | 事件总线按条数而非字节数保留完整消息载荷，SSE 订阅缓冲放大内存；每个订阅者每条事件查库 | `platform/events/bus.go:40-65`；`hub/sse.go:113,120,145`；`app/rooms.go:528`；`app/tools.go:846`；`domain/rooms/rooms.go:18,209`；`admin.go:363-389` | ring/订阅改为字节预算或只存事件 ID+元数据；限制 SSE 连接/缓冲；可见性判断前置或缓存；大消息只发摘要+`messageId`。 |
| PERF-4 | P2 | `audit_log` 缺少 `target` 索引且全库审计/历史表无保留策略 | `sqlite/schema.sql:281-293`；`sqlite/m7.go:81-86,91-113`；`app/maintenance.go` | 增加 `audit_log(target, id DESC)` 及覆盖索引；制定审计/消息/事件保留或归档策略；清理未使用 `outbox` 表或注明用途。 |
| PERF-5 | P2 | `kb_index` 在单个 immediate 写事务里重建整项目 FTS；自由文档搜索每次全树读文件 | `app/knowledge_tools.go:376-421`；`sqlite/m4.go:13-24`；`sqlite/db.go:44`；`files/docs.go:432-503` | 按文件分批/增量 upsert，重建读快照后短事务替换；限制项目索引规模/时间预算；自由文档建轻量索引/缓存与遍历上限。 |
| PERF-6 | P2 | 前端聊天图片 object URL 缓存与按房间消息状态无界增长；首屏 JS 包较大 | `web/src/lib/chatImages.ts:136-169`；`app/image_pool.go:27`；`stores/rooms.ts:63`；`web/dist/assets/index-8UlKmoIt.js` | 图片缓存改 LRU 并在淘汰/卸载 `URL.revokeObjectURL`；消息按房间设上限/虚拟滚动；路由懒加载拆分主包。 |

---

### 06 面向 Agent 分析（AG-01..16，增量）

统计：**P0 0 / P1 3 / P2 9 / P3 4，合计 16**。

#### AG-01 [P1] 请求卡片发送时不校验目标字段 → 静默“死请求”不进 `work_overview`、批准必失败

- **证据**：`internal/app/tools.go:582` 只调 `rooms.ValidateSayBatch`；`internal/domain/rooms/rooms.go:103-120,161-267` 仅校验 request kind/body/角色/接收方；`internal/app/request_decisions.go:562-632` 只解析 recipient/decision；目标校验只在批准时（`internal/app/work_decisions.go:169-204,333-360`）与只读投影时（`internal/app/pending_requests.go:133-142` 校验失败直接 `continue` 跳过；`internal/app/work_overview.go:185-213`）。
- **影响**：Leader 发 `final_rollup` 少写/写错 `issueIds` 或放入别的 Leader 的 issue，Niuma 发 `handback` 写错 `taskId` 或先把 task 置 done，`room_say` 都成功；请求在房间显示 pending 但 CoS 的 `work_overview` 永远看不到，双方无通知（Leader 一直等、CoS 以为无事可做），直到 approve 才报错且多无 hint。典型空转来源。
- **建议**：`room_say` 发送时复用 `validateRequestMessageForDecision`（按 kind 校验 taskId 归属/状态、issueIds 非空且归属作者/未完成、proposal 字段与 projectId 可解析），不通过返回 BAD_ARG/CONFLICT + 可执行 hint；或在 `work_overview` 列出无效待裁请求及原因；补测试。
- **confidence**：high

#### AG-02 [P1] notice payload 的 `hint` 与结构化字段从未给到 Agent（H-5/H-6 的修复对 Agent 不可见）

- **证据**：`internal/app/agent_error_events.go:193-207`、`internal/app/delivery_visibility.go:84-96` 把 `hint` 写入 notice payload；但 `internal/app/notices.go:23-26,54-61,249-265` 只把 `payload.message` 渲染成一行 `system []string`，`internal/app/tools.go:962-969` 的 `notice_list` 只返回 `noticeSummary`；idle push 也用 `built.text()`（`notices.go:291,532-547`）；`internal/app/notices_t3b_test.go:400-440` 固定了该单行形态。
- **影响**：CoS 看到 `agent.error` 只有“X 出错了：模型 Y 不可用”，看不到“agent_update 换 model 再 agent_start”；发送方看到 `delivery.failed` 只有“X 未收到消息：…”，看不到 `agent_start`/`delivery_requeue` 提示；`work.changed` 的 `issueId`/`url`/`projectId` 同样丢失；Agent 只能猜下一步，H-5/H-6 文案修复落空。
- **建议**：`notice_list` 与 push 的 system 项返回结构化对象（`kind`/`message`/`hint`/`issueId`/`url`/`deliveryId`/`agentId` 等），或至少把 `hint` 拼入展示行；加“notice hint 可达”测试（覆盖 `notice_list` 与 push 文本断言）。
- **confidence**：high

#### AG-03 [P1] `worker_config` schema 的 `projectId`、`inherit` 被静默丢弃（参数名与存储字段不一致）

- **证据**：`internal/app/team.go:34-45` 声明 `projectId`、`inherit`；`toolWorkerConfig`（`team.go:579-609`）把除 `agentId` 外所有键原样作为 patch 交给 `WorkerConfigPatch`（`team.go:338-385`）；Config JSON 字段名是 `defaultProjectId`/`inheritLeaderConfig`（`internal/domain/agents/config.go:97-99`）；`Decode`（`config.go:121-135`）用 `json.Unmarshal` 忽略未知键；`MergeConfig`（`agents.go:125-147`）把未知键照抄进 `after` 并落库。
- **影响**：Leader 调 `worker_config {"agentId":…,"projectId":"proj_x"}` 返回成功且返回 config 里能看到 `"projectId":"proj_x"`，但有效 `DefaultProjectID` 没变；`inherit` 同理。Leader 以为改了 niuma 所属项目/继承关系，实际没变且无报错。
- **建议**：handler 映射 `projectId`→`defaultProjectId`、`inherit`→`inheritLeaderConfig`（对齐 `worker_spawn` 的 `WorkerCreateInput`），或 schema 改为实际字段名；Config 解码对未知键返回 BAD_ARG；补每个 schema 字段的行为测试。
- **confidence**：high

#### P2 / P3 清单

| ID | 级别 | 标题 | 证据位置 | 建议（一句话） |
|---|---|---|---|---|
| AG-04 | P2 | `agent_update`/`worker_config` 的 merge patch 是浅合并且静默接受未知键：`permissions` 部分更新会清空兄弟权限，`maxNiuma`/snake_case 静默无效 | `domain/agents/agents.go:125-147`；`config.go:121-135,66-82,335-378`；`app/agent_tools_m7.go:324-378,49-50` | `permissions` 做对象级深合并；未知 config 键返回 BAD_ARG（附允许键）；`agent_update` schema 补 `maxNiuma`/`allowCreateNiuma` 或明确走 `permissions`；补测试“改 maxNiuma 保留 allowCreateNiuma=false”。 |
| AG-05 | P2 | `room_say` 非严格解码：`room`（`room_read` 的参数名）、camelCase `replyTo` 被静默忽略，消息落到当前 site 房/主对话；content 类型错误暴露 Go 类型名 | `app/tools.go:552-554,246-254,46`；`domain/rooms/rooms.go:34-42`；`domain/shared/types.go:669-677` | `room_say` 改 `decodeArgsStrict` 并接受 `room` 别名与 `replyTo`（或未知键报 BAD_ARG+hint）；content 非数组给可执行错误示例。 |
| AG-06 | P2 | `delivery_requeue` hint「enter the delivery room first」对 CoS 不可执行且指错对象 | `app/delivery_requeue.go:82-102`；`app/agent_tools_m7.go:75-79`；`app/room_enter.go:38-52,53-55` | hint 明确目标 agent/当前 site/所属 delivery 房间/应由谁 `room_enter` 或重发新消息，并带 `agentId`/`roomId`。 |
| AG-07 | P2 | 运行时出错后（H-18 基线）提示链止于 `agent_start`，不说明回合不会自动续跑、需要谁重新推动 | `app/agent_error_events.go:143-148`；`delivery_visibility.go:13`；`runtime_events.go:142-156`；`agents.go:273-429`；`agent-surface.md:35,73` | 过渡期在 `agent.error`/`delivery.failed` hint 补“被中断回合不会自动继续，恢复后请 Leader 在原 thread 追一条继续指令或重发”，Leader 侧加确认步骤；**H-18 分支部分缓解，合并后需复核**。 |
| AG-08 | P2 | 工具面上下文负担：64 个工具无角色过滤、约 37.5 KB 定义发给每个 Agent；`docs/architecture.md` 却写“按 actor 权限过滤”；`room_say` 单条 1.8 KB 且与 prompt/skill 重复 | `app/tools.go:107-123,54-76`；`prompts/common.md:36-41`；`skills/advance-issue.md:8-9`、`do-task.md:7`、`lead-niuma.md:11`、`talk-to-leaders.md:19`；`docs/architecture.md:76` | 按角色过滤 `tools/list`（H-22）；压缩 `room_say` 描述并指向 prompt/skill 唯一定义；修正 `docs/architecture.md:76` 措辞。 |
| AG-09 | P2 | `token_usage` 描述未说明只有 OpenCode 上报、零值含义、返回形状与粒度 | `app/token_usage.go:13-16,156-208`；`docs/architecture.md:112` | 描述补“目前仅 OpenCode 上报；其他 runtime 无记录显示 0”“返回 `{agents:[…]}`”；可选加 `source`/`lastTurn` 或按 turn 查询。 |
| AG-10 | P2 | `task_read` 自带整份 Playbook（起步稿 >1 KB）几乎必然溢出到节点 tmp，而 do-task 又让 Niuma 另调 `playbook_read` | `app/task_tools.go:18-23,365-367`；`domain/work/work.go:87`；`app/knowledge_tools.go:23-48,619-659`；`skills/do-task.md:3` | `task_read` 加 `includePlaybook`（默认 false）或把 Playbook 只留给 `playbook_read`；提高内联预算优先内联 Brief；同步 do-task 文案。 |
| AG-11 | P2 | `NOT_CAUGHT_UP` hint 仍含内部术语和无效建议（H-13 只删了 `room_enter`） | `app/room_say_gate.go:254-258`；`app/agent_guidance_test.go:473-476` | 缩成两步可执行动作（`details.messages` 是阻塞的新消息，决定回复就直接 `room_say`，否则先 `room_read`），去掉等待/重启/内部词并同步测试。 |
| AG-12 | P2 | `task_status` 允许任务自己的 Niuma 直接把 task 置 `done`/`cancelled`，绕过 Handback 裁决，与 do-task/lead-niuma 约定冲突 | `app/task_tools.go:771-865`；`app/tools_work.go:121-126`；`skills/do-task.md:9`；`app/work_decisions.go:105-107` | 禁止该 Niuma 设 `done`（返回 BAD_ARG+hint 用 Handback 请求卡），或在描述/schema 写明仅 CoS/Leader 可设 done；补测试。 |
| AG-13 | P3 | `language: zh|en` 对 Agent 用户界面无任何效果（只写进环境变量） | `domain/agents/config.go:98,170-172`；`app/agent_view.go:418`；内置 prompt/skill/工具描述均为中文 | schema/描述注明“仅作为环境变量提示，不翻译内置提示词”，或提供 `common.md`+hardRules+工具描述英文版本按语言选择。 |
| AG-14 | P3 | 团队可见文本仍出现 Boss，且 `AGENTS.md:46` 与 `docs/glossary.md:13` 方向相反 | `app/tools.go:54`；`app/tools_work.go:68`；`app/task_truth.go:384`；`docs/glossary.md:13`；`AGENTS.md:46` | 工具描述/错误把 Boss 改为 CoS（需要 Boss 的只在 CoS 提示词说明）；修正 `AGENTS.md:46`；测试断言团队可见文本不含 Boss。 |
| AG-15 | P3 | Agent 可见文本测试只做关键字断言，未验证 schema↔handler 一致性与 hint 可达性；`worker_spawn.prompt` 必填与实际不一致 | `app/agent_guidance_test.go:19-59,158-204,386-487`；`app/team.go:25-29,122-127` | 加 schema property↔handler conformance 测试、notice hint 可达测试、未知字段测试；统一 `worker_spawn.prompt` 可选/必填并修 schema。 |
| AG-16 | P3 | 部分 Agent 可见 hint 指向 Boss HTTP API / UI 步骤，Agent 用户无从执行 | `app/agent_tools_m7.go:253-255`；`app/team.go:299,81-82`；`app/nodes.go:279-281` | 把 Agent 可执行工具路径（工具名/参数）放前面，真正需要 Boss 的再写“或请 Boss 在设置里改”。 |

---

### 07 项目工程 / DevOps / CI-CD（ENG-01..18）

统计：**P0 1 / P1 4 / P2 10 / P3 3，合计 18**。

#### ENG-01 [P0] release.yml 在校验前把 tag/输入直接插值进 `run:` shell，存在命令注入与部署私钥泄露

- **证据**：`.github/workflows/release.yml:47-58`（`V="${{ inputs.version }}"` / `V="${{ github.ref_name }}"` 直接 `run:` 插值，之后才 `case` 校验）、`:76-94`（随后写 `DEPLOY_SSH_KEY` 到 `~/.ssh/deploy_key` 并执行 `bash scripts/deploy.sh`）；git tag 名可含 `$()`/反引号（`git check-ref-format` 已验证），`push: tags: 'v*'` 可注入，`workflow_dispatch` `inputs.version` 任意。
- **影响**：有 tag push 权限者或可触发 dispatch 的写权限用户可在 runner 执行任意 shell，改写后续步骤/环境变量或后台读取部署私钥，导致生产 root 主机 SSH 私钥泄露/横向操作。
- **建议**：不可信输入经 `env:` 传入，shell 内 `"$VERSION_INPUT"` 先校验再使用，绝不在 `run:` 直接插值 `github.*`/`inputs.*`；部署用最小权限独立 job 与 environment 保护；校验后的 `$GITHUB_OUTPUT` 只含白名单字符。
- **confidence**：高

#### ENG-02 [P1] 发布流程可在没有 verify/分支追溯/审批的情况下把任意提交部署到生产，且 PR/main 自动 CI 仍缺失

- **证据**：`.github/workflows/release.yml:3-12`（`push: tags: ["v*"]` 与任意 ref `workflow_dispatch` 直接进部署 job；无 `environment:`/required reviewers/分支/tag 归属校验）；`:60-74`（只跑 `make check` 和 `make build`+version 校验，不跑 `make verify`/`test-contract`/`test-race`/`test-distributed`/`make e2e`，也不校验提交在 `origin/restart`/`origin/main`）；`docs/engineering/ci.md:135-140` 自述仓库只有 `release.yml`，G1 `.github/workflows/ci.yml` 未实现，无 PR/main 自动 CI/required checks/分支保护，“release.yml 接入 make verify / 同 SHA 门禁与失败阻断下游发布”仍为剩余工作。
- **影响**：有 tag 权限的人可从任意分支/tag 把未验证甚至未合并提交直接发布到生产 root 主机；合并质量依赖人工本地 `make check`，G2 架构边界、race、distributed、e2e 回归在合并时不可见；发布候选的 verify 无流水线强制，也无同 SHA 证据 artifact。
- **建议**：先落地 `ci.yml`（PR 跑 `make check`+架构契约，主干跑完整 `make verify` 或 e2e/distributed）；release job `needs` 同 SHA 的 verify job 或消费其产物，部署前断言 tag 指向受保护分支祖先；配置 GitHub Environment 审批与 required checks，verify 日志/摘要作为 artifact 留存。
- **confidence**：高

#### ENG-03 [P1] 健康检查失败时只回滚二进制，不回滚已前向迁移的数据；回滚后的旧二进制会拒绝新 schema

- **证据**：`scripts/deploy.sh:49-76`（记录 `prev` 符号链接、切 `current`、重启 systemd、轮询 `/api/v1/health`；失败只 `ln -sfn "$prev" "$CURRENT"` 再 restart，不恢复备份、不判断新版本是否已迁移 schema）；`internal/infra/sqlite/db.go:88-92` 发布后迁移为向 `migrations` 追加 v101…、`:143-149` 旧二进制打开 “newer than supported” 数据库报错拒绝启动（`version_test.go:242-300`）；`docs/engineering/release.md:18-20` 要求“数据不兼容先停止写入交 Boss 决定，不直接覆盖数据库”，与自动回滚二进制行为不一致。
- **影响**：新版本完成 v101 迁移后健康检查失败，脚本自动切回旧二进制，旧版打不开 v101 DB，systemd 反复重启失败，从“新版本健康失败”变成“新旧都不能启动”的完全不可用；node-dist 上传失败（`deploy.sh:90-131`）发生在主二进制切换之后，也会让流水线红但生产已变更。
- **建议**：部署前记录数据目录 `user_version`（或只对无迁移版本允许自动回滚）；健康检查失败先查 schema 是否变化，已迁移则停止自动回滚并输出明确人工/恢复指引（或仅在明确授权下恢复备份+旧二进制）；把“回滚=二进制回滚或备份恢复”写进脚本与 `release.md`；node-dist 上传失败标注主二进制已上线并给补偿步骤或先行上传。
- **confidence**：高

#### ENG-04 [P1] 部署前备份是运行中 SQLite+WAL 的非一致性 tar，且备份目录/文件默认权限可被本机其他用户读取

- **证据**：`scripts/deploy.sh:35` 在 Hub 运行时直接 `tar -C ... -czf '/var/backups/agent-groups/data-${STAMP}.tgz'` 整个 `DATA_DIR`（无停服务/`PRAGMA wal_checkpoint`/`sqlite3 .backup`/`VACUUM INTO`）；`internal/infra/sqlite/db.go:42-46` `journal_mode(WAL)`，在线拷贝 `hub.db` 与 `-wal`/`-shm` 非原子快照可能撕裂/丢已提交事务；`deploy.sh:35` 只对 `DATA_DIR` `chmod 700`，未对 `/var/backups/agent-groups` 设 700、无 `umask 077`、未对 `.tgz` `chmod 600`，默认 umask 022 下备份 0644/目录 0755（含 `hub.db`、`agents/*.json`、消息、知识、`config.toml`）；`SECURITY.md:12` 承认同机最近 10 份、无异地/周期备份、恢复为手工，仓库无恢复脚本/演练（`release.md:8` 只写“确认备份能恢复”）。
- **影响**：非一致性 tar 可能在真正恢复时暴露损坏导致无法回退；同机无验证无演练，磁盘故障/误删即丢；备份可被本机任意用户读取，泄露全部 Hub 数据与 agent token。
- **建议**：备份前短暂停写或用 SQLite 在线备份 API/`sqlite3 "$DATA_DIR/hub.db" ".backup ..."` + 文件目录一致快照；`umask 077`，备份目录 0700/文件 0600 或加密；每次备份生成 sha256 写入日志；提供并测试 `restore` 脚本/演练（至少在发布候选 checklist 做一次恢复验证）；增加周期备份与异地副本。
- **confidence**：高

#### ENG-05 [P1] 从干净机器无法按文档完成安装/升级/备份恢复/凭据注入：release.md 只有原则，没有可执行 runbook

- **证据**：`docs/engineering/release.md:1-31` 全篇原则性 4 步（定版本/定退路/拿授权/发布后核对），无具体命令、备份恢复步骤、首次主机准备、回滚数据步骤、检查表/签字模板；`scripts/deploy.sh:5-7` 前置条件写“systemd unit already installed on the host (`deploy/agent-groups-hub.service`)”，仓库无干净主机安装 unit/Caddy/目录/密钥/首次启动文档，`SECURITY.md:9` 只说参考脚本与 `deploy/`；`deploy/agent-groups-hub.service:6-15` 无 `EnvironmentFile=`，`SECURITY.md:17` 要求 provider key/agent token 只经 env 或 0600 文件注入，`trials/2026-12-27-t3.md` 显示真实 OpenCode 需 `OPENCODE_API_KEY` 注入 hub/node 进程，但无生产 systemd 如何安全提供/轮换凭据的文档；`README.md:20-32` 只覆盖开发构建，无安装/升级/备份/恢复/卸载说明。
- **影响**：新操作者/新机器只能口口相传拼装步骤；升级/恢复易误操作（覆盖 DB、漏 systemd drop-in、密钥进 repo 或 shell history）；发布准备在“干净机器按文档重做一遍”关口不通过。
- **建议**：补可复制运维 runbook（`docs/engineering/runbook.md` 或扩写 release.md）：主机前置、专用非 root 用户+`/etc/agent-groups/env`（0600）+systemd `EnvironmentFile`、首次启动 token、Caddy/TLS、备份/恢复/校验、升级与回滚决策树、节点升级、卸载与数据保留；配一页 release checklist（版本、SHA、verify 证据、备份校验、回退人、发布后核对项）；补 LICENSE（见 ENG-14）。
- **confidence**：高

#### P2 / P3 清单

| ID | 级别 | 标题 | 证据位置 | 建议（一句话） |
|---|---|---|---|---|
| ENG-06 | P2 | 真实 runtime smoke 全部默认 skip，发布门禁仅覆盖 fake runtime，没有强制记录真实两轮证据的检查点 | `docs/engineering/ci.md:75,107`；`test/e2e/global-setup.mjs:93-101`；`test/distributed/run.mjs:236`；`Makefile:81-87`；`docs/engineering/release.md:7` | 发布检查表要求改动 runtime/adapter/提示词/permission 时附受影响 runtime 真实两轮+重启恢复记录；真实 smoke 做按需 job/nightly 或 RC 脚本并归档 artifact。 |
| ENG-07 | P2 | 发布构建不可复现/与本地 helper 不一致；deploy.sh 还依赖 macOS 不存在的 `sha256sum` | `Makefile:12-13,17-18,15-16`；`release.yml:63-64,28-41`；`scripts/build-node-dist.sh:48-50`；`scripts/dev/task-new.sh:41,63`；`scripts/deploy.sh:32`；对照 `preview.sh:102-108` | 收敛单一 release 构建入口（显式 GOOS/GOARCH/CGO_ENABLED=0、`-trimpath`、记录元数据）；锁 action SHA 与 pnpm/Node 版本；`deploy.sh` 复用 sha256 兼容函数。 |
| ENG-08 | P2 | `make dev` 热重载只监听 `*.go`，修改嵌入的 schema/提示词/skill/前端产物不会触发重建 | `scripts/dev.sh:93-102`；`go:embed` 点：`sqlite/db.go:20`、`domain/agents/config.go:12`、`prompt_layers.go:23`、`hub/webdist/embed.go:15` | 变化检测覆盖 `cmd/`、`internal/` 非忽略文件（含 `*.md`/`*.sql`/`*.json`/`*.yaml`/`*.toml`/`webdist/files/**`），输出触发文件。 |
| ENG-09 | P2 | `task-new.sh` 默认从 `main` 开分支，与“开发分支是 `restart`、不是 `main`”矛盾；脚本硬编码本机 Node/pnpm 路径 | `scripts/dev/task-new.sh:3,13,41-42,63-64`；`scripts/dev/task-done.sh:33`；`.agents/skills/bootstrap/SKILL.md:26`、`references/environment.md:8` | 默认 base 改 `origin/restart` 并同步文档；版本从 `.nvmrc`/`packageManager` 解析或版本不符明确报错；`task-done.sh` 基于配置集成分支判断 merged。 |
| ENG-10 | P2 | A-5 试跑 harness 扩展风险：脚本与证据全在 `/tmp`、路径不可复现，临时根含 DB/工作区/agent home 且无归档/清理/脱敏约定 | `docs/project/trials/2026-12-27-t3.md:6,119-124`；`agent-surface.md:50`；`test/eval/frame-v0/README.md:3,43,48,62-63`；`run-pilot.mjs:24-25`；`run-judge.mjs:27` | 建仓库内 `test/trials/`/`scripts/trials/`，参数化输入输出、`manifest.json`（commit/binary sha256/模型/结果）；临时根 0700、自动清理前脱敏、小日志归档；`frame-v0` 默认路径改必填/归档。 |
| ENG-11 | P2 | preview 工具链的失败清理、端口冲突、资源回收与默认安全配置存在缺口 | `deploy/preview/preview.sh:245-284,193-201,338-343,29-37,287-299,149`；`deploy/preview/Dockerfile:8`；`preview.sh:209-224` | 统一 trap cleanup 清理失败容器/状态；显式端口校验并锁文件串行分配；`down` 清 script/过期回收；state 0700/0600；SSH 默认配置项目级 + `StrictHostKeyChecking=yes`；基础镜像按 digest 锁、工具链与发布一致。 |
| ENG-12 | P2 | 测试门禁覆盖缺口：架构契约不在合并门禁、race 不覆盖 app/hub、helper 测试未接线、gofmt 只查 cmd/internal | `Makefile:54,59-61,81-87,69-70,34`；`scripts/test-check-job.py`、`scripts/test-bootstrap-watch.sh` 无引用；`test/preview/preview_test.sh` | 把 `go test ./test/architecture` 与 helper 自测纳入 `make check`；race 扩到 `./internal/app ./internal/hub ./internal/infra/sqlite`（至少 verify）；gofmt 覆盖全仓 Go；补 preview 失败路径回归。 |
| ENG-13 | P2 | 已知 flake 与 umask 环境误报没有机制化处理，后台检查脚本也不统一环境 | `docs/engineering/ci.md:145-149,15,149`；`scripts/check-job.py:28`；`test/e2e/playwright.config.ts:40-49`；`run-shards.mjs:324-347` | 修剩余根因（同步点/超时/显式 Chmod 或统一 umask 022）；`check-job.py` 启动 worker 设 `umask 022` 并记录中断状态；建 flake 清单与同 SHA 重跑模板，不靠 retry 掩盖。 |
| ENG-14 | P2 | 发布分发就绪：无 LICENSE，版本来源不单一，无变更日志/卸载说明 | `README.md:32`；`web/package.json:4`；`cmd/agent-groups/main.go:37`；`Makefile:3`；`release.yml:10-12,55-57` | 确定并添加 LICENSE；单一版本来源生成 ldflags/web 版本/node-dist manifest 并在 release 校验 tag 一致；补 CHANGELOG 模板与升级/卸载/数据保留步骤。 |
| ENG-15 | P2 | 运维可观测性缺口：无监控告警/日志轮转/周期备份/非版本维度健康检查；服务以 root 运行无加固，livecheck 工具未被文档接入 | `deploy/agent-groups-hub.service:6-17`；`scripts/deploy.sh:62-66`；`internal/hub/server.go:193-201`；`SECURITY.md:12`；`deploy/Caddyfile:1-4`；`scripts/livecheck/main.go:1-13` | systemd 改专用用户+最小权限/隔离（与 SEC-1 同修）；加定时健康检查/告警（节点离线、schema、磁盘、证书）、journald 轮转、周期异地备份；部署后冒烟核心 API/节点在线；runbook/CI 接入 `livecheck check`。 |
| ENG-16 | P3 | 工程文档与现状已出现计数/耗时/配置清单漂移，且把滚动基线硬编码进规范文档 | `docs/engineering/ci.md:37,98,36`；`deploy/preview/README.md:40-42`；`preview.sh:29-42`；`README.md:22` | 实测基线移到历史/生成 artifact，主文档只保留方法与口径；删除/标注历史 SHA 段；README 与 preview 脚本默认值自动生成 env 表；明确测试计数口径。 |
| ENG-17 | P3 | 本地验收反馈服务器默认绑定 loopback 且路径校验良好，但无认证/Origin 检查、也允许通过 HOST 暴露到全网 | `.dev/acceptance-feedback/server.mjs:17-31,882-885,117-133,265-292,850-851,204-214,703-709`；`extension/manifest.json:7` | 仅允许 loopback（非 loopback 拒绝或显式 token）；校验 Origin/Host 与 `Content-Type: application/json`；加单请求/总计磁盘配额与限速；README/启动输出写明仅本机验收。 |
| ENG-18 | P3 | e2e/检查产物长期堆积，`make clean` 只清 `bin` | `test/e2e/run-shards.mjs:77-78,99-100`；`scripts/check-job.py:45-52`；`Makefile:102-103` | 成功后裁剪旧 `.tmp/shards-*`/`test-results`/`hub-*.log`；`check-job.py` 清理 N 天前 job 或 prune 子命令；扩展 `make clean`（仅构建产物/测试缓存，不碰数据目录）并写入文档。 |

---

## 跨层关联与去重说明

以下为核对 7 份 section 后确认的**真实重叠或同一主题链条**。处理原则：**保留每条原始 ID 及其层内证据索引**；主题归组与 issue 建议指定一个“主 ID”，其余 ID 作为该主 ID 的分层细节或对照，不删除、不合并计数。

| 关联 ID | 关系 | 分组主 ID / 处理 | 说明 |
|---|---|---|---|
| CODE-01（P0）/ PERF-3（P2） | 同一 EventBus（`internal/platform/events/bus.go`）的不同问题：前者是并发崩溃，后者是内存/查询放大 | 分别保留，不合并 | 修复 CODE-01 时不动 PERF-3 的 ring/子缓冲策略；两者可同一 owner 但不同 issue。 |
| CODE-06（P2）/ REL-5（P2）/ RT-19（P3） | 同一“事件通道满即静默丢弃（含 `turn.finished`）”在 Hub broker、Node→Hub 与三层（Manager/Node/Hub）的重复表述 | **RT-19** 作为主题总览；CODE-06/REL-5 保留层内细节 | 建议合并为一个跨层 issue（broker 512 队列 + Node/Manager 通道分级/背压），引用三个 ID。 |
| CODE-07（P2）/ RT-15（P2） | 同一 reconciler 无条件 `runtime.Cancel` 未绑定 turn token；CODE-07 还包含同步动作阻塞对账循环 | **CODE-07** 为主题主 ID（含阻塞问题）；RT-15 为协议侧证据 | 一个 issue 同时改 `cancel` 为 `CancelWithToken` + `AgentDigest.TurnToken` 与异步化；两 ID 都保留。 |
| CODE-13（P3）/ SEC-5（P2） | `s.sessions`（MCP session 永不清理）在 CODE-13 与 SEC-5 都出现；SEC-5 另含 session 绑定可省略、无限 `initialize`/`tools/list` 限流缺口 | **SEC-5** 为主；CODE-13 保留其他内存增长项 | 修 SEC-5 的 session TTL/LRU/限流即覆盖 CODE-13 中的 sessions 部分；CODE-13 的 `deliveryCancelled`/span/rateWindows 仍需单独处理。 |
| CODE-03（P1）/ RT-12（P2） | 同一“并发 Spawn 产生重复 driver/supervisor”链条的 Hub 层（状态写无 CAS）与 Runtime 层（`Manager.Spawn` check-then-act） | 分别保留，同一修复链 | 两层都需要修；建议同一 issue 或相邻 issue，测试覆盖“并发 start → 单 supervisor”。 |
| CODE-05（P1）/ REL-1（P1） | REL-1 的优雅关闭证据包含 `dispatcher.stop()` 清空批次；CODE-05 专门展开“Shutdown/瞬态错误导致已入库消息永久漏投” | **CODE-05** 为消息漏投主 ID；REL-1 为关闭/孤儿进程主 ID | 两者同一部署重启场景，建议相邻 issue；REL-1 的 SSE/Node SIGKILL 部分不属于 CODE-05。 |
| REL-2（P1）/ ENG-03（P1）/ ENG-04（P1） | 同一发布回滚/备份链条：REL-2 同时覆盖活库 tar、备份范围与 schema 回滚死锁；ENG-03 聚焦回滚脚本语义；ENG-04 聚焦备份一致性与权限 | **REL-2** 为主题主 ID（发布/回滚/备份）；ENG-03/ENG-04 为 `deploy.sh` 细节 ID，保留原索引 | 建议合并为同一批发布加固 issue（`deploy.sh` + 备份/恢复脚本 + `release.md` 决策树），或拆“备份一致性/权限”与“schema 回滚策略”两 issue。 |
| SEC-3（P1）/ REL-2（P1）/ ENG-04（P1） | auto-git（数据目录 git）与部署 tar 都涉及 obs/node-dist/大目录，但机制不同（git 历史 vs 备份 tar） | SEC-3 独立为 git 排除主 ID；REL-2/ENG-04 为备份主 ID | 不要把三者当同一 bug；修复方向分别是 `.gitignore`/`repairGitignore` 与在线 SQLite 备份/排除目录。 |
| SEC-1（P1）/ ENG-15（P2） | 两者都指出 systemd `User=root` 与缺少系统加固；ENG-15 还覆盖监控/告警/日志轮转/备份 | **SEC-1** 为 root 权限主 ID；ENG-15 保留运维项 | 修复 ENG-15 的 systemd 加固部分与 SEC-1 同一 issue 较好；ENG-15 的监控告警/轮转另拆。 |
| SEC-2（P1）/ 无其他 section 重复 | 仅 05 报；预览 state 文件 token 属 ENG-11 的 state 权限，但不重复计 | 独立主 ID | 修复时同时检查 `deploy/preview/preview.sh:287-299` 的 state 权限（ENG-11）。 |
| PRD-04（P1）/ UI-08（P2）/ UI-09（P2） | PRD-04 是产品需求缺口总项（含长消息折叠、5 分钟合并、跨天分隔、`#11` 链接、CoS 翻页小字）；UI-08/UI-09 是其中两项的 UI 实现证据 | **PRD-04** 为需求主 ID；UI-08/UI-09 保留为 UI 层索引 | 若将 PRD-04 延期，需同步处理 UI-08/UI-09 的验收/优先级；修复时三者可同一组件 issue。 |
| PRD-08（P3）/ UI-21（P3） | 都提到未引用的 `LeaderConfigPanel.vue`（PRD-08 是文档/死组件术语残留；UI-21 是双 Icon/未引用组件清单） | 独立保留，交叉引用 | 清理死组件时可一并处理；UI-21 的双 Icon 与死判断不属于 PRD-08。 |
| PRD-03（P1）/ AG-07（P2）/ H-18 | PRD-03 是模型/Runtime 配置变更的生效与“等空下来”闭环；AG-07 是错误恢复提示链；H-18 是旧项“被打断/出错回合恢复（manager runtime controls）”，不在基线 | **PRD-03 与 AG-07 分别保留**；与 H-18 仅标注前置关联 | `feat/manager-continue` 的 H-18 只**部分缓解** PRD-03 与 AG-07（见 §11）。**H-18 分支部分缓解，合并后需复核**；不得写成基线已完成。 |
| PRD-02（P1）/ PRD-05（P1） | 无重复；都是 PRD 口径冲突/产品决策项 | 独立 | `⌘K` 与页面上下文均需产品先决策；不要只改代码不改 PRD。 |
| RT-03（P1）/ AG-09（P2）/ H-19 | RT-03 是上游产数缺口（仅 OpenCode 产 `usage`）；AG-09 是 `token_usage` 描述/返回形状未说明该限制；H-19 是已修项（消费链路/持久化） | **RT-03** 为修复主 ID（产数）；AG-09 文档说明可同 issue | 修 RT-03 后更新 AG-09 描述；H-19 不重复计为新 finding。 |
| AG-02（P1）/ H-5、H-6 | H-5/H-6 的提示文案已修，但 notice payload 的 `hint` 从未渲染/返回给 Agent → AG-02 | **AG-02** 为可达性主 ID；H-5/H-6 只作已知背景 | H-5/H-6 不计为新 findings；修 AG-02 才让文案修复对 Agent 生效。 |
| AG-01（P1）/ H-20 | H-20 是请求卡片自由 JSON 无 schema 校验（已知）；AG-01 是发送时目标字段/归属校验缺失，导致死请求不进 `work_overview` | **AG-01** 独立主 ID；H-20 作关联 | 可同一请求校验 issue，但不要合并成“H-20 已覆盖 AG-01”。 |
| AG-03（P1）/ H-10 | H-10 已修 `worker_list`/`agent_create`/`worker_spawn` schema；本次发现 `worker_config` schema 的 `projectId`/`inherit` 与 handler 不一致 | **AG-03** 为独立新发现 | 复核 H-10 已修范围后确认未覆盖 `worker_config`；不要回退 H-10 状态。 |
| AG-04 / AG-05 / AG-15（P2/P3） | 同为 Agent 工具 schema↔handler 契约/解码/测试问题 | 同一主题组（工具契约），AG-04/AG-05 分别保留 | 可用一个 conformance/严格解码 issue 覆盖三者。 |
| AG-08（P2）/ H-22 | H-22 已知“角色工具过滤未实现”；AG-08 新增工具定义体积、`room_say` 描述重复与 `docs/architecture.md:76` 误述 | **AG-08** 保留；H-22 作已知背景 | 修复角色过滤可顺带压缩/修正文档，但 H-22 不计入新发现。 |
| PRD-01（P0）/ ENG-02（P1）/ ENG-06（P2）/ A-7 / H-21 | 同一“验收与发布门禁/同 SHA 证据”主题：PRD-01 记录缺口；ENG-02 流水线无强制 verify；ENG-06 真实 runtime smoke 不纳入门禁；A-7/H-21 是旧项 | **PRD-01** 为发布门禁主 ID；ENG-02/ENG-06 为工程层执行证据，A-7/H-21 作已知状态 | 目标是“固定 SHA → verify+T1–T5+真实 runtime 记录 → release 门禁强制”；不重复计 A-7/H-21。 |
| ENG-01（P0）/ ENG-02（P1） | 同 `release.yml`：ENG-01 是输入注入；ENG-02 是发布门禁/审批/CI 缺失 | 分别保留，一起修 release workflow | ENG-01 是安全 P0 优先修；ENG-02 是发布流程 P1。 |
| ENG-03/ENG-04/ENG-05（P1）/ REL-2（P1）/ SEC-1（P1） | 发布脚本（回滚/备份）、runbook 与 root 用户互相影响（runbook 应包含专用用户与备份/恢复） | 各自主 ID 保留；同一发布加固批次 | ENG-05 的 runbook 应与 SEC-1 的非 root 用户、REL-2/ENG-04 的备份恢复步骤一致。 |
| UI-01（P1）/ UI-03（P2） | 同为深色主题对比度问题：UI-01 是设置页变量覆盖，UI-03 是硬编码白字/错误层 | 保留两条，同一主题组 | 可合并为一个主题修复 issue（token 清理 + 对比度核查）。 |
| UI-02（P1）/ UI-15（P1） | 同为弹窗可访问性（dialog 语义/Escape/焦点陷阱）：UI-02 四个业务弹窗，UI-15 全局 ConfirmHost | 保留两条，同一主题组 | 可合并为一个 `useModalFocus`/基础弹窗组件 issue；ConfirmHost 是全局 17 处入口，优先修。 |
| RT-06（P2）/ REL-1（P1） | RT-06 Codex 无 Setpgid 导致 `kill(-pid)` 失效；REL-1 Node 被 SIGKILL 时 agent 成孤儿（Codex 情况更糟） | 分别保留 | 两者在“进程组清理/关闭”上可同一 issue 兼顾。 |
| REL-3（P1）/ PERF-4（P2） | 同为数据/日志无界增长：REL-3 是文件日志/trace，PERF-4 是 SQLite 表/索引 | 分别保留 | 同一“保留策略/运维治理”主题，实施上可拆文件清理与 DB 保留两 issue。 |
| ENG-12（P2）/ ENG-13（P2）/ PRD-01（P0） | CI/测试门禁与同 SHA 证据：ENG-12 缺架构/race/gofmt 接线，ENG-13 flake/umask 未机制化，PRD-01 缺候选 SHA 记录 | **PRD-01** 为发布门禁主 ID；ENG-12/13 为工程门禁细节 | `ci.yml`/verify 必须同 SHA 留证据，ENG-12/13 补齐后才有可重复门禁。 |

**未发现真实重复的示例**（仅主题相近，不应合并）：PRD-05（搜索缺失）与 UI 组件清单；PRD-06（撤回入口）与 H-20（卡片 schema）；PRD-07（onboarding storage）与 UI-01/UI-15（主题/弹窗）；CODE-08（FTS 路径规范化）与 PERF-5（kb_index 大事务）；CODE-09（图片引用越权）与 RT-10（Node 图片 symlink 写）；CODE-10（站点取消在途发送）与 CODE-05（关闭丢批次）；RT-04（Codex willRetry error）与 RT-14（Codex timeout streak）虽同属 Codex 状态处理但触发路径与修复不同；AG-12（task_status done）与 AG-01（请求目标校验）分别属于不同工具契约问题；ENG-08（dev watch）与 ENG-09（task-new base）分别属于开发体验。

## 前置分支/已知状态说明

### H-18 与 `feat/manager-continue`

- 本次基线 `ce38abc4` **不包含** H-18（manager runtime controls／被打断或出错回合的恢复控制）；该功能在独立分支 `feat/manager-continue`，正在独立审查/将合并。
- 该分支已影响/缓解本报告中 **PRD-03**（换模型/Runtime 后的重启/继续闭环）与 **AG-07**（运行时出错后的错误恢复指引）的一部分。
- 本报告对 PRD-03、AG-07 标注 **“H-18 分支部分缓解，合并后需复核”**；不把 H-18 写成本基线已完成，也不把 PRD-03/AG-07 视为被完全解决。
- 合并 `feat/manager-continue` 后需复核：PRD-03 的模型/Runtime 变更生效语义与“等它空下来”队列是否仍缺；AG-07 的过渡提示是否应移除或改写；以及 PRD-03/AG-07 与 H-18 的共同路径是否引入新状态竞态（结合 CODE-03/RT-05 复核）。

### 旧静态 review 状态（`2026-12-27-agent-surface.md`）

以下 H-1..H-24、A-1..A-7 均沿用旧 review 状态，**不重复计为本报告新 findings**：

| 编号 | 旧状态/当前状态（引用） | 与本报告关系 |
|---|---|---|
| H-1..H-4 | 已修 | 工具/提示词/skill 修复；不重复 |
| H-5、H-6 | 文字已修，但 Agent 看不到 hint | 关联 **AG-02**（new） |
| H-7 | 部分修复；「我的任务」工具仍缺 | 沿用旧状态 |
| H-8、H-9 | 已修 | 不重复 |
| H-10 | 已修；`worker_config` schema 不一致为新发现 | 关联 **AG-03**（new） |
| H-11..H-16 | 已修 | 不重复 |
| H-17 | 复核无需修改（`changed[]` 已带 `href`，仅无顶层 href） | 不重复 |
| H-18 | 待修；基线无恢复路径；在 `feat/manager-continue` | 关联 PRD-03、AG-07；标注“H-18 分支部分缓解，合并后需复核” |
| H-19 | 已修（token usage 观测） | RT-03 报其上游产数缺口（仅 OpenCode），不是重复 H-19 |
| H-20 | 仍存在：卡片自由 JSON 无 schema | 关联 AG-01（发送时目标校验） |
| H-21 | 仍存在：无真实浏览器验收 | 关联 PRD-01/ENG-06 验收证据 |
| H-22 | 仍存在：无角色工具过滤 | 关联 AG-08（工具面体积/文档误述） |
| H-23 | 观察：OpenCode 前缀未改（无回归） | 不重复 |
| H-24 | 仍存在：Leader `task_create`/`task_update` 未限制必须自己 Niuma | 沿用旧状态 |
| A-1..A-4、A-6 | 已修 | 不重复 |
| A-5 | 仍存在：trial harness 在 `/tmp`、无归档 | 关联 ENG-10（扩展风险，new） |
| A-7 | 仍存在：`fix/agent-guidance` 后未跑完整 `make verify`，记录停 `398222d2` | 关联 PRD-01/ENG-02（new） |

## 修复批次建议（可拆 issue）

> 批次按“先阻断/先安全，再产品体验，最后工程改进”排序；同一行的 ID 可合并为同一 issue。批次内未列出的 P2/P3 可按层拆后续 issue。

### 第一批：P0 / 发布就绪门禁

| 建议 issue | 包含 ID | 说明 |
|---|---|---|
| 修 EventBus send-on-closed-channel 崩溃（P0） | CODE-01 | 高优；并发 `-race` 测试必加；同时评估是否顺手做 PERF-3 的字节预算（可拆）。 |
| 修 release.yml 命令注入（P0） | ENG-01 | 立即改 `env:` 传值并先校验；加 tag/dispatch 合法性测试或静态检查。 |
| 补齐发布门禁与同 SHA 验收证据（发布就绪阻断） | PRD-01（主）+ ENG-02 + ENG-06（P2）+ ENG-05（runbook 可单独 issue；关联 A-7/H-21） | 固定候选 SHA，跑同 SHA `make verify`（含 P0+P1 连跑三次）、T3/T4/T5；落地 `ci.yml`/release verify 门禁与 artifact；真实 runtime 证据检查表；补 runbook。 |

### 第二批：P1 安全 / 发布 / 崩溃 / 并发 / 数据一致性

| 建议 issue | 包含 ID | 说明 |
|---|---|---|
| 部署安全边界与凭据（root/token query/git 泄露） | SEC-1（主）+ SEC-2 + SEC-3（可与 ENG-15 的 systemd 加固同修） | SEC-1/ENG-15 的 systemd 加固同 issue；SEC-3 `.gitignore`/repairGitignore；SEC-2 SSE/SDK token 改造。 |
| 发布备份/回滚加固 | REL-2（主）+ ENG-03 + ENG-04（+ ENG-05 的备份恢复章节） | 活库 tar、schema 回滚死锁、备份权限一次性解决；补 restore 演练。 |
| EventBus/delivery/issue 并发与状态一致性 | CODE-02 + CODE-03 + CODE-04 + CODE-05 + CODE-10（P2）+ CODE-11（P2） | 可按层拆 issue：issue CAS、agent 生命周期 CAS、rollback session、delivery 持久化、站点取消竞态、niuma 配额事务。 |
| 优雅关闭与日志/资源治理 | REL-1 + REL-3 | SSE shutdown 预算、Node 子进程优雅停止/孤儿清理、tracer 开关/轮转/清理、dispatcher flush。 |
| Runtime 可靠性 P1（5 条） | RT-01 + RT-02 + RT-03 + RT-04 + RT-05 | 可按 runtime/Node 拆 issue：DSH 连接代际、Node state 持久化、remaining adapter usage 生产（RT-03，关联 H-19/AG-09）、Codex willRetry、崩溃重启收敛。 |

### 第三批：P1 产品 / UI / Agent 可发现性

| 建议 issue | 包含 ID | 说明 |
|---|---|---|
| 产品规格对齐与决策项 | PRD-02 + PRD-05（可另加 PRD-03、PRD-04 若产品决定延期/改口径） | 先做产品决策（页面上下文、⌘K 归属），统一 PRD/architecture/collaboration/测试。 |
| 模型/Runtime 重启闭环 | PRD-03（主）+ AG-07（过渡提示，关联 H-18） | 新增 `agent_restart`/生效语义与“等空下来”队列；H-18 合并后复核并移除过渡提示。 |
| 消息流体验与全局搜索 | PRD-04（主）+ UI-08 + UI-09 + UI-10 + PRD-05（若搜索纳入第一批） | 共享消息渲染组件一次实现折叠/合并/日期/#11；`⌘K` 搜索独立按产品决定。 |
| 深色主题与弹窗可访问性 | UI-01 + UI-03 + UI-02 + UI-15 | 两个主题 issue：token 清理（UI-01/03）与统一 `useModalFocus`/ConfirmHost（UI-02/15）。 |
| 其他 UI P2 可用性 | UI-04 + UI-05 + UI-06 + UI-07 + UI-11 + UI-12 + UI-13 + UI-14 + UI-16 + UI-17 + UI-18（可按页面拆） | 建议按页面/组件拆：连接状态与图片、Issue 详情键盘/重试、Docs 更新、滚动与树语义、表单可访问名称。 |
| Agent 请求卡/notice/worker_config 契约 | AG-01 + AG-02 + AG-03（主 ID 分别保留） | AG-01 发送时校验；AG-02 notice hint 可达（顺带整 H-5/H-6）；AG-03 `worker_config` 参数映射/未知键拒绝。 |

### 第四批：P2/P3 工程与体验（可拆后续 issue）

| 建议 issue | 包含 ID | 说明 |
|---|---|---|
| Agent 工具契约与描述一致性 | AG-04 + AG-05 + AG-15 + AG-08 + AG-09（+ AG-13/AG-14/AG-16 低优） | 一个 conformance/严格解码 issue 覆盖 AG-04/05/15；AG-08 可结合 H-22（角色过滤）另拆；AG-09 与 RT-03 联动。 |
| Agent hint 可执行性 | AG-06 + AG-11 + AG-16（+ AG-07 合并在第三批） | 统一修 hint 的目标/动作/对象，减少 Agent 空转。 |
| Agent 流程/工具语义 | AG-10 + AG-12 + AG-06 | `task_read` Playbook 预算、`task_status` done 守卫；可拆两个小 issue。 |
| 事件通道与内存状态 | RT-19（主）+ CODE-06 + REL-5 + CODE-13 + SEC-5（主）+ RT-18 + RT-16 | 事件通道分级/背压；MCP session 清理/限流；Node worker 回收；CancelTurn ack 语义。 |
| Runtime/Node P2/P3 | RT-06..RT-17、RT-20（按层/runtime 拆） | 建议每 2–4 条一 issue：进程组/symlink 安全（RT-06/RT-10）、driver/OpenCode 隔离（RT-07/08/13/14）、DSH/Pi/Manager 生命周期（RT-09/11/12/17）、超时/取消/协议（RT-15/16/19/20）。 |
| 性能与数据治理 | PERF-1..PERF-6 + PERF-4/REL-3 | 可按读路径（PERF-1/2）、总线（PERF-3）、DB/索引（PERF-4/5）、前端内存（PERF-6）拆 issue。 |
| 工程门禁/脚本/发布体验 | ENG-07..ENG-18（除已入第一批的 ENG-06/ENG-05） | 可拆：CI 接线与 flake（ENG-12/13）、开发脚本（ENG-08/09）、preview（ENG-11/17）、trial 归档（ENG-10）、(LICENSE/版本)（ENG-14）、运维观测（ENG-15）、文档漂移（ENG-16）、`make clean`（ENG-18）。 |
| 产品/UI P2/P3 收尾 | PRD-06 + PRD-07 + PRD-08 + UI-19 + UI-20 + UI-21 | 请求撤回联动、onboarding 续跑、文档/死组件清理、Toast/reduced-motion、双 Icon 合并。 |

**可合并 issue 小结**：ENG-03/ENG-04/REL-2（发布备份回滚）合并；CODE-06/REL-5/RT-19（事件丢弃）合并；CODE-07/RT-15（reconciler 取消）合并；CODE-13/SEC-5（MCP session）合并；SEC-1/ENG-15（systemd 权限）合并；PRD-04/UI-08/UI-09（消息流）合并；UI-02/UI-15（弹窗焦点）合并；AG-04/AG-05/AG-15（工具契约测试）合并；PRD-01/ENG-02/ENG-06（发布门禁证据）合并。其余 ID 保持独立索引，避免丢失原证据。

## 附录：原始 7 份 section

- [01 产品需求与功能静态 review](2026-12-27-global-sections/01-product.md)
- [02 UI 设计静态 review](2026-12-27-global-sections/02-ui.md)
- [03 代码实现/缺陷静态 review](2026-12-27-global-sections/03-code-backend.md)
- [04 Runtime / Node / 适配器静态 review](2026-12-27-global-sections/04-runtime-node.md)
- [05 性能·安全·可靠性静态 review](2026-12-27-global-sections/05-perf-security-reliability.md)
- [06 面向 Agent 分析静态 review（增量）](2026-12-27-global-sections/06-agent-user.md)
- [07 项目工程 / DevOps / CI-CD 静态 review](2026-12-27-global-sections/07-engineering.md)

关联旧专项（状态引用，不重复计为新 findings）：[2026-12-27-agent-surface.md](2026-12-27-agent-surface.md)
