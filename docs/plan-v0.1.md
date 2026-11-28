# v0.1 切片：让一间房真的跑起来

目标不是做完整产品，是验证两个假设：

1. 平台能拉起一个会话，把话送进去，拿到它的回复。
2. 一间房（leader + 下属 + 你）能带着一块板真的转起来。

## 范围

### 做

- `hub/`：本地服务，Node 18+，**只用标准库**，JSON 落盘到 `data/`
  - 对象：project、requirement、room、node、message、approval
  - REST + SSE
  - 事件 append-only
- `web/`：从 `prototype/index.html` 派生，接真实 API
  - 待办 / 会议（对话 + 画布）/ 批准 / 验收 / 人员 / 项目
  - 手机布局一致
- `runtime/`：运行时适配层
  - 接口：create / send / interrupt / close / onEvent
  - mock 实现（先让回路转起来）
  - DSH 真机 spike：结论写进 `docs/runtime-spike.md`

### 不做

- 认证与多用户
- 真实的知识库写入
- 多 leader
- 通知

## 验收（切片的「完成」）

在 `hub` 起来之后：

1. 打开网页，能看到项目与需求。
2. 建一间房，房间里有一个 leader 会话。
3. 我发一句话，leader 会话收到并回复，网页实时看到。
4. 回复能带一个锚点，点击白板飘过去。
5. 结束会议，弹出「打算补进项目知识的几条」，确认后房间关闭、事件落盘。

## 分工

| 谁 | 负责 | 写权限 |
|---|---|---|
| hub | 服务与 API | `hub/` |
| web | 前端接 API | `web/` |
| runtime | 适配层与 spike | `runtime/` `docs/runtime-spike.md` |
| lead | 集成、验收、文档 | `docs/` |
