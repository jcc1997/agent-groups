# 架构图工具与规范选型（调研）

- 日期：2026-11-22
- 范围：只回答一件事——**我们这些中文 Markdown 文档里的架构图，用什么画、怎么管、怎么出 PNG**
- 现状基线：`docs/diagrams/` 下 12 张手写 SVG + headless Chrome 截图（PNG 为 2x，约 3400px 宽）
- 约束：本地单机、不依赖云服务、中文优先、图源要能进版本管理并快速迭代、最终以 PNG 在对话里展示
- 说明：本报告所有事实性结论都附了来源链接（见各节与 §7）。受本调研沙箱限制（Chrome 无法创建 user-data-dir、外网 curl 被重置），**没有做本机渲染实测**；动手前建议先跑一次 30 分钟 spike（见 §6）。

---

## 0. 结论速览

**首选：把图源换成文本（默认 Mermaid），用我们已有的 headless Chrome 出 2x PNG；架构类「海报图」继续手写 SVG 但先抽组件库；D2 只作为第二工具，在需要分组/图标/更强布局时用。**

三条最重要的对比结论：

1. **「全量换自动布局」是伪命题。** 我们现在的 12 张图是「一图一议、文字密度高」的说明型海报（618 个 `<text>`，平均每张 51 行；比如 `arch4.svg` 79 行、`delivery-flow.svg` 81 行）。自动布局工具（Mermaid / D2 / PlantUML）会把长中文标签撑成很宽的盒子、把层级压扁，还会因为换行改变整张图。正确切分是：**结构规整的流程/时序/状态图交给文本工具，信息密集的架构海报继续手写但组件化**。
2. **C4 的「正统实现」现在都不便宜。** Structurizr 要 Java/Docker，导出 PNG/SVG 还要额外用 Playwright 下 Chromium（官方明确预构建 Docker 镜像里没有这个功能）；C4-PlantUML 要 Java + GraphViz 且方向要靠 `Lay_*` 手调；Mermaid 自带 C4 被官方标注为 *experimental*，布局靠语句书写顺序。我们目前并不需要「一份模型出多张一致视图」，**先按 C4 的层级概念组织图，不要为 C4 引入重型工具链**。
3. **本地约束下，AI 画图工具基本全军覆没。** Eraser / Napkin / Mermaid Chart AI / Excalidraw+ AI / GitDiagram 都是云服务；能本地跑的 MCP（draw.io、Structurizr、mermaid-mcp、d2mcp、aws-diagram-mcp、excalidraw）确实存在，但每一个都要多一层运行时（Node+Puppeteer / Java+Docker / Python+Graphviz / Go 二进制 / 浏览器）。对「一个月改十几张文档图」这件事，**自己写文本源 + 一个 60 行渲染脚本，比接 MCP 更薄**。

**建议先改的一步（不是先选工具）**：把「图源 + 一条命令出 PNG」的环闭合。建 `docs/diagrams/src/` + `docs/diagrams/render.mjs`（复用现有 Chrome），先把 `flow-send` / `flow-recv` / `room-sequence` 三张迁成 Mermaid，验收标准是「改一个标签 → 新 PNG ≤ 5 秒、diff 看得懂」。跑通后再决定其余 9 张怎么走。

---

## 1. 我们现在的做法与痛点（事实）

| 项 | 现状 |
|---|---|
| 图源 | `docs/diagrams/*.svg`，12 张（架构/海报 5 张：`arch-room` `arch3` `arch4` `architecture` `delivery-flow`；流程/时序 7 张：`flow` `flow-send` `flow-recv` `room-sequence` `room-bus` `room-anatomy` `two-scenarios`） |
| 手工程度 | 618 个 `<text>`（平均 51/张）、184 个 `<rect>`、128 个 `<path>`，**每个元素都写死绝对坐标和字号** |
| 字体 | 618 处 `font-family="PingFang SC"` 硬编码在元素上 |
| 配色 | 复用 8 个主色（`#14161b` `#3c414d` `#6d7280` `#2f5bdb` `#ffffff` 等），但也是逐元素硬编码 |
| 出图 | PNG 3400×2120 一类（`arch-room.png` 3400×2120，`flow.png` 3200×1960），即 2x；PNG 与 SVG 时间戳基本同秒，说明是临时命令截的 |
| 自动化 | **仓库里没有渲染脚本**（grep 无 `.svg` 相关脚本），PNG 是产物、命令没进仓库 |
| 消费方式 | 12 张图在 Markdown 里**没有任何引用**（grep 无 `*.png` / `diagrams/` 引用），实际用途就是「贴到对话里给人看」 |
| 既有资产 | `spike/canvas/PROTOCOL.md` 验证过：模型能稳定写出节点 + 坐标的 JSON（8/8 一次成 JSON、7/8 过全部校验），**但删节点会漏删边**。结论：模型擅长给「有什么 + 大概放哪」，不擅长「布线/边一致性」 |

痛点换算成成本：

- 改一个盒子里的文案，要把同组后续元素的 `y` 全部重算；图越大越不敢改（`arch4`、`delivery-flow` 已经 80 行文本）。
- 想小步迭代（「把这条线去掉」「把这个框拆成两个」）没有中间态可复现，只能重截。
- 12 张图各写各的，样式靠复制粘贴，改一次视觉规范要改 618 个属性。
- 出图命令不在仓库 → 换台机器/换个人就重现不了。

**值得保留的**：2x PNG（对话里够清晰）、`PingFang SC` 中文排版、浅灰底 `#f5f6f8`、蓝/灰/暖三种语义色、标题+副标题（副标题明确「这张图不画什么」）的表达方式。这些都要进新方案，不能因为换工具丢掉。

---

## 2. 候选清单

### 2.1 图形语言 / 工具

#### Mermaid（首选默认）

- 官网：<https://mermaid.js.org/>；文档站当前版本 12.3.0。
- 事实：
  - 文本语法 → SVG/PNG；GitHub、GitLab 的 Markdown 原生渲染 mermaid 代码块（[GitHub 文档](https://docs.github.com/en/get-started/writing-on-github/working-with-advanced-formatting/creating-diagrams)、[GitLab 文档](https://docs.gitlab.com/user/markdown/)）；**VS Code 1.121 起 Markdown 预览、notebook、聊天内置 Mermaid 渲染**（[release notes](https://code.visualstudio.com/updates/v1_121)）——本地改图预览零插件。
  - 布局：v12.0.0 起 **ELK 内置并成为默认**（取代 dagre），另有 dagre / cose-bilkent / tidy-tree 可选（[layout 文档](https://mermaid.js.org/config/layouts.html)）。这是 2026 年一次重要升级，布局质量比老版本明显好。
  - 中文：文字由浏览器排版，只要把 `themeVariables.fontFamily` 设成系统字体（如 `PingFang SC`）就走系统字体，一般不会出现 tofu（[theming 文档](https://mermaid.js.org/config/theming.html)）；字体名用英文，别塞中文。
  - 中文最省事的一条路：我们已有 Chrome，直接截图 HTML，不需要额外字体文件。
- 代价：自动布局对「长标签/大段正文」不友好；`architecture-beta` 是 beta；图内不能自由摆位（只有 `architecture-beta` 的 align 和 flowchart 的 subgraph 能有限控制）。
- 结论：**默认图源**，覆盖流程/时序/状态/ER/简单架构。

#### Mermaid C4（不选）

- 文档：<https://mermaid.js.org/syntax/c4.html>
- 事实：官方写「**This is an experimental diagram for now**」；支持 5 种（Context/Container/Component/Dynamic/Deployment）；**布局不是全自动的，靠调整语句顺序来移动图形**，`Lay_*` 明确不做；sprite / tags / link / Legend 都不支持；元素文字自动换行到 v11.17.1 才有。
- 结论：语法虽兼容 C4-PlantUML，但**排布不可控**，画我们这种中文长描述会很难看。要 C4 语义时不要用它。

#### Mermaid architecture-beta（有限用）

- 文档：<https://mermaid.js.org/syntax/architecture.html>
- 事实：v11.1.0+ 引入，官方标注 **beta（语法可能破坏性变更）**；有 group / service / junction / 四向端口边、`align row|column`、fcose 布局、可调 `nodeSeparation` 等；内置图标只有 5 个（cloud/database/disk/internet/server），要更多得注册 iconify 图标包（离线需自带图标包）。
- 已知坑：同类节点拓扑相同会被布局压到同一坐标重叠（官方 issue #6120），文档建议用 `align` 规避。
- 结论：适合「服务 + 资源分组」的简单图，**不能当 C4 用**；如果用它，图标包要么自带要么别用图标。

#### D2（第二工具 / 架构图备选）

- 官网：<https://d2lang.com/>；文档：布局 <https://d2lang.com/tour/layouts>、导出 <https://d2lang.com/tour/exports>、字体 <https://d2lang.com/tour/fonts>、安装 <https://d2lang.com/tour/install>。
- 事实：
  - 单二进制、可完全本地运行；**PNG 导出「no external dependencies」，由 D2 自己渲染，不需要 headless 浏览器**（官方 exports 文档原话），也支持 SVG/PDF/PPTX/GIF/ASCII。
  - 布局引擎：dagre（默认）、ELK、TALA；**TALA 2026-09 开源、MPL-2.0，D2 v0.9.0 起内置**，是为软件架构图设计的正交布局，支持 `top`/`left` 锁坐标 + 其余自动布局的混合模式（[官方博客](https://d2lang.com/blog/tala-is-open-source/)）。
  - 跟我们的场景强相关的官方判断：TALA 的定位就是「**agent 适合在 2D 空间里摆点，布线仍然交给布局引擎**」——这跟我们 `spike/canvas` 的结论（模型会写坐标、但删节点漏边）完全一致。
  - C4：v0.7 起补齐了 `suspend`（一份模型多视图）、markdown 标签、`c4-person`、C4 theme、`d2-legend`（[官方博客](https://d2lang.com/blog/c4)）。不是 `C4Context` 这种 DSL，但表达 C4 的概念够用。
  - 中文：**默认字体 Source Sans Pro 没有 CJK**，必须用 `--font-regular/--font-bold/--font-semibold/--font-italic` 指向 `.ttf` 字体文件（官方 fonts 文档）；macOS 的 PingFang 是 `.ttc`，D2 只吃 `.ttf`，得额外带一个 Noto Sans SC `.ttf`。
  - 生态：VS Code 扩展、`d2 watch` 预览、playground 在线（非必需）；LLM 训练语料远少于 Mermaid，agent 生成成功率会低一些；有社区 `d2mcp`（Go）。
- 结论：**架构层次图/需要图标和分组时的第二工具**；它最大的增量价值是 TALA + 锁坐标，恰好补「模型会摆点、不会布线」。

#### PlantUML + C4-PlantUML（不选）

- 官网：<https://plantuml.com/>；C4 库：<https://plantuml.com/stdlib>（stdlib 内置 `C4` 库，源自 [C4-PlantUML](https://github.com/plantuml-stdlib/C4-PlantUML)）。
- 事实：本地跑要 Java（`java -jar plantuml.jar`），部分图型要 GraphViz（[starting](https://plantuml.com/starting)）；中文靠 `skinparam defaultFontName` + 系统字体，官方字体页给了 CJK 示例（[font](https://plantuml.com/font)）；C4-PlantUML 有 Lay_* 布局提示、sprite、标签体系，是「最正统的 C4 画法」。
- 代价：双运行时（Java + GraphViz）、渲染慢、字体/宽度测量在 CJK 下偶有偏差、布局仍然要写方向提示；我们 12 张图里没有一张必须用它。
- 结论：**不选**。若将来真的要做严格 C4 且不接受 Structurizr，再回来看 C4-PlantUML。

#### Structurizr DSL + Structurizr Lite（现在不选）

- 官网：<https://structurizr.com/>；文档：<https://docs.structurizr.com/>；导出：<https://docs.structurizr.com/export>；本地版：[local](https://docs.structurizr.com/local)；PNG/SVG 导出：<https://docs.structurizr.com/export/png-and-svg>；AI/MCP：<https://docs.structurizr.com/ai/mcp>。
- 事实：
  - 真正的「模型驱动」：一份 DSL 定义系统/容器/组件/关系与多张视图，视图一致性天然保证；DSL 支持 ADR（[dsl/adrs](https://docs.structurizr.com/dsl/adrs)）。
  - `export` 可导出 PlantUML / C4-PlantUML / Mermaid / WebSequenceDiagrams / 静态站点（[export 文档](https://docs.structurizr.com/export)）；但 **PNG/SVG 导出的实现是「起本地 Lite + Playwright 驱动 Chromium」，首次还要下 Chromium，且预构建 Docker 镜像不支持**（官方页面明确写了）。
  - 官方 MCP server 免费开源，可 Docker/Java 21 跑，也能连 `mcp.structurizr.com`（云端实例）。
- 结论：**现在不选**（Java/Docker + 导出还要浏览器，为一个不需要多视图的项目引入太重）。翻转条件：出现「同一模型要出 5 张以上互相一致的图」或「要给非技术读者做系统全景」时，再评估。

#### Excalidraw（不选）

- 官网：<https://excalidraw.com/>；文档：<https://docs.excalidraw.com/>；AI：<https://plus.excalidraw.com/ai>。
- 事实：开源（MIT）、`.excalidraw` JSON 源、可导出 PNG/SVG、有 npm 组件和自托管方案；官方 Mermaid → Excalidraw 转换包（[文档](https://plus.excalidraw.com/docs/mermaid-to-excalidraw/getting-started)）；AI 的「Text to diagram / Wireframe to code」在 **Excalidraw+ 云端**（另有 Excalidraw MCP 可自托管）。
- 代价：手绘风格不适合正式架构文档；源是「元素数组 + 绝对坐标」，diff 比 SVG 更乱；自托管要在前端工程里嵌 React。
- 结论：**不选**（作为产品内白板可以另议，但那是 canvas 协议的事，不是文档图）。

#### tldraw（不选）

- 官网：<https://tldraw.dev/>；FAQ：<https://tldraw.dev/faq>。
- 事实：**商业许可**——SDK 源码可见，但生产使用需要 license，否则保留 “Made with tldraw” 水印；`@tldraw/sync` 也是同一 SDK 许可（[README](https://github.com/tldraw/tldraw/blob/main/packages/sync/README.md)）。它是「给产品嵌画布的 SDK」，不是「画文档图的工具」，没有文本图源。
- 结论：**不选**；作为「平台内嵌画布」的候选另行评估（那里 canvas 协议更合适）。

#### draw.io / diagrams.net（不选为图源，保留为人工兜底）

- 官网：<https://www.drawio.com/>；源码：<https://github.com/jgraph/drawio>（Apache-2.0）；官方 MCP/插件：<https://www.drawio.com/docs/manual/generate/drawio-mcp-server/>；导出格式：<https://www.drawio.com/docs/manual/export/export-diagram/>。
- 事实：源是 `.drawio` XML（默认保存还是压缩+Base64，人不可读，官方也建议 AI 生成时不要压缩）；桌面版/官方插件能 `导出 PNG/SVG/PDF`（[官方 MCP 文档](https://www.drawio.com/docs/manual/generate/drawio-mcp-server/) 里说明插件会生成 `.drawio` 并导出）；有官方 MCP（`npx @drawio/mcp`、插件、hosted `mcp.draw.io`）。
- 代价：XML diff 在 PR 里几乎不可读；图是「画布」而不是「结构」，agent 改图等于改一堆坐标；跨平台还要装桌面版。
- 结论：**不作为文档图源**；如果偶尔需要图形化微调，可以把 `.drawio` 当人工兜底，不纳入自动渲染链。

#### Kroki（不选）

- 官网：<https://kroki.io/>；文档：<https://docs.kroki.io/>；部署：<https://docs.kroki.io/kroki/setup/install/>；图层清单：<https://docs.kroki.io/kroki/diagram-types/>。
- 事实：统一的 HTTP 渲染网关，一个 API 支持 PlantUML（含 C4）、Structurizr、D2、GraphViz、Mermaid、Excalidraw、diagrams.net(实验) 等；自托管要 Docker/Podman（网关 + 可选 companion 容器，Mermaid/Excalidraw/diagrams.net 都是独立容器），也可以手动 JAR + 各库。
- 结论：**不选**。我们只需要 2–3 种渲染器，直接调各自 CLI 更薄；Kroki 的价值在「多语言统一服务化」，我们不是这个形态。若图源语言超过 4 种、或要对外提供渲染 API，再考虑。

#### diagrams（Python，mingrammer）（不选）

- 官网：<https://diagrams.mingrammer.com/>。
- 事实：Python 代码 → GraphViz 出 PNG/SVG；内置 AWS/Azure/GCP/Kubernetes/阿里云/本地节点与图标，适合云资源拓扑；需要 GraphViz。
- 代价：布局靠 GraphViz，中文标签宽度和换行经常要凑；节点只能放短标签，表达不了我们图里的大段说明；多一个 Python 运行时。
- 结论：**不选**（如果将来画云资源拓扑，可以作为特定图型的工具）。

#### 手写 SVG（保留，但组件化）

- 事实：现役方案。表达力最高（任意排版、任意中文长文、任意视觉编码），也最贵（618 个文本元素全手写坐标）。
- 结论：**只保留给「海报图」**（一图一议、信息密度高、要求精确排版的 3–5 张），并抽组件库消除手算坐标（详见 §4.3）。

### 2.2 架构描述方法论

| 方法 | 回答什么问题 | 适用场景 | 在我们项目怎么用 |
|---|---|---|---|
| **C4 model**（<https://c4model.com/>） | 用 4 层抽象（System → Container → Component → Code）给不同读者讲架构；配套 7 种图（Context/Container/Component/Code + Landscape/Dynamic/Deployment），且方法与工具无关 | 长期维护的架构文档；需要跟不同角色对齐「你看的是哪一层」 | 只借 3 个概念：**层级不混画**、每张图声明层级、元素类型要能一眼区分。我们最多用到 Context（用户/浏览器/hub/DSH/Codex）和 Container（web/hub/runtime/data）；Component 只画 room 子域；Code 不画 |
| **arc42**（<https://arc42.org/>，12 节模板） | 「架构文档到底该写什么」：目标、约束、上下文与范围、方案策略、构建块、运行时、部署、横切概念、决策、质量、风险、术语表 | 从 0 搭一份完整架构文档；给团队一个不会漏项的骨架 | 不全量采用，只拿它当「图的目录」：图应该挂在 §3 上下文 / §5 构建块 / §6 运行时 / §7 部署。现在图散在 `docs/diagrams/` 且没被任何文档引用 → 建议文档化时按这四类归档 |
| **4+1 view**（Kruchten 1995，[arXiv:2006.04975](https://arxiv.org/abs/2006.04975)） | 用逻辑/进程/开发/物理四个视图 + 场景串起来，强调「不同关注点分视图」 | 多角色协作、需要解释「为什么要画这么多张图」 | 解释我们为什么同时需要「结构图」和「运行时图」：`arch-room`≈逻辑视图，`flow-send/recv`≈进程视图，`runtime-delivery/gateway`≈物理/开发视图，「一场会议」≈场景 |
| **ADR / MADR**（Nygard 格式：<https://www.cognitect.com/blog/2011/11/15/documenting-architecture-decisions>；MADR 4.0：<https://adr.github.io/madr/>；索引：<https://adr.github.io/>） | 「为什么是这样决定的」——一次一个决策，记录上下文/选项/结论/后果 | 技术选型、跨版本不会变但要能追溯的决定 | 本次选型就该落一条 ADR（MADR 模板，放 `docs/decisions/0001-diagram-tooling.md`）：Mermaid 默认 + D2 补充 + SVG 组件库兜底。以后 agent 不用重新讨论，直接读 ADR |

一句话选型：**方法论只要 C4 的「层级」+ 4+1 的「分视图」+ ADR 的「记决策」三件事；arc42 当目录用，不照抄模板。**

### 2.3 已有的 skill / MCP / AI 工具

#### Agent Skills

- 标准与生态：Agent Skills 是 `SKILL.md` 目录格式（[规范](https://agentskills.io/specification)），Anthropic 有[官方仓库](https://github.com/anthropics/skills)（以 docx/pdf/pptx/xlsx 等文档类 skill + skill 模板/创建器为主，见[发布说明](https://claude.com/blog/skills)）。截至 2026-11，**官方没有专门的架构图 skill**；社区有：
  - [opum-ai/diagram-skills](https://github.com/opum-ai/diagram-skills)：Mermaid + Markdown，带 parse/lint/truth 自检的 diagram-review 流程，思路值得抄。
  - [github/awesome-copilot 的 drawio skill](https://github.com/github/awesome-copilot)：生成 `.drawio` 并调 desktop CLI 导出 PNG/SVG（带 viewer 兜底），也印证了「桌面版 CLI 可脚本化导出」。
- 判断：**这类 skill 的正文就是「画前 checklist + 语法约束 + 自检命令」**，我们完全可以在自己的 skills 目录里写一个 ~1 页的 `diagram` skill，把 §5 的 checklist 和 Mermaid 模板固化给 agent。成本最低、收益最直接，优先级高于接任何 MCP。

#### MCP server（都能本地跑，但都要多一层运行时）

| MCP | 本地性 | 额外运行时 | 能做什么 | 结论 |
|---|---|---|---|---|
| [Structurizr MCP](https://docs.structurizr.com/ai/mcp)（官方） | ✅（Docker/Java 21；也有 hosted `mcp.structurizr.com`） | Docker 或 Java | DSL 校验/解析、导出 PlantUML/C4-PlantUML/Mermaid、读写 Structurizr workspace | 好，但依赖 Structurizr 本身——我们暂时不上 Structurizr，所以不用 |
| [draw.io MCP/插件](https://www.drawio.com/docs/manual/generate/drawio-mcp-server/)（官方） | ✅（`npx @drawio/mcp` 或插件 + 桌面版） | Node / 桌面版 | 生成 `.drawio`、导出 PNG/SVG/PDF、打开编辑器 | 唯一「官方 + 成熟」的图形编辑器 MCP；等人需要手工微调时再接 |
| [mermaid-mcp-server](https://github.com/peng-shawn/mermaid-mcp-server) | ✅ | Node + Puppeteer | Mermaid → PNG/SVG | 跟我们自建渲染脚本重复，且多一个 Puppeteer；不用 |
| [d2mcp](https://pkg.go.dev/github.com/i2y/d2mcp) | ✅ | Go 二进制 | 生成/渲染 D2 | 如果选 D2，可以作为 agent 出图的快捷方式；初期用 CLI 即可 |
| [AWS Diagram MCP](https://github.com/awslabs/mcp/tree/main/src/aws-diagram-mcp-server)（awslabs） | ✅ | Python + GraphViz | 用 `diagrams` 库画 AWS 架构图 | 云资源拓扑才用得上；我们不是 |
| [Excalidraw MCP](https://github.com/yctimlin/mcp_excalidraw) | ✅ 可自托管（另有 hosted 实例） | Node + 前端 | 让 agent 在 Excalidraw 画布上画 | 交互型白板，不适合文档图；不用 |

#### AI 画图 / 云工具

| 工具 | 形态 | 本地？ | 结论 |
|---|---|---|---|
| [Eraser](https://eraser.io/)（[Diagramming API](https://www.eraser.io/product/diagramming-api)） | 云 SaaS，diagram-as-code + AI，有 API | ❌ | 违反本地约束；免费额度小、按人头订阅。不选 |
| [Napkin AI](https://www.napkin.ai/)（[MCP](https://api.napkin.ai/mcp/index.html)） | 云 SaaS，文本→视觉；MCP 需登录账号 | ❌ | 不选 |
| [Mermaid Chart](https://mermaid.js.org/ecosystem/mermaid-chart.html) | 云 SaaS（Mermaid 官方团队做的商业版），AI 生成图，免费版限 3 张 | ❌（开源 Mermaid 本身本地可跑） | 不选；我们只用开源 Mermaid |
| [Excalidraw+ AI](https://plus.excalidraw.com/ai) | 云 SaaS，Text to diagram / Wireframe to code | ❌ | 不选 |
| [GitDiagram](https://gitdiagram.com/visualize-codebase) | 云服务，把 GitHub 仓库变架构图，有 MCP | ❌ | 不选（且它画的图不可控，不能进我们的文档） |
| 通用大模型直接生成 Mermaid/D2 | 本地 agent 即可 | ✅ | **推荐做法**：agent 写文本源，脚本渲染，人审图 |

判断：**AI 画图这件事，真正可复用的是「模型生成文本图源 + 本地渲染 + 自动校验」，不是任何一家云工具。** 我们的 `spike/canvas` 已经证明模型能稳定产出结构化图数据；把同样的思路搬到 Mermaid/D2 文本上，成本最低。

---

## 3. 对比

### 3.1 主对比表

| 工具 | 本地可跑 | 中文 | 源格式（可版本管理） | 输出 | 嵌 Markdown | 布局能力 | 学习/维护成本 | CI/脚本 | 现成 skill/MCP | 许可 |
|---|---|---|---|---|---|---|---|---|---|---|
| 手写 SVG（现状） | ✅ | ✅ 最好 | SVG 文本（但坐标难读） | SVG/PNG | ✅ 靠图片引用 | 全靠人 | 低门槛/高人工 | 需自写脚本 | 无 | 自有 |
| **Mermaid** | ✅（Chrome 或 Node） | ✅（设字体） | `.mmd`/md 代码块 | SVG/PNG | ✅ 原生 | 中（ELK 默认） | 低 | 易（mmdc / 自写截图） | 社区 skill、mermaid-mcp | MIT |
| Mermaid C4 | ✅ | ✅ | 同上 | 同上 | ✅ | 弱（靠语句顺序） | 中 | 易 | 同上 | MIT（实验特性） |
| Mermaid architecture-beta | ✅ | ✅ | 同上 | 同上 | ✅ | 弱-中（beta，已知重叠问题） | 中 | 易 | 同上 | MIT（beta） |
| **D2** | ✅ 单二进制 | ⚠️ 需自带 CJK ttf | `.d2` | SVG/PNG/PDF/PPTX/GIF/ASCII | ✅ 图片引用 | **强（TALA/ELK）** | 中 | 易（一条命令直出 PNG） | d2mcp、VS Code 扩展 | MPL-2.0 |
| PlantUML + C4-PlantUML | ✅（Java；部分图要 GraphViz） | ✅（设字体） | `.puml` | PNG/SVG/TXT | ✅ 图片引用 | 中（要写方向提示） | 中-高 | 中（Java 进程慢） | 社区插件/动作 | GPL 为主，另有其它许可构建* |
| Structurizr DSL/Lite | ✅（Java/Docker；PNG 导出要 Playwright） | ✅ | `.dsl`/JSON | DSL→PlantUML/Mermaid/静态站/PNG | ✅ | 强（模型→多视图） | 高 | 中-高 | **官方 MCP** | Apache-2.0（部分功能商业） |
| Excalidraw | ✅ 自托管需前端工程 | ⚠️ 手绘字体无 CJK | `.excalidraw` JSON | PNG/SVG | ✅ 图片引用 | 手工 | 低 | 难（无头导出要自己接） | Excalidraw MCP（社区） | MIT（AI 在云版） |
| tldraw | ✅ 需 React 集成 | ⚠️ | 自有文档格式 | PNG/SVG（导出需自写） | ✅ | 手工 | 中 | 难 | 有（偏演示） | **商业许可** |
| draw.io | ✅ 桌面版/自托管 | ✅ | `.drawio` XML（默认压缩） | PNG/SVG/PDF | ✅ | 手工/半自动 | 中 | 中（桌面 CLI） | **官方 MCP/插件** | Apache-2.0（源码） |
| Kroki | ✅ 但需 Docker | ✅（透传） | 各语言源 | SVG/PNG | ✅ | 取决于后端 | 中 | 易（HTTP API） | 无官方 MCP | MIT |
| diagrams (py) | ✅（Python+GraphViz） | ⚠️ 长中文吃力 | `.py` | PNG/SVG | ✅ | 中（GraphViz） | 中 | 易 | 有社区 skill | MIT |

\* PlantUML 官方下载页列出多个许可（GPL 版本功能最全，另有其它许可构建），出图产物本身不受限；企业内使用前建议自己确认一次许可证边界（<https://plantuml.com/download>）。

### 3.2 按我们的约束加权打分（1–5，主观）

权重：本地可跑 20 / 中文排版 15 / 迭代与版本管理 20 / PNG 交付 10 / 布局表达力 15 / 学习维护 10 / 生态与 AI 10。

| 方案 | 本地 20 | 中文 15 | 迭代 20 | PNG 10 | 布局 15 | 学习 10 | 生态 10 | 总分 |
|---|---|---|---|---|---|---|---|---|
| **Mermaid** | 5 | 4 | 5 | 4 | 3 | 5 | 5 | **89** |
| **D2** | 5 | 3 | 5 | 5 | 5 | 3 | 3 | **86** |
| Mermaid C4 | 5 | 4 | 3 | 4 | 2 | 3 | 5 | 74 |
| PlantUML + C4-PlantUML | 4 | 4 | 4 | 3 | 3 | 3 | 4 | 73 |
| Kroki | 3 | 4 | 4 | 4 | 3 | 3 | 4 | 71 |
| draw.io | 4 | 4 | 3 | 4 | 2 | 3 | 5 | 70 |
| 手写 SVG（现状） | 5 | 5 | 1 | 5 | 2 | 3 | 3 | 67 |
| Excalidraw | 4 | 3 | 3 | 3 | 2 | 4 | 4 | 65 |
| Structurizr | 3 | 3 | 4 | 2 | 3 | 2 | 4 | 62 |
| 云 AI（Eraser 等） | 1 | 4 | 2 | 4 | 4 | 5 | 4 | 62 |
| diagrams (py) | 4 | 2 | 3 | 4 | 3 | 2 | 3 | 61 |
| tldraw | 4 | 3 | 2 | 3 | 2 | 3 | 3 | 57 |

分数只用来排序，不替代判断。注意「手写 SVG」在中文和本地性上是满分，输在迭代成本——这正是我们的痛点所在；「云 AI」在表达力上其实不差，但它直接违反第一条约束，不进入候选。

### 3.3 方法论对比

| | C4 | arc42 | 4+1 | ADR/MADR |
|---|---|---|---|---|
| 类型 | 图/抽象模型 | 文档模板 | 视图模型 | 决策记录 |
| 解决 | 「这张图画到哪一层」 | 「架构文档写什么」 | 「为什么要分多张图」 | 「为什么这么定」 |
| 产出 | 4 层图 + 辅助图 | 12 节文档骨架 | 5 个视图 | 一条条决策记录 |
| 成本 | 低（概念） | 中（要写文档） | 低（概念） | 低（一页/条） |
| 我们 | 借层级 | 借目录 | 借分视图 | 落地一条选型 ADR |

---

## 4. 针对我们的推荐

### 4.1 首选：Mermaid 作为默认图源

**为什么是它**：唯一同时满足「文本源可 diff」「中文零配置（浏览器排版）」「本地零云依赖（复用现有 Chrome）」「agent 生成成功率高（语料多）」「GitHub/GitLab/VS Code 都能直接预览」的选项。它的短板（布局）恰好可以通过「只给它适合的图」规避。

**落地方式（保持零第三方服务）**

```
docs/diagrams/
  src/                 # 图源，文本，一个图一个文件
    flow-send.mmd
    flow-recv.mmd
    room-sequence.mmd
  render.mjs           # 一个脚本：mmd → svg + 2x png
  vendor/mermaid-12.x.y.esm.min.mjs   # 可选：本地 vendor，离线可渲染
  flow-send.svg / flow-send.png       # 产物，保持现有命名，消费习惯不变
```

- 渲染：`node docs/diagrams/render.mjs`（默认全量）或 `node docs/diagrams/render.mjs flow-send`。
  - 用 Node 标准库起一个临时 http 服务（避免 `file://` 下 ESM/CORS 限制），页面里 `import mermaid from './vendor/...'`，`mermaid.initialize()` 后渲染；
  - 用现有 Chrome：`--headless --hide-scrollbars --force-device-scale-factor=2 --window-size=<宽>,<高> --virtual-time-budget=5000 --screenshot=out.png`；
  - 再顺手把页面里的 SVG 抓出来存 `.svg`。
- 配置（写进 render.mjs，一次配好，图里不用重复）：
  - `theme: 'base'`，`themeVariables.fontFamily: 'PingFang SC'`，`background: '#f5f6f8'`，`look: 'classic'`；
  - 浅色背景、2x、目标宽度 1600–1800（跟现有 PNG 规格一致）。
- 预览：最省事是 VS Code 1.121+ 内置的 Markdown Mermaid 预览（把 `.mmd` 内容贴进临时 `.md` 的 mermaid 代码块即可）；开发机也可用 `@mermaid-js/mermaid-cli` 的 watch 模式（`-w`）边改边看，**它只装在开发机、不进仓库依赖**。
- 图源约定：
  - 一个图一个 `.mmd`；文件内容第一行注释写「图名 + 一句话说明它回答什么问题 + 明确不画什么」；
  - 如果某张图要长期出现在某篇文档里，就在文档里写 ```mermaid 代码块，`render.mjs` 支持从 `.md` 抽取渲染，**避免两份源**；
  - 现有 12 张图不嵌在任何 md 里，所以先只放在 `src/`，PNG 仍按老路径输出、贴对话。
- 硬性约束（写进 skill/约定）：
  - 单图 ≤ 15 个节点；节点标签 ≤ 14 个汉字（超了换行或挪到图注）；
  - 一张图只用一种图型（flowchart / sequence / state / ER / architecture-beta 不混用）；
  - 颜色只从现有 8 个语义色里选；不在图里写大段解释。
- **不用它画什么**：信息密集的架构海报（`arch-room` `arch3` `arch4` `architecture` `delivery-flow`）、需要精确层次/图标分组的图、需要 C4 语义分层的图。

### 4.2 备选：D2，用于架构层次图

**什么时候用**：Mermaid 画出来「盒子太宽/层次不清/想要图标」时，换 D2 试一次。它是同一层级的工具（不是替代 Mermaid 的默认），两者可以共用同一个 `render.mjs`（加一个 `.d2` 分支）。

- 安装：官方安装脚本或直接下 GitHub release 单二进制（<https://d2lang.com/tour/install>）。
- 出图：

  ```bash
  d2 --layout=tala \
     --font-regular=assets/fonts/NotoSansSC-Regular.ttf \
     --font-bold=assets/fonts/NotoSansSC-Bold.ttf \
     --font-semibold=assets/fonts/NotoSansSC-SemiBold.ttf \
     --font-italic=assets/fonts/NotoSansSC-Regular.ttf \
     --theme=0 --pad=24 \
     arch-room.d2 arch-room.png
  ```

  （D2 的 PNG 是自己渲染的，不需要浏览器；字体必须给 `.ttf`，否则中文是豆腐块。）
- 值得试的点：TALA + `top`/`left` 锁关键节点坐标，其余交给布局引擎——这跟「模型给结构、工具给布线」的分工一致；`c4-person` 形状、markdown 标签、C4 theme、legend 都够表达 C4 概念。
- 风险：语法跟 Mermaid 不同，agent 生成成功率略低；字体文件要入库（约 10MB/字重，可考虑只带 regular + bold 两个字重）；D2 生态比 Mermaid 小，社区 skill/MCP 也少。
- 结论：**只在 1–2 张图做 A/B 验证后再决定是否常驻**，不要一开始就双轨。

### 4.3 继续手写 SVG：但先抽组件库

保留手写 SVG 的图（建议 3–5 张）：`arch-room`、`arch3`、`arch4`、`architecture`、`delivery-flow` 这类「一图讲清一个决策、文字密集、排版有讲究」的海报图；其余能结构化的图全部迁走（迁移顺序见 §4.6）。

抽组件库的目标：**把「每个元素手算 x/y」变成「按行/列/网格摆盒子，箭头自动连」**。当前 SVG 里重复度最高的东西正好适合抽：

| 组件 | 现在（硬编码） | 抽出来后 |
|---|---|---|
| 画布骨架 | 每图重复 `<svg>`/`<defs>`/`<marker>`/背景 rect/标题+副标题 | `svg({w,h,title,subtitle})` |
| 文本 | 618 处 `<text ... font-family="PingFang SC" font-size="12.5" fill="#6d7280">` | `t(x,y,str,{size:12.5,color:'muted'})`，字体/颜色走 4 个 token（title/body/muted/accent） |
| 盒子 | `<rect x y w h rx fill stroke>` + 内部 badge + 标题 + 多行正文，行距固定约 22–26px | `box({x,y,w,h,type,title,lines})`，行距、字号、badge 自动 |
| 箭头 | `<path d="M... L...">` + 手算拐点 + 箭头 marker + 标签位置 | `arrow([[x1,y1],[x2,y2]],label)`，拐点/标签偏移自动 |
| 布局 | 每张图人肉算 3 列 × 2 行 | `row(y, items)` / `col(x, items)` / `grid({x,y,cols,rows,gap})`，返回坐标 |
| 文字测量 | 无（靠目测行宽） | `measure(str,size)` 粗估（中文 1em、英文 0.55em），做换行和盒子宽度 |

落地形态：`docs/diagrams/src/arch-room.mjs` 输出 SVG 字符串（纯模板字符串，零依赖），`render.mjs` 负责落 `.svg` 再走 Chrome 出 PNG。现有 12 张图的视觉规范（8 色、字号 4 档、圆角/描边/行距）直接固化成 token，新图不再自由发挥。

### 4.4 明确不选（以及什么条件下翻转）

| 不选 | 为什么 | 翻转条件 |
|---|---|---|
| Structurizr 全家桶 | Java/Docker + PNG 导出还要 Playwright 下 Chromium；我们不需要一模型多视图 | 同一模型要出 ≥5 张一致视图，或要给非技术读者做系统全景 |
| C4-PlantUML / PlantUML | Java + GraphViz 双运行时；布局要手写方向提示；中文宽度偶有偏差 | 必须出严格 C4 且不接受 Structurizr |
| Mermaid C4 | 官方定性 experimental；布局靠语句顺序；sprite/tags/legend 不支持 | Mermaid 官方宣布 C4 稳定且支持自动布局 |
| Mermaid architecture-beta 当 C4 用 | beta；图标要额外注册；已知同拓扑节点重叠问题 | 官方转正 + 图标包内置 |
| Excalidraw | 手绘风不适合正式文档；JSON 源 diff 差；AI 在云 | 需要「草图/白板」形态时（产品 canvas 另议） |
| tldraw | 商业许可（水印/需 license）；是画布 SDK 不是图源 | 产品要内嵌画布且愿意买 license |
| draw.io | `.drawio` XML 默认压缩、diff 不可读；改图=改坐标 | 需要人工图形微调时，作为兜底工具（不入自动链） |
| Kroki | 多一层 Docker 服务；我们只需要 2–3 个渲染器 | 图源语言 ≥4 种，或要对外提供渲染 API |
| diagrams (Python) | GraphViz 布局 + 长中文吃力 + 多一个 Python 运行时 | 画云资源拓扑图 |
| 云 AI（Eraser/Napkin/Mermaid Chart/Excalidraw+/GitDiagram） | 违反「本地单机、不依赖云」；产物不可版本化 | 不翻转（除非约束改变） |
| 通用 MCP（mermaid-mcp / d2mcp / aws-diagram-mcp 等） | 多一层运行时，收益不如「agent 写文本源 + 本地脚本」 | agent 需要直接点开编辑器给人看时（draw.io MCP） |

### 4.5 图类型 → 工具决策表

| 你要画 | 用什么 | 为什么 |
|---|---|---|
| 流程、时序、状态、ER、数据流（短标签） | **Mermaid** | 文本源、自动布局、Markdown 原生、迭代最快 |
| 服务/资源分组、部署拓扑（要图标、要层次） | **D2**（先 A/B 一张） | TALA/ELK + 图标 + 容器嵌套；PNG 直出 |
| 一图讲清一个决策的「海报图」（文字密集、排版讲究） | **手写 SVG + 组件库** | 自动布局表达不了大段中文和精确视觉层级 |
| C4 Context/Container（严格 C4 语义、多视图一致） | 暂用 D2/Mermaid 表达层级；**等需求再上 Structurizr** | 现在上没有收益、只有成本 |
| 会议白板 / 产品内画布 | 产品自己的 **canvas 协议**（`spike/canvas/PROTOCOL.md`） | 这是产品功能，不是文档图；别混 |
| 临时草图 | 纸/白板，不入库 | 不要为一次性图建源文件 |

### 4.6 落地路线（三步，每步有验收）

1. **闭合渲染环（半天）**：建 `docs/diagrams/src/` + `render.mjs`（Node 标准库临时 http + 现有 Chrome），先迁 `flow-send` / `flow-recv` / `room-sequence` 三张最短的图。
   验收：改一个标签 → ≤5s 出 2x PNG；`git diff` 只显示那一行变了；PNG 尺寸/背景/字体跟现有图一致。
2. **迁完结构规整的图（1–2 天）**：把 `flow`、`two-scenarios`、`room-bus`、`room-anatomy` 也迁到 Mermaid；`render.mjs` 支持全量重生成；PNG 随图源一起提交。
   验收：`node render.mjs` 从零重生成全部产物；任何一张图都能在 VS Code 预览里看懂。
3. **海报图组件化（1–2 天）**：抽 SVG 组件库（§4.3），先把 `arch-room` 改写成脚本生成，再按需改 `arch4`/`delivery-flow`；`architecture` 若结构简单直接迁 Mermaid。
   验收：改一个框内文案只改一行代码；样式改动只改 token。
4. **（可选，半天）**：写 `docs/decisions/0001-diagram-tooling.md`（MADR）；写一个 `diagram` skill（§5 checklist + Mermaid 模板 + 渲染命令），让 agent 以后按同一套流程出图。

---

## 5. 画架构图之前的 checklist

### 5.1 动手前必须回答的 7 个问题（答不上来就先别画）

1. **这张图让谁、在什么场合、做什么判断？**（读者和用途说不清，图一定画歪）
2. **画哪一层？** C4 的 Context / Container / Component / 运行时 / 部署——**一张图只讲一层，不混层**。
3. **不画什么？** 边界写进副标题（例：现有 `arch-room` 的副标题「只画房间，浏览器/MCP/适配器/子进程都在房间之外」就是好示范）。
4. **图里放文字还是放链接？** 每个元素能不能压到「名字 + 类型 + ≤14 字的一句话」？压不下去的内容挪到正文，图只留标题/图注。
5. **变化频率是多少？** 一次性 vs 长期维护——一次性可以直接手写 SVG/临时工具；长期维护的必须文本源。
6. **视觉编码各代表什么？** 颜色、形状、线型、字号、边框样式，每一个都要有稳定含义（并最好有图例）；没有含义的装饰不要加。
7. **源文件放哪、用什么命令出图、谁在什么变化后更新它？** 三个答案都有，才算「这张图进了流程」。

### 5.2 交付前自检 8 条（改自 [C4 diagram review checklist](https://c4model.com/diagrams/checklist)）

- [ ] 有标题，且一眼能看出是什么类型 / 什么范围（Context? Container? 运行时？）
- [ ] 每个元素都有名字，且能看出它的类型（人/系统/容器/组件/存储）和职责
- [ ] 每条箭头都有标签，描述的是「意图」而不是「调用」；方向跟描述一致
- [ ] 跨进程的关系标了协议/同步异步（如 HTTP、SSE、stdio、JSON-RPC）
- [ ] 所有缩写、颜色、形状、线型、图标、字号差异都有解释（或图例）
- [ ] 中文没有溢出/截断/豆腐块；长文本已换行或移出图外
- [ ] 图里没有「只有作者懂」的梗/内部黑话；术语和文档正文一致
- [ ] 2x PNG 在对话里能看清最下一行小字；SVG 源已提交且能重新渲染

### 5.3 一张图的最小骨架（可直接抄）

```markdown
<!-- 源文件头注释 -->
<!-- 图名：room-sequence -->
<!-- 回答的问题：一场会议里，一条消息从发送到被 agent 收到，经过哪些步、谁等谁 -->
<!-- 不画：hub 内部存储实现、MCP 工具细节、DSH 进程管理 -->
<!-- 层级：运行时/时序（不是容器图） -->
<!-- 工具：Mermaid sequenceDiagram -->
```

---

## 6. 证据、未验证事项与风险

**已核实（附链接）**：Mermaid 12 的 ELK 默认与 C4 实验性、architecture-beta 的 beta 状态与已知重叠问题；D2 的 PNG 无浏览器依赖、TALA 开源与锁坐标、C4 特性、字体必须 ttf；Structurizr 导出格式与 PNG/SVG 依赖 Playwright、官方 MCP；PlantUML 的 Java/GraphViz 与字体；Kroki 的容器架构与支持图型；draw.io 的 Apache-2.0 源码、官方 MCP/插件与导出；Excalidraw 的开源与云端 AI；tldraw 的商业许可；C4 model 与 review checklist；arc42 12 节；4+1 原论文；ADR/MADR；Agent Skills 规范与生态；上述 MCP/AI 工具的形态。

**未验证（本调研沙箱限制，需在项目机上花 30 分钟确认）**：

1. **Mermaid 本地渲染**：本沙箱外网被重置，没能下载 Mermaid bundle，也没实测「vendor ESM + Node 临时 http + Chrome 2x 截图」这条链；注意 Mermaid 新版以 ESM 发行（按实际发行物如 `mermaid.esm.min.mjs` vendor，别假设还有老的 UMD `mermaid.min.js`）。要确认 Chrome headless 在项目机上能带 `--user-data-dir` 跑（沙箱里失败是权限问题，不是 Chrome 问题）。
2. **中文字体渲染**：Mermaid 的 `themeVariables.fontFamily: 'PingFang SC'` 在 Chrome 里是否所有图型（尤其 sequence 的 actor 标题、C4 的描述文字）都不溢出；需要用我们最长的一段中文标签试。
3. **D2 中文 + TALA**：需要实际下载 Noto Sans SC `.ttf`、跑 `--layout=tala`，确认中文不豆腐、锁坐标 + 自动布线的效果；以及 D2 单二进制在 macOS arm64 的体积/启动成本。
4. **构建体积**：如果 vendor Mermaid，仓库会多一个 ~3MB 的文件；可接受与否要团队拍板（备选是只在开发机用 mermaid-cli，仓库只提交产物，但可复现性下降）。

**风险与对策**：

- 自动布局对中文长标签不友好 → 用 §4.1 的硬性约束（标签 ≤14 字）+ 图注承载解释；
- 双工具（Mermaid + D2）增加心智负担 → 先只用 Mermaid，D2 只做一张 A/B，验证通过再决定；
- agent 生成的 Mermaid 语法错误 → 在 `render.mjs` 里做「渲染失败即报错并打印原始源」，配合 skill 里的语法模板；不要把失败静默成空图；
- 图源与 PNG 不一致 → `render.mjs` 全量重生成模式 + 提交前检查（PNG 时间戳/哈希）；避免手改 PNG。

---

## 7. 来源清单

**图形语言/工具**

- Mermaid：<https://mermaid.js.org/>｜C4：<https://mermaid.js.org/syntax/c4.html>｜architecture-beta：<https://mermaid.js.org/syntax/architecture.html>｜布局：<https://mermaid.js.org/config/layouts.html>｜主题：<https://mermaid.js.org/config/theming.html>｜CLI：<https://github.com/mermaid-js/mermaid-cli>
- D2：<https://d2lang.com/>｜布局：<https://d2lang.com/tour/layouts>｜导出：<https://d2lang.com/tour/exports>｜字体：<https://d2lang.com/tour/fonts>｜安装：<https://d2lang.com/tour/install>｜C4：<https://d2lang.com/blog/c4>｜TALA 开源：<https://d2lang.com/blog/tala-is-open-source/>
- PlantUML：<https://plantuml.com/>｜起步：<https://plantuml.com/starting>｜字体：<https://plantuml.com/font>｜标准库（含 C4）：<https://plantuml.com/stdlib>｜C4-PlantUML：<https://github.com/plantuml-stdlib/C4-PlantUML>
- Structurizr：<https://structurizr.com/>｜文档：<https://docs.structurizr.com/>｜导出：<https://docs.structurizr.com/export>｜PNG/SVG：<https://docs.structurizr.com/export/png-and-svg>｜本地版：<https://docs.structurizr.com/local>｜MCP：<https://docs.structurizr.com/ai/mcp>
- Excalidraw：<https://excalidraw.com/>｜文档：<https://docs.excalidraw.com/>｜AI：<https://plus.excalidraw.com/ai>｜Mermaid 转换：<https://plus.excalidraw.com/docs/mermaid-to-excalidraw/getting-started>
- tldraw：<https://tldraw.dev/>｜FAQ（许可）：<https://tldraw.dev/faq>｜sync 许可：<https://github.com/tldraw/tldraw/blob/main/packages/sync/README.md>
- draw.io：<https://www.drawio.com/>｜源码：<https://github.com/jgraph/drawio>｜MCP/插件：<https://www.drawio.com/docs/manual/generate/drawio-mcp-server/>｜导出格式：<https://www.drawio.com/docs/manual/export/export-diagram/>｜AI 生成参考：<https://www.drawio.com/docs/reference/diagram-generation/>
- Kroki：<https://kroki.io/>｜文档：<https://docs.kroki.io/>｜安装：<https://docs.kroki.io/kroki/setup/install/>｜图型：<https://docs.kroki.io/kroki/diagram-types/>
- diagrams：<https://diagrams.mingrammer.com/>｜源码：<https://github.com/mingrammer/diagrams>

**方法论**

- C4 model：<https://c4model.com/>｜评审清单：<https://c4model.com/diagrams/checklist>｜工具考量：<https://c4model.com/tooling>
- arc42：<https://arc42.org/>｜12 节总览：<https://arc42.org/overview>
- 4+1 view：<https://arxiv.org/abs/2006.04975>
- ADR（Nygard）：<https://www.cognitect.com/blog/2011/11/15/documenting-architecture-decisions>｜ADR 组织：<https://adr.github.io/>｜MADR 4.0：<https://adr.github.io/madr/>

**Skill / MCP / AI 工具**

- Agent Skills 规范：<https://agentskills.io/specification>｜发布说明：<https://claude.com/blog/skills>｜官方仓库：<https://github.com/anthropics/skills>
- 社区图 skill：<https://github.com/opum-ai/diagram-skills>｜awesome-copilot（drawio skill）：<https://github.com/github/awesome-copilot>
- MCP 规范：<https://modelcontextprotocol.io/>
- MCP 实现：mermaid-mcp <https://github.com/peng-shawn/mermaid-mcp-server>｜d2mcp <https://pkg.go.dev/github.com/i2y/d2mcp>｜AWS diagram <https://github.com/awslabs/mcp/tree/main/src/aws-diagram-mcp-server>｜Excalidraw <https://github.com/yctimlin/mcp_excalidraw>｜draw.io <https://www.drawio.com/docs/manual/generate/drawio-mcp-server/>｜Structurizr <https://docs.structurizr.com/ai/mcp>
- 云 AI：Eraser <https://eraser.io/>（API：<https://www.eraser.io/product/diagramming-api>）｜Napkin <https://www.napkin.ai/>（MCP：<https://api.napkin.ai/mcp/index.html>）｜Mermaid Chart <https://mermaid.js.org/ecosystem/mermaid-chart.html>｜Excalidraw+ AI <https://plus.excalidraw.com/ai>｜GitDiagram <https://gitdiagram.com/visualize-codebase>

**其它**

- GitHub Mermaid 支持：<https://docs.github.com/en/get-started/writing-on-github/working-with-advanced-formatting/creating-diagrams>
- GitLab Mermaid 支持：<https://docs.gitlab.com/user/markdown/>
- VS Code 1.121 内置 Mermaid：<https://code.visualstudio.com/updates/v1_121>
- 项目内证据：`spike/canvas/PROTOCOL.md`、`docs/validation-canvas.md`、`docs/diagrams/`（12 张 SVG + 2x PNG）
