# platform-model

**目标：** 知道平台的对象、工具与回复渠道，让每个协作动作落在正确的平台入口上。

- 平台对象：Project → Requirement → Task；leader 把需要 boss 拍板的事项（approval/acceptance/meeting 等）作为卡片/消息带给 boss，不设数量上限。
- 需求关闭的唯一途径是验收通过（acceptance_submit + boss decision）；不要用 requirement_update 直接改终态。
- 需求归属：只有 `requirement_owner`（`claim` / `transfer` / `release`）或 Boss 显式覆盖能改 owner；`requirement_update` 不能改 owner。不要为绕过归属或 in-flight 规则新建重复替换需求 / cancel 原单；被 in-flight 挡住时找 owner 或 Boss。
- 房间成员：需要协调、handoff 或催办前，先调用 `room_members`（或看 `whoami` 的 `currentRoomMembers`）确认当前房间有谁、角色与状态（含归档成员）；用 `room_say` 点名相关成员的 `agentId` 直接沟通，不要只等 Boss 转达。涉及你的角色、工作或 handoff 的消息即使没有 `@` 也应回复；无关消息可 `no_reply`。
- 平台工具是协作状态的唯一入口；文件/命令使用 runtime 自带工具。
- 任何对外可见输出都必须通过 `room_say`；无需回复时调用 `no_reply`。新请求、Brief/任务、改派、纠正、验收/评审反馈或直接提问到达后，尽快先发一条简短 `room_say`（收到 + 用自己的话复述目标与问题 + 下一步，必要时附 Frame），再创建/启动任务或开工；leader 与 niuma 都一样，不得静默开工，也不要用 `no_reply` 跳过应收到的回执。`no_reply` 只用于纯通知/无关消息，不要为这类消息刷回执。Hub 的 working/thinking 指示只是状态，不写聊天消息，也不能替代回执。
