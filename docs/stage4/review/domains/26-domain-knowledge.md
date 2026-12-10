# 26 · knowledge 领域（知识库 / 记忆 / 上下文）

- 对应提交：`1ffed9a`（整改更新（2026-12-10）见文末 §11）
- 范围：`internal/domain/knowledge`（验收记忆渲染）、`internal/domain/ports/ports.go`（`Knowledge` 端口、`KBDoc`/`KBSearchHit`/`BossMemory` 类型）、`internal/infra/files`（markdown 文件读写/遍历）、`internal/infra/sqlite/m4.go`（kb_fts 派生索引、boss_memories）、`internal/app/knowledge_tools.go`（11 个知识/记忆工具、`limitToolResult`/`renderToolText`/`materializeOutput`）、`internal/app/rooms.go:writeAcceptanceKnowledge`（验收记忆写入）、`internal/app/admin.go:KnowledgeTree`/`KnowledgeFile`、`internal/hub/handlers.go`（boss 知识树/文件读）。
- 相关存储：文件 `<data>/projects/<projectId>/knowledge/**`（内容真源，进自动 git）；DB 表 `kb_fts`（派生索引）、`boss_memories`；无 `kb_docs` 表（D4 v0.6）。

## 1. 职责与边界

做什么：
- 知识库 markdown 文件的读写/删除/遍历（projects/<id>/knowledge 之下，路径穿越防护、0700/0600）。
- FTS5 派生索引（trigram）：`kb_index` 扫描文件并事务内 `DELETE + INSERT` 重建；`kb_search` 查询（<3 字符 LIKE 兜底）。
- `kb_context` 按问题装配检索片段上下文（字符预算）。
- agent 记忆捕获：`memory_capture` 写 `memory/<category>/<id>.md`。
- boss 意图记忆（DB 表 `boss_memories`）：读/增/改。
- 验收知识记忆：验收通过时由 app 生成 `knowledge/acceptance/<requirementId>.md`。
- boss 只读：知识文件树/文件内容。

不做什么：
- 不做文档元数据表（D4 v0.6 明确从文件派生）、不做 FTS 内容真源（真源是 markdown，索引可重建）。
- 不做 curator/记忆整理、不做 token 级上下文注入（D1 knowledge 的 `kb_context`/curator 在 Stage 4 只落到简化版）。
- 不做知识文件的历史/版本（自动 git 负责，见 `flows/36-flow-storage-autogit.md`）。
- 不管理嵌入/向量检索（v1 只有 FTS5）。
- 不做后台增量索引（只有显式 `kb_index`）。

与其他 domain 的交互：
- work：所有知识工具按 `projectId` 归属项目（`requireProject` 校验存在）；boss 读 API 同样先查项目。
- todos/验收：验收通过用例调用 `writeAcceptanceKnowledge`（`internal/app/rooms.go`），生成知识文件；`gitTrigger("acceptance")` 使该文件并入自动 git 提交（文件写入本身不单独发 trigger）。
- whiteboard：同属文件型内容真源，共用 `internal/infra/files` 的写入风格（原子 tmp+rename）与 autogit 忽略规则。
- autogit：`kb-write` / `kb-delete` / `memory-capture` / `acceptance` 触发在 app 层发出（见 36）。
- agents：写权限按 agent role（leader-only 工具见第 5 节）。

## 2. 能力 → 代码位置映射

| 能力 | 代码位置 | 存储 | 对外接口 |
|---|---|---|---|
| kb_search | `internal/app/knowledge_tools.go:toolKBSearch` → `internal/infra/sqlite/m4.go:KBSearch` | kb_fts(读) | MCP `kb_search` |
| kb_read | `internal/app/knowledge_tools.go:toolKBRead` → `internal/infra/files/files.go:ReadKnowledge`；渲染 `renderToolText` | 文件 | MCP `kb_read` |
| kb_context | `toolKBContext`（KBSearch 前 10 命中 + 逐文件读 + 预算截断） | kb_fts+文件 | MCP `kb_context` |
| kb_write / kb_delete | `toolKBWrite`/`toolKBDelete` → `internal/infra/files/files.go:WriteKnowledge`/`DeleteKnowledge` | 文件 | MCP（leader-only） |
| kb_index | `toolKBIndex` → `KnowledgeTree` 扫描 + `store.WithTx(KBIndexReplace)` | kb_fts(写) | MCP `kb_index` |
| memory_capture | `toolMemoryCapture` → `WriteKnowledge("memory/<cat>/<id>.md")` | 文件 | MCP `memory_capture` |
| boss_memory_read/add/update | `toolBossMemoryRead`/`toolBossMemoryAdd`/`toolBossMemoryUpdate` → `internal/infra/sqlite/m4.go` boss memory 方法 | boss_memories | MCP（add/update leader-only） |
| 验收知识记忆 | `internal/app/rooms.go:writeAcceptanceKnowledge` + `internal/domain/knowledge/knowledge.go:RenderAcceptanceMemory` | 文件 | 验收裁决副作用 |
| boss 知识树/文件 | `internal/app/admin.go:KnowledgeTree`/`KnowledgeFile` → `internal/hub/handlers.go:handleKnowledgeTree`/`handleKnowledgeFile` | 文件 | `GET /api/v1/projects/{id}/knowledge/tree`、`/file?path=` |
| tmp 输出策略（通用） | `internal/app/knowledge_tools.go:limitToolResult`/`materializeOutput`；由 `internal/app/tools.go:CallTool` 对所有工具套用 | 文件（agent cwd tmp） | 所有 MCP 工具结果 |

## 3. 代码结构

- `internal/domain/knowledge/knowledge.go`：纯渲染。`SafeRequirementFile`（文件名净化）、`RenderAcceptanceMemory(project, req, acc, note)` → `MemoryFile{Path: acceptance/<safe>.md, Content: "# 验收知识：… 摘要/证据/验收口径/boss 结论"}`。
- `internal/domain/ports/ports.go`：`Knowledge` 端口（Write/Read/Delete/KnowledgeTree）、`GitCommitter` 端口；`internal/domain/shared/types.go` 定义 `KBDoc`、`KBSearchHit`、`KnowledgeFile`、`KnowledgeTree`、`BossMemory`。
- `internal/infra/files/files.go`：`KnowledgeWriter`（dataDir 根）。`knowledgeRoot`、`resolveKnowledgePath`（拒绝绝对路径/`..`/逃逸）、`WriteKnowledge`（MkdirAll 0700 + WriteFile 0600）、`ReadKnowledge`、`DeleteKnowledge`、`KnowledgeTree`（WalkDir 只收 `.md`，返回 path/bytes/modifiedAt，按 path 排序；目录不存在返回空）。
- `internal/infra/sqlite/m4.go`：`KBIndexReplace`（事务内 DELETE + 逐条 INSERT，由调用方开事务）、`KBSearch`（`TrimSpace`；limit 默认 20/上限 100；按 rune 数 <3 走 `LIKE %q%`；否则 `MATCH "<query>"` + `snippet(...,'[',']','…',12)` + `ORDER BY rank LIMIT`）、boss memory CRUD（`InsertBossMemory`/`ListBossMemories`/`GetBossMemory`/`UpdateBossMemory`）。
- `internal/app/knowledge_tools.go`：`registerKnowledgeTools`、`requireProject`、`requireKnowledge`（leaderOnly）、各 tool handler；工具通用渲染/溢出：`renderToolText`（kb_read 内联窗口：1KB/100 行上限）、`materializeOutput`（写 `<data>/agents/<agentId>/work/.agent-groups/tmp/<tool>-<ts>-<rand>/output.txt`）、`limitToolResult`（所有工具结果超限时替换为 tmp 元数据）。
- `internal/app/rooms.go:writeAcceptanceKnowledge`：组装验收记忆并落盘（`acc.ResolvedAt=now`），写 audit_log；文件错误只 Warn。
- `internal/app/admin.go`：`KnowledgeTree`/`KnowledgeFile` boss 用例（先 `GetProject` 校验，404 语义）。

## 4. 数据模型

文件布局（内容真源，进 git）：
```
<data>/projects/<safeSegment(projectId)>/knowledge/
├─ decisions/auth.md            # 任意相对路径 markdown
├─ memory/<category>/<mem_id>.md
└─ acceptance/<safeRequirementId>.md
```
- 路径安全：`resolveKnowledgePath` 拒绝绝对路径、`.`、`..` 前缀与逃逸；`safeSegment` 把非 `[A-Za-z0-9_-]` 替换为 `-`。
- 文件权限：目录 0700、文件 0600（`WriteKnowledge`）。

DB：
- `kb_fts`（虚拟表 FTS5，trigram）：`text`（正文副本）、`path UNINDEXED`、`project_id UNINDEXED`；派生索引，可随时重建。
- `boss_memories`：id、project_id、category、text、status(active|superseded)、supersedes_id、evidence、importance、updated_by、created_at、updated_at。
- `shared.BossMemory`（JSON camelCase：`projectId/category/text/status/supersedesId/evidence/importance/updatedBy/...`）。
- 无 `kb_docs` 表：`KnowledgeTree` 从文件系统派生（path/bytes/mtime）。

## 5. 对外接口

MCP tools（agent token；`{ok,data|error}`）：
- `kb_search{projectId,query,limit?}` → `{query,hits:[{path,snippet}]}`；`BAD_ARG`(空 query)、`NOT_FOUND`(项目)、`FORBIDDEN`(无权限模型，除 owner 外任何 agent 可读)。
- `kb_read{projectId,path,offsetLines?,maxLines?}` → 小文件 `{path,content,bytes,lines,truncated:false}`；超限或按窗口截断 → `{truncated:true,tmpDir,file:"output.txt",bytes,lines,offsetLines,hint}`；`NOT_FOUND`(文件)、`BAD_ARG`(缺 path)。非法路径返回 `INTERNAL`（`files` 校验错误未被映射为 BAD_ARG，待核对）。
- `kb_context{projectId,query,maxChars?}` → `{query,context,files,maxChars}`（默认 8000 字符预算；检索前 10 命中，命中文件读不到则跳过；按预算可能截断最后一个片段）。
- `kb_write{projectId,path,content,mode:"overwrite"|"append"(默认 overwrite)}` → `{path,bytes,absPath}`；leader-only；content ≤256KB；写后 `gitTrigger("kb-write")`。
- `kb_delete{projectId,path}` → `{deleted}`；leader-only；`gitTrigger("kb-delete")`。
- `kb_index{projectId}` → `{projectId,documents,bytes}`；扫描知识树 → 读文件 → 事务内 `KBIndexReplace`。
- `memory_capture{projectId,text,category?}` → `{path:"memory/<cat>/<id>.md"}`；任意 agent；写后 `gitTrigger("memory-capture")`。
- `boss_memory_read{projectId,status?,limit?}` → `{memories:[BossMemory]}`；任意 agent。
- `boss_memory_add{projectId,text,category?,evidence?,importance?}` → BossMemory；leader-only。
- `boss_memory_update{memoryId,text?,category?,evidence?,importance?,status?:active|superseded}` → BossMemory；leader-only。

Boss HTTP（boss token）：
- `GET /api/v1/projects/{id}/knowledge/tree` → `{projectId,files:[{path,bytes,modifiedAt}]}`。
- `GET /api/v1/projects/{id}/knowledge/file?path=decisions/auth.md` → `{path,content,bytes}`；文件不存在 404；项目不存在 404；路径非法 500（待核对错误码）。
- 无写接口（boss 侧知识写按 D3 属 agent 工具）。

错误码：`BAD_ARG`、`NOT_FOUND`、`FORBIDDEN`（leader-only 工具被 niuma 调用）、`INTERNAL`（文件 IO/路径校验/D B 错误）、`CONFLICT`（无——同路径 overwrite 直接覆盖）。

## 6. 状态机与不变量

- FTS 索引生命周期：空 → `kb_index` 全量重建（事务内 DELETE+INSERT；失败回滚）→ 可反复重建；**无增量更新**：`kb_write`/`kb_delete` 不更新索引。
- 文件不变量：所有访问经 `resolveKnowledgePath`；写文件原子（`os.WriteFile` 直接覆盖，非 tmp+rename —— 与 boards 不同，见第 9 节）；目录不存在时 `KnowledgeTree` 返回空列表而非错误。
- boss_memories：`active → superseded` 由 `boss_memory_update` 的 status 参数显式设置；`supersedes_id` 字段无写入口（未使用）；`importance` 0–10（工具层只做整数透传，未校验范围）。
- 权限不变量：kb_write/kb_delete/boss_memory_add/boss_memory_update 仅 leader；其他知识工具任何已认证 agent 可调（且不校验 agent 是否属于该项目的 leader —— 跨项目读取只需 projectId，见第 10 节）。
- 验收记忆：文件名由 requirement id 净化；同一需求多次验收（多轮）会覆盖同一路径 `acceptance/<req>.md`（不按轮次分文件，历史靠 autogit）。

## 7. 相关流程

- `flows/34-flow-acceptance.md`：验收通过→知识记忆文件写入（`writeAcceptanceKnowledge`）→ autogit（`acceptance` trigger 合并提交）。
- `flows/36-flow-storage-autogit.md`：markdown 文件真源、autogit 触发与忽略规则、tmp 输出目录策略。
- 审批/知会流程：不涉及知识库（notice 在 DB，不属于知识文件）。

## 8. 测试

- `internal/app/tools_test.go:TestKnowledgeAndMemoryTools`：kb_write→kb_index→kb_search（trigram 命中与 2 字 LIKE）、kb_read 小文件内联/大文件 tmp 物化、kb_context、memory_capture、boss_memory add/read/update、niuma kb_write FORBIDDEN、kb_delete 后 404。
- `internal/app/admin_test.go:TestBossReadAPIsAndKnowledgeFiles`：knowledge tree/file 结构、`../config.toml` 穿越拒绝（返回错误即通过）、acceptance 记忆并入树。
- `internal/app/admin_test.go:TestKnowledgeReadWriteDelete`：文件读写删、落盘目录。
- `internal/app/tools_test.go:TestToolResultOverflowPolicy`：通用 1KB/100 行溢出与 tmp 文件可读（E6 契约）。
- `internal/hub/server_test.go:TestAcceptanceFlowClosesRequirementAndRoom`：验收 approved 后 `projects/<id>/knowledge/acceptance/*.md` 内容包含需求标题。
- `internal/hub/server_test.go:TestM4BossReadAPIsSettingsAndTokenRotate`：boss 知识树/文件 HTTP。
- `internal/infra/sqlite/migrations_test.go:TestFTS5Works`：FTS5 表可插入/MATCH。
- 未覆盖：kb_search 空索引/超大结果、kb_index 失败回滚、boss_memory 的 status 过滤与 importance 校验、并发 kb_index 与 kb_write。

## 9. 设计 vs 实现偏差

1. **无后台增量索引**：D3 §2.7 说明“索引更新走 `kb_index` 或后台增量”；实现只有显式 `kb_index`，`kb_write`/`kb_delete` 后 `kb_search` 可能查不到新内容（新鲜度=上次 index）。前端“知识文件读取”走文件 API 不受影响。
2. **`memory_capture` 落文件而非 DB**：D3 工具表将其归“知识库/记忆”，D4 只有 `boss_memories` 一张记忆表；实现把 agent 记忆写成 `memory/<category>/<id>.md` 文件（内容真源在文件），未写任何 DB 行（待核对：是否需要 `memories` 表或 curator 语义）。
3. **`boss_memory` 的 supersede 语义未实现**：`supersedes_id` 列存在但无写入口；`update` 只允许手工改 status；D1「boss 记忆有 supersede/evidence」只落了 evidence 字段。
4. **`kb_fts` 为普通 FTS5（非 contentless）**：D4 v0.6 允许普通 FTS5 派生索引（存正文副本），实现符合；但**没有** `integrity-check` / `optimize` / checkpoint 收尾（D4 §2.4 提到 MVP 结论），也未做外部内容一致性巡检。
5. **工具数量/权限**：D3 列 `kb_search/kb_read/kb_context/kb_write/kb_delete/kb_index`、`memory_capture`、`boss_memory_read/add/update` 共 11 个，全部实现；但 `kb_read`/`kb_index`/`memory_capture` 未限定 leader（D3 只规定 kb_write/kb_delete leader-only），符合字面设计；`boss_memory_read` 允许任何 agent（D3 未限制）。
6. **`tool.maxInlineBytes=1024` / `tool.maxInlineLines=100` 为硬编码常量**（`internal/app/knowledge_tools.go` 顶部 const），未接 config.toml 的 `[tool]`（D3 §5 配置项；config.go 也无 tool 段）。
7. **kb_fts 检索式**：对 ≥3 字符查询使用整串 quoted phrase 的 `MATCH`，trigram 下语义等于“连续子串”，未做分词/多词组合查询（`query` 含空格时按整句匹配）。D3 只说“trigram + 2 字 LIKE 兜底”，实现符合但能力有限。
8. **知识文件写入非原子**：`files.WriteKnowledge` 直接 `os.WriteFile`（0600）覆盖；boards 使用 tmp+rename。若写入中途崩溃可能半文件（autogit 会记录中间态）。
9. **boss 知识文件读取返回整文件**（无内联上限/tmp 策略，HTTP 侧不受 MCP 的 1KB 限制）；超大文件可能阻塞 UI（知识库规模小，风险低）。
10. **验收记忆同一需求覆盖**：不按验收轮次分文件，保留最新一轮内容；历史需要 git checkout（与 ADR-0010 一致）。

## 10. review 关注点 / 风险

- **索引漂移**：`kb_search` 结果 = 上次 `kb_index` 的快照；删除文件后索引仍可能命中（snippet 来自索引副本），路径已不存在。建议：搜索命中后过滤不存在的 path，或写入/删除时触发增量索引。
- **跨项目访问**：`kb_search`/`kb_read`/`kb_context` 只校验 projectId 存在，不校验调用 agent 是否属于该项目 leader；同实例多 leader 场景下知识可被任意 agent 读取（当前产品假设单用户/可信 agent；D3 §2.7 默认权限未细化知识读）。
- **FTS 事务耗时**：大知识库 `kb_index` 在单事务内 DELETE+INSERT 全部文档，可能长时间持写锁（阻塞消息写入）；建议分批/后台化（D4 已列风险）。
- **`kb_fts` 查询注入/语法**：查询被双引号包裹并转义 `"`，避免 FTS 语法注入；但 query 含 FTS 操作符无效时返回 internal 错误（`KBSearch` wrap `kb match`）；需确认错误码是否应为 BAD_ARG。
- **路径/错误码**：非法路径与非法 projectId 在 boss 文件 API 返回 500 而非 400（`internal/app/admin.go:KnowledgeFile` 只映射 NotExist/Other），前端提示不友好。
- **tmp 输出清理**：`materializeOutput` 无 7 天/200MB 清理（D4 §2.2/§5.4），长期运行会累积；`output.txt` 包含完整工具结果（可能含敏感数据）。
- **记忆写入无版本/证据约束**：`memory_capture` 任意文本直接落文件进 autogit；`boss_memory_add` 的 evidence/importance 无校验；后续 curator 需去重/收敛。
- **验收记忆时序**：`writeAcceptanceKnowledge` 把 `acc.ResolvedAt` 覆写为当前时间（而非 DB 中 acceptance.resolved_at），若调度延迟两者可能不同；文件错误只 Warn，验收成功但记忆缺失可接受（可重放）。

## 11. 整改更新（2026-12-10，HEAD `1ffed9a`）

本节覆盖前文「FTS 只由 kb_index 全量重建」的表述（X7）。

- **增量 FTS（D4 §2.4）**：`internal/app/knowledge_tools.go:toolKBWrite` 成功后调用 `refreshKnowledgeIndex`（读文件 → `ports.KBIndexUpsert`：按 project+path 先 DELETE 再 INSERT `kb_fts`）；`toolKBDelete` 成功后调用 `ports.KBIndexDelete`。`kb_write/kb_delete` 不再需要随后手动 `kb_index` 才能搜索；增量失败仅 Warn，不影响写文件/DB 真源。`kb_index` 全量重建（`ports.KBIndexReplace`）仍保留作修复/初始化。
- **搜索/上下文行为不变**：`kb_search`（<3 字符 LIKE 兜底）、`kb_context` 预算、`kb_read` 路径穿越防护均沿用。
- **验收知识记忆**：approved 仍由 `internal/app/rooms.go:writeAcceptanceKnowledge` 写入；boss 记忆 API 不变。
- **测试证据**：`internal/app/remediation_test.go:TestKnowledgeIncrementalFTS`（写后即时可搜、删后不命中）；既有 knowledge 测试仍绿。
