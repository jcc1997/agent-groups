# UI 语言

Agent Groups Web UI 的设计语言文档区：所有**产品与实现**层面的 UI 约定，面向改前端的人（以及 Agent）。

## 从这里开始

| 文档 | 看什么 |
|---|---|
| [tokens](tokens.md) | CSS 自定义属性参考：颜色与 surface（浅/深色）、字体、间距、布局几何、房间、设置、看板、列表、阴影、动效、断点、状态；权威定义在 `web/src/styles/` |
| [设计原则](design-principles.md) | 产品调性、层级与密度、排版、图标、布局栅格、反馈与动效、深浅色、无障碍、响应式、空/加载/错误态、anti-patterns |
| [页头与页面骨架](page-header.md) | 项目区域页头的分级（页面头 / 内容工具条 / 区块标题）、插槽、返回语义、结构化模型与稳定性约束 |
| [交付前 checklist](checklist.md) | 改 UI 前后逐条核对的门禁与自查项 |

## 与代码的关系

- token 的唯一权威来源是 `web/src/styles/tokens.css`（`:root` 与 `html[data-theme="dark"]`）；其他样式文件只通过 `var()` 引用。`docs/ui/tokens.md` 只做参考，不定义第二套 token。
- 共享组件在 `web/src/components/ui/`，样式在 `web/src/styles/`；页面样式按层（`@layer tokens, base, components, pages, utilities`）组织。
- 同源检查：`go test ./internal/domain/agents -run TestDocsUI -count=1`，校验文档 token 与 `tokens.css` 一一对应、文档里引用的 token 都真实存在，且其他样式文件不再定义系统 token。改 token 的 PR 同一个 PR 改 CSS 和 [tokens](tokens.md)。

## 边界

本区只写产品与代码通用的 UI 规范；团队协作与运行记录不进仓库文档（见 [文档分工与信息架构](../information-architecture.md)）。
