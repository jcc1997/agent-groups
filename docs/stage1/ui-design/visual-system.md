# Agent Groups 视觉系统（Layer 2 · 项目层）

> 说明：本文保留首版视觉系统事实值；其中「上下文卡 / 议程 / 会议卡」等交互已由当前 Vue 原型和 `15-ui-interaction-spec.md` 取代。


- 状态：已定稿，后续所有产品页面沿用
- 通用方法：见 [`ui-framework.md`](ui-framework.md)（Layer 1）
- 机器可读 token：[`theme-tokens.json`](theme-tokens.json)
- 方向：「简报台 / The Brief」
- 参考：Linear / Vercel Geist / Stripe / Raycast / Notion
- 实现载体：当前 Vue 原型 `prototype-vue/`；旧单文件 HTML 原型已删除，Vue 原型是唯一实现
- 原则：只改视觉表达，不改信息架构、功能与交互流程

## 1. 气质

把产品当成**每天早上送到桌上的一份决策简报**：

- 安静、可信、有判断力；
- 排版负责层级，颜色只负责「哪里需要你」；
- 一屏一个 solid 主操作；
- 细节默认收起，证据按需展开；
- 不用装饰性动效，不用 emoji 当图标。

## 2. 颜色 token

### 亮色

| Token | 值 | 用途 |
|---|---|---|
| `--paper` | `#f8f6f1` | 页面底（比初版提亮） |
| `--sheet` | `#fffdf9` | 卡片 / 面板 |
| `--sheet-2` | `#f9f6ef` | 次级面板 / 只读块 |
| `--sheet-3` | `#f3efe7` | 更深一层背景 |
| `--ink` | `#1b1a17` | 主文字 |
| `--ink-2` | `#45413a` | 正文/次级 |
| `--muted` | `#6e6a62` | 辅助文字 |
| `--hair` | `#e1dcd1` | 1px 分隔线 |
| `--hair-strong` | `#cbc5b7` | 强分隔线/边框 |
| `--copper` | `#a04e2c` | 唯一强调色 |
| `--copper-ink` | `#8c3f23` | 强调色文字 |
| `--copper-soft` | `#f3e4d9` | 强调底色 |
| `--green` | `#2c6a4f` | 通过/可用 |
| `--amber` | `#8a6118` | 等待/注意 |
| `--red` | `#a03b30` | 打回/危险 |

### 暗色

| Token | 值 |
|---|---|
| `--paper` | `#121210` |
| `--sheet` | `#1a1916` |
| `--ink` | `#efeae0` |
| `--muted` | `#a49d90` |
| `--hair` | `#2c2a25` |
| `--copper` | `#d68f63` |
| `--copper-ink` | `#e0a079` |
| `--green` | `#7fbda0` |
| `--amber` | `#d6ae6f` |
| `--red` | `#e28c82` |

规则：

- 一个强调色（铜）；语义色只用于状态；
- 不要用彩色 badge 给「所有类型」上色，优先级靠位置和字重；
- 正文与 muted 文本对比度达到 WCAG AA。

## 3. 字体

| 层 | 字体 | 用途 |
|---|---|---|
| Display | `Iowan Old Style / Palatino / Songti SC / Noto Serif SC` | 页面标题、房间标题、引导大标题 |
| UI | `-apple-system / SF Pro Text / PingFang SC / Microsoft YaHei` | 正文、按钮、表单 |
| Mono | `SF Mono / JetBrains Mono / Menlo` | 编号、时间、版本、token、kicker |

字号阶梯：

- 页面标题 40px / serif / 500；
- 房间标题 24–28px / serif；
- 区块标题 18–20px / serif；
- 正文 14px / sans；
- 辅助 12px / sans；
- 元信息 10–11px / mono / letter-spacing 0.08em。

规则：

- 标题用衬线，正文/控件用 sans，机器信息用 mono；
- 数字用 tabular（mono 或 `font-variant-numeric: tabular-nums`）；
- 不用自定义 webfont（单文件约束）；正式发布应自带 display serif 或子集。

## 4. 间距 / 圆角 / 边框 / 阴影

- 间距：4 的倍数；页面边距 48px（桌面）/ 16px（手机）；区块间距 32–48px；
- 圆角：`--r-xs 3px`、`--r-sm 6px`、`--r-md 8px`、`--r-lg 12px`、`--r-full 999px`；
- 边框：1px hairline；只画一次；不要卡片套卡片；
- 阴影：只有弹层/浮层用 `--shadow-pop` / `--shadow-modal`；sheet 不用阴影；
- 分隔：用 1px hairline + 留白，而不是深色边框。

## 5. 布局

- 顶栏：品牌 + 当前页动作 + 连接/主题/设置，无全局项目切换；
- 左侧导航：Leader / 项目 / 设置；
- 主内容：最大宽度与页面类型相关；Leader 页为「列表 + 房间」；
- 房间：上下文卡 + 聊天时间线 + composer；
- 设置：编号区块 + 粘性索引 + 两栏行。

响应式：

- ≥ 1024：侧栏 + 主内容；
- 768–1023：收起侧栏；
- < 768：底部 tab；列表 → 详情；单列；
- 触控目标真实实现应 ≥ 44px（当前原型 34–38px 是已知差距）。

## 6. 图标

- 统一 1.5px 线性 SVG；
- 不用 emoji、不用字符图标；
- 尺寸 14/16/18/20；与文字基线对齐；
- 图标只做辅助，不承担唯一语义；Leader / Secretary 列表行状态图标以 `title` + 行 `aria-label` 承载语义。

## 7. 组件规范

### 按钮

- `btn`：描边、透明底；
- `btn-solid`：铜色实底、反白字；一屏一个主操作；
- 开关（switch）选中态用铜色；
- `btn-quiet`：无边框文字按钮；
- `btn-danger`：红字/红边，用于打回/刷新 token；
- 尺寸：sm / 默认；圆角 6px。

### 表单

- label 在控件上方，12px muted；
- input/select/textarea：1px hairline，6px 圆角，focus 用铜色 ring；
- 表单两栏网格（桌面），手机单列；
- 高级项可折叠，默认值可用。

### 状态与标签

- 状态不只靠颜色：Leader / Secretary 列表行使用小状态图标（idle / working / meeting / stopped），图标带 `title`，状态计入行 `aria-label`；行内不显示英文状态文案。其他位置的状态仍可「状态点 + 文本」；
- tag：小号、描边、无彩色底；
- 不用彩色 pill 区分业务类型。

### 房间

- 房间 tab：文字 + 细下划线；进行中有小圆点；
- 上下文卡：单层 sheet，不用卡片套卡片；
- 聊天：发言人组 + 文本；消息文本 / 气泡最大宽度约为消息列宽的 72–78%，不铺满整列；boss 消息右对齐并沿用同一比例；leader room / boss room / meeting room / acceptance room 一致；boss / secretary 消息用弱底色与字重区分，不用左侧批注线；
- composer：单行输入 + 一个实底发送按钮 + 键盘提示。

### 列表

- leader 列表：行式，不是卡片瀑布；
- 行内：名字、状态图标、一句话、meta；
- 头像：Secretary 使用独立专属头像资产，不与 leader 共用，所有出现处一致；其他 agent 按 seed 派生。
- 选中：浅底 + 文字变深/字重变化 + 条目外部左侧 gap indicator；条目内部不用左侧彩色装饰线，也不用大圆角高亮块。

### 选中与强调线（全局规则，2026-12-15）

- **选中 / active 只使用左侧 gap indicator**：一条 2px、位于条目**外部左侧间隙**的短竖线（现有导航、Leader 列表已实现）；
- **禁止用任意单侧 border（上/下/左/右）加粗或着色**表示选中、状态或强调，也禁止左侧 inset 阴影 / 左侧色条；
- 消息卡、审批卡、会议请求卡、线程、引用块、回复 chip、会议卡等**不用单侧边框表达状态**；改用背景、整圈边框、标签或状态点；
- 结构性分隔（例如会议两栏之间的 1px hairline）可以保留，但它必须是中性 hairline，不能加粗、改色变成选中/强调线；Tab 的底部下划线是导航语义，例外。
- 全局适用于所有页面、所有角色、桌面与手机。

### 弹层 / Toast

- 弹层：单层 sheet，最大宽度 560px，标题 + 内容 + 底部动作；
- 危险操作二次确认；
- Toast：墨色底反白，2.5s 自动消失，不堆叠。

### 空 / 载入 / 错误

- 空：一句话 + 一个下一步；
- 载入：骨架屏，不用 spinner 满屏；
- 错误：行内错误 + 重试；
- 离线：顶部细条，不清空内容。

## 8. 引导（Onboarding）

- 全屏、分步、可跳过；
- 品牌页：左标题 + 右「简报卡」；后续步骤：说明 + 视觉示例；
- 进度 dots、上一步/下一步/跳过；
- 首次进入唯一品牌曝光位置；设置里可重看。

## 9. 可访问性

- 对比度 AA；
- 状态不只靠颜色；列表行状态图标有 `title`，状态计入行 `aria-label`；
- 键盘：Tab / Enter / Esc；
- focus 可见（铜色 ring）；
- `prefers-reduced-motion` 关闭动效；
- 触控目标 44px 目标（真实实现补 hit slop）。

## 10. 使用规则（Do / Don't）

**Do**

- 标题用 serif，正文用 sans；
- 颜色只表达「需要你 / 通过 / 注意 / 危险」；
- 一屏一个主操作；
- 先排版、后装饰；
- 用留白和 hairline 分层。

**Don't**

- 不要 emoji 图标；
- 不要多层卡片套卡片；
- 不要给每种类型一个高饱和 badge；
- 不要用多个强调色；
- 不要给 sheet 加阴影；
- 不要用装饰性动画。

## 11. 落地方式

- 单文件原型里所有 token 都在 `:root` / `html[data-theme="dark"]`；
- 组件 CSS 以 `.btn`、`.sheet`、`.room-*`、`.def-*`、`.config-*` 等命名；
- 新页面优先复用现有组件类，不新增视觉语言；
- 后续若换品牌色，只替换 `--copper` 一族与字体 token，结构不动。

## 13. 扩展组件

### 搜索

- 弹层：输入框 + 分组结果行；类型用 mono 小字，标题用正文强调；
- 结果行 hover 用 sheet-2；
- 无结果一句话，不插图。

### Leader 配置

- 顶部 page head + 右侧取消/保存；下面 tab 下划线；
- 表单两栏网格；提示词为只读块 + 可编辑 textarea；
- Skills/工具用行式开关；团队用行式列表。

### 团队列表

- 行式：头像、名字、角色 tag、状态点、当前任务；
- 右侧「启动/停止」+「配置」；
- 创建 niuma 用弹层。

### 白板

- 需求级独立工作区，不是 drawer；桌面白板主区 + 底部居中悬浮讨论窗，手机白板/讨论 tab；
- 悬浮讨论收起为只有输入框+发送的紧凑条，不消失；focus 输入框自动展开；展开态 hover 参会人数显示名单；
- 远程更新自动同步，不使用全局「重新加载」横幅。
- 白板多页：标题下页 tab，页是主题不是会议；
- 块用 hairline 分隔，不用卡片套卡片；左侧预留 gutter（桌面 38px / 手机 30px），hover/选中才出现拖拽手柄；
- 选中态用整块背景 `--sheet-3`，不用左侧彩色装饰线；
- 块 id 和复制链接不放在右侧；拖拽手柄、复制链接都在左侧 gutter，相对 block 垂直居中；
- boss 只编辑简单文本；表格/mermaid 只读，结构由 agent 维护；
- 块 meta：mono 块 id + 类型 tag + 右侧动作；
- mermaid 用真实渲染器；源码可编辑；
- 编辑态 textarea mono，保存/取消在块底；
- 需求关闭/归档后只读；会议结束不锁定。

### 数据 / 诊断

- 数据：目录、平台托管 git、重置演示，行式；不做备份/导出/恢复。

## 12. 动效

- 时长：hover/按下 120–180ms；展开/收起/页面切换 200–280ms；
- 缓动：`cubic-bezier(0.2, 0.7, 0.2, 1)`；
- 讨论面板展开/收起：高度 + 透明度 + header 高度过渡（280ms）；
- 页切换：块内容淡入 + 2–4px 位移（220ms）；
- 不用装饰性循环动画；
- `prefers-reduced-motion: reduce` 下关闭全部过渡/动画。

## 13. 已知取舍

- 衬线标题有「慢」的风险，只用于标题层；
- 无自定义 webfont，Windows 下 serif 回落到 Georgia/宋体；
- 铜色是方向选择，若品牌要求蓝可单 token 替换；
- 真实实现应补 44px 触控、完整 i18n、暗色对比度审计。
