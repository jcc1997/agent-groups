# 使用手册（Boss 视角）

> 面向：日常使用 Agent Groups 的 boss。安装/运维见 [`operator.md`](operator.md)。

## 1. 开始使用

1. 打开终端里打印的地址（形如 `http://127.0.0.1:4517/?token=...`；token 只显示一次，URL 里的 token 会被浏览器收好并隐藏）；
2. 首次进入 `/setup`：8 步引导 —— 01–04 介绍 → 05 接入执行节点 → **06 创建秘书（必选，不可跳过）** → 07 创建首个 leader（可选）→ 08 创建首个项目（可选）；
3. 完成后进入秘书（Boss room）；之后从左侧导航切换 Leader、会议、项目、设置，顶栏可打开搜索（⌘K / Ctrl+K）与在场面板（site pill）。

> PWA：桌面 Chrome/Edge 或手机浏览器可「安装 / 添加到主屏幕」，安装后以独立窗口打开。离线时显示明确的离线兜底页（不展示伪造的在线数据；API 数据不缓存）；有新版本时页面底部提示，「更新」确认后才刷新，本机草稿不会丢。

> 没有安装任何 runtime 时：开发/演示可用 `AG_E2E_FAKE_RUNTIME=1` 启动 hub，会出现一个 `fake` runtime（不调真实模型，但消息/审批/验收流程都能走）。

> 可选 runtime 包括 Claude Code / Codex / Pi / DSH / OpenCode。**OpenCode 已完成常驻整改（M10，`opencode serve --stdio`），与其它 runtime 一样只接受 persistent、不接受 one-shot / fallback**；其免费模型（`opencode/deepseek-v4.1-flash-free` 等）与配置细节见 [`runtime.md`](../runtime.md)。

## 2. 界面地图

- **左侧导航**：Leader、**待验收**、会议、项目、设置（手机底部导航同）；顶栏有 site 在场面板与全局搜索（⌘K / Ctrl+K）。
- **Leader 列表**：最顶部固定「秘书」入口（未读、专属头像），点击进入 Boss room；下面是 leader 行（展示最后一条消息预览；最后一条是卡时带标签和标题）；
- **Boss room**（`/secretary`）：与秘书对话的固定房间；只有实际发消息才把 boss（及随行的秘书）的 site 切到这里；
- **Leader 房间**（`/leaders/:id/direct`）：与某个 leader 的常驻房间；消息、审批卡、会议请求卡、知会卡、裁决结果都在时间线里；右上可进入配置（`/leaders/:id/config`）。Leader 页只有这一个房间视图，没有「Leader 房间 / 验收」tab；旧验收房间链接（`/leaders/:id/acceptance`、`?room=`）会重定向到这里；
- **会议**（`/meetings`）：全局会议列表（待你确认 / 进行中 / 已结束）；会议房有 board / chat（移动端也有 chat 视图），结束只读；
- **项目**：项目 → 需求树 → 任务列表（branch/MR、负责人、依赖）；知识库文件树/阅读；需求白板（只读）；
- **设置**（`/settings/:section`）：访问、Secretary、Agents、执行节点、提示词、Skills 仓库、外观/语言、通知、数据、关于（10 节），支持深链。

## 2.1 团队（niuma）

- leader 可以带 niuma：打开 Leader 页 → 右上「配置」→ 团队 分区（`/leaders/:id/config` 的 05 团队）；
- 可创建 niuma（名字/runtime/角色模板/项目/prompt/继承）、启动/停止、单独改配置；niuma 继承 leader 的 runtime/model/权限（可覆盖），**不继承 leader 的人格 prompt 与 skills**（skills 由 leader 选，空人格回退默认 niuma 人格）；
- 每个 leader 有一个共享 office 房间（多 niuma 共处，room kind=`office`），**boss / secretary 不可见、不可读**；你能看到的是 niuma 状态/当前任务/工作区；
- leader 与 niuma 的沟通、任务推进由它们在 office 内完成，boss 通过 Leader 房间的卡片/验收参与；niuma 在 office 的发言（含 `mentions=[]` 的 Handback）会通知该 office 的 leader，即使 leader 当前在 Leader 房间 / 会议等其他房间，也不会因此把 leader 的 site 拉回 office。

## 2.2 Leader 配置

- `/setup` 8 步：01–04 介绍 → 05 执行节点 → **06 创建秘书（必选；名称默认 `Old Humpy`、可改/refresh，runtime/model/provider、**人格模板**默认 `secretary-default`（低自主助理/文书定位，可改/另存）、默认 skill `managing-up`）** → 07 可选首个 leader（名称/refresh、节点、runtime/model、**人格模板**默认 `leader-design-veteran`，可改/另存）→ 08 可选首个项目（默认名 + 自动 git；07/08 可跳过）。
- Leader 配置页（`/leaders/:id/config`，5 个分区）：基础（runtime/模型/provider/语言/继承/工作区/默认项目）、提示词/人格（固定层只读预览 + 5 内置模板选择/另存 + Prompt Preview）、Skills（当前 7 内置 skills、leader 默认 6；+ 自建/改；权限矩阵见下）、工具与权限（含 max_niuma）、团队；
- **角色层与 Skills（当前 prompt-v9）**：固定 L0（平台介绍 + 协作流程 + `Terms we use` 术语表 + hardRules）→ 可编辑 Persona（5 内置模板：`leader-design-veteran`[默认] / `leader-eng-pragmatic` / `leader-product-delivery` / `secretary-default` / `niuma-default`）→ Skills（**7 内置**：`platform-model`、`managing-up`、`team-delivery`、`task-execution`、`task-framing`、`project-playbook`、`review-practice`；**leader 默认 6**（除 `review-practice`）、secretary 仅 `managing-up`、niuma 无默认）。prompt-v6 追加：Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族（独立性优先于大小/价格；无则说明+独立证据）。prompt-v7 追加：先回复再干活（新请求/改派/纠正/启动指令先 `room_say` 收到+自己的话理解，再开工；不滥用 `no_reply`）；同房成员可见与直接协作（`room_members` / `whoami.currentRoomMembers`，用 `room_say` 点名 `agentId` 直接 handoff，不靠 Boss 转达）；需求归属只走 `requirement_owner`（`claim|transfer|release`）或 Boss 覆盖（`requirement_update` 不能改 owner；不要新建重复替换需求/cancel 原单绕行，in-flight 被挡找 owner 或 Boss）；`managing-up` 补入 decision-first 与 in-your-own-words 原文。prompt-v8 追加：先回执再干活明确对 leader 与 niuma 同样适用——收到需行动/回应的消息（新请求、Brief/任务、改派、纠正、评审/验收反馈、直接提问）尽快先在当前房间 `room_say` 回执（收到 + 自己的话复述 + 下一步），再开工；不滥用 `no_reply`（纯通知/无关消息才可）；Hub working/thinking 指示只是状态、不代替回执；Rollup 默认按任务逐项状态（验收 Rollup 另算）。退役 6：`secretary-duty` / `boss-alignment` / `team-roles` / `git-workflow` / `requirement-design` / `boss-communication` 旧别名。secretary 可改/删 platform 固定外一切；leader 可改/删 leader-created；`defaultSelected` 仅 boss；niuma 不可。`knowledge/boss/` 为 **leader + secretary 可读/写/删**（niuma 不可）。详见 [collaboration.md](../collaboration.md)、[glossary.md](../glossary.md)。
- **评测/运行状态**：prompt/skill 首轮评测已收尾（`inconclusive`；provisional），boss 已决定暂停 prompt/skill 深度测评，Frame v0 留档可选；**OpenCode 常驻整改已完成（M10，`opencode serve --stdio`）**，不接受 one-shot、不保留 fallback（详见 [runtime.md](../runtime.md)；历史 M10 记录见 [history.md](../history.md)）。
- 保存后下一次对话生效（agent 配置，含人格/技能选择）；配置变更有审计记录，可在 API `GET /agents/{id}/config/audits` 查看并回滚。
- **平台技能更新自动发布**：boss 更新平台内置技能（`body` / `name` / `description` / `enabled` 或重命名 slug）保存后，已选中该技能的现有 agent 自动拿到新内容（不逐个改 agent 配置）。**安全规则：只对 `idle` 的选中 agent 立即 Stop→Start 热更并保留会话；`running` / `starting` / `stalled` 绝不被停止或打断，保持原状态/会话/运行中内容，和 `stopped` / `error` / `created` 一样记为 `deferred`**：busy agent 在下一次显式 restart/Stop→Start 生效，`stopped` / `error` / `created` 在下一次显式 Start 生效；发布不会随后台/回合结束自动补热更；`archived` 跳过；未选中的不受影响。`defaultSelected` 变化与新建/删除平台技能只影响之后新建或显式选择的 agent，不追溯现有 agent；禁用期间改内容/改名不触发热更，重新启用时一起发布。每次有效发布写 `skill.publish` 审计（含已热更/延后/跳过/失败与 warning）；单个 agent 热更失败不影响技能保存。leader / secretary / boss 自建技能不自动发布/热更；保存后需下一次显式启动/重启/Stop→Start（或新 session）才生效，进行中的回合不会被自动打断。详见 [collaboration.md](../collaboration.md) §4。

## 3. 和 agent 对话

- 在 Leader 房间输入框发消息（Enter 发送，Shift+Enter 换行）；支持 `@` 成员（含 `@secretary`）与 `/skill` 候选；leader 的回复经实时推送出现，不需要刷新；
- 消息可带**引用卡片**（白板页/块、知识库文件、图片附件）：在输入框粘贴站内链接（`/projects/{id}/requirement/{req}?view=board`、`/projects/{id}/knowledge/{path}`、`/api/v1/images/{id}`），或点已有卡片上的「引用」插入；发送后卡片可点击跳回目标，只存引用、不复制内容（未知类型的卡片会被忽略，消息文字照常显示）；
- 如果 leader 状态是“未回复/失败”，列表/房间头会显示「未回复」并提供「重试」（重发你最后一条消息）；
- 断线会自动重连并补齐消息；页面顶部出现断线提示时等待恢复即可。

## 4. 待办与卡片

leader 需要你做决定时，会在 Leader 房间发**消息卡**；**同一 leader / 同一房间可以同时存在多张未决卡**，各自独立处理，处理一张不影响其他卡。消息本身是唯一事实源，没有单独的“待办”表。

| 卡片 | 含义 | 你的操作 |
|---|---|---|
| **审批卡** | 越界/风险/成本类请求：要做什么、风险、选项 | 同意 / 拒绝（可附说明；拒绝建议写原因） |
| **会议请求卡** | leader 申请开一次会议（主题、agenda、参与人） | 确认（创建会议室并进入）/ 暂不开（会议取消） |
| **验收请求** | leader 提交验收；Boss 在「待验收」清单处理（验收房间已退休，不再有验收 tab） | 通过 / 打回（见 §5） |
| **知会卡** | 不需要决策、但你应知道 | 无需操作 |
| **裁决结果** | 你刚才裁决的记录（消息） | 只读 |

- 裁决会立刻回传给 leader，它的后续回合会继续或调整；
- 卡片状态由服务端根据消息/裁决/会议派生，经实时事件更新；不再有“处理完才能发下一张卡”的限制。

## 5. 验收

1. leader 完成工作并自验后，提交验收（进入「待验收」清单；Leader 页没有验收 tab / 验收房间入口，历史 acceptance 行保留但不在 UI 暴露）；
2. **待验收清单**（左侧/底部导航「待验收」，`/acceptances`）是 Boss 唯一验收界面，列出所有 `submitted` 验收卡。一张卡可以对应多个需求，通过或打回对它们一起生效：
   - 每张卡显示需求 ID/标题、概要、提交 leader 与状态、提交时间与已等待时长、分支、证据、可解析的链接/图片、PR/MR、commit SHA、检查记录；
   - 标记（flag）按当前数据只读派生，不改历史数据：`leader_archived`（Leader 已归档）、`leader_missing`（Leader 缺失）、`duplicate`（同一需求还有其它待验收卡）、`superseded_candidate`（同项目有更新的相似需求，或同 leader 有共享 PR/SHA/分支的更新提交）、`stale`（等待 ≥24h，或需求/房间已结束/缺失）、`evidence_missing`、`evidence_mismatch`（同一 PR/SHA 也出现在另一个需求的待验收卡）；
   - 详情与证据都在该卡上，没有「查看验收卡」深链；旧验收房间链接 `…/acceptance`（含 `?room=`）会重定向到该 leader 的 `/leaders/:leaderId/direct`，不会 404；
   - 通过不依赖验收房间或 leader 成员行：Leader 已归档/缺失、遗留验收卡没有房间行时，仍可在清单里直接通过；
3. **通过**（待验收清单「通过」，确认弹窗可附可选说明）：`POST /api/v1/acceptances/{id}/approve`（Boss token；body 可空或 `{note?}`）；需求 accepted/关闭、关联未终态任务收敛为 done、该 leader 团队停止、存在的验收房间关闭（若房间/leader 已缺失则跳过）；幂等重放返回 `changed:false` 且不重复写审计；
4. **打回**（待验收清单，原因必填）：
   - 旧验收记为 `rejected`，验收房间关闭，leader 收到原因；
   - 需求回到 `open`（可继续/返工；若同一需求还有其它待验收卡则保持 `accepting`），下一轮重新提交时轮次 `round` 递增；**若需求已是终态 `accepted`/`closed`/`cancelled`，则保留终态与 `closedAt`，打回残留旧卡不会把已通过/已取消需求改回 `open`**；
   - 验收卡 / 决策消息 / 审计保留；leader 修好后重新提交，会更新同一张卡，不另发新卡；
5. **替代**（待验收清单「标记已替代」，或 Boss `POST /api/v1/acceptances/{id}/supersede`；secretary 可用 MCP `acceptance_supersede`）：
   - 原因必填；可选填替代需求 ID（须同项目）——例如旧图片池验收由新需求替代时填写新需求 ID；
   - 旧验收记为 `superseded`，验收房间关闭；旧需求关闭为 `cancelled`（若已是终态则保持；同一需求仍有其它待验收卡时——无论是否填写替代需求 ID——先保持 `accepting`，直至最后一张收尾）；新需求不改动；
   - 只标替代、不填替代需求 ID 时，同样收尾旧卡与旧需求；
6. **撤回**（leader 专用 MCP `acceptance_withdraw {acceptanceId}`）：仅提交该验收的 leader 可撤回自己的 `submitted` 卡；旧验收记为 `withdrawn`、房间关闭，非终态需求回到 `open`/`accepting`（终态需求保持终态与 `closedAt`）；其他 leader、niuma、secretary 不可代撤；
7. 不自动裁决旧卡：历史遗留的归档 leader 卡、重复卡、已被新需求取代的卡都由上述操作显式收尾；待验收清单与卡片路径不需要手工 SQL；通过/打回/替代/撤回都会写审计并可回查；
8. 观察与核对（Boss 只读 API）：
   - `GET /api/v1/acceptances?status=submitted`（也可 `accepted|rejected|withdrawn|superseded`，或 `requirementId=<id>` 过滤；返回 `acceptances[]` 含 `flags`、`ageHours`、`submittedAt`、`resolvedAt`、`evidence/urls/images/prs/shas/checks`）；
   - `GET /api/v1/acceptances/{id}/audits` 返回该验收的审计轨迹（新→旧）：`acceptance.submit`、`decision`（直接通过写 `outcome:"accepted"`、`decision:"approved"`；打回/旧房间裁决写 `rejected`）、`acceptance.withdraw`、`acceptance.supersede`；`detail` 含 `acceptanceId`、`requirementId`、`round`、`reason`，`acceptance.supersede` 另含 `supersededBy`；`actorId` 为 boss 或 secretary（secretary 行带 `delegatedBy: boss`）或 leader；
   - 需求侧 `GET /api/v1/requirements/{id}` 的 `status` / `acceptanceRound` / `closedAt` 与验收卡状态一致；
   - 需要 SQL 直查时：`SELECT actor_id, action, target, detail, created_at FROM audit_log WHERE target = '<acceptanceId>' ORDER BY id DESC;`；
9. 验收包写法由项目自己定（例如结果 + 逐条验收 + preview/复现步骤 + 图片如有）：本版只解析展示已有 evidence/summary 里的链接、图片、PR/SHA/检查文字，不新增 Hub 字段、不做强制校验，也不自动合并/部署。

## 6. 项目 / 需求 / 任务（只读）

- boss 侧只读：项目列表、需求树（状态/验收轮次/归属 leader）、任务列表（负责人、branch、MR、依赖、更新时间）；
- 工作由 agent 推进；你通过 Leader 房间 / Boss room、审批与验收参与，不需要直接改任务状态。

## 7. 知识库 / 白板（只读）

- **知识库**：按目录树浏览项目知识 markdown，可点开阅读；写入由 leader 负责；另有 `knowledge/agents/<id>/`、`knowledge/boss/` 自由文档目录供 agent/秘书使用（`knowledge/boss/` 为 leader+secretary 可读/写/删，niuma 不可；boss 在 UI 中以项目知识库为主）；
- **白板**：按需求打开只读白板；页签切换、块渲染、`((页#块))` 引用可点击跳转，失效引用会标出并汇总 warning；白板内容由 agent 维护。

## 8. 会议

- 会议由 leader 在 Leader 房间用 `meeting_request` 发起（当前版本 boss 侧没有“新建会议”按钮）；发起后在卡片里出现会议请求，并进入“会议”页的「待你确认」；
- 你在卡片上确认（或从会议页确认）后，服务端创建会议房间并把所有参会人（boss、secretary、多 leader、可选 niuma）带入；前端自动跳到 `/meetings/:id`；点“暂不开”则取消请求；
- 会议中可讨论，也可切到 board 看关联需求白板；讨论结束由 boss/secretary 结束会议（确认后房间关闭只读，已召回/离开的人不回位，仍在会的人回到会前 site）；已结束会议保留在全局列表可回看；
- 纪要由 secretary 按 workflow 产出（room 消息/项目知识）；**没有纪要也可以结束会议**，不提供一次性自动总结。

## 9. 设置与安全

- **访问**：token 轮换；生成新 token 后旧 token 立即失效，其他已登录浏览器会掉线，需要用新 token 重新打开；新 token 只在发起轮换的浏览器里自动保存。
- **运行时检测**：不再单独成节；创建或编辑 Secretary 时会检测 runtime 并可「重新检测」，各执行节点的可用 runtime 见「执行节点」；
- **Secretary**：秘书的 runtime/model/provider/**人格**（默认 `secretary-default`，低自主助理/文书定位，可编辑/另存）/**skills**（默认 `managing-up`）/状态/site；可保存、启动/停止、重启、重置会话；重置会话不清空知识文档；无新建/删除入口（秘书全局唯一、不可删除）；
- **Agents / 执行节点 / 提示词 / Skills 仓库**：leader 配置、执行节点加入/重命名/撤销、提示词（05 固定层预览 + 人格模板；旧 `role_*` 全局覆盖已移除）、技能仓库（当前 7 内置；leader 默认 6；+ 自建/权限/`defaultSelected` 仅 boss）；
- **外观/语言、通知**：主题/语言、浏览器通知授权；
- **数据 / 关于**：数据目录与日志路径、日志级别、自动 git 开关与状态、版本信息；
- 安全提醒：hub 默认只监听本机，不要把 127.0.0.1 端口直接暴露公网。

## 10. 当前版本限制（boss 视角）

- token 丢失且无法登录时，只能重置数据目录（会丢数据）；
- 未实现桌面端/安装包：从源码 `make build` 后运行；
- 容器/镜像能力不在 v1（见 [future](../future/README.md)）；Pi 真机回合尚未补齐验收；OpenCode 常驻整改已完成（M10，`opencode serve --stdio`；不接受 one-shot / fallback），真实 mid-turn steer/cancel、`permission.asked` 与敏感文件读取尚未真机实测（见 [history.md](../history.md)；规则层 v2.6.0 测试已有，真实 Mac 端到端待验收）；
- 图片上送/消息富文本 token、项目/知识 boss 全文搜索、成本统计面板为已知后置；公网 TLS/部署硬化（M12）已完成，当前生产 `v1.0.1-m14fix13`（2026-12-19）；
- token 丢失且无法登录只能重置数据目录；排障以日志与运行状态为主（见 [troubleshooting.md](troubleshooting.md)）。
