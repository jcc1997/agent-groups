# ADR-0009：白板 = 块 + markdown，编辑用 Milkdown Crepe

- 日期：2026-11-25 · 状态：已定（待最小验证）

## 背景

原设计是无限画布（Figma 式）。boss改为「节点对应段落/块」，希望块内是 markdown，这样能直接用 mermaid 画流程，一块白板也能承载足够多信息。选型原则：不造编辑器轮子；对 agent 友好。

两轮调研结论（`docs/research-whiteboard.md`、`docs/research-whiteboard-round2.md`）：没有开源方案同时满足「段落级块 + 块引用 + mermaid + markdown 真源 + 可嵌入」五条；整应用（Obsidian/Logseq/SiYuan）有块引用但不可内嵌，编辑器库（BlockNote/Tiptap/Plate）可内嵌但 markdown 有损、缺块引用。

## 决定

1. **白板 = 一个 `board.md` 文件**，按**段落级块**组织：每个段落/表格/代码块/标题各算一块，行尾 `^id` 作为稳定 id（参考 Obsidian 约定）；块内是 markdown。
2. **mermaid 就是块内的一段代码**，由编辑器渲染成图；存储仍是标准代码块。
3. **编辑器用 Milkdown Crepe**（官方成品编辑器，MIT）：开箱有工具栏、斜杠菜单、块拖拽、表格、代码块、主题；底层仍是 Milkdown 插件体系。
4. **四个自研插件**（三到五人日）：块 id（remark 解析 + 序列化保留 + 编辑器节点属性）、id 隐藏（`^id` 不作为正文显示）、mermaid 代码块渲染、markdown 白名单（禁行内 HTML、禁围栏 info 串、关闭 Crepe 的 image-block）。
   实测约束：代码块的 id 只能写在「块内最后一行注释」；表格的 id 只能放「最后一个单元格末尾」；平台序列化器是唯一写入口，并用 `serialize(parse(file)) === file` 做 CI 门禁；写盘必须按行区间外科式写，禁止整篇重排；冲突用 compare-and-swap。
5. **agent 不直接改 markdown 原文**：通过 MCP 块工具（`whiteboard_read` / `block_read` / `block_insert` / `block_patch` / `block_move` / `block_delete`），平台侧 parse → 定位块 → 改 AST → 规范序列化 → 校验 → 原子写。
6. **Obsidian 降级为只读预览**：实测/文档核对显示它不认代码块的 `^id`，表格 id 写法也不一致；不打包、不代跑、不作为依赖。

## 后果

- markdown 真源可 diff、可版本化；编辑器可替换（换编辑器不动存储）。
- 代价：Crepe 维护者高度集中（单人 96.6% 提交），我们锁版本、插件写在自己仓库、升级跑回归。
- 待验证（头号风险）：Crepe 打开后保存是否保住 `^id`（零 diff）、改一块是否只动一块、Obsidian 是否识别代码块的 `^id`。
- BlockSuite 已停更，从候选划掉；BlockNote 作为「JSON 真源」的备选保留。

## 关联

`docs/design-whiteboard.md`、`docs/research-whiteboard-round2.md`、`docs/mcp-conventions.md`
