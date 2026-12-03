# VueUse 重构 Review

状态：阶段 3/3 完成
日期：2026-11-30
范围：`product/ui-design/prototype-vue`

## 1. 实施结果

### 依赖

- 新增 `@vueuse/core@15.1.0`，唯一新增依赖；
- Vue 3.6.0-rc.17 是 RC，VueUse peer 声明 `vue: ^3.5.0`，npm 需要 `--legacy-peer-deps`；
- 不引入 `@vueuse/router`、vue-router 或其他依赖。

### 已替换

| 文件 | 原实现 | 现实现 |
|---|---|---|
| `composables/useViewport.ts` | resize listener + innerWidth | `useMediaQuery` + `useWindowSize`（保留 width/size API） |
| `App.vue` | 手写 hashchange / rAF / dark ref | `useEventListener` / `useRafFn` / `useToggle` |
| `DesktopShell.vue` | 手写 pointermove/up、手动清理 | `useEventListener`（pointermove/pointerup/blur） |
| `SettingsPage.vue` | 手写 scroll/resize listener | `useEventListener`（scroller ref + window resize） |
| `LeaderConfig.vue` | 手写 scroll listener | `useEventListener`（scroller ref） |
| `ui/Composer.vue` | 隐藏 file input + change | `useFileDialog` |

### 保留原生实现的位置

- `SettingsPage` / `LeaderConfig` 的 `requestAnimationFrame` 滚动节流和 `scrollIntoView`：语义是一次性 UI 调度，VueUse 没有等价的低成本替换；
- `Composer` 的多图 object URL：`useObjectUrl` 是单值 API，不适合多附件；保留显式 create/revoke；
- contenteditable 的 keydown/paste：保留模板绑定，避免 VueUse 全局监听器与输入法/编辑边界冲突；
- 领域逻辑（Avatar 分配、leader room、project helpers）：不强行 VueUse 化。

## 2. 验证

### 自动化

- `npm run build` 通过（vue-tsc + vite）；
- `npm run check` 通过：12 组视觉对比，0 failure；
- `@vueuse/core` 版本 15.1.0。

### 手动/脚本回归

| 场景 | 结果 |
|---|---|
| 1440 / 1024 desktop shell | 正常，无 console error |
| 390 mobile shell + tabbar | 正常，无 console error |
| 桌面 leader 点击选中 / focus room 展开 / URL 更新 | 正常 |
| 桌面侧栏拖拽 + icon-only | 正常，pointerup 后 body cursor/userSelect 清理 |
| 设置页 scroll spy | 访问 → 关于，底部归位正常 |
| 跨页 scroll reset | 回到 leader 根页 scrollTop = 0 |
| `useFileDialog` 选图/预览/发送 | 预览 1 张，发送后消息含 1 张图 |
| mobile 主题切换 | light ⇄ dark 正常 |

## 3. Review 结论

### 收益

- 删除全部手写 `addEventListener/removeEventListener`；
- 监听器生命周期统一交给 VueUse，减少泄漏与漏清理；
- 视口断点改为媒体查询，减少 resize 回调与 JS 布局判断不一致；
- 设置/配置滚动逻辑保持原语义，只换监听方式；
- Composer 文件选择由 VueUse 管理，去掉隐藏 input 和 dead CSS。

### 剩余风险 / 未做

1. **Vue 3.6 RC 兼容性**：VueUse peer 声明 stable 3.5；当前 build/运行正常，但升级 VueUse 或 CI 用 strict install 时可能再次报 peer conflict。
2. **CSS 断点仍存在 980/1180 与 JS 720/1200 不一致**：本次不改断点，避免视觉回归；属于原架构遗留问题。
3. **scoped 模板重复**：Desktop/Mobile leader/project 页面主体仍有重复，受 scoped CSS 限制未抽组件。
4. **Settings/LeaderConfig 的 rAF 节流**：保留手写，未替换成 `useRafFn`，因为当前实现是单次调度而不是循环。
5. **视觉回归基线**：`npm run check` 的 12 组对比 0 failure；截图产物已在提交前清理。

## 4. 验收

- [x] 仅新增 `@vueuse/core`；
- [x] 无 localStorage/sessionStorage（原型约束；最终产品草稿刷新保留见产品文档）；
- [x] 桌面/移动 shell 与交互保持；
- [x] 12 组视觉对比 0 failure；
- [x] 手写 window/document 监听器清零。
