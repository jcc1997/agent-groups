# Visual Regression Report — 原 HTML vs Vue 原型

- 生成时间：2026/11/29 00:07:57（2026-11-28T16:07:57.901Z）
- 运行命令：`node scripts/visual-diff.mjs`
- 输出目录：`visual-diff/`
- 浏览器：Chrome/158.0.8127.88（headless，deviceScaleFactor=1）
- 像素阈值：pixelmatch threshold=0.1（includeAA=false）
- 视口：1440x1000、390x844；每页额外等待 350ms
- 稳定性自检：开（间隔 160ms 连拍两张，差异应为 0）
- Dev server：复用 127.0.0.1:5174 上已运行的 Vite
- 门禁处理：预置 `sessionStorage.ag_token=demo-token` 与 onboarding 完成标记（原 HTML `ag_onboard_done` / Vue `ag_onboarded`），再整页 reload。原 HTML 的 `#/leaders` 会把 hash 改写为 `#/leaders/l1/direct`，报告记录的是页面最后一次渲染的 hash。
- diff 图读法：底图是淡化后的原 HTML 截图；洋红为差异像素，琥珀为 pixelmatch 判定的抗锯齿差异。

> 基线：本次运行结果为基线。ratio = diff pixels / total pixels；结构性差异页面不要求像素一致。

## 结论：哪些页面可比

| 页面 | 可比性 | 说明 |
| --- | --- | --- |
| 直聊 · 周 leader（l2） | 1440x1000：可比；390x844：可比 | 可比：聊天消息与审批卡内容一致，适合作为聊天页回归基线；桌面房间宽度和移动端导航的差异属于已知差异。 |

- **可直接用于像素回归**：`settings-access`、`direct-l2`（桌面与移动均为同一界面；ratio 波动作为样式回归信号）。「可比」不等于像素一致，当前 ratio 主要来自组件化后的间距/侧栏宽度差异。
- **仅部分可比**：`leaders-root` 移动端（两侧都是列表根页，行内容仍有差异）。
- **不可直接比较**：`leaders-root` 桌面端（原 HTML 自动展开第一个房间，Vue 根页只有列表 + 空占位）、`meeting-l1`（会议从独立整页变为 workspace 内房间）。

## Ratio 总览

| 页面 | 1440x1000 | 390x844 |
| --- | --- | --- |
| 直聊 · 周 leader（l2） | 2.17% | 6.24% |

## 详细数值

| 页面 | 视口 | 可比性 | Diff px | Total px | Ratio | 稳定性 drift（原始 / Vue） |
| --- | --- | --- | ---: | ---: | ---: | --- |
| 直聊 · 周 leader（l2） | 1440x1000 | 可比 | 31,274 | 1,440,000 | 2.17% | 0 px / 0 px ✓ |
| 直聊 · 周 leader（l2） | 390x844 | 可比 | 20,545 | 329,160 | 6.24% | 0 px / 0 px ✓ |

稳定性列是同一页面间隔 160ms 连拍两张的 drift（原始 / Vue）；数值为 0 说明截图可复现，ratio 不是动画噪声造成的。

## 运行诊断

- 所有对比均无 console error、pageerror 或资源加载失败。

## 页面明细与预期差异

### direct-l2 · 直聊 · 周 leader（l2）

- 原 HTML：`file:///Users/jinchao.chen/Desktop/agent/agent-group/product/ui-design/prototype/index.html?token=demo-token#/leaders/l2/direct`
- Vue：`http://127.0.0.1:5174/?token=demo-token#/leaders/l2/direct`
- 预期差异：同一个 leader（l2）的同一个 direct room，消息与审批卡内容一致。桌面端原 HTML 深链加载时会把 leader 列表折叠（list-collapsed），房间占满内容区（1152px）；Vue 深链仍显示 280px 的 leader 列表，房间只有 860px，这是最明显的布局差异。房间头也不同：原 HTML 带头像和中文状态 meta，Vue 无头像且直接显示 idle；Vue 缺附件按钮与 Enter/Shift 快捷键提示。移动端原 HTML 详情页仍保留底部 tabbar，Vue 详情页改为隐藏 tabbar 的页面栈。
- 判定：可比：聊天消息与审批卡内容一致，适合作为聊天页回归基线；桌面房间宽度和移动端导航的差异属于已知差异。

| 视口 | 可比性 | Diff / Total | Ratio | 稳定性 drift（原始 / Vue） | 耗时 | 文件 |
| --- | --- | --- | ---: | --- | ---: | --- |
| 1440x1000 | 可比 | 31,274 / 1,440,000 | 2.17% | 0 px / 0 px ✓ | 3.6s | [original](1440x1000/direct-l2-original.png) / [vue](1440x1000/direct-l2-vue.png) / [diff](1440x1000/direct-l2-diff.png) |
| 390x844 | 可比 | 20,545 / 329,160 | 6.24% | 0 px / 0 px ✓ | 3.1s | [original](390x844/direct-l2-original.png) / [vue](390x844/direct-l2-vue.png) / [diff](390x844/direct-l2-diff.png) |

## 布局特征（辅助判断结构性差异）

| 页面 | 视口 | 原 HTML landmarks | Vue landmarks |
| --- | --- | --- | --- |
| 直聊 · 周 leader（l2） | 1440x1000 | h=1000 sidebar:[0,56,208,944] leaderIndex:[248,183,0,789] room:[248,183,1152,789] | h=1000 sidebar:[0,56,208,944] leaderIndex:[248,181,0,620] room:[248,181,1152,620] |
| 直聊 · 周 leader（l2） | 390x844 | h=844 room:[0,54,390,735] tabbar:[0,789,390,55] | h=844 room:[16,66,358,736] |

landmark 格式为 `[x,y,width,height]`。例如 meeting-l1 的原 HTML 没有 leaderIndex/room（白板是独立整页），而 Vue 两者都有，这是 IA 变化的直接证据。

## 判读与复跑

1. 只有判定为「可比」的页面适合看 ratio 是否漂移；结构性差异页面的 ratio 只能作记录。
2. 整页 ratio 受大面积留白稀释，结构性改版也可能只有 2%–5%；请结合「可比性」、页面明细和布局 landmarks 判断。
3. 本 harness 不修改 `src/**`；每次都重新启动无痕浏览器页面，并清除 `visual-diff/` 后重新生成。
4. 复跑：`npm run visual-diff` 或 `node scripts/visual-diff.mjs`；只跑部分页面：`node scripts/visual-diff.mjs --page=settings-access,direct-l2 --viewport=1440x1000`（过滤运行只保留所选页面的产物）。
5. 如需更新基线，直接复跑并比较新旧 `report.json` 中同页同视口的 `metrics.ratio`；样式回归建议给可比页面设置 ±0.5–1.0 个百分点的噪声容差。

## 环境

- Node：v24.21.0
- 平台：darwin arm64
- Chrome：Chrome/158.0.8127.88
- 原始文件：`/Users/jinchao.chen/Desktop/agent/agent-group/product/ui-design/prototype/index.html`
- Vue 基址：`http://127.0.0.1:5174`
- 依赖版本：puppeteer-core ^25.19.0、pixelmatch ^8.0.0、pngjs ^7.0.0

