# 排障（Troubleshooting）

> 先看：`GET /api/v1/meta`（版本/DB schema/数据目录/日志路径/runtime 检测）、hub 的 stderr 日志、`<data>/logs/`。

## 启动与访问

| 现象 | 检查 | 处理 |
|---|---|---|
| 浏览器打不开 / 连接被拒绝 | hub 是否在运行、端口是否一致 | 重启 hub；`curl http://127.0.0.1:4517/api/v1/health` 应返回 `{"ok":true,...}` |
| 端口被占用（EADDRINUSE） | 是否有旧 hub 进程 | 杀旧进程，或换端口：`--port 4518` |
| `GET /` 返回 503 `WEB_NOT_BUILT` | 二进制是否用裸 `go build` 构建 | 用 `make build`（会构建前端并内嵌） |
| 页面一直停在加载/登录页 | token 是否有效、是否被轮换过 | 用最新 token 重新打开；轮换后旧浏览器会 401 |

## Token

| 现象 | 处理 |
|---|---|
| 首次启动没记下 token | 当前无 CLI 找回（DB 只存哈希）；无法登录时只能重置数据目录（会丢数据） |
| 轮换 token 后其他浏览器 401 | 旧 token 已失效；在发起轮换的浏览器里继续使用，或把新 token 复制到其他浏览器 |
| 想重置 token | 已登录：设置页轮换；未登录：重置数据目录 |

## Runtime / agent

| 现象 | 检查 | 处理 |
|---|---|---|
| `/setup` 没有可用 runtime | `/meta` 的 `runtimes` 字段 | 安装并登录对应 CLI；点“重新检测”（检测缓存 30s） |
| 创建 leader 后启动失败（RUNTIME_UNAVAILABLE / READY_TIMEOUT） | `<data>/agents/<id>/host.log`（DSH）或 `driver.log` / `agent.pid` | 确认 CLI 可执行、已登录/已配置 key；看日志尾部错误码 |
| 发消息后 leader 一直不回 | leader 状态、是否 running；是否 fake runtime | 确认 leader 已启动；fake runtime 需 `AG_E2E_FAKE_RUNTIME=1`；看 hub 日志和该 agent 日志 |
| 真实模型回合报鉴权错误 | provider 凭据环境变量 | DSH：`OPENCODE_GO_API_KEY` / `OPENCODE_API_KEY` / `DEEPSEEK_API_KEY` 等（provider 名 → `<PROVIDER>_API_KEY`）；Claude/Codex：先在终端完成登录 |
| OpenCode 工具被拒（bash/shell、敏感文件、workspace 外读写） | 权限模式与 session permission ruleset | **leader / niuma 自 2026-12-18 起默认 `danger-full-access`**（全工具含 shell，无需逐次审核；敏感读取仍 deny）；**secretary 默认 `workspace-write`**（bash/shell 需 ask/被拒）。可显式配置 `permissionMode`（`workspace-write` / `danger-full-access` / `read-only`）降级；看 `adapter-<agentId>.log` 的 `permission` 记录；仅本 agent 自己 workspace 的 `.agent-groups/tmp/**` 读取走 `ask` → driver symlink 校验后放行（其他 `.agent-groups` 绝对/相对路径规则层 deny；tmp 内写入仍拒）；见 [runtime.md](../runtime.md) 与 [history.md](../history.md) |
| Claude/Codex 工具被拒或写入受限 | `permissionMode` 与 CLI 权限 | leader/niuma 默认 `danger-full-access`（Claude：`bypassPermissions` + `--allow-dangerously-skip-permissions`；Codex：无沙箱）；secretary 默认 `workspace-write`，`workspace-write`/`read-only` 保持受限（Claude：`acceptEdits`/`plan` 不带 bypass flag；Codex：`workspace-write`/`read-only` sandbox；显式 `Sandbox` 优先）。先确认 `permissionMode` 是否被显式降级或 CLI 未登录；看 `adapter-<agentId>.log`；映射与 fake CLI 参数级测试见 [runtime.md](../runtime.md) |
| 大工具/知识结果返回 `error`（`TOOL_OUTPUT_*` / `NODE_OFFLINE` / `NODE_ACK_TIMEOUT`）且无 `tmpDir` | Node 在线状态、节点版本（`toolOutput` 能力）、node 日志 | 旧节点不支持 Node 本地 tmp，需升级；节点离线/重连、ack 超时（10s 有界）、ack 文件/字节非法或 `TOOL_OUTPUT_TOO_LARGE`（单帧 >4 MiB）时结果不会回退 Hub 本地路径，按 `hint` 缩小请求或用 `offsetLines/maxLines` 分页后重试；看 hub.log 的 WARN `tool output relay failed`（`agentId/tool/bytes/error/detail`）、Node 日志与 Node 本地 tmp 目录（Node 按 `AG_NODE_TOOL_TMP_*` 策略自动清理） |
| Pi 检测不到 | PATH / 安装位置 | 安装 `pi` CLI；平台会额外检查常见安装路径 |
| macOS 上 node/agent 对 `https://github.com` 反复弹“找不到用于存储 ‘x-access-token’ 的钥匙串”，或后台 `git-credential-osxkeychain` 被反复调用 | 节点环境是否带非空 `GH_TOKEN`/`GITHUB_TOKEN`；系统是否 macOS；问题 remote 是否 `https://github.com/...` | 这是 Xcode 系统 gitconfig 的 `credential.helper=osxkeychain` 叠加隔离 HOME 与 GitHub token 导致。修复后节点仅为所有 agent/runtime 子进程追加 **GitHub.com HTTPS 作用域** 的 `credential.https://github.com.helper=` 重置 + `credential.https://github.com.helper=!gh auth git-credential`，并设 `GIT_TERMINAL_PROMPT=0`；GitHub.com HTTPS 的 git 操作改用 `gh` 非交互认证、不再调用 osxkeychain。**不设置/不修改 `GIT_CONFIG_NOSYSTEM`，不修改系统/全局 gitconfig 或 macOS 钥匙串**；其他 host 保留原有凭据助手，SSH 不受影响；GHE/其他非 GitHub host/GitHub HTTP 不在范围内。确认节点 `PATH` 有 `gh` 且 token 有效；若 `gh` 缺失/无效或 token 失效，GitHub.com HTTPS 会直接失败（非交互、不回退 osxkeychain）。仅当节点环境有非空 token 时生效，无 token/非 macOS 行为不变；token 只走环境变量。详见 [runtime.md](../runtime.md#macos-上-agent-的-git-认证githubcom-https) |
| agent 老崩溃 | 崩溃退避与 `fatal` 错误 | 看 agent 日志；修复后重新启动该 leader（状态 error/stalled 时可手动重启） |

## 房间 / 卡片 / 验收

| 现象 | 原因 | 处理 |
|---|---|---|
| 看不到审批/知会卡 | leader 还没发；或卡片不在这个房间 | 确认在对应 Leader 房间（或 Boss room）；让 leader 重发 |
| 同一 leader 有多张未决卡 | 正常行为（卡片即消息，不再限制同时只有一条待办） | 在房间时间线逐张处理；裁决只影响目标卡 |
| 验收卡不出现 | leader 未提交验收 | 确认 leader 已调用验收提交；在「待验收」`/acceptances` 清单处理（验收房间/tab 已退休，旧 `/leaders/:id/acceptance` 链接会重定向到该 leader 的 `/leaders/:id/direct`） |
| 无法完成引导/提示需要秘书 | 06 步未创建 secretary（`SECRETARY_REQUIRED`） | 返回引导第 06 步创建秘书（必选，不可跳过）；或从秘书 tab/Settings 一次性创建既有实例的秘书 |
| 房间只读/发不出消息 | 房间已关闭（会议结束/验收已裁决） | 关闭房间只能查看历史；回到 Leader 房间或 Boss room 继续 |
| 同房 agent 只对 `@` 自己响应、不先回执、不直接 handoff，或看不到房间成员 | 运行中的 session 仍用旧 prompt；旧库的 `managing-up` body 未更新（`seedPlatformSkills` 对已有 DB 只补缺行、不覆盖已有 body）；或固定层/prompt-v8 代码仍是旧版 hub | 核对 `GET /api/v1/agents/{id}/prompt-preview` 的 `promptVersion` 应为 `prompt-v8`、固定流程含 `Reply first, then work` / `for leaders and niuma alike` / `working/thinking indicator` / `task-by-task status` / `room_members` / `requirement_owner`、技能含两份原文。旧库先更新 `skills.managing-up` body（boss `PATCH /api/v1/skills/managing-up`）：更新成功后平台技能自动发布——当前 `idle` 且选中它的 agent 会 Stop→Start 热更并保留 session；`running`/`starting`/`stalled` 选中 agent **不会被打断或重载**（记为 `deferred`，下一次显式 restart/Stop→Start 生效），`stopped`/`error`/`created` 下一次 Start 生效，`archived` 跳过；未选中该技能的 agent 不会自动加上（`defaultSelected` 不追溯现有 agent）。若该 agent 未选中 `managing-up`，显式勾选/重启或新建 session；固定层或 prompt-v8 代码更新需部署新 hub 并重启 agent。确认 MCP 工具面 69 且有 `room_members`；成员视图可用 `whoami.currentRoomMembers` 或 `room_members` 验证（非成员返回 `FORBIDDEN`、未知房间 `NOT_FOUND`） |
| 页面消息不同步 | SSE 断线（弱网/休眠） | 等自动重连；或刷新页面（会补拉缺失消息） |
| 一登录就报“老板房尚未准备好，请稍后重试” | `secretary` 存在但缺少 singleton `rooms(kind=boss)`（例如清理聊天时把老板房一起删了；`GET /api/v1/secretary` 的 `roomId` 为空） | 先备份 DB → 保留原有 secretary 身份，创建空老板房（`kind=boss`、title 老板房、open）+ `room_members` 的 boss 与 secretary 两行 + 把 `agent_sites` 的 boss/secretary 指向老板房（可补 0 值 cursor）→ 重启/验证 `/secretary`。**不要**恢复旧消息；后续清理必须保留 boss room；Hub 启动自愈仍待补，见 [self-bootstrap-case.md](../engineering/self-bootstrap-case.md) 与 17:00 事故记录 |

## 数据 / 自动 git

| 现象 | 处理 |
|---|---|
| 自动 git 不提交 | 确认本机有 `git`；看设置页或 `/api/v1/autogit/status` 的 `lastError`；`git -C <data> log --oneline` |
| 想回滚文件型数据 | `git -C <data> checkout -- <path>`（DB 不在 git 里，不能回滚） |
| `database is locked` | 同一数据目录开了两个 hub；只保留一个进程（启动时对 `<data>/.lock` 加 flock，第二实例会直接报错退出） |
| 全量 E2E 偶发 `SQLITE_BUSY_SNAPSHOT (517)` 或陈旧读 | 旧版 modernc sqlite v1.34.4 的 cancel-query WAL 读快照泄漏（修复见 [self-bootstrap-case.md](../engineering/self-bootstrap-case.md) §7）；`v1.0.1-m14fix7` 起升到 v1.46.1 并有回归测试 |
| 升级后启动失败 | 看启动错误；旧格式（v1–99）数据目录会被拒绝且不改动，需先备份再用 `--data-dir` 指定新目录；文件型数据用 git 回滚，DB 无内置备份 |
| 想清空旧 leader/聊天但保留 requirements/项目/知识 | **不要直接删全部 rooms**：会把唯一 boss room 一并删除并触发上面的登录报错 | 先停写/备份；保留 requirements、projects、knowledge、skills、nodes 等；清空旧 leader、chat rooms/messages/deliveries/meetings/secretary 会话与日志后，按上一行重建空老板房/boss+secretary 成员/site/cursor；重启验证 `/secretary`。参见 [self-bootstrap-case.md](../engineering/self-bootstrap-case.md) §3.2 |
| 想彻底重来 | 停 hub → `rm -rf <data>` → 重启（会丢数据，重新生成 token） |

## 日志与进一步排障

- hub 日志：stderr（后台运行时重定向到文件）；
- agent 日志：`<data>/agents/<id>/host.log`（DSH）、`driver.log`、`agent.pid`；
- 异步任务日志：`<data>/logs/images|execs/`；
- 节点日志：本机自动节点在 `<data>/logs/node.log`；节点数据目录 `<data>-node`；
- `/meta` 里的 `log_dir` 与 `logs` 字段列出约定路径；
- 完整 OTel trace / turn 记录 / 指标后端尚未落地；当前以结构化日志 + DB 状态为准（见 [operator.md](operator.md) §10）。
