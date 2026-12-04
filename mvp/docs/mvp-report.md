# Agent Groups · MVP 验收报告

- 日期：2026-11-25
- 结论：**MVP 跑通**。真实 leader 带 2 个 niuma，从一份 Todo App PRD 从零建成应用，完成打回→重交→通过→关需求→停人→写知识的完整闭环。
- 依据：`bash scripts/run-node.sh scripts/m7-scenario-test.mjs` → **PASS 12/12**；`bash scripts/test-all.sh` → **全绿**。

## 1. 端到端剧本结果（M7）

boss在直聊里把 PRD 交给真实 leader（deepseek-v4.1-flash，opencode-go 路由）。leader 自己完成了：

1. 建需求 `req_59fa95…`，用 `requirement_create` 自动开办公室；
2. 拆 3 个任务，`worker_spawn` 建小周、小林，各自动拿到 worktree 与分支；
3. 在线程/房间里派活、裁决契约（CJS、零依赖、静态资源映射）、要求交叉复核；
4. 自己用 `repo_diff`/`repo_read` 审查，`repo_merge` 把两人分支合入 main；
5. `image_build` 构建镜像，`container_create` + `container_exec` 在干净容器里跑 `npm test` 与 `npm run e2e`；
6. `acceptance_submit` 提交验收；boss打回后组织修复并重新提交；
7. boss通过后：需求关闭、两个 niuma 置 offline、知识库写入验收记忆。

验收证据：

| 检查 | 结果 |
|---|---|
| leader 提交验收 | PASS（`ac_90057e57…`） |
| boss第一次打回 | PASS |
| leader 重新提交 | PASS（`ac_5facb673…`） |
| boss通过 / 需求关闭 | PASS |
| 两个 niuma 停止 | PASS（offline, offline） |
| 知识库验收记忆 | PASS（`memory/m-50b25653-需求-从零建设-待办清单应用-web-应用-验收通过.md`） |
| 集成分支 `npm test` | PASS（11/11） |
| 集成分支 `npm run e2e` | PASS（11/11） |

交付物：`main` 上是一个 Node 零运行时依赖的待办应用（REST + JSON 原子持久化 + 静态前端 + 单测 + HTTP 级 e2e + README + Dockerfile），代码量符合 PRD 约束。

## 2. 里程碑状态

| 里程碑 | 状态 | 验收 |
|---|---|---|
| M0 底座 | 完成 | 冒烟 7/7 |
| M1 agent 回路 | 完成 | 真实直聊 + hub 重启恢复 13/13 |
| M2 团队协作 | 完成 | 无模型集成 14/14；真实 leader→需求→任务→niuma 写 README→汇报 11/11 |
| M3 订阅与通知 | 完成 | 单订阅/窗口批次/追平闸门/会议中攒通知/退出合并推 14/14 |
| M4 运行与验证 | 完成 | 仓库只读/合并、镜像构建、容器 exec/日志/清理 20/20 |
| M5 会议与审批 | 完成 | 会议、niuma→leader、leader→boss审批 24/24（含验收闭环） |
| M6 验收与收尾 | 完成 | 打回/重交/通过/关需求/停 niuma/写知识 24/24 |
| M7 剧本 | 完成 | 12/12 |

## 3. 自动化检查

```
bash scripts/test-all.sh
  typecheck            通过
  模块测试              66 个通过
  driver 握手           18 项通过
  agent 模块测试        17 个通过
  M0 冒烟               7/7
  M2 团队               14/14
  M3 订阅与通知         14/14
  M5 待办闭环           24/24
  M4 运行与验证         20/20
  M1 API                10/10
  web 构建              通过
```

## 4. 实现形态

- `platform/`：SQLite（WAL、迁移 v1–v4）、事件 bus、配置、hub↔driver socket 协议。
- `hub/`：HTTP + SSE、agent 管理器（hello/ready/投递/审批）、connector 窗口投递、工具路由、订阅/通知、验收联动。
- `modules/`：work、rooms、delivery、todos、inbox、agent、workspace、containers（+ work/knowledge）。
- `driver/`：DSH Host-only 插件（40 个平台工具）+ 启动器（独立 DSH_HOME/profile、resume、profile patch、权限模式）。
- `web/`：Vue 3.6 + Vite + TS，Vapor 默认开启、`AG_VAPOR=0` 可回退；待办页、直聊/房间页、项目需求只读。
- 数据根目录默认 `~/.agent-groups`：`hub.db`、`agents/`、`workspaces/`、`knowledge/`。

## 5. 与设计的偏差（MVP 有意简化）

1. `note_write / note_edit / map_write` 未实现；知识库已具备 memory_capture、kb_index/read/search/context 与 git 提交。
2. 审批是工具级 `approval_request / approval_decide`，未接 DSH 运行时原生审批流。
3. 会议未挂 `requirementId`（P0 已补）；知会已改为直聊消息，不再进待办。
4. 容器项目配置为最小实现；未做端口段预声明与自动回收。
5. 白板、多 leader 讨论界面、Codex/Pi 运行时不在 MVP 范围。
6. e2e 采用 HTTP 级（PRD 允许「Playwright 或等价」）。
7. DSH 版本 pin 0.2.2-rc.5；升级需要回归。

## 6. 下一步建议

1. 把 M7 剧本固化成回归用例，模型路由换便宜档、失败自动重试。
2. 补 `note_write` 与验收报告归档，让知识库从「一条记忆」变成可查阅的验收档案。
3. 会议挂需求（已做）；知会改直聊（已做）；审批接 DSH 原生 approval。
4. 用真实使用校准注入包大小与提示词，减少 leader 的无效轮次。
