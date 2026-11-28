# 技术验证结论（已收尾）

- 状态：**验证阶段结束**，进入实现。本文只记录结论与证据，不再跟踪待验项。
- 原则：只验「可能不通、外部依赖、知识不完整」的东西；一眼能看出做得到的交给实现。

## 一、结论总表

| # | 验证项 | 结论 | 证据 |
|---|---|---|---|
| 1 | agent 一个目录，运行时自动读什么 | **通过（DSH）**：`AGENTS.md` 四层自动加载、技能多级根生效；`.mcp.json` 不自动加载，MCP 走 profile/patch | `validation-agent-process.md` |
| 2 | DSH 能否当常驻 leader/niuma 进程 | **通过（插件形态）**：spawn/send/事件/打断/恢复五原语全通 | 同上 |
| 3 | steer 从哪进 | **通过：只有插件**（内核 `agent.steer()`）；ACP 不行；SDK 的 prompt 是 followup 且静默忽略 steer；网关能但已否决 | `validation-agent-process.md`、`validation-dsh-plugin.md` |
| 4 | 真实 agent 的房间行为 | **通过（13/13）**：一批只回一条、位置正确、闸门拒绝后先读再发 | `validation-groupchat.md` |
| 5 | 审批覆盖 | **通过但有限**：只有一个审批口，覆盖升级类；读/MCP/网络无审批来源 | `validation-approval-codex.md` |
| 6 | 工具闸门能否越界必拦 | **不能**：名单内可拦、ask 复用审批，但 bash/万能工具可绕过；插件闸门只做策略与审计 | `validation-tool-gate.md` |
| 7 | Codex 作为第二运行时 | **通过**：MCP 工具、原生 steer、审批回执、与 DSH 混合房间全部实测 | `validation-codex-runtime.md` |
| 8 | 崩溃恢复 | **通过（55/55）**：同 DSH_HOME + 同 profile + 同 patch 重放 → 按 sessionId resume；上下文/身份/工具/steer 都在；中断回合可救 | `validation-recovery.md` |
| 9 | leader 动态创建 niuma | **通过（87/87）**：插件内触发、命名隔离、失败清理干净、重启恢复、权限与上限 | `validation-dynamic-spawn.md` |
| 10 | 跨模型信封遵循度 | **通过（重设计后 27/27）**：3 模型 × T1 单时间线提问 / T2 双时间线各回 / T3 派活后回报，全部正确，异常 0。旧结论全部作废——根因是测试用了默认编码 agent 系统提示 + 错误判定标准（要求「一次投递只写一处」）。结论：跨模型没有需要平台兜底的行为问题，闸门 + 不投回自己已足够 | `validation-model-matrix.md` §R |
| 11 | 复用 dsh web 作为 leader 聊天界面 | **通过（39/39）**：Host 同时是 web；网页与平台 steer 共存；固定端口重启免登录 | `validation-webchat.md` |
| 12 | Codex 桌面端共享 | **机制成立、桌面端不行**：桌面端硬绑 `~/.codex`；共享等于放弃隔离 → 不做 | `validation-codex-daemon.md` |
| 13 | Pi 作为第三类运行时 | **可选，暂不接入（79/79）**：六指标全过；无权限系统/无会话锁两个洞 | `validation-pi-agent.md` |

## 二、被否决或不做的

- **dsh web 网关作为驱动通道**：私有 HTTP、抓 token、无版本保证 → 不用于驱动，只复用其 UI。
- **SDK 作为 steer 通道**：普通 prompt 是 followup，会静默忽略 `mode:"steer"`。
- **插件层「越界必拦」**：只要允许 bash 就能绕过；安全边界下沉到工具面裁剪与环境隔离（当前选轻姿态）。
- **Codex 桌面端原生聊天**：必须共享 `~/.codex`，放弃隔离 → 不做。
- **niuma 向 leader 申请越界权限**：不设该链路；目录外一律拒绝。
- **成本与延迟测量**：不属于验证范围。
- **多 Host 并发资源测量**：不属于验证范围。

## 三、实现现状（Slice 1 / 1.1 已完成并自测）

- `driver/`：DSH 插件 + Host 启动器；支持 headless 与 `--web`（Host 同时是 dsh web，固定端口、token 0600、目录 0700）。
- `hub/`：房间域、connector、unix socket 服务、SQLite（node:sqlite，WAL）持久化、追平唤醒、动态成员。
- `cli/`：`ag up / agent add|start|rm|show / room create|add-member / say / log / agents / rooms / status / events`；`--web` 透传，token 不铺平。
- 验收：`scripts/test-hub.sh` 37/37；`scripts/slice1-smoke.sh` 真实模式 58/58（真 hub + 2 真 DSH Host + 真模型）；driver 测试 125/125（含真 web）。
- 复跑命令与证据在各 spike 的 README 与 `hub/INTEGRATION.md`。

## 四、遗留风险（进实现时盯着）

1. 跨模型：重设计测试 27/27 全过，**没有需要平台兜底的行为问题**。旧问题全部来自测试自身——用了默认编码 agent 的系统提示、判定要求「一次投递只写一处」、消息内容跨时间线或属于派活。修正后：单时间线提问位置正确、双时间线各回一次（双写是对的）、派活后 4–11 秒内回房间回报。教训：**测试场景与系统提示必须贴合真实角色**，否则测出的是测试的毛病。
2. 审批无内核超时 → 平台必须自己做超时兜底。
3. 崩溃在「已投递未确认」之间会重投一次（at-least-once，信封带 seq 可自核）。
4. 房间回合会被 bash/glob 等无用工具拖慢 → 房间回合需要工具白名单。
5. 依赖 DSH/Codex 的具体版本契约（DSH 0.2.2-rc.5、Codex 0.134 守护 0.169 桌面端），升级需回归。
