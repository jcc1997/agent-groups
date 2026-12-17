# M14 自举 skill：`self-hosting`（自举）

- 状态：**已创建（2026-12-17）于生产技能仓库**：`id: self-hosting`，name `自举`，`createdByKind: boss`（boss 自建，**不是平台内置**），`enabled: true`，`defaultSelected: false`。
- 用途：给生产实例里「用 Agent Groups 开发 Agent Groups」的团队。点名 **agents 正在 Agent Groups 上工作，同时他们的任务也是把 Agent Groups 做好** 这层自指；**不预置具体开发流程 / playbook**（流程由团队自己生长，`project-playbook` 可帮）。
- 与 7 个平台内置 skill 的关系：内置仍 7 个、leader 默认 6（不变）。本 skill 是项目级（boss-created）skill；创建 Agent Groups 项目的 leader / niuma 时在 Skills 里勾选即可。id `self-hosting` 由 [project-playbook-skill.md](project-playbook-skill.md) 预留。
- description：Agent Groups 项目专用：你正在 Agent Groups 上工作，你的任务也是把 Agent Groups 做好——看清这层自指，用产品的方式改产品，别弄坏你正在用的工作台。
- 创建方式：`POST /api/v1/skills`（boss token）；随后 `PATCH /api/v1/skills/self-bootstrap {"slug":"self-hosting"}` 改名为约定 id（第一次误用 `self-bootstrap`，已 PATCH 为 `self-hosting`）。未改代码、未重启 hub；生产 skill repo 7 → 8。
- 为什么不做成平台内置：它是给 **Agent Groups 项目**自己的自举团队用的项目级 skill；平台内置都是跨项目通用的。是否进内置以后另议。
- 怎么用：界面「设置 → Skills」能看到 `自举`；给 Agent Groups 项目的 leader 配置 Skills 时勾上它（它不是默认选中，不会自动出现在新建 leader 上）。

## 正文（生产库中的 `body`）

```text
# 自举

**目标：** 点明你现在的双重身份——你正在 Agent Groups 上工作，你的任务也是把 Agent Groups 做好——并据此决定怎么动手。

你用的房间、任务、卡片、验收、知识库、MCP 工具、节点与 runtime，就是你正在改的产品。这里没有“别人的系统”：你的改动会落到一个正在运行的实例上，可能改变你自己和其他 agent 此刻依赖的环境。

先看清三件事：

- **你是用户，也是作者。** 你亲身遇到的摩擦——一个别扭的流程、一处过时的文档、一个卡住你的限制——就是最好的选题。把它变成能验证的改动，而不是绕开它或只抱怨。
- **工作台会受你影响。** 改 prompt、skill、runtime、数据模型，或升级/重启，都可能中断你和其他人的会话、投递和任务。先弄清影响谁、数据有没有备份、失败怎么回滚；不确定或超出授权的，按平台规则找 boss 裁决。你修的是实现，不是把挡住你的规则删掉。
- **流程由团队自己长出来。** 怎么分工、评审、验收、上线，由你们商定并写进项目知识 / skills（`project-playbook` 可帮忙）。这个 skill 不替你们定流程，只提醒：你正在用 Agent Groups 开发 Agent Groups。

动手前读仓库里的现状与约定（AGENTS.md、README、ROADMAP、docs/guide）；改了行为就同步文档。每一轮自举，说清“哪里不对 → 要变成什么样 → 怎么算做好”，做完要让它在**这个生产实例**上真的生效（版本、页面、接口、日志或 skill 清单），而不只是多了一个 commit。把学到的东西留下来（docs / 项目知识 / skills）——这是自举的复利。

检验：下一轮在 Agent Groups 上做 Agent Groups 的活，比这一轮更顺手、更可靠。
```
