---
name: ui
description: Project UI conventions: no left-border-only selected states, circular ghost icon buttons, top-aligned stable page headers.
---

改 UI 或写页面前遵守：

- **禁止「只有左侧加 border / inset 左边条」作为选中/激活态。** 选中用圆角填充或着色背景（如 `background: color-mix(in srgb, var(--copper) 12%, var(--sheet))`，沿用控件的圆角）；确实需要左侧 highlight bar 时，按全局导航 `.nav-item.active` 的完整模式：高亮背景 + 2px 圆角铜色竖条，不能只有一条左边框。
- **图标按钮用圆形或圆角 ghost**：页头 40×40，行内 28–32；默认无边框、无背景，只有 hover 才显底色；`focus-visible` 保留清晰 outline。
- **项目页头跨页面尺寸和位置一致**：左侧返回列「大箭头在上、返回目的地小字在下」（整块一个按钮，居中），右侧标题与返回按钮顶部对齐、描述在标题下方左对齐；最右操作（设置 gear）相对整个页头垂直居中；主列保留固定 min-height，有/无描述行时切页不抖动。
- **列表选中 / hover 用整块背景**，不要片段式的左边框。
- **视觉对齐与留白**：页头左侧与下方内容左对齐；分隔线用 `1px solid var(--hair)`。
