# 验证：白板（Crepe + 行尾 `^id` + markdown 真源）

- 日期：2026-11-25
- 对应：`docs/design-whiteboard.md` §5 最小验证、`docs/mvp-final/decisions/MVP-ADR-0009-whiteboard-block-markdown.md`「待验证（头号风险）」
- 目的：白板方向目前最大的未验证风险是「Crepe 打开 md 再保存，能不能保住 `^id` 和字节」。这份文档用可复跑的 spike 回答「**Crepe + `^id` + markdown 真源这条路线能不能走**」。
- 产出：`spike/whiteboard/`（样本、可复跑脚本、每项证据）+ 本文
- 环境：Node v24.21.0、`@milkdown/crepe@7.23.0`、`@milkdown/kit@7.23.0`、`mermaid@11.12.0`、`vite@6.3.5`、headless Chrome（`/Applications/Google Chrome.app`，`--remote-debugging-pipe`，零依赖 CDP 客户端）
- 依赖边界：npm 依赖全部装在 `spike/whiteboard/node_modules`，没有全局安装，没动 `~/.dsh`、DSH 安装目录、`driver/hub/cli`

## 结论速览

### 能

| 结论 | 证据 | 复跑 |
|---|---|---|
| **幂等保存成立**：规范化后的 board.md 开 10 次、存 10 次，逐字节 0 差异 | 10/10 全等，基准 2810 字节 · `spike/whiteboard/logs/latest/t1/runs.json` | `node run.mjs --test t1 --runs 10` |
| **Node 侧序列化 == 编辑器 getMarkdown，逐字节** | 两边都是 2810 字节、完全一致 · `logs/latest/t1/pass1.md` vs `logs/latest/t1/node-canonical.md` | 同上 |
| **`^id` 在文本块上保真**：18 个 id 一个不少、一行不移、格式不改、仍归属同一块 | `logs/latest/t2/audit.json`（missing=0 added=0 moved=0 reformatted=0 same-block=18/18） | `node run.mjs --test t2` |
| **段落 / 标题 / 列表 / 引用 的行尾 `^id` 结构保真** | 矩阵 A 项 PASS · `logs/latest/t2b/placements.json` | `node run.mjs --test t2b` |
| **代码块 / mermaid 的 `^id` 有可行放法**：写在块内最后一行注释（`// ^id`、`%% ^id`） | 矩阵 D 项 PASS；`%% ^m1` 同时满足「渲染 + 保 id + 归属代码块」· `logs/latest/t4/mermaid-comment-id.md` | `node run.mjs --test t2b` / `--test t4` |
| **局部写成立**：改中间一个块，diff 只落在该块（20/20 次 ≤ 块行数+2，实测每次只有 2 行：1 删 1 增） | `logs/latest/t3/surgical.json`、`logs/latest/t3/crepe-setmarkdown.json` | `node run.mjs --test t3` |
| **连续 20 次随机改块后 `^id` 保留率 100%** | 18/18 原有 id 尚在、末次 id 总数仍 18 · `logs/latest/t3/crepe-setmarkdown.json` | 同上 |
| **mermaid 在 Crepe 里渲染成 SVG**，节点文案正确，且**渲染不污染存储** | `figures=1 svg=1`；4/4 预期文案命中；doc 里仍是 `code_block`（codeBlocks=3, mermaid=1）；保存后 mermaid 代码块逐字节不变 · `logs/latest/t4/editor.png`、`dom.json`、`after-save.md` | `node run.mjs --test t4` |
| **恶劣正文基本扛得住**：围栏里的 `#`/`\|`、表格转义、中文标点、HTML 注释、1408 字符单行、emoji、四反引号围栏内嵌三反引号 | 7/7 结构检查 PASS；二次保存是固定点 · `logs/latest/t5/hostile.diff.txt` | `node run.mjs --test t5` |

### 不能

| 结论 | 证据 | 复跑 |
|---|---|---|
| **`^id` 不能贴在代码块的围栏行**：围栏 info 串（三个反引号后写 `js ^id`）里的 `^id` 落在 mdast 的 `meta` 上，编辑器 schema 没有这个属性，**id 直接消失** | 矩阵 C 项 FAIL，`fenceInfoStillPresent=false` · `logs/latest/t2b/placements.json` | `node run.mjs --test t2b` |
| **`^id` 不能贴在代码块围栏的下一行**：会变成**独立段落** → 多一个「幽灵块」，代码块本身没有 id | 矩阵 B 项 FAIL；逻辑块数 14→15 · 同上 | 同上 |
| **`^id` 不能按 Obsidian 官方写法贴在表格后面**（独占一行 + 前后空行）：同样变成独立段落 → 幽灵块，而且这行 `^id` 在 Crepe 里是**可见正文**（Obsidian 是隐藏的） | 矩阵 F 项 FAIL · `logs/latest/t2b/idplacements.output.md` | 同上 |
| **`^id` 不能紧贴表格下一行**（无空行）：GFM 把它当成**表格的一行数据**，渲染出来就是一行 `^p12` | 矩阵 G 项 FAIL · 同上 | 同上 |
| **「打开任意手写 md 就 0 diff」不成立**：首次保存必然重排（`-`→`*`、表格对齐补空格、`---`→`***`、代码块后补空行），实测 12 删 12 增 / 4 个 hunk | `logs/latest/t1/pass1.diff.txt` | `node run.mjs --test t1` |
| **非规范文件上的整篇重排会把 diff 放大到全文**：同一处改动，外科式只改 2 行，整篇 reserialize 要改 26 行（5 个 hunk） | `logs/latest/t3/noncanonical-compare.json` | `node run.mjs --test t3` |
| **表格单元格里只有行内 HTML（单独一个 `<br>`，没有任何文本）会被静默丢成空单元格** | `\| <br> \|` → `\|   \|` · `logs/latest/t5b/subset.json`、`logs/latest/t5/hostile.output.md` | `node run.mjs --test t5b` |
| **代码围栏的 info 串会被丢掉**（`meta` 不进 schema）：围栏行写三个反引号 + `js title="x"`，保存后只剩三个反引号 + `js` | `logs/latest/t5b/subset.json` | 同上 |
| **块级图片的 alt 会被改写**：`![描述](a.png)` → `![1.00](a.png)`（根因：`@milkdown/components` 的 image-block 把显示比例写进 alt） | `logs/latest/t5b/subset.json` | 同上 |
| **冲突：编辑器对磁盘变化完全无感知**，裸写盘会静默覆盖别人的改动 | 编辑器看不到外部改动=true、裸写后外部改动丢失=true · `logs/latest/t6/conflict.json` | `node run.mjs --test t6` |

### 未验证

| 项 | 为什么没验 | 怎么补 |
|---|---|---|
| **Obsidian 是否识别代码块 / mermaid 块的 `^id`**（T7） | 本机**没装 Obsidian**（`/Applications/Obsidian.app` 不存在，`~/Library/Application Support/obsidian` 也没有）。官方文档核对见下节 §T7，但**未实机验证** | 装一个 Obsidian，建个 vault，把 `spike/whiteboard/samples/board.md` 丢进去，试 `[[board#^b11]]` 能不能解析 |
| 多用户并发编辑同一篇 board.md | 超出最小验证范围；T6 只记录单次冲突行为 | 需要两个真实会话 + 版本号协议 |
| 大文件（>1000 块）的编辑性能 | 样本只有 20 块 | 生成 1000 块样本压一轮 |
| 图片 / 附件块的端到端（上传、相对路径、渲染） | 只测到「图片 alt 被改写」这一层，没做上传链路 | 需要存储与静态服务 |
| 块引用 UI（`[[board#^id]]` 的渲染、反链、跳转） | 这次只验存储层，没写引用插件 | 引用插件本身就是自研三项之一 |
| `^id` 在编辑器里「不可见」的体验 | 截图里 `^b1`…`^b18` 全是可见正文（见 `logs/latest/t4/editor.png`）；隐藏它要写 decoration 插件，本次只证明了同类插件机制可行（mermaid 预览就是 decoration） | 写 id 隐藏插件，约 30 行 |

## 一句话回答

**能走**：Crepe 上的幂等保存、`^id` 保真、局部写、mermaid 渲染四条主链路全部实测通过，而且 Node 侧序列化与编辑器输出逐字节一致（可以把 0-diff 做成 CI 门禁，不用每次开浏览器）；代价是必须接受三条硬约束——① **平台自己的序列化器是唯一写入口**（任何外部写入都要先规范化，否则每次保存重排全文），② **代码块 / mermaid 的 `^id` 只能写在块内最后一行注释里**（围栏行和围栏下一行都不行），③ **id 隐藏、冲突检测、mermaid 渲染、HTML 白名单四个插件自己做**。不接受这三条，就得改方向。

## 最致命的问题

**`^id` 是一个纯文本约定，没有任何结构锚点 —— 它在文本块上完美工作，但一碰到「非文本块」就无家可归，而 mermaid 图恰好是白板最有价值的块类型。**

实测的五种放法里四种都坏（`logs/latest/t2b/placements.json`）：

| 放法 | 结果 |
|---|---|
| 围栏 info 串（三个反引号 + `mermaid ^id`） | id 直接消失 |
| 围栏下一行 `^id` | 变独立段落（幽灵块），代码块没有 id |
| 表格后一行 `^id`（Obsidian 官方写法） | 变独立段落（幽灵块），且该行在 Crepe 里是可见正文 |
| 表格紧贴下一行 `^id` | 变成表格的一行数据 |
| **块内最后一行注释 `%% ^id`** | **唯一可行的放法**（但 id 写进了代码体） |

后果有三条，都不是「调一下就好」：

1. **id 会漂移**：id 写在代码体里，用户或 Obsidian 一编辑 mermaid 源码就可能把它删掉——而它正是块引用 `[[board#^b11]]` 的目标。删掉不会有任何报错，引用静默失效。
2. **块数不是不变量**：只要用了「围栏下一行」或「表格后一行」这两种写法，第一次保存后逻辑块数就从 14 变 15（`T2b` 实测），「一块白板有 N 个块、每个块一个 id」这个前提只在**推荐写法**下成立。
3. **跨编辑器互相不认**：Obsidian 官方文档只把段落、引用、列表项、callout、表格列为可引用块（§T7），代码块不在列；我们把 id 写进代码体之后，Obsidian 大概率也不认。所以「Obsidian 当可选外部编辑器」这条补充价值，对 mermaid 块基本为零。

第二致命的问题是**「0-diff」只在规范形态下成立**：任何不是由平台序列化器写出来的文件（手写、Obsidian 改过、模型直接写盘），第一次进编辑器都会被重排 12 删 12 增；同样的改动走整篇重排会把 diff 从 2 行放大到 26 行。所以「markdown 真源 + git diff 只落在改动处」必须靠**写入口收口 + CI 门禁**保证，不能靠编辑器自觉。

## 怎么验的

### 环境与做法

| 项 | 值 |
|---|---|
| 编辑器 | `@milkdown/crepe@7.23.0` 默认 feature 集（`spike/whiteboard/src/main.js`） |
| 页面 | Vite 打成一个静态页，headless Chrome 用 `--remote-debugging-pipe` 驱动（零依赖 CDP，复制自 `spike/ui-view/cdp.mjs`） |
| 驱动方式 | 页里暴露 `__mount(md)` / `__getMarkdown()` / `__replaceAll(md)` / `__domStats()` / `__docStats()`，Node 侧通过 CDP 调。`getMarkdown` 在页面里执行，结果回传后写盘比较 |
| 比较方式 | UTF-8 字节比较（`lib/diff.mjs`），差异给到「行号级」；不用 git，避免仓库状态干扰 |
| 块模型 | `lib/blocks.mjs`：remark + GFM 解析，给每个顶层节点算行区间、算 `^id` 归属（含「表格最后一个单元格」「代码块内尾注释」两种特例） |
| mermaid | `src/mermaid.js`：纯 ProseMirror `Decoration.widget`，DIY 预览，**不写文档模型** |
| 一轮耗时 | `--test all --runs 10` 约 5 秒（无真实模型调用） |

### 样本

| 样本 | 内容 | 规模 |
|---|---|---|
| `spike/whiteboard/samples/board.md` | 中英混排、两级标题（h1/h2/h3）、三层嵌套列表、有序列表、引用、两张表格、js/python 代码块、mermaid flowchart、HTML 注释（块级 + 行内）、`---`、572 字符超长段、emoji | **20 个逻辑块 = 20 个 mdast 顶层节点，18 个块带 `^id`**（`html` 与 `thematicBreak` 无文本可用，不带 id） |
| `spike/whiteboard/samples/idplacements.md` | `^id` 的 7 种放法各一个 | 14 块 |
| `spike/whiteboard/samples/hostile.md` | 围栏里含 `#`/`\|`/`^`、表格含 `\|` 与反斜杠、四反引号围栏内嵌三反引号、中文标点与全角符号、HTML 注释、1408 字符单行（1943 字节）、emoji（含 ZWJ 组合） | 15 块 |

## 0. 多页补充验证（2026-11-28 产品变更，待做）

白板从「一块 board.md」改为「需求级 board 目录 + 多页」后，需要补：

1. 每页独立幂等保存：单页 `serialize(parse(file)) === file`；
2. 页级局部写：agent 改 p2 的一个块，p1/p3 文件 diff 为 0；
3. 页创建/改名/删除：页 id 稳定，改名不重写块；
4. 页删除后块引用清理；
5. 同一需求多会议并发编辑同一页的冲突提示（compare-and-swap）；
6. 会议关闭后白板仍可写（无 meeting-scoped lock）；
7. 跨页移动块保持块 id 唯一。

## T1 幂等保存

**做法**：准备 board.md → Crepe 打开 → 等 `create()` resolve + 两帧 → 不做任何编辑 → `getMarkdown()` → 与原文件逐字节比较，跑 10 次。

**结果**：

| 检查 | 结果 |
|---|---|
| 对手写原文件先存一次（规范化） | `-12 +12` 行 / 4 个 hunk，2719 → 2810 字节（`logs/latest/t1/pass1.diff.txt`） |
| 对规范化后的文件开→存 **10 次** | **10/10 逐字节完全相同**（`logs/latest/t1/runs.json`） |
| 对手写原文件连开 3 次 | 3 次输出互相完全相同（编辑器行为确定，不是随机漂移） |
| Node 侧 `stringify(parse(md))` vs Crepe `getMarkdown()` | **2810 字节完全一致** |

**规范化到底改了哪 4 处**（全部可在 diff 里核对）：

1. 无序列表符号 `-` → `*`（remark-stringify 默认 bullet）
2. 表格按列宽补空格对齐（CJK 按字符数算，**中文列在等宽字体里看起来会歪**，但字节稳定）
3. 分隔线 `---` → `***`
4. 代码块与后面的 `^id` 段落之间补一个空行（两个块之间统一 `\n\n`）

**结论**：设计文档里「打开→保存→git diff 为 0 行」这个验收标准，**对手写文件不成立、对平台序列化器产出的文件成立**。这不是坏消息——`Node 序列化 == 编辑器输出` 意味着「规范形态」可以在 Node 里算、可以在 CI 里守：`serialize(parse(file)) === file` 通过，编辑器的 0-diff 就跑不掉。

**复跑**：`cd spike/whiteboard && node run.mjs --test t1 --runs 10`

## T2 `^id` 保真

**做法**：拿规范化后的 board.md 开→存，逐项对照 18 个 `^id`：还在不在、行号变没变、前导空白/表格单元格/前缀文本有没有被改、还归不归同一个逻辑块。

**结果**（`logs/latest/t2/audit.json`）：

| 检查 | 结果 |
|---|---|
| 数量和唯一性 | before 18 / after 18，missing 0、added 0、duplicated 0 |
| 行号 | 18/18 一个都没移动 |
| 格式 | reformatted 0、`\^` 转义 0、零宽字符 0、`^` 后多空格 0、`^` 前少空格 0 |
| 块归属 | 18/18 仍是同一个逻辑块（类型 + 序号都没变） |

**T2b：`^id` 到底能贴在哪些块上**（`node run.mjs --test t2b`，证据 `logs/latest/t2b/placements.json`）

| # | 放法 | 结果 | 说明 |
|---|---|---|---|
| A | 段落 / 标题 / 列表 / 引用：块内行尾 | ✅ | id 保住、仍归同一块 |
| B | 代码块：围栏下一行 | ❌ | 变独立段落 → 多一个幽灵块 |
| C | 代码块：围栏 info 串（三个反引号 + `js ^id`） | ❌ | id **直接消失** |
| D | 代码块：块内最后一行注释 | ✅ | 唯一干净放法 |
| E | 表格：最后一个单元格 | ✅ | id 保住（但会显示在单元格里；枚举规则只认最后一行最后一格） |
| F | 表格：独占一行 + 前后空行（Obsidian 官方写法） | ❌ | 变独立段落 → 幽灵块，且这行是可见正文 |
| G | 表格：紧贴表格下一行 | ❌ | 被 GFM 当成表格的一行数据 |

**据此定的协议（写进了样本）**：

| 块类型 | `^id` 放哪 |
|---|---|
| 段落 / 标题 / 列表项 / 引用 | 块内行尾：`…正文 ^id` |
| 代码块 / mermaid | **块内最后一行注释**：`// ^id`、`# ^id`、`%% ^id` |
| 表格 | **最后一个单元格的末尾**：`\| … ^id \|` |
| 分隔线 / 纯 HTML 块 | 不带 id（没有文本锚点） |

## T3 局部写

**做法**：两条路径各 20 次。

- **平台侧（外科式）**：remark 解析 → 定位第 k 块的行区间 → 只替换那几行 → 比较全文 diff。
- **编辑器侧（setMarkdown）**：`crepe.editor.action(replaceAll(改好的整篇))` → `getMarkdown()` → 和改前比较。

**结果**（`logs/latest/t3/surgical.json`、`logs/latest/t3/crepe-setmarkdown.json`）：

| 检查 | 结果 |
|---|---|
| 平台侧外科式写：diff 只落在目标块 | **20/20**，每次改动都是 2 行（1 删 1 增），目标块外的改动行数 = 0 |
| 编辑器 `replaceAll` 后保存：diff 只落在目标块 | **20/20**，最大 2 行 |
| 连续 20 次随机块修改后 `^id` 保留率 | **18/18 = 100%**，末次 id 总数仍 18 |
| 规范文件上「整篇重排」vs「外科式」 | 都是 2 行（输入本来就规范，两者一样干净） |
| **非规范文件**（手写）上同一处改动 | 外科式 **2 行**；整篇 reserialize **26 行 / 5 个 hunk** |

**结论**：局部写在两条路径上都成立，但**整篇重排只在输入已经是规范形态时才无害**。所以平台写盘必须是「按行区间外科式写 + 块级规范化」，不能「parse → 改 → 整篇 serialize」。

**复跑**：`node run.mjs --test t3`（不依赖 T1，会自己用 Node 侧序列化出规范基准——这一步已被 T1 证明与编辑器逐字节等价）

## T4 mermaid 渲染

**做法**：board.md 里一个 ```mermaid flowchart；用装饰器插件渲染成 SVG；等渲染完成后抓 DOM、截图、再保存一次比对代码块原文。

**结果**（`logs/latest/t4/`）：

| 检查 | 结果 |
|---|---|
| DOM 里有 SVG | `figures=1 svg=1 states=["rendered"]` |
| 节点文案 | 4/4 命中：`打开 board.md` / `保存后零差异?` / `markdown 真源成立` / `改用结构化真源` |
| 保存后 mermaid 代码块 | **逐字节未变** |
| 渲染有没有进文档模型 | 没有：doc 里仍是 `code_block`（topLevel=20, codeBlocks=3, mermaid=1） |
| 变通：`%% ^m1` 写在块内最后一行 | **渲染 + id 保留 + 仍归代码块，三项全过** |

截图：`logs/latest/t4/editor.png`（整页）、`mermaid-figure.png`（单图）、`mermaid-comment-id.png`。

**结论**：mermaid「渲染」和「存储是真代码块」这两件事可以同时成立——**用 decoration 而不是 nodeView，渲染天然不进文档模型**。产品级还缺：折叠源码、渲染错误兜底、增量更新、大图滚动。

**复跑**：`node run.mjs --test t4`

## T5 恶劣正文

**做法**：`samples/hostile.md` 开→存，逐项检查；再把输出开第二遍，确认是固定点。

**结果**（`logs/latest/t5/`）：

| 检查 | 结果 |
|---|---|
| 代码围栏里的 `#` 不变标题 | ✅ |
| 表格里的 `\|` 保留 | ✅ |
| 中文标点（「」『』——……）原样 | ✅ |
| HTML 注释（块级 + 行内）保留 | ✅（`html` 节点原样往返） |
| 超长单行（1408 字符）不被折断 | ✅ |
| emoji（含 ZWJ 组合）保留 | ✅ |
| 四反引号围栏内嵌三反引号 | ✅ |
| 二次保存是固定点 | ✅ 逐字节相同 |
| **表格单元格里只有一个 `<br>`（无任何文本）** | ❌ 整格被丢成空字符串 |
| **Node 序列化 vs Crepe 输出** | ❌ 不一致（3222 vs 3222 字节）——差异正是上面那条丢失 |

**T5b：markdown 白名单探测**（`node run.mjs --test t5b`，证据 `logs/latest/t5b/subset.json`）

14 个构造里 **7 个逐字节不变**；不同的 7 个分两类：

- **真丢内容（3 个）**：
  - 表格单元格只有行内 HTML（`<br>` 独占一格）→ **空单元格**
  - 围栏 info 串（` ```js title="x" `）→ **`title` 丢掉**
  - 块级图片 alt（`![描述](a.png)` → `![1.00](a.png)`）→ **alt 被写成显示比例**（根因 `@milkdown/components` image-block；**关掉 Crepe 的 `image-block` feature 后恢复正常**，已实测）
- **只是规范化（4 个，语义等价）**：表格对齐、`<br>`→`<br />`、`- [ ]`→`* [ ]`、行尾两空格硬换行→`\`

**结论**：board.md 需要一个**明确的 markdown 白名单**（建议：段落/标题/列表/引用/表格/代码块/分隔线/图片，**禁止行内 HTML 标签、禁止代码围栏 info 串**），并在写盘前用「Node 序列化 vs 编辑器序列化」的字节比较当**丢失探测器**——两个结果不等，就是编辑器吃掉了东西。这一条可以直接做成 CI 用例。

## T6 冲突（可选，只记录）

**做法**：编辑器打开 board.md → 外部进程改写同一个文件 → 看编辑器保存会怎样。

**结果**（`logs/latest/t6/conflict.json`）：

| 观察 | 值 |
|---|---|
| 编辑器/页面能看到外部改动吗 | **不能**（Crepe 不监听文件系统，页面也拿不到 fs） |
| `getMarkdown()` 会变吗 | 不会，还是打开时那份 |
| 裸写盘会发生什么 | **外部改动被静默覆盖**（比对 `board.on-disk-after-save.md` 即可看到外部那句消失） |

**结论**：编辑器不提供任何冲突保护，**必须由平台在写盘前做版本比对（compare-and-swap）**。参考 Obsidian 自己用 diff-match-patch 合并且可能产生重复文本——不要照抄。

**复跑**：`node run.mjs --test t6`

## T7 Obsidian 对代码块 `^id` 的识别（未验证）

**本机没装 Obsidian**：`/Applications/Obsidian.app` 不存在，`~/Library/Application Support/obsidian` 也没有。所以**未实机验证**。

只能做一手文档核对（[Obsidian Help · Internal links](https://obsidian.md/help/links)，抓取于 2026-11-25）：

- 原文定义：「A block is a unit of text in your note, such as **a paragraph, block quote, or list item**.」
- 结构化块的写法：「For *structured blocks* (**lists, quotations, callouts, tables**), the block identifier should be on a separate line, with a blank line before and after」
- 同一个页面还明确写了：「**We do not support links to specific parts of quotations, callouts, and tables.**」（引文/提示框/表格的“局部”不支持，只能整块引用）
- id 字符集：「Block identifiers can only consist of the letters A-Z and a-z, the digits 0-9, and dashes.」（我们的 `^b11` 合规）
- 同一页面「Invalid characters」小节还提醒：文件名/链接目标里含 `# \| ^ : %% [[ ]]` 这些字符「may not work as a link」

**结论（文档层面）**：官方列举的可引用块只有段落、引用、列表项、callout、表格，**代码块不在列**；这一条与设计文档里「官方只列了列表/引用/callout/表格」的判断一致。所以「mermaid 块的 `^id` 能被 Obsidian 识别并用于 `[[board#^b11]]`」**按文档应当不支持，但未实机证伪**。T2b 的 F 项还顺带证明了 Obsidian 的表格官方写法（`^id` 独占一行 + 前后空行）在 mdast 里是独立段落——两边的块模型本来就不一样。

**要真验怎么做**：装 Obsidian → 新建 vault → 把 `spike/whiteboard/samples/board.md` 放进去 → 在另一篇笔记里输入 `[[board#^b11]]`，看能否建议出这个块、预览是否指向那张图。

## 对设计的影响（建议改什么）

1. **`^id` 协议要写死放法**（不要只说「行尾」）：
   - 文本块（段落/标题/列表/引用）：行尾 ` … ^id`
   - 代码块 / mermaid：**块内最后一行注释**
   - 表格：**最后一个单元格末尾**
   - 分隔线 / 纯 HTML 块：不带 id
2. **平台序列化器必须是唯一写入口**，并在 CI 里守 `serialize(parse(file)) === file`；否则「git diff 只落在改动处」不成立。
3. **写盘用「行区间外科式 + 块级规范化」**，禁止整篇 reserialize（非规范输入上 2 行 vs 26 行）。
4. **板级 markdown 白名单**：禁行内 HTML 标签、禁代码围栏 info 串；图片建议**关掉 Crepe 的 `image-block` feature**（否则 alt 被写成 `1.00`）。
5. **四个必写插件**（原 ADR 说三个，这里多一个）：
   - `^id` 解析 + 序列化保留（Node 侧 remark 插件，3–5 人日）
   - **`^id` 对用户不可见**（decoration，编辑器里现在 `^b1`…`^b18` 全是可见正文）
   - mermaid 渲染（decoration 即可，已验证）
   - **写盘版本比对 / 冲突提示**（编辑器完全不提供）
6. **「Obsidian 当可选外部编辑器」这条要降级**：它不认代码块的 id，表格的 `^id` 写法两边还不一样；把它定位成「只读预览」比「可编辑」现实。
7. **块引用 `[[board#^id]]` 只保证文本块可靠**；要引用一张 mermaid 图，现实做法是引用它所在的**小节标题**，而不是块 id。

## 附录

### 复跑

```bash
cd spike/whiteboard
npm install
npm run build
node run.mjs --test all --runs 10        # 全套，约 5 秒
```

单跑与逐项证据见 [`spike/whiteboard/README.md`](../spike/whiteboard/README.md)。每轮证据写 `spike/whiteboard/logs/<时间戳>/`，并同步到 `spike/whiteboard/logs/latest/`（本文引用的都是 `logs/latest/`）。

### 证据索引

| 文件 | 内容 |
|---|---|
| `logs/latest/report.json` | 全部检查的机器可读汇总（PASS 29 / FAIL 8 / 记录 13） |
| `logs/latest/t1/pass1.diff.txt` | 首次规范化的 4 个 hunk 原文 |
| `logs/latest/t1/runs.json` | 10 次幂等保存的逐次结果 |
| `logs/latest/t2/audit.json` | 18 个 `^id` 的逐项前后对照 |
| `logs/latest/t2b/placements.json` | 7 种放法的逐项结论 |
| `logs/latest/t3/surgical.json` / `crepe-setmarkdown.json` / `noncanonical-compare.json` | 局部写的 20+20 次结果与非规范输入对照 |
| `logs/latest/t4/editor.png`、`mermaid-figure.png`、`mermaid-comment-id.png` | 渲染截图 |
| `logs/latest/t5/hostile.diff.txt`、`node-canonical.md` | 恶劣正文的 diff 与丢内容探测器对照 |
| `logs/latest/t5b/subset.json` | 14 个 markdown 构造的往返矩阵 |
| `logs/latest/t6/conflict.json` | 冲突行为记录 |
