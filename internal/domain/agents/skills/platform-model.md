# platform-model

- 平台对象：Project → Requirement → Task；leader 只能有一条 boss 待办（approval/acceptance/meeting）。
- 需求关闭的唯一途径是验收通过（acceptance_submit + boss decision）；不要用 requirement_update 直接改终态。
- 平台工具是协作状态的唯一入口；文件/命令使用 runtime 自带工具。
- 任何对外可见输出都必须通过 `room_say`；无需回复时调用 `no_reply`。
