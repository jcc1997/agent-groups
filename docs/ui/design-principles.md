# UI 设计原则

Agent Groups 的 Web UI 是一个工作台，不是营销页：信息要能被快速扫描、比较和重复操作。本页写产品当前的视觉与交互方向，作为改页面前后的判断依据；token 的逐项取值见 [tokens](tokens.md)，交付前的检查项见 [checklist](checklist.md)。

## 产品调性

- **简报台 / 印刷编辑感**：暖纸底（`--paper`）、墨色正文（`--ink`）、铜色强调（`--copper`）、1px 发丝线（`--hair`）。界面安静、克制，重点靠字号、留白和层级，不靠装饰。
- **工具优先**：页面第一屏就是可用的工作界面。不放营销式大图、超大 hero 或卡片堆叠；标题、目录、列表、表单直接进入工作状态。
- **一层只做一件事**：页面壳 → 索引列 → 内容列，层级靠布局和分隔线表达；不用阴影、渐变或彩色块堆出层级。阴影只给真正的浮层（`--shadow`）。
- **一致大于新颖**：同一类控件在项目页、房间页、设置页、看板里用同一套 token 和同一套状态；新页面先复用现有 shell 与组件库（`web/src/components/ui`）。

## 层级与密度

- 每个页面固定一个页面头：左侧主标题（`--serif`，`--page-title-size`）+ 一行副标题（`--muted`，`--page-sub-size`），右侧同级操作。跨页面尺寸和位置一致。页面内不再有第二个页面级标题；项目区域的页头分级、插槽与返回语义见 [页头与页面骨架](page-header.md)。
- 信息密度偏高是可接受的：工作台里一屏多看几条比大留白更重要。行高紧凑（列表行 44px 起、正文 13–14px），区块之间用 `--space-4`–`--space-6` 分隔。
- 列表用整行背景表达 hover / selected；选中态是圆角填充或着色底（例 `color-mix(in srgb, var(--copper) 12%, var(--sheet))`），**禁止只用左侧一条 border** 作为选中态。
- 聊天与正文有可读宽度上限：房间内容 `--room-inner-max`（900px）、对话列 `--chat-measure`（760px）、消息 `--message-max`（76%）；让内容居中留白，不贴着窗口边缘拉伸。
- 弹窗和浮层只在其归属上下文里出现；页内可展开内容（折叠面板、设置分组）就地展开，不跳页。

## 排版

- 衬线（`--serif`）用于标题与名字：页面标题、房间名、卡片标题、品牌；无衬线（`--sans`）用于正文、按钮、表单、导航；等宽（`--mono`）用于 kicker、编号、meta、路径和代码。
- 正文默认 14px / 1.55；消息正文 13px / 1.7；meta 与 kicker 9–10px 大写并加 `letter-spacing`。标题不超过 3 档（页面 40px、区块 22–28px、卡片 16–20px）。
- 小号全大写标签（kicker）只做分类锚点，不写完整句子；一行里不要同时出现两个以上大写 kicker。
- 中文与拉丁混排时保持同一行高；数字对齐全用等宽。不做逐字加宽或负字距的特例（现有标题的 `-0.02em` 是唯一例外）。

## 图标与插画

- 图标统一用 `web/src/components/ui/Icon.vue`：24×24 viewBox、`stroke="currentColor"`、`stroke-width: 1.5`、圆头圆角、`aria-hidden`；大小默认 16，行内 13–15，页头图标按钮用 16。
- 图标按钮是圆形或圆角 ghost：页头 40×40，行内 28–32；默认无边框、无背景，hover 才显底色（`--sheet-2`），`focus-visible` 保留清晰焦点环。按钮必须带 `aria-label` 或 `title`。
- 能用熟悉图标就不用文字按钮：保存/复制/刷新/关闭/展开用图标；文字按钮只给明确的命令（如「重试」「新建」）。
- 不画装饰性插画、渐变球或氛围图；空状态用标题 + 一句说明 + 操作按钮（`EmptyState`），不配插画。

## 布局栅格

- 应用壳固定：顶栏 `--layout-topbar`（56px）+ 左侧全局导航 `--layout-sidebar`（208px，DesktopShell 会按导航宽度覆盖）；主区水平留白 `--layout-page-x`（40px）、顶部 `--layout-page-y`（32px）、底部 `--space-11`（44px）。
- 内容列上限 `--layout-content-max`（1240px）。左右双栏用 CSS grid：索引列定宽（`--layout-leader-index` 280px、`--settings-index` 176px），内容列 `minmax(0, 1fr)`，列间距来自 tokens。
- 拆栏用 `SplitLayout` / `.ui-split`；主列 `min-width: 0`，长内容不撑破栅格。
- 固定格式元素用稳定尺寸（`aspect-ratio`、`min-height`、固定行高），hover/loading/文案变化不能导致布局跳动。

## 反馈与动效

- 状态反馈先于装饰：可用 `StatusDot`（`--green` 在线、`--amber` 进行中、`--red` 错误、`--muted` 空闲）、`Tag`、`ErrorBanner`、`ToastHost`。
- 动效只表达空间关系：进入/切换用短位移+淡入（房间切换 260ms），开关 140ms，折叠 180–280ms；统一用 `--ease`。不做弹跳、循环动画或吸引注意的闪烁。
- 破坏性动作必须二次确认（`ConfirmHost`），确认按钮用 `--red` 系；失败要能重试（`ErrorBanner` 的 retry）。
- 长操作显示进度或 working 指示；不要让用户点了没反应。提交中禁用按钮并保留可读文案。

## 深浅色

- 默认浅色；顶栏与设置页提供主题切换，状态写在 `html[data-theme="dark"]`。深色只覆盖颜色 token（`tokens.css` 的 dark 块），组件代码不写深浅色分支。
- 新组件只用语义 token（`--paper`、`--sheet`、`--sheet-2`、`--ink`、`--muted`、`--hair`、`--copper` 等），颜色落在 token 上就自动获得深色模式。
- 深色下铜色变浅，所以铜色实心底上的前景用 `--on-copper`（深色下翻成深墨色），不要写死白色。
- 深色不降低对比度，也不靠把浅色反转了事：surface 三层仍要能区分（`--paper` < `--sheet` < `--sheet-2` < `--sheet-3` 的明度递增）。

## 无障碍

- 对比度：正文与背景按 WCAG AA（4.5:1）取舍；弱化文字（`--muted`）只用于非关键信息；大标题与强调色也要保证可读。
- 焦点：所有可交互元素要有 `:focus-visible` 可见焦点（2px `--copper` outline / 3px 焦点环）；禁止 `outline: none` 之后不给替代反馈。
- 语义：图标按钮有 `aria-label`/`title`；状态点用 `role="img"` + `aria-label`；错误横幅 `role="alert"`；开关用 `aria-checked`；表格/列表有可读标题。
- 键盘：不依赖 hover 才能看到的信息；弹窗焦点进入并在关闭后归还；Esc 关闭浮层。
- 减少动效：`prefers-reduced-motion` 目前还没有全局处理，新增动效时应加 reduce 降级（关闭位移/循环动画），见 [checklist](checklist.md)。

## 响应式

- 断点是固定阈值而不是 token：`720px` 移动/桌面分界（`max-width: 720px` 移动，`min-width: 721px` 桌面），`900px` 中等宽度，`980px` 窄桌面。
- 窄屏优先保证一列可读：侧栏收起，内容列占满，输入区贴底并使用 `--safe-bottom`；标签页可横向滚动。
- 文字必须装得下：长单词/长路径允许换行或省略（`text-overflow: ellipsis` + `title`），不能溢出按钮、卡片或与相邻内容重叠。
- 深色/浅色、窄屏/宽屏都按同一套 token；不写仅某一断点可用的内联像素尺寸。

## 空 / 加载 / 错误态

- 空态：`EmptyState`，一句标题 + 一句说明（可选）+ 主操作按钮；说明告诉用户下一步做什么，不复述功能。
- 加载态：首次加载用 `Skeleton`（`text` / `row` / `chat` / `card`），维持最终高度不跳动；不要盖在已有内容上。刷新/重连用 `WorkingAgentsPill` 或行内进度，不用遮罩整页。
- 错误态：`ErrorBanner`（`role="alert"`）说明发生了什么 + 下一步；可重试就带重试按钮；局部失败不打断整页。
- 空态、加载态、错误态都只用现有 token，深浅色一致。

## Anti-patterns

- 营销式布局：大 hero、分隔式 banner、装饰性大图、渐变背景、孤立的彩色卡片。
- 只有一条左边框的「选中态」；用左竖条时必须是「高亮背景 + 2px 圆角铜条」的完整模式（同 `.nav-item.active`）。
- 在组件里写死颜色、`padding: 12px` 之类的裸值（间距用 `--space-*`，颜色用语义 token）。
- 卡片里再套卡片；页面区块做成漂浮卡片。
- 新开一套圆角、字号或间距阶梯；新造一组与现有 token 同义的命名。
- 一个页面多个不同尺寸/位置的「页头」。
- 无 `aria-label` 的图标按钮、无焦点可见状态的控件、只靠颜色区分状态。
- 用过渡或循环动画掩盖加载/错误，而不是给出真实状态。

## 交付前 Checklist

完整检查项见 [checklist](checklist.md)。
