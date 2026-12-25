# E2E 浏览器测试隔离（E1）与并行分片

2026-12-18 · 基线 `a053594` · 对应 [持续迭代整改计划](improvement-plan.md) 的 E1。2026-12-25 按 issue 1 / T3 更新：`make e2e` 改为 4 个并行 shard（`test/e2e/run-shards.mjs`），补齐 shard 顺序依赖，并记录当前隔离边界、清理规则、运行方式与实测结果。

> 历史复核注记（2026-12-18，E1 已合入 main `c9c4a9f`）：确认 01/09/11 隔离、并发、失败与 SIGKILL 清理主路径；当时列出的边界（`verifyOwnership`、注册表重试、Vite 残留等）见下方「限制与后续」。当前实现已覆盖其中正常失败、Ctrl-C 与遗留清理路径。

本文说明浏览器 E2E 的隔离边界、清理规则、运行方式和已知限制；不改变产品行为。

## 1. 范围与不变量

- 使用独立临时 Hub（`startIsolatedHub()` / `isolatedHubs` fixture）的 Spec：`01-setup-onboarding`（首次设置）、`09-restart`（重启）、`11-migration-upgrade`（旧数据拒绝）、`23-working-indicator`、`24-acceptance-unread-isolated`、`28-reference-cards`、`29-pwa` 和 `m7-03-settings-cos` 的 legacy 用例。每个实例拥有自己的 Hub 进程树、临时数据目录、本地 Node 数据目录、工作区和临时端口。
- 其余 Spec 运行在各自 shard 的共享 Hub 上（由该 shard 的 `global-setup.mjs` 启动；每个 shard 一份）。shard 内保持默认单 Worker 串行：**在共享状态全部消除之前，`fullyParallel` 保持 `false`、`workers` 保持 `1`，不得在 shard 内开启并行。**
- 所有数据目录均为 `os.tmpdir()` 下的 `ag-e2e-*` 临时目录。测试不读写 `~/.agent-groups`、`.dev/data` 或仓库 `./data`；`startIsolatedHub` 在启动前拒绝不在临时目录下的 `dataDir`。
- 测试失败、启动失败和 teardown 失败都不得被静默吞掉：清理失败会抛出并让测试/套件失败；残留记录留给下一次同端口的 global setup/teardown 重试。
- 令牌只存在于忽略提交的 `.tmp/hub-<port>.json` / Hub 状态中；隔离实例注册表不含令牌，错误信息会脱敏 `token=` 与 `Authorization: Bearer ...`。

## 2. 隔离模型

| 对象 | 共享串行路径（其余 Spec；每个 shard 一份） | 隔离路径（01/09/11/23-working/24/28/29、m7-03 legacy） |
|---|---|---|
| Hub 数据目录 | shard 的 `global-setup` 新建 `ag-e2e-*` | 每个测试 `startIsolatedHub()` 新建 `ag-e2e-isolated-*`；09/ m7-03 重启复用同一目录；11 的旧数据目录由 `v1-database.mjs` 生成 `ag-e2e-legacy-*`（`user_version` 1 或 12），新目录走 `startIsolatedHub()` 的 `ag-e2e-isolated-*` |
| Node 数据目录 | `<dataDir>-node` | 同样为 `<dataDir>-node`；因 `dataDir` 独立而独立 |
| 工作区 | `<dataDir>/workspace` | 同样位于实例自己的 `dataDir` 内 |
| 端口 | 每个 shard 一个 `E2E_HUB_PORT`（默认 45995；`make e2e` 为 46401–46404） | `freePort()` 分配的空闲端口；重启复用同一端口；拒绝 `make dev` 的 4517 |
| 进程 | 各 shard 的 `global-setup` 启动，`global-teardown` 停止 | `isolatedHubs` fixture（01/09/11/24）或 `startIsolatedHub` + `try/finally`（23-working/28/29/m7-03）启动并停止；测试结束/失败时停止 |
| 状态文件 | `.tmp/hub-<hubPort>.json` | `.tmp/isolated-<hubPort>.json` 注册表（仅本套件端口，记录 pid/port/dataDir，无令牌） |

### 2.1 进程树与清理

- POSIX 下 Hub 以 `detached: true` 启动，成为独立进程组组长；它自动拉起的本地 Node（以及 `caffeinate` 等辅助进程）继承该进程组。停止时先向 `-pid` 发 `SIGTERM`，等待最多 5s（Hub 自身还有 10s 的优雅关闭预算），再 `SIGKILL` 并等待进程组退出；若仍存活则抛错。`stop()` 幂等。
- 只有同时满足以下条件的目录才会被删除：路径解析后直接位于 `os.tmpdir()` 下、basename 以 `ag-e2e-` 开头；Node 数据目录必须恰好是 `<dataDir>-node`。因此生产目录、开发目录、仓库 `./data` 及任意其它路径不会进入删除逻辑。
- `startIsolatedHub` 启动失败时（例如二进制缺失/损坏数据库/端口不可用），在 `catch` 中终止已启动的整棵进程树、移除本次临时目录并注销注册表记录，然后抛出去敏后的错误。
- `isolatedHubs` fixture 跟踪测试内所有实例；测试断言失败或抛错时 Playwright 仍会执行 fixture teardown 并逐个 `stop()`；清理失败会追加到测试错误中。
- 遗留清理：共享 Hub 的状态文件与隔离注册表按 `E2E_HUB_PORT` 分文件。下一次同端口 global setup 启动前，会先停止并清理上次崩溃残留的共享 Hub 和隔离实例；global teardown 也会兜底清扫隔离注册表。POSIX 下在发信号前用 `ps` 核对进程组/命令确实引用该实例的临时数据目录，避免 PID 复用误杀无关进程；身份不匹配时只清理临时目录，不发信号。
- `global-setup` 另注册 `process.once('exit')` 同步兜底（SIGKILL 进程组 + 移除临时目录），用于未执行 teardown 的异常退出；SIGKILL 击穿所有处理器时由下一次 setup 的遗留清理兜底（前提是状态/注册表文件已落盘）。
- Windows 回退为 `taskkill /PID <pid> /T [/F]`（无进程组与 `ps` 身份核对）；本仓库 E2E 的实测平台为 macOS/POSIX，Windows 路径未经实测。

### 2.2 端口与配置

- 端口解析逻辑在运行时位于 `fixtures/harness-config.mjs`，并在 `playwright.config.ts` 内联一份等价校验（配置由 Playwright 以 CommonJS 方式加载；若配置导入 ESM helper，Node 会把该 helper 缓存为 CJS，随后 Spec 的 ESM 命名导入会失败）。两处需同步修改。
- `E2E_HUB_PORT` 默认 45995；`make e2e` 通过 `run-shards.mjs` 为 4 个 shard 分别设置 `E2E_PORT_BASE + i`（默认 base 46400 → 46401–46404）。`E2E_WEB_PORT` 未设置时按 `5273 + (hubPort - 45995)` 推导，因此每个 shard 自动获得独立 Vite 端口（46400→5678、46401→5679、46402→5680、46403→5681、46404→5682）。若推导结果越界、等于 Hub 端口或已被占用，进程会快速失败；此时显式设置 `E2E_WEB_PORT` 或换端口。
- Playwright `outputDir` 为 `test/e2e/test-results/<hubPort>-<webPort>`；日志在 `.tmp/hub-<hubPort>.log`，均被 `.gitignore` 忽略。`run-shards.mjs` 把每个 shard 的列表/JSON 报告写到 `.tmp/shards-<stamp>-<pid>/shard-<i>.log|json`。
- Vite 使用 `reuseExistingServer: false`；每个 shard 各自启动/停止自己的 Vite，不共享已有开发服务器。

### 2.3 确定性 fixture 与顺序依赖

- `fixtures/isolated-hub.mjs`：基于 `@playwright/test` 扩展的 `test`/`expect`，提供 `isolatedHubs.start(options)`；所有实例在测试结束后必停。
- `fixtures/v1-database.mjs`：用真实 `sqlite3` CLI 建的旧格式（`user_version=1` 或 `12`）数据目录夹具（`ag-e2e-legacy-*`，含固定项目行 `proj_e2e_legacy_fixture`）；生成失败时自行清理临时目录。`11-migration-upgrade.spec.mjs` 断言新版在旧目录上非零退出并给出中文拒绝提示（如「这是旧版数据，新版不能用」「未改动」）、目录递归 sha256+mtime+size 不变、无兄弟 `-node` 目录，再用 `startIsolatedHub()` 的新目录确认首次设置页面与 `/meta` 的 `db_schema_version=100`。
- `fixtures/isolation-assertions.mjs`：`assertIsolatedHub`（临时目录、`-node` 兄弟目录、端口、真实进程、与共享 Hub 的 PID/端口/数据目录互异）、`assertDistinctHubs`、`expectHubStopped`（PID/进程组/进程树/数据目录均清理，`keepData` 时保留数据与 Node 目录）、`readSharedHubState`。
- `fixtures/harness-lifecycle.mjs` / `harness-registry.mjs`：进程树、临时目录守卫、注册表与遗留清理实现。
- 共享 Hub 的 Spec 不再假定文件顺序：`openShell` / `ensureOnboardingCompleted` 在首次使用时完成 onboarding；`createCoSApi` / `createLeaderApi` 在 `POST /start` 前等待本地 Node 在线（避免 503 `NODE_OFFLINE`）；`07-meetings` 两个测试都先确保 onboarding；`22-leader-restart` 等 agent detail 稳定后再取 sessionId，且重启后等待相同 sessionId。分片后每个 shard 的共享 Hub 从零启动，仍依赖这些自举逻辑。

## 3. 运行方式

完整套件（默认 4 个并行 shard，端口 46401–46404 / Vite 5679–5682）：

```bash
make e2e
# 覆盖 shard 数 / 端口基准（4 是 12 核 Mac 的可靠默认值）
E2E_SHARDS=4 E2E_PORT_BASE=46400 make e2e
```

`make e2e` 先 `make build`，再由 `run-shards.mjs` 并发启动每个 shard 的 Playwright + Hub + Vite；每个 shard 跑完整分配到的 spec 文件（Playwright `--shard=i/N`，同一文件不拆分）。结束时打印每个 shard 的结果与耗时、列出全部失败用例并汇总 `E2E result: N tests, P passed, F failed (...)`；任一 shard 失败/缺报告即非零退出。`run-shards.mjs` 收到 Ctrl-C（SIGINT/SIGTERM）会向各 shard 进程组转发信号，等待后 `SIGKILL` 超时 shard，再清扫 Hub 状态文件、隔离注册表和按端口匹配的 Vite/Hub 进程，最后以 130 退出。

单个 Spec（共享套件 Hub 仍会由 global setup 启动，但隔离 Spec 不读写其状态；端口仍不得用 4517）：

```bash
cd test/e2e
E2E_HUB_PORT=46400 npx playwright test tests/05-acceptance.spec.mjs
E2E_HUB_PORT=46400 npx playwright test tests/01-setup-onboarding.spec.mjs
E2E_HUB_PORT=46400 npx playwright test tests/23-working-indicator.spec.mjs
```

两个独立 Spec 在不同端口并发（给不同 `E2E_HUB_PORT`；Web 端口自动推导为 5678/5679）：

```bash
cd test/e2e
E2E_HUB_PORT=46400 npx playwright test tests/01-setup-onboarding.spec.mjs > /tmp/e1-01.log 2>&1 &
E2E_HUB_PORT=46401 npx playwright test tests/09-restart.spec.mjs > /tmp/e1-09.log 2>&1 &
wait
```

若所在机器端口已被其他服务占用，追加 `E2E_WEB_PORT=<free>`（两个进程必须各不相同），或换 `E2E_HUB_PORT` / `E2E_PORT_BASE`。本机 2026-12-25 实测记录见下方第 4 节。

## 4. 验证记录（2026-12-25，分支 `i01/t3`）

- **rename 后（issue 1 / T6a）**：当前套件为 63 tests / 40 spec 文件；全量 `make e2e`（4 shards）63 passed / 0 failed（约 86s）。下方 T3 记录里的 61 tests 是 rename 前的历史测量。
- **完整 `make e2e`（4 shard）**：最终代码（含 `31f0796` working-pill 重连修复）上连续 3 次 `make e2e` 全绿：e2e 105.1s / 83.3s / 84.3s（含 build 的 `make e2e` 实际 113.7s / 88.6s / 89.6s），每次 61 tests / 61 passed / 0 failed。单次分片耗时示例：第 2 次 17.8s/53.6s/63.1s/83.3s，第 3 次 17.8s/53.6s/63.0s/84.3s。
- **完整串行套件**：`cd test/e2e && E2E_HUB_PORT=46400 npx playwright test` → **61 passed (4.7m)**（2026-12-25，最终 web 重连修复前；`22-leader-restart` 4 个测试均通过）。`22-leader-restart.spec.mjs` 单跑在修复后连续 3 次均 **4 passed (5.9s / 6.5s / 5.5s)**，并在 4-shard 运行中多次通过。
- **2 shard 运行 Ctrl-C**：`node test/e2e/run-shards.mjs --shards 2 --base-port 46420` 运行中发送 SIGINT → 退出码 130；无残留 Hub/Vite/Node/Playwright 进程指向 46421/46422，`.tmp/hub-*.json`、`.tmp/isolated-*.json` 及隔离实例临时目录均被清理。
- **单 spec 与隔离**：`05-acceptance.spec.mjs` 3 passed；`23-acceptance-closure.spec.mjs` 1 passed；`24-acceptance-unread-isolated.spec.mjs` 1 passed（隔离 Hub）。`01/09/11/23-working/24/28/29` 隔离路径与 `m7-03` legacy 隔离 Hub 均在 shard 中通过。
- **并行 shard 下的顺序依赖修复**：6-shard 首次运行暴露 `07-meetings` 未 onboarding、`22-leader-restart` 的 sessionId 竞态、`28-reference-cards` 的 `NODE_OFFLINE`、`m7-03` CoS 停/启超时与 10s 工具输出确认超时；5-shard 运行还暴露了工作指示器在 SSE 重连期间被迟到的 `GET /agents` 快照重新点亮（已用 `events.ts` 重连后清理修复并加 Web 单测）。修复后 4-shard 连续全绿（5/6 shard 因机器负载会饱和，不采用）。
- **已解决历史失败**：`06-tool-tmp-output` 与 `08-autogit` 在 2026-12-25 的 4-shard 运行中均通过；`22-leader-restart` 单跑与 shard 中多次通过。旧的「基线 40 tests / 06/08 已知失败」记录已过时，不再适用。

## 5. 限制与后续

- 共享 Spec 仍共享该 shard 的单个 Hub 与 Vite 套件状态；任何进一步开启 shard 内 `fullyParallel` 的改动必须先消除这些共享状态。不同 shard 之间通过独立 Hub/Vite/数据目录隔离。
- 4 shard 是 12 核 Mac（含其它任务共享机器）的默认折中：5/6 shard 会放大 Node↔Hub RPC 的 10s 确认超时，导致重试、变慢或偶发失败；机器空载时也不是越多 shard 越快。
- 进程组清理和遗留身份核对依赖 POSIX（本任务实测 macOS；Linux 使用相同 POSIX `ps`/信号参数但未单独实测）；Windows 仅提供 `taskkill /T` 回退。`run-shards.mjs` 自身被 SIGKILL 时，下一次同端口启动能清理 Hub/隔离实例，但 Vite 可能残留并占用推导的 Web 端口；此时清理残留 Vite 或换 `E2E_PORT_BASE`/显式 `E2E_WEB_PORT`。
- 自动推导的 Vite 端口可能与机器上其它非 E2E 服务冲突；冲突时快速失败并需显式设置空闲端口。
- 临时目录清理失败会显式报错并保留注册表/状态以便重试，不会静默丢弃；但若机器重启后 `TMPDIR` 变化或状态文件被手工删除，遗留临时目录需人工确认后清理。
