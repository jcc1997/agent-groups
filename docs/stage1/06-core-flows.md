# 核心流程

> 产品里所有交互都发生在「房间」里：leader room（Leader 房间）、meeting room、acceptance room、boss room、office room 本质都是聊天室；Leader 页按 leader 组织房间，会议从全局「会议」进入，秘书固定在 Leader 列表顶部。每个 agent 都有一个 site（当前所在房间），规则见 [27-site-and-rooms.md](27-site-and-rooms.md)。

## 1. 首次启动与访问

1. 用户执行启动命令；
2. 命令行打印带 token 的访问 URL；
3. 浏览器打开 URL：token 存入 sessionStorage，URL 中移除；
4. 首次进入引导（8 步）：01–04 品牌 + 角色 / 房间 / 注意力教育 → 05 接入执行节点 → **06 创建秘书（必选，不能跳过）** → 07 可选创建首个 leader（名称 / 默认 prompt / runtime）→ 08 可选创建首个项目；
5. 进入 Leader 页，默认选中顶部秘书 tab 的 boss room（秘书 tab 固定在列表顶部）。

异常：

- 端口被占用 → CLI 报错并给出换端口示例；
- 数据目录无权限 → CLI 报错并给出目录；
- token 无效 / 缺失 → 访问页提示使用带 token 的 URL；
- 06 无可用 runtime → 停在本步并提示（回 05 / 重新检测）；不提供“跳过创建秘书”；05 / 07 / 08 可跳过；
- 创建秘书失败 → 停在 06，行内错误 + 重试，不进入下一步。

## 2. 提一个新需求（Leader 房间 / leader room）

1. boss 在 leader 的 Leader 房间（leader room，成员 boss + leader + secretary）说目标；
2. leader 复述目标、范围、验收标准、这一轮不做什么；
3. boss 确认 / 补充；
4. leader 创建需求、任务、办公室（office room）；
5. Leader 房间时间线出现「需求已创建」卡片，可点进项目详情；
6. boss 可以离开；后续会议 / 审批 / 验收出现在 leader 列表或全局会议列表。

- secretary 在该 room 一般是成员，但不插话；boss `@secretary` 或明确指示时才参与。

## 3. 会议

1. leader 在自己的 Leader 房间（leader room）发起 meeting request：列出参会人（可多个 leader，按需 niuma）、主题、议题；**不能直接拉起会议**；
2. 请求卡片出现在 leader room，同时出现在全局会议列表「待你确认」；boss 在 leader room 卡片上选择「确认开会 →」或「暂不开」；boss 也可让 secretary 发起 / 确认；
3. boss 确认后：创建 meeting room（v1 固定含 boss + secretary + 被邀请 leader，需要时可含 niuma）→ **所有会议成员自动进入**（记录各自 `preMeetingSiteId`）→ **boss 前端自动跳转** `#/meetings/<meetingId>`；会议出现在全局「进行中」；
4. 会议房间：讨论 + 关联需求时显示该需求的共享白板（无关联需求只讨论）；boss / leader / niuma / secretary 均可发言；secretary 负责控场、纪要、未决项；boss 仍可随时打断；
5. 结束：只有 **boss** 或 **secretary（按 boss 指令）** 可以 close；leader 不能 close；
   - 关闭时仍在 meeting room 的成员 → 回到各自 `preMeetingSiteId`；
   - 已被强制召回离开的成员 → 保留当前 site；
   - meeting room 变只读，保留在会议列表「已结束」，成员仍可查历史；
   - 需求白板不锁定；需要新会 → 新建 meeting room；
6. 纪要：secretary 按 `secretary-duty` 产出 decisions / owners / next steps / unresolved，发在会议 room 消息里；关联需求 / 项目时写入对应知识库 markdown；无关联项目只留 room 纪要。是否写、写什么由 workflow 决定，**Hub 不以纪要为 close 前置**；
7. **没有独立的一次性会议总结 LLM 调用**；不重新引入。

异常：

- boss 选「暂不开」→ 请求变「已暂缓」；不创建 room、不切 site、不跳转；leader 可再发起；
- 创建会议失败 → 不自动入场、不跳转，请求保留可重试；
- 会议中 leader 无响应 → 头部显示状态，不阻塞会议；
- 结论不一致 → 纪要列未决项，转下一次会议 / 审批卡；
- 会议超时 → boss 可随时结束；
- 会议 `@` 只可由 boss / secretary 触发；非会议成员不能被拉入会议。

## 4. 审批（Leader 房间里的卡片）

1. leader 遇到自己不能决定的事（越界 / 成本 / 风险）；
2. 审批卡片出现在该 leader 的 Leader 房间（leader room）时间线；
3. boss 点开卡片看：要做什么、为什么、风险、选项；
4. boss 同意 / 拒绝（可附理由）；
5. leader 收到结果继续或放弃。

- 审批是 Leader 房间里的卡片消息；**secretary 可代表 boss 处理**（审计 actor=secretary、delegatedBy=boss），不另建 secretary 卡片；
- 审批不是房间，是 Leader 房间时间线里的消息卡。

## 5. 验收（房间）

1. leader 自验后提交验收，验收房间出现在该 leader 的「验收」tab；
2. 验收房间成员：boss + 该 leader + secretary（secretary 可读可发言，无验收卡、不是默认裁决人）；niuma 不可；
3. boss 打开验收房间（打开不切 site）：
   - 时间线首条 leader 消息即验收卡：做了什么、怎么验证、证据、已知限制；
   - 其余是聊天消息 + 输入框，boss 可追问，leader 回答；
4. boss 通过 / 打回：
   - 通过：需求关闭，团队停止，验收房间关闭，回到 Leader 房间；
   - 打回：填写原因，leader 收到并返工；验收房间关闭，回到 Leader 房间；
5. 验收房间关闭 / 回退沿用原流程：裁决后关闭，仍在该房间的 boss / leader 回到该 leader 的 leader room（Leader 房间）；secretary 跟随 boss；深链落回 Leader 房间。

异常：

- 证据打不开 → leader 必须提供可访问的替代证据；
- 自验不充分 → boss 打回，选择原因类型；
- boss 长时间不裁决 → 验收房间保持，不自动通过。

## 6. 方向变更（Leader 房间）

1. boss 在 Leader 房间（leader room）提出新口径；
2. leader 判断影响范围；
3. leader 更新需求；
4. Leader 房间给出变更摘要；
5. 受影响的任务 / 验收状态同步更新；
6. boss 可点开项目查看新版本。

## 7. 离开与回来

1. boss 离开期间，agent 继续工作；
2. 需要 boss 的事出现在 leader 列表（会议请求 / 审批 / 验收）与全局会议列表（待确认 / 进行中）；
3. **secretary 在 boss room 汇总与汇报** → boss 回来先看 Leader 列表顶部秘书 tab 的未读，再看有未决卡的 leader；
4. 处理完会议 / 验收后按规则回到原 site（见 27）；处理完审批后列表标记消失；
5. 秘书 tab 未读点 / boss room 未读在读过后清除。

## 8. agent / runtime 异常

1. runtime 未安装 / 版本不支持 → 设置页显示状态；创建 / 启动 agent（含 secretary）时不可用；
2. 平台不检测 runtime 登录态，不自动修复 / 重试 / 降级；
3. agent 启动失败 → 对应房间 / 设置显示不可用原因；
4. leader 长时间无响应 → 房间头部显示「无响应」，boss 可重试；
5. secretary 停止 / 报错 → 入口与 Settings → Secretary 显示状态，可启动 / 重启；不影响浏览已有 boss room 历史；
6. hub 重启 → 页面自动重连，状态恢复（session 按 id resume）。

## 9. 恢复访问

1. boss 重新打开保存的 URL；
2. token 有效 → 直接进入；
3. token 已刷新 / 失效 → 访问页提示使用新链接；
4. 设置页可复制链接或刷新 token。

## 10. 房间与卡片规则

- 卡片只是特殊消息，不是独立 todo；同一 leader / room 可同时有多张未决卡，全部在 room 时间线展示；列表固定显示最后一条消息预览；
- 会议请求 / 审批 / 验收请求 / 知会都是 Leader 房间时间线里的卡片消息；
- 会议是全局 room：不挂在 leader 页；meeting request 出现在全局会议列表「待你确认」；
- 验收是 per-leader room：出现在该 leader 的「验收」tab；
- 只有知会、没有未决卡的 leader 也出现在 leader 列表；
- boss room 常驻（Leader 列表顶部秘书 tab）；leader room / office room 常驻；
- 会议关闭后只读保留在会议列表；验收结束后房间关闭，回到 Leader 房间；
- 只有 boss / secretary 可以 close 会议；leader 不能 close。

## 11. 流程状态图

- 需求：`open → acceptance_submitted → accepted → closed`；`rejected → open`
- 会议请求：`pending（等待你确认）→ confirmed（已确认 · 会议已创建）| declined（已暂缓）`
- 会议：`open → closed`（关闭后只读保留在全局会议列表，可查历史）
- 验收：`submitted → accepted | rejected`（裁决后房间关闭）
- 审批：`pending → approved | rejected`
- token：`active → refreshed（旧 token 失效）`

## 12. site 相关转场（摘要）

- 打开房间 / 点击 leader / 打开秘书 tab / 会议列表 / Cmd+K 搜索 → **不切 site**；
- 在某个 room 发消息 → 发送者 site 切到该 room（secretary 跟随 boss）；
- 会议创建成功 → 所有成员自动进入 meeting room（记录 preMeetingSiteId）；boss 前端跳转 `#/meetings/<meetingId>`；
- 会议关闭 → 仍在 meeting room 的成员回 preMeetingSiteId；已被强制召回离开的保留当前 site；
- 验收关闭 → 回该 leader 的 Leader 房间（沿用原流程）；
- boss / secretary 找 leader、boss 在 leader room 发言、会议内 boss / secretary @ 成员 → 强制召回；
- 完整规则与不变量见 [27-site-and-rooms.md](27-site-and-rooms.md) §4–§5 / §8。
