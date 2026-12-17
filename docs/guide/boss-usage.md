# 使用手册（Boss 视角）

> 面向：日常使用 Agent Groups 的 boss。安装/运维见 [`operator.md`](operator.md)。

## 1. 开始使用

1. 打开终端里打印的地址（形如 `http://127.0.0.1:4517/?token=...`；token 只显示一次，URL 里的 token 会被浏览器收好并隐藏）；
2. 首次进入 `/setup`：8 步引导 —— 01–04 介绍 → 05 接入执行节点 → **06 创建秘书（必选，不可跳过）** → 07 创建首个 leader（可选）→ 08 创建首个项目（可选）；
3. 完成后进入秘书（Boss room）；之后从左侧导航切换 Leader、会议、项目、设置，顶栏可打开搜索（⌘K / Ctrl+K）与在场面板（site pill）。

> 没有安装任何 runtime 时：开发/演示可用 `AG_E2E_FAKE_RUNTIME=1` 启动 hub，会出现一个 `fake` runtime（不调真实模型，但消息/审批/验收流程都能走）。

> 用免费模型试 prompt / skills：在 hub/node 机器上安装 `opencode`（v2）后，创建 leader/secretary 时 Runtime 选 **OpenCode**，model 留空即使用免费 `opencode/deepseek-v4.1-flash-free`（也可填 `opencode/big-pickle` 等免费模型；`opencode models` 可看当前可用清单）。不需要登录或 API Key；细节见 [`stage5/opencode-runtime.md`](../stage5/opencode-runtime.md)。

## 2. 界面地图

- **左侧导航**：Leader、会议、项目、设置；顶栏有 site 在场面板与全局搜索（⌘K / Ctrl+K）。
- **Leader 列表**：最顶部固定「秘书」入口（未读、专属头像），点击进入 Boss room；下面是 leader 行（展示最后一条消息预览；最后一条是卡时带标签和标题）；
- **Boss room**（`/secretary`）：与秘书对话的固定房间；只有实际发消息才把 boss（及随行的秘书）的 site 切到这里；
- **Leader 房间**（`/leaders/:id/direct`）：与某个 leader 的常驻房间；消息、审批卡、会议请求卡、知会卡、裁决结果都在时间线里；右上可进入验收（`/leaders/:id/acceptance`）与配置（`/leaders/:id/config`）；
- **会议**（`/meetings`）：全局会议列表（待你确认 / 进行中 / 已结束）；会议房有 board / chat（移动端也有 chat 视图），结束只读；
- **项目**：项目 → 需求树 → 任务列表（branch/MR、负责人、依赖）；知识库文件树/阅读；需求白板（只读）；
- **设置**（`/settings/:section`）：访问、运行时、Secretary、Agents、执行节点、提示词、Skills 仓库、外观/语言、通知、数据、关于（11 节），支持深链。

## 2.1 团队（niuma）

- leader 可以带 niuma：打开 Leader 页 → 右上「配置」→ 团队 分区（`/leaders/:id/config` 的 05 团队）；
- 可创建 niuma（名字/runtime/角色模板/项目/prompt/继承）、启动/停止、单独改配置；niuma 继承 leader 的 runtime/model/权限（可覆盖），**不继承 leader 的人格 prompt 与 skills**（M9；skills 由 leader 选，空人格回退默认 niuma 人格）；
- 每个 leader 有一个共享 office 房间（多 niuma 共处，room kind=`office`），**boss / secretary 不可见、不可读**；你能看到的是 niuma 状态/当前任务/工作区；
- leader 与 niuma 的沟通、任务推进由它们在 office 内完成，boss 通过 Leader 房间的卡片/验收参与。

## 2.2 Leader 配置

- `/setup` 8 步：01–04 介绍 → 05 执行节点 → **06 创建秘书（必选；名称默认 `Old Humpy`、可改/refresh，runtime/model/provider、**人格模板**默认 `secretary-default`（低自主助理/文书定位，可改/另存）、默认 skill `managing-up`）** → 07 可选首个 leader（名称/refresh、节点、runtime/model、**人格模板**默认 `leader-design-veteran`，可改/另存）→ 08 可选首个项目（默认名 + 自动 git；07/08 可跳过）。
- Leader 配置页（`/leaders/:id/config`，5 个分区）：基础（runtime/模型/provider/语言/继承/工作区/默认项目）、提示词/人格（固定层只读预览 + 5 内置模板选择/另存 + Prompt Preview）、Skills（当前 7 内置 skills / leader 默认 6；M9 时 6/5；+ 自建/改；权限矩阵见下）、工具与权限（含 max_niuma）、团队；
- **角色层与 Skills（M9 起，2026-12-17；M10 追加 `project-playbook`、prompt-v6）**：固定 L0（平台介绍 + 协作流程 + hardRules + `Terms we use` glossary **prompt-v6**（M9 通过时 prompt-v5）：Frame / Brief / Swarm / Handback / Rollup / Playbook；**prompt-v6 追加**：Brief 后信任 niuma、不反复 check-in、等 Handback 再 review；校验/审查用不同模型家族（不是同家族；独立性优先于大小/价格；无则说明+独立证据））→ 可编辑 Persona（5 内置模板：`leader-design-veteran`[默认] / `leader-eng-pragmatic` / `leader-product-delivery` / `secretary-default` / `niuma-default`）→ 当前 skills（**7 内置**：`platform-model`、`managing-up`、`team-delivery`、`task-execution`、`task-framing`、**`project-playbook`**、`review-practice`；**leader 默认 6**（除 `review-practice`）、secretary 仅 `managing-up`、niuma 无默认；M9 通过时 6 内置 / leader 默认 5；退役 **6**：`secretary-duty` / `boss-alignment` / `team-roles` / `git-workflow` / `requirement-design` / `boss-communication` 旧别名）。secretary 可改/删 platform 固定外一切；leader 可改/删 leader-created；`defaultSelected` 仅 boss；niuma 不可。`knowledge/boss/` 为 **leader + secretary 可读/写/删**（niuma 不可）。详见 [`m9-review.md`](../stage5/m9-review.md)（M9 已通过 boss 审阅，2026-12-17；M10 进行中）与 [`glossary.md`](../stage5/glossary.md)、[`project-playbook-skill.md`](../stage5/project-playbook-skill.md)；`managing-up`（原名 `boss-communication`）与 `task-framing`（替代 `requirement-design`）为 M9 审阅反馈 addendum。
- **M10 状态（2026-12-17）**：首批评测已收尾（frame-v0-pilot-subq / SubQ slim：4 valid / 2 timeout；judge t3 C0 偏好、t4 P 偏好；primary Δ0）→ **`inconclusive`（provisional；one-shot adapter；不 promote/reject）**；**boss 决定不再投入 prompt/skill 深度测评，Frame v0 留档为可选方法，后续以真实使用反馈为准**（[report](../stage5/evals/frame-v0-pilot-subq/report.md)）；**OpenCode 常驻整改进行中**（[runtime 接入标准](../stage5/runtime-integration-standard.md)；spike 尚无最终结果）；**M10 收口条件 = 常驻 adapter 通过 2-turn smoke**；M10 未完成，M11–M14 未开始。
- 保存后下一次对话生效；配置变更有审计记录，可在 API `GET /agents/{id}/config/audits` 查看并回滚。

## 3. 和 agent 对话

- 在 Leader 房间输入框发消息（Enter 发送，Shift+Enter 换行）；支持 `@` 成员（含 `@secretary`）与 `/skill` 候选；leader 的回复经实时推送出现，不需要刷新；
- 如果 leader 状态是“未回复/失败”，列表/房间头会显示「未回复」并提供「重试」（重发你最后一条消息）；
- 断线会自动重连并补齐消息；页面顶部出现断线提示时等待恢复即可。

## 4. 待办与卡片

leader 需要你做决定时，会在 Leader 房间发**消息卡**；**同一 leader / 同一房间可以同时存在多张未决卡**，各自独立处理，处理一张不影响其他卡。消息本身是唯一事实源，没有单独的“待办”表。

| 卡片 | 含义 | 你的操作 |
|---|---|---|
| **审批卡** | 越界/风险/成本类请求：要做什么、风险、选项 | 同意 / 拒绝（可附说明；拒绝建议写原因） |
| **会议请求卡** | leader 申请开一次会议（主题、agenda、参与人） | 确认（创建会议室并进入）/ 暂不开（会议取消） |
| **验收请求** | leader 提交验收，在验收房间展示 | 通过 / 打回（见 §5） |
| **知会卡** | 不需要决策、但你应知道 | 无需操作 |
| **裁决结果** | 你刚才裁决的记录（消息） | 只读 |

- 裁决会立刻回传给 leader，它的后续回合会继续或调整；
- 卡片状态由服务端根据消息/裁决/会议派生，经实时事件更新；不再有“处理完才能发下一张卡”的限制。

## 5. 验收

1. leader 完成工作并自验后，提交验收（Leader 行/验收入口出现标记）；
2. 打开验收房间（`/leaders/:id/acceptance`）：首条是验收卡（做了什么、怎么验证、证据、已知限制），之后可以追问；
3. 你选择 **通过** 或 **打回**：
   - 通过：需求关闭、该 leader 的团队停止、验收房间关闭，回到该 leader 的 Leader 房间；
   - 打回：必须填写原因；leader 收到后返工，验收房间关闭；
4. 验收通过/打回都会记录在案；验收卡与回执不会被删除。

## 6. 项目 / 需求 / 任务（只读）

- boss 侧只读：项目列表、需求树（状态/验收轮次/归属 leader）、任务列表（负责人、branch、MR、依赖、更新时间）；
- 工作由 agent 推进；你通过 Leader 房间 / Boss room、审批与验收参与，不需要直接改任务状态。

## 7. 知识库 / 白板（只读）

- **知识库**：按目录树浏览项目知识 markdown，可点开阅读；写入由 leader 负责；另有 `knowledge/agents/<id>/`、`knowledge/boss/` 自由文档目录供 agent/秘书使用（M9：`knowledge/boss/` 为 leader+secretary 可读/写/删，niuma 不可；boss 在 UI 中以项目知识库为主）；
- **白板**：按需求打开只读白板；页签切换、块渲染、`((页#块))` 引用可点击跳转，失效引用会标出并汇总 warning；白板内容由 agent 维护。

## 8. 会议

- 会议由 leader 在 Leader 房间用 `meeting_request` 发起（当前版本 boss 侧没有“新建会议”按钮）；发起后在卡片里出现会议请求，并进入“会议”页的「待你确认」；
- 你在卡片上确认（或从会议页确认）后，服务端创建会议房间并把所有参会人（boss、secretary、多 leader、可选 niuma）带入；前端自动跳到 `/meetings/:id`；点“暂不开”则取消请求；
- 会议中可讨论，也可切到 board 看关联需求白板；讨论结束由 boss/secretary 结束会议（确认后房间关闭只读，已召回/离开的人不回位，仍在会的人回到会前 site）；已结束会议保留在全局列表可回看；
- 纪要由 secretary 按 workflow 产出（room 消息/项目知识）；**没有纪要也可以结束会议**，不提供一次性自动总结。

## 9. 设置与安全

- **访问**：token 轮换；生成新 token 后旧 token 立即失效，其他已登录浏览器会掉线，需要用新 token 重新打开；新 token 只在发起轮换的浏览器里自动保存。
- **运行时**：查看 runtime 是否检测到、版本；装了新 runtime 后点重新检测；
- **Secretary**：秘书的 runtime/model/provider/**人格**（默认 `secretary-default`，低自主助理/文书定位，可编辑/另存）/**skills**（默认 `managing-up`）/状态/site；可保存、启动/停止、重启、重置会话；重置会话不清空知识文档；无新建/删除入口（秘书全局唯一、不可删除）；
- **Agents / 执行节点 / 提示词 / Skills 仓库**：leader 配置、执行节点加入/重命名/撤销、提示词（06 固定层预览 + 人格模板；旧 `role_*` 全局覆盖已移除）、技能仓库（当前 7 内置；leader 默认 6；+ 自建/权限/`defaultSelected` 仅 boss）；
- **外观/语言、通知**：主题/语言、浏览器通知授权；
- **数据 / 关于**：数据目录与日志路径、日志级别、自动 git 开关与状态、版本信息；
- 安全提醒：hub 默认只监听本机，不要把 127.0.0.1 端口直接暴露公网。

## 10. 当前版本限制（boss 视角）

- token 丢失且无法登录时，只能重置数据目录（会丢数据）；
- 未实现桌面端/安装包：从源码 `make build` 后运行；
- 容器/镜像能力不在 v1（已转 Stage Extra）；Pi 真机回合暂未验收；OpenCode（第 5 个 runtime）已接入并有本机真实免费模型 smoke，远程 Node 真实模型 smoke 未做、不读取 `opencode auth login` 全局登录态；
- 图片上送/消息富文本 token、项目/知识 boss 全文搜索为已知后置；Stage 4 重构与 M6 收口实现+验证完成（E2E 29/29 通过、distributed F1–F11 本地/远程 ALL PASS、F12 真实 Claude smoke PASS），**Stage 4 已于 2026-12-17 验收通过并关闭；Stage 5 进行中（2026-12-17 启动）**；
- 无成本统计/用量面板（v1 不做）；排障手段以日志与运行状态为主。
