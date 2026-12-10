# 27 · whiteboard 领域（需求白板 / 页 / 块 / 跨页引用）

- 对应提交：`1ffed9a`（整改更新（2026-12-10）见文末 §11）
- 范围：`internal/domain/whiteboard`（markdown 解析/序列化/引用提取）、`internal/domain/ports/ports.go:BoardStore`、`internal/infra/boards`（文件存储）、`internal/app/whiteboard_tools.go`（9 个白板工具 + 单进程写锁）、`internal/app/admin.go:BossBoard`、`internal/hub/handlers.go:handleGetBoard`。
- 相关存储：文件 `<data>/boards/<requirementId>/*.md`（内容真源，进自动 git）；无 DB 表（D4 v0.6 明确白板内容真源是 markdown）。

## 1. 职责与边界

做什么：
- 需求级白板：页（page）/ 块（block）的读写；页=一个 markdown 文件，块=文件内带稳定 `^id` 标记的段落。
- 写序列化：单进程应用层互斥（`App.boardMu`），所有写操作 read-modify-write 后整页原子落盘。
- 块 id 稳定：insert 生成新 id，patch/move/delete 不改变已有 id；跨页 move 保留 id。
- 跨页引用：块文本内 `((pageId#blockId))` 语法；删除被引用块/页时拒绝（CONFLICT），读取时对悬挂引用给出 warnings。
- 需求关闭后只读（按 work 域需求状态判断）。
- boss 只读渲染入口（`GET /api/v1/boards/{requirementId}`，forced `readOnly:true`）。

不做什么：
- 不建/维护白板 DB 索引表（D4：无 boards/board_pages/board_blocks 表）。
- 不做块类型（标题/列表/图片/附件）、富文本、协作编辑/增量同步、版本历史（历史靠 autogit）。
- 不做 boss 编辑 API（M4/M5 只读；编辑走 agent 工具）。
- 需求创建时不自动创建白板/首页（懒创建：首次 block_insert 自动创建默认页 `main`；见第 9 节偏差）。
- 不做多进程文件锁（依赖 hub 单实例假设）。

与其他 domain 的交互：
- work：`boardRequirement` 读取 requirement（存在性 + owner/role 鉴权），`ensureBoardWritable` 读取需求状态判断只读；需求 id 决定白板目录。
- autogit：所有写操作后 `gitTrigger("board-write", requirementId)`（app 层 7 处：block insert/patch/move/delete、page create/update/delete）；文件写入后由自动 git 版本化（见 36）。
- rooms/todos：无直接交互（白板不动房间/待办）；验收关闭需求后白板转只读。
- knowledge：同属文件型真源，复用 `internal/infra/files` 的路径安全/权限风格（但写入原子策略不同，见 26 偏差）。
- 前端 boss 只读渲染：页 tabs、块渲染、引用可点击/告警。

## 2. 能力 → 代码位置映射

| 能力 | 代码位置 | 存储 | 对外接口 |
|---|---|---|---|
| 解析/序列化 | `internal/domain/whiteboard/whiteboard.go:Parse`/`Serialize` | — | — |
| 页/块读写存储 | `internal/infra/boards/boards.go:ListPages`/`ReadPage`/`WritePage`/`DeletePage` | `<data>/boards/<req>/<page>.md` | — |
| board_read | `internal/app/whiteboard_tools.go:toolBoardRead` → `BoardRead`/`readBoard` | 文件 | MCP `board_read` |
| block_read | `toolBlockRead` | 文件 | MCP `block_read` |
| block_insert/patch/move/delete | `toolBlockInsert`/`toolBlockPatch`/`toolBlockMove`/`toolBlockDelete` | 文件 | MCP |
| page_create/update/delete | `toolPageCreate`/`toolPageUpdate`/`toolPageDelete` | 文件 | MCP |
| 跨页引用提取 | `internal/domain/whiteboard/whiteboard.go:RefsIn`/`RenderRef`；删除校验 `refsToTarget`/`refsToPage` | — | 工具错误/board_read warnings |
| 需求鉴权/只读 | `boardRequirement`/`ensureBoardWritable` | requirements(读) | 工具/API 错误 |
| boss 只读 | `internal/app/admin.go:BossBoard` + `internal/hub/handlers.go:handleGetBoard` | 文件 | `GET /api/v1/boards/{requirementId}` |
| 写锁 | `internal/app/whiteboard_tools.go` 内 `a.boardMu.Lock()`（每个写工具） | — | 并发序列化 |
| autogit 触发 | `internal/app/whiteboard_tools.go` 各写工具内 `gitTrigger("board-write", …)` | — | 自动 git |

## 3. 代码结构

- `internal/domain/whiteboard/whiteboard.go`：纯逻辑/格式。
  - 正则：块标记 `^\^([A-Za-z0-9_-]{1,64})\s*$`、引用 `\(\(([a-z0-9][a-z0-9_-]{0,63})#([A-Za-z0-9_-]{1,64})\)\)`、页 id `^[a-z0-9][a-z0-9_-]{0,63}$`。
  - `Parse(pageID, raw)`：首行 `# 标题` 取标题（无则 pageID）；`^id` 行开启块，块内容为后续非空行，空行结束块；重复 id 报错；块序号 index 自动填。
  - `Serialize(page)`：`# title` + 每块 `\n^id\n内容\n`（空内容只留标记）。
  - `NewID/NewBlockID`（随机 4 字节 hex，前缀 `b_`）、`NewPageID`（标题 slug，中文/特殊字符退化随机 `page_*`）、`RefsIn`/`RenderRef`。
- `internal/infra/boards/boards.go`：`Store{dataDir}`。
  - 路径：`Root(req)=<data>/boards/<safeSegment(req)>`、`Path(req,page)=boards/<seg>/<page>.md`。
  - `ListPages`：ReadDir 只收 `.md`、合法 page id，按 id 排序；目录不存在返回空。
  - `ReadPage`：存在性+`readPageFile`（`whiteboard.Parse` + path/updatedAt）。
  - `WritePage`：MkdirAll 0700 → 同目录 `os.CreateTemp` 0600 → 写入 → `os.Rename`（原子替换）。
  - `DeletePage`：`os.Remove`。
- `internal/app/whiteboard_tools.go`：`registerBoardTools`、`BoardRead`、`readBoard`（ListPages + `boardWarnings` + readOnly）、`BossBoard`（需求存在性 + 强制 readOnly）、`boardRequirement`（需求+leader/niuma 归属鉴权）、`ensureBoardWritable`、`loadPage`（不存在且 create 时返回空页）、`boardWarnings`（missingPage/missingBlock）、`refsToTarget`/`refsToPage`/`refsHint`、9 个 tool handler。
  - 写操作流程共性：`boardRequirement` → `ensureBoardWritable` → `boardMu.Lock` → 读页（含校验）→ 修改 blocks → `reindex` → `WritePage` → audit + `gitTrigger`。
- `internal/domain/ports/ports.go:BoardStore`；`internal/domain/shared/types.go`：`BoardBlock{id,text,index}`、`BoardPage{pageId,title,path,updatedAt,blocks}`、`BoardWarning{kind,pageId,blockId,targetPageId,targetBlockId,message}`、`Board{requirementId,readOnly,pages,warnings}`。
- `internal/app/admin.go:BossBoard`、`internal/hub/handlers.go:handleGetBoard`（boss token）。

## 4. 数据模型

文件布局（进 git）：
```
<data>/boards/<safeSegment(requirementId)>/
├─ main.md        # 默认页（首次 block_insert 自动创建）
├─ design.md
└─ refs.md
```
页文件格式（自定义，见第 9 节偏差）：
```markdown
# 页面标题

^b_ab12cd34
第一块内容（可多行，块内不能有空行）
第二行

^b_ef56ab78
第二块内容，可含引用 ((design#b_ab12cd34)) 
```
约束：页 id 必须匹配 `[a-z0-9][a-z0-9_-]{0,63}`；块 id 1–64 字符 `[A-Za-z0-9_-]`；标题取首个 `# ` 行；每页至少可 0 块；块顺序 = 文件顺序，`index` 由解析/写回时重排。

Go 结构：`shared.BoardPage`/`BoardBlock`/`BoardWarning`/`Board`；`boards.Store`；无 DB 表。
引用语法：`((pageId#blockId))`；`board_read` 输出 `warnings`（`missingPage`/`missingBlock`）但不阻塞读取。

## 5. 对外接口

MCP tools（agent token；均 sync；非 leader/owner 团队 `FORBIDDEN`；需求关闭 `CONFLICT`）：
- `board_read{requirementId}` → `Board{requirementId,readOnly,pages,warnings}`（页含 `path`/`updatedAt`/`blocks`）。
- `block_read{requirementId,pageId?,blockId?}`：`blockId` 空 → `{pageId,title,blocks}`；有 → `{pageId,block}`；页/块不存在 `NOT_FOUND`。
- `block_insert{requirementId,pageId?="main",afterBlockId?,text}` → `{pageId,block}`；缺页自动创建（默认页 main）；`afterBlockId` 不存在时追加末尾（宽松）。
- `block_patch{requirementId,pageId?,blockId,text}` → `{pageId,block}`。
- `block_move{requirementId,pageId?,blockId,targetPageId?,afterBlockId?}` → `{pageId,block}`；目标页必须存在；跨页保留 id。
- `block_delete{requirementId,pageId?,blockId}` → `{deleted,pageId}`；被其他页引用 → 409 `CONFLICT` + hint（引用方列表）。
- `page_create{requirementId,title,pageId?}` → `{pageId,title}`；`pageId` 缺省由标题 slug；非法 400；已存在 409。
- `page_update{requirementId,pageId,title}` → `{pageId,title}`。
- `page_delete{requirementId,pageId}` → `{deleted}`；被引用页 → 409；不存在 404。

Boss HTTP（boss token）：
- `GET /api/v1/boards/{requirementId}` → `Board`，但 `readOnly` 强制 true（M4/M5 boss 只读）；需求不存在 404。

错误码：`BAD_ARG`（缺 requirementId/text、非法 pageId）、`FORBIDDEN`（非该需求 leader 团队）、`NOT_FOUND`（需求/页/块/项目）、`CONFLICT`（需求已关闭只读、被跨页引用、页已存在）、`INTERNAL`（非法 pageId 经存储层返回错误时映射为 500，待核对）。

## 6. 状态机与不变量

- 需求状态驱动只读：`work.RequirementClosed(status)`（accepted/closed/cancelled）为真时所有写工具返回 `CONFLICT`；`board_read` 返回 `readOnly:true`。
- 页/块无独立状态机；页存在 → 块列表有序；块 id 一旦写入不再变化（除删除）；`index` 为展示顺序（每次写回重排）。
- 引用不变量：
  - 删除被引用块/页前扫描全部页，存在引用 → 拒绝（CONFLICT，提示引用方 `page/block`）；
  - 悬挂引用允许存在（只在 `board_read` 警告，符合 D1 “失效要提示”）；
  - `block_move` 保留 id，引用不失效（同 id 跨页后引用 `((page#id))` 需同步更新 pageId —— 实现**不**自动改写引用；移页后旧引用变成 missingPage 警告，见第 10 节风险）。
- 写入不变量：所有写操作在 `a.boardMu` 内 read-modify-write，整页 `WritePage` 原子 rename；跨页 move 是两次顺序写（非原子）。
- 权限不变量：`boardRequirement`：leader 必须是需求 owner；niuma 必须 `leader_id == owner`；owner 为空时跳过归属校验（仅要求 agent 存在）。

## 7. 相关流程

- `flows/34-flow-acceptance.md`：需求 approved 后白板只读（通过需求状态）。
- `flows/36-flow-storage-autogit.md`：白板文件是自动 git 的版本化对象（`board-write` 触发），忽略规则不覆盖 `boards/`。
- 验收/审批流程本身不写白板（白板由 agent 工具在协作中维护）。

## 8. 测试

- `internal/domain/whiteboard/whiteboard_test.go`：`TestParseSerializeRoundTrip`（格式/顺序/多行）、`TestParseEmptyAndMalformed`（空页/非法页 id/重复块 id）、`TestRefsIn`（引用提取/渲染）、`TestNewIDs`（id/slug 生成）。
- `internal/app/tools_test.go:TestWhiteboardToolsAndCrossPageRefs`：页/块 CRUD、markdown 真源落盘断言、跨页引用阻止删除、引用移除后可删、block_move 跨页、页删除、需求关闭后写拒绝+readOnly、niuma 同 leader 可读、其他 leader FORBIDDEN。
- `internal/hub/server_test.go:TestBossBoardReadAPI`：boss 只读 API 形状（pages/blocks/warnings 路径）、markdown 落盘、404。
- 未覆盖：并发写（mutex 场景）、page_update 标题写回、block_move 页内、非法 path/超大文本、warnings 的 missingBlock 展示。

## 9. 设计 vs 实现偏差

1. **块格式是自定义 markdown 约定**：D4 只说“白板=boards/<requirementId>/*.md（页、块、^id 都在 markdown 里，读时解析、写时单进程 mutex 序列化）”，未定义块语法；实现用 `^id` 行 + 空行分隔块的简化格式（块内不能空行），与 Stage 1 白板 markdown 规范（若有）**待核对**。
2. **需求创建不自动建白板**：D1 §3.4 “work → whiteboard：需求创建 → 建需求白板；需求关闭 → 白板只读”；实现为懒创建（首次 `block_insert` 时建默认页），需求创建后 `GET /boards/{req}` 返回空 pages（无 main）。只读部分实现（需求关闭→读写判定）。
3. **boss 端只读**：D6 描述“页/块渲染与编辑”，M4/M5 计划是 boss 只读 + agent 编辑；当前 boss 只有 `GET /boards`，无编辑 API（如产品要，需新增 boss 写端点并接 autogit）。
4. **跨页 move 不改写引用**：移页后 `((旧page#id))` 引用失效（read 时 warnings），实现不自动迁移引用（D1 只说“跨页引用失效要提示”，符合字面；但 move 后引用语义变化未提示）。
5. **`page_delete`/`block_delete` 采用“拒绝”而非“级联清理引用”**：D4/D1 无明确策略；实现选择保守拒绝（CONFLICT）。
7. **无多进程文件锁/无文件版本冲突检测**：依赖 hub 单实例 + 单进程 mutex；多进程/外部编辑器并发改文件会互相覆盖（D4 §5 已把“白板读=解析 markdown + 单进程 mutex”列为风险，实现符合该风险描述）。
8. **非法 `pageId` 的错误码**：`block_*`/`page_update` 等工具若传非法 pageId，`boards.ReadPage` 返回格式化错误，app `internal(err)` → 500，而非 `BAD_ARG`（page_create 有显式校验）；可统一为参数错误。
9. **warnings 计算每次 read 全量扫描**：`boardWarnings` 对每页每块做正则扫描（O(pages×blocks)），小规模可接受；无缓存/DB 投影（符合无索引表设计）。

## 10. review 关注点 / 风险

- **引用完整性**：删除有引用拒绝、move 不迁移引用、读时 warnings——建议 move 时提示“引用目标 pageId 已变化”或在 UI 层做跳转兼容；否则用户看到失效引用但原因不直观。
- **跨页 move 非原子**：先写目标页后写源页；若第二次写失败，块会同时存在于两页（id 重复跨文件不报错，因为解析只校验单文件内重复）。建议：临时文件/先备份源页或改为「先删源再写目标 + 失败回滚」。
- **权限面**：owner 为空的需求跳过归属校验，任何 agent 可写白板；多 leader 场景下需要更强的项目成员模型（当前产品假设单 leader/可信 agent）。
- **页/块数量**：`ListPages` 全量读所有页（含正文解析）用于 warnings/引用扫描；大需求（几十页×多块）下拉全板成本上升，无分页/增量。
- **需求状态旁路**：`requirement_update` 可直接置 accepted（见 20 域偏差），白板随即只读；若需求被错误关闭，白板写入被误拒（依赖 work 状态机修复）。
- **文件格式演进**：块格式/引用语法一旦有真实数据即成为兼容契约（autogit 历史可回退）；后续若引入块类型需考虑向前兼容解析。

## 11. 整改更新（2026-12-10，HEAD `1ffed9a`）

本节覆盖前文「需求创建不自动建页」「跨页 move 无校验/非原子」的表述（X8）。

- **需求自动 main 页（Stage1 16 §9）**：`internal/app/tools_work.go:toolRequirementCreate` 在需求创建成功后写 `boards/<requirementId>/main.md`（空页占位，`BoardStore.WritePage`；失败仅告警并继续），并触发 autogit `board-write`。boss/agent 后续 `page_create` 追加页，页数语义相应 +1（既有测试已适配）。
- **block_move 引用校验**：`internal/app/whiteboard_tools.go:toolBlockMove` 跨页移动前调用 `refsToTarget(pages, sourcePageID, blockID)`；若块被其他页 `((page#block))` 引用 → 409 `CONFLICT` + hint（先改引用再移动）；同页移动不受限，块 id 稳定。
- **两文件更新 best-effort 原子性**：跨页 move 先写目标页，源页写失败时用原内容回滚目标页；失败返回 `INTERNAL`（文件系统无事务，已在实现/文档标注）。
- **写序列化**：仍由 `App.boardMu` 单进程互斥；页面=markdown 文件、块=带 `^id` 标记段落、引用=`((page#block))` 的自定义格式已在 `docs/stage4/remediation/audit-backend.md` §20 记录并交由 D4 as-built 固化。
- **测试证据**：`internal/app/remediation_test.go:TestRequirementAutoBoardAndMoveReferenceValidation`、`internal/app/tools_test.go` 白板/跨页引用用例；E2E 团队/验收流程间接覆盖 board 自动建页。
