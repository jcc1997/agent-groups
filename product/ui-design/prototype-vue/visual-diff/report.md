# Visual Regression Report — 原 HTML vs Vue 原型

- 生成时间：2026/12/4 14:22:39（2026-12-04T06:22:39.552Z）
- 运行命令：`node scripts/visual-diff.mjs`
- 输出目录：`visual-diff/`
- 浏览器：Chrome/158.0.8127.108（headless，deviceScaleFactor=1）
- 像素阈值：pixelmatch threshold=0.1（includeAA=false）
- 视口：1440x1000、1024x900、390x844；每页额外等待 350ms
- 稳定性自检：开（间隔 160ms 连拍两张，差异应为 0）
- Dev server：复用 127.0.0.1:5174 上已运行的 Vite
- 门禁处理：原 HTML 预置 `sessionStorage.ag_token` 与 `localStorage.ag_onboard_done`；Vue 使用 `?token=demo-token&skipOnboarding=1` 深链，不依赖持久化。原 HTML 的 `#/leaders` 会改写 hash，报告记录最后渲染的 hash。
- diff 图读法：底图是淡化后的原 HTML 截图；洋红为差异像素，琥珀为 pixelmatch 判定的抗锯齿差异。

> 基线：本次运行结果为基线。ratio = diff pixels / total pixels；结构性差异页面不要求像素一致。

## 结论：哪些页面可比

| 页面 | 可比性 | 说明 |
| --- | --- | --- |
| 设置 · 访问分区 | 1440x1000：可比；1024x900：可比；390x844：可比 | 可比：建议把 ratio 波动当作样式回归信号，不要求像素一致。 |
| Leader 根页面 | 1440x1000：不可比（结构性）；1024x900：不可比（结构性）；390x844：部分可比 | 桌面端不可比（结构性差异）；移动端部分可比。 |
| 直聊 · 周 leader（l2） | 1440x1000：可比；1024x900：可比；390x844：可比 | 可比：聊天消息与审批卡内容一致，适合作为聊天页回归基线；桌面房间宽度和移动端导航的差异属于已知差异。 |
| 会议 / 白板 · 林 leader（l1） | 1440x1000：不可比（结构性）；1024x900：不可比（结构性）；390x844：不可比（结构性） | 不可比（结构性差异）：diff 仅记录内容迁移状态，不作为像素一致性目标。 |

- **可直接用于像素回归**：`settings-access`、`direct-l2`（桌面与移动均为同一界面；ratio 波动作为样式回归信号）。「可比」不等于像素一致，当前 ratio 主要来自组件化后的间距/侧栏宽度差异。
- **仅部分可比**：`leaders-root` 移动端（两侧都是列表根页，行内容仍有差异）。
- **不可直接比较**：`leaders-root` 桌面端（原 HTML 自动展开第一个房间，Vue 根页只有列表 + 空占位）、`meeting-l1`（会议从独立整页变为 workspace 内房间）。

## Ratio 总览

| 页面 | 1440x1000 | 1024x900 | 390x844 |
| --- | --- | --- | --- |
| 设置 · 访问分区 | 1.61% | 2.24% | 4.55% |
| Leader 根页面 | 2.77% | 3.93% | 4.31% |
| 直聊 · 周 leader（l2） | 2.51% | 3.46% | 6.10% |
| 会议 / 白板 · 林 leader（l1） | 2.49% | 3.32% | 4.64% |

## 详细数值

| 页面 | 视口 | 可比性 | Diff px | Total px | Ratio | 稳定性 drift（原始 / Vue） |
| --- | --- | --- | ---: | ---: | ---: | --- |
| 设置 · 访问分区 | 1440x1000 | 可比 | 23,129 | 1,440,000 | 1.61% | 0 px / 0 px ✓ |
| 设置 · 访问分区 | 1024x900 | 可比 | 20,633 | 921,600 | 2.24% | 0 px / 0 px ✓ |
| 设置 · 访问分区 | 390x844 | 可比 | 14,967 | 329,160 | 4.55% | 0 px / 0 px ✓ |
| Leader 根页面 | 1440x1000 | 不可比（结构性） | 39,856 | 1,440,000 | 2.77% | 0 px / 0 px ✓ |
| Leader 根页面 | 1024x900 | 不可比（结构性） | 36,223 | 921,600 | 3.93% | 0 px / 0 px ✓ |
| Leader 根页面 | 390x844 | 部分可比 | 14,182 | 329,160 | 4.31% | 0 px / 0 px ✓ |
| 直聊 · 周 leader（l2） | 1440x1000 | 可比 | 36,130 | 1,440,000 | 2.51% | 0 px / 0 px ✓ |
| 直聊 · 周 leader（l2） | 1024x900 | 可比 | 31,862 | 921,600 | 3.46% | 0 px / 0 px ✓ |
| 直聊 · 周 leader（l2） | 390x844 | 可比 | 20,082 | 329,160 | 6.10% | 0 px / 0 px ✓ |
| 会议 / 白板 · 林 leader（l1） | 1440x1000 | 不可比（结构性） | 35,864 | 1,440,000 | 2.49% | 0 px / 0 px ✓ |
| 会议 / 白板 · 林 leader（l1） | 1024x900 | 不可比（结构性） | 30,563 | 921,600 | 3.32% | 0 px / 0 px ✓ |
| 会议 / 白板 · 林 leader（l1） | 390x844 | 不可比（结构性） | 15,283 | 329,160 | 4.64% | 0 px / 0 px ✓ |

稳定性列是同一页面间隔 160ms 连拍两张的 drift（原始 / Vue）；数值为 0 说明截图可复现，ratio 不是动画噪声造成的。

## 运行诊断

- 所有对比均无 console error、pageerror 或资源加载失败。

## 页面明细与预期差异

### settings-access · 设置 · 访问分区

- 原 HTML：`file:///Users/jinchao.chen/Desktop/agent/agent-group/product/ui-design/prototype/index.html?token=demo-token#/settings`
- Vue：`http://127.0.0.1:5174/?token=demo-token&skipOnboarding=1#/settings/access`
- 预期差异：同一套设置 IA：都是单页滚动 + 左侧分区索引，并定位在「01 访问」。原 HTML 侧栏 208px、Vue 196px，导致内容整体左移约 8–12px，这是文字区域成片差异的主因；此外 Vue 组件化后字号、行高、间距、边框有轻微变化，Agents 列表里原 HTML 用中文状态（忙碌/空闲）和等待 meta，Vue 用 busy/idle 且省略等待文案；移动端原 HTML 顶栏保留搜索/主题/设置图标，Vue 移动端只保留品牌与连接状态。
- 判定：可比：建议把 ratio 波动当作样式回归信号，不要求像素一致。

| 视口 | 可比性 | Diff / Total | Ratio | 稳定性 drift（原始 / Vue） | 耗时 | 文件 |
| --- | --- | --- | ---: | --- | ---: | --- |
| 1440x1000 | 可比 | 23,129 / 1,440,000 | 1.61% | 0 px / 0 px ✓ | 3.6s | [original](1440x1000/settings-access-original.png) / [vue](1440x1000/settings-access-vue.png) / [diff](1440x1000/settings-access-diff.png) |
| 1024x900 | 可比 | 20,633 / 921,600 | 2.24% | 0 px / 0 px ✓ | 3.6s | [original](1024x900/settings-access-original.png) / [vue](1024x900/settings-access-vue.png) / [diff](1024x900/settings-access-diff.png) |
| 390x844 | 可比 | 14,967 / 329,160 | 4.55% | 0 px / 0 px ✓ | 3.0s | [original](390x844/settings-access-original.png) / [vue](390x844/settings-access-vue.png) / [diff](390x844/settings-access-diff.png) |

### leaders-root · Leader 根页面

- 原 HTML：`file:///Users/jinchao.chen/Desktop/agent/agent-group/product/ui-design/prototype/index.html?token=demo-token#/leaders`
- Vue：`http://127.0.0.1:5174/?token=demo-token&skipOnboarding=1#/leaders`
- 预期差异：桌面端 IA 不同：原 HTML 的 #/leaders 会自动选中第一个 leader 并展开 master-detail 房间（hash 被改写为 #/leaders/l1/direct），Vue 根页只渲染 leader 列表 +「还没有选择 leader」空占位。移动端两侧都是列表根页，可比性提高，但行内容不同：原 HTML 有等待时长与中文状态，Vue 省略等待并直接显示 busy/idle。
- 判定：桌面端不可比（结构性差异）；移动端部分可比。

| 视口 | 可比性 | Diff / Total | Ratio | 稳定性 drift（原始 / Vue） | 耗时 | 文件 |
| --- | --- | --- | ---: | --- | ---: | --- |
| 1440x1000 | 不可比（结构性） | 39,856 / 1,440,000 | 2.77% | 0 px / 0 px ✓ | 3.6s | [original](1440x1000/leaders-root-original.png) / [vue](1440x1000/leaders-root-vue.png) / [diff](1440x1000/leaders-root-diff.png) |
| 1024x900 | 不可比（结构性） | 36,223 / 921,600 | 3.93% | 0 px / 0 px ✓ | 3.6s | [original](1024x900/leaders-root-original.png) / [vue](1024x900/leaders-root-vue.png) / [diff](1024x900/leaders-root-diff.png) |
| 390x844 | 部分可比 | 14,182 / 329,160 | 4.31% | 0 px / 0 px ✓ | 3.0s | [original](390x844/leaders-root-original.png) / [vue](390x844/leaders-root-vue.png) / [diff](390x844/leaders-root-diff.png) |

### direct-l2 · 直聊 · 周 leader（l2）

- 原 HTML：`file:///Users/jinchao.chen/Desktop/agent/agent-group/product/ui-design/prototype/index.html?token=demo-token#/leaders/l2/direct`
- Vue：`http://127.0.0.1:5174/?token=demo-token&skipOnboarding=1#/leaders/l2/direct`
- 预期差异：同一个 leader（l2）的同一个 direct room，消息与审批卡内容一致。桌面端原 HTML 深链加载时会把 leader 列表折叠（list-collapsed），房间占满内容区（1152px）；Vue 深链仍显示 280px 的 leader 列表，房间只有 860px，这是最明显的布局差异。房间头也不同：原 HTML 带头像和中文状态 meta，Vue 无头像且直接显示 idle；Vue 缺附件按钮与 Enter/Shift 快捷键提示。移动端原 HTML 详情页仍保留底部 tabbar，Vue 详情页改为隐藏 tabbar 的页面栈。
- 判定：可比：聊天消息与审批卡内容一致，适合作为聊天页回归基线；桌面房间宽度和移动端导航的差异属于已知差异。

| 视口 | 可比性 | Diff / Total | Ratio | 稳定性 drift（原始 / Vue） | 耗时 | 文件 |
| --- | --- | --- | ---: | --- | ---: | --- |
| 1440x1000 | 可比 | 36,130 / 1,440,000 | 2.51% | 0 px / 0 px ✓ | 3.6s | [original](1440x1000/direct-l2-original.png) / [vue](1440x1000/direct-l2-vue.png) / [diff](1440x1000/direct-l2-diff.png) |
| 1024x900 | 可比 | 31,862 / 921,600 | 3.46% | 0 px / 0 px ✓ | 3.5s | [original](1024x900/direct-l2-original.png) / [vue](1024x900/direct-l2-vue.png) / [diff](1024x900/direct-l2-diff.png) |
| 390x844 | 可比 | 20,082 / 329,160 | 6.10% | 0 px / 0 px ✓ | 3.0s | [original](390x844/direct-l2-original.png) / [vue](390x844/direct-l2-vue.png) / [diff](390x844/direct-l2-diff.png) |

### meeting-l1 · 会议 / 白板 · 林 leader（l1）

- 原 HTML：`file:///Users/jinchao.chen/Desktop/agent/agent-group/product/ui-design/prototype/index.html?token=demo-token#/leaders/l1/meeting`
- Vue：`http://127.0.0.1:5174/?token=demo-token&skipOnboarding=1#/leaders/l1/meeting`
- 预期差异：IA 已变：原 HTML 的会议是内容区里的独立整页白板（保留全局左栏，但没有 leader 列表/房间头，讨论浮层固定在右下，移动端用底部「白板/讨论」tabbar）；Vue 的会议在 workspace 房间内，保留全局左栏、leader 列表、房间头和白板/讨论切换，移动端是详情页栈且隐藏底部 tabbar。布局、容器宽度、讨论区位置均不同。
- 判定：不可比（结构性差异）：diff 仅记录内容迁移状态，不作为像素一致性目标。

| 视口 | 可比性 | Diff / Total | Ratio | 稳定性 drift（原始 / Vue） | 耗时 | 文件 |
| --- | --- | --- | ---: | --- | ---: | --- |
| 1440x1000 | 不可比（结构性） | 35,864 / 1,440,000 | 2.49% | 0 px / 0 px ✓ | 3.6s | [original](1440x1000/meeting-l1-original.png) / [vue](1440x1000/meeting-l1-vue.png) / [diff](1440x1000/meeting-l1-diff.png) |
| 1024x900 | 不可比（结构性） | 30,563 / 921,600 | 3.32% | 0 px / 0 px ✓ | 3.5s | [original](1024x900/meeting-l1-original.png) / [vue](1024x900/meeting-l1-vue.png) / [diff](1024x900/meeting-l1-diff.png) |
| 390x844 | 不可比（结构性） | 15,283 / 329,160 | 4.64% | 0 px / 0 px ✓ | 3.0s | [original](390x844/meeting-l1-original.png) / [vue](390x844/meeting-l1-vue.png) / [diff](390x844/meeting-l1-diff.png) |

## 布局特征（辅助判断结构性差异）

| 页面 | 视口 | 原 HTML landmarks | Vue landmarks |
| --- | --- | --- | --- |
| 设置 · 访问分区 | 1440x1000 | h=1000 sidebar:[0,56,208,944] | h=1000 sidebar:[0,56,208,944] |
| 设置 · 访问分区 | 1024x900 | h=900 sidebar:[0,56,188,844] | h=900 sidebar:[0,56,208,844] |
| 设置 · 访问分区 | 390x844 | h=844 tabbar:[0,789,390,55] | h=844 tabbar:[0,788,390,56] |
| Leader 根页面 | 1440x1000 | h=1000 sidebar:[0,56,208,944] leaderIndex:[248,183,280,789] room:[552,183,848,789] | h=1000 sidebar:[0,56,208,944] leaderIndex:[236,131,420,837] room:[672,131,740,837] |
| Leader 根页面 | 1024x900 | h=900 sidebar:[0,56,188,844] leaderIndex:[220,183,260,689] room:[500,183,492,689] | h=900 sidebar:[0,56,208,844] leaderIndex:[236,131,319,737] room:[571,131,425,737] |
| Leader 根页面 | 390x844 | h=844 leaderIndex:[0,54,390,563] tabbar:[0,789,390,55] | h=844 leaderIndex:[16,121,358,380] tabbar:[0,788,390,56] |
| 直聊 · 周 leader（l2） | 1440x1000 | h=1000 sidebar:[0,56,208,944] leaderIndex:[248,183,0,789] room:[248,183,1152,789] | h=1000 sidebar:[0,56,208,944] leaderIndex:[236,131,72,837] room:[324,131,1088,837] |
| 直聊 · 周 leader（l2） | 1024x900 | h=900 sidebar:[0,56,188,844] leaderIndex:[220,183,0,689] room:[220,183,772,689] | h=900 sidebar:[0,56,208,844] leaderIndex:[236,131,72,737] room:[324,131,672,737] |
| 直聊 · 周 leader（l2） | 390x844 | h=844 room:[0,54,390,735] tabbar:[0,789,390,55] | h=844 room:[0,106,390,738] |
| 会议 / 白板 · 林 leader（l1） | 1440x1000 | h=1000 sidebar:[0,56,208,944] board:[248,88,1152,890] | h=1000 sidebar:[0,56,208,944] leaderIndex:[236,131,72,837] room:[324,131,1088,837] board:[345,247,1046,700] |
| 会议 / 白板 · 林 leader（l1） | 1024x900 | h=900 sidebar:[0,56,188,844] board:[220,88,772,790] | h=900 sidebar:[0,56,208,844] leaderIndex:[236,131,72,737] room:[324,131,672,737] board:[345,247,630,600] |
| 会议 / 白板 · 林 leader（l1） | 390x844 | h=844 board:[0,54,390,724] tabbar:[0,789,390,55] | h=844 room:[0,106,390,738] board:[14,149,362,607] |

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
- Chrome：Chrome/158.0.8127.108
- 原始文件：`/Users/jinchao.chen/Desktop/agent/agent-group/product/ui-design/prototype/index.html`
- Vue 基址：`http://127.0.0.1:5174`
- 依赖版本：puppeteer-core ^25.19.0、pixelmatch ^8.0.0、pngjs ^7.0.0

