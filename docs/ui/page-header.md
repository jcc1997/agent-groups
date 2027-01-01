# 页头与页面骨架

页面顶部只有一个**页面头**；页面里不再出现第二个「页面级标题」。本页写项目区域（`/projects` 及项目内各页）的页头分级、插槽约定、返回语义和稳定性要求；其他区域（Dashboard、房间、设置）沿用同一套 `page-head` 尺寸，但各自的页面头组件可以不同。

实现位置：`web/src/lib/projectHeader.ts`（数据模型）、`web/src/components/project/ProjectHeader.vue`（呈现）、`web/src/components/project/DesktopProjectPage.vue`（项目壳，常驻页头）。

## 分级与插槽

| 层 | 组件 | 位置 | 高度 | 放什么 | 不放什么 |
|---|---|---|---|---|---|
| L0 页面头 | `ProjectHeader`（`[data-testid="project-locator-head"]`） | 项目壳顶层，**随项目区域常驻** | 固定 `--project-header-h`（桌面 `72px`，≤720 `60px`） | 返回列、唯一页面标题（`h1.page-title`，单行省略）、副标题槽（单行）、归档徽标、页面级操作（项目设置齿轮） | 换行文本、条件撑高的块、第二个页面标题 |
| L1 内容工具条 | 页面内工具条（issue 元信息条、Playbook 工具条、文档面包屑头） | 各页面内容顶部 | 单行、自身定高 | 单行元信息、状态标签、页面内操作（编辑 / 保存 / 复制 / `⋯` 菜单） | 页面级 `h1/h2`、重复页面标题、可换行的长文本 |
| L2 区块标题 | `SectionHeader` / `h3` | 内容区小节 | 自然高度 | 区块名与计数 | 重复 L0 的标题全名 |

约定：

- **一个页面一个 `h1`**：页面标题属于 L0；issue 详情、Playbook、文档都不再渲染自己的页面级标题。issue 自己的标题放进 L0（`<项目名> - #N <标题>`），其余页面用 `<项目名> - <页面>` 形式。
- **L0 不因数据变化**：标题长度、有没有说明、有没有归档、加载中，都不改变 L0 外盒的高度与各列的宽度。
- **加载态不改结构**：数据未到时 L0 只换文字（例如 `<项目名>` 兜底），不新增/移除块；骨架只出现在内容区，且与最终内容同起点。

## 数据模型（`ProjectHeaderModel`）

`deriveProjectHeader(route, data)` 是纯函数：输入路由 + 已加载数据，输出下面这份模型；页面模板只渲染它，不读路由表也不判断页面类型。

| 字段 | 说明 |
|---|---|
| `surface` | `root / overview / issue / playbook / knowledge / settings`（来自 `routeTable` 的 `projectSurface`） |
| `title` | `{ text, testId, prefix?, leaf?, leafTestId? }`；`text` 是整行标题（也是 tooltip），issue 页把 `<项目名> - ` 拆成 `prefix`、`#N <标题>` 放进 `leaf`（保留 `issue-title` 这个 test id） |
| `subtitle` | 副标题槽内容；**总是渲染**（没有内容时为空串），`--project-header-sub-h` 占位 |
| `subtitleTitle` | 副标题 tooltip（完整说明；行内只显示一行省略） |
| `archived` | 归档徽标（只在项目内页显示） |
| `back` | `{ label, ariaLabel, to, testId }`，来自 `routeTable` 的 `back`（见下） |
| `actions.settingsMenu` | 是否渲染项目设置齿轮 |
| `loading` | 该页数据仍在加载：只跳过占位文案，盒子不变 |

## 返回语义

- **单一来源**：`web/src/lib/routeTable.ts` 的 `back`（`routeBack(route)` 返回 `{ label, ariaLabel, to }`）。页面模板不再硬编码「返回项目 / 项目列表」。
- **caption 用名词**：`项目`（项目内页）/ `项目列表`（项目总览）。**aria-label 与 `title` 用动词**：`返回项目` / `返回项目列表`。
- **目标确定**：`to` 永远是父级路由（总览 → `/projects`；issue / Playbook / 文档 / 设置 → 项目总览），不用 `history.back()`，深链打开也一致；浏览器自己的回退不受影响。
- `routeMeta().backLabel / backPath` 保留为兼容字段，新代码用 `routeBack()`。

## 稳定性（必须可测）

| 约束 | 值 | 验证方式 |
|---|---|---|
| L0 外盒高度 | `--project-header-h`：桌面 `72px` / ≤720 `60px`，用 `height` 不用 `min-height` | CSS 契约（`project-header.test.ts`）+ 连续采样 `|Δh| ≤ 0.5px` |
| 返回列 | 宽 `--project-header-back-w`（`48px`）**恒存在**：`/projects` 也渲染空列（`.is-empty`） | 列宽恒定 → 标题左起点恒定（不再有「列表 ↔ 内页」横移） |
| 副标题槽 | 高 `--project-header-sub-h`（`20px`），单行 `ellipsis`，有无说明都占位 | 采样 `|Δh| ≤ 0.5px`；`project-description` 只在有文案时出现 |
| 操作区 | 右侧 `min-width: 40px` 轨道，右边缘与内容列对齐 | 采样 `actions.right` 恒定 |
| 内容起点 | 页头下边缘 + `--page-head-mb` 之外不再有间距变化 | 采样 `contentY` 恒定 |
| DOM 持久 | 项目路由切换不重建 `[data-testid="project-locator-head"]` | `project-header.test.ts` 断言同一元素对象 |

反例（改页头时不要做）：用副标题/说明撑高页头、按「有没有返回按钮」显示/隐藏整列、把页面标题写进内容区当第二层标题、给页头加进出场动画、按数据有无条件插入页头内块。

## 改页头前自查

- [ ] 页面标题只有一个 `h1`，在 L0；内容区没有同名页面级标题。
- [ ] 新页面/新插槽用 `deriveProjectHeader` 的数据字段表达，不在模板里写 `route.name === ...` 的判断。
- [ ] 返回文案与目标来自 `routeTable`，caption 名词 / aria 动词。
- [ ] 页头高度、返回列、副标题槽、操作轨道都用上面的 token，不用裸 px。
- [ ] 1440 与 390 各切换一次「项目列表 ↔ 总览 ↔ 详情 ↔ Playbook ↔ 文档 ↔ 设置」，页头高度与标题左起点不变（见 [checklist](checklist.md)）。
