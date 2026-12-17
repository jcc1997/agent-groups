# platform-model

**目标：** 知道平台的对象、工具与回复渠道，让每个协作动作落在正确的平台入口上。

- 平台对象：Project → Requirement → Task；leader 把需要 boss 拍板的事项（approval/acceptance/meeting 等）作为卡片/消息带给 boss，不设数量上限。
- 需求关闭的唯一途径是验收通过（acceptance_submit + boss decision）；不要用 requirement_update 直接改终态。
- 平台工具是协作状态的唯一入口；文件/命令使用 runtime 自带工具。
- 任何对外可见输出都必须通过 `room_say`；无需回复时调用 `no_reply`。
