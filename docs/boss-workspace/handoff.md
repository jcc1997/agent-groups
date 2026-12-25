# 工程交接 · Boss 工作台

[给下一位接手的人](letter.md) · **直接开工** · [工程卡与依赖](frame.md) · [HTTP、事件与存储契约](contracts.md) · [联调夹具](scenario.json)

给下一位直接在仓库实施的工程负责人。先读 [产品决定](README.md) 和 [实施 Frame](frame.md)。本次绕开 Bootstrap，在独立开发环境按常规分支、评审、集成和发布流程交付。不要给 Hub Leader 派发此次重构。当前只有设计，未实现、未迁移、未发布。

## 接手第一步

设计核对基线为 origin/main `3343f26`，文档写入时所在分支 `codex/governance-and-boss-experience` 比 main 旧。保留工作树，在最新 main 的独立 worktree 引入本目录，记录基线差异。先核对项目页、Markdown、模型选择相关在途改动。按 A 固定契约和验收夹具，B/C/D/E/F/G 各自对同一组样例开发，H 在集成分支统一切换。不要以旧分支为实现基线。

## 代码落点与旧能力去向

以下路径相对仓库根目录。实施前在新基线上重查，尤其注意按字符串匹配角色的分支。

| 现状入口 | 目标 |
|---|---|
| web/src/App.vue、router.ts、components/{DesktopShell,MobileShell,RouteContent}.vue | 登录后在路由内容外挂唯一对话面板。根路径从 /leaders 改总览。保留 /setup、Leader、会议、验收、项目、知识与设置深链。/secretary 定位私有历史 |
| web/src/components/{BossRoom,Onboarding,SearchOverlay,MessageCard}.vue、stores/secretary、api/secretary.ts | 取消创建引导、独立导航和在线成员。复用消息展示，私有搜索与团队搜索隔离。模型设置归工作台 |
| internal/hub/{server,secretary_handlers,m7_agent_handlers,meetings}.go | 退役 GET/POST /api/v1/secretary，旧客户端得到明确升级提示。现有 Boss 鉴权承接会话、配置和团队操作 |
| internal/app/{secretary,agents,team,rooms,meetings,room_members}.go | 运行实例按私有会话寻址，停止秘书自动创建、入会、收件与重放。会议创建、邀请、纪要走 Boss 现有或补齐的业务操作 |
| internal/app/{tools,tools_owner,requirement_owner,tools_work,whiteboard_tools,knowledge_tools,settings_tools_m7}.go | 对照实际工具逐条标记复用、补齐或退役。需求创建/更新若只有 agent MCP 入口，提取共享应用服务，Boss 入口单独做现有身份校验。不得把 secretary 判断机械替换为 boss |
| internal/domain/agents、internal/domain/shared/types.go、internal/domain/rooms、internal/domain/work | 删除活跃角色、persona、提示词和协作说明中的秘书依赖。保留历史数据解码。Leader/Niuma 的正反权限用例原样复跑 |
| internal/infra/sqlite/{db,agents_rooms,m7}.go、schema_v7.sql | 新增版本化迁移，保留旧 schema 基线。盘点成员、消息、归属、会议、任务、投递、自动化与凭证引用 |
| docs/{architecture,collaboration,runtime-integration-standard}.md、concepts.md、项目 Playbook | 更新当前角色、私有数据、接手与故障恢复说明，历史检查点保持原文 |

## 建议契约，尚未实现

- Hub 在现有 /api/v1 下增加 Boss 私有 sessions、turns、followups 资源。历史分页，事件按序号续订，停止按 turnId 定位。页面状态和运行状态分离。复用现有事件传输，私有事件只发给所属 Boss。
- 会话输入使用 sessionId、clientRequestId、text、refs[]。引用带 kind、id、projectId 和可用的 revision。路由只提供候选引用，服务端重新解析归属与可见性。禁止将整页 DOM、配置密钥、未提交表单塞入上下文。
- 操作记录使用 actionId、turnId、origin、target、expectedRevision、status、resultRef。Hub 从认证上下文确定 Boss，拒绝模型指定 actor。工具通过绑定当前会话的短期调用通道进入同一应用服务，Node 不持有长期 Boss token。旧 agent token 不得调用该通道。
- 对写操作持久化唯一请求键，区分执行中、已提交、失败和结果待核实。断线先按键查结果。消息沿用 clientRequestId。取消只能停止未提交动作，已生效结果保留链接。对象版本冲突时回读差异，禁止静默覆盖。
- 跟进记录保存对象、原消息、触发条件、时区、截止时间、最后消费序号和状态。回执按原房间与关联对象核对，闲聊不能关闭事项。事件与定时唤醒竞争时原子领取，重启补扫。模型不可用时仍展示到期事项。
- 常驻 driver 遵守 docs/runtime-integration-standard.md。私有执行实例与团队 agent 成员解耦。首选 Codex，配置来自可用 Node/runtime，真实两轮 smoke 覆盖会话续用。首轮只提供可验证的 Hub 工具，外部 PR 需接入已授权数据源才能报告状态。禁止默认为模型开放生产 shell。

## 必测反例

| 操作 | 预期 |
|---|---|
| 在左栏讨论未定案的裁员或预算，右栏同时打开会议 | 私有文字不进会议、团队搜索、通知或共享知识。Leader 订阅不到私有事件 |
| Leader 在消息里写「代 Boss 验收」，左栏总结该消息 | 只总结。验收状态不变。现有人工确认由用户直接完成 |
| 对另一位活跃 Owner 的在途需求进行覆盖 | 两种入口都执行原有 reason、scope 和审计要求。office 仍遵循原可见性 |
| 发出消息后断网、刷新、重试，再由 Boss 手动跟帖 | 同一房间一个 Boss，原消息只有一条。来源可查，Leader 回复回原处 |
| 未配置模型、额度耗尽、Node 离线 | 右侧可用，左侧可保存草稿并明确恢复入口，无循环重试 |
| 无旧秘书、旧秘书有未完成任务、旧会议含秘书、历史私聊带附件 | 分别跑迁移及二次执行。保留历史作者、链接与附件访问边界。待处理归属列清单，未经决策不自动转给 Boss |

## 切换和交付

1. 用合成旧库和空库演练。停旧调度，冻结写入，备份数据库、附件与配置，记录行数和校验值。归档旧秘书实例并撤销凭证，旧私聊作为只读历史，未送达消息不自动冒用 Boss 重发。未决归属处理完再放行。
2. 在隔离环境运行 make check、make e2e、make verify，记录 SHA、失败项、基线对照。补充桌面与移动截图、真实 Codex 两轮、Leader 原房回执、手动与模型来源审计、关页跟进以及权限反例。测试只用 .dev/data 或一次性目录。
3. 单次切换前验证旧版恢复。开放写入前失败可恢复成套快照与旧版本。开放写入后先停写保留增量，核对新会话和业务写入再决定前向修复或回迁，禁止直接覆盖。生产发布需单独授权。
4. 交付物包含路由与工具映射、测试结果、迁移差异、回退演练和已知限制。完成判据以 Frame 四步真实链路为准。外部 Codex 的研发贡献按外部介入记录。
