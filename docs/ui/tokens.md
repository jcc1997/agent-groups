# UI tokens 参考

Agent Groups Web UI 的设计 token 用 CSS 自定义属性表达。**权威定义是 CSS 本身**，本页只把它们逐项写清，不另起一套 token：

| 来源 | 内容 |
|---|---|
| [`web/src/styles/tokens.css`](../../web/src/styles/tokens.css) | 间距、safe-area、外壳布局、页头、房间、设置页、看板几何 |
| [`web/src/styles/app.css`](../../web/src/styles/app.css) 的 `:root` | 颜色与 surface（浅色）、字体栈、阴影、缓动、列表表面；深色模式在 `html[data-theme="dark"]` 里覆盖颜色 |
| [`web/src/styles/message-width.css`](../../web/src/styles/message-width.css) 的 `:root` | 对话行宽（`--message-max`、`--chat-measure`、`--chat-gutter`） |

同源检查：`go test ./internal/domain/agents -run TestDocsUI -count=1`。它解析上面三个 `:root` 块，要求本页逐项登记（值一致、深色覆盖一致），不许出现 CSS 里不存在的 token，并校验 `docs/ui` 里提到的每个自定义属性名都真实存在。改 token 时同一个 PR 改 CSS 和本页。

## 使用规则

- 组件只用 `var()` 引用 token，不复制 token 的值；本页不定义第二套命名。
- 新 token 先落进上面三个 CSS 源文件之一，再在本页登记；还没落地的计划 token 不写进表格，放在文末「待补 token」。
- 颜色一律用语义 token（`--paper`、`--sheet`、`--ink`、`--muted`、`--hair`、`--copper` 等）。深色模式只通过 `html[data-theme="dark"]` 的覆盖生效，组件里不写深浅色分支。
- 表头约定：第一列写反引号包裹的 token 名；值列放反引号原文。颜色表五列（浅色 / 深色），其余四列（值 / 用途 / 何时用）。
- 字面量颜色（`rgba(...)` 焦点环等）和尚未 token 化的圆角/字号不在本页；见 [design principles](design-principles.md) 与全 UI 盘点。

## 现状说明

- `tokens.css` 是从原型 1:1 还原来的，其中 23 个几何 token 目前没有任何 `var()` 引用（`--layout-page-bottom`、`--nav-pad-x`、`--nav-pad-top`、`--nav-pad-bottom`、`--nav-item-height`、`--room-head-px`、`--room-head-pt`、`--room-head-gap`、`--room-inner-max`、`--room-body-px`、`--room-body-pt`、`--room-body-pb`、`--room-tabs-gap`、`--room-tabs-mt`、`--room-tab-pad`、`--composer-px`、`--composer-pt`、`--composer-pb`、`--msg-gap`、`--board-block-pt`、`--board-block-pb`、`--space-13`、`--space-30`），对应样式仍以字面值写在 `app.css` 等文件里。本页照实登记其设计用途，接线与清理留给后续 UI 梳理。
- 颜色、字体、阴影、缓动、列表表面定义在 `app.css` 的 `:root`，不在 `tokens.css`；这是当前单一权威的现状，不要在 `tokens.css` 里再造一组同名 token。
- 字号、圆角、动效时长大多仍是直接值（见「圆角与形状约定」与「阴影与动效」）。

## 颜色与 surface

浅色是默认主题，深色由 `html[data-theme="dark"]` 整体替换；两列值必须与 `app.css` 一致。

| Token | 浅色 | 深色 | 用途 | 何时用 |
|---|---|---|---|---|
| `--paper` | `#f8f6f1` | `#121210` | 页面底色（暖纸白） | 顶栏、页面背景、最外层壳 |
| `--sheet` | `#fffdf9` | `#1a1916` | 主内容表面（卡片、房间、行表面） | 内容面板、导航选中态、列表表面 |
| `--sheet-2` | `#f9f6ef` | `#211f1b` | 次级表面 / hover 底色 | 行 hover、次级卡片、图标按钮 hover |
| `--sheet-3` | `#f1ece2` | `#28251f` | 第三层填充 | 输入框底、开关轨道、禁用块底 |
| `--ink` | `#1b1a17` | `#efeae0` | 正文与主标题墨色 | 标题、正文、选中文字 |
| `--ink-2` | `#45413a` | `#cfc8bb` | 次级正文 | 导航文字、次级说明、hover 边框 |
| `--muted` | `#6e6a62` | `#a49d90` | 弱化信息 | 副标题、meta、占位符、提示文案 |
| `--hair` | `#e1dcd1` | `#2c2a25` | 1px 分隔线 | 分组线、表格线、面板边框 |
| `--hair-strong` | `#cbc5b7` | `#403c34` | 强调分隔 / 控件描边 | 默认按钮与输入框边框、头像描边 |
| `--copper` | `#a04e2c` | `#d68f63` | 品牌强调色（铜） | 选中竖条、主按钮、焦点环、进度与强调文字 |
| `--copper-ink` | `#8c3f23` | `#e0a079` | 铜色文字 / 主按钮 hover | 主按钮 hover、链接、强调标签文字 |
| `--copper-soft` | `#f3e4d9` | `#3a281e` | 铜色浅底 | Boss 气泡、选中项底色、强调标签底 |
| `--green` | `#2c6a4f` | `#7fbda0` | 成功 / 在线 | 在线圆点、成功状态文字 |
| `--amber` | `#8a6118` | `#d6ae6f` | 进行中 / 注意 | busy 圆点、警告提示 |
| `--red` | `#a03b30` | `#e28c82` | 错误 / 危险 | 错误文字、告警圆点、破坏性操作 |
| `--red-soft` | `#f5e3e0` | `#3a2220` | 错误浅底 | 错误横幅、告警标签底 |
| `--on-copper` | `#fff` | `#1a1916` | 铜色实心底上的前景 | 主按钮、批准卡、看板主操作 |
| `--cover-fg` | `#f3eee4` | `#1a1916` | 墨色封底（访问门）上的前景 | 访问门大图/封面上的文字 |

## 字体

| Token | 值 | 用途 | 何时用 |
|---|---|---|---|
| `--serif` | `"Iowan Old Style", "Palatino Linotype", Palatino, "Songti SC", "Noto Serif SC", serif` | 编辑感衬线字体栈 | 页面标题、房间名、卡片标题、品牌字 |
| `--sans` | `-apple-system, BlinkMacSystemFont, "SF Pro Text", "Helvetica Neue", "PingFang SC", "Microsoft YaHei", sans-serif` | 系统无衬线字体栈 | 正文、按钮、表单、导航 |
| `--mono` | `ui-monospace, "SF Mono", "JetBrains Mono", Menlo, Consolas, monospace` | 等宽字体栈 | kicker、编号、meta、路径、代码与标签 |

字号、行高的 token 分散在「页头 / 房间 / 设置 / 列表」各节的尺寸 token 里；没有全局字号阶梯，新增时优先复用已有尺寸 token。

## 间距

4px 基准步进。整数 step（`--space-1` 到 `--space-14` 及以上）用于新布局；带小数后缀的是原型精确值，只在已有布局对齐时使用。

| Token | 值 | 用途 | 何时用 |
|---|---|---|---|
| `--space-0-25` | `1px` | 最小步进 | 徽章内边距、1px 级细调 |
| `--space-0-5` | `2px` | 半步 | 紧凑标签上下间距 |
| `--space-0-75` | `3px` | 半步 | 行内元素微调、标签描边间距 |
| `--space-1` | `4px` | 1 步 | 图标与文字、紧凑行内间隔 |
| `--space-1-25` | `5px` | 半步 | 小按钮内边距 |
| `--space-1-5` | `6px` | 半步 | 按钮内图标间距、字段行间距 |
| `--space-1-75` | `7px` | 半步 | 小按钮纵向内边距、按钮组间距 |
| `--space-2` | `8px` | 2 步 | 控件内边距、卡片内小间距 |
| `--space-2-25` | `9px` | 半步 | 副标题上边距、行内间距 |
| `--space-2-5` | `10px` | 半步 | 行左右内边距、消息头像列间距 |
| `--space-2-75` | `11px` | 半步 | 列表行纵向内边距、按钮内边距 |
| `--space-3` | `12px` | 3 步 | 表单字段间距、区块内间距 |
| `--space-3-25` | `13px` | 半步 | 紧凑区块内间距 |
| `--space-3-5` | `14px` | 半步 | 顶栏间距、行内边距 |
| `--space-3-75` | `15px` | 半步 | 房间头内边距 |
| `--space-4` | `16px` | 4 步 | 卡片内边距、区块间距 |
| `--space-4-25` | `17px` | 半步 | 房间头纵向内边距 |
| `--space-4-5` | `18px` | 半步 | 消息时间线间距、封面标题下边距 |
| `--space-5` | `20px` | 5 步 | 面板内边距、区块间距 |
| `--space-5-5` | `22px` | 半步 | 房间头/体左右内边距（旧版式） |
| `--space-6` | `24px` | 6 步 | 大区块间距、标签页间距 |
| `--space-6-5` | `26px` | 半步 | 导航顶部内边距、房间体下边距 |
| `--space-7` | `28px` | 7 步 | 房间左右内边距、设置页标题间距 |
| `--space-7-5` | `30px` | 半步 | 大区块纵向间距 |
| `--space-8` | `32px` | 8 步 | 页面级间距、弹窗边距 |
| `--space-8-5` | `34px` | 半步 | 看板沟槽、看图间距 |
| `--space-9` | `36px` | 9 步 | 页面级间距 |
| `--space-10` | `40px` | 10 步 | 页面级间距 |
| `--space-11` | `44px` | 11 步 | 主区底部留白 |
| `--space-11-5` | `46px` | 半步 | 大间距补位 |
| `--space-12` | `48px` | 12 步 | 设置页目录与正文间距、大区块 |
| `--space-13` | `52px` | 13 步 | 大留白 |
| `--space-13-5` | `54px` | 半步 | 大留白补位 |
| `--space-14` | `56px` | 14 步 | 大留白 |
| `--space-16` | `64px` | 16 步 | 页面级大留白 |
| `--space-18` | `72px` | 18 步 | Boss 气泡左缩进 |
| `--space-30` | `120px` | 30 步 | 空状态 / 大留白 |
| `--safe-bottom` | `env(safe-area-inset-bottom, 0px)` | 移动端底部安全区 | 底部吸附的弹窗与输入区 |

## 外壳与布局

| Token | 值 | 用途 | 何时用 |
|---|---|---|---|
| `--layout-topbar` | `56px` | 顶栏高度 | 顶栏、应用壳高度计算 |
| `--layout-sidebar` | `208px` | 全局导航宽度 | 左侧导航栏 |
| `--layout-page-x` | `40px` | 主区水平留白 | 页面级左右内边距 |
| `--layout-page-y` | `32px` | 主区顶部留白 | 页面级顶部内边距 |
| `--layout-page-bottom` | `44px` | 主区底部留白 | 页面级底部内边距 |
| `--layout-content-max` | `1240px` | 内容最大宽度 | 项目页、房间页、设置页的内容列 |
| `--layout-leader-index` | `280px` | Leader 列表索引列宽 | Leader 页双栏布局 |
| `--nav-pad-x` | `14px` | 导航横向内边距 | 全局导航内容 |
| `--nav-pad-top` | `26px` | 导航顶部内边距 | 全局导航内容 |
| `--nav-pad-bottom` | `18px` | 导航底部内边距 | 全局导航内容 |
| `--nav-item-height` | `34px` | 导航项高度 | 全局导航项 |

## 页头

| Token | 值 | 用途 | 何时用 |
|---|---|---|---|
| `--page-head-gap` | `28px` | 页头左右块间距 | 标题与右侧操作之间 |
| `--page-head-mb` | `24px` | 页头下边距 | 页头与正文之间 |
| `--page-title-size` | `40px` | 页面主标题字号 | 项目页、房间页、设置页标题 |
| `--page-title-lh` | `1.05` | 页面主标题行高 | 与主标题字号成对使用 |
| `--page-sub-mt` | `9px` | 副标题上边距 | 标题下方 |
| `--page-sub-size` | `13px` | 副标题字号 | 标题下方说明 |
| `--page-sub-lh` | `1.55` | 副标题行高 | 与副标题字号成对使用 |

## 房间与对话

| Token | 值 | 用途 | 何时用 |
|---|---|---|---|
| `--room-head-px` | `28px` | 房间头水平内边距 | 房间头 |
| `--room-head-pt` | `17px` | 房间头顶部内边距 | 房间头 |
| `--room-head-gap` | `12px` | 房间头元素间距 | 房间头内 |
| `--room-inner-max` | `900px` | 房间内容最大宽度 | 房间头与房间体内容列 |
| `--room-body-px` | `28px` | 房间体水平内边距 | 时间线容器 |
| `--room-body-pt` | `24px` | 房间体顶部内边距 | 时间线容器 |
| `--room-body-pb` | `26px` | 房间体底部内边距 | 时间线容器 |
| `--room-name-size` | `21px` | 房间名字号 | 房间头标题 |
| `--room-meta-size` | `10px` | 房间 meta 字号 | 房间头 meta、presence |
| `--room-tabs-gap` | `24px` | 房间标签间距 | 房间头标签页 |
| `--room-tabs-mt` | `14px` | 房间标签上边距 | 标签与标题之间 |
| `--room-tab-pad` | `8px 0 12px` | 房间标签内边距 | 房间头标签项 |
| `--composer-px` | `28px` | 输入区水平内边距 | 房间输入区 |
| `--composer-pt` | `12px` | 输入区顶部内边距 | 房间输入区 |
| `--composer-pb` | `14px` | 输入区底部内边距 | 房间输入区 |
| `--msg-gap` | `18px` | 消息间距 | 时间线消息之间 |
| `--msg-card-max` | `440px` | 消息卡片最大宽度 | 引用/请求卡片 |

## 对话行宽

定义在 `message-width.css`，加载顺序最后，压过房间样式里的旧上限。

| Token | 值 | 用途 | 何时用 |
|---|---|---|---|
| `--message-max` | `76%` | 消息气泡相对时间线宽度的上限 | 所有对话气泡；CoS 浮窗在 `.cos-chat-timeline` 局部覆盖为 100% |
| `--chat-measure` | `760px` | 对话列的居中可读宽度 | 时间线容器 |
| `--chat-gutter` | `var(--space-4)` | 对话与房间边缘的最小间距 | 窄屏时间线 |

## 设置页

设置页在 `.settings-shell` 里局部覆盖了部分同名 token（见「局部 token」）。

| Token | 值 | 用途 | 何时用 |
|---|---|---|---|
| `--settings-index` | `176px` | 设置页目录列宽 | `.settings-shell` 覆盖为 176px |
| `--settings-gap` | `48px` | 目录与正文间距 | `.settings-shell` 覆盖为 48px |
| `--settings-content` | `720px` | 正文列宽 | `.settings-shell` 覆盖为 720px |
| `--settings-head-num` | `34px` | 设置分组编号字号 | `.settings-shell` 覆盖为 18px |
| `--settings-head-gap` | `12px` | 分组编号与标题间距 | `.settings-shell` 覆盖为 6px |
| `--settings-title` | `22px` | 设置分组标题字号 | 设置分组头 |

## 看板

| Token | 值 | 用途 | 何时用 |
|---|---|---|---|
| `--board-measure` | `760px` | 看板正文可读宽度 | 看板页正文列 |
| `--board-gutter` | `34px` | 看板正文沟槽 | 看板页区块间距 |
| `--board-block-pt` | `7px` | 看板块顶部内边距 | 看板块 |
| `--board-block-pb` | `9px` | 看板块底部内边距 | 看板块 |

## 列表表面

项目导航与 issue/项目列表共用的行与标签表面（定义在 `app.css`）。

| Token | 值 | 用途 | 何时用 |
|---|---|---|---|
| `--list-radius` | `10px` | 列表容器圆角 | 列表表面 |
| `--list-surface-bg` | `var(--sheet)` | 列表表面底色 | 列表容器 |
| `--list-row-min-height` | `44px` | 列表行最小高度 | 列表行（触控与扫描） |
| `--list-row-py` | `var(--space-2-75)` | 列表行纵向内边距 | 列表行 |
| `--list-row-px` | `var(--space-2-5)` | 列表行水平内边距 | 列表行 |
| `--list-row-gap` | `var(--space-3)` | 列表行内列间距 | 列表行 |
| `--list-row-hover` | `var(--sheet-2)` | 列表行 hover 底色 | 列表行 hover |
| `--list-pill-radius` | `999px` | 胶囊标签圆角 | 胶囊标签 |
| `--list-pill-font` | `var(--mono)` | 胶囊标签字体 | 胶囊标签 |
| `--list-pill-size` | `9px` | 胶囊标签字号 | 胶囊标签 |
| `--list-pill-py` | `1px` | 胶囊标签纵向内边距 | 胶囊标签 |
| `--list-pill-px` | `6px` | 胶囊标签水平内边距 | 胶囊标签 |
| `--list-badge-radius` | `3px` | 徽章圆角 | 列表徽章 |
| `--list-badge-size` | `8.5px` | 徽章字号 | 列表徽章 |
| `--list-badge-px` | `5px` | 徽章水平内边距 | 列表徽章 |
| `--list-title-size` | `12.5px` | 列表标题字号 | 列表行标题 |
| `--list-title-weight` | `500` | 列表标题字重 | 列表行标题 |
| `--list-meta-size` | `9.5px` | 列表 meta 字号 | 列表行副信息 |

## 阴影与动效

| Token | 值 | 用途 | 何时用 |
|---|---|---|---|
| `--shadow` | `0 18px 48px -18px rgba(27,26,23,.22)` | 浮层投影 | 弹窗、浮层、抽屉 |
| `--ease` | `cubic-bezier(.2,.7,.2,1)` | 标准缓动曲线 | 位移、淡入淡出、布局过渡 |

动效时长没有全局 token：房间切换 `260ms`，折叠/主题过渡 `180–280ms`，开关 `140ms`；一律用 `var(--ease)`。`prefers-reduced-motion` 尚未全局处理（见 [checklist](checklist.md)）。

## 局部 token（组件 / 页面作用域）

只在特定选择器里生效，不是全局系统 token；同源检查只要求本页登记、名称存在。

| Token | 值 | 用途 | 何时用 |
|---|---|---|---|
| `--r-xs` | `3px` | 设置页小圆角 | `.settings-page` 作用域内 |
| `--r-sm` | `6px` | 设置页控件圆角 | `.settings-page` 作用域内 |
| `--settings-label-col` | `88px` | 设置项左侧标签列宽 | `.settings-shell` 里标签+控件两列 |
| `--settings-radius` | `10px` | 设置卡片圆角 | `.settings-shell` 里的卡片行 |
| `--settings-control-radius` | `8px` | 设置控件圆角 | `.settings-shell` 里的输入/选择控件 |
| `--room-narrow` | `clamp(360px, 48%, 560px)` | 宽屏 Leader 页窄列宽度 | `min-width: 721px` 下的 Leader 布局 |

## 圆角与形状约定

圆角大多还是直接值，token 化的只有 `--list-radius`、`--list-pill-radius`、`--list-badge-radius` 和设置页局部 token。当前约定：控件 6px（`--r-sm` / 按钮），面板 10–12px，胶囊 999px，头像 50%。新增组件优先复用这些既有取值，不要发明新圆角体系。

## 断点

断点不能写成 CSS 自定义属性（`@media` 读不到变量），沿用以下阈值；新增 `@media` 时从这几个里选：

| 断点 | 性质 | 用在哪 |
|---|---|---|
| `720px` / `721px` | 移动端 / 桌面端分界 | 应用壳、房间、输入区、看板（`max-width: 720px` 移动，`min-width: 721px` 桌面） |
| `900px` | 中等宽度分界 | CoS 浮窗单列切换；Leader 页布局在 `721–900px` 之间收窄 |
| `980px` | 窄桌面分界 | Leader 页与看板三栏收窄 |

## 状态（hover / active / focus / disabled / selected）

状态没有独立 token，按下面的既有组合复用（取自 `app.css` 与 `ui-kit.css`）：

| 状态 | 约定 | 用的 token |
|---|---|---|
| hover | 底色升一层，或描边加深 | `--sheet-2`、`--hair-strong`、`--ink-2`、`--copper-ink` |
| active / selected | 整块底色或铜色浅底，不用只有左边框 | `--sheet`、`--copper-soft`、`--copper` |
| focus-visible | 2px 铜色 outline（或 3px 焦点环 `rgba(160, 78, 44, .16)`） | `--copper` |
| disabled | 降低不透明度、禁用指针 | `opacity: .5` |
| 状态色 | 成功 / 进行中 / 错误 | `--green`、`--amber`、`--red`、`--red-soft` |

## 待补 token（文档有、css 待补）

当前没有待补 token。计划新增的 token 先写在这里（每条一个列表项，反引号包裹 token 名 + 用途），落地到 CSS 后再移进上面的表格；同源检查会阻止这里出现已经存在的 token。
