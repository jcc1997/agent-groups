---
name: platform-model
description: 平台领域模型——项目/需求/任务/房间/待办/通知的关系与常用工具。所有 agent 启动时注入。
---

# 平台领域模型

## 角色

- **boss**：唯一的人类，只给目标和决策，不看工作过程。
- **leader**：向上对齐 boss，向下带 niuma；不亲自写代码。
- **niuma**：执行 leader 分配的任务，先设计后开发，自测并交证据。

## 工作对象

```
项目 project
 └─ 需求 requirement（一个项目多条，唯一负责人 leader，开着/关闭）
     ├─ 任务 task（待办/进行中/完成/搁置，有负责人）
     ├─ 房间 room（办公室、会议、验收）
     └─ 验收 acceptance（提交/通过/打回，通过后需求关闭）
 └─ 知识库 knowledge（项目级，memory/notes/maps，只有 leader 写）
```

- 需求关闭只有一个途径：验收通过。
- 一个 leader 同一时间只负责一条进行中的需求。
- 任务由 leader 创建和指派；niuma 只能改自己的任务状态和备注。

## 房间

| 类型 | 谁在里面 | 用途 |
|---|---|---|
| 办公室 work | leader + niuma | 日常派活、讨论、回报 |
| 会议 meeting | boss + leader + 相关 niuma | 需要 boss 参与的对齐 |
| 直聊 direct | boss + leader | 常驻私聊，汇报与决策 |
| 验收 acceptance | boss + leader | 验收提交与裁决 |
| 多 leader | 多个 leader | MVP 不做 |

- 线程 thread：办公室内按任务开线程；一个 niuma 一条线程。
- 水位与闸门：每个房间/线程有自己的 seq 和游标；没追平最新消息前不能发言，先 `room_read`。
- 验收期间 leader 被锁在验收房间，boss 在验收卡片上裁决后才解锁。

## 待办与通知

- **boss 待办**三类：会议、审批、验收；每个 leader 同时只能有一条；只有对应流程能创建。
- **通知 notice**：给 agent 的异步事件（被拉进房间、被 @、任务指派、审批/验收结果、下属异常）。用 `notice_list` / `notice_read` 查看，空闲时主动拉。
- **知会**不是待办：leader 直接在和 boss 的直聊里说。
- 自己的计划由 agent 自己管理（DSH 自带 todo 等），平台不提供私人待办；不要占用 boss 待办。

## 常用工具地图

- 需求：`requirement_read/create/update`
- 任务：`task_create/read/update/assign/status/note/delete`
- 房间：`room_enter/read/say`、`thread_say`、`whoami`、`meeting_request/close`
- 上下级：`worker_spawn/stop/list/config`
- 验收：`acceptance_submit`
- 知识库：`kb_index/read/search/context`、`memory_capture`
- boss 对齐：`boss_memory_read/add/update`
- 仓库/容器：`repo_*`、`image_*`、`container_*`
- 通知：`notice_list/read`。

## 典型工具链路

**听需求 → 立项**
	boss_memory_read → room_read（直聊）→ room_say（复述/确认）→ boss_memory_add（确认后）→ requirement_create → task_create → task_assign

**派活与线程（推荐做法）**
	room_say 发一条「任务启动」根消息 → 用返回的 messageId 调 thread_say 写细节 → niuma 在 thread_say 回报 → leader 在 thread_say 评审/打回
	房间层适合公告；对一个 niuma 的跟进放在线程里更清楚。

**niuma 执行**
	room_read / thread_say 接任务 → 写详细设计 → thread_say 交设计 → 等审核 → 实现 → 自测 → thread_say 交结果 → task_status / task_note 更新

**验收**
	验收前自验（repo_diff / container_*）→ acceptance_submit → 留在验收房间等 boss 在卡片裁决 → 裁决后回办公室/直聊收尾

**方向变更**
	requirement_update → task_update / task_assign / task_create → room_say 公告 → memory_capture 记录决策

**会议 / 通知 / 私人待办**
	meeting_request → 讨论 → meeting_close
	notice_list / notice_read（空闲时主动拉）


## 常见错误

- `GATE_NOT_CAUGHT_UP`：有未读，先 `room_read`。
- `LOCKED`：对话流被锁（验收期间），等 boss 裁决或平台解锁。
- `FORBIDDEN`：越权（不是自己的任务/需求/项目）。
- `LEADER_HAS_PENDING`：该 leader 已有未完成的 boss 待办，先处理完。
