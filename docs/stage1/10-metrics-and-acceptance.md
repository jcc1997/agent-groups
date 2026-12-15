# 指标与验收

## 1. 产品北极星

**boss 的有效决策次数 / boss 被打扰次数**：不是 agent 多能干，而是 boss 的注意力是否花在必须由他做的事上。SECRETARY 的目标是让 boss 不必逐个盯 leader。

## 2. 核心指标

| 指标 | 定义 | 目标 |
|---|---|---|
| boss 干预次数 | 除验收 / 会议 / 审批外的额外介入 | 越低越好 |
| 未决卡处理时间 | 卡片产生到处理 | 会议 / 审批 < 1 天；验收 < 3 天 |
| 打回率 | 验收打回次数 / 验收提交 | 有下降趋势 |
| 重复澄清次数 | boss 重复讲同一背景 | 接近 0 |
| 打开到处理 | 打开产品到处理一张未决卡 | < 5 分钟 |
| 离开后回来 | 离开 > 1 天后，处理积压时间 | < 30 分钟 |
| 会议响应 | meeting request 到 boss 确认 / 会议开始的时间 | 观测项，无硬目标 |
| 会议纪要覆盖 | 已结束会议中有 decisions / owners / next steps / unresolved 的比例 | 观测项，由 workflow 提升，不作 close 门槛 |
| 通过秘书的沟通占比 | 在老板房 / leader room（含 secretary）完成的 leader 沟通占比 | 观测项，上升 |
| 崩溃 / 卡死 | 平台不可用次数 | 0 |
| runtime 不可用 | agent 无法启动次数 | 可诊断、可恢复 |

## 3. 埋点事件

- `app.open`
- `todos.view`
- `todos.card.click`（type、leader）
- `chat.message.send`
- `meeting.request` / `meeting.confirm` / `meeting.decline` / `meeting.open` / `meeting.close`
- `meeting.auto_jump`（success / fail）
- `acceptance.open` / `acceptance.accept` / `acceptance.reject`
- `settings.copy_url` / `settings.refresh_token`
- `settings.secretary.save` / `settings.secretary.status` / `settings.secretary.reset_session`
- `secretary.create`（onboarding step 06）/ `secretary.tab.open` / `secretary.boss_room.message`
- `site.change`（from / to 类型）/ `site.panel.open`
- `runtime.detect` / `runtime.error`
- `agent.stalled`
- `error.api`（页面、错误码）

## 4. 流程验收标准

### 首次启动

- 安装命令可用；
- `start` 打印可访问 URL；
- 浏览器首次访问保存 token 并移除 URL token；
- 空数据进入首次引导（8 步：01–04 介绍、05 节点、06 秘书必选、07 leader 可选、08 项目可选）；
- **06 不能跳过**；无可用 runtime 时停在本步；创建失败停在本步并可重试；创建成功后出现唯一 secretary、boss room、leader room 三人成员；
- 介绍页「跳过」只跳到 05，不能跳过 06；
- runtime 状态可见。

### 搜索 / 通知

- **Cmd+K 仍是全局搜索**，能命中 leader / 项目 / 需求 / 知识库文件；不出现秘书入口；搜索不出现浏览器通知；
- 任何房间新消息产生浏览器通知，点击进入对应 room；boss room 通知进入秘书 tab / boss room；会议通知进入 `#/meetings/<id>`；
- 设置页能查看 / 重新请求通知权限；
- 未读：秘书 tab 未读点、leader 列表未读点、会议列表 / 房间未读、审批 / 知会标签。

### Leader / 房间

- 卡片可多张并存；room 时间线展示全部未决卡；列表固定最新消息预览；
- Leader 列表最顶部固定「秘书」tab，不是 leader row、不参与排序 / 搜索；点击打开 boss room；有未读点；
- 房间切换清楚（Leader 房间 / 验收）；leader 页**不再有会议 tab**；会议通过全局「会议」导航进入；
- 会议 / 验收是聊天室，不是表单页；
- 空 / 错误 / 离线状态明确；
- 手机可用（底部 4 tab：Leader / 会议 / 项目 / 设置）；
- 每个 agent 都有 site；在场面板展示 `Secretary → 全部 leader`（不列 Boss / niuma 行）；打开 room / 点击 leader / Cmd+K 不切 site；在 room 发消息才切。
- Leader / Secretary 列表行状态用小状态图标（`title` + 行 `aria-label`；行内无英文状态文案）；Secretary 用专属唯一头像；聊天消息文本 / 气泡最大宽约 72–78% 列宽（boss 右对齐同比例）。
- 桌面 >900 点击 leader / Secretary 行保持列表展开（窄栏），点右侧房间才展开；721–900 为页面栈 + 顶部 `返回 Leader 列表`；老板房无快捷指令。

### Leader 房间（leader room）

- 成员是 boss + leader + secretary；
- 发送 / 失败 / 重试；
- leader 忙碌 / 无响应有提示；
- 结论 / 审批卡片可见；结论卡片可展开证据；
- `@secretary` 可提及；只有 boss 的 @ 触发 secretary，leader 的 @ 无效；
- secretary 消息用独立 author 样式（`Secretary（代表 boss）`）；
- boss 在此发任何消息 → 强制把 leader site 切到该 leader room。

### 会议

- leader 只能在 Leader 房间发起 meeting request（列参会人、主题、议题），不能直接开 / 关会议；
- 请求进入全局会议列表「待你确认」；boss 确认后创建 meeting room；
- **boss 确认 → 全员自动进入（记 preMeetingSiteId）→ boss 前端自动跳转**；创建失败不跳转、不自动入场；
- 多 leader 会议；v1 所有会议含 boss + secretary；
- 讨论 +（关联需求时）需求共享白板；无关联需求只讨论；会议结束不锁定白板；
- 只有 boss / secretary（按 boss 指令）可 close；leader 无 close 入口；
- 关闭后：仍在 meeting room 的成员回 preMeetingSiteId；已被强制召回离开的保留当前 site；会议只读保留在「已结束」，成员可查历史；
- 纪要由 secretary 按 workflow 产出（decisions / owners / next steps / unresolved）；**没有“无纪要不能关会”的硬闸门**；**无一次性会议总结 LLM**；
- 会议 `@` 仅 boss / secretary 触发强制召回，不能拉入非会议成员；
- 不支持嵌套会议。

### 验收

- 验收房间成员 boss + 该 leader + secretary；niuma 不可；secretary 可读可发言、无验收卡、不是默认裁决人；
- 摘要 / 证据 / 已知限制齐全；
- 通过后需求关闭；打回原因可执行；
- 验收房间关闭 / 回退沿用原流程：裁决后回该 leader 的 Leader 房间；
- 手机可操作。

### SECRETARY

- 全局唯一；onboarding 第 06 步必选创建（非自动创建）；旧实例在秘书 tab / Settings 给一次性创建入口；
- 不能创建第二个、不能删除；Settings 可改 runtime / model / provider / system prompt / skills（默认选中 `secretary-duty`）/ 启停 / 重启 / 重置会话 / 查看 site / 选执行节点；
- 修改 system prompt / skills / model 下一次运行生效；切换 runtime 会重启并提示新会话；重置会话不清知识文件；
- Leader 列表顶部秘书 tab → boss room（持久，boss + secretary，boss room 是交付收件箱，有未读）；
- secretary site 始终与 boss 一致；被派去别处办事不改 site（`room_read` / `room_say`）；目标 leader 被“找”强制召回；
- 审计 actor=secretary、delegatedBy=boss；消息 authorKind=secretary；
- 无 away / 外派 / followBoss 状态；无额外 per-tool 硬权限或审批弹窗。

### site / 房间

- 五个 room kind：boss room / leader room / office room / meeting room / acceptance room；
- 每个 agent 任何时刻恰好一个 site；
- 只有发消息、强制召回、会议创建 / 关闭自动出入场、显式 `room_enter` 会切 site；
- 非房间页面保留上一个 site；关闭页面/刷新不回退；
- 权限按 membership：不在 room 的成员可读 backlog、可发言；非成员不可读/发；读写不改 site；
- niuma 默认 office room；没有 office room 不能创建 niuma；niuma 不可处于 acceptance room；
- 验收房间仍是 room / site，关闭回 leader room；持久 room 不关闭。

### 设置

- 复制访问链接；
- 刷新 token 后旧链接失效；
- runtime 检测与指引可用；
- **Settings → Secretary** 独立 section（不放进 Agents 普通列表；无新建 / 多实例入口）；
- 执行节点区域。

### 知识 / 记忆

- 三层：`knowledge/agents/<agentId>/`（owner 写、boss 读）、`knowledge/boss/`（secretary 写、boss + 所有 leader 读）、项目知识 `projects/<projectId>/knowledge/`；
- 无 `knowledge/secretary/` 目录；secretary 复用 `agents/<secretaryId>/`；
- 无 `boss_memories` / `open_items` / `leader_briefs` 等 DB 表；open items / leader briefs 是 secretary 个人目录自由文档；
- 无自动 curator；对话上下文归 runtime session；
- 需求白板保持 markdown 页（当前 `data/boards/<req>/<page>.md`，目标归项目下），不改成 JSON；
- 重置会话后个人知识 / 项目知识文件保留。

## 5. 体验验收（人工）

- boss 走一遍完整流程：8 步引导（第 06 步创建秘书）→ 秘书 tab 看汇报 → leader 的 Leader 房间 @secretary → leader 发起 meeting request → 确认 → 自动跳转会议房 → 多 leader 会 → 结束后回位、纪要可查 → 验收 → 关闭；
- 不问「这个按钮是什么意思」；
- 不需要读内部术语；
- 手机能完成 Leader 房间 / 会议 / 验收；
- 离开一天后回来能在 30 分钟内处理完积压；秘书 tab 有汇总。

## 6. 未决

- 指标采集是否默认开启 / 可关闭；
- 开源自托管下如何做匿名指标（当前建议：不做远程上报）；
- 会议响应 / 纪要覆盖等观测指标是否进入设置页展示（当前不做）。
