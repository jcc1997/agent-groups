# Slice 1：最小竖切

- 状态：实现中 · 2026-11-23
- 目标：一间真实房间，boss 用命令行、leader 和 niuma 各跑在真实 DSH 进程里，消息经 hub 与插件往返。不用网关。
- 非目标：画布、知识库、审批流、多 leader、Web UI、群聊多人。

## 验收剧本

`bash scripts/slice1-smoke.sh` 退出码 0：

1. 起 hub（本地 unix socket + 可选 HTTP）。
2. 创建 leader `A`、niuma `B`：各自独立 `DSH_HOME` 与 agent 目录，各起一个 `dsh` Host 进程，插件连回 hub。
3. 建会议房间 `r1`，成员 A、B，两者订阅。
4. boss 通过 CLI 在房间层发言 `@A 用一句话介绍你自己`。
5. A 被 connector 投递 → 模型调 `room_say` 回复 → 消息落库，boss CLI 能看到。
6. **用工作房间**验证线程：boss 在自己那条消息下开线程，`@B 你也说一句` → 只有 B 被叫醒并在该线程回复；A 不产生新回合。**会议房间禁止建线程**，尝试建线程应报错。
7. 断言：消息 seq 连续、房间层与线程归属正确、线程回复带正确 `threadRootId`、A 在本步没有新 turn、用户 `~/.dsh` 未被修改。

## 组件

```
driver/   DSH 插件（Host-only bundle）+ host 启动器
hub/      房间域 + connector + agent 注册 + socket 服务
cli/      ag 命令（boss 用）
scripts/  slice1-smoke.sh
```

## hub ↔ driver 协议（unix socket，JSONL）

driver → hub：

| 方法 | 载荷 | 返回 |
|---|---|---|
| `hello` | `{agentId, token}` | `{ok}` |
| `ready` | `{sessionId}` | `{ok}` |
| `tool_call` | `{requestId, tool, args}` | 由 hub 回 `tool_result` |
| `event` | `{type:'turn.started'\|'turn.finished'\|'status', ...}` | 无 |

hub → driver：

| 方法 | 载荷 | 返回 |
|---|---|---|
| `deliver` | `{inputId, text, mode:'steer'\|'followup'}` | `{ok, applied}` |

## 工具面（插件注册给 agent）

- `room_read {afterSeq?, limit?}` → 该 agent 当前订阅房间的消息
- `room_say {text, mentions?}` → 房间层发言
- `thread_say {rootMessageId, text, mentions?}` → 在线程里发言
- `room_enter {roomId}` / `room_leave {}` → 切换订阅

## connector 规则（本期最小）

- 窗口 1000ms，单批 20 条。
- 过滤：房间层全收；线程只收 followers（根消息作者 + 根消息 @ 的人 + 线内 @ 的人）。
- 追平前不推：订阅时未读 > 0 进 catchingUp，agent 自己 `room_read` 读平后转 pushing。
- 闸门：`room_say` 要求房间水位追平房间最新；`thread_say` 要求该线程水位追平。只约束 agent。
- 信封格式固定：房间标题/类型、你的身份、位置、消息列表（#seq · 时间 · 作者）、回复指引。

## 约束

- 不改 DSH 安装目录；不写用户 `~/.dsh`；每个 agent 独立 `DSH_HOME`。
- 不依赖 `dsh web` 网关。
- 全部 ESM 纯 JS，无第三方依赖。
