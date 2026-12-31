# 前端测试分层与去重决定（#68 T3）

2026-12-30 · issue #68 T3（`task_20261230T000654_db6ac361`）· 输入：T1 只读静态审计
（`.worktrees/issue-68-t1-frontend-test-audit/.dev/evidence/issue68-t1-audit.md`）

> 本页是「谁该测什么、哪些 Vitest↔Playwright 重叠候选怎么处理」的约定。
> 本轮只落地低风险基础设施（超时/等待常量）；大规模迁移留待测试放行后按第 3 节逐条验证再做。

## 1. 分层：哪些必须 jsdom，哪些必须浏览器

| 层 | 工具 | 放什么 | 不放什么 |
|---|---|---|---|
| 纯逻辑 | Vitest（无 DOM / jsdom） | `web/src/lib/**`、stores、API 归一化、选择器/格式化/状态机/乐观更新/错误分支 | 真实布局、滚动度量、网络、Service Worker |
| 组件 DOM 行为 | Vitest + jsdom | 挂载、事件、条件渲染、ARIA/testid、键盘交互、空态 | 像素布局、换行、滚动条、真实字体 |
| 样式契约 | Vitest（集中到 contract 测试） | token 是否存在、关键 class 是否接线、深浅色变量是否齐全 | 用 regex 断言某条 CSS 规则的字符串形态（脆） |
| 真实浏览器 | Playwright（e2e） | 真实 Hub + 浏览器：路由跳转、SSE、滚动/视口/溢出、离线/SW、请求拦截、fake runtime 全流程、布局截图 | 纯字符串/纯函数断言 |
| preview 工具链 | `test/preview/preview_test.sh` | `deploy/preview/preview.sh` 的参数/清理/端口/并发/SSH/Dockerfile 契约 | PR 门禁 `make gate` 只在改到 preview 路径时跑（changed-checks `preview` 模块）；全量 `make check` / `make verify` 保留 |

一句话：**jsdom 证明「组件/逻辑对」，Playwright 证明「真实浏览器里对」，preview 只证明部署脚本对。**

## 2. 15 组重叠候选的逐项决定

T1 §2.2 列出 13 个 Vitest↔Playwright 主题；另 2 组来自 §4.2 的去重候选（静态 CSS 断言集中化、preview 触发）。
决定取值：**保留 e2e / 迁到 Vitest / 合并 / 删除重复（仅删重复断言，不删关键断言、不 skip）**。

| # | 主题 | Vitest | Playwright | 决定 | 理由 |
|---|---|---|---|---|---|
| G1 | PWA / SW | `pwa.test.ts`（14） | `29-pwa`、`p1-f18-offline-send` | 保留 e2e + Vitest（互补） | Vitest 测 SW 更新逻辑/manifest/缓存策略；e2e 测真实 SW 控制页面 + 离线导航。manifest 的 served 校验留 e2e |
| G2 | Working 状态 / Pill | `working-agents`、`working`、`status-bar` | `23-working-indicator`、`33-working-agents-pill` | 保留 e2e 关键流程；DOM 细节留 jsdom，e2e 纯 DOM 断言去重 | e2e 的 reload 后仍显示、真实 turn 结束清零是浏览器价值；选择器/DOM 交互 jsdom 已覆盖 |
| G3 | Markdown / HTML 安全 | `markdown`(38)、`markdown-view`、`thread-markdown`、`card-title-markdown`、`message-content*`、`message-render`、`security-rendering` | `27-markdown-messages`(4)、`31-card-title-markdown`、`32-thread-markdown`(3) | e2e 保留布局/视口/真实注入；纯转义断言只留 Vitest | 转义/危险链接 jsdom 已充分覆盖；e2e 的「长报告不撑宽」「390px」是浏览器价值 |
| G4 | Reference cards | `reference-cards`(15) | `28-reference-cards` | jsdom 留渲染/点击；e2e 只留真实跳转/路由 | 卡片渲染/点击在 jsdom；e2e 只该证明真实跳转与路由 |
| G5 | 项目页 / issue 列表 | `project-shell`(25)、`project-filter`(15)、`issue-list`(19)、`issue-detail`(25)、`docs`(31) | `15-admin-issues`、`18-project-create`、`p1-f9-two-projects`、`34-project-status-filter`、`p1-f14-page-edit` | 保留 e2e 真实创建/筛选/status 流 + jsdom DOM 断言；静态 CSS 断言按 G14 集中 | 两层各测一半；CSS 正则混在行为测试里是脆性来源 |
| G6 | Settings / Onboarding | `settings-sections`(25)、`setup-onboarding`(38)、`cos-model-control`(14) | `01-setup-onboarding`(3)、`19-prompt-settings`(2)、`20-settings-nodes`、`m7-03-settings-cos` | 互补，两层都保留 | e2e 保留首次设置与真实保存/重启；jsdom 覆盖字段/条件渲染 |
| G7 | 房间列表 / 房间 | `room-list-page`(23)、`room-activity`(24)、`room-unread`、`room-window-scroll`(18) | `02-leader-room`、`25-sse-realtime`(2)、`m7-02-mentions` | 互补，两层都保留 | `room-window-scroll` 是 jsdom 假滚动（非真布局），不能替代真实浏览器 |
| G8 | 图片 | `message-images`(12)、`room-send-images`(9)、`composer-images`(8)、`image-client`(16) | `26-chat-images` | jsdom 留客户端缩放/上传逻辑；e2e 留真实上传展示 | 真实上传/展示必须浏览器；客户端逻辑在 jsdom 更快更稳 |
| G9 | SSE | `sse-connection`(21)、`sse-status`(8)、`message-stream`(16) | `25-sse-realtime`(2)、`p1-f19-reconnect-restart` | 互补，两层都保留 | jsdom 用 fake EventSource/timers；e2e 测真实流与重连 |
| G10 | 滚动逻辑 | `rooms/chat-scroll`(9)、`boss-room-scroll`(4) | 相关房间 e2e | jsdom 逻辑回归保留；真实滚动仍由 e2e 验证 | jsdom 的 `scrollTop` 是自建 stub，不能取代真实布局 |
| G11 | 看板 | `board-edit`(32) | `p1-f16-board` | 互补，两层都保留 | jsdom 覆盖状态断言；e2e 覆盖真实编辑流程 |
| G12 | 页面路由 | `page-router`(21)、`route-table`(12)、`router`(20) | `p1-f15-page-router` | jsdom 留路由表/解析/守卫；e2e 留真实导航 | `router.test.ts` 的 scrollBehavior teardown 历史问题（ci.md 213）→ 真实导航留给 e2e |
| G13 | 脚本错误 / XSS | `security-rendering`(9) | `41-script-error` | 互补，两层都保留 | e2e 验证真实页面无脚本注入；jsdom 测渲染转义 |
| G14 | 静态 CSS / 源码断言（§2.3：20 文件、76 `readFileSync`、289 `toMatch`） | 散落在各行为测试里 | — | 合并到 `web/test/contracts/css-contracts.test.ts`（只搬运、不删断言）；本轮不做 | 纯搬运，但需放行后验证；先约定「行为测试不放 CSS 正则」 |
| G15 | `test-preview` 触发 | `preview_test.sh`（25 例） | — | **已定（#72 T2）**：PR 路径 `make gate`（`scripts/changed-checks.mjs` 的 `preview` 模块，命中 `deploy/preview/**`、`test/preview/**`、`scripts/preview/**` 才跑 `bash test/preview/preview_test.sh`）按影响触发；全量 `make check` / `make verify` 保留 `test-preview`（`test/architecture/makefile_gates_test.go` 断言 `check` 依赖 `test-preview`）；`make test-frontend` 默认不跑，`WITH_PREVIEW=1` 或 preview 路径改动时加入；不改 Makefile/契约 | 覆盖不弱化：改到 preview 路径的 PR 必跑，全量门禁（main/release verify）仍全跑 25 例；普通前端改动不再为无关的 preview 回归买单 |

**必须保留（不可删/不可 skip）**：PWA/离线（`29-pwa`、`p1-f18`）、核心流程（`p0-happy-flow`、`p1-f5..f22`、`01-setup-onboarding`、`02-leader-room`、`25-sse-realtime`、`11-migration-upgrade`）、布局/视口（`27`、`32`、`31`）、真实 SW/缓存/请求拦截、安全（`41-script-error`、`security-rendering`）、preview 工具链全部 25 例。

## 3. 文件级迁移清单

| 文件 | 动作 | 状态 |
|---|---|---|
| `web/vitest.config.ts` | 超时用 `VITEST_TEST_TIMEOUT_MS` / `VITEST_HOOK_TIMEOUT_MS` 覆盖（默认 30s/30s） | ✅ 本轮已做 |
| `test/e2e/helpers.mjs` | `UI_WAIT_MS`（`E2E_UI_WAIT_MS`，默认 10s）替换 CoS Chat helper 里 4 处 5s 断言 | ✅ 本轮已做 |
| `test/e2e/fixtures/harness-lifecycle.mjs` | `HARNESS_EXIT_TIMEOUT_MS`（`E2E_HARNESS_EXIT_MS`，默认 10s）替换 5s 退出/grace | ✅ 本轮已做 |
| `web/test/README.md` | 补分层约定 + 指向本页 | ✅ 本轮已做 |
| `web/test/contracts/css-contracts.test.ts` | 集中 20 个文件的 CSS 正则断言 | ⏳ 放行后（只搬运，先对照断言清单） |
| `test/e2e/tests/27-markdown-messages.spec.mjs`、`32-thread-markdown.spec.mjs`、`31-card-title-markdown.spec.mjs` | 删纯转义/纯文本断言（jsdom 已有），只留布局/视口/真实注入 | ⏳ 放行后逐条核对覆盖 |
| `test/e2e/tests/23-working-indicator.spec.mjs`、`33-working-agents-pill.spec.mjs` | 去重纯 DOM 交互断言，保留 reload / 真实 turn 结束 | ⏳ 放行后 |
| `test/e2e/tests/28-reference-cards.spec.mjs` | 去重卡片渲染细节，保留真实跳转/路由 | ⏳ 放行后 |
| `web/test/smoke/markdown*.test.ts` 等 8 个 markdown 文件 | 合并为 2–3 个（parse/render + security） | ⏳ 放行后 |
| `test/e2e/tests/31/32/27-markdown-*.spec.mjs` | 抽共享 setup/helper（不减少断言） | ⏳ 放行后 |
| `test/e2e/helpers.mjs` + 19 处 spec `sleep(` + 2 处 `waitForTimeout(400/600)` | 统一到 `expect.poll` / 事件等待 | ⏳ 放行后（本轮只做 helpers 常量） |
| `web/test/**`（9 文件轮询 `waitFor` 用真实 `setTimeout`） | 已有 timeout + `flushPromises()` 的轮询 helper，保留不改 | ✅ 评估后保留 |
| `docs/engineering/ci.md` | 49/64 → 50/66 spec/test 数、新入口 | T2 负责 |
| `Makefile` / `scripts/` / `.github/workflows` | 统一入口 `make test-frontend` | T2 负责（本轮不动） |
| `docs/engineering/frontend-test-strategy.md`、`docs/engineering/ci.md` | test-preview 按影响触发最终方案（PR gate 走 changed-checks `preview` 模块；全量 `check`/`verify` 保留；契约不改） | ✅ #72 T2 已做（文档） |

## 4. 本轮落地的低风险基础设施改动

- **Vitest 超时**：`web/vitest.config.ts` 的 `testTimeout` / `hookTimeout` 改为 `VITEST_TEST_TIMEOUT_MS` / `VITEST_HOOK_TIMEOUT_MS` 可覆盖（默认 30s，原值不变）。高负载机器不再靠改文件调参。
- **e2e UI 等待**：`test/e2e/helpers.mjs` 新增 `UI_WAIT_MS`（`E2E_UI_WAIT_MS`，默认 10_000），替换 `showCosChat` / `hideCosChat` 里 4 处 `timeout: 5_000`（高负载最先抖动的 5s 窗口）。
- **e2e 进程退出等待**：`test/e2e/fixtures/harness-lifecycle.mjs` 新增 `HARNESS_EXIT_TIMEOUT_MS`（`E2E_HARNESS_EXIT_MS`，默认 10_000），替换 `waitForTreeExit` / `terminateProcessTree` / `stopHarnessInstance` 的 5s 退出与 SIGTERM grace。
- 均为常量集中 + 环境变量覆盖，断言与流程不变；默认值有上限（10–30s），真挂死仍会失败。

### 4.1 #72 T2：test-preview 按影响触发（最终方案）

- **PR 门禁 `make gate`**（`scripts/gate.mjs` → `scripts/changed-checks.mjs`）：`preview` 模块的路径映射是 `^deploy/preview/`、`^test/preview/`、`^scripts/preview/`，命中才生成 `preview-test` 计划（`bash test/preview/preview_test.sh`）；`case 'preview'` 在 `scripts/changed-checks.mjs`，模块名在 `MODULE_ORDER` 里。普通 web/go/docs 改动不为无关的 preview 回归买单。
- **全量 `make check` / `make verify` 保留 `test-preview`**（`Makefile` 的 `check` 依赖列表；`test/architecture/makefile_gates_test.go` 第 82 行断言 `check` 含 `test-preview`、第 193 行断言 `scripts/verify-parallel.sh` 的 check 阶段含 `test-preview`）。覆盖不弱化：release 的 verify（tag）与手动 main-verify（`workflow_dispatch`）仍跑全量 25 例 preview 回归。
- **`make test-frontend`** 默认不跑 preview；`WITH_PREVIEW=1` 或改动 preview 路径时加入（见 `docs/engineering/ci.md`「preview 位置」）。
- **契约/代码未改**：`test/architecture/**`、`Makefile`、`scripts/**`、`.github/workflows/**` 本轮不动——现网行为已满足「PR 按影响触发 + 全量保留」。

## 5. 未验证 / 待放行

- 本轮按安排**未跑** vitest / playwright / build / preview（Phoebe 独占测试窗口）。
- #72 T2 自检：`go test ./test/architecture -count=1`、`node scripts/test-changed-checks.mjs` 通过（README 文档改动，无代码/契约改动）；未跑 `make gate` / `make check` / e2e（发布冻结）。
- 放行后按顺序验：
  1. `cd web && node_modules/.bin/vitest run`（确认 30s timeout 及 env 覆盖不改变行为）；
  2. `make e2e`（确认 helpers / harness 常量改动不破任何 spec）；
  3. `make check`（确认全量门禁）；
  4. 之后才按第 3 节逐条做去重迁移，并用前后断言清单对比确认无关键断言丢失。
