# 需求 owner 生命周期与 in-flight 保护

状态：已实现（2026-12-18，分支 `feat/owner-inflight`）。范围：Hub 读投影、MCP `requirement_owner`、Boss HTTP 覆盖/审计、7 个工作 MCP 工具的 in-flight guard（白板写入不在此范围）、Boss UI 只读状态与提示；**无 schema 变更**（复用 `requirements.owner_agent_id` 与 `audit_log`）。

## 0. 背景与规则

数据清理后遗留的旧 owner（如已不存在的 `proud-james`）仍写在 `requirements.owner_agent_id` 上，而 Hub 原来只在创建时设置 owner：没有认领/转移/释放入口，读接口也不显示 owner 是否还在职、是否有进行中工作，导致 leader 选中后无法提交验收，只能换单/重复建单。

业务规则（Boss）：

1. 别人的需求若**正在被处理（in-flight）**，其他 leader **不能认领/接管/改归属**，也不能在别人的需求上开始新工作，除非 Boss 显式允许（Boss override）。
2. 无主（`none`）或原 owner 已离开/已归档（`left`/`archived`）的需求必须清晰**可认领/可转交**，且不破坏历史任务、分支、验收证据。
3. 所有认领/转移/释放/覆盖都可审计（`who/when/from/to/reason/scope`）；释放为无主，不删除需求。

## 1. 读投影（列表/详情/工具一致）

`GET /api/v1/requirements`、`GET /api/v1/requirements/{id}`、`GET /api/v1/projects/{id}` 的 requirements，以及 MCP `requirement_read` / `project_read` / `requirement_create` / `requirement_update` / `requirement_owner` 的结果都带上同一组派生字段（只读、不落库、对旧客户端纯增量）：

| 字段 | 类型 | 含义 |
|---|---|---|
| `ownerAgentId` | string | 现有持久字段；空 = 无主 |
| `ownerStatus` | string | `none`：无 owner；`active`：owner 是**存在且未归档的 leader**；`archived`：owner agent 存在但 `status=archived`；`left`：owner agent 记录不存在**或已不是 leader**（旧数据残留） |
| `ownerName` | string? | owner agent 存在时的显示名；owner 缺失时省略 |
| `inFlight` | bool | 任一任务 `status=in_progress` **或** `ownerRunning=true` |
| `ownerRunning` | bool | `ownerStatus=active` 且 owner agent 当前 `status=running` |
| `inFlightTaskIds` | string[]? | 当前 `in_progress` 的任务 id（无则省略） |
| `inFlightTaskCount` | int | `in_progress` 任务数 |

派生规则在 `internal/domain/work/owner.go`（`DescribeOwner` / `ApplyOwnerSnapshot`），读路径在 `internal/app/requirement_owner.go`（`decorateRequirement*`）。

注意：`archived` / `left` 且旧任务仍在 `in_progress` 时，`inFlight=true`（工作痕迹仍可见），但**不算受保护**（owner 已不在职），仍可认领；认领后新 owner 为 `active` 且保留了 in-progress 任务，随即受 in-flight 保护。

## 2. 归属操作

### 2.1 MCP 工具 `requirement_owner`（leader / secretary）

```json
{
  "requirementId": "req_...",
  "action": "claim | transfer | release",
  "ownerAgentId": "<active leader id，可选>",
  "reason": "<可选；写入审计，最长 2000>"
}
```

返回（MCP 结果即 `data`）：

```json
{
  "requirement": { "...": "带第 1 节投影的 requirement" },
  "previousOwnerAgentId": "旧 owner id 或空",
  "changed": true,
  "action": "claim | transfer | release"
}
```

- `claim`：认领。leader 省略/空 `ownerAgentId` 表示归自己；**leader 不能替其他 leader 认领**（`FORBIDDEN`，提示让目标 leader 认领或由 secretary/Boss 转交）。secretary 必须传 `ownerAgentId` 指定在职 leader（可为无主/旧 owner 需求指定，也可在非 in-flight 时给在职 owner 的需求换人）。
- `transfer`：转交。必须传 `ownerAgentId`（目标在职 leader）。leader 只能转**自己的**需求；secretary 可转非保护需求（含无主/旧 owner 需求）。stale/unowned 需求上非 owner 的 leader 必须 `claim` 后再 `transfer`。
- `release`：释放为无主（`owner_agent_id=""`）。leader 只能释放**自己的**需求；secretary 可释放非保护需求。`release` 不接受非空 `ownerAgentId`（`BAD_ARG`）。
- 幂等：目标 owner 已等于当前 owner（含释放无主需求、leader 认领自己的需求、transfer 给自己）返回 `changed:false`，**不写 `updated_at`、不写审计**，不报错。
- 目标校验：非空目标必须是存在、`role=leader`、非 `archived` 的 agent，否则 `NOT_FOUND`（不存在）或 `BAD_ARG`（`ownerAgentId must be an active (non-archived) leader`）。
- 非 leader/secretary 调用返回 `TOOL_FORBIDDEN`。

### 2.2 Boss HTTP 覆盖（唯一绕过 in-flight guard 的入口）

```http
POST /api/v1/requirements/{id}/owner
Authorization: Bearer <boss token>
Content-Type: application/json

{
  "ownerAgentId": "<active leader id> 或 "" 表示释放",
  "reason": "Boss 显式说明为什么在 in-flight 时改归属",
  "scope": "in-flight"
}
```

- 仅 `requireBoss`（Boss token）；agent token / 无 token 均 401/403。
- `ownerAgentId` 字段**必须出现**（`""` 才表示释放；缺字段 400）；非空目标仍需是 active leader（存在/leader/未归档）。
- `reason`、`scope` **必填**且去空白后非空（`reason` ≤ 2000、`scope` ≤ 200）。`scope` 是本次覆盖的显式范围说明，推荐 `in-flight`（覆盖进行中保护）、`owner`（普通改派/释放）、`stale-owner`（修旧 owner）；服务端不按枚举拒绝，只要求非空并写入审计。
- 成功返回与 MCP 同形的 `data`：`{requirement, previousOwnerAgentId, changed, action:"override"}`；`requirement.ownerStatus` 已是新 owner 的投影。
- 这是**一次性的所有权写入**：直接把 `owner_agent_id` 设为请求目标，不签发任何 bypass token。覆盖后若新 owner 是 active leader 且需求仍 in-flight，其他人照样被 guard 拒绝；要再改必须再次覆盖。
- 不满足目标/需求不存在/缺少 reason 或 scope → 404/400，状态与审计不变。

### 2.3 Boss 归属审计读取

```http
GET /api/v1/requirements/{id}/owner/audits?limit=20
Authorization: Bearer <boss token>
```

返回 `{requirementId, audits:[{id, actorId, action, target, detail, createdAt, delegatedBy?}]}`，按 `id` 倒序（新→旧），仅包含 4 个归属审计 action（不含 `requirement.create`、`task.*`）。`detail` 是 JSON 对象（原样解析）。`limit` 默认 20，上限 100。

> 非 Boss 的归属操作只走 MCP（现有 agent 接口模式）；没有对 agent token 开放的 HTTP 写入口。Boss 覆盖与审计读取是 Boss token HTTP API。

## 3. 权限矩阵

`secretary` 在现有 D3 §13.5 下是 project actor，但**不是 Boss**：in-flight 保护对 secretary 同样生效。

| 当前 owner 状态 | leader（非 owner） | secretary | 当前 owner 本人 |
|---|---|---|---|
| 无主 `none` | `claim` 归自己 ✅；`transfer`/`release` ❌（先 claim） | `claim`/`transfer` 指定 active leader ✅；`release` 无主为幂等 no-op ✅ | — |
| 旧 owner `left` / `archived` | `claim` 归自己 ✅（即使旧任务 in-progress）；`transfer`/`release` ❌（先 claim） | `claim`/`transfer`/`release` ✅ | 不可能（已不在职） |
| 其他 active leader，**非 in-flight** | `claim`/`transfer`/`release` ❌（`FORBIDDEN`，提示找 owner transfer 或 Boss 覆盖）；`requirement_update`/`task_*` 保持既有 D3 行为（guard 不触发；白板写入亦不在 guard） | `claim`/`transfer`/`release`（改派/释放）✅；`requirement_update`/`task_*` 保持既有行为 | `release`/`transfer` ✅ |
| 其他 active leader，**in-flight** | `claim`/`transfer`/`release` ❌；`requirement_update`/`task_create`/`task_update`/`task_status`/`task_assign`/`task_note` ❌（`FORBIDDEN` + owner/in-flight 原因 + Boss 覆盖 hint）；**仅这 7 个 MCP 工具，白板写入不在范围** | 同左，全部 ❌（`FORBIDDEN`，non-Boss actor 不例外）；提示找 owner 或 Boss 覆盖 | `release`/`transfer` ✅（自己的需求即使在 in-flight 也可释放/转交）；`requirement_update`/`task_*` ✅ |
| 任意状态 | — | — | **Boss HTTP 覆盖** ✅（必填 reason/scope，写审计） |

说明：

- **active 但非 in-flight 的另一 leader 需求**：按“leader 只 claim 无主/旧 owner，其他 active leader 的需求要求 owner 本人或 Boss”执行；secretary 在非 in-flight 时可改派/释放（见上表）。不接受 leader 直接抢 active owner 的需求。
- **任务归属**：leader 对任意需求可建/改任务（D3 既有权限），但受 in-flight guard 限制；niuma 只可编辑自己的任务，guard 不适用（niuma 不是 project actor），所以 owner 的 niuma 仍可继续工作。
- **guard 的 in-flight 判定**：`ownerStatus=active`（他人为 owner）且 `inFlight=true`（有 `in_progress` 任务**或** owner agent `status=running`）。计算在每个工具调用里通过当前 DB 状态完成；`task_create` 与归属修改在事务内执行 guard + 写入。
- **guard 范围（仅 7 个 MCP 工具）**：只有 `requirement_owner`、`requirement_update`、`task_create`、`task_update`、`task_status`、`task_assign`、`task_note` 受 in-flight guard 保护。`whiteboard_tools.go` 的白板写入（`block_*` / `page_*` 等）**不在拦截范围**：非 owner 的 project actor 在 active-other in-flight 需求上仍按既有 board 权限写白板，写入照既有逻辑记 `board.*` 审计，但不会返回 in-flight `FORBIDDEN`。文档与 UI 文案明确此边界，不宣称“所有修改都会被拦截”；如需把白板纳入 guard 作为后续增强。
- **例外主体**：owner 本人可 release/transfer/修改自己的需求并操作任务（即使 in-flight）；owner 的 niuma 可继续编辑自己拥有的任务。守卫只针对“他人为 owner 且 in-flight”时的其他 project actor（leader/secretary），不改变 niuma 的任务 owner 权限。

### 3.1 可执行错误

in-flight guard 返回 `FORBIDDEN`，`message` 明确 owner 与 in-flight 原因，例如：

```text
requirement is owned by another active leader and in-flight: Sunny Hana (sunny-hana) — 1 in-progress task(s): task_x
```

`hint` 直接给出 Boss 覆盖入口（含当前 requirement id、必填字段与 `scope` 示例），**错误本身即可行动**：

```text
non-Boss actors cannot claim, change, take over or start work on another active leader's in-flight requirement via requirement_owner, requirement_update or task_* tools (whiteboard writes are not guarded); ask the owner to transfer/release it, or ask Boss to override via POST /api/v1/requirements/<id>/owner with {"ownerAgentId":"<active leader id, or empty to release>","reason":"...","scope":"in-flight"} (Boss token)
```

`error.details` 同时给出结构化字段：`requirementId, ownerAgentId, ownerName, ownerStatus, inFlight, ownerRunning, inFlightTaskIds, inFlightTaskCount, action, protected, bossOverride{method,path,required}`。

非 in-flight 的 active owner 拒绝（`FORBIDDEN`）message 为 `requirement is owned by another active leader: <name> (<id>)`（不声称 in-flight），hint 同样指向 owner 转交 / Boss 覆盖；`details.protected=false`。

## 4. guard 覆盖的工具

生效范围仅下表 7 个 MCP 工具；`whiteboard_tools.go` 的白板写入不在 guard 范围（仅按既有权限与 `board.*` 审计，不因 in-flight 被拦截）。

| 工具 | guard 行为 |
|---|---|
| `requirement_owner` | 见权限矩阵：其他 active owner 的 in-flight 需求上，非 owner 一律 `FORBIDDEN`；active 非 in-flight 上 leader 被拒、secretary 可改派/释放 |
| `requirement_update` | 非 owner 的 leader/secretary 对 active-other in-flight 需求编辑 → `FORBIDDEN`；owner 本人/无主/stale 不受影响 |
| `task_create` | 在插入任务的同一事务内检查：非 owner 的 leader/secretary 在 active-other in-flight 需求上新建任务 → `FORBIDDEN`（无副作用、无 task/audit） |
| `task_update` / `task_status` / `task_assign` / `task_note` | 非 owner 的 leader/secretary 对 active-other in-flight 需求下的任务做修改/状态变更/指派/备注 → `FORBIDDEN`；owner 与拥有该任务的 niuma 仍可操作 |

**保持不变**：`acceptance_submit`（A1 验收契约，见下）；无主/旧 owner 需求的任务创建/编辑；general `requirement_update` 仍不允许改 owner（归属只能通过 `requirement_owner`/Boss 覆盖）；白板写入保持既有 board 权限与审计（不被 in-flight guard 拦截）。

### 4.1 A1 验收契约兼容

`acceptance_submit` **未改动**，`internal/app/acceptance_contract_test.go` 全部保留通过：

- 非空 owner 且不是调用 leader：仍为 `FORBIDDEN` / `requirement belongs to another leader`（hint 空，精确匹配）。**旧 owner（left/archived）需先 `requirement_owner claim` 把 owner 变成自己，再提交验收**（claim 后 owner 是 active leader 且通常 in-flight，但 owner 本人提交验收是允许的）。
- 无主需求：A1 既有行为不变（任意 leader 可提交验收；提交不自动写 owner，owner 仍为空），见 `TestAcceptanceContractNoOwnerRequirement`。推荐 leader 先 `claim` 再干活，以便 in-flight 保护其他 leader。
- owner 本人：正常提交验收，不受 in-flight 影响。

## 5. 数据、更新与审计

- **只改两列**：`requirements.owner_agent_id`、`requirements.updated_at`。不删除需求、不改 title/goal/acceptance/tasks/acceptance 记录/branch/MR/证据；`owner_agent_id` 可为空字符串（释放）。
- 归属修改在 `WithTx` 中完成读取-校验-更新-审计；`task_create` 的 guard 与插入同事务。
- **已知加固项（F3）**：`requirement_owner` 与 `task_create` 的 guard+写入在同一事务；`requirement_update`、`task_update`/`task_status`/`task_assign`/`task_note` 目前先读需求/任务做 guard，再另行写入（非同一 `WithTx`）。并发归属/状态变化与写入之间的 TOCTOU 加固列为后续（不改变本期规则）。
- 归属实际变更时写 `audit_log`（`action` 为下列之一）：
  - `requirement.claim`、`requirement.transfer`、`requirement.release`（MCP `requirement_owner`）
  - `requirement.owner.override`（Boss HTTP 覆盖）
- 审计行：`actor_id` = who（Boss 覆盖为 `boss`；secretary 经 MCP 操作按既有 `auditWith` 约定派生 `delegated_by='boss'`，`actor_id` 仍为 secretary），`created_at` = when，`target` = requirement id，`detail` JSON 包含：
  `requirementId, from, to, fromOwnerStatus, reason, scope, override, inFlight, ownerRunning, inFlightTaskIds, inFlightTaskCount, actorRole, action`。
- 幂等 no-op（目标 owner 已等于当前 owner）：不改 `updated_at`、不写审计；`changed=false`。
- 无 schema 迁移、无新表；投影完全派生自现有 `requirements`、`agents`、`tasks`。
- 归档/离开 leader 时不自动清空 `owner_agent_id`（避免隐式数据改写）：投影把其标为 `archived`/`left`，需求按规则可认领。

## 6. UI

- **Boss 需求详情**（`web/src/components/project/RequirementDetail.vue`）：显示 owner（在职可点开直聊；`left`/`archived`/无主显示静态 owner 名或 id + 状态）、`ownerStatus` 状态芯片（在职/已离开/已归档/无负责人）、in-flight 芯片（`进行中工作 N` / `负责人运行中`，受保护时红色）；并显示提示块：
  - active + in-flight：除负责人本人（及其授权 niuma 继续处理自己的任务）外，其他人暂不可认领/接管；文案明确仅 `requirement_owner` / `requirement_update` / `task_*` 工具被拦截、白板写入不在该拦截范围，并展示 Boss 覆盖 API 路径与必填 `reason/scope`；
  - active 非 in-flight：由在职 leader 负责的说明（owner transfer / secretary reassign / Boss 覆盖）；
  - left/archived/无主：可认领，并展示 MCP `requirement_owner` 的 claim 调用提示；`left` 文案为“已离开或不再是 leader”（覆盖缺失 agent 与非 leader 旧 owner）。
- **桌面/移动需求列表**：owner 标签 + 状态芯片 + in-flight 芯片（`DesktopProjectPage.vue` / `MobileProjectPage.vue`），复用 `web/src/lib/requirementOwner.ts` 的纯函数。
- **只读范围**：本 PR 不新增 UI 点击式认领/转交/覆盖按钮（leader 侧 Web UI 尚不存在）；leader 的可用认领路径是 MCP `requirement_owner`（如 `{"requirementId":"req_...","action":"claim"}`），Boss 的可用覆盖路径是 `POST /api/v1/requirements/{id}/owner`。UI 操作按钮/E2E 流程列为后续 gap。
- 兼容旧响应：`web/src/api/projects.ts` 的 `normalizeRequirement` 解析新字段，缺失时按 `ownerAgentId` / `inFlightTaskCount` / `ownerRunning` 安全回退（旧后端数据不会崩）。

## 7. 测试

- 领域纯逻辑：`internal/domain/work/owner_test.go` — 投影（active/running/archived/left/none、任务与 owner 运行两类 in-flight）、权限矩阵、no-op、校验、错误 detail、审计 action 映射。
- 应用/真实 SQLite/MCP 工具：`internal/app/requirement_owner_test.go`、`requirement_owner_guard_test.go` — 投影（detail/list/project_read/创建/更新）、认领（无主/left/archived/secretary/active 非 in-flight、现有非 leader owner 视为 `left` 并可认领）、转交/释放/目标校验/no-op、in-flight 拒绝与零副作用、`task_create`/`task_update`/`task_status`/`task_assign`/`task_note`/`requirement_update` guard、owner 与 niuma 仍可工作、无主/stale 不破、白板写入不在 guard（secretary `block_insert` 仍成功且写 `board.block_insert` 审计）、A1 精确拒绝、Boss 覆盖（必填 reason/scope、assign/release、active/left target、审计谁/何时/from/to/reason/scope、无 bypass token、覆盖后仍受保护）、Boss 审计读取/过滤/limit/未知需求。
- HTTP/MCP 端到端（httptest + 真实路由）：`internal/hub/requirement_owner_test.go` — 列表/详情/项目详情投影、MCP guard 错误结构与 hint、Boss 覆盖鉴权（无 token 401 / agent token 403）、缺字段 400、有效覆盖/释放、audit 读取及鉴权、释放后 MCP claim、claim 后再保护。
- Web：`web/test/smoke/requirement-owner.test.ts` — 投影归一化（camel/snake/旧响应回退）、`requirementOwnerView` 各状态/保护/提示、`RequirementDetail` 组件状态/警告/claim/override 提示渲染。
- 既有回归：`go test ./...`（含 A1 acceptance contract、R1 conformance、G2 架构、node/runtime 等）、`make check`、`pnpm test:unit`、`pnpm typecheck`；结果见 PR 描述。

## 8. 已知缺口 / 后续

1. **UI 操作按钮**：Boss/leader 在详情内点击式 claim/transfer/release/override + 表单（reason/scope）尚未实现；当前只读展示 + MCP/HTTP 可执行路径。E2E 尚未覆盖归属 UI 流程（仅有既有管理员需求详情用例）。
2. **E2E owner flow**：可在后续补 Playwright：seed stale owner → leader MCP claim → Boss 覆盖 → UI 状态/警告更新。
3. **owner 离开/归档的数据清理**：不自动改 owner；后续数据修复脚本/迁移若清理 owner，应保留审计（本 PR 无生产 DB 操作）。
4. **Web owner 侧 UI**：leader 日常通过 MCP 工具操作；如后续做 leader Web 端，可复用 `RequirementOwnerView` 与同一 API。
5. `scope` 目前为必填非空字符串（推荐值已写入文档/示例），未强制枚举；如需更强约束可在不破坏客户端的前提下加校验。
6. **guard 范围不含白板写入（F2）**：仅 7 个 MCP 工具受 in-flight guard 保护；`whiteboard_tools.go` 的 board 写入仍按既有权限与 `board.*` 审计，不被 in-flight 拦截。若要把白板纳入保护，应另开变更并同步矩阵/错误提示/测试。
7. **TOCTOU 加固（F3）**：`requirement_update`、`task_update`/`task_status`/`task_assign`/`task_note` 的 guard 读取在写事务外（`requirement_owner` 与 `task_create` 已在同一事务）；后续将 guard 读+写收进同一 `WithTx`。
8. **task-owning project actor 自锁（F4，已知限制）**：leader/secretary 若恰好是其他 active leader in-flight 需求下某任务的 owner，仍会被 requirement guard 拦截该任务的编辑/状态/备注（niuma task owner 不受影响）。这是“非 owner 的 project actor 一律拦截”的已知边界，后续可细化到允许 task-owning 项目角色并补测试。
9. **`requirement_create` 目标校验（F5）**：secretary `requirement_create` 的 `ownerAgentId` 仍沿用既有校验（只要求 leader，可指向 archived leader）；新 claim/transfer/override 目标要求 active 非归档 leader。此类需求投影为 `archived` 且可认领；后续对齐创建校验或由产品决定。
10. **现有非 leader owner 测试（F5）**：domain + app 层已覆盖“owner 指向现有非 leader agent → `left`，可被 leader claim”；HTTP/UI 的该状态走同一派生 helper（web 纯函数有 `left` 文案断言）。如需再补 HTTP fixture 可后续加。
