# 35 Flow：工具面（MCP tools/list / tools/call）与大输出 tmp

- 对应提交：`1ffed9a`（Stage 4 整改后）
- 入口：agent runtime 的 MCP client → `POST /mcp`（agent token）
- 结果：工具执行结果以 JSON 返回；超过内联上限时物化到 agent cwd 下 tmp 目录并只返回路径

## 1. 触发

agent 进程（DSH 插件/驱动）按 runtime 配置的 MCP URL 建连：`initialize` → `tools/list` → 回合中 `tools/call`。

## 2. 时序图

```mermaid
sequenceDiagram
  participant AG as agent 进程
  participant H as hub /mcp
  participant APP as app.App
  participant REG as toolRegistry
  participant DB as sqlite.Store
  participant FS as tmp 目录
  AG->>H: POST /mcp initialize（agent token）
  H-->>AG: capabilities/tools + Mcp-Session-Id（不校验 session）
  AG->>H: tools/list
  H->>APP: ToolSpecs()
  APP-->>H: []ToolSpec（48 个，按稳定顺序）
  H-->>AG: tools[]
  AG->>H: tools/call {name, arguments}
  H->>APP: CallTool(agentID, name, args)
  APP->>REG: lookup(name)
  APP->>APP: handler(ctx, app, agentID, args)（各 handler 自己做权限/校验）
  APP->>DB: 读/写（事务按工具而定）
  APP->>APP: limitToolResult（1KB 或 100 行）
  alt 超过内联上限
    APP->>FS: materializeOutput → agents/<id>/work/.agent-groups/tmp/<tool>-<ts>-<rand>/output.txt
    APP-->>H: {truncated,tmpDir,file,bytes,lines,tool,hint}
  else 未超限
    APP-->>H: 原始结果
  end
  H-->>AG: {content:[{type:text,text:<json>}], structuredContent:<json>, isError:false}
```

## 3. 调用链（函数级）

| 步骤 | 位置 | 说明 |
|---|---|---|
| 鉴权 | `hub/server.go:Handler()` 的 `POST /mcp` → `requireAgent` | token→kind=agent；handler 内 `identityFrom` 再校验 agentId |
| 协议 | `hub/mcp.go:handleMCP` | JSON-RPC 2.0；initialize/tools/list/tools/call/notifications；未知方法 -32601 |
| 工具清单 | `handleMCP` → `app.ToolSpecs()`（`internal/app/tools.go`） | 稳定顺序：常用 7 个（whoami/room_read/room_say/no_reply/notice_list/notice_read/acceptance_submit）优先，其余按注册顺序；schema 为 JSON Schema |
| 工具注册 | 各文件 `init()` 调 `registerTool(name, desc, schema, handler)`：`tools.go`（房间/通知/验收）、`tools_work.go`（project/requirement/task）、`meetings.go`、`knowledge_tools.go`、`whiteboard_tools.go`、`containers.go` | 注册表是包级 `toolRegistry`（map）；新增工具不改 hub 层 |
| 执行 | `handleMCP` → `app.CallTool`（`tools.go`） | `toolRegistry[name]` 查找；handler 统一签名 `(ctx, app, agentID, args) (any, error)`；错误是 `shared.Error` |
| 工具内权限/校验 | 各 handler（例：`tools.go:toolRoomSay` 成员+闸门+批量校验；`tools_work.go` 的 `requireLeader`；`knowledge_tools.go` leader-only 写；`containers.go:requireDocker`） | 工具各自负责业务校验；`loadAgent` 统一加载 agent |
| 结果内联策略 | `app.CallTool` → `a.limitToolResult(agentID, name, data)`（`knowledge_tools.go`） | `json.Marshal` 后若 >1KB 或 >100 行 → `materializeOutput` 写 tmp，返回 `{truncated:true,tmpDir,file:"output.txt",bytes,lines,tool,hint}`；否则原样返回 |
| 结果封装 | `hub/mcp.go:toolResult(payload, isError)` | `content[0].text = JSON`，`structuredContent = 同一 JSON`；`isError=true` 仅用于未知工具/鉴权/协议错误；业务错误 `{ok:false,error}` 且 `isError=false` |

## 4. 工具清单现状（48 个）

| 组 | 工具 |
|---|---|
| 身份/房间 | whoami, room_read, room_say, no_reply |
| 通知 | notice_list, notice_read |
| 会议/验收 | meeting_request, meeting_close, acceptance_submit |
| 项目/需求/任务 | project_create, project_list, project_read, project_update, requirement_create, requirement_read, requirement_update, task_create, task_list, task_read, task_update |
| 知识库/记忆 | kb_search, kb_read, kb_context, kb_write, kb_delete, kb_index, memory_capture, boss_memory_read, boss_memory_add, boss_memory_update |
| 白板 | board_read, block_read, block_insert, block_patch, block_move, block_delete, page_create, page_update, page_delete |
| 容器 | image_build, image_list, container_create, container_start, container_stop, container_remove, container_list, container_exec, container_logs |

> 与 D3 设计（51 个）的差异见 `10-engineering-architecture.md` §7 第 1 条：缺 `room_enter`、`worker_*`（4）、`task_assign/status/note`（3）；多出 `project_*`（4）、`task_list`。

## 5. 错误与边界

| 情况 | 行为 |
|---|---|
| 未知工具 | `isError=true` + `TOOL_NOT_FOUND` |
| 业务错误（权限/参数/冲突） | `{ok:false,error:{code,message,hint?,retryable?}}`，`isError=false` |
| 参数非法 | 各 handler `decodeArgs` 返回 `BAD_ARG` |
| 大输出 | tmp 目录；agent 用自己的 bash/文件工具读取（平台不再提供 artifact_* 工具，D3 v0.5） |
| tmp 写失败 | `limitToolResult` 返回原始 data（不阻塞工具结果，但可能撑大上下文；review 关注） |
| 无超时 | MCP handler 未强制 30s；慢工具（容器命令等）会挂住请求（偏差） |

## 6. 并发/事务/锁

- 工具 handler 直接跑在 HTTP 请求 goroutine；写操作自己开 `store.WithTx`；
- 同一 agent 单 active turn 由 runtime 保证，但平台不阻止同一 agent 并发工具调用（review 关注：批量/幂等是否足够）；
- `limitToolResult` 的 tmp 目录按 tool+时间+随机命名，天然隔离。

## 7. 测试

- 单测：`internal/app/tools_test.go`（room/通知/验收/批量/幂等）、`tools_work.go` 相关测试、`containers` 假 docker、`knowledge_tools`、`whiteboard`；
- E2E：E3（notice）、E4（审批）、E5（验收）、E6（tmp 输出）、E7（容器 async）均通过 MCP 驱动。

## 8. 设计偏差 / review 疑点

- 工具数量/组成与 D3 不一致（见 §7/§10，重点 review `worker_*`/`room_enter` 缺失是否影响产品能力）；
- `initialize` 不校验 session、无协议版本兼容检查；
- 无 30s 超时、无 QPS、无每工具限流；
- tmp 目录无清理任务（D4/D5 设计 7 天/200MB 未实现）；
- 疑点：工具注册用包级 init，工具清单顺序与 `ToolSpecs` 的稳定性；handler 内权限校验是否有遗漏（尤其 project/task 的 leader 限制）；大输出返回 `tmpDir` 后 agent 是否都能读（已在 4 runtime 契约测试与 E2E 验证 fake/真机部分）。

## 整改更新（2026-12-10，HEAD `1ffed9a`）

- 工具数 61（补齐 worker_*4/room_enter/task_assign/status/note，保留 project_*4/task_list，新增 skill_*5；D3 as-built §11.1/§11.7 已回写）；
- 新工具组：团队（worker_*）、房间切换（room_enter，subscriptions 活跃房间）、任务备注（task_note → task_notes）；项目/需求/任务/知识/白板/容器不变；
- MCP 协议：`initialize` 签发并绑定 `Mcp-Session-Id`（后续带则校验，缺省兼容）；sync 工具 30s 超时；每 agent 10 QPS → RATE_LIMITED；traceparent 提取/降级标记；
- `CallTool` 结果内联上限仍 1KB/100 行 → tmp（`agents/<id>/work/.agent-groups/tmp/...`）+ 清理（7 天/200MB）；
- 工具错误映射：角色/策略禁用 `TOOL_FORBIDDEN`，业务权限 `FORBIDDEN`，撤销 token `TOKEN_REVOKED`。
