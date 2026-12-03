# 间距与布局系统（Vue 原型）

- 来源：`product/ui-design/prototype/index.html` 的 CSS 事实值
- 实现：`product/ui-design/prototype-vue/src/styles/tokens.css`
- 原则：页面只决定布局；组件内部间距由 UI kit/组件 CSS 消费 token；不在页面里写裸 `padding/gap/margin`。

## 1. CSS 分层

```css
@layer tokens, base, components, pages, utilities;
```

| 层 | 文件 | 允许内容 |
|---|---|---|
| tokens | `tokens.css` | spacing / layout / type / radius / color |
| base | `app.css` | reset、shell、通用排版 |
| components | `ui-kit.css` | UI kit 内部间距、状态 |
| pages | `settings.css` / `board.css` / `pages.css` | 页面模板结构，不覆盖组件内部 |
| utilities | `mobile.css` / `acceptance.css` | 响应式与验收覆盖 |

## 2. spacing scale

| token | 值 | 用途 |
|---|---:|---|
| `--space-1` | 4px | hairline 间距、icon 与文字 |
| `--space-2` | 8px | 紧凑行、标签 |
| `--space-3` | 12px | 行内块、按钮组 |
| `--space-4` | 16px | 表单/卡片内部 |
| `--space-5` | 20px | 段落间距 |
| `--space-6` | 24px | 页面区块、room gap |
| `--space-8` | 32px | 主区域 padding |
| `--space-10` | 40px | 页面横向 padding |
| `--space-12` | 48px | 设置目录 gap |
| `--space-14` | 56px | 顶栏高度 |

原 HTML 还使用 1/2/3/5/6/7/9/10/11/13/14/15/17/18/22/26/28/30/34/36/44/46/52/54/64/72px；这些值保留为精确 token（`--space-0-25`、`--space-1-5`、`--space-7` 等），不强行归并到 4/8 网格，避免还原失真。

## 3. layout token

| token | 值 | 对应原 HTML |
|---|---:|---|
| `--layout-topbar` | 56px | `.topbar` |
| `--layout-sidebar` | 208px | `.sidebar`；桌面可拖拽覆盖 56–320px |
| `--layout-page-x` | 40px | `.main` padding-left/right |
| `--layout-page-y` | 32px | `.main` padding-top |
| `--layout-content-max` | 1240px | 内容最大宽 |
| `--layout-leader-index` | 280px | `.leader-layout` 左列 |
| `--nav-pad-x` | 14px | sidebar 内边距 |
| `--nav-item-height` | 34px | `.nav-item` |

## 4. 组件间距表

| 组件 | token | 值 | 原 HTML |
|---|---|---:|---|
| topbar | `--layout-topbar` | 56px | `.topbar` |
| sidebar | `--layout-sidebar` / `--nav-pad-*` | 208 / 14 / 26 / 18 | `.sidebar` |
| page head | `--page-head-gap` / `--page-head-mb` | 28 / 24 | `.page-head` |
| page title | `--page-title-size` / `--page-title-lh` | 40 / 1.05 | `.page-title` |
| page sub | `--page-sub-mt` / `--page-sub-size` | 9 / 13 | `.page-sub` |
| room head | `--room-head-px` / `--room-head-pt` | 28 / 17 | `.room-head` |
| room inner | `--room-inner-max` | 900px | `.room-inner` |
| room body | `--room-body-px/pt/pb` | 28 / 24 / 26 | `.room-scroll` |
| room name | `--room-name-size` | 21px | `.room-name` |
| room meta | `--room-meta-size` | 10px | `.room-meta` |
| room tabs | `--room-tabs-gap` / `--room-tabs-mt` | 24 / 14 | `.room-tabs` |
| room tab | `--room-tab-pad` | 8/0/12 | `.room-tab` |
| composer | `--composer-px/pt/pb` | 28 / 12 / 14 | `.composer` |
| message list | `--msg-gap` | 18px | `.timeline` |
| message card | `--msg-card-max` | 440px | `.msg-card` |
| settings index | `--settings-index` | 176px | `.settings-wrap` |
| settings gap | `--settings-gap` | 48px | `.settings-wrap` |
| settings content | `--settings-content` | 720px | `.settings-wrap` |
| settings num | `--settings-head-num` | 34px | `.set-head` |
| settings title | `--settings-title` | 22px | `.set-title` |
| board measure | `--board-measure` | 760px | `.board-blocks` |
| board gutter | `--board-gutter` | 34px | `.board-blocks` |
| board block | `--board-block-pt/pb` | 7/9px | `.board-block` |

## 5. 规则

1. 页面 CSS 不写组件内部 `padding/gap/margin`；只写 grid/flex 布局。
2. 所有 `padding/margin/gap` 必须使用 token；`npm run audit:spacing` 会扫描裸 px 和未定义 token，发现即失败。
3. 当前审计结果：0 个裸 spacing，全部引用 token 已定义。
2. 新值先进 token，再进组件；不允许在页面里出现 magic number。
3. 组件 variant 只暴露尺寸/状态，不暴露间距。
4. 修改 token 后必须跑 `npm run visual-diff`，可比页面 ratio 不得回退超过 0.5%。
5. `app.css` 不再新增页面级间距；新增走对应层。

## 6. 视觉回归

```bash
cd product/ui-design/prototype-vue
npm run check   # audit:spacing + build + visual-diff
```

- 原 HTML vs Vue，1440×1000 / 390×844；
- 可比较页面：settings-access、direct-l2；
- 结构性页面：leaders-root（桌面）、meeting-l1——只记录，不作像素目标；
- 报告：`visual-diff/report.md`。

## 7. 当前状态

- token 层已建立并接入 shell、room、settings、board 的关键布局；
- 仍有页面局部 spacing 裸值，继续迁移；
- Runtime footer 已按原 HTML 补回；
- 视觉回归基线已建立。
