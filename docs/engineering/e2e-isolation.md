# E2E 浏览器测试隔离（E1）

2026-12-18 · 基线 `a053594` · 对应 [持续迭代整改计划](improvement-plan.md) 的 E1。

> **2026-12-18 复核注记（E1 已合入 main `c9c4a9f`，APPROVE WITH FOLLOW-UPS）**：独立复核确认 01/09/11 隔离、并发、失败与 SIGKILL 清理主路径；同时发现需后续加固的边界：`global-teardown`/退出信号路径仍用 `verifyOwnership:false`（stale PID 复用可能误杀无关进程；正常失败/SIGKILL 路径安全）、binary/port 预校验失败可能泄漏 caller temp dir、cleanup 自身失败/runner 退出时“留给下次重试”并不总成立、09 仍会把隔离 hub 的 secretary token 写入 shared state、未改的 `m7-03` 仍直接 `startIsolatedHub` 并吞清理错误，以及 derived/explicit 端口可能与 4517 重合。以上不阻塞基线，但依赖严格隔离/CI 前应修复；详见 [self-bootstrap-case.md §7](self-bootstrap-case.md)。

本文说明浏览器 E2E 的隔离边界、清理规则、运行方式和已知失败；不改变产品行为，也不修复其他任务负责的 Spec。

## 1. 范围与不变量

- `01-setup-onboarding`、`09-restart`、`11-migration-upgrade` 三份 Spec 的首次设置、重启、旧数据拒绝不再依赖共享套件 Hub 的状态或进程。每个测试拥有自己的 Hub 进程树、临时数据目录、本地 Node 数据目录、工作区和临时端口。
- 其余 Spec 仍运行在 `global-setup.mjs` 启动的唯一共享 Hub 上，保持默认单 Worker 串行。**在其余共享状态消除之前，`fullyParallel` 保持 `false`、`workers` 保持 `1`，不得全局开启。**
- 所有数据目录均为 `os.tmpdir()` 下的 `ag-e2e-*` 临时目录。测试不读写 `~/.agent-groups`、`.dev/data` 或仓库 `./data`；`startIsolatedHub` 在启动前拒绝不在临时目录下的 `dataDir`。
- 测试失败、启动失败和 teardown 失败都不得被静默吞掉：清理失败会抛出并让测试/套件失败；残留记录留给下一次同端口的 global setup/teardown 重试。
- 令牌只存在于忽略提交的 `.tmp/hub-<port>.json` / Hub 状态中；隔离实例注册表不含令牌，错误信息会脱敏 `token=` 与 `Authorization: Bearer ...`。

## 2. 隔离模型

| 对象 | 共享串行路径（其余 Spec） | 隔离路径（01/09/11） |
|---|---|---|
| Hub 数据目录 | `global-setup` 新建 `ag-e2e-*` | 每个测试 `startIsolatedHub()` 新建 `ag-e2e-isolated-*`；09 重启复用同一目录；11 的旧数据目录由 `v1-database.mjs` 生成 `ag-e2e-legacy-*`，新目录走 `startIsolatedHub()` 的 `ag-e2e-isolated-*` |
| Node 数据目录 | `<dataDir>-node` | 同样为 `<dataDir>-node`；因 `dataDir` 独立而独立 |
| 工作区 | `<dataDir>/workspace` | 同样位于实例自己的 `dataDir` 内 |
| 端口 | `E2E_HUB_PORT`（默认 45995；`make e2e` 为 45990） | `freePort()` 分配的空闲端口；09 重启复用同一端口；拒绝 `make dev` 的 4517 |
| 进程 | `global-setup` 启动，`global-teardown` 停止 | Playwright `isolatedHubs` fixture 启动并跟踪，测试结束/失败自动停止；09/11 成功路径还显式 `stop()` 并断言清理 |
| 状态文件 | `.tmp/hub-<hubPort>.json` | `.tmp/isolated-<hubPort>.json` 注册表（仅本套件端口，记录 pid/port/dataDir，无令牌） |

### 2.1 进程树与清理

- POSIX 下 Hub 以 `detached: true` 启动，成为独立进程组组长；它自动拉起的本地 Node（以及 `caffeinate` 等辅助进程）继承该进程组。停止时先向 `-pid` 发 `SIGTERM`，等待最多 5s（Hub 自身还有 10s 的优雅关闭预算），再 `SIGKILL` 并等待进程组退出；若仍存活则抛错。`stop()` 幂等。
- 只有同时满足以下条件的目录才会被删除：路径解析后直接位于 `os.tmpdir()` 下、basename 以 `ag-e2e-` 开头；Node 数据目录必须恰好是 `<dataDir>-node`。因此生产目录、开发目录、仓库 `./data` 及任意其它路径不会进入删除逻辑。
- `startIsolatedHub` 启动失败时（例如二进制缺失/损坏数据库/端口不可用），在 `catch` 中终止已启动的整棵进程树、移除本次临时目录并注销注册表记录，然后抛出去敏后的错误。
- `isolatedHubs` fixture 跟踪测试内所有实例；测试断言失败或抛错时 Playwright 仍会执行 fixture teardown 并逐个 `stop()`；清理失败会追加到测试错误中。
- 遗留清理：共享 Hub 的状态文件与隔离注册表按 `E2E_HUB_PORT` 分文件。下一次同端口 global setup 启动前，会先停止并清理上次崩溃残留的共享 Hub 和隔离实例；global teardown 也会兜底清扫隔离注册表。POSIX 下在发信号前用 `ps` 核对进程组/命令确实引用该实例的临时数据目录，避免 PID 复用误杀无关进程；身份不匹配时只清理临时目录，不发信号。
- `global-setup` 另注册 `process.once('exit')` 同步兜底（SIGTERM/SIGKILL 进程组 + 移除临时目录），用于未执行 teardown 的异常退出；SIGKILL 击穿所有处理器时由下一次 setup 的遗留清理兜底（前提是状态/注册表文件已落盘）。
- Windows 回退为 `taskkill /PID <pid> /T [/F]`（无进程组与 `ps` 身份核对）；本仓库 E2E 的实测平台为 macOS/POSIX，Windows 路径未经实测。

### 2.2 端口与配置

- 端口解析逻辑在运行时位于 `fixtures/harness-config.mjs`，并在 `playwright.config.ts` 内联一份等价校验（配置由 Playwright 以 CommonJS 方式加载；若配置导入 ESM helper，Node 会把该 helper 缓存为 CJS，随后 Spec 的 ESM 命名导入会失败）。两处需同步修改。
- `E2E_HUB_PORT` 默认 45995，`make e2e` 固定 45990；显式拒绝 4517（`make dev`）。`E2E_WEB_PORT` 未设置时按 `5273 + (hubPort - 45995)` 推导，因此只设置不同 `E2E_HUB_PORT` 的两个并发运行也会得到不同 Vite 端口（45990→5268、45991→5269、45992→5270…）。若推导结果越界、等于 Hub 端口或已被占用，进程会快速失败；此时显式设置 `E2E_WEB_PORT` 或换端口。
- Playwright `outputDir` 为 `test/e2e/test-results/<hubPort>-<webPort>`；日志在 `.tmp/hub-<hubPort>.log`，均被 `.gitignore` 忽略。
- Vite 使用 `reuseExistingServer: false`；两个并发运行各自启动/停止自己的 Vite，不共享已有开发服务器。

### 2.3 确定性 fixture

- `fixtures/isolated-hub.mjs`：基于 `@playwright/test` 扩展的 `test`/`expect`，提供 `isolatedHubs.start(options)`；所有实例在测试结束后必停。
- `fixtures/v1-database.mjs`：旧格式（`user_version=1` 或 `12`）数据目录夹具，用真实 `sqlite3` CLI 建小库；`11-migration-upgrade.spec.mjs` 断言新版拒绝启动、退出码非零、全目录 sha256+mtime+size 不变，再用新目录验证首次设置页面。
- `fixtures/isolation-assertions.mjs`：`assertIsolatedHub`（临时目录、`-node` 兄弟目录、端口、真实进程、与共享 Hub 的 PID/端口/数据目录互异）、`assertDistinctHubs`、`expectHubStopped`（PID/进程组/进程树/数据目录均清理，`keepData` 时保留数据与 Node 目录）、`readSharedHubState`。
- `fixtures/harness-lifecycle.mjs` / `harness-registry.mjs`：进程树、临时目录守卫、注册表与遗留清理实现。

## 3. 运行方式

单个 Spec（共享套件 Hub 仍会由 global setup 启动，但该 Spec 不读写其状态）：

```bash
cd test/e2e
E2E_HUB_PORT=45990 npx playwright test tests/01-setup-onboarding.spec.mjs
E2E_HUB_PORT=45990 npx playwright test tests/09-restart.spec.mjs
E2E_HUB_PORT=45990 npx playwright test tests/11-migration-upgrade.spec.mjs
```

完整串行套件：

```bash
make e2e   # make build 后执行 E2E_HUB_PORT=45990 npx playwright test
```

两个独立 Spec 在不同端口并发（只需给不同 `E2E_HUB_PORT`；Web 端口自动推导为 5269/5270）：

```bash
cd test/e2e
E2E_HUB_PORT=45991 npx playwright test tests/01-setup-onboarding.spec.mjs > /tmp/e1-01.log 2>&1 &
E2E_HUB_PORT=45992 npx playwright test tests/09-restart.spec.mjs > /tmp/e1-09.log 2>&1 &
wait
```

若所在机器 5269/5270 已被其他服务占用，追加 `E2E_WEB_PORT=<free>`（两个进程必须各不相同）。

## 4. 验证记录（2026-12-18，基线 `a053594`）

- **01 单跑**：`E2E_HUB_PORT=45990 npx playwright test tests/01-setup-onboarding.spec.mjs` → **4 passed (15.6s)**（含新增的两个隔离用例）。
- **09 单跑**：`E2E_HUB_PORT=45990 npx playwright test tests/09-restart.spec.mjs` → **1 passed (8.7s)**。
- **11 单跑**：`E2E_HUB_PORT=45990 npx playwright test tests/11-migration-upgrade.spec.mjs` → **1 passed (969ms)**。
- **并发**：45991 上跑 01、45992 上跑 09 → **01 4 passed (17.9s)，09 1 passed (10.8s)**，两个进程退出码均为 0。运行中从 `.tmp/isolated-45991.json` / `.tmp/isolated-45992.json` 观察到的隔离实例：
  - 45991：PID 47708@61975 `ag-e2e-isolated-J5oNGv`；PID 48762@62156 `…-QWskSc`；PID 48997@62175 `…-LxNM6f`；PID 49064@62180 `…-7YxTw5`（另有共享 Hub 47542@45991 `ag-e2e-nWAYu8`）。
  - 45992：启动 PID 47709、重启后 PID 48261，均在端口 61976 上使用同一 `ag-e2e-isolated-JGDwbn`（另有共享 Hub 47541@45992 `ag-e2e-UAMcx3`）。
  - Vite 分别监听 5269/5270；所有 PID、端口、数据目录互异；结束后本 worktree 无 `ag-e2e-*` 进程/目录残留，`.tmp` 只剩忽略的 Hub 日志。
- **失败清理（临时探针，未提交）**：临时 Spec 启动 isolated Hub（PID 53842、端口 62721、`ag-e2e-isolated-paSS4K`）后主动抛错；Playwright 退出码 1，fixture teardown 后 `pidAlive=false`、`groupAlive=false`、`owned=false`、`procs=0`，data/node/workspace 目录、隔离注册表与共享状态文件均不存在。
- **启动失败清理**：`01` 中“corrupt hub.db”测试（约 0.26s）验证 `startIsolatedHub` 抛错后临时目录与进程全部清理，且不留下 `ag-e2e-*` 进程。
- **遗留清理（模拟崩溃）**：临时 Node 脚本通过 `startIsolatedHub()` 启动实例（PID 61761、端口 63785、`ag-e2e-isolated-ajeUej`）后以 SIGKILL 终止自身；崩溃后实例仍在运行、目录与注册表均残留且身份匹配。随后在同一 `E2E_HUB_PORT=45998` 运行 `03-approval.spec.mjs`：global setup 先清扫遗留（运行后 `pidAlive=false`、`groupAlive=false`、`owned=false`、`procs=0`，data/node/workspace 目录与 `isolated-45998.json` 均不存在），再正常启动共享 Hub，**1 passed (5.0s)**，结束无本 worktree 进程残留。
- **完整 `make e2e`**（本地 16:00）：`make build` 后执行 `E2E_HUB_PORT=45990 npx playwright test` → **40 tests / 25 files，39 passed / 1 failed（1.6m）**，`make` 因该失败返回非零。唯一失败为既有的 `06-tool-tmp-output.spec.mjs`（旧契约：`read.file` 期望 `output.txt`，实际 `undefined`，见下）；`08-autogit.spec.mjs` 本次通过（5.7s），其已知 SQLite 517 偶发问题未复现。结束后无本 worktree 的 `ag-e2e-*` 进程或临时目录残留，`.tmp` 仅有被忽略的日志。

### 已知无关失败（基线 `a053594` 已存在，本次未修改 06/08）

- `06-tool-tmp-output.spec.mjs`：旧契约（测试仍期待 `read.file === 'output.txt'`、`tmpDir` 位于 `<dataDir>/tmp` 下等旧行为），在基线与本分支均失败；`make e2e` 因此不是全绿。
- `08-autogit.spec.mjs`：已知 SQLite `database is locked (517)` 偶发竞态，归属其他任务调查。它不保证每次失败，本分支这次运行通过（5.7s）；不把它计入稳定的绿色通过，也不在 E1 修复或放宽。

## 5. 限制与后续

- 其余 Spec 仍共享单个 Hub 与 Vite 套件状态；任何进一步开启 `fullyParallel` 的改动必须先消除这些共享状态。
- 进程组清理和遗留身份核对依赖 POSIX（本任务实测 macOS；Linux 使用相同 POSIX `ps`/信号参数但未单独实测）；Windows 仅提供 `taskkill /T` 回退。SIGKILL 击穿整个测试进程时，只能依赖下一次同端口启动/teardown 清扫，且要求状态已落盘、`ps` 可核对身份。
- Vite dev server 由 Playwright `webServer` 管理，不在本任务的 registry 内。整个 runner 被 SIGKILL 时 Vite 可能残留并占用推导的 Web 端口，下一次运行会快速失败；此时清理残留 Vite 或显式设置空闲的 `E2E_WEB_PORT`。
- 自动推导的 Vite 端口可能与机器上其它非 E2E 服务冲突；冲突时快速失败并需显式 `E2E_WEB_PORT`。
- 临时目录清理失败会显式报错并保留注册表/状态以便重试，不会静默丢弃；但若机器重启后 `TMPDIR` 变化或状态文件被手工删除，遗留临时目录需人工确认后清理。
- 本任务不修复 `06-tool-tmp-output` / `08-autogit`（另有人负责），不改生产数据、`Makefile`、CI 工作流或其它 Spec。
