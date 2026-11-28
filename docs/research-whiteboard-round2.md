# 白板选型调研（第二轮）：Obsidian 外部接入 / BlockSuite / Notion 系成品编辑器

- 任务：回答boss「真的没有其他框架了吗 / Milkdown 太 raw / Obsidian 外部接入行不行」；日期：2026-11-25
- 方法：本机 `web_search` 走 DeepSeek 端点、当前 402 不可用 → 全部用 `web_fetch` 抓一手页面（GitHub 仓库原文、官方文档站、Obsidian 官方 help 仓库、npm registry、ungh.cc）。star/发布时间为 2026-11-25 采样，只作活跃度参考。
- 范围：只做选型，不改其他代码/文档；**本轮仍没有跑真机 demo**，所以「编辑器存盘会不会吃掉 `^id`」「Obsidian 会不会重排表格」这类结论一律标【待验证】。
- 约定：**【事实】** = 一手来源可查，链接在句末；**【建议】** = 我的判断。上一轮结论见 [docs/research-whiteboard.md](research-whiteboard.md)，本期不重复论证的部分直接引用。

---

## 0. 结论速览

### 0.1 两个推荐候选

| | 组合 | 一句话 | 主要代价 |
|---|---|---|---|
| **推荐 1**（默认） | **Milkdown Crepe 内嵌编辑 + `^id` 段尾块协议 + remark/mdast 服务端 + Obsidian 当「外部编辑器」** | 唯一同时满足五条件、还能借到 Obsidian 成熟度的组合；Milkdown 只当渲染/编辑引擎，成品感靠 Crepe | 要写块 id 插件；mermaid 插件版本落后；0-diff 需验收 |
| **推荐 2**（成熟度优先） | **BlockNote 内嵌编辑 + Block JSON 真源 + markdown 导出/镜像** | Notion 级交互与块 API 最成熟、license 干净；但 markdown 变成导出物 | 直接违反「markdown 真源」；无块引用；无 mermaid 内置 |

### 0.2 Obsidian 路线可行性（一句话）

**可行，且技术上很顺（vault 就是一个文件夹），但只能当「补充」，不能当「内嵌白板」。** 官方对外的接口只有四个：文件系统、URI 深链、CLI（必须开着 app）、Headless（只做 sync/publish）；客户端闭源、没有 Web/嵌入式 SDK。对我们的形态最值钱的两件事是：`^id` 块引用是它原生能力、`obsidian://open?...%23%5Eid` 能把「平台里的一个块」直接深链到 Obsidian 里打开。

### 0.3 「有没有比 Milkdown 更成熟、又满足五条的方案」→ 没有

更成熟的方案分两类，都不满足五条：① 成品应用（Obsidian / Logseq / SiYuan）——成熟度和块引用都有，但不可内嵌；② 成品编辑器库（BlockNote / Tiptap+UI / Plate）——可内嵌、交互成熟，但 markdown 是有损导出物、没有块引用、没有内置 mermaid。**两个集合的交集是空的。** 最接近的折中就是 §0.1 的推荐 1（引擎退到 Milkdown，成熟度用 Obsidian 和 Crepe 补）或推荐 2（放弃 markdown 真源换体验）。

---

## 1. Obsidian 外部接入

### 1.1 事实卡

1. **vault 就是文件夹。**【事实】官方定义：「A **vault** is a folder on your file system which contains notes and an `.obsidian` folder with Obsidian-specific configuration」；用 Dropbox/iCloud/OneDrive 这类文件级同步时，「your local vault acts as just another folder being monitored」（[Local and remote vaults](https://github.com/obsidianmd/obsidian-help/blob/master/en/Obsidian%20Sync/Local%20and%20remote%20vaults.md)）。→ 平台写 markdown 文件、Obsidian 打开同一个目录，这件事本身没有任何"导入/导出"环节。
2. **块引用 `^id` 是原生能力，且语法有硬约束。**【事实】简单段落：行尾空一格 + `^` + id；**结构化块（列表、引用、callout、表格）** id 要单独一行、前后各空一行；id 只允许 `A-Z a-z 0-9 -`（**不含下划线**）；引用写法 `[[2023-01-01#^37066d]]`，前面加 `!` 变成嵌入；官方警告「Block references are specific to Obsidian and not part of the standard Markdown format. Links containing block references won't work outside of Obsidian」；另有一条「We do not support links to specific parts of quotations, callouts, and tables」（整块可引用，块内部某一段不行）（[Internal links](https://github.com/obsidianmd/obsidian-help/blob/master/en/Linking%20notes%20and%20files/Internal%20links.md)）。
3. **URI scheme 有，且能深链到块。**【事实】`obsidian://open?vault=my%20vault&file=my%20note`；官方明确「With proper URI encoding, you can navigate to a heading or block within a note. `Note%23Heading` … `Note%23%5EBlock` would navigate to the block called "Block"」；还有 `new` action（`content` / `append` / `prepend` / `heading` / `overwrite`）和 `x-success` 回调（[Obsidian URI](https://github.com/obsidianmd/obsidian-help/blob/master/en/Extending%20Obsidian/Obsidian%20URI.md)）。→ 平台里的"块卡片"可以一键跳进 Obsidian 打开对应块。
4. **CLI 有，但它只是「遥控器」。**【事实】Obsidian 1.12.7+ 起提供官方 CLI（`obsidian read` / `append` / `search` / `backlinks` / `outline format=json` / `eval code=` / `dev:screenshot`）；但「Obsidian CLI requires the Obsidian app to be running」「The CLI connects to the running Obsidian instance」，定位是「controls the Obsidian desktop app from your terminal」（[Obsidian CLI](https://github.com/obsidianmd/obsidian-help/blob/master/en/Extending%20Obsidian/Obsidian%20CLI.md)）。→ 想"无头渲染/无头编辑"用它是不行的。
5. **Headless 有，但只覆盖 sync/publish。**【事实】`obsidian-headless`（open beta，`npm i -g obsidian-headless`）是独立客户端，「no desktop app required」，官方列的适用场景包括「Give agentic tools access to a vault without access to your full computer」；`ob sync-config` 支持 `--mode bidirectional|pull-only|mirror-remote` 和 `--conflict-strategy merge|conflict`；**必须订阅 Obsidian Sync**（[Obsidian Headless](https://github.com/obsidianmd/obsidian-help/blob/master/en/Extending%20Obsidian/Obsidian%20Headless.md)、[Headless Sync](https://github.com/obsidianmd/obsidian-help/blob/master/en/Obsidian%20Sync/Headless%20Sync.md)）。→ 单机场景用不上；多人/多端才需要，且要付费。
6. **冲突策略是"文本合并"而不是"块合并"。**【事实】Sync 对 markdown 用 Google diff-match-patch 合并，官方自己写「it may sometimes create duplicate text or formatting problems. You will need to fix these manually」；其他文件（含 `.canvas`）一律 last-write-wins；1.9.7 起可改为"生成冲突文件"（`xxx (Conflicted copy device-name YYYYMMDDHHMM).md`）（[Troubleshoot Obsidian Sync](https://github.com/obsidianmd/obsidian-help/blob/master/en/Obsidian%20Sync/Troubleshoot%20Obsidian%20Sync.md)）。
7. **闭源、无 Web 版、无嵌入 SDK。**【事实】下载页只有 Windows/macOS/Linux/iOS/Android，没有浏览器版（[Download](https://obsidian.md/download)）；ToS 明确「Any Software is licensed and not sold」「(iii) disassemble, reverse engineer or decompile … or otherwise attempt to discover the source code」，并禁止「(iv) access the Services or Software in order to develop a competing product or service; (v) use the Services or Software to provide a service for others」（[Terms of Service](https://obsidian.md/terms)）；License 概览也写「We own and reserve rights to our content, including text, images, and code in the app」（[License overview](https://obsidian.md/license)）。插件 API 存在，但插件只能在 app 内跑，且「Obsidian cannot reliably restrict plugins to specific permissions」，插件继承 app 权限（[Plugin security](https://github.com/obsidianmd/obsidian-help/blob/master/en/Extending%20Obsidian/Plugin%20security.md)）。
8. **商用免费（这点常被搞错）。**【事实】「Obsidian is free for all purposes, including personal, commercial, and non-profit use」；Commercial license 是**可选**的支持性付费，买了也没有功能差异（[License overview](https://obsidian.md/license)、[Commercial license](https://github.com/obsidianmd/obsidian-help/blob/master/en/Teams/Commercial%20license.md)）。→ boss自己装一份用来编辑，不构成采购问题。
9. **mermaid 是原生的。**【事实】「To add a Mermaid diagram, create a `mermaid` code block」，官方给了 flowchart/sequenceDiagram 例子（[Advanced formatting syntax](https://github.com/obsidianmd/obsidian-help/blob/master/en/Editing%20and%20formatting/Advanced%20formatting%20syntax.md)）。→ 我们「mermaid 代码块渲染成流程图」的要求，在 Obsidian 里零成本满足。
10. **官方自己下场做 agent 接入了。**【事实】官方发布 `obsidianmd/obsidian-skills`（Agent Skills 开放格式），包含 `obsidian-markdown` / `obsidian-bases` / `json-canvas` / `obsidian-cli` / `obsidian-headless` 等 skill，明确支持 Claude Code、Codex、Cursor、Gemini CLI 等（[Skills](https://github.com/obsidianmd/obsidian-help/blob/master/en/Extending%20Obsidian/Skills.md)）。→ 「让 agent 读写 Obsidian」这件事，官方已经在推标准做法。

### 1.2 四个接入面对照

| 接入面 | 能做什么 | 不能做什么 | 我们要付的成本 |
|---|---|---|---|
| 文件系统（vault 目录） | 平台全权读写 markdown；Obsidian 监听并展示 | 不知道对方是否正在编辑；无锁、无版本号 | 写冲突处理（mtime+hash 比对）、`.obsidian/` 必须 gitignore |
| URI 深链 | `obsidian://open?vault=…&file=board%23%5Eblk-12` 直接打开某块 | 只能"打开"，不能读内容、不能拿回编辑结果 | 前端一个链接拼接函数（几十行） |
| CLI（`obsidian`） | 读文件、追加、搜索、反链、大纲 JSON、截图 | 必须 app 在跑；无 headless 渲染 | 只在"boss本机"可用，不能进服务端流程 |
| Headless（`ob sync`） | 无 app 同步 vault（pull-only / mirror-remote） | 只同步，不编辑、不渲染；要 Sync 订阅 | 单机不需要；团队化才付 |

### 1.3 对「平台内嵌白板」意味着什么

**【建议】定位：补充，不是替代。** 具体三条：

1. **它是"人类高级编辑入口"，不是白板组件。** 平台该有的内嵌白板块（一块 = 一个 section + `^id`）照做；Obsidian 只是同一个 `board.md` 的另一个打开方式。boss想重度编辑/写长文时切过去，平台里看板、引用、agent 写入不受影响。
2. **`^id` 约定要一次定死，两边共用。** id 字符集必须收敛到 `[A-Za-z0-9-]`（Obsidian 硬约束，nanoid 默认字母表带 `_`，要换）；**代码块/mermaid 块的 `^id` 能否被 Obsidian 识别，官方文档没写（文档只列了列表/引用/callout/表格），必须实测**——这是本轮新增的**关键风险点**：如果代码块不能挂 `^id`，那"mermaid 块可被引用"就得改成"给 mermaid 外面套一个可引用的容器段"。
3. **法律上只能"用户自己装"。** ToS 禁止把 Software「make available for access by third parties」和「use the Services or Software to provide a service for others」。交付形态必须是"可选集成：检测到本机装了 Obsidian 就给一个『在 Obsidian 中打开』按钮"，不能打包/内嵌/代跑。这条要在 TD 里写死。

---

## 2. BlockSuite / AFFiNE

### 2.1 事实卡

1. **设计上就是"可嵌入的编辑器工具包"，不是整应用。**【事实】「BlockSuite is a toolkit for building editors and collaborative applications」，所有组件（含 `PageEditor` / `EdgelessEditor`）都是原生 web components、框架无关；架构类比「Monaco Editor 之于 VSCode」，且明确「BlockSuite is not automatically generated based on the AFFiNE codebase」（[README](https://github.com/toeverything/blocksuite)）。接入方式 `npm i @blocksuite/presets @blocksuite/blocks @blocksuite/store`，`new PageEditor(); editor.doc = doc`（[quick-start](https://github.com/toeverything/blocksuite/blob/master/packages/docs/guide/quick-start.md)）。
2. **License：MPL-2.0。**【事实】README License 段落写 MPL 2.0（[README](https://github.com/toeverything/blocksuite)）。MPL 是文件级 copyleft，改了的文件要开源，链接使用不传染——对我们比 AGPL 友好得多。
3. **块模型与块 id：有，且是 CRDT 原生。**【事实】`doc.addBlock(flavour, props, parentId, index)` / `doc.getBlockById(id)` / `doc.updateBlock` / `doc.deleteBlock`；每个块有 `flavour`（如 `affine:paragraph`）与 id；底层 `@blocksuite/store` 建在 Yjs 上（[Working with Block Tree](https://github.com/toeverything/blocksuite/blob/master/packages/docs/guide/working-with-block-tree.md)、[README](https://github.com/toeverything/blocksuite)）。→ 块 id 是**内存/快照里**的稳定标识，落 markdown 就没有了。
4. **markdown 导入导出：有 adapter，但没有"无损"承诺。**【事实】`MarkdownAdapter` 走 `Snapshot`（块树 JSON 序列化）做桥，配 `ASTWalker`（快照 ↔ Markdown AST）——文档只讲怎么用，没有任何 round-trip 无损声明（[Adapter](https://github.com/toeverything/blocksuite/blob/master/packages/docs/guide/adapter.md)）。
5. **块引用：没有段落级引用。**【事实】仓库里块模型只有 attachment/bookmark/code/database/divider/edgeless-text/embed/frame/image/latex/list/note/paragraph/root/surface-ref；"引用"相关只有 `embed-synced-doc` / `embed-linked-doc`（文档级嵌入）和 rich-text 里的 inline `reference-node`（[model/src/blocks](https://github.com/toeverything/blocksuite/tree/master/packages/affine/model/src/blocks)）。→ 我们要求的"引用某一段/某张表/某段 mermaid"，它没有对应概念。
6. **mermaid：BlockSuite 本体没有，AFFiNE 前端有。**【事实】BlockSuite 仓库文件树（3039 个文件）里没有任何 mermaid 相关文件，`@blocksuite/blocks@0.19.5` 的 dependencies/peerDependencies 里也没有 mermaid；AFFiNE 仓库里有 `frontend/core/src/modules/mermaid/`、`view-extensions/code-block-preview/mermaid-preview.ts`（[AFFiNE tree](https://github.com/toeverything/AFFiNE/tree/canary/packages/frontend/core/src/modules/mermaid)）。→ mermaid 是 app 层扩展，拿 BlockSuite 得自己再写一遍。
7. **⚠️ 最关键：这个库事实上已经停更，因为代码并回了 AFFiNE。**【事实】官方公告《Announcement: The Evolution of BlockSuite》：「we have made the decision to merge BlockSuite's codebase into AFFiNE … we will extract and rebuild the core elements of BlockSuite into a new, independent project」（2024-12-25 发布，2025-03-16 关闭）；README 顶部至今挂着「This repository will undergo major changes, so we will suspend accepting PRs」（[issue #9045](https://github.com/toeverything/blocksuite/issues/9045)、[README](https://github.com/toeverything/blocksuite)）。
8. **npm 侧的证据完全对得上。**【事实】`@blocksuite/blocks` 与 `@blocksuite/presets` 的 latest 都停在 **0.19.5 / 2024-12-19**；`@blocksuite/store` latest = 0.22.4 / 2025-07-01；`canary` 标签停在 `0.0.0-canary-20250316001624`（与公告关闭同日）；而 quick-start 教的是「装 `@canary`，每天随 master 发版」（[npm @blocksuite/blocks](https://www.npmjs.com/package/@blocksuite/blocks)、[npm @blocksuite/store](https://www.npmjs.com/package/@blocksuite/store)、[quick-start](https://github.com/toeverything/blocksuite/blob/master/packages/docs/guide/quick-start.md)）。→ 按官方文档装，装到的是 2025-03 的快照。
9. **AFFiNE 本体是整应用。**【事实】AFFiNE CE = MIT、可 Docker 自托管、文档与画布融合；上游是 BlockSuite + y-octo/OctoBase（Yjs CRDT）+ 本地优先数据库，存储不是 markdown 文件（[AFFiNE README](https://github.com/toeverything/AFFiNE/blob/canary/README.md)）。

### 2.2 结论

**【建议】不作为候选（内嵌和整应用两条路都否）。** 理由排序：

1. **可持续性**：一个"停更 20 个月、官方让 PR 停摆、并在抽新项目"的框架，不能当平台底座；新项目目前还没落地成可用的 npm 包（这点本轮没查到发布，属未知）。
2. **它缺我们最硬的两条**：markdown 真源（adapter 无损未承诺）、段落级块引用（只有文档级 embed）。
3. **就算用它，收益也拿不到**：它最有价值的能力是"块 + 画布二合一"，而boss已经明确放弃无限画布。

> 一句话：BlockSuite 是"上一代答案"，它的思路（块树 + 稳定 id + snapshot）值得抄，代码不该抄。

---

## 3. 其他 Notion 风格开源编辑器（只看成品度）

### 3.1 事实卡

**BlockNote** — 最"开箱即用"的库
- 【事实】块模型 `Block {id, type, props, content, children}`，官方写「a block will keep the same ID from when it's created until it's removed」；表格/多列有专门结构（[Document Structure](https://www.blocknotejs.org/docs/foundations/document-structure)）。
- 【事实】格式表里 **Markdown 导入/导出双向标 (lossy)**，官方建议「use BlockNote JSON (`editor.document`) for storing your documents」；markdown 解析器只覆盖 CommonMark + GFM 子集，超出部分建议自己转 HTML 再喂 `tryParseHTMLToBlocks`（[Format Interoperability](https://www.blocknotejs.org/docs/foundations/supported-formats)）。
- 【事实】活跃：`@blocknote/core` 0.57.0 / 2026-10-30；10.4k star；core 是 MPL-2.0，`xl-*` 是 GPL-3.0 / 付费（上一轮已核）。
- 【建议】交互和块 API 是这批里最成熟的，**但它把「markdown 真源」这条路堵死了**，且没有块引用、没有内置 mermaid。

**Tiptap + UI Components** — 生态最大、但有付费墙
- 【事实】`@tiptap/core` 3.35.0 / 2026-11-20，39.1k star，核心 MIT；Markdown 扩展**仍是 Beta**，官方列限制：注释不支持、表格单元格只能一个子节点（[Markdown](https://tiptap.dev/docs/editor/markdown)）。
- 【事实】官方 UI 组件库 `ueberdosis/tiptap-ui-components` 是 **MIT**，含 React 组件、primitives 和免费模板，用 `npx @tiptap/cli` 装（[repo](https://github.com/ueberdosis/tiptap-ui-components)、[README](https://github.com/ueberdosis/tiptap-ui-components/blob/main/README.md)）。
- 【事实】**但"Notion-like template"在官方模板页上标的是 Paid**；免费模板只有 "Simple editor template"（[Templates](https://tiptap.dev/templates)）。
- 【建议】如果愿意买模板/自己拼 UI，它是"最成熟且可内嵌"的一档；风险是 markdown 扩展 Beta + 块 id 要自己写 tokenizer（上一轮结论）。

**Plate** — 最接近"Notion 成品"的开源模板，但仍是模板
- 【事实】MIT；16.7k star；`@platejs/core` 53.5.2 / 2026-10-30，很活跃（[repo](https://github.com/udecode/plate)）。
- 【事实】官方维护 `templates/plate-playground-template`（Next.js 16 + shadcn/ui + Plate AI，`npx shadcn@latest add @plate/ai` 安装），定位是"模板"而非"组件包"（[README](https://github.com/udecode/plate/blob/main/templates/plate-playground-template/README.md)）。
- 【建议】观感最像 Notion、license 最干净；代价是"复制模板进自己仓库"，后续升级靠自己跟。

**Novel** — 已停更的 demo
- 【事实】Apache-2.0；自称「An open-source Notion-style WYSIWYG editor with AI-powered autocompletions」，技术栈 Next.js + Tiptap + OpenAI + Vercel Blob，是一个可一键部署的**应用模板**；npm `novel` 最新 1.0.2 / **2025-01-18**，仓库最后 push 也是 2025-01（[README](https://github.com/steven-tey/novel)）。
- 【建议】不选：停更 22 个月、绑定 Vercel Blob、无块 id/引用/渲染 mermaid。

**Editor.js** — 老牌块编辑器，但模型对不上
- 【事实】Apache-2.0；32k star；`@editorjs/editorjs` 2.31.7 / 2026-09-17，仍在维护；「Editor.js is a Block-Styled editor. Blocks are structural units … Each Block is represented by Plugin」，`editor.save()` 输出 blocks JSON（[README](https://github.com/codex-team/editor.js)）。
- 【建议】不选：插件生态老、块是扁平结构（不嵌套）、没有 markdown 存储、没有引用机制；观感也比 Notion 系老一代。

**AppFlowy Editor** — 技术栈不匹配
- 【事实】「A highly customizable rich-text editor for **Flutter**」；`flutter pub add appflowy_editor`；**双许可 AGPL-3.0 / MPL-2.0**；仓库 694 star，最后 push 2026-08（[README](https://github.com/AppFlowy-IO/appflowy-editor)、[LICENSE](https://github.com/AppFlowy-IO/appflowy-editor/blob/main/LICENSE)）。
- 【建议】不选：Dart/Flutter，进不了我们的 Web 前端；且要选 MPL 分支才敢用。

**Milkdown（对照基线）**
- 【事实】`@milkdown/core` 7.23.0 / 2026-10-27，MIT，12.1k star；Crepe 是官方成品编辑器（toolbar/slash menu 等）。
- 【事实】**mermaid 靠 `@milkdown/plugin-diagram`，latest 7.7.0 / 2025-03-30**，比 core 落后 8 个月（[npm](https://www.npmjs.com/package/@milkdown/plugin-diagram)）。
- 【建议】这就是boss觉得"raw"的根因：**它给的是框架 + 一个编辑器，不是一整套 Notion 观感**；但"raw"是 UI 层问题，不是能力问题——Crepe 本身已经是成品编辑器。

### 3.2 成品度一句话排序（主观，按"装完就有多少东西"）

`Obsidian` ≫ `Tiptap Notion-like 模板（付费）` > `BlockNote` ≈ `Plate playground 模板` > `Milkdown Crepe` > `AppFlowy Editor（Flutter）` > `Editor.js` > `Novel（停更）`

---

## 4. 五条件横向对比

### 4.1 主表

判据：① 段落级块 ② 块可被引用 ③ mermaid ④ markdown（文件）真源 ⑤ 可内嵌。

| 候选 | ①段落级块 | ②块引用 | ③mermaid | ④md 真源 | ⑤可内嵌 | License | 近期发布 | 成品度 |
|---|---|---|---|---|---|---|---|---|
| **Obsidian** | ✅（块引用就是它的原生概念） | ✅ `[[note#^id]]` / `![[…]]` | ✅ 原生（mermaid 代码块直接渲染） | ✅ vault = md 文件夹 | ❌ 无 Web/无 SDK | 专有（商用免费） | 1.12.x | ★★★★★ |
| **Milkdown + Crepe** | ✅（PM 节点 = 段/表/代码） | ❌ 要自建（`^id` 语法 + 反链索引） | ⚠️ `plugin-diagram` 7.7.0，落后 8 个月 | ✅ remark↔PM 双向 | ✅ web component/React/Vue | MIT | 7.23.0 / 10-27 | ★★★☆ |
| **BlockNote** | ✅（含嵌套/表格） | ❌ 无引用概念（id 只在 JSON 内稳定） | ❌ 无内置 | ❌ md 双向 lossy，官方推荐 JSON | ✅ React | MPL-2.0（xl=GPL/付费） | 0.57.0 / 10-30 | ★★★★☆ |
| **Tiptap + UI Components** | ✅ | ❌ 要自建 tokenizer | ⚠️ 有 Paid "Diagrams"、开源侧要自己接 | ⚠️ Markdown 扩展 Beta | ✅ 框架无关 | MIT 核心（模板 Paid） | 3.35.0 / 11-20 | ★★★★（买了模板 ★★★★★） |
| **Plate** | ✅ | ❌ | ❌ 未见内置 | ⚠️ `@platejs/markdown` 双向，但"真源"未验证 0-diff | ✅ React | MIT | 53.5.2 / 10-30 | ★★★★（模板） |
| **Novel** | ✅ | ❌ | ❌ | ❌ | ⚠️ 是 app 模板不是库 | Apache-2.0 | 停更 2025-01 | ★★ |
| **Editor.js** | ✅（扁平块） | ❌ | ❌ | ❌ JSON | ✅ vanilla | Apache-2.0 | 2.31.7 / 09-17 | ★★★ |
| **AppFlowy Editor** | ✅ | ❌ | ❌ | ❌ JSON | ❌ Flutter | AGPL-3.0 / MPL-2.0 | push 2026-08 | ★★ |
| **BlockSuite/AFFiNE** | ✅ | ⚠️ 仅文档级 embed | ❌（AFFiNE 层才有） | ❌ Yjs/JSON | ⚠️ 能嵌但包停更 | MPL-2.0 | 0.19.5 / 2024-12 | ★★★（停更） |

**一句话读表**：②列只有 Obsidian 有 ✅；④列只有 Obsidian 和 Milkdown 有 ✅；⑤列只有 Obsidian 是 ❌。**这就是全部结论。**

### 4.2 三个候选组合（各自缺哪条）

**组合 1（= 推荐 1）：Milkdown Crepe + `^id` + remark/mdast + Obsidian 外部编辑**
- 组成：`board.md` 单文件真源；编辑器 = Crepe（MIT）；块 id = 段尾 `^id`（`[A-Za-z0-9-]`，平台分配）；服务端 = remark/mdast 块级读写；mermaid = `plugin-diagram` 或自写 30 行 node view；Obsidian 以同一目录打开同一份 md，用 `obsidian://open?…%23%5Eid` 从平台深链到块。
- 五条：①✅ ②✅（平台渲染 + Obsidian 原生） ③✅ ④✅ ⑤✅ → **全过**。
- 缺：**没有一条硬缺**；软缺是"UI 观感不如 Notion"（靠 Crepe + 主题补）、"`^id` 插件要自己写"。

**组合 2（= 推荐 2）：BlockNote + JSON 真源 + markdown 导出 + Obsidian 只读镜像**
- 组成：`board.json` 真源；每次保存导出 `board.md`（lossy）给 git/人读/Obsidian 看；块 API 走 `@blocknote/server-util`。
- 五条：①✅ ②❌ ③❌ ④❌ ⑤✅ → **缺 3 条**（引用、mermaid、md 真源）。
- 适用：boss最终认定"编辑体验 > markdown 真源"。

**组合 3（纯 Obsidian 路线）：vault 当白板目录 + 平台只做块渲染/引用/agent 写入**
- 组成：不写内嵌编辑器，平台里点"编辑"直接 `obsidian://open`；平台自己渲染块卡片、反链、mermaid。
- 五条：①✅ ②✅ ③✅ ④✅ ⑤❌ → **缺"可内嵌"**。
- 适用：如果boss本人就是 Obsidian 重度用户、且能接受"白板永远在另一个窗口里编辑"。**这不满足"平台内嵌白板"的目标形态，只能当过渡或补充。**

---

## 5. 明确结论与代价

### 5.1 结论

1. **没有比 Milkdown 更成熟、同时满足五条的框架/库。** 更成熟的三条路都不能内嵌（Obsidian/Logseq/SiYuan），能内嵌的三条路都不满足 markdown 真源 + 块引用（BlockNote/Tiptap+/Plate）。这不是"还没找到"，而是**这个交集在产品上还不存在**——块引用目前只有"整应用"实现了，因为反链索引需要全库视图。
2. **Obsidian 是"补充"，而且是性价比最高的一块补充**：`^id` 语义、mermaid、成熟编辑器三样白送；代价只是"多装一个 app + 冲突靠文件比对"。
3. **Milkdown 的"raw"是观感问题，不是能力问题。** 换 Crepe + 一套主题 + slash menu/drag handle，能消掉大部分"raw"；真要 Notion 级手感，代价是放弃 markdown 真源（组合 2）。

### 5.2 每条路的代价（写进 TD 用）

| 选择 | 一次性成本 | 持续成本 | 最坏情况 |
|---|---|---|---|
| 组合 1 | 块 id remark 插件 + Crepe 主题 + mermaid 视图（约 3–5 人日）+ 1–2 天验证 | 每次 Milkdown 大版本升级要回归 `^id` 保留 | mermaid 插件长期落后 → 自己维护一个 30 行 node view（可接受） |
| 组合 1 + Obsidian | 加"检测 Obsidian / 拼 URI / 冲突提示"（约 1 人日） | boss机器上多一个 app；`.obsidian/` 要 gitignore | 代码块 `^id` 不被识别 → mermaid 块降级为"不可引用"，改套容器段 |
| 组合 2 | BlockNote 接入 + server-util(JSDOM) + md 导出（约 2–3 人日） | 两套真相（JSON/md）长期漂移；md 永远有损 | boss某天要求"md 里也得能引用块" → 回退到组合 1 |
| 组合 3 | 几乎为 0 | 平台不能内嵌编辑，用户体验割裂 | 目标形态（内嵌白板）直接失败 |

### 5.3 我这轮改变了什么判断

上一轮把「块 id」当成最大难点；这一轮看完 Obsidian 的文档，**难点其实转移了**：
- 块 id 语法不是难点（Obsidian 已经定义了，照抄即可，含"结构化块单独一行"的规则）；
- 真正的难点是 **① 编辑器保存时保住 `^id`（Milkdown 插件）**、**② 代码块/mermaid 块能不能挂 id（未知）**、**③ 反链索引谁维护（平台侧，不是编辑器）**。

---

## 6. 待验证清单（本轮新增，1–2 天可跑完）

1. **代码块 / mermaid 块加 `^id` 后，Obsidian 是否识别为可引用块**（官方文档只列了列表/引用/callout/表格）。不识别 → 方案改成"mermaid 外面套容器段"。
2. **Obsidian 打开一个外部被改过的 `board.md`，是否即时刷新、会不会在保存时整体重排**（表格对齐、列表符号、frontmatter 顺序）。
3. **Crepe 存盘是否保住 `^id`**（上一轮 T1/T3 未做，仍是头号验证项）。
4. **`@milkdown/plugin-diagram` 7.7.0 能否配 7.23.0 core**；不行就自写 node view。
5. **`obsidian://open?path=` 在中文路径 / 空格路径下的编码**（我们的需求目录名是中文）。

---

## 7. 来源清单（均于 2026-11-25 抓取）

**Obsidian（官方）**
- 块引用 / 内部链接：https://github.com/obsidianmd/obsidian-help/blob/master/en/Linking%20notes%20and%20files/Internal%20links.md
- URI scheme：https://github.com/obsidianmd/obsidian-help/blob/master/en/Extending%20Obsidian/Obsidian%20URI.md
- CLI：https://github.com/obsidianmd/obsidian-help/blob/master/en/Extending%20Obsidian/Obsidian%20CLI.md
- Headless / Headless Sync：https://github.com/obsidianmd/obsidian-help/blob/master/en/Extending%20Obsidian/Obsidian%20Headless.md ｜ https://github.com/obsidianmd/obsidian-help/blob/master/en/Obsidian%20Sync/Headless%20Sync.md
- vault 定义与文件级同步：https://github.com/obsidianmd/obsidian-help/blob/master/en/Obsidian%20Sync/Local%20and%20remote%20vaults.md
- 冲突处理：https://github.com/obsidianmd/obsidian-help/blob/master/en/Obsidian%20Sync/Troubleshoot%20Obsidian%20Sync.md
- 插件权限模型：https://github.com/obsidianmd/obsidian-help/blob/master/en/Extending%20Obsidian/Plugin%20security.md
- 官方 Agent Skills：https://github.com/obsidianmd/obsidian-help/blob/master/en/Extending%20Obsidian/Skills.md ｜ https://github.com/obsidianmd/obsidian-skills
- mermaid：https://github.com/obsidianmd/obsidian-help/blob/master/en/Editing%20and%20formatting/Advanced%20formatting%20syntax.md
- License / ToS / 下载平台：https://obsidian.md/license ｜ https://obsidian.md/terms ｜ https://obsidian.md/download
- 商用许可（可选）：https://github.com/obsidianmd/obsidian-help/blob/master/en/Teams/Commercial%20license.md

**BlockSuite / AFFiNE**
- README（MPL-2.0、组件库定位、PR 停摆警告）：https://github.com/toeverything/blocksuite
- 《The Evolution of BlockSuite》公告：https://github.com/toeverything/blocksuite/issues/9045
- quick-start（canary 安装）：https://github.com/toeverything/blocksuite/blob/master/packages/docs/guide/quick-start.md
- 块树 API：https://github.com/toeverything/blocksuite/blob/master/packages/docs/guide/working-with-block-tree.md
- Adapter（Snapshot ↔ Markdown）：https://github.com/toeverything/blocksuite/blob/master/packages/docs/guide/adapter.md
- 块模型清单：https://github.com/toeverything/blocksuite/tree/master/packages/affine/model/src/blocks
- AFFiNE README（MIT CE、Yjs/OctoBase）：https://github.com/toeverything/AFFiNE/blob/canary/README.md
- AFFiNE mermaid（app 层）：https://github.com/toeverything/AFFiNE/tree/canary/packages/frontend/core/src/modules/mermaid
- npm 停更证据：https://www.npmjs.com/package/@blocksuite/blocks ｜ https://www.npmjs.com/package/@blocksuite/store

**编辑器**
- BlockNote 数据结构：https://www.blocknotejs.org/docs/foundations/document-structure
- BlockNote 格式互操作（md lossy）：https://www.blocknotejs.org/docs/foundations/supported-formats
- Tiptap Markdown（Beta + 限制）：https://tiptap.dev/docs/editor/markdown
- Tiptap 模板（Notion-like = Paid）：https://tiptap.dev/templates
- Tiptap UI Components（MIT）：https://github.com/ueberdosis/tiptap-ui-components/blob/main/README.md
- Plate：https://github.com/udecode/plate ｜ playground 模板：https://github.com/udecode/plate/blob/main/templates/plate-playground-template/README.md
- Novel：https://github.com/steven-tey/novel
- Editor.js：https://github.com/codex-team/editor.js
- AppFlowy Editor（Flutter + 双许可）：https://github.com/AppFlowy-IO/appflowy-editor/blob/main/README.md
- Milkdown：https://github.com/Milkdown/milkdown ｜ mermaid 插件：https://www.npmjs.com/package/@milkdown/plugin-diagram

> 说明：`npmjs.com` 页面在本机被 403（脚本抓取被拦），所有版本号/发布时间均取自 `registry.npmjs.org` 的 JSON（如 `https://registry.npmjs.org/@blocksuite/blocks/latest`），npm 链接只是给人点的入口。

**仓库内**
- [docs/research-whiteboard.md](research-whiteboard.md)（第一轮结论：方案 A / 两个坑 / 验收指标）｜[docs/design-whiteboard.md](design-whiteboard.md)（已定的块粒度与形态）｜[docs/validation-canvas.md](validation-canvas.md)（删块级联清理的教训）
