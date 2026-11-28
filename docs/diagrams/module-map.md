# 模块关联图（Mermaid）

- 方向：`A --> B` 表示「A 依赖 / 调用 B」
- 只画领域模块；`web` 和 `cli` 是入口，不是领域模块，不列入（它们调用各模块 HTTP/CLI 接口）
- `rooms` 是基础能力（消息/线程/成员/水位），不承载业务类型；`todos` 是boss 待办，四个子模块：会议 / 审批 / 验收 / 知会
- 节点按颜色分组：蓝=编排与服务，绿=工作对象，黄=团队与运行时
- 平台底座 `store`、`bus`、`config` 被所有模块共用；`runtime-client` 主要被 `agents` 与 `delivery` 使用，图中省略，避免线太乱
- 跨模块联动由编排层串（例如验收通过 → 需求关闭 → 停 niuma），模块之间不互相订阅

```mermaid
flowchart LR
  work["work 工作项<br/>项目 / 需求 / 任务 / 知识库"]:::work
  rooms["rooms 房间（基础能力）<br/>消息 · 线程 · 成员 · 水位"]:::orch
  delivery["delivery 推送<br/>connector · 信封 · 追平"]:::orch
  todos["todos 待办<br/>会议 / 审批 / 验收 / 知会"]:::orch
  inbox["inbox 通知<br/>agent 级事件"]:::orch

  agent["agent 本体<br/>生命周期 / 配置 / 说明书 / private-note / 团队关系"]:::team
  workspace["workspace 工作区<br/>git / worktree / 合并"]:::work
  containers["containers 容器服务"]:::work

  work --> agent

  rooms --> work
  rooms --> agent
  rooms --> inbox

  delivery --> rooms
  delivery --> inbox
  delivery --> agent

  todos --> rooms
  todos --> work
  todos --> agent
  todos --> inbox

  inbox --> delivery

  workspace --> work
  workspace --> agent

  containers --> work
  containers --> agent
  containers --> workspace

  work --> inbox
  agent --> inbox

  classDef orch fill:#e8f0ff,stroke:#b9ccff,color:#23408f
  classDef work fill:#f2fbf6,stroke:#cfe9da,color:#0d6b45
  classDef team fill:#fffaf0,stroke:#f0dfbc,color:#8a5a00
```

## 依赖说明

| 模块 | 依赖 | 原因 |
|---|---|---|
| acceptance | requirements、rooms、team、workspace、todos | 验收要挂需求、开验收房间、认 leader、看分支、产生待办 |
| approvals | team、todos | 审批按层级路由，并变成boss 待办 |
| notices | agents | 通知投给具体 agent |
| delivery | rooms、agents | 按房间过滤、投给 agent |
| rooms | requirements、team、agents | 房间挂需求、成员来自团队、成员是 agent |
| requirements | projects、team | 挂在项目下、负责人是 leader |
| tasks | requirements、team | 任务挂需求、负责人来自团队 |
| workspace | projects、agents | 工作区属于项目、每个 agent 一个 worktree |
| containers | projects、agents、workspace | 项目镜像与端口、创建者是 agent、可挂载工作区 |
| knowledge | projects | 每个项目一份知识库 |
| team | agents | 团队关系建立在 agent 实例上 |
| agents | personal、manuals | 创建时初始化私人存储、物化说明书 |
| manuals | knowledge | 注入包要读知识库 |

## 底座

| 底座 | 用途 |
|---|---|
| store | SQLite 连接、迁移、事务 |
| bus | 进程内事件与 SSE |
| runtime-client | 与 DSH Host 的 socket 协议、deliver、tool_call、事件 |
| config | 数据根目录、端口、模型路由与凭据引用、版本 pin |
