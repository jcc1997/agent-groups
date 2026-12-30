# 共识：Agent 也是平台的用户

2026-12-27，Boss 确认。这是产品与验证工作的基础共识，不是某一次试跑的备注。

## 核心

1. **平台本身跟寻常软件无异。** 正确性、稳定性、数据安全、契约一致性按普通软件的标准来保证，没有例外。
2. **平台的用户不仅仅是 Boss，Agent 本身也是平台的用户。** Agent 和 Boss 是同一层级、同等重要的用户方，而不是「Agent 是平台的一部分」。
3. **从 Agent 角度出发观察平台有何问题**，本质上和通过用户使用及反馈发现平台问题并修复是一样的：真实试跑就是首批用户测试。
4. **两条验证路径都要做：**
   - **程序化保证平台功能正常**（普通软件标准）：`make check`、`make test-contract`、`make test-race`、`make test-distributed`、`make e2e`、`make verify`。
   - **静态分析 + 真实使用观察「平台功能合理性」**（把 Agent 当用户对待）：工具说明、参数与返回、错误与 hint、默认值、skill/提示词、通知投递与唤醒、房间/请求流程，对 Agent 用户是否清楚、可发现、可行动、没有无谓的绕路。

## Agent 的用户界面是什么

Boss 用的是页面和 HTTP API；Agent 用的是：

- MCP 工具名、描述与 schema；工具返回的内容、形状、错误码、错误文案和 hint；
- 角色提示词与内置 skill、Skill 列表/阅读工具、默认配置与能力（runtime/model/node）发现；
- 房间消息、通知（notice）、请求与裁决卡片、`work_overview`、未读/追平规则；
- 平台在关键节点给出的下一步线索（谁该醒、谁在等、该找谁）。

这些就是 Agent 的用户界面，也必须按 UI 的标准要求：说明准确、默认安全、能力可发现、报错能指导下一步，不让 Agent 靠猜。

## 在研发与验收里怎么落实

- **真实试跑（T1–T5）同时记录两件事**：
  1. 功能结果——是否达到 PRD 7.4 的通过标准；
  2. Agent 用户摩擦——误解、用错工具/参数、无效重试、循环、空转、被无关通知干扰、只能靠 Boss 人工介入、token/时间异常消耗等。工具报错率、重试次数、token 与耗时既是成本指标，也是 Agent 用户体验指标。**只统计 token 消耗与耗时，不统计/不估算花了多少钱**（Boss 口径，2026-12-27）。
- **先问平台是否没设计清楚**，再判断模型偶发差异；区分「单个模型/单次偶发」与「平台通用问题」。
- **试跑脚本只做用户动作与观测**，不为了跑通而悄悄绕过平台缺陷；为隔离变量做的脚本化必须在记录中写明，不能算作验证过全部真实流程。
- **试跑期间保持同一版本**；发现的问题先记全，再判断改产品（工具说明/错误提示/默认值/流程）还是改 skill 文字，按规则改完重跑。
- **验收报告同时给两份结论**：普通软件质量（各条自动检查的真实结果）+ Agent 用户合理性（静态检查与试跑观察到的摩擦点、是否修、是否重跑）。
- **静态分析同样要做**：按角色列工具与流程，对照实现检查说明/schema/报错/默认值/文档是否一致、是否遗漏已支持能力（例如说明里漏列已支持的 runtime/model），并在试跑之外主动找出这类问题。
- **静态 review 的两层归档**：每条发现先判断改哪边，并分开记录：
  - **Hub 产品层**：所有用户的 Agent 都会遇到的问题（提示词、内置 skill、MCP 工具说明/schema、错误与提示、通知、adapter 工具暴露、权限校验）→ 改产品；
  - **AG 项目自身层**：只有 Agent Groups 本项目会遇到的问题（`docs/project/`、`.agents/skills/`、Playbook、试跑 harness/infra、项目文档）→ 改项目自己的文档/skill/infra。
  - 记录放 [static-reviews/](static-reviews/)；T3 后的第一次静态 review 见 [2026-12-27-agent-surface.md](static-reviews/2026-12-27-agent-surface.md)。

## 相关文档

- 角色手册（CoS / Leader / Niuma 的职责边界、System Prompt 分层、默认 skill、工具权限、停止前检查）：[agent-as-user/role-handbook.md](agent-as-user/role-handbook.md)
- 真实试跑记录：[trials/](trials/)
- 静态 review 记录：[static-reviews/](static-reviews/)
- PRD 7.4 真实试跑 / 7.5 完成的定义：[prd.md](prd.md)
- 内置提示词与 skill：[collaboration.md](../collaboration.md)
- 验证入口：[ci.md](../engineering/ci.md)
- 本仓库约定：[AGENTS.md](../../AGENTS.md)
