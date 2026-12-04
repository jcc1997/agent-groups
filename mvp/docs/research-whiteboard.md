# 白板选型调研：块编辑器 + markdown + agent 友好

- 任务：共享任务板 `task-35`；日期：2026-11-24
- 方法：本机 `web_search` 402 不可用，全部用 `web_fetch` 抓一手页面（GitHub 仓库 / 官方文档站 / 规范站 / 官方 README）。GitHub REST API 被限流（403），star 数与最后提交时间取自 `ungh.cc`、`shields.io` 代理（2026-11-24 采样），仅作活跃度参考。
- 范围：只做选型调研，不改其他代码/文档。**本文没有跑任何真机 demo**，所以「某个编辑器能不能保住块 id / 能不能 0 diff 保存」这类结论一律标成待验证（§8）。
- 约定：**【事实】** = 一手来源可查，链接在句末；**【建议】** = 我的判断。活跃度数字不是质量评价。

---

## 0. 结论速览

### 0.1 最推荐：方案 A —— Milkdown 编辑 + markdown 单文件真源 + MCP 块级读写（remark/mdast 底座）+ 可选布局 sidecar

一句话：**内容真源是一个 markdown 文件；编辑界面用 markdown-native 的 Milkdown（MIT，不自研编辑器）；agent 通过 MCP 在 mdast 上「读块 / 改块 / 插块 / 删块」；服务端用同一套 remark 语法做校验与规范序列化；版面顺序先直接用 markdown 顺序（线性块），确实需要二维摆位时再加一个只存坐标的 JSON sidecar（格式参考 JSON Canvas 子集），内容与布局彻底解耦。**

三条事实支撑：

1. **只有 markdown-native 编辑器能让编辑器和 agent 共享同一份真源。** Milkdown 官方架构文档明确写了双向转换链路：解析 = Markdown text → Remark AST → ProseMirror Schema → ProseMirror Document，序列化反向（[architecture-overview](https://github.com/Milkdown/website/blob/main/docs/guide/architecture-overview.md)）；remark 本身官方写明可在 server/client/CLI 跑、以 mdast AST 为核心（[remark](https://github.com/remarkjs/remark)）。
2. **块级 agent 接口不需要浏览器。** `mdast-util-to-markdown` 在 Node 端把 AST 序列化成 markdown，且序列化风格（bullet/emphasis/fence/setext…）可全部固定（[API Options](https://github.com/syntax-tree/mdast-util-to-markdown#options)）；这与我们「单机、agent 走 MCP、存 markdown 文件」的形态一致。
3. **「AI 局部改块 + 人审 diff」在这条技术路线上被官方验证过。** Milkdown 的 Crepe 编辑器内置 AI 功能：provider 返回 markdown 流，边流边提交，结束后按块 diff 可 accept/reject/retry（[ai-feature](https://github.com/Milkdown/website/blob/main/docs/guide/ai-feature.md)）。

### 0.2 两个最大的坑（详见 §4）

- **坑 1：markdown 没有块 id 标准。** CommonMark 里没有块标识符；业界只有约定——Obsidian 用行尾 `^block-id`，官方帮助原话「Block references are specific to Obsidian and not part of the standard Markdown format」（[Obsidian 帮助 · Internal links](https://github.com/obsidianmd/obsidian-help/blob/master/en/Linking%20notes%20and%20files/Internal%20links.md)）；Logseq 用块内 `id:: <uuid>` 属性行（[Logseq Markdown 文档](https://github.com/logseq/docs/blob/master/pages/Markdown.md)）。选 markdown 就必须自定一套 id 约定，并保证编辑器存盘不把它吃掉。
- **坑 2：「打开→保存」会重排 markdown，agent 的 diff 会被冲掉。** 这不是某个编辑器的 bug：mdast 官方序列化器明确写「complete roundtripping is impossible」（[mdast-util-to-markdown](https://github.com/syntax-tree/mdast-util-to-markdown)）；BlockNote 官方把 markdown 导入/导出都标成 lossy（[Format Interoperability](https://www.blocknotejs.org/docs/foundations/supported-formats)）；Lexical 的 mdast 包说「close to the source, not exact」（[@lexical/mdast](https://lexical.dev/docs/packages/lexical-mdast)）；Tiptap 的 Markdown 扩展仍是 Beta 并列出已知限制（[Tiptap Markdown](https://tiptap.dev/docs/editor/markdown)）。验收不卡「打开不动保存 = 0 diff」，最后一定变成「JSON + markdown」两套真相。

### 0.3 明确不建议（详见 §6）

自研编辑器；纯无限画布；tldraw 当底座（**非开源许可**，生产必须付费 license key）；Excalidraw 当内容板（元素模型，无块、无 markdown 存储）；把 Logseq/SiYuan/AFFiNE/AppFlowy 当内嵌底座（整应用 + AGPL/专有存储，Logseq DB 版还移除了 whiteboard）；让 agent 直接编辑原始 markdown 文本。

### 0.4 最小验证（详见 §8）

两条硬指标、两个候选、1–2 天：

- 硬指标 1：**打开编辑器不做任何编辑 → 保存 → `git diff` 为 0 行**（跑 10 次）。
- 硬指标 2：**agent 改中间一个块 → diff 只落在该块范围内（≤ 该块行数 + 2 行），其余块 0 字节变化**；连续 50 次块级 patch 后块 id 保留率 100%、文档仍可解析。
- 候选对比：Milkdown（方案 A）vs BlockNote（方案 B），各半天，用同一份 `board.md` 样本和同一套 MCP 块工具跑。

---

## 1. 背景、约束与判据

### 1.1 现在是什么状态（仓库内事实）

- 原设计是无限画布：[docs/design.md](docs/design.md) §10 写着「无限画布，跟 Figma 一样能一直往外铺」。
- 平台已经把白板当文件存：[docs/design-knowledge.md](docs/design-knowledge.md) 写着「白板数据是文件，放需求目录，git 版本化」，目录里是 `board.json` + `board.md` 说明。→ 这次改块模型，正好可以顺势把 `board.json` 降级为布局 sidecar。
- MCP 工具名已经定了：[docs/design-config.md](docs/design-config.md) 里白板工具是 `whiteboard_read` / `whiteboard_write`。
- 已有一次结构化写入的真机验证：[docs/validation-canvas.md](docs/validation-canvas.md) 跑了 9 轮真实 DSH 会话——8/8 一次输出合法 JSON、7/8 通过全部校验；唯一失败是「删节点后遗留悬空边」，结论是**删块必须由平台级联清理引用**，这条经验对块协议同样成立。
- boss现在的新要求：节点对应段落/块（Notion block 风格），存储走 markdown。

### 1.2 六个判据（来自任务描述）

1. 存储格式：markdown 还是专有 JSON？git diff 友好吗？块 id 稳定吗？
2. agent 接口：有没有 headless API / 文件级读写 / 局部更新块？能否不依赖浏览器？
3. 编辑体验：开源、活跃度、license、中文/复杂排版。
4. 白板形态：能否做「节点 = 段落/块」？布局能否持久化？是否必须无限画布？
5. 嵌入方式：React/Vue/vanilla 组件，还是只能当独立应用。
6. AI 友好度：agent 局部更新一个块会不会写坏整篇；有没有官方 AI 写入先例。

### 1.3 一条贯穿全文的判断

**【建议】** 这次选型的本质不是「选一个白板」，而是选一个**编辑器语法**：编辑器、agent、存储必须共用一套 parser/serializer，否则无论选谁都会退化成两套真相。所以下面所有候选都先看「它的语法是不是 markdown」，再看别的。

---

## 2. 候选事实卡

### 2.1 块 / markdown 编辑器

#### BlockNote

- 【事实】React 块编辑器，Notion 风格。数据模型 `Block {id, type, props, content, children}`，官方写明块 id 从创建到删除保持不变；API 有 `getBlock` / `insertBlocks` / `updateBlock` / `removeBlocks` / `replaceBlocks` + 事务（[Document Structure](https://www.blocknotejs.org/docs/foundations/document-structure)、[Manipulating Blocks](https://www.blocknotejs.org/docs/foundations/manipulating-content)）。
- 【事实】官方推荐用 BlockNote JSON 存储；markdown 与 HTML 导入/导出在官方表格里都标 lossy，「BlockNote ships a minimal Markdown parser/serializer that targets the common CommonMark + GFM subset」，超出这个子集建议自己解析成 HTML 再进编辑器（[Format Interoperability](https://www.blocknotejs.org/docs/foundations/supported-formats)）。
- 【事实】有服务端包 `@blocknote/server-util`（`ServerBlockNoteEditor`）：blocks ↔ HTML / Markdown / Yjs 转换；但 HTML/Markdown 处理需要 DOM（内置 JSDOM 或自备 document），JSON / ProseMirror / Yjs 转换不需要 DOM（[Server-side processing](https://www.blocknotejs.org/docs/features/server-processing)）。
- 【事实】License：核心 MPL-2.0；`xl-*` 包（AI、多列布局、PDF/DOCX 导出等）GPL-3.0，闭源商用需商业许可（Business $195/月）（[README](https://github.com/TypeCellOS/BlockNote)、[Pricing](https://www.blocknotejs.org/pricing)）。
- 【事实】官方 AI 先例：`@blocknote/xl-ai`，交互式建议、流式、可接受/拒绝（[AI](https://www.blocknotejs.org/docs/features/ai)）。
- 【建议】编辑体验和块 API 是这批里最好的；但「markdown 真源」过不了：markdown 有损、块 id 不落 markdown、多列布局在 GPL/付费包里。适合方案 B（JSON 真源 + markdown 只读导出）。

#### Milkdown

- 【事实】「A plugin driven framework to build WYSIWYG Markdown editor」，MIT，基于 ProseMirror + Remark（[GitHub](https://github.com/Milkdown/milkdown)、[Why Milkdown](https://github.com/Milkdown/website/blob/main/docs/guide/why-milkdown.md)）。
- 【事实】官方架构文档给出完整双向链路：解析 = Markdown text → Remark AST → ProseMirror Schema → ProseMirror Document；序列化反向（[architecture-overview](https://github.com/Milkdown/website/blob/main/docs/guide/architecture-overview.md)）。
- 【事实】它的「Headless」指不带内置样式（headless UI），**不是**无浏览器运行；官方文档没有 Node 端无 DOM 序列化的说明（[headless 页](https://milkdown.dev/docs/guide/headless)）。
- 【事实】Crepe 编辑器内置 AI：provider 返回 markdown 流，边流边提交，结束后按块 diff 可 accept/reject/retry，内置 OpenAI/Anthropic provider 工厂（[ai-feature](https://github.com/Milkdown/website/blob/main/docs/guide/ai-feature.md)）。
- 【事实】活跃度：12.1k star，最后提交 2026-11-22（采样）。
- 【建议】markdown-native 里最符合「共享一套语法」的候选；风险是文档/示例比 Tiptap 少、块 id 要自己写 remark/milkdown 插件。

#### Tiptap

- 【事实】39.1k star、MIT 核心；ProseMirror 之上的编辑器框架，生态最大（[GitHub](https://github.com/ueberdosis/tiptap)）。
- 【事实】3.x 有官方 Markdown 扩展（标 Beta，未标 Paid）：双向解析/序列化；`MarkdownManager` 可**不创建编辑器**直接 parse markdown → Tiptap JSON；Node 环境无 `window.DOMParser` 时内嵌 HTML 保留为字面文本；支持自定义 tokenizer（`createBlockMarkdownSpec` 等）；已知限制：注释不支持、表格单元格只能一个子节点（[Markdown 简介](https://tiptap.dev/docs/editor/markdown)、[Basic Usage](https://tiptap.dev/docs/editor/markdown/getting-started/basic-usage)）。
- 【事实】官方另有白板扩展（Whiteboard，标 Paid，Pilot 项目、私有 registry）：board 是一个 Tiptap 文档、shape 是带 id 的 node、命令按 id 找 shape、可存 JSON/Yjs；配套 Server AI Toolkit 让 AI 往板上加便签/画图/写文档（[Whiteboard](https://tiptap.dev/docs/editor/whiteboard/getting-started/overview)）。→ 「现成白板」存在，但不开源、不满足原则一。
- 【建议】想要「生态 + Node 端 markdown 解析今天就能用 + 将来可买官方白板」选它；代价是块 id 要自己写 markdown tokenizer，且 markdown 扩展仍 Beta。

#### Plate

- 【事实】16.7k star、MIT；Slate 之上的富文本框架，插件化，仓库提供 Notion-like 模板（[GitHub](https://github.com/udecode/plate)、[Docs](https://platejs.org/docs)）。
- 【事实】`@platejs/markdown` 双向转换 Markdown ↔ Plate JSON，基于 remark，支持 remark 插件（GFM/数学/MDX 等）；官方写明「Round-Trip Serialization: Preserves custom elements through MDX syntax」（[Markdown](https://platejs.org/docs/markdown)）。
- 【事实】本次抓取范围内没找到官方「服务端/无 DOM」文档。
- 【建议】markdown 双向能力接近 Milkdown，但 Slate 侧资料/中文社区略少；可作为 Milkdown 的备选。

#### Lexical

- 【事实】24k star、MIT；Meta 出品编辑器框架；`@lexical/headless` 官方支持无 DOM 的 Node 环境（`createHeadlessEditor`，可 editor.update / registerNodeTransform / registerUpdateListener）（[@lexical/headless](https://lexical.dev/docs/packages/lexical-headless)）。
- 【事实】`@lexical/markdown` 做 markdown 导入/导出，transformer 可配，且有 CJK-friendly punctuation 选项（中英混排更少踩坑）（[@lexical/markdown](https://lexical.dev/docs/packages/lexical-markdown)）。
- 【事实】`@lexical/mdast` 是基于 micromark/mdast 的实验性桥：保留原始语法「close to the source, not exact」，支持 mdast 序列化选项（bullet/emphasis/fence…）、unified/remark 互操作；官方标 experimental、可能任意版本破坏（[@lexical/mdast](https://lexical.dev/docs/packages/lexical-mdast)）。
- 【建议】技术底座最「agent 友好」（官方 headless + mdast），但它是框架不是成品编辑器：Notion 级 UI 要自己拼，块 id 也要自己加，且 mdast 包实验性 = 平台风险。

#### MDXEditor

- 【事实】3.7k star、MIT；React 组件，「author markdown documents naturally」，支持核心 markdown + 表格/图片/代码块 + JSX/MDX 组件；props 直接是 markdown 字符串（[GitHub](https://github.com/mdx-editor/editor)、[mdxeditor.dev](https://mdxeditor.dev/)）。
- 【建议】「开箱编辑器 + markdown in/out」最省事的一个，但面向文档而非块应用；没有公开的块级 id / 局部 patch API，agent 友好度要靠我们在 markdown 层做。

#### Vditor

- 【事实】11.5k star、MIT；浏览器端 Markdown 编辑器，三种模式：所见即所得 / 即时渲染（IR，Typora 风格）/ 分屏预览；中文语境优化（中西文空格、术语修正、标点替换）；方法有 `getValue` / `setValue` / `insertValue` / `updateValue` / `exportJSON(markdown)`；支持自定义标题 ID（[README](https://github.com/Vanessa219/vditor/blob/master/README.md)）。
- 【事实】纯浏览器 DOM 实现，README 只有浏览器用法，没有 Node/headless 形态。
- 【建议】如果白板其实只需要「中文友好的 markdown 编辑」，Vditor 的 IR 模式体验最接近块编辑；但块 id / 局部写 / 结构校验都要另做，且只能浏览器跑。

#### ByteMD

- 【事实】仓库已从 `bytedance/ByteMD` 迁到 `pd4d10/bytemd`（1.4k star、MIT），最后提交 2025-02（采样），明显慢于其他候选（[GitHub](https://github.com/pd4d10/bytemd)）。
- 【建议】不选：它是 markdown 编辑器（CodeMirror + remark），不是块编辑器，维护活跃度也弱。

#### CodeMirror 6

- 【事实】MIT 的文本编辑器内核（不是块编辑器）；README 显示官方仓库已搬离 GitHub，指向 code.haverbeke.berlin（[README](https://github.com/codemirror/dev)、[codemirror.net](https://codemirror.net/)）。
- 【建议】不选作编辑界面：它给的是「文本编辑 + 扩展」，做块级 UI 等于自己造编辑器。

### 2.2 outliner / 块应用

#### Logseq

- 【事实】45.7k star、AGPL-3.0；markdown/org 文件图，块 id 以 `id:: <uuid>` 属性行存在 markdown 里，块引用 `((uuid))`（[Logseq Markdown 文档](https://github.com/logseq/docs/blob/master/pages/Markdown.md)）。
- 【事实】DB 版本（官方 README 说 beta、「data loss is possible」）：块/页统一为 node；**whiteboard 功能被移除**、Excalidraw 不再内置；「Markdown is the only supported format」但数据在 SQLite DB；文件图已拆分到独立项目（[db-version-changes](https://github.com/logseq/docs/blob/master/db-version-changes.md)、[README](https://github.com/logseq/logseq)）。
- 【建议】不选：整应用不可内嵌、AGPL，且主产品线正在离开「markdown 文件」模型；但 `id::` 属性行是「块 id 写进 markdown」的可参考实现。

#### SiYuan

- 【事实】47.4k star、AGPL-3.0；Markdown WYSIWYG + 细粒度块引用；**存储是 JSON `.sy` 文档**（README FAQ：「Ordinary notebooks store `.sy` documents as JSON」），不是 markdown 文件（[README](https://github.com/siyuan-note/siyuan)）。
- 【事实】agent 友好度意外地高：内置 CLI 可无服务端直接读写工作区，`block` / `attr` / `outline` 命令支持块读写，`-f json` 输出、`--dry-run` 预演，还能 `export md`；另有 HTTP API（[README · CLI](https://github.com/siyuan-note/siyuan#-command-line-interface)、[docs/API.md](https://github.com/siyuan-note/siyuan/blob/master/docs/API.md)）。
- 【建议】不选：① 存储不是 markdown（违反boss要求）；② 整应用 + AGPL，不能当组件嵌。但它是「块级 CLI + dry-run + JSON 输出」的最好参考，我们的 MCP 块工具可以照这个手感设计。

#### AFFiNE（含 BlockSuite）

- 【事实】77.5k star；Community Edition MIT；「Docs and whiteboard are now fully merged」，块可放到 edgeless 画布；本地优先 + Yjs；AFFiNE AI 是商业功能；可 Docker 自托管（[README](https://github.com/toeverything/AFFiNE/blob/canary/README.md)）。
- 【事实】README 的 upstream 说明存储引擎是 BlockSuite + y-octo(Yjs) + OctoBase（本地优先数据库），不是 markdown 文件；本次没找到「markdown 文件真源」的一手说明。
- 【建议】不选作底座：整应用、存储是 CRDT/专有，内嵌成本高；可作为「块 + 画布二合一」的产品参考。

#### AppFlowy

- 【事实】79.4k star、AGPL-3.0；Notion 替代品，整应用（[GitHub](https://github.com/AppFlowy-IO/AppFlowy)）。
- 【建议】不选：同 AFFiNE，整应用 + AGPL；本次未深入其 SDK/存储。

#### Anytype

- 【事实】本次解析 `github.com/anytype-io` 返回 404，未能取得一手仓库/许可/存储格式材料。
- 【建议】暂不作为候选（它主打的本地加密对象存储本来也不适合「markdown 文件真源」），需要时再核实。

### 2.3 画布 / 白板

#### Excalidraw

- 【事实】136k star、MIT；React 组件可直接嵌（`@excalidraw/excalidraw`），无限画布、手绘风；开放 `.excalidraw` JSON 作为导出格式（[README](https://github.com/excalidraw/excalidraw/blob/master/README.md)、[package README](https://github.com/excalidraw/excalidraw/blob/master/packages/excalidraw/README.md)）。
- 【事实】内容模型是「元素」（矩形/箭头/文本…），不是「段落/块」；没有 markdown 存储。
- 【建议】不选：boss要的是「节点 = 段落/块」，元素模型和 markdown 块不是一回事。社区有 Excalidraw 的 MCP（[yctimlin/mcp_excalidraw](https://github.com/yctimlin/mcp_excalidraw)，见内部调研 [docs/research-diagrams.md](docs/research-diagrams.md)），但那是「让 agent 画图」，不是「结构化写文档」。

#### tldraw

- 【事实】51.5k star；**不是开源许可**：源码可用，但默认只允许开发环境，生产必须持 license key（trial 100 天 / 商业 / 非商业 hobby），官方原话「not permissively licensed」「would not be Open Source by any definition」（[License](https://tldraw.dev/community/license)）。
- 【事实】官方 AI 文档给了三种模式：canvas 作为输出、可视化 workflow（binding 连节点）、agent 直接操作（agent starter kit：截图 + 结构化 shape 数据 → 带类型的 action → 校验后 apply）（[AI integrations](https://tldraw.dev/docs/ai)）。
- 【事实】持久化是 JSON snapshot（`getSnapshot` / `loadSnapshot`，document/session 两部分）或 IndexedDB（`persistenceKey`）（[Persistence](https://tldraw.dev/docs/persistence)）。
- 【建议】不选：许可证直接违反「开源成熟方案」；存储不是 markdown；agent 集成是在浏览器里跑 agent，不是我们要的「agent 通过 MCP 读写块」。

#### JSON Canvas（Obsidian Canvas 开放格式）

- 【事实】MIT 开放格式（v1.0，2024-03-11），`.canvas` 文件；顶层 `nodes` / `edges`；节点类型 text/file/link/group，都带 `id, x, y, width, height`；**text 节点的 `text` 是「plain text with Markdown syntax」**；file 节点可 `subpath` 指向某文件的标题或块（[spec 1.0](https://jsoncanvas.org/spec/1.0/)）。
- 【事实】生态主要是解析/转换/只读渲染库（TypeScript/Go/Rust/Python/React/Vue 等）；官方 apps 列表里做「存储 + 导入 + 导出」的只有 Obsidian 和 Charkoal，其余多为导入/导出（[Apps and tools](https://jsoncanvas.org/docs/apps)）。
- 【建议】把它当**布局 sidecar 的格式参考**，不要当编辑器底座：格式开放、agent 好写，但没有成熟开源可编辑白板库，自己渲染画布就是「造轮子」。

### 2.4 底座（不是编辑器，但决定 agent 能不能安全读写）

#### remark / mdast / mdast-util-to-markdown

- 【事实】remark = markdown 插件生态（MIT，150+ 插件），核心是 mdast AST，官方说明可在 server/client/CLI 跑（[remark](https://github.com/remarkjs/remark)）。
- 【事实】mdast-util-to-markdown 可配置序列化风格（bullet/emphasis/fence/setext/join/handlers…），但官方明确「complete roundtripping is impossible」（[mdast-util-to-markdown](https://github.com/syntax-tree/mdast-util-to-markdown)）。
- 【建议】这是方案 A 里 MCP 端唯一必选的依赖：agent 不碰 markdown 文本，只在 AST 上操作，再由唯一序列化器输出；风格参数用配置文件锁死，保证幂等。

#### MCP

- 【事实】MCP 是连接 AI 应用与数据/工具的开放标准（[MCP intro](https://modelcontextprotocol.io/docs/getting-started/intro)）。
- 【建议】白板工具面沿用 [docs/design-config.md](docs/design-config.md) 的 `whiteboard_read` / `whiteboard_write` 命名，内部再细分块级工具（§7）。

---

## 3. 对比表

### 3.1 编辑器系

| 候选 | 存储 / 数据模型 | 块 id | agent 无浏览器读写 | 前端嵌入 | License | 活跃（star / 最后提交） | 结论 |
|---|---|---|---|---|---|---|---|
| BlockNote | Block JSON（md 导入导出 lossy） | ✅ JSON 内稳定；md 里没有 | ⚠️ 有 ServerBlockNoteEditor，md/html 需 DOM | React | MPL-2.0（XL=GPL-3.0） | 10.4k / 11-22 | 方案 B |
| Milkdown | markdown 真源（remark AST ↔ PM） | ❌ 需自建 | ⚠️ 本体浏览器；服务端用 remark | 框架无关（vanilla/React/Vue） | MIT | 12.1k / 11-22 | **方案 A 首选** |
| Tiptap | PM JSON；markdown 扩展 Beta | ❌ 需自建 tokenizer | ✅ MarkdownManager 可无编辑器 parse（Node 有 HTML 限制） | 框架无关 | MIT 核心（部分扩展 Pro/付费） | 39.1k / 11-23 | 方案 C |
| Plate | Slate JSON；markdown 双向（remark） | ❌/⚠️ 插件 | ⚠️ 未见服务端文档 | React | MIT | 16.7k / 11-23 | 备选 |
| Lexical | Lexical JSON；markdown + mdast（实验） | ❌ 需自建 | ✅ 官方 headless | React（也支持 vanilla） | MIT | 24k / 11-24 | 底座强，UI 要拼 |
| MDXEditor | markdown 字符串 | ❌ | ❌ 未见 | React | MIT | 3.7k / 11-02 | 轻量备选（方案 D） |
| Vditor | markdown 字符串 | ❌ | ❌ 浏览器 | vanilla（Vue/React 社区封装） | MIT | 11.5k / 11-23 | 中文体验好，不满足块 |
| ByteMD | markdown | ❌ | ❌ | React/Vue | MIT | 1.4k / 2025-02 | 不选 |
| CodeMirror 6 | 纯文本 | ❌ | ❌ | vanilla | MIT | 7.8k / 2026-04（仓库已搬走） | 不选 |

### 3.2 应用 / 白板 / 底座

| 候选 | 类型 | 存储 | 块 id | 可内嵌 | License | 活跃 | 结论 |
|---|---|---|---|---|---|---|---|
| Logseq | outliner 应用 | md 文件图 / DB 版 SQLite | ✅ `id::` | ❌ | AGPL-3.0 | 45.7k / 11-23 | 不选 |
| SiYuan | 块应用 | `.sy` JSON | ✅ | ❌ | AGPL-3.0 | 47.4k / 11-24 | 不选，但 CLI 可参考 |
| AFFiNE | 块 + 画布应用 | Yjs/BlockSuite JSON | ✅ | ❌ | MIT(CE) | 77.5k / 11-24 | 不选 |
| AppFlowy | 块应用 | 内部 | ？ | ❌ | AGPL-3.0 | 79.4k / 11-15 | 不选 |
| Excalidraw | 画布组件 | `.excalidraw` JSON | 元素 id | ✅ React | MIT | 136k / 11-23 | 不选 |
| tldraw | 画布组件 | JSON snapshot | shape id | ✅ React | 非开源（需 license key） | 51.5k / 11-23 | 不选 |
| JSON Canvas | 开放格式 | `.canvas` JSON（text 节点含 md） | node id | 只有解析/只读库 | MIT | 3.9k / 2026-07 | 只作布局格式参考 |
| remark/mdast | markdown AST 工具链 | markdown | — | — | MIT | — | **必选底座** |

---

## 4. 四个绕不开的事实

### 4.1 markdown 没有块 id，只有「约定」

【事实】CommonMark 语法里没有块标识符；业界两种被验证过的纯 markdown 写法：

- **Obsidian（行尾 `^id`）**：简单段落写 `...句子。 ^37066d`；列表/引用/表格等结构化块把 `^id` 单独放一行、前后空行；id 只允许 `A-Za-z0-9-`，可读 id 如 `^quote-of-the-day`；官方明确「不是标准 markdown，离开 Obsidian 不生效」（[Obsidian 帮助](https://github.com/obsidianmd/obsidian-help/blob/master/en/Linking%20notes%20and%20files/Internal%20links.md)）。
- **Logseq（属性行 `id::`）**：块内多一行 `id:: <uuid>`，属于 Logseq/org 属性语法，标准 markdown 渲染器会把整行当正文显示（[Logseq Markdown](https://github.com/logseq/docs/blob/master/pages/Markdown.md)）。

【建议】候选 id 方案与取舍：

| 方案 | 写法 | 优点 | 代价 |
|---|---|---|---|
| 行尾 `^id` | 块末尾 | 不占结构、可读、Obsidian 已验证 | 结构化块要单开一行；编辑器需插件保留 |
| HTML 注释 | `<!-- block:xxx -->` | 不显示、位置自由 | 不少编辑器丢弃/转义注释；每块多一行 |
| 标题锚点 | 一个 H2 即一个块，id=slug | 零额外语法、天然可读 | 重命名即断链；重名要加序号 |
| 侧车 JSON | id → 顺序/坐标/范围 | markdown 零污染 | 内容一改映射就漂，平台必须自己维护 |

**v1 建议**：标题 = 块 + 块内行尾 `^id` 当稳定 id（标题可改、id 不变）。它最接近 Obsidian/JSON Canvas（`subpath` 指向标题）的既有心智，且对渲染器零侵入。**但这依赖「编辑器保 id」——必须进 §8 验证。**

### 4.2 「编辑器存盘 = 重排 markdown」是常态，不是 bug

【事实】四个一手证据：

- mdast 官方序列化器：序列化风格可配，但「complete roundtripping is impossible」（[mdast-util-to-markdown](https://github.com/syntax-tree/mdast-util-to-markdown)）。
- BlockNote：markdown 导入/导出双向 lossy，只覆盖 CommonMark + GFM 子集（[Format Interoperability](https://www.blocknotejs.org/docs/foundations/supported-formats)）。
- Lexical mdast：保留原始语法「close to the source, not exact」（[@lexical/mdast](https://lexical.dev/docs/packages/lexical-mdast)）。
- Tiptap Markdown：Beta，且注释/表格单元格有已知限制（[Tiptap Markdown](https://tiptap.dev/docs/editor/markdown)）。

【建议】因此验收必须卡两条：①「打开不动保存 = 0 diff」；②「非目标块 0 字节漂移」。做不到时只有两条路：把编辑器产物和 agent 产物收敛到**同一个 canonical 序列化器**（CI 里跑，接受首次全量格式化 diff），或者放弃「markdown 真源」改走方案 B。

### 4.3 markdown 转换有损是结构性的

【事实】块类型越丰富（多列、颜色、自定义块、表格列宽），markdown 越存不下；反过来纯 markdown 块（段落/标题/列表/引用/代码/表格）基本无损（BlockNote 的 lossy 表格即为此，[Format Interoperability](https://www.blocknotejs.org/docs/foundations/supported-formats)）。

【建议】v1 把块类型白名单收敛到 CommonMark + GFM，不要在 v1 引入 Notion 特有 block（callout / toggle / column），否则一定会出现「编辑器里好看、markdown 里丢了」。这也是为什么 BlockNote 的多列布局落在 GPL/付费的 `xl-*` 包里（[Pricing](https://www.blocknotejs.org/pricing)）——它不是 markdown 能表达的东西。

### 4.4 「现成白板」和「块编辑器」是两个物种

【事实】白板系（tldraw / Excalidraw / JSON Canvas）卖的是画布渲染与元素摆放，没有块模型、没有 markdown 存储（[tldraw Persistence](https://tldraw.dev/docs/persistence)、[JSON Canvas spec](https://jsoncanvas.org/spec/1.0/)）；编辑器系卖的是文档结构，没有画布。

【建议】要「节点 = 块」，就必须用编辑器系，画布最多做**可选布局层**。不要再找「现成白板」了——找「现成块编辑器 + 自己写 50–100 行布局壳」。

---

## 5. 组合方案与代价

### 方案 A（推荐）：Milkdown + markdown 真源 + MCP 块协议 + 可选布局 sidecar

- **组成**：编辑界面 Milkdown / Crepe（MIT；Crepe 是开箱即用编辑器，组件层提供 toolbar、slash menu 等，不用自研）；真源 `board.md`（一块 = 一个 section，行尾 `^id`）；MCP 端 remark/mdast 读写块；布局 `board.layout.json`（可选，字段参考 JSON Canvas 子集：id/x/y/w/h/edges）。
- **写路径（agent）**：`whiteboard_write` → 块级工具（§7）→ 服务端 remark parse 当前 md → 定位块 → 改 AST → 固定参数 serialize → 校验（id 唯一、锚点可解析、删除级联清理 layout 引用——来自 [docs/validation-canvas.md](docs/validation-canvas.md) 的失败教训）→ 原子写（tmp + rename）。
- **优点**：满足两条硬原则；编辑器与 agent 共享 remark 语法；agent 无需浏览器；markdown 可 diff / 可版本化；布局完全可选，boss「从无限画布退回块」可以软着陆。
- **代价**：① 要写块 id 的 remark 插件 + 保证 Milkdown 存盘保 id（1–2 天验证）；② Milkdown 文档/示例比 Tiptap 少；③ 卡片/网格布局壳要自己写（属于布局，不是编辑器）；④ 0-diff 靠 canonical 序列化 + 首次格式化兜底。
- **不适用**：如果必须保留「画布缩放/自由摆放」，布局 sidecar 会升级成真画布，又回到 tldraw/Excalidraw 的问题域（license/存储都不满足）。

### 方案 B（体验优先）：BlockNote + 块 JSON 真源 + markdown 只读导出 + MCP 块 API

- **组成**：BlockNote（React）；真源 `board.json`（Block JSON，块 id 内建稳定）；每次保存导出 `board.md` 供 git diff/人读；MCP 端走 BlockNote 块 API（Node 侧用 `@blocknote/server-util`，md/html 需 JSDOM）。
- **优点**：编辑体验 / 块 API 最好；「agent 局部改块」最安全（块 JSON 有 schema、id 稳定、有事务）；不用自己设计 markdown id 约定。
- **代价**：① markdown 只是导出物，不是真源（直接违反boss「存储走 markdown」，只能降级解释成「人可读、可版本化」）；② markdown 导出 lossy（表格列宽/多列/自定义块）；③ 多列布局在 GPL-3.0 的 `xl-multi-column`，闭源商用要买商业许可（$195/月）；④ md/html 处理要 JSDOM，部署变重。
- **适用**：如果最终「AI 友好」权重 > 「markdown 真源」权重。

### 方案 C（生态/演进优先）：Tiptap + 官方 Markdown(β) + 自建块 id 扩展 + Node MarkdownManager

- **组成**：Tiptap 3（MIT 核心 + 免费 Markdown 扩展 Beta）；真源 markdown；块 id 用自定义 tokenizer（`createBlockMarkdownSpec`）在 md ↔ PM JSON 双向保留；MCP 端 `MarkdownManager.parse()`（Node 可用）+ 自己 serialize。
- **优点**：生态最大、扩展最多、官方 Markdown 免费且官方维护；Node 端直接解析；将来若又要真白板，官方有 Whiteboard 付费扩展可买（不用自研画布）。
- **代价**：① Markdown 扩展 Beta（注释/表格限制）；② 块 id tokenizer 要自己写 + 自己测；③ 「Notion 级 UI」仍要自己拼（StarterKit + 菜单），工作量比 BlockNote 大；④ 官方白板是 Paid + 私有 registry，与「开源」原则冲突，只能当「以后花钱买」的备选。
- **适用**：平台长期更看重生态/可演进性，或未来白板要「块 + 画布」两种视图。

### 方案 D（兜底，最小投入）：MDXEditor 或 Vditor(IR) + markdown 真源 + MCP 全权写

- **组成**：编辑界面只做「一个 markdown 编辑器」，块语义完全由 MCP 侧定义（标题/段落即块），前端按块渲染卡片、点开进入整篇编辑。
- **优点**：1–2 天可上线；中文友好（Vditor）；风险最小（编辑器不参与结构）。
- **代价**：没有 Notion 式块内编辑体验 / 拖拽 / 斜杠菜单；「节点 = 块」只是概念映射（用户看到标题卡片）；Vditor 只能浏览器。
- **适用**：在验证「白板真的需要块编辑体验」之前的最小可用版本。

**三方案怎么选（一句话）**：markdown 真源是硬约束 → A；编辑体验/AI 安全是硬约束 → B；两者都要且愿意自己搭 UI → C；先上线再验证 → D。

---

## 6. 明确不建议

1. **自研编辑器**：违反原则一；ProseMirror/Slate/Lexical 的坑一个都躲不掉。
2. **纯无限画布**：boss已否；且 tldraw（许可）与 Excalidraw（无块）都不满足剩下两条。
3. **tldraw 当底座**：非开源许可、生产要付费 key（[License](https://tldraw.dev/community/license)）。
4. **Excalidraw 当内容板**：元素模型 ≠ 块模型、无 markdown 存储。
5. **Logseq / SiYuan / AFFiNE / AppFlowy 当内嵌底座**：整应用、AGPL/专有存储、无组件 SDK；Logseq DB 版还移除了 whiteboard、文件图被拆分（[db-version-changes](https://github.com/logseq/docs/blob/master/db-version-changes.md)）。
6. **用 BlockNote/Plate/Tiptap 的「多列/白板」商业扩展当开源方案**：GPL-3.0 联动或付费/私有 registry（[BlockNote Pricing](https://www.blocknotejs.org/pricing)、[Tiptap Whiteboard](https://tiptap.dev/docs/editor/whiteboard/getting-started/overview)）。
7. **让 agent 直接 Edit 原始 markdown 文件**：格式必坏（围栏、表格、列表缩进、中文标点），也无法保证只改目标块；必须走「parse → AST patch → serialize → validate」。
8. **把 JSON Canvas 当编辑器**：它只是格式，没有成熟开源可编辑实现（[Apps and tools](https://jsoncanvas.org/docs/apps)）。

---

## 7. 给后续 TD 的块协议建议（MCP 工具面）

【建议】沿用 [docs/design-config.md](docs/design-config.md) 的 `whiteboard_read` / `whiteboard_write` 对外，内部拆块级工具：

| 工具 | 入参 | 语义 | 平台侧硬保护 |
|---|---|---|---|
| `whiteboard_read` | board | 返回块清单（id/type/title/order/preview）+ 可选 layout | 只读 |
| `block_read` | id | 返回单块 markdown 原文 | 只读 |
| `block_insert` | after_id, markdown | 在指定块后插入，id 由平台分配 | 白名单块类型；id 不可由 agent 指定 |
| `block_patch` | id, markdown | 整块替换（**不接受行号**） | 只允许该块范围变化；AST 等价校验 |
| `block_move` | id, after_id | 调整顺序 | 目标块外零变化 |
| `block_delete` | id | 删除 + **级联**清理 layout 节点/边与引用 | 同 validation-canvas 教训：级联删边 |
| `block_append` | board, markdown | 追加到末尾 | 同上 |
| `layout_set` | ops | 可选；只在需要二维摆位时启用 | 只动 layout，不碰内容 |

写保护（平台侧，不信任 agent）：① parse 失败直接拒绝；② 只允许白名单块类型；③ id 平台分配、agent 不能改；④ 序列化前后做 AST 等价校验；⑤ 目标块外字节零变化断言（不满足就拒绝/回滚）；⑥ 原子写（tmp + rename）+ 文件锁；⑦ 失败回喂 `failedChecks`、允许一轮重试（沿用 [docs/validation-canvas.md](docs/validation-canvas.md) 的建议）。

并发：【建议】单机也要防「人在编辑器里改 + agent 写入」：编辑器保存前比对 mtime/版本号，冲突时重载并提示；v1 不做块级合并。

---

## 8. 最小验证（1–2 天）

**只回答一个问题**：这套组合能否做到「编辑器好用、agent 改一块只动一块、markdown 不被写坏」。

1. **前置（半天）**：准备 `board.md` 样本（20 块：中英混排、两级标题、嵌套列表、表格、代码块、链接、图片、引用、任务列表、行内代码/加粗）；写 30 行决定器（canonical 序列化参数 + 块 id 规则）。
2. **候选（各半天）**：Milkdown(Crepe) 与 BlockNote 各搭一个最小页 + 一个 Node 脚本模拟 MCP 写入；想加第三对比就加 Tiptap。
3. **测试与阈值**：
   - **T1 幂等保存**：打开→等编辑器 ready→不输入任何内容→保存→`git diff --stat`。通过 = 0 行，10 次全 0。
   - **T2 局部写**：agent 改第 7 块一段文字→diff 必须只落在该块（≤ 该块行数 + 2），其余块 0 字节变化；重复 50 次随机块，「非目标块字节漂移率」通过 = 0。
   - **T3 id 稳定 + 级联**：50 次写后所有块 id 仍在、无重复、编辑器与服务端能同时解析；删一个块后 layout 无悬空引用（用 validation-canvas 的教训做断言）。
   - **T4 格式对抗**：20 个坏输入（围栏里含 `#`、表格里含 `|`、列表缩进、中文标点、HTML 注释、超长单行、emoji、链接含括号）→ 平台必须拒绝或正确转义，不能写坏文件。
   - **T5 中文排版**：同一段中文在编辑器里加粗/改列表后，序列化结果与预期 canonical 形式一致（中西文空格、标点）。
   - **T6（可选）冲突**：编辑器打开时 agent 写入 → 记录编辑器行为（提示/重载/覆盖），决定 v1 策略。
4. **决策**：方案 A 通过 = T1–T4 全过、T5 无明显问题；T1 失败 → 该编辑器不能做 markdown 真源（BlockNote 预期会失败，正好验证「md 只是导出物」）；全部不理想则降级方案 D 或转 B。
5. **产出**：2 个 demo 页 + 协议 v0 + 测试报告，可直接进 TD。

---

## 9. 来源清单（均于 2026-11-24 抓取）

**编辑器**
- BlockNote：https://github.com/TypeCellOS/BlockNote ｜文档 https://www.blocknotejs.org/docs ｜格式 https://www.blocknotejs.org/docs/foundations/supported-formats ｜服务端 https://www.blocknotejs.org/docs/features/server-processing ｜块操作 https://www.blocknotejs.org/docs/foundations/manipulating-content ｜数据结构 https://www.blocknotejs.org/docs/foundations/document-structure ｜AI https://www.blocknotejs.org/docs/features/ai ｜Pricing https://www.blocknotejs.org/pricing
- Milkdown：https://github.com/Milkdown/milkdown ｜架构 https://github.com/Milkdown/website/blob/main/docs/guide/architecture-overview.md ｜AI https://github.com/Milkdown/website/blob/main/docs/guide/ai-feature.md ｜Why https://github.com/Milkdown/website/blob/main/docs/guide/why-milkdown.md
- Tiptap：https://github.com/ueberdosis/tiptap ｜Markdown https://tiptap.dev/docs/editor/markdown ｜Basic Usage https://tiptap.dev/docs/editor/markdown/getting-started/basic-usage ｜Whiteboard https://tiptap.dev/docs/editor/whiteboard/getting-started/overview
- Plate：https://github.com/udecode/plate ｜Markdown https://platejs.org/docs/markdown
- Lexical：https://github.com/meta/lexical ｜headless https://lexical.dev/docs/packages/lexical-headless ｜markdown https://lexical.dev/docs/packages/lexical-markdown ｜mdast https://lexical.dev/docs/packages/lexical-mdast
- MDXEditor：https://github.com/mdx-editor/editor ｜https://mdxeditor.dev/
- Vditor：https://github.com/Vanessa219/vditor/blob/master/README.md
- ByteMD：https://github.com/pd4d10/bytemd
- CodeMirror：https://github.com/codemirror/dev ｜https://codemirror.net/

**块应用**
- Logseq：https://github.com/logseq/logseq ｜Markdown/id:: https://github.com/logseq/docs/blob/master/pages/Markdown.md ｜DB 版变化 https://github.com/logseq/docs/blob/master/db-version-changes.md
- SiYuan：https://github.com/siyuan-note/siyuan ｜API https://github.com/siyuan-note/siyuan/blob/master/docs/API.md
- AFFiNE：https://github.com/toeverything/AFFiNE/blob/canary/README.md
- AppFlowy：https://github.com/AppFlowy-IO/AppFlowy

**画布 / 格式**
- Excalidraw：https://github.com/excalidraw/excalidraw/blob/master/README.md ｜组件 https://github.com/excalidraw/excalidraw/blob/master/packages/excalidraw/README.md
- tldraw：https://github.com/tldraw/tldraw ｜License https://tldraw.dev/community/license ｜Persistence https://tldraw.dev/docs/persistence ｜AI https://tldraw.dev/docs/ai
- JSON Canvas：https://jsoncanvas.org/spec/1.0/ ｜Apps https://jsoncanvas.org/docs/apps ｜https://github.com/obsidianmd/jsoncanvas
- Obsidian 块引用（`^id` 约定）：https://github.com/obsidianmd/obsidian-help/blob/master/en/Linking%20notes%20and%20files/Internal%20links.md

**底座 / 协议**
- remark：https://github.com/remarkjs/remark ｜mdast-util-to-markdown：https://github.com/syntax-tree/mdast-util-to-markdown
- MCP：https://modelcontextprotocol.io/docs/getting-started/intro

**仓库内**
- [docs/design.md](docs/design.md)（§10 白板原设计）｜[docs/design-config.md](docs/design-config.md)（MCP 工具名）｜[docs/design-knowledge.md](docs/design-knowledge.md)（白板文件化）｜[docs/validation-canvas.md](docs/validation-canvas.md)（结构化写入验证与失败教训）｜[docs/research-diagrams.md](docs/research-diagrams.md)（Excalidraw MCP 等先例）
