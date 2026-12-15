# CR-003：SECRETARY（全局秘书 / Boss Chief of Staff）

- 日期：2026-12-15
- 状态：**讨论中，未批准；不实现、不改 Stage 合同**
- 关联：[Stage1 17 agent 配置](../stage1/17-agent-configuration.md)、[D1 领域模型](../stage3/D1-architecture-overview.md)、[D3 工具/API](../stage3/D3-tools-api-contracts.md)、[会议实现](../../internal/app/meetings.go)

## 1. 产品意图

BOSS 的 leader 数量增长后，无法逐个查看所有 leader、记住每个 leader 做到哪；需要在 BOSS 与所有 leader 之间增加一个全局唯一的 **SECRETARY**：

- 代替 BOSS 对接 leader；
- 把 BOSS 的指令起草为给 leader 的可执行 prompt；
- 规范 leader 向上汇报；
- 与 BOSS 一同参会、做纪要、控场、主持结论；
- 帮 BOSS 汇总项目/leader 状态、召集会议、下发任务；
- 代替现在“一次性会议总结 LLM 调用”。

一句话：

> **SECRETARY = BOSS 的幕僚长：替 BOSS 管 leader 的沟通、节奏、记录和汇报。**

## 2. 已明确 / 倾向的方向

| # | 结论 | 状态 |
|---|---|---|
| 1 | SECRETARY 全局唯一 | 明确 |
| 2 | 只对接 leader；不直接指挥 niuma | 明确 |
| 3 | 每个 boss↔leader 直聊固定成员：boss + leader + secretary | 明确 |
| 4 | 它一般不出声；boss `@secretary` 或 boss 从全局入口明确下令时才发言 | 明确 |
| 5 | 它跟着 boss：boss 进入某房间，secretary 才实时订阅该房间；不是永久后台读所有房间 | 明确 |
| 6 | 从外面派它去找 leader 后，它处于“离开”状态，直到下一次被 boss @ | 明确 |
| 7 | 需要一个面板查看 secretary 现在在哪 | 明确 |
| 8 | 权限等同 boss（delegated），但具体边界待定 | 方向 |
| 9 | 可能要引入 site 概念，统一所有角色的“当前在哪” | 讨论中 |
| 10 | 待讨论完成后另开实现；目前不改角色/房间/会议代码 | 明确 |

## 3. 当前产品/代码缺口（as-built）

- 角色只有 boss / leader / niuma，没有 secretary；
- 直聊房间只有 boss + leader；
- agent 可同时是多个 room 的成员；`room_enter` 的 `activeRoomId` 只是 `room_read/room_say` 默认房间，不是真正“位置”；
- delivery 按 room membership + cursor，没有“当前 site / 实时订阅范围”；
- 没有 boss presence 上报；
- 会议是单 leader 会议；`meeting_request` / `meeting_close` 由 leader 发起/结束；
- 当前代码里没有找到“一次性会议总结 LLM 调用”（只有 meeting_request/close、会议房间/待办）；需要确认用户所指位置；
- 原型里的 Cmd+K 是全局搜索；实际 Web 未绑定快捷键。

## 4. 讨论清单 A–G（防止遗漏）

> 目前只讨论到 A；B–G 保留完整问题，逐个讨论。**未确认前不实现。**

### A. 在场 / 房间 / 订阅 / site

**已明确（2026-12-15 最终收敛）：**

- **`currentRoomId` 就是 site**；每个 agent 同一时间只有一个 currentRoomId；
- **每个 agent 必须始终有一个 site，没有“不订阅”状态**；
- **currentRoom 只决定实时投递**：只有当前 room 的实时消息推给 agent；其他 room 进入 backlog；
- **读取/发言权限由 room membership 决定，不由 site 决定**：
  - 不在某个 room，也可以调 tool 读取自己有权限 room 的积压；
  - 不在某个 room，也可以调 tool 向自己有权限的 room 发言；
  - 读 backlog / 发言不改变 currentRoom；
  - 当前 room 只是“实时收件位置”，不是权限边界；
- room 成员边界不变：
  - **leader room** = boss + leader + secretary；
  - **boss room** = boss + secretary；
  - **office room** = leader + niuma；
  - **meeting room** = 会议参与者；
  - 阿岚这类 niuma 只能看 office room 或它被拉进去的 room；
- 角色允许的 site：
  - **boss**：boss room / leader room / meeting room；
  - **leader**：自己的 leader room / office room / meeting room；
  - **niuma**：office room / meeting room；
  - **secretary**：与 boss 一致；被 boss 派去找 leader 时在目标 leader room（away），直到被 boss @；
- **leader 创建时默认在 leader room**；之后 site **不会自动变化**，最后在哪个 site 就是哪个；
- **boss 进入 leader room 不会自动切 leader**；
- **boss 在 leader room 发言后，强制把 leader 切到该 leader room**；
- **meeting room：@ 后强制把目标切到 meeting room**；
- **boss 或 secretary 找 leader：强制召回**；
- **boss 找 secretary：强制召回**；
- **boss room 是真实持久 room**，成员只有 boss + secretary；
- **boss 在 leader 列表 / 项目页 / 设置页时保留上一个 room 的 site**；只有进入“定义为房间”的领域才切换；
- **UI 要展示每个角色的 site**；具体布局/样式原型阶段决定。

**待定：**

1. **niuma 的默认 site**
   - 是创建时默认 office room 吗？
   - niuma 被 leader/boss 找时，是否也强制召回？召回目标是谁所在的 room？
2. **meeting 的进出场**
   - 创建会议 / 邀请参与者时，是否自动把参与者切到 meeting room？
   - 还是只有 boss/secretary @ 才强制切？
   - 会议结束后，参会者回哪个 site：leader room / office room / 上一个 room？
   - 会议 room 关闭后，如果某 agent 的 currentRoom 还是它，必须自动回退；回退规则是什么？
3. **initial site**
   - boss 首次进入、还未打开任何 room 时，site 是 boss room 吗？
   - secretary 初始 site 是否同 boss？
4. **强制召回的细节**
   - leader room 里 boss 发的**任何消息**都强制召回 leader 吗？还是只有“找/叫/问”类消息？
   - meeting room 的 `@` 由谁触发？boss 可以，secretary 可以吗？普通 agent 可以吗？
   - 被强制召回时是否给目标一个系统提示/“你被召回”事件？还是静默切 currentRoom？
   - 目标正在 meeting 中被 boss 从 leader room 召回，是否允许打断？
5. **room 关闭/失效后的 site 回退**
   - 当前 room 关闭后，currentRoom 必须立即切到哪？
   - meeting room 关闭、leader 被删除、office room 关闭分别怎么回退？
6. **boss room 细节**
   - 何时创建？是否在房间列表/搜索中出现？
   - cmd+k 打开的就是它吗？
   - boss room 的历史消息是否持久保存？
7. **当前文档/代码偏差**
   - 现在 `activeRoomId` 只是工具默认房间，delivery 按全部 room membership；需要按本 CR 修正文档和实现。

### B. 权限边界

- “权限等同 boss”具体包含哪些：查所有 leader/项目/知识库、读所有 boss 可见房间、创建项目、创建/启动/停止/删除 leader、审批/验收裁决、发消息、开会/关会、写知识库/白板？
- 破坏性操作（删除 leader、关闭验收、否决审批）直接执行还是 boss 确认？
- 明确禁止：token 轮换、系统设置、节点撤销、数据重置、改平台 prompt？
- 审计 actor=secretary，delegatedBy=boss？
- 是否允许 secretary 修改 leader 的 system prompt/config？还是只发消息/任务？

### C. 给 leader 起草 prompt / 汇报规范

- “起草 prompt”是一次性任务指令，还是修改 leader 的专属 prompt/system prompt？
- secretary 直接发给 leader，还是先给 boss 看/批准？
- “规范约束 leader 向上汇报”是：
  - 只写进 leader role prompt / hard rules；
  - 还是 secretary 截获、改写、聚合 leader 汇报后再给 boss；
  - 还是只做追问/纠正？
- boss 仍在直聊房间里时，原始 leader 消息 boss 仍然能看到；secretary 的上报规范作用边界是什么？
- secretary 是否要求 leader 按固定结构汇报（结论/进展/阻塞/需 boss 决策）？

### D. 会议 / 纪要 / 一次性总结

- 是否支持多 leader 同会（“给项目下所有 leader 拉一个会”）？
- 谁可以关闭会议：只有 secretary / boss，还是 leader 仍保留 `meeting_close`？
- “我让他结束他再结束”：secretary 是否必须等 boss 明确说结束？
- 结束前必须输出：会议结论、未确定事项、决策、owner、下一步？
- 会议纪要落到哪里：会议 room、知识库、白板、任务/需求？由谁确认？
- secretary 是否参加所有会议，还是只有它组织/boss 在的会议？
- 替换“一次性会议总结 LLM 调用”：当前代码未找到该调用，需确认位置/旧实现。
- 会议进行中 secretary 是控场者：如何打断/点名/收束？是否需要显式 `meeting_*` 工具权限？

### E. 全局入口 / UI

- 全局输入框（例如 Cmd+K）：
  - 是打开 boss↔secretary 的固定 room，还是独立浮层？
  - 历史是否保存为房间消息？
  - 是否支持“当前 leader/项目”上下文？
- Cmd+K 与全局搜索冲突：搜索移到哪里（`/`、`Cmd+P` 等）？
- 是否有常驻入口/未读（导航中的 Secretary）？
- Secretary 的房间消息、位置 panel、未决问题清单如何展示？
- 是否显示 “secretary 在场 / 跟随 / 离开” 状态？

### F. 记忆 / 未决问题清单

- 如何追踪 A–G 这类“未决问题”：
  - 自动提取 boss 消息里的问题；
  - 关联 leader 回答；
  - 状态：open / partial / answered / deferred / dropped；
  - 持久化在 Hub 还是 secretary session；
  - UI 是否只显示“未决 5”摘要；
  - 是否允许 boss 手动改状态/标记；
  - leader 是否能看到这份清单（倾向只 boss+secretary）。
- secretary 如何知道每个 leader 做到哪：
  - 自动维护 leader dossier（当前目标/进展/阻塞/最近汇报）；
  - 还是只按需读；
  - 何时更新、token 成本如何控制？
- 状态存哪里：knowledge/memory / 新 secretary ledger 表 / 文件？
- 是否允许 secretary 自动写知识库/白板/需求状态？哪些要 boss 确认？

### G. 生命周期 / 范围

- secretary 何时创建：setup 自动创建 / 内置 / boss 手动创建？
- 它选什么 runtime/model/prompt？能否更换 runtime？
- 全局唯一：能 stop、替换、重置 session 吗？
- 它在 Agents 列表/设置里显示吗？
- 是否有自己的待办/审批/收件箱？
- 属于 v1 还是 v1 后的 iteration？
- 若现在做，会影响：角色模型、prompt 分层、房间成员、delivery/presence、会议模型、工具权限、UI、审计；
- 需要新 CR 实施阶段与验收矩阵。

## 5. 讨论记录

- 2026-12-15：CR-003 建档；A 部分明确“三人直聊”“跟随 boss 实时订阅”“外部派出→离开直到被 @”“需要 position panel”；提出 site 概念；B–G 待逐个讨论。
- 2026-12-15：A 更新——**site 不做独立容器，site = 当前 room；`room_enter` 切换 currentRoomId；一个 agent 同一时间只有一个 current room**。待定：current room 是否决定 delivery、各角色默认 room、boss 不在 room 时的位置、meeting 切换、位置面板范围。
- 2026-12-15：A 再更新——**currentRoom 决定实时投递；其他 room 为 backlog，可不订阅读 backlog / 发言**；明确各角色可处 room 集合（boss/leader/niuma/secretary），UI 需显示 `site: xxx`；每个 agent 必须始终有一个 site。
- 2026-12-15：确认 **UI 展示每个角色的 site 位置**；具体组件/样式/摆放留到原型阶段决定。
- 2026-12-15：A 主体确认——**权限按 room membership；currentRoom 只决定实时投递；leader 默认 leader room 且不自动变；boss 进入不切，发言才强制召回；meeting @ 强制切；boss room 持久；非房间页面保留上一个 site**。

## 6. 不要做

- 未确认 A–G 前不写角色/会议/房间代码；
- 不把 secretary 当成一个普通 leader 或 niuma；
- 不把“跟随 boss”简化成永久读所有房间；
- 不用“只靠 prompt 记得”解决 A–G 遗漏。
