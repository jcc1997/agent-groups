# 白板设计（块 + markdown + 多页）

- 状态：方向已定，待最小验证 · 2026-11-25
- 2026-11-28 产品哲学变更：白板是**需求级当前决议**，所有会议共享；增加**页**概念，页 = 主题（范围/方案/风险/待讨论），不是会议记录。
- 方向：放弃无限画布；一块白板是一篇由块组成的 markdown 文档，块内是 markdown
- 依据：`docs/research-whiteboard.md`（选型调研）

## 1. 形态

- **一块白板 = 一个需求级 board 目录**；
- `board/manifest.json` 存页顺序/标题等元信息；
- `board/pages/p1-范围.md`、`p2-方案.md` 每页一个 markdown 文件，按块组织；
- 页内块内就是 markdown；多页共享一个 board id，页 id 稳定；
- 这是对原「一个 board.md」的修订：多页后按页独立文件，避免整板 reserialize。
- **块内可放任意 markdown**：段落、列表、表格、代码块、引用、图片；**mermaid 代码块直接渲染成流程图/时序图**。
- 这样一块白板能承载很多信息：靠大纲、折叠、块内图表，而不是靠画布空间。
- 需要二维摆位时，另加可选布局文件 `board.layout.json`（只存块 id → 坐标），内容与布局解耦。

## 2. 块的粒度（已定：段落级）

- **每个段落 / 表格 / 代码块 / 标题各算一个块**，行尾 `^id` 标记（参考 Obsidian 的块引用约定）。
- 理由：只有段落级才能做合理的块引用（`[[board#^id]]`），引用一段话、一张表、一段 mermaid，而不是只能引用整节。
- 代价：块数量多、id 管理成本高；编辑器保存时必须保住 `^id`（验证项）。
- 标题仍保留层级含义，用于大纲导航，不作为引用单位。

## 3. 编辑器选型

- 已定：**Milkdown Crepe**（MIT，官方成品编辑器）做编辑界面；服务端用 remark/mdast 做块级读写；自研三个插件：块 id、mermaid 渲染、块引用与反链。
- mermaid 渲染属于前端代码块渲染插件，不影响存储格式。
- 备选：BlockNote（体验最好，但 markdown 有损，真源要改成 JSON）；Obsidian 只作可选外部编辑器，不作依赖。

## 4. 读写方式

- agent 不直接改 markdown 原文；走 MCP：`whiteboard_read`（块清单）、`block_read` / `block_insert` / `block_patch` / `block_move` / `block_delete`。
- 平台侧：parse → 定位块 → 改 AST → 固定参数序列化 → 校验（id 唯一、删除级联清理布局引用）→ 原子写。
- boss在界面里直接编辑，保存时比对版本，冲突时提示重载。

## 5. 最小验证（未做）

1. T1 幂等保存：打开编辑器不做任何编辑 → 保存 → git diff 为 0 行（10 次）。
2. T2 局部写：agent 改中间一个块 → diff 只落在该块；50 次后块 id 保留率 100%。
3. T3 删块级联清理布局引用。
4. T4 坏输入对抗（围栏含 #、表格含 |、中文标点、HTML 注释）。
5. mermaid 块在编辑器里渲染正常，且序列化后仍是标准代码块。

## 6. 第二轮调研结论（2026-11-25，详见 docs/research-whiteboard-round2.md）

- **没有开源方案同时满足五条**（段落级块、块引用、mermaid、markdown 真源、可嵌入）。交集为空：整应用（Obsidian/Logseq/SiYuan）有块引用但不可内嵌；编辑器库（BlockNote/Tiptap/Plate）可内嵌但 markdown 有损、无块引用、无内置 mermaid。
- **推荐 1（默认）**：Milkdown Crepe 内嵌 + `^id` 段尾块协议 + remark/mdast 服务端；Obsidian 作为可选的外部编辑器（用户自己装，平台给「在 Obsidian 中打开」入口，不打包、不代跑）。
  - Crepe 是官方成品编辑器（toolbar/slash/drag），Milkdown 的「raw」是 UI 观感问题，不是能力问题。
  - 代价：块 id remark 插件 3–5 人日；mermaid 插件版本落后；0-diff 待验。
- **推荐 2（成熟度优先）**：BlockNote + JSON 真源 + markdown 导出。块 id 与块 API 最好，但 markdown 是有损导出物，且无块引用、无内置 mermaid。
- **BlockSuite 划掉**：官方已公告代码并回 AFFiNE、核心另起项目，包停在 2024-12/2025-07；无段落级块引用、无 mermaid。
- **Obsidian 只能当补充**：vault 是普通文件夹，`^id` 与 mermaid 原生支持，深链可用；但闭源、无 Web 版、无嵌入 SDK，ToS 禁止打包或代他人运行。冲突靠 diff-match-patch，可能产生重复文本。
- **新增待验证风险**：
  1. 代码块 / mermaid 块的 `^id` 能否被 Obsidian 识别（官方文档只列列表/引用/callout/表格）；
  2. Obsidian 打开外部改过的 md 是否即时刷新、保存时是否重排表格/frontmatter；
  3. Crepe 存盘是否保住 `^id`（头号验证项）。

## 7. 实测约束（2026-11-25，详见 docs/validation-whiteboard.md）

1. **唯一写入口**：平台序列化器（Node remark）与 Crepe 输出逐字节一致；任何写盘先 `serialize(parse(file)) === file` 校验，CI 门禁。手写/Obsidian/模型直写都会被重排一次，必须收口。
2. **id 放置规则**：段落/标题/列表/引用：行尾 `^id`；代码块/mermaid：块内最后一行注释（mermaid 用 `%% ^id`）；表格：最后一个单元格末尾。围栏 info 串、围栏下一行、表格下一行都会产生幽灵块或丢失 id。
3. **写盘方式**：按行区间外科式写，只改目标块（实测 2 行）；禁止整篇 reserialize（实测 26 行漂移）。
4. **四个插件**：块 id、id 隐藏（不显示 `^id`）、mermaid 渲染、markdown 白名单（禁行内 HTML、禁围栏 info 串、关闭 Crepe image-block）。
5. **冲突**：编辑器不感知磁盘变化，保存前 compare-and-swap，冲突提示重载。
6. **Obsidian**：只读预览；它的块引用不覆盖代码块。
