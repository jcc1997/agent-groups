# VueUse 全量重构方案

状态：已完成（阶段 1/3 方案；实施与 review 见 `vueuse-refactor-review.md`）
日期：2026-11-30
范围：`product/ui-design/prototype-vue`

## 1. 目标

用 `@vueuse/core` 替换分散在各页面里的原生浏览器 API、手写监听器和可复用交互状态，减少重复与泄漏风险，同时保持桌面/移动视觉和交互完全不变。

不改变：
- DesktopShell / MobileShell 的平台拆分；
- 路由、文案、视觉、响应式断点；
- 原型不持久化的约束（不使用 localStorage/sessionStorage）；最终产品要求草稿刷新保留，原型用内存级按房间缓存验证切页不丢；
- 不引入 vue-router 或新的 UI 依赖。

## 2. 现状审计

### 2.1 视口

`src/composables/useViewport.ts`
- 手写 resize listener + `window.innerWidth`；
- App.vue、BoardWorkspace.vue 使用；
- 与 CSS 断点 720/1200 重复维护。

VueUse 方案：
- `useMediaQuery('(max-width: 720px)')`
- `useMediaQuery('(min-width: 721px) and (max-width: 1199px)')`
- `useWindowSize()` 仅作为宽度兜底/调试；
- 保留 `useViewport()` 对外 API（`size`），内部改为 VueUse，降低迁移风险。

### 2.2 全局壳层

`App.vue`
- 手写 `hashchange` 监听；
- 手写 `requestAnimationFrame` 滚动复位；
- 手写 `dark` ref + `document.documentElement.dataset.theme`。

VueUse 方案：
- `useEventListener(window, 'hashchange', syncRoute)`
- `useRafFn`/`useTimeoutFn` 统一滚动复位时机（保留 rAF 语义）
- `useToggle` 管理主题；`watchEffect` 写 dataset；
- 不使用 `useDark`，避免默认 localStorage 行为破坏原型约束。

### 2.3 桌面侧栏拖拽

`DesktopShell.vue`
- 手写 pointermove/pointerup、body cursor/userSelect 清理；
- 卸载时手动移除。

VueUse 方案：
- `useEventListener(window, 'pointermove', ...)`；
- `useEventListener(window, 'pointerup', ...)`；
- `useEventListener(window, 'blur', ...)` 兜底；
- 保留拖拽状态与宽度 clamp 逻辑。

### 2.4 设置页 / Leader 配置滚动定位

`SettingsPage.vue`、`LeaderConfig.vue`
- 手写 `scroll`/`resize` listener；
- 手写 rAF 节流、pending scroll、scroll spy；
- 手动清理。

VueUse 方案（保守）：
- `useEventListener(scroller, 'scroll', onScroll, { passive: true })`
- `useEventListener(window, 'resize', onScroll, { passive: true })`
- `useWindowSize()` 触发重算；
- 暂不替换成 `useIntersectionObserver`，避免改变“底部归 about”等既有语义；作为后续可选优化。

### 2.5 Composer

`Composer.vue`
- 手写 hidden file input + click；
- `URL.createObjectURL` / `revokeObjectURL`；
- 手写 keydown（Enter / IME）；
- 手写 paste。

VueUse 方案：
- `useFileDialog({ multiple: true, accept: 'image/*', reset: true })` 替代 hidden input；
- 保留 object URL 生命周期逻辑（`useObjectUrl` 是单值，不适合多附件；不强行套用）；
- keydown / paste 保留模板事件，避免 VueUse 监听与 contenteditable 边界冲突。

### 2.6 其他候选

- `AccessGate` / `Onboarding`：仅键盘事件，保持模板绑定；
- `Avatar`：确定性分配是领域逻辑，不替换；
- `Icon` / 基础 UI：不涉及浏览器 API，不改；
- `useLeaderRoom` / 领域 helper：业务逻辑，不引入 VueUse。

## 3. 实施批次

### Batch 0：依赖与验证
- 安装 `@vueuse/core`（仅新增该依赖）；
- 验证 Vue 3.6.0-rc.17 / Vapor build 通过；
- 不改变视觉。

### Batch 1：viewport + App shell ✅
- 重写 `useViewport.ts`，保持 API；
- App.vue 改用 `useEventListener` / `useToggle` / 统一滚动复位；
- 验收：1440 / 1024 / 390 断点切换，桌面/移动 shell 正确。

### Batch 2：DesktopShell 拖拽 ✅
- 用 `useEventListener` 替代手写 window 监听；
- 保留 pointer capture 外部行为；
- 验收：拖拽、键盘调宽、卸载清理。

### Batch 3：Settings / LeaderConfig 滚动 ✅
- 替换 scroll/resize 监听；
- 保留 scroll spy、底部归 about、pending scroll 行为；
- 验收：7 个 section 定位、外链 section、窗口 resize。

### Batch 4：Composer file dialog ✅
- `useFileDialog` 替代隐藏 input；
- 清空/重开、multi file、取消、object URL 生命周期；
- 验收：图片预览、移除、发送、粘贴。

### Batch 5：清理与 review ✅
- 删除失效 composable/监听器代码；
- `npm run check`；
- 全量代码 review（重点：Vapor、监听器泄漏、SSR 安全、视觉回归）。

## 4. 验收标准

- `npm run build` 0 error；
- `npm run check` 12 组视觉对比 0 failure；
- 三个宽度（1440 / 1024 / 390）关键路径手测；
- 无新增 localStorage/sessionStorage；
- 无 window/document 监听器泄漏；
- 仅新增 `@vueuse/core` 依赖。

## 5. 风险

| 风险 | 处理 |
|---|---|
| VueUse 对 Vue 3.6 RC/Vapor 兼容性 | 先只做 Batch 1 build 验证；失败则只保留 useEventListener/useToggle 等纯组合 API |
| useDark 默认持久化 | 不使用 useDark，改用 useToggle |
| scroll spy 语义变化 | 不换 IntersectionObserver，仅替换监听器 |
| useFileDialog 行为差异 | 保留隐藏 input 作为 fallback，若 dialog 在测试浏览器异常 |
| 视觉回归 | 每个 batch 后 build；最后 check + 三宽度截图 |

## 6. 阶段产物

- 阶段 1：本方案；
- 阶段 2：按批次提交（每批 build，最后统一 check）；
- 阶段 3：review 报告 + 最终 diff/测试结论。
