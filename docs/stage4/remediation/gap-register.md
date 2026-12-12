# Stage 4 整改：规格追溯矩阵（Gap Register）

- 状态：**Stage 4 = 未通过，整改中**（2026-12-10 起）
- 唯一范围源：stage1 产品定义 + stage2 ADR + stage3 **D1–D6 技术规格**；M0–M5 只是施工计划，**不得用里程碑范围裁剪规格**
- 完成规则：本表所有条目 = ✅ 已实现且有对应测试（或 boss 批准的 ADR 变更明确不做），且 D6 质量门禁覆盖设计场景，代码 review 材料重出后 boss review 通过
- 状态图例：✅ 符合规格 / 🟡 部分或偏差 / ❌ 未实现 / ⚪ 待审计（spec-clarify：规格执行细节待补）

## 0. 方法

1. 每个 owner 先产出自己的 **audit 切片**：规格条目（出处章节）→ 实现位置 `文件:函数` → 测试（单元/E2E 编号）→ 状态；
   - [`audit-backend.md`](audit-backend.md)（188 行，D1/D3/D4 + Q1–Q14）
   - [`audit-runtime.md`](audit-runtime.md)（120 行，D2/D5 + Q1–Q8）
   - [`audit-frontend.md`](audit-frontend.md)（143 行，D1 UI/D3/D6 + Q1–Q6）
2. 本表汇总切片 + 已知 review 发现；新增条目必须带规格出处；
3. 每批实现完成时更新本表并附证据（测试/命令），未 ✅ 不得宣布批次完成；
4. 执行级细节不明确时列 → §6 `spec-clarify`，由 boss 拍板或 lead 给方案，不允许实现自行猜。

## 1. 批次与顺序

| 批次 | 内容 | 说明 |
|---|---|---|
| **B1 产品能力 A** | niuma 团队（worker_*、角色/配置/prompts/skills 继承、团队投递、验收停团队） | P0 第一 |
| **B2 产品能力 B** | workspace 域（repo/worktree/branch 生命周期、agent worktree=cwd、容器 mount/clone 真实语义） | P0 |
| **B3 产品能力 C** | 工具面补齐与对齐（room_enter、task_assign/status/note、project_* 契约回写、验收/需求关闭语义） | P0 |
| **B4 可靠性硬化** | 数据目录锁、MCP 超时/QPS/session、delivery 持久化/重试/batchLimit/窗口、SSE resync、tmp/日志清理、git snapshot/gc、DB `.bak`、Origin 校验 | P0 |
| **B5 可观测性** | D5 trace / turn 记录 / metrics / 日志落地（hub.log）/ 排障入口 | P0 |
| **B6 Bug 与一致性** | requirement_update 绕过验收、验收 rejected/手动关房、SSE clientMsgId、pageId 错误码、autogit hub.sock、未用表处置、FTS 新鲜度、白板格式 | P1 |
| **B7 真机验证** | Pi 凭据 smoke、4 runtime 真机矩阵、真实 docker mount/clone | P1 |
| **B8 测试门禁与交付** | E2E 团队场景/内嵌 SPA/旧 fixture 迁移/D6 断言对齐、CI、文档 as-built、review 材料重出 | 收尾 |

## 2. 产品能力（B1–B3）

| # | 规格条目（出处） | 现状 | 完成定义 | 批次/任务 |
|---|---|---|---|---|
| N1 | `worker_spawn/list/stop/config` 团队工具（D3 §2.1；D1 §3.1/§3.2） | ✅ 4 工具 + niuma 角色/team room/token/HTTP 过滤（app/team_test + hub/team_test；E2E T2） | 保持 | B1 done |
| N2 | niuma 配置继承顺序（D1 §3.2：niuma > leader > 角色模板 > 平台默认） | ✅ app 解析继承（same-field + inheritLeaderConfig）+ runtime AgentSpec 消费（team_test/TestPrompt*）；**skills 自 2026-12-12 改为无继承，见 §10** | 保持 | B1 done |
| N3 | 提示词 / skills 配置与注入（D1 agents；D2 §3） | ✅ 内置 8 skills + 自定义 skill、FinalInstructions 组合、4 runtime 注入（prompt.go + 契约测试）；原生 skill 发现 v1 不做（as-built 记录） | 保持 | B1 done |
| N4 | 团队房间/投递/可见性（D1 rooms/delivery；D3 §2.5） | ✅ kind=work 团队房间、双向投递、boss 不可读 work 房（E2E T2） | 保持 | B1 done |
| N5 | 验收通过 → 停 niuma 团队（D1 §3.3；D3 §2.4） | ✅ stopNiuma 真实生效（TestAcceptanceApprovedStopsRealTeam + E2E T2） | 保持 | B1 done |
| N6 | `room_enter`（D3 §2.1） | ✅ subscriptions 活跃房间指针 + whoami/room_read/room_say 默认房间（team_test） | catchingUp 状态机归 H5 | B3 done |
| N7 | `task_assign/status/note`（D3 §2.1） | ✅ 3 工具 + task_notes + blocked reason（app 测试） | 保持 | B3 done |
| N8 | project 工具契约回写（D3 无 project_*，实现多 4 个） | ✅ 已裁定保留（Q8），D3 as-built §11.1 已回写（56 工具） | 保持 | done |
| N9 | workspace：项目仓库 clone/init、worktree 生命周期（D1 §3.2；D3 §2.1.1） | ✅ v3 迁移 repo_url/default_branch；`internal/infra/workspace` init/clone、worktree agent/<id>、idempotent/prune/remove；StartAgent/worker_spawn cwd=worktree | archive 清理已覆盖 | B2 done |
| N10 | 一个 agent 一个 worktree；容器端口不冲突；容器/镜像 9 工具（D1 workspace） | ✅ worktree 绑定 agent config/workspace 字段；container 端口从 project container_config 分配 + 冲突 409；9 工具测试 | 保持 | B2 done |
| N11 | 容器 `mount/clone` 真实语义（D3 §2.1 container_create） | ✅ mount=bind repo；clone=docker cp 自包含；fake runs 记录 + real docker 校验；失败清理半成品 | 保持 | B2 done |
| N12 | 前端：团队/niuma 管理、房间切换、workspace/branch 展示（D1 UI；D6 §7.4） | ✅ 真实 hub 验证 + E2E `13-team-ui.spec.mjs`（创建/停止/启动/配置/workspace）+ work 房隐藏 | 保持 | done |
| N13 | Leader 配置页（Stage1 leader-config） | ✅ 真实 hub 验证：5 分区+8 skills+自定义 skill+权限+继承显示+保存（E2E 团队 UI 覆盖配置页入口/保存） | 保持 | done |
| N14 | boss 取消/重开需求（Stage1 16；D3 §3.2） | ✅ 后端 API + 前端 UI + E2E T4-ADMIN（cancel reason、reopen round+1） | 保持 | done |
| N15 | D2 §8.1 未回复链路 | ✅ 后端 lastTurn/提醒（app 测试）+ 前端真实 hub 验证（SSE 驱动 badge/重试重发） | 保持 | done |
| N16 | 配置审计/版本/回滚（Stage1 17 §8） | ✅ GET /agents/{id}/config/audits + POST rollback(confirm) + 新审计行；E2E T4-ADMIN | 保持 | done |

## 3. 可靠性 / 硬化（B4）

| # | 规格条目 | 现状 | 完成定义 |
|---|---|---|---|
| H1 | 数据目录单实例锁（D1 §5.2） | ✅ `internal/platform/lock` flock + main 启动获取（测试双开 actionable error） | 保持 | B4 done |
| H2 | MCP sync 工具 30s 超时（D3 §1.6） | ✅ `App.CallTool` 超时 ctx（`mcp.tool_timeout_ms`，可重试 TOOL_FAILED） | 保持 | B4 done |
| H3 | 每 agent QPS 10（D3 §1.6） | ✅ 滑动窗口 → RATE_LIMITED（可重试） | 保持 | B4 done |
| H4 | MCP session 绑定 agentId（D3 §1.4/§1.5） | ✅ initialize 绑定；头存在时校验（错/伪造/错配→401；缺省兼容 legacy） | 保持 | B4 done |
| H5 | delivery：持久化 pending/重试、batchLimit（20）、窗口配置接线（D1 delivery；D3 §2.6） | ✅ `[delivery]` 配置接线（window/batchLimit/retry）、稳定 requestId 重试退避、queued 重启恢复 at-least-once、delivery.failed | 保持 | B4 done |
| H6 | SSE ring 溢出 resync（D3 §3.3） | ✅ Last-Event-ID 过旧/未知 → 合成 `system.notice{reason:"resync",...}` 无 id，前端 REST 补拉 | 保持 | B4 done |
| H7 | tmp / 日志清理（D4 §2.2/§3；D5 §9） | ✅ `internal/app/maintenance.go` 启动+每小时：tmp 7d/per-agent 200MB、logs/obs 过期清理 | 保持 | B4 done |
| H8 | 自动 git：每日 snapshot、git gc / 体积（D4 §3.1/§3.4） | ✅ DailySnapshot + `git gc --auto` 调度（24h，可停） | 保持 | B4 done |
| H9 | DB 迁移前 `.bak`（D4 §2.3/§3.4） | ✅ WAL checkpoint 后 copy hub.db.bak（0600，非 git，失败 warn） | 保持 | B4 done |
| H10 | Origin 校验（D5 §8） | ✅ loopback/config host 白名单，跨源 403；非浏览器无 Origin 放行 | 保持 | B4 done |
| H11 | `hub.log` 落地（D5 §4；`/meta` 声明） | ✅ rotating JSONL（20MB×5/7d/500MB）+ slog handler 注入 trace/span/component + 脱敏；`/meta.obs` 路径 | 保持 | B4 done |
| H12 | MCP 工具内联上限/ tmp 契约（D3 §2.2） | ✅ 已实现 | 保持（E6 覆盖） |

## 4. 可观测性（B5）

> 执行契约：[`obs-shape.md`](obs-shape.md)（2026-12-10 lead 裁定：路径/字段/span/turn 记录/metrics/分工）

| # | 规格条目 | 现状 | 完成定义 |
|---|---|---|---|
| O1 | 轻量 OTel trace + traceparent 传播（D5 §3；D2 §6） | ✅ OTel SDK（无网络 exporter）+ `obs/traces.jsonl`；spans http.request/agent.turn/tool.call/runtime.send/delivery.flush/autogit.commit；W3C 提取/注入；E2E T4-OBS | 保持 | B5 done |
| O2 | turn 记录（D5 §4） | ✅ `logs/turns/<agentId>/<date>.jsonl` start/end + toolCalls + outcome + traceId，无正文；E2E T4-OBS | 保持 | B5 done |
| O3 | 少量 metrics（D5 §5） | ✅ `obs/metrics.jsonl` 10s+shutdown（agents/queueDepth/errors/restarts/sse），无 HTTP 端点；E2E T4-OBS | 保持 | B5 done |
| O4 | 排障入口（D5 §6） | ✅ `/meta.obs` 路径 + 设置页展示日志路径（obs/turns/traces/metrics）；hub.log 已落盘 | 设置页可加 traces/metrics 展示（可选） | B5 done |

## 5. Bug / 一致性（B6）

| # | 条目 | 处置 |
|---|---|---|
| X1 | `requirement_update` 可绕过验收置 accepted/closed（D1 work：关闭唯一途径=验收） | 状态机限制 + 测试 |
| X2 | 验收 rejected 关房语义、手动关验收房不同步 acceptances/todos（D3 §2.5） | 对齐设计 + 测试 |
| X3 | SSE `clientMsgId` 带内部 actor 前缀（D3 §3.3） | 返回原始 clientRequestId |
| X4 | 非法 pageId 返回 INTERNAL（D3 §4） | BAD_ARG |
| X5 | autogit `git add -A` 可能收录 `hub.sock`（D4 §3.2） | ignore 补 `*.sock` |
| X6 | threads/thread_followers/subscriptions/closing 未使用（D4 §2.2） | ✅ 裁定保留 reserved（subscriptions/task_notes/agent_config_audits 在用）；D4 as-built 记录 | 文档 | 文档 / lead |
| X7 | kb 写入后 FTS 不自动更新（D4 §2.4） | ✅ kb_write/delete 增量 upsert/delete；E2E T4-ADMIN 搜索命中/删除失效 | 保持 | done |
| X8 | 白板自定义 block 格式、跨页 move 非原子、需求不自动建白板（D1 whiteboard） | ✅ requirement_create 自动建 main 页；跨页 move 引用校验 409 + 两文件回滚；格式文档待 D4 as-built | 文档 | 文档 / lead |

## 6. 待澄清的规格执行细节（spec-clarify）

| # | 问题 | 影响 | 需要 |
|---|---|---|---|
| Q1 | prompts/skills 的文件布局、来源、注入方式（D1/D2 只说继承顺序） | B1 | boss 拍板或 lead 方案 |
| Q2 | workspace 的 repo 来源（项目本地路径？git URL？），worktree 与容器 mount 的关系 | B2 | boss/lead |
| Q3 | D5 turn 记录字段/落盘格式、metrics 名称 | B5 | lead 按 D5 细化 |
| Q4 | project_* 工具是否回写 D3（N8） | B3 | boss |
| Q5 | 未用表（threads 等）保留还是删（X6） | B6 | boss |
| Q6 | 容器 mount/clone 在真实 docker 下的精确语义（D3 只有记录） | B2 | lead 方案 + 验证 |
| Q7 | **外部依赖阻塞：本机无 `pi` CLI、无 `OPENCODE_*`/provider key 环境变量**，Pi 真机回合无法验证 | B7 | boss 提供 Pi 安装+凭据，或批准"Pi 代码完成、真机验证延后"的例外（需写入已知限制） |

## 7. 测试与交付门禁（B8）

| # | 条目 | 现状 | 完成定义 |
|---|---|---|---|
| T1 | E2E 跑内嵌 SPA（D6 §5.2） | ✅ `test/e2e/tests/10-embedded-spa.spec.mjs` 已验证 index/assets/深路由/API 404/真实浏览器登录 | 保持绿色 |
| T2 | E2E 团队场景（D6 §5.2；D1） | ✅ `12-team.spec.mjs`（API/团队/验收停团队）+ `13-team-ui.spec.mjs`（配置页创建 niuma/停止/启动/配置保存）通过 | 保持 |
| T3 | E9 旧 fixture 迁移（D6 §5.2） | ✅ `test/e2e/tests/11-migration-upgrade.spec.mjs`：v1 schema+user_version=1 fixture → 新二进制迁移 v2，旧项目数据可读 | 保持绿色 |
| T4 | E3/E4/E5/E10 断言对齐 D6 设计 | ✅ E1/E2/E4/E5 补齐；E10 对齐；新增 T4-OBS（traces/turn/metrics）与 T4-ADMIN（cancel/reopen、rollback、FTS）；E3 主体（merged-push 细项留 40 文档） | 保持 |
| T5 | CI 两段门禁（D6 §5） | ✅ 本地门禁：`make check`、`make e2e` 并文档化（PR/main 两段可挂任意 CI；无远端 runner） | 接入 CI 平台（需 boss 决定） | 部分完成 |
| T6 | 4 runtime 真机矩阵 + Pi 凭据（D6 §4） | 🟡 **Claude ✅（PONG 6s，补 allowlist）**；**Codex ✅（PONG 12s，default_tools_approval_mode=approve）**；DSH 校验已落地（缺 model/provider → RUNTIME_CONFIG_REQUIRED）但真机需 provider key（外部阻塞）；Pi 无 CLI/凭据（外部阻塞）；Docker mount/clone 真机 ✅ | 需要 boss 提供 DSH/Pi 凭据或批准例外；其余保持绿 | B7 完成（含阻塞记录） |
| T7 | review 材料重出（Stage 4 交付物） | ✅ `docs/stage4/review/` 23 篇已按整改后实现更新（代码基线 1ffed9a；README 索引更新）；待 boss review 通过 | boss review | 材料完成 |

## 7.1 Lead 裁定（2026-12-10，待 boss 可推翻；将回写 D3/D4 as-built）

| # | 裁定 |
|---|---|
| Q1(prompts/skills) | app 组合 `FinalInstructions`（角色 guidance + prompt + 内置技能文本 + D3 §2.6 信封指引 + D2 §8.1 硬约束）；skills 为内置 8 个（Stage1 17 §3）id 集合 + customSkills；配置存 agent_configs JSON；runtime 只按 final 字符串注入（DSH AGENTS.md / Claude/Pi append-system-prompt / Codex developerInstructions）；原生 skill 发现 v1 不做 |
| Q2(worker_*) | 按 backend provisional 实现：worker_spawn 返回 token 一次；worker_list 含 effective config+currentTask+roomId+status；worker_stop→stopped；worker_config 同字段覆盖；max_niuma 默认 5（1..20） |
| Q3(niuma room) | kind=work，成员 leader+niuma；boss 非成员、不可读 work 房消息；boss 仅经 agents API 看 niuma 状态/任务 |
| Q4(status) | D1 状态名 canonical；UI running→忙碌 |
| Q5(permissions) | leader config permissions{allowCreateNiuma,maxNiuma,...}；禁用 FORBIDDEN，超限 CONFLICT+hint |
| Q6(room_enter) | 复用 subscriptions 活跃房间指针；whoami 返回 activeRoomId；room_read/room_say 默认活跃房间；closed→ROOM_CLOSED；catchingUp 状态机归 H5 |
| Q7(task_*) | backend provisional 通过；task_note 写 task_notes；blocked 必填 reason；assign 仅 leader、owner=自己的 niuma 或 self、可置空 |
| Q8(project_*) | 保留 4 个 project 工具，回写 D3 as-built |
| Q9(agent.json) | DB agent_configs 为配置唯一源；agent.json 只存 token 快照；无 profiles/prompts 文件 |
| Q10(错误码) | 角色/策略禁止用 TOOL_FORBIDDEN；业务权限用 FORBIDDEN；revoked token → TOKEN_REVOKED |
| Q11(验收语义) | approved→accepted+closed_at+关房+停团队+写记忆；rejected→requirement 回 open（closed_at 空）、关房、可重新提交；boss 手动关验收房视同 rejected（note="closed by boss"）；会议关闭不变 |
| Q12(task owner) | 一任务一 owner；仅 leader 可 assign；owner 可更新自己任务 |
| Q13(niuma 验后) | approved 停团队（stopped，不 archived）；rejected 继续；不自动重启已停止的 niuma |
| Q14(delivery) | 保持 followup；delivery 到 stopped/error agent 记 failed；idle-only 闸门归 H5 delivery 状态机 |
| Q15(pi) | 外部阻塞：本机无 pi CLI/key，真机验证需 boss 提供环境或批准例外 |
| Q16(acceptance 房关闭) | 打回也关房（本轮结束），需求回 open；手动关房同步 acceptances/todos |

## 8. 进度

| 日期 | 事件 |
|---|---|
| 2026-12-10 | Stage 4 判定不通过；建立本 gap register；B1（niuma）B2/B4/B5/B6/B7/B8 任务建板；audit 切片进行中 |
| 2026-12-10 | B8/T1 完成：内嵌 SPA E2E 用例通过；T5 本地门禁就绪（`make check` / `make e2e`） |
| 2026-12-10 | B8/T3 完成：v1 fixture→v2 迁移 E2E 通过 |
| 2026-12-10 | audit 切片全部收到（backend/runtime/frontend）；Q1–Q16 裁定落表；B1 实现中 |
| 2026-12-10 | B8/T4 进行：E1/E2/E4 断言补齐并绿（E2 加 seq/持久化、E4 加 decision 唯一与投递）；E3 主体对齐 |
| 2026-12-10 | D5 obs 形状发布（[`obs-shape.md`](obs-shape.md)）；runtime Part2 落地（AgentSpec/prompt 注入/worktree cwd/requestId 去重/DSH 版本 pin，单测+race 绿） |
| 2026-12-10 | B1/B3/B6 落地（团队/room_enter/task 工具/需求 cancel-reopen/未回复后端/小修）；runtime Part3（traceparent/日志路径/DSH 断线队列）绿；E2E 13/13（含 T2 团队、T1 内嵌 SPA、T3 迁移） |
| 2026-12-10 | 下一步：B2 workspace（product）→ B4 硬化；frontend 真实 hub 复跑团队 UI |
| 2026-12-10 | B4 快赢落地：H1 锁/H2 超时/H3 QPS/H4 session/H6 SSE resync/H10 Origin/H11 hub.log；PR gate+E2E 13 绿；B2 workspace 开工 |
| 2026-12-10 | B2 workspace 完成（repo init/clone、worktree、runtime cwd、mount/clone、端口分配）；frontend 真实 hub 团队/配置/未回复验证完成；E2E 新增 12-team、13-team-ui |
| 2026-12-10 | B4 剩余完成：H5 投递持久化/重试/batchLimit/窗口、H9 DB .bak、H7 清理、H8 git snapshot/gc；B5 traces 决定 A（OTel SDK 精简依赖+本地 JSONL exporter）开工 |
| 2026-12-10 | B5 可观测完成（traces/turn records/metrics）；修复 main 未注入 app Tracer/TurnRecords/Metrics 的集成 bug；E2E 15/15（新增 T4-OBS）；迁移 v3 后 E9 断言更新 |
| 2026-12-10 | 收尾批：N16 配置审计/回滚、X7 FTS 增量、X8 自动 main 页/跨页 move 校验、X6 reserved 裁定；前端 N14 cancel/reopen UI；E2E 16/16（新增 T4-ADMIN）；make check/make e2e 门禁就绪 |
| 2026-12-10 | B7 首轮真机：发现 Claude MCP 权限 bug、Docker context bug、DSH 无 model/provider 缺口、Pi 无凭据；证据见 [`real-smoke.md`](real-smoke.md)，修复派发中 |
| 2026-12-10 | B7 复测：Claude PONG 6s ✅、Codex PONG 12s ✅（MCP auto-approve）、Docker mount/clone 真机 ✅；DSH 校验 fail-fast 生效但无 provider key、Pi 无 CLI/凭据（外部阻塞）；PR gate 3x 稳定、E2E 16/16 |
| 2026-12-10 | **外部阻塞 Q7**：本机无 pi CLI 与 provider key，Pi 真机验证需 boss 提供环境或批准例外 |


## 9. 剩余非绿项（2026-12-10 收尾）

| 项 | 状态 | 说明 / 需要谁 |
|---|---|---|
| T6 DSH 真机 | 🟡 外部阻塞 | 代码 fail-fast 已就绪；需 provider key 凭据（`*_API_KEY`）与 model/provider 配置，boss 提供或批准例外 |
| T6 Pi 真机 | 🟡 外部阻塞 | 需安装 `pi` CLI + 凭据，boss 提供或批准例外 |
| T5 远端 CI | 🟡 待决策 | 本地两段门禁已就绪；是否接入远端 runner 由 boss 决定 |
| Stage 4 完成 | ⏳ 待 boss review | 材料：`docs/stage4/review/README.md`；通过后标记 Stage 4 完成 |

> 除上述外部/决策项外，gap register 其余条目均为 ✅（含真机 Claude/Codex/Docker、工具面 56、团队/workspace/硬化/观测/测试门禁/文档 as-built）。

## 10. 后续需求变更（2026-12-12）

| 项 | 状态 | 说明 |
|---|---|---|
| skills 无继承 | ⏳ 待后续实现 | boss 裁定 leader/niuma 的 skills 无继承、各自独立；需求文档（17/团队页/20/21 B6）已更新。当前实现 `agents.EffectiveNiuma` 仍并集 leader skills，登记为 Stage 4 review [24-domain-agents §9 #14](../review/domains/24-domain-agents.md)；本次不改代码 |
| 按 leader 隔离的 skill 仓库 | ⏳ 待后续实现 | 需求（21 B7/B10–B12）：每个 leader 独立仓库（创建时复制平台默认，leader 之间不共享）、先选 leader 再列表 + 搜索 + 详情编辑、leader 只改自己创建的、允许删除（启动时缺失即不再包含）；当前只有 8 个内置 embed + 每 agent customSkills，无仓库/管理通道/权限/删除语义，见 [24 §9 #15](../review/domains/24-domain-agents.md) |
| 取消推荐组合 | ⏳ 待后续实现 | 需求（21 B9）：不做推荐组合，创建 leader 默认选中、由人调整；实现仍有 `ROLE_SKILL_PRESETS` 与“应用推荐组合”，见 [24 §9 #16](../review/domains/24-domain-agents.md) |
| niuma skills 由 leader 创建时选择 | ⏳ 待后续实现 | 需求（21 B8）：leader 创建 niuma 时从仓库选择；实现 `worker_spawn` 接受 skills 但仍并集 leader，且无仓库选择链路，见 [24 §9 #17](../review/domains/24-domain-agents.md) |
| niuma skills 热更 | ⏳ 待后续实现 | 需求（21 B13）：创建后 leader 可改 niuma 的 skills，并热更（下一次对话生效，不重启）；当前 PATCH 只改 DB/审计，运行中 agent 仍用旧 AgentSpec，见 [24 §9 #18](../review/domains/24-domain-agents.md) |
