# 代码库健康与「短视修复」审查报告（v1.1）

- **日期**：2026-11-27
- **审查口径**：**纯代码库分析**。结论只由仓库内的代码、测试、脚本、文档构成证据；行为侧材料（运行记录、数据修复记录）只放在附录 C，作为「待验证的假设来源」，不作为本次结论依据。
- **状态**：review only。本报告不修改任何生产代码或 skill（此前误落盘的 `skills/review-practice/SKILL.md`、`docs/prompt-review.md` 已回退，md5 与原始一致）。
- **审查快照**：2026-11-27 16:43–17:15。此后 17:15–17:16 仓库出现过**并行改动（非本审查团队）**：`modules/boss-memory/index.ts`、`hub/curator/index.ts`、`hub/api.ts`、`tests/curator.test.ts`（新增 boss memory 合并功能）。本报告引用的行号已按改动后的内容复核；**该新功能本身不在本次审查范围内**，附录 A 的门禁数字采集于改动前，未包含新增测试。
- **一句话结论**：代码库确实存在「增量叠加、少回头收敛」的痕迹，但**局部集中**，不是到处补丁；代码**相对自身契约基本健康**（内部排序分 3.2/5，不作绝对健康评级），债务可定位、可修。

---

## 0. 结论摘要

### Q1：当前代码库是否显示「短视修复」问题？

**是，但要说清证据边界。** 代码库能证明的是「当前形态里存在短视修复留下的痕迹」，不能证明「agent 在修复过程中为什么这样做」——后者需要会话数据，不在本次口径内。

代码库内的证据集中在四类：

1. **机制叠加（S2）**：同一件事有两条路（投递队列 vs 9 处直投；审批记录 vs boss 待办；会议关闭的两个入口行为不一致）。
2. **抽象已有但未采纳 / 复制粘贴（S4、S10）**：`store.mapRow` 生产 0 次、52 处裸 SQL；7 份错误类、8 个 ID 生成器、21 个 row mapper；`readCredential`、`resolveProject`、curator 游标 SQL 各有两份拷贝。
3. **兼容层无出口（S6）**：web client 19 组别名 / 8 种响应外形 / 旧 refId 分支，对当前 hub 不可达，无删除条件；mock 回退 + `?empty=1` 测试开关互相锁死；dead columns / dead contract / dead exports。
4. **边界漂移（S9）**：`docs/mvp.md` §5.5 说「工具/HTTP 只做参数校验和权限判断」、§5.7 说「hub 不承载领域规则」，实际 hub 的 tools/api 里长出了建 worktree、开房间、订阅、加锁、审批分流等编排，且 hub 直接 SQL 16 处。

### Q2：当前代码是否足够健康？

**相对 `docs/mvp.md` 自身契约 + 变更安全性：基本健康，有结构性债务（局部集中），不需要推倒重来。**

支撑「健康」的硬事实：

- 门禁全绿且快：`tsc --noEmit` 0 错误；模块测试 77/77（README 写 66）；driver 握手 22/22（README 写 18）；`test-all.sh` 59 秒 ALL PASS；`build:web` 通过。
- 类型与边界是强项：生产代码仅 1 个 `any`、0 个 `@ts-ignore`/`as any`；`legacy/`、`spike/` 运行时 0 引用；模块无反向上依赖 hub/web/driver；测试是行为级（真 SQLite / 真 git / 真 unix socket / 真 Chrome）。
- 代码有明确文档锚点：9 个 ADR、104 篇文档、模块头注释引用设计文档；多数「债」是可指认、可单独修的。

支撑「有债务」的硬事实：

- 门禁的覆盖声明大于实际（见 §2.5），且 docker 用例会静默 skip；
- 重复与绕过抽象的量级可数（见 §2.2）；
- 存在一个**已复现的功能问题**（审批/待办耦合，见 §2.6）；
- 仓库没有 git，结构改动无法 diff review / 回滚。

### Q3：关于「3.2/5」

这是我在 8 个维度上按「相对契约的偏离度」做的**内部排序分**，不是可外推的健康评级：没有行业基线、没有权重共识、跨 4 条审查线的 rubric 不完全一致。对外建议只引用「基本健康 + 局部结构债」这个定性结论，以及每条债的 file:line 证据。

---

## 1. 审查方法与覆盖

**方法**：4 条只读审查线并行（含 Lead 自己），每条线先读 `docs/mvp.md` §5.5/§5.7、`docs/design.md`、ADR 建立「应该长什么样」的基线；再用两组清单找证据：

- 短视修复信号 S1–S10：就地特判 / 机制叠加 / 防御式堆叠 / 回避式改动 / 临时开关残留 / 兼容层堆积 / 测试迁就实现 / 缺结构方案 / 概念泄漏 / 重复与 magic number；
- 健康维度 H1–H8：分层 / 复杂度 / 重复 / 一致性 / 死代码 / 测试与门禁 / 文档对齐 / 可演进性。

每条结论要求 file:line 证据；能复现的复现；「文档化 MVP 取舍」与「无说明的债」分开计。

| 审查线 | 范围 | 读取方式 |
|---|---|---|
| Lead | `platform/`（7 文件，1,521 行）+ `hub/`（14 文件，2,755 行） | 逐文件全文 |
| modules-review | `modules/**`（10 文件，8,940 行） | 逐文件全文 + 直接调模块 API 复现 |
| surface-review | `web/src`（4,667 行）、`driver`（5,701 行）、`cli`（270 行）、`tests`（3,808 行）、`scripts`（7,107 行） | 关键文件全文 + 其余抽样，脚本重复度用脚本统计 |
| metrics-audit | 全仓 | 门禁实跑 + AST/导入/重复度指标 + 只读考古 |

**覆盖声明（诚信）**：

- **全读**：`platform/`、`hub/`、`modules/` 全部生产代码；`docs/mvp.md` 架构相关章节、ADR、`docs/methodology.md`。
- **精读关键路径 + 抽样**：`web/src/api/client.ts`、`mock.ts`、`realtime.ts`、`types.ts`、`ChatPage.vue`、`TodosPage.vue`、`driver/launch.ts`、`driver/plugin` 恢复段、`scripts/test-all.sh` 与 M 系列脚本、`render-run.mjs`/`capture.mjs` 部分。
- **未逐行**：`tests/` 按套件抽查（结论依赖「门禁全绿 + 测试风格抽样」）；`web/scripts/capture.mjs` 的 1,155 行只读了关键断言段；`spike/` 只在判断「是否被运行时引用」时抽查。
- 因此：§2.1–§2.4、§2.6 的证据强度高（逐行）；涉及 web/scripts 的结论强度中（抽样）；§2.5 的门禁结论高（实跑）。

---

## 2. 代码库证据

### 2.1 机制叠加：同一件事有两条以上的路（S2）

- **投递有两条通道**：`modules/delivery/index.ts` 有队列/订阅/追平/窗口状态机；hub 里另有 9 处 `manager.deliver` 直投绕过它（`hub/api.ts:241,336,450,478`、`hub/notices.ts:17`、`hub/tools.ts:385,447,707,728`），官方派发入口本身也直调（`hub/dispatch.ts:42`）。部分直投（验收反馈、离线提示）有业务理由，但没有统一策略，也没有「什么时候必须走队列」的规则。
- **审批与 boss 待办被塞进同一个机制**：`modules/todos/index.ts:681-716` 的 `requestApproval` 无条件 `raiseTodo`；niuma 的审批按 ADR-0008 §2 应由 leader 处理、不占 boss 待办，于是 hub 在调用后立刻把 todo resolve 掉（`hub/tools.ts:704-705`）——原模型不对、调用点补一下。
- **同一个领域动作两个入口、行为不一致**：关闭会议，HTTP 入口只关会议（`hub/api.ts:410-416`），工具入口还会退出订阅并 flush 通知（`hub/tools.ts:628-643`）。后加的补全了逻辑，旧入口没回头改。
- **测试钩子长进生产代码**：`/api/debug/*` 8 个端点无条件注册（`hub/api.ts:99,321,331,341,348,354,360,372`）；`AgentManager` 带 `attachFakeHost/fakeFrames`（`hub/agent-manager.ts:273-288`）；`AG_NO_SPAWN` 分支散落多处。
- **为破循环依赖使用运行时动态 import**：`hub/tools.ts:156`、`hub/attention.ts:75`。

### 2.2 已有抽象没被采纳：增量加完不收敛（S4、S10）

| 已有底座 | 现状 |
|---|---|
| `platform/store.ts` 的 `store.get/all/run/mapRow`（`store.ts:545-610`） | `mapRow/mapRows` 生产使用 **0 次**；其余 8 个模块 + hub 共 **52 处**裸 `store.db.prepare(...)` + `as unknown as Row`；只有最新的 todos 模块在用（8 次） |
| `platform/store.ts` 的 `newId/newEntityId/isId` | 模块里另有 **8 个 ID 生成器、4 种格式**；平台 `newId` 只有测试在用；5/9 抽样模块 ID 过不了平台 `isId` |
| 统一的 `{code,message,hint,retryable}` 错误形状 | **7 个手写错误类**（合计 ~350–400 行重复）、4 处 `toPayload` 完全重复；rooms 另用返回 union 的第二套机制；hub 靠 duck-typing `.toPayload()` 消费 |
| `platform/config.ts` | `AG_HOME` 在 4 个模块里被重新推导（agent、knowledge、containers、workspace） |
| row mapper | **21 个手写** `rowToX/xFromRow`，11 处裸 `JSON.parse` |

具体重复（可逐条对照）：

- `readCredential`：`hub/agent-manager.ts:247-256` vs `hub/curator/index.ts:155-163`；
- 「leader 当前项目」：`hub/curator/brief.ts:8-25` vs `hub/tools.ts:83-95`（兜底语义不同）；
- curator 游标 SQL：`hub/curator/index.ts:380-385` vs `hub/curator/watcher.ts:43-46` **逐字重复**；
- `audits` 插入 SQL 重复 4 次：`hub/workflows.ts:41`、`hub/agent-manager.ts:85,105`、`hub/curator/index.ts:585`；
- 10 份 `requireText/isNonEmptyString/requireId` 克隆；2 套进程执行封装（`containers:157-186` vs `workspace:232-262`）；2 套 git 调用（knowledge 同步 spawnSync vs workspace 异步）。

### 2.3 兼容层没有退出计划（S6）

- **web API 兼容层**：`web/src/api/client.ts` 有 19 组 camel/snake 别名、4 种 todos 外形、3 种 list 外形、旧 refId 解析路径（`client.ts:205-227,253-316,460-482,540-566`）。对照当前 hub 实际输出（`{ok:true,key}` + camelCase，`hub/api.ts:29-30,166-169,387-398`），多数分支不可达；没有契约版本、删除条件、客户端单测。注释写「兼容三种早期形态」，但找不到这三个形态的 producer（legacy/spike 里也没有）。
- **mock 回退与测试开关自锁**：`web/src/api/mock.ts` 为 `GET /api/todos` 回退 mock，注释说「等最低支持版本不再出现 501 后可删」，项目没有最低版本机制；`web/src/pages/TodosPage.vue:24` 的 `TODO(todos): 截图验收完成后删掉这个开关` 未删，因为 `web/scripts/capture.mjs:1093` 依赖它；而 capture 已起 `emptyHub`，本可直接用真实空数据。
- **SSE 单向降级**：`web/src/api/realtime.ts:89-94` 断线后永久改轮询，没有回切 SSE 的路径。
- **delivery 的 M1/M2 兼容模式**：`modules/delivery/index.ts:12,120` 保留「不注 store 就退化成内存队列」与 `flush()`（自述 M2 兼容），生产用 `flushDue`，`flush` 只有测试在用。
- **死 schema / 死契约 / 死导出**：`deliveries` 表在迁移 v3 加 6 列（`store.ts:375-380`），唯一写入点只写 `mode/status`（`hub/dispatch.ts:51`）；`platform/contracts.ts:153-167` 的 `Delivery` 接口无使用方；≥8 个无引用导出（`pendingAcceptanceFor`、`messageAuthorName`、`isAgentError/isWorkError/isTodoError`、`readReadyRecord`、`isoOf` 等）。
- **两套 schema 所有权**：迁移 v2 注释说 `workspace_repos`「改为平台迁移管理」，但 `modules/workspace/index.ts:128-135` 仍保留并执行自己的 SCHEMA；`container_project_configs` 由 `modules/containers/index.ts:131-137` 自建表，绕过迁移。

### 2.4 边界漂移：编排层长出领域规则（S9）

`docs/mvp.md` 的明确规则：§5.5 第 4 条「工具与 HTTP 接口只做参数校验和权限判断，业务在模块导出函数里」；§5.7「hub 只保留编排层职责，不再承载领域规则」。

实际：

- `hub/tools.ts`：`worker_spawn` 自己建 worktree、开办公室、加成员、订阅、拉起并投递（`tools.ts:406-453`）；`meeting_close` 遍历成员、退订阅、flush 通知（`tools.ts:628-643`）；`acceptance_submit` 建验收房间、订阅、加锁（`tools.ts:645-669`）；`approval_request` 做层级分流 + 立即 resolve（`tools.ts:692-721`）。
- `hub/api.ts`：验收裁决 ~70 行自己编排反馈、解锁、切房间、触发 curator（`api.ts:424-498`）。
- hub 直接写/读模块表：`deliveries` 由 `hub/dispatch.ts:51` 写（归属是 delivery 模块）；`hub/curator/index.ts:415-417` 直读 todos 模块的 `acceptances` 表；hub 内直 SQL 共 16 处。
- `hub/agent-manager.ts:7` 直接 import `driver/launch.ts`（反向依赖，是否允许未写进架构文档）。
- 3 种模块初始化风格并存：全局 `init/dispose`（work/workspace/containers/knowledge）、工厂闭包（rooms/delivery/inbox/todos）、显式传 store（agent/boss-memory）。

### 2.5 复杂度热点与门禁 / 文档失真

**复杂度热点**（局部，不是普遍问题）：

| 位置 | 体量 | 说明 |
|---|---|---|
| `hub/tools.ts` `handleTool` | 50 个 case，函数自身 582 行（`tools.ts:161-809`） | 每加一个工具加一个分支 |
| `hub/api.ts` `handleApi` | 21 个端点分支，函数自身约 424 行（`api.ts:88-530`） | 手写路由 + 编排混在一起 |
| `web/src/pages/ChatPage.vue` | 2,139 行（script ~667） | 房间列表/消息流/验收卡/浮窗四件事 |
| `driver/plugin/index.js` | 1,947 行 | 适配器核心 |
| `scripts/render-run.mjs` | 2,370 行 | 把一次 M7 剧本的叙事硬编码进「通用」报告器 |
| `driver/test/handshake.test.mjs` | 2,216 行 | 8 组工具转发用例各 ~90–110 行样板 |

**门禁与声明失真**（比代码债更值得先修）：

- `scripts/test-all.sh` 不是可信的「全量」：web 唯一行为级 E2E（`web/scripts/capture.mjs`，1,155 行 / 60 断言）不在门禁；`.vue` 完全不参与类型检查（~3,000 行，其中 ~700 行 script 逻辑）；`tests/`、`driver/` 不在根 `tsc` 范围；两个已死门禁无人发现（`test-hub.sh` 跑 0 个用例；`slice1-smoke.mjs` 引用不存在的 `.mjs`）。
- docker 相关测试在相隔一分钟的两次运行间从「实跑 PASS」变成「skip」，门禁仍打印 PASS —— 环境回归被静默吞掉。
- 文档数字过期：README 写「模块测试 66 / 握手 18」，实际 77 / 22；`docs/mvp-report.md` 写 M5 24/24（实际 39/39）、宣称 M6 24/24（没有 M6 脚本）；`driver/README.md` 写「11 组」（实际 22）；`web/screenshots` 比源码旧约 1 天。
- ADR 与实际相反但没标 superseded：ADR-0003「用 DSH 网关驱动」，`docs/validation.md:26` 的结论是「不用于驱动」，实际 driver 走 Host 插件路径；`docs/td-runtime.md` 描述的 `core/ runtime/ hub/` 目录结构已不存在。（ADR-0006→0007 是正确示范，但这个习惯没贯彻。）

### 2.6 一个已复现的功能问题：审批 / 待办耦合

- **现象**：leader 名下只要有任意一条 pending boss 待办，niuma 发起的审批就直接失败 `LEADER_HAS_PENDING`。
- **根因**：`modules/todos/index.ts:681-716` 的 `requestApproval` 把所有审批都当 boss 待办 `raiseTodo`；ADR-0008 §2 规定 niuma 审批由 leader 处理、不上报 boss。
- **补丁**：hub 在 niuma 分支创建后立刻 `services.todos.resolve(approval.todo.id)`（`hub/tools.ts:704-705`），「先造一条再立刻销掉」。
- **测试固化**：`tests/todos.test.ts:94-98` 把「审批也受同一条不变量约束」写成断言——测的是补丁行为，不是 ADR 行为。
- **结构性修法**：拆 `requestBossApproval`（要 raiseTodo）/ `requestLeaderApproval`（只落 approval 记录）两个入口；删 hub 的立即 resolve；更新测试断言到 ADR 行为；收回 `resolve` 的外部写权限。
- **验证**：复现脚本（leader 有 pending 待办时 niuma 发起审批应成功）+ `tests/todos.test.ts` 全绿。

---

## 3. 健康度评估（内部参考）

| 维度 | 分数 | 依据（代表性证据） |
|---|---|---|
| H1 分层/边界 | 3.5 / 5 | 模块无反向 import、web 不 import 服务端、legacy/spike 0 引用；但 hub 承载领域规则、16 处直 SQL、hub→driver 反向依赖、2 套 schema 所有权 |
| H2 复杂度 | 3 / 5 | 模块内部函数普遍小（仅 17 个函数 ≥80 行）；但两个巨型 dispatch、ChatPage 2,139 行是真实热点 |
| H3 重复 | 2 / 5 | 7 错误类 + 4 重复 `toPayload` + 8 ID 生成器 + 21 mapper + 2 套 exec/git + web 33 处别名 |
| H4 一致性/类型 | 4 / 5 | 类型极严（1 `any`、0 ignore）、错误形状统一；但 2 套错误机制、3 种 DI 风格、52 处 row cast、`curatorEnabled` 只在 watcher 生效（`hub/api.ts:487` 自动触发不检查） |
| H5 死代码/历史残留 | 3 / 5 | 无调试残留/TODO-FIXME（仅 1 个真 TODO）、无注释代码；但死 schema 列、死契约、死导出、死门禁、`legacy/`+`spike/` 无 VCS 管理 |
| H6 测试与门禁 | 3.5 / 5 | 77 模块测试 + 22 握手 + 11 集成门禁 59 秒全绿、行为级；但覆盖声明大于实际、类型门禁有缺口、docker skip、文档数字过期 |
| H7 文档/ADR 对齐 | 3 / 5 | 文档/ADR 是稀缺资产；但 td-runtime 过期、ADR-0003 被推翻未标 superseded、README/mvp-report 数字失真 |
| H8 可演进性 | 3 / 5 | 模块隔离 + 契约 + 测试让改动安全；但无 git、dispatch 单点、兼容层无退出、多个机制无 owner |

> 再次说明：这是相对 `docs/mvp.md` 契约与「变更安全性」的内部排序分，不是绝对健康评级。

---

## 4. 本次未覆盖 / 不能从代码库判断的

1. **行为原因**：agent 在修复过程中为什么倾向补丁——需要真实会话数据与对照，不在本次代码库口径内（附录 C 只列背景材料）。
2. **历史趋势**：仓库没有 git，无法做提交级趋势；`legacy/` 与里程碑文档可做粗略对照，本次未做，不影响「当前形态」结论。
3. **运行时 / 性能 / 安全 / 运维**：本次只做静态代码分析（安全仅覆盖明显暴露面：debug 端点、脱敏、权限检查），未压测、未威胁建模，属于另立主题。
4. **测试有效性深度**：只验证「门禁全绿 + 测试风格抽样」，没有覆盖率/变异测试证据；H6 的分数依赖抽样。
5. **外部基线**：没有同类平台的数据，所有分数不用于横向比较。

---

## 5. 工程建议（供排期决策，非结论）

> 原则：先修「让补丁不再是最优解」的环境和规则，再修具体债；每步独立可验证。

| 优先级 | 问题 | 动作 | 验证 |
|---|---|---|---|
| **P0** | 审批/待办耦合（已复现） | 拆 `requestBossApproval` / `requestLeaderApproval`；删 hub 立即 resolve；测试断言改 ADR-0008 行为 | 复现脚本 + `tests/todos.test.ts` 全绿 |
| **P1** | 门禁可信度 | `.vue`/`tests/`/`driver/` 纳入类型检查；`capture.mjs`、`dsh-load` 进门禁或明确标「手动」；docker skip 显式输出；文档数字由脚本生成；删死门禁 | `test-all.sh` 输出与 README 一致；故意破坏能被拦 |
| **P1** | web 契约层无出口 | 与 hub 冻结唯一响应形状（`{ok:true,key}` + camelCase），删不可达别名/外形分支；补 client 契约测试 | 删分支后 `capture.mjs` 通过 + 新增契约测试 |
| **P1** | 平台原语收敛 | 一个 `PlatformError` + 一个 ID 生成器 + `mapRow` 推广 + `platform/exec.ts`/`git.ts`/config 访问器 | 全绿 + 删掉的重复行数 |
| **P2** | 单 schema 所有权 | `container_project_configs` 进 MIGRATIONS；删 workspace 模块内 SCHEMA；清 dead columns/exports/`Delivery` 死契约 | 新库迁移 + 老库升级各跑一遍 |
| **P2** | dispatch 单点 | `hub/tools.ts` 表驱动工具注册；`hub/api.ts` 抽 router；直投/直 SQL 收口；测试钩子环境隔离 | 文件行数下降 + 现有 11 个门禁全绿 |
| **P2** | 基础设施与文档 | **给仓库初始化 git**（最高杠杆）；清理文档数字 / ADR 状态 / 死脚本 | `git log` 可追溯；文档与门禁一致 |

不建议现在做的：为「整洁」重写 `hub/tools.ts` / `ChatPage.vue` 全部实现（先修 P0/P1，再做有测试保护的重构）；一次性清理 `legacy/`、`spike/`、`runs/`（先 git 化并定归档策略）。

---

## 附录 A：门禁复跑结果（2026-11-27）

| # | 门禁 | 结果 | 耗时 |
|---|---|---|---|
| 1 | `./node_modules/.bin/tsc --noEmit` | PASS，0 诊断 | 1.75s |
| 2 | `bash scripts/run-node.sh --test tests/*.test.ts` | PASS 77/77 | 39.59s |
| 3 | `bash scripts/run-node.sh driver/test/handshake.test.mjs` | PASS 22/22 | 1.16s |
| 4 | `npm run build:web` | PASS（25 modules） | 1.41s |
| 5 | `bash scripts/test-all.sh` | ALL PASS（M0 7/7、M1 10/10、M2 14/14、M3 14/14、M4 20/20、M5 39/39、agent 17/17） | 59s |

不可靠点：docker 用例两次运行间由实跑变为 skip 而门禁仍 PASS；根 `tsc` 不覆盖 `driver/`、`tests/`、`scripts/`、`.vue`（合计约 16.7k 行）。

> 数据采集于 2026-11-27 17:10 前后；17:15–17:16 的并行改动新增了 curator 合并测试，当前测试数会略高于上表。

## 附录 B：各审查线独立结论

| 审查线 | scope | 分数（内部参考） | 独立结论 |
|---|---|---|---|
| modules-review | modules/（8,940 行） | 3.2/5 | 结构良好的核心、共享约定偏弱；模式存在但局限在集成接缝 |
| surface-review | web/driver/cli/tests/scripts（~22.7k 行） | 3/5 | 干净的内核 + 边缘的补丁沉积 |
| metrics-audit | 全仓 | 3.4/5 | 增量叠加、少收敛；门禁绿且快、类型严格、导入方向接近完美，债局部集中 |
| Lead | platform/ + hub/ | ~3.3/5 | 机制叠加、直 SQL/直投、测试钩子进生产、两个 dispatch 单点 |

## 附录 C：背景材料（行为侧，仅作假设来源，不作为本次结论依据）

- `.dsh-session-repair/README.md`：第一轮修复把 zstd 重压成单帧并只验证「按 id 完整读取」；结果会话从列表消失；第二轮「追加修复」按原生 header 契约重新分帧（`:23,34-38,58-67`）。
- `docs/report-full-run-202611270102.md:55,72,73`：「代码已修，但运行中仍靠换人解决」「代码已补，需下一轮验证」「用第 4 节作为下一轮修复清单」。
- `runs/*/transcript.txt`：出现「我按最小改动修」、commit 名带「补丁」、移动端 375px 连续 3 次运行各自补一条 e2e、测试断言改成 `sort().join(',')` 等片段；同时也存在「别在旧设计上打补丁」的反例。
- `skills/task-execution:35`、`skills/team-roles:20-21`、`skills/review-practice:8,31-39`、`skills/team-delivery:48,53-54`：实现侧鼓励最小改动、评审侧只查安全。
- **这些材料提示（但不证明）**：行为侧可能存在「补丁优先」倾向；若要证实，需要会话级数据与对照，建议另立主题。

## 附录 D：方法限制

- 仓库没有 git：无法做提交级 diff/趋势；「机制叠加」的时序判断只能从注释、当前形态与文档推断。
- 大文件与边缘层存在抽样（见 §1 覆盖声明）；相关结论强度已标注。
- 分数是综合判断，不是可复现基准；换人可能 ±0.5。
- 图/UI 只做了构建 + 代码阅读，未人工点验；docker 真实环境能力未全量验证。
- 审查期间仓库有并行改动（4 个文件，见开头「审查快照」）；本报告已复核受影响的行号，但未审查新增的 boss memory 合并功能，后续如继续演进需增量复审。

---

_审查过程未修改代码。此前误落盘的 skill 改动已全部回退；`skills/review-practice/SKILL.md` 与 `docs/prompt-review.md` 的内容、md5 与原始版本一致。_
