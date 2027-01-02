# UI 交付前 Checklist

改页面、组件或样式的 PR 在交回前逐条过一遍。前两组是硬门禁，其余按改动范围自查。

## 同源与 token

- [ ] 没有在组件里写死颜色；颜色全部走语义 token（`--paper`、`--sheet`、`--ink`、`--muted`、`--hair`、`--copper` 等），深浅色都正确。
- [ ] 间距用 `--space-*`，不是裸 px；圆角和字号优先复用已有 token（见 [tokens](tokens.md)）。
- [ ] 新增或改名 token 时：CSS 与 [`tokens.md`](tokens.md) 同 PR 一起改，没有在文档之外另起命名。
- [ ] 跑过同源检查且通过：`go test ./internal/domain/agents -run TestDocsUI -count=1`。
- [ ] 没有在文档里引用不存在的 token 名（同源检查会拦截）。

## 状态与交互

- [ ] hover / active / focus-visible / disabled / selected 五个状态都有，且用既有状态组合（见 [tokens](tokens.md#状态hover--active--focus--disabled--selected)）。
- [ ] 选中态是整块底色或「高亮背景 + 2px 圆角铜条」，不是只有左边框。
- [ ] 图标按钮是圆形/圆角 ghost，带 `aria-label` 或 `title`；能换图标就不用文字按钮。
- [ ] 破坏性操作二次确认；可重试的失败有重试入口。
- [ ] 提交中禁用重复提交，且不丢失已填内容。

## 排版与布局

- [ ] 页面头与其他页面一致：左标题 + 副标题，右同级操作；尺寸和位置不抖（项目区域按 [页头与页面骨架](page-header.md)：固定高度、恒在的返回列、常驻副标题槽、只有一个 `h1`）。
- [ ] 内容列受 `--layout-content-max` / `--room-inner-max` / `--chat-measure` 约束，窄屏不溢出。
- [ ] 长文本、长路径、长单词不会撑破按钮/卡片，也不会与相邻元素重叠。
- [ ] 固定格式元素（工具条、计数器、徽章、时间线）用稳定尺寸（`min-height`、`aspect-ratio`、grid 轨道），状态变化不引起布局跳动。

## 无障碍

- [ ] 文字对比度达到 WCAG AA；弱化文字（`--muted`）不承载关键信息。
- [ ] 每个可交互元素有 `:focus-visible` 可见焦点（2px `--copper` outline 或 3px 焦点环）。
- [ ] 图标按钮、状态点、开关、错误横幅有正确的可访问名称/角色（`aria-label`、`role="img"`、`aria-checked`、`role="alert"`）。
- [ ] 键盘可完成主流程；浮层可 Esc 关闭并把焦点还回去。
- [ ] 新增动画有 `prefers-reduced-motion` 降级（或复用已带降级的类）。

## 深浅色与响应式

- [ ] 浅色、深色都能看清（切换主题自查）；新组件不出现只在一个主题可读的硬编码颜色。
- [ ] 铜色实心底上的前景用 `--on-copper`，不是写死白色。
- [ ] 在 `720px` 以下、`721px` 以上、`980px` 附近各看一眼：没有横向滚动、遮挡或溢出。
- [ ] 窄屏输入区贴底时留出 `--safe-bottom`。

## 空 / 加载 / 错误

- [ ] 首次加载用 `Skeleton`，尺寸与最终内容一致，不盖已有内容。
- [ ] 空态用 `EmptyState`：标题 + 说明 + 下一步操作。
- [ ] 错误用 `ErrorBanner` 说明发生了什么和下一步；局部失败不打断整页。

## 提交前

- [ ] 自查时至少切一次深色主题和一次窄屏。
- [ ] 没有把营销式 hero、装饰插画、卡片套卡片或渐变背景加进工作台界面。
- [ ] 改动涉及页面/组件时，按 `docs/engineering/ci.md` 跑相关前端单测与对应 E2E spec；纯文档改动说明为什么不需要 E2E。
