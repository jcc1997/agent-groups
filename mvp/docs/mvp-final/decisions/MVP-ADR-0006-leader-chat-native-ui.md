# ADR-0006：leader 与boss的私聊走运行时原生界面，不进房间体系

- 日期：2026-11-24 · 状态：**已被 ADR-0007 取代**（原生界面不再作为聊天入口）

## 背景

讨论 leader 工作流时考虑过：给私聊做「第三种房间」（boss + leader），或者允许 leader 双订阅（办公室 + 私聊）。两者都要么打断它的专注，要么打破「一个 agent 同一时刻只订阅一个房间」。

同时验证了：把 leader 的 Host 用「web 应用 + 我们的插件」组合启动，同一个进程既是平台 Host 又是 `dsh web`；网页输入与平台 deliver 能在同一会话同一回合交错，不重启、不丢（39/39）。

## 决定

DSH 系 leader 与boss的一对一聊天，**用该 leader 自己的 dsh web 界面**，不进房间体系：

- 聊天不落房间、不占房间序号、不产生水位和未读；
- 平台只接收结果（比如它用工具创建需求）；
- leader 的订阅保持办公室，不因私聊而切换；
- 不做「第三种房间」，不做双订阅。

## 后果

- 平台不需要自建 chatbox（DSH 侧）。
- 每个 leader Host 多一个 loopback 端口与一次性 token；token 出现在 Host stdout（`host.log`），所以 agent 目录必须 0700；重启要免登录就得固定端口。
- Codex 侧若桌面端连不上独立守护，则该侧要么用平台后续自建聊天面，要么经房间沟通；不为 UI 牺牲隔离。

## 关联

`docs/validation-webchat.md`、`driver/launch.mjs`
