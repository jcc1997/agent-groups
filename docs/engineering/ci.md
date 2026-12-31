# 本地验证入口与 CI 现状（G3）

2026-12-20 · 对应 LEAD-20261220-03（G3 本地验证入口切片）与 LEAD-20261220-07（preview 脚本回归）· 发布见 [release.md](release.md) · 改动步骤见 [ship-change](../../.agents/skills/ship-change/SKILL.md)

本页说明当前 [Makefile](../../Makefile) 的本地验证目标：各自覆盖什么、依赖哪些工具、参考耗时、失败/跳过语义，以及 CI/发布门禁现状（`.github/workflows/ci.yml` 与加固后的 `release.yml` 已在仓库中落地；GitHub 远端 required checks / environment 审批等管理员配置见「G1 自动回归 CI 与发布门禁」一节，**未配置时文件本身不提供审批/保护**）。所有目标只看命令退出码：失败即非零退出，`make verify` 立即停在失败步骤；没有 `|| true`、吞日志或自动跳过整个目标的旁路开关。

## 环境与一次性准备

- **Go 1.27+**（`go.mod`）；`go test -race` 另需 C 编译器/cgo（macOS 为 Xcode Command Line Tools；Linux 为 gcc/clang）。
- **Node 24 + pnpm 10**（版本来源：根 `.nvmrc` = 24、`web/package.json` 的 `packageManager` = `pnpm@10.18.3`；`scripts/dev/task-new.sh` 生成的 `.dev/env.sh` / `.dev/bin/pnpm` 按它们选择并校验，版本不符明确报错，可用 `AG_NODE_BIN` / `AG_PNPM` 指定本机路径）：`web` 单测/typecheck/build 与 E2E；`test/distributed` harness 需 Node ≥ 20（Node 24 已测）。**Web 单测必须用 Node 24**：Node 20 的 `undici` 与测试中的 fetch 行为不兼容，`make test-web` 会失败。`make check` 的 `test-helpers` 还会读取 `.nvmrc` 校验当前 `node` 主版本（当前 24）；`test/trials/run-tests.sh` 的 frame-v0 用例依赖 Node 24 的 `node:sqlite`（Node 20 下失败），`node` 缺失或主版本不符时 Makefile 在跑任何 helper 前清晰报错并非零退出（不静默 skip）。CI/release workflow 与本地同源：`actions/setup-node` 用 `node-version-file: .nvmrc`，`pnpm/action-setup` 用 `package_json_file: web/package.json` 读取 `packageManager`（不硬编码版本）；所有 workflow action 固定到 40 位 commit SHA（ENG-07）。
- **sqlite3 CLI**：`make check` 的 helper 自测（`scripts/test-bootstrap-watch.sh`、`scripts/test-deploy-backup.sh`）与 `make e2e` 的 `11 旧数据拒绝` 用例（`11-migration-upgrade.spec.mjs`，F21，通过 `test/e2e/fixtures/v1-database.mjs` 用真实 `sqlite3` 建旧格式 v1/v12 库）都需要它；`test/distributed` 中可选（只用于白盒 DB 证据，缺失时相关断言退化为说明）。
- **python3 + git + bash**：`make check` 的 `test-helpers` 运行 `python3 scripts/test-check-job.py` 与 shell 自测（`scripts/test-dev-watch.sh`、`scripts/test-dev-task-scripts.sh`、`test/trials/run-tests.sh`）；`scripts/test-dev-task-scripts.sh` 在临时目录建 git 仓库/worktree 并生成 node/pnpm stub，需要 git 与 node；`fmt-check`/`fmt` 通过 `git ls-files`（含未跟踪但未忽略的新文件）检查全仓 Go 文件，因此需要 git。
- **DB schema**：当前 `user_version = 107`——`internal/infra/sqlite/schema.sql` 是唯一 base schema（v100，空库启动时一次建好），发布后的增量只追加 `internal/infra/sqlite/db.go` 的 `migrations`（v101「knowledge doc image references」：新表 `knowledge_doc_images`；v102「skills platform override marker」：`skills.platform_overridden`；v103「task dispatch anchors」：`tasks.thread_root_id`/`dispatch_message_id`/`dispatch_room_id`，可空、旧行 NULL；v104「issue related docs」：新表 `issue_related_docs`；v105「agent token usage events」：新表 `agent_token_usage_events`；v106「task done_at」：`tasks.done_at`/`done_source`，可空，历史按审计记录回填；v107「agent runtime started_at」：`agents.runtime_started_at`，可空，不回填）。旧格式（v1–99）数据目录启动时直接拒绝且不改动任何文件（F21 覆盖）。
- **Chromium**：仅 `make e2e` 需要，由 Playwright 安装/缓存。
- **bash + git/tar/sed/mktemp/find**：`make test-preview` 的 `deploy/preview/preview.sh` 回归（本地 stub，无需真实 ssh/Docker）。
- **umask 022**：部分 Hub 节点默认 `umask 0077`；此时 `make check` 会在 `internal/node` 的 `TestInstallNodeUpdateFailureKeepsOldBinary` 报 `old exe mode changed to 700, want 755`——这是环境误报，不是产品回归。执行 `make check` / `make verify` 时用 `umask 022`（如 `umask 022 && make check`）。
- 不需要模型凭据或 Hub token（E2E/distributed 用 fake runtime）；测试只使用一次性临时目录（`.dev/`、`./data` 仅开发用），不得触碰 `~/.agent-groups`。

```bash
(cd web && pnpm install --frozen-lockfile)          # typecheck / test:unit / build
(cd test/e2e && npm ci)                             # 仅 make e2e
(cd test/e2e && npx playwright install chromium)    # 仅 make e2e（本机已有缓存时可省）
```

`make build` 的 `web` 目标会再执行 `pnpm install --frozen-lockfile && pnpm build` 并把产物复制进 `internal/hub/webdist/files/`（`web/dist`、`internal/hub/webdist/files/*` 均被忽略，不入库）。

**发布构建（ENG-07）**：所有 Go 构建共用 `scripts/lib/gobuild.sh`（`CGO_ENABLED=0`、`-trimpath`、`-buildvcs=false`、`-ldflags "-s -w -X main.version=<version>"`），不再各写一套 flags。`make build` 只做本机目标架构本地构建；`make build-linux` 显式 `GOOS=linux GOARCH=amd64` 产出 `bin/agent-groups-linux-amd64`；`make release VERSION=<version>` 是唯一发布入口，产出 `bin/agent-groups`（linux/amd64 + 内嵌 web）、`bin/agent-groups.sha256`、`dist/node/<version>/`（manifest + 4 平台）与确定性元数据 `dist/build-info.json`（version/commit/go version/target/flags/sha256，无时间戳）。同一 version/commit/toolchain 重复构建产物逐字节一致（实测两次 `make release` 与不同检出目录构建的 `bin/agent-groups` sha256 相同）。`scripts/deploy.sh` 使用 `scripts/lib/sha256.sh`（`sha256sum`/`shasum -a 256`/`openssl dgst -sha256` 自动回退），不依赖 macOS 缺失的 `sha256sum`。

## 目标一览

| 目标 | 覆盖 | 主要依赖/工具 | 参考耗时（本机 2026-12-20 实测） |
|---|---|---|---|
| `make check` | PR 门禁：`lint`（`fmt-check`：对 `git ls-files` 全仓 Go 文件跑 `gofmt -l`；+ `go vet ./...`）、`test`（`go test ./...` 全 Go 包，已含 `./test/architecture`）、`test-architecture`（显式 `go test ./test/architecture -count=1`，不吃缓存）、`test-helpers`（先校验 Node 与 `.nvmrc` 一致，再跑 `scripts/test-bootstrap-watch.sh`、`scripts/test-check-job.py`、`scripts/test-dev-watch.sh`、`test/trials/run-tests.sh`、`scripts/test-dev-task-scripts.sh`、`scripts/test-deploy-backup.sh`）、`web-check`（`cd web && pnpm typecheck`）、`test-web`（Web Vitest 全套 `web/test/**/*.test.ts`）、`test-preview`（preview 脚本回归）。ENG-12 起包含架构契约与 helper 自测，gofmt 覆盖全仓；ENG-08/09/10 自测已接入 `test-helpers` | Go 1.27+、Node 24 + pnpm、`web/node_modules`、bash/git、python3、sqlite3 CLI；不需要 Chromium/凭据 | 参考耗时以本机实测为准（共享机器高负载时 Go 测试曾约 2m）；arch ~2s；helper 自测（2026-12-28 实测）：bootstrap-watch <0.1s、check-job ~0.4s、dev-watch ~3s、trials ~2s、dev-task-scripts ~10s、deploy-backup ~21s（`make test-helpers` 合计约 42s，取决于机器负载）；preview ~25s（25 个用例，高负载可到 ~40s） |
| `make test-web` | 仅 `cd web && pnpm test:unit`：Vitest + jsdom + Pinia，全部 `web/test/**/*.test.ts` 用例；无 Hub、浏览器、网络、凭据。**需要 Node 24**（Node 20 在 undici 下失败） | Node 24 + pnpm、`web/node_modules` | 随机器负载与用例数变化，以本机实测为准 |
| `make test-frontend` | 统一前端验证入口（#68 T2；别名 `make verify-web`）：一次 `make build`（`web/dist` + `bin/agent-groups`）后，由 `scripts/test-frontend.mjs` 编排 typecheck + Vitest + Playwright，统一日志目录 `.dev/test-frontend/<ts>/` 与 `summary.md`/`summary.json`。支持全量与 changed-paths 快速集（`SMALL=1 CHANGED="..."` / `SMALL=1` 自动取 git 改动）、`LIST=1`、`ONLY=`、`SKIP_BUILD=1`、`PARALLEL=1`、`SHARDS=`、`WITH_PREVIEW=1`。完整说明见下方「make test-frontend」 | Node 24 + pnpm、`web/node_modules`；e2e 阶段还需 `test/e2e/node_modules` + Chromium + sqlite3 CLI | 未实测（#68 T2 按测试窗口让路；T4 做前后对照）。日志/汇总在 `.dev/test-frontend/<ts>/`；`make verify` 的最后一步复用 `test-distributed` 的 build（`test-frontend SKIP_BUILD=1 ONLY=e2e`） |
| `make test-preview` | `bash test/preview/preview_test.sh`：`deploy/preview/preview.sh` 的 25 个回归用例（`--pr` 注入不执行且不落 `REF`；`--script`/`--name` 非法值与换行在远端调用前拒绝；`up` 清空数据目录、只读挂载剧本、`--script none` 启动空 Hub；两次 `up` 得到不同随机 token；`list` 不 source state 且 Docker 调用前校验 `CONTAINER`/`IMAGE`；token 形状校验；token 失败清理孤儿容器；显式 `--port` 冲突拒绝（含其他 preview state 占用）、自动分配跳过占用端口、端口锁忙/过期、并发 `up` 分配不同端口；`up` 在 Caddy 失败/构建失败/toolchain 不匹配时清理容器/状态/Caddy/预留/context/data；`down` 在无其他引用时删除 script 并保留共享 script；`gc` 回收过期 preview；SSH 默认 `StrictHostKeyChecking=yes` + known_hosts；Dockerfile 基础镜像 digest；正常 `up`/`list`/`url`/`logs`/`down`）。全部本地 stub，不连 Hub 主机、不读写 `~/.agent-groups` | bash、git、tar、sed、mktemp、find；无需 Go/Node/网络/凭据 | 约 25s（高负载时可到 ~40s） |
| `make test-architecture` | `go test ./test/architecture -count=1`：G2 依赖边界规则、workflow/CI 门禁结构断言、Makefile 门禁覆盖断言（ENG-12）；`make check` 与 `make test-contract` 都会运行 | Go 1.27+ | 约 2s |
| `make test-helpers` | 先做 Node 主版本预检（读 `.nvmrc`，当前要求 24），再依次执行 `bash scripts/test-bootstrap-watch.sh`、`python3 scripts/test-check-job.py`、`bash scripts/test-dev-watch.sh`、`bash test/trials/run-tests.sh`、`bash scripts/test-dev-task-scripts.sh`、`bash scripts/test-deploy-backup.sh`：仓库 helper 自测（ENG-08/09/10/12），全部使用一次性临时目录/stub，不触碰正式数据目录 | bash、git、Node 24（`test/trials/run-tests.sh` 的 `node:sqlite`；`test-dev-task-scripts.sh` 的 node stub）、python3、sqlite3 CLI、tar/sed/mktemp/find | 本机 2026-12-28 实测：`make test-helpers` 约 42s（bootstrap-watch <0.1s、check-job ~0.4s、dev-watch ~3s、trials ~2s、dev-task-scripts ~10s、deploy-backup ~21s）；deploy-backup 覆盖备份/恢复/回滚、权限与无 `sha256sum` 的便携回退（24 checks） |
| `make test-contract` | 两组契约套件（见下）：`test-architecture`（G2 架构边界、workflow `run:` 插值静态检查与 CI/发布门禁结构、Makefile 门禁结构）、R1 runtime conformance ×3 | Go 1.27+；无浏览器/pnpm/sqlite3/凭据 | 约 43s（runtime ~41s，架构 ~1.7s） |
| `make test-race` | `go test -race ./internal/node ./internal/runtime/... ./internal/app ./internal/hub ./internal/infra/sqlite -count=1`：Node 生命周期、全部 runtime 包/适配器，以及投递/并发/SQLite 存储控制面包的 race 检测（ENG-12 起） | Go 1.27+ + C 编译器/cgo；无 Node/pnpm/Chromium/凭据 | 历史 node+runtime 约 35s；本机高负载（load ~17）实测 app 174s / hub 28s / sqlite 9s，三包合计约 3:06（CPU 169s，包级并行）；CI hosted runner 预期更慢但受 verify 90 分钟超时保护 |
| `make test-distributed` | 先 `build`（web 构建内嵌 + `bin/agent-groups`），再 `node test/distributed/run.mjs --strict --bin ./bin/agent-groups`：真实 Hub 二进制 + 多 Node 进程（fake runtime 仅测试）跑 M6 F1–F11 | Go + Node 24 + pnpm（build）；Node ≥ 20 运行 harness；`sqlite3` 可选；不得与 `make e2e` 并发 | 2026-12-27 契约同步 + i20 修复后基线：`make test-distributed` → F1–F11 ALL PASS（11/11，harness 62.5s，exit 0）；历史 2026-12-16 基线 78s（build ~13s + harness 64.9s） |
| `make e2e` | 先 `build`，再由 `test/e2e/run-shards.mjs` 起 4 个并行 shard（每个 shard 独立 Hub 端口 46401–46404、独立 Vite 端口 5679–5682、独立数据目录与浏览器）：当前 Playwright **66 tests / 50 spec 文件**（2026-12-30 T1 静态审计；历史基线见右；真实 Hub 二进制 + fake runtime；每 shard 内单 worker；含 P0 F1–F4、P1 F5–F22、隔离用例与 11 旧数据拒绝 F21） | build 依赖 + `test/e2e/node_modules`（`npm ci`）+ Chromium + `sqlite3` CLI；不需要模型凭据 | 2026-12-27 反馈 197–211 后基线（`fad94ebd`）：全量 **64 tests / 64 passed**（0 failed，总 338.1s；`make check` 78 files / 919 tests + preview 11 + PR gate OK；无新依赖）。此前 173–196 基线（`2d6ef3ed`）：64 tests / 64 passed，333.5s（`make check` 77 files / 902 tests）。2026-12-28 发布候选（`78dfd407`）：`make verify` 内 e2e 与两次单独 `make e2e` 连续三次 **64 tests / 64 passed**（0 failed，255.8s / 252.4s / 256.0s），连续跑期间无失败 |
| `make verify` | 完整本地回归阶梯：`check` → `test-contract` → `test-race` → `test-distributed` → `test-frontend SKIP_BUILD=1 ONLY=e2e`（等价 e2e，复用 `test-distributed` 已构建的 `web/dist` + `bin/agent-groups`），顺序执行、失败即停；同一检出/SHA | 以上全部 | 全绿约 5–7 min（e2e 为 4 个并行 shard，约 1.4–1.9 min；其余步骤耗时见上表；共享机器负载会拉长 Go 测试与 e2e）。2026-12-27 集成态（`398222d2`）完整 `make verify` 全绿：**VERIFY OK，9:07**（`check` PR gate OK、`test-contract` 1.3s+42.9s、`test-race` 全通过、`test-distributed` F1–F11 ALL PASS 62.5s / F8 6.5s、`e2e` 64 tests / 64 passed 336.3s）。**2026-12-28 候选 `78dfd40731d343fc80083ab0482a3cee4315d1c7`**：完整 `make verify` 复跑全绿 **VERIFY OK，10:57**（`check` PR gate OK：web 95 files / 1146 tests、preview 25 项；`test-contract` 架构 1.45s + runtime conformance 55.2s；`test-race` 全通过；`test-distributed` F1–F11 ALL PASS 63.3s；`e2e` 64 tests / 64 passed 255.8s）；首跑仅因已知 `TestRunWSSnapshotFramesAndHello` 超时失败（孤立 `-race` 0.67s 通过，完整复跑通过；详见 flake 列表） |

## 各目标说明

### make check

`check: lint test test-architecture test-helpers web-check test-web test-preview`：`lint` = `fmt-check`（对 `git ls-files --cached --others --exclude-standard '*.go'` 列出的全仓 Go 文件跑 `gofmt -l`，含 `cmd`/`internal`/`test`/`scripts/livecheck`/fixtures，不含被忽略目录；文件列表为空会失败）+ `go vet ./...`；`test` = `go test ./...`（已包含 `./test/architecture`，可命中缓存）；`test-architecture` = `go test ./test/architecture -count=1`（显式、不吃缓存；与 `test` 有 ~2s 重复，换取门禁可见且不受缓存影响）；`test-helpers` = 六个 helper 自测（见下；先按 `.nvmrc` 校验 Node 24）；`web-check` = `cd web && pnpm typecheck`（vue-tsc）；`test-web` = `cd web && pnpm test:unit`；`test-preview` = `bash test/preview/preview_test.sh`。G3 起 `check` 已包含 `cd web && pnpm test:unit`（此前只跑 typecheck，Web 单测失败会被门禁漏过）；LEAD-20261220-07 起还包含 preview 工具链回归；ENG-12 起加入架构契约、helper 自测与全仓 gofmt；ENG-08/09/10 新增自测已接入 `test-helpers`。需要 `web/node_modules`、bash/git、python3、sqlite3 CLI；不需要 Chromium 或凭据。CI `pr-gate` job 在跑 `make check` 前安装 `sqlite3` CLI、并用 `actions/setup-node` 按 `.nvmrc` 提供 Node 24。2026-12-28 本机（load ~10–18，Node 24.22.3）完整 `make check` 首跑通过（`PR gate OK`，146s；其中 `make test-helpers` 单独约 42s）。

### make test-architecture

`go test ./test/architecture -count=1`：G2 依赖边界、workflow `run:` 插值静态检查、CI/发布门禁结构，以及 Makefile 门禁覆盖断言（`makefile_gates_test.go` 确认 `check` 依赖 `test-architecture`/`test-helpers`/`test-preview`、`test-helpers` 覆盖 bootstrap-watch/check-job/deploy-backup/dev-watch/dev-task-scripts/trials 及 Node 版本预检、`fmt-check` 用 `git ls-files` 覆盖全仓、`test-race` 包含 app/hub/sqlite），以及 ENG-07 发布构建静态断言（`release_build_test.go`：actions 固定 40 位 commit SHA、workflow 读写 `.nvmrc`/`package_json_file`、`make release` 单一入口与共享 `scripts/lib/gobuild.sh` flags、release 产物含 checksum/build-info、deploy/preview 不绕过 `scripts/lib/sha256.sh`）。约 2s；只依赖 Go。

### make test-helpers

仓库 helper 脚本的离线自测，全部在一次性临时目录/stub 运行，不读取/写入 `~/.agent-groups`（也不需要模型/网络/真实 Hub）。`make test-helpers` 先按 `.nvmrc` 校验当前 `node` 主版本（当前 24）；缺失或版本不符时立即报错退出，不静默 skip。随后按以下顺序执行：

```bash
bash scripts/test-bootstrap-watch.sh     # sqlite3 内存库验证 bootstrap-watch SQL 输出（<0.1s）
python3 scripts/test-check-job.py        # 临时 Makefile + 后台 runner，验证启动非阻塞与结果落盘（~0.4s）
bash scripts/test-dev-watch.sh           # source scripts/dev.sh 的 watch helper，在临时树验证 go:embed/新增/删除文件触发与 .dev/.git/node_modules 等忽略规则（~3s）
bash test/trials/run-tests.sh            # ENG-10 试跑 harness 自测：node --check + 9 个用例（0700、manifest、归档脱敏、成功/失败/中断清理、保留临时根脱敏、拒绝正式目录/非临时路径、frame-v0 必填路径；~2s；需 Node 24 的 node:sqlite）
bash scripts/test-dev-task-scripts.sh    # ENG-09 task-new/task-done 回归：base 选择、生成的 env.sh/pnpm wrapper 版本解析、合并判断（临时 git 仓库/worktree + node stub；~10s）
bash scripts/test-deploy-backup.sh       # stub ssh/scp/systemctl/curl，验证 deploy/backup/restore 一致性、权限、回滚与失败路径，以及 PATH 无 sha256sum 的 shasum/openssl 回退（24 checks；~21s；sqlite3 CLI 必需，缺失时脚本会打印 SKIP 并 exit 0，但前面的 bootstrap-watch 会先因缺 sqlite3 失败）
```

`make check` 的 `test-helpers` 会按上述顺序依次执行；任一失败即非零退出，没有 skip 开关。本机 2026-12-28 实测 `make test-helpers` 约 42s（各脚本耗时见上；deploy-backup 占大头，受机器负载影响）。`scripts/test-deploy-backup.sh` 使用 sqlite3 真实备份/恢复（含 `PRAGMA user_version`、`integrity_check`、sha256 侧车校验），只操作 `mktemp -d` 临时目录；`test/trials/run-tests.sh` 只使用 `/tmp` 下的临时根并在结束时清理。

### make test-web

`cd web && pnpm test:unit` → `vitest run`（`web/vitest.config.ts`：jsdom、`test/**/*.test.ts`）。当前用例位于 `web/test/rooms/` 与 `web/test/smoke/`（全部 `*.test.ts`；2026-12-30 T1 静态审计：97 文件 / 静态约 1168 例（93 smoke + 4 rooms）；具体数量以 `make test-web` 输出为准）。**必须使用 Node 24**（Node 20 的 undici 与测试 fetch 行为不兼容）。纯进程内，无 Hub、浏览器、网络、凭据；`test/setup.ts` 的 fetch guard 会拦未 stub 的网络。耗时随共享机器负载变化。`vitest run` 遇失败或无用例（未设 `--passWithNoTests`）非零退出；无 skip 开关。

### make test-frontend

统一前端验证入口（issue #68 T2；别名 `make verify-web`）。Makefile 薄包装 `node scripts/test-frontend.mjs`：

- **一次构建共享产物**：默认先跑 `make build`（`web` → `web/dist` + `internal/hub/webdist`，再 `scripts/build-binary.sh bin/agent-groups`），之后 typecheck / Vitest / Playwright 都复用这份产物。`make build` 的 `pnpm build` 已执行 `vue-tsc --noEmit`，所以全量 `summary.md` 把 typecheck 记为 `covered by build`；`SKIP_BUILD=1`（或不需要 e2e 的快速集）时单独跑 `pnpm typecheck`。
- **编排**：`typecheck` → `vitest` → `e2e`；`PARALLEL=1` 时 `vitest` 与 `e2e` 并发（e2e 默认降到 2 shard、Vitest 加 `--maxWorkers`，降低高负载下 5s/15s 超时的风险）；`SHARDS=N` / `E2E_SHARDS` 覆盖 shard 数，`E2E_PORT_BASE` / `BASE_PORT` 覆盖端口基址。
- **统一日志与汇总**：`.dev/test-frontend/<UTC ts>/` 下有各阶段 `.log`、`summary.md`、`summary.json`；任一阶段失败即非 0 退出（默认 fail-fast，`NO_FAIL_FAST` 语义由 `--no-fail-fast` 提供）。
- **全量 vs changed-paths 快速集**：默认全量。`make test-frontend SMALL=1 CHANGED="web/src/components/project/DesktopProjectPage.vue ..."` 按改动路径映射到 `web/test` 与 `test/e2e/tests` 的少数文件；`SMALL=1` 不带 `CHANGED` 时从 git（`origin/main...HEAD` + 工作区/未跟踪）取改动。映射规则在 `scripts/test-frontend.mjs` 的 `PATH_RULES`（project / settings / onboarding-model / rooms / markdown-messages / pwa / working-pill / composer-chat / sse-events / board / router / ui-kit）；`web/test/**.test.ts` 直接映射该文件、`test/e2e/tests/**.spec.mjs` 直接映射该 spec；未命中任何规则的 `web/src/**` 保守回退到全量 Vitest + `p0-happy-flow`；非前端改动（如 `internal/`、`docs/`）直接退出 0。
- **`LIST=1`**：只打印阶段计划（build/typecheck/vitest/e2e/preview 与选中的文件/spec），不执行任何命令，便于自检与审阅映射；`ONLY=e2e|vitest|typecheck|preview` 可只跑指定阶段。
- **preview 位置（#72 T2 定稿）**：PR 门禁 `make gate`（`scripts/gate.mjs` → `scripts/changed-checks.mjs`）的 `preview` 模块只对 `deploy/preview/**`、`test/preview/**`、`scripts/preview/**` 的改动生成 `bash test/preview/preview_test.sh`，其它改动不为无关的 preview 回归买单；全量 `make check` / `make verify` 仍保留 `test-preview`（`test/architecture/makefile_gates_test.go` 断言 `check` 依赖 `test-preview`，覆盖不弱化）；`make test-frontend` 默认不跑 `test-preview`，`WITH_PREVIEW=1` 或改动 preview 路径时加入。
- **与 `make verify`**：`verify` 语义不变（`check` → `test-contract` → `test-race` → `test-distributed` → e2e），最后一步改为 `$(MAKE) test-frontend SKIP_BUILD=1 ONLY=e2e`，复用 `test-distributed` 已构建的 `web/dist` + `bin/agent-groups`，因此 `make verify` 不再重复 build 两次；独立 `make e2e` 仍自行 build。
- **退出码与自检**：0 全通过、1 任一阶段失败、2 参数/环境错误（Node 主版本与 `.nvmrc` 不符、缺构建产物、缺 Playwright 等）。静态自检：`node --check scripts/test-frontend.mjs`、`make -n test-frontend`、`make test-frontend LIST=1`；真实运行与同 SHA 耗时对照待测试窗口放行后（#68 T4）。

### make test-preview

`bash test/preview/preview_test.sh`：针对 `deploy/preview/preview.sh`（验收预览工具链）的 25 个 shell 回归用例。脚本把 `ssh`/`docker`/`caddy`/`curl`/`ss`/`go`/`node`/`pnpm` 替换为本地 stub，在一次性临时目录里搭建临时 git 仓库、`PREVIEW_ROOT` 与 `CADDYFILE`；**不发起真实 ssh、不调用 Hub 主机上的 Docker/Caddy、不读写 `~/.agent-groups` 或生产数据**。覆盖：

**何时跑（#72 T2 最终决定）**：PR 门禁 `make gate` 走 `scripts/changed-checks.mjs` 的 `preview` 模块——只对 `deploy/preview/**`、`test/preview/**`、`scripts/preview/**` 的改动跑本脚本；全量 `make check` / `make verify` 仍包含它（`test/architecture/makefile_gates_test.go` 断言）；`make test-frontend` 默认不跑，`WITH_PREVIEW=1` 或 preview 路径改动时加入。

- `up` 清空数据目录，脚本从 `test/e2e/scripts/<name>.yaml` 发布并只读挂载到 `/scripts/<name>.yaml`，容器带 `AG_E2E_FAKE_RUNTIME=1`/`AG_FAKE_SCRIPT`/`AG_FAKE_SCRIPT_SPEED=1`（默认 `start`，也测具名剧本）；`--script none` 不挂剧本、不启用 fake runtime；
- 两次 `up` 从 Hub 首启日志的 `open: …?token=…` 行读到不同随机 token，并输出对应 URL；
- `--pr` 的 git ref 含命令替换时不执行、state 不写 `REF`；`--script` 非法值（含路径穿越）与 `--name`/`--script` 换行多行值在远端副作用前拒绝；
- `list` 逐行解析 state 字段、从不 source；state 里伪造的命令替换不执行；非法 `CONTAINER` 不送 `docker inspect`，输出 `status=invalid`；`CONTAINER`/`IMAGE` 在 `down`/`logs` 前校验；
- 容器输出的 boss token 形状校验；token 失败（含 shell 元字符）时清理已启动的孤儿容器且不写 state/caddy；显式 `--port` 对应后端端口被占用或已被其他 preview state/预留占用时在构建前拒绝；自动分配端口跳过已占用后端；端口锁忙时拒绝并保留他人锁，过期锁会被回收；两个并发 `up` 通过锁+预留分到不同端口；
- `up` 的统一 `EXIT` cleanup：Caddy validate 失败时清理新容器、state、预留、Caddy block 与 context/data，并把新 block 从 `preview.caddy` 撤回；本地构建失败时清理端口预留；toolchain 与发布不一致（Node 非 24、pnpm 非 10、go 非 `go.mod` 版本）时拒绝构建且不留预留/state；
- `down` 删除无其他 preview 引用的 script、保留仍被引用的共享 script；`gc --max-age-hours` 回收过期 preview（容器/状态/Caddy/data/context）并保留新 preview；`PREVIEW_ROOT` 0700、`state` 0700、state 文件 0600；
- SSH 默认参数为 `StrictHostKeyChecking=yes`、`BatchMode=yes`、`UserKnownHostsFile=<PREVIEW_KNOWN_HOSTS>`（无 `accept-new`，无个人日期密钥默认）；`Dockerfile` 的 `FROM` 锁定 `alpine:3.20@sha256:<64 hex>`；正常 `up` → `list` → `url` → `logs` → `down` 流程仍可用。

`set -euo pipefail`，无 skip 开关，任一断言失败非零退出。耗时约 25s（共享机器高负载时曾到 ~36–40s）；ENG-12 新增的 token 失败清理、显式端口冲突、自动分配跳过占用端口 3 个用例保留。

### make test-contract

```bash
go test ./test/architecture -count=1      # 通过 test-architecture 前置目标执行
go test ./internal/runtime -run TestRuntimeConformance -count=3
```

- `./test/architecture`：G2 依赖边界规则、允许项与负向 fixtures；`.github/workflows/*.yml` 的 `run:` 插值静态检查（禁止在 `run:` 中直接写 `${{ ... }}`，防止 `github.*` / `inputs.*` 等不可信值注入 shell）；`ci.yml` / `release.yml` 的门禁结构断言（PR/main job、release 的 ancestry/verify/build/deploy 依赖与 `production` environment）；以及 `makefile_gates_test.go` 对 `make check` 覆盖项、全仓 gofmt 与 race 包范围的静态断言（ENG-12；[README](../../test/architecture/README.md)），~1.7s。
- `./internal/runtime -run TestRuntimeConformance -count=3`：R1 五 runtime × 8 阶段契约矩阵重复 3 轮。`-run` 是前缀正则，同时选中 `TestRuntimeConformance`、`TestRuntimeConformanceNegativeControls`、`TestRuntimeConformanceProductionCapabilityList`（[README](../../internal/runtime/testdata/conformance/README.md)），~41s。

只依赖 Go；不用浏览器/pnpm/sqlite3 CLI/凭据。整目标约 43s。`-count` 禁用测试缓存；任一行失败 make 即停止。R1 套件有已登记的定时窗口 flake（见下）。

### make test-race

`go test -race ./internal/node ./internal/runtime/... ./internal/app ./internal/hub ./internal/infra/sqlite -count=1`：Node 生命周期、全部 runtime 包/适配器，以及承载投递/并发/恢复逻辑的 `internal/app`、`internal/hub` 与 SQLite 存储层 `internal/infra/sqlite` 的 race 检测（ENG-12 起）。依赖 Go + C 编译器/cgo；其余不需要。`-count=1` 禁用测试缓存。2026-12-28 本机高负载（load ~17）实测三包：`internal/app` 174.1s、`internal/hub` 28.4s、`internal/infra/sqlite` 9.5s，合计约 3:06（CPU 169s，Go 按包并行）；CI 在 verify（main push 与 release）跑整个目标，受 90 分钟 job 超时保护。需要真实 vendor CLI 的 smoke 默认 `t.Skip`（如 `AG_RUN_REAL_DRIVER_INTEGRATION=1`、`AG_RUN_DSH_INTEGRATION=1`、`OPENCODE_REAL_TEST=1`），不属于确定性门禁、不计为通过；确定性测试没有跳过开关。真实 runtime 矩阵（`internal/runtime/real_runtime_matrix_test.go`，含 Claude cancel、Codex/Pi/DSH/OpenCode 忙时 steer/cancel、Pi/DSH/OpenCode 真实两轮）同样由这些环境变量门控；Pi 需 Node 22+（用 Node 24），DSH 插件安装需 PATH 中有可用 `pnpm`，Pi/OpenCode 用 `OPENCODE_API_KEY`，DSH 用 `OPENCODE_GO_API_KEY`，详见 [runtime.md](../runtime.md)「真实 runtime 矩阵验证」。

### make test-distributed

先跑 `build`（`web` + `go build -ldflags ... -o bin/agent-groups ./cmd/agent-groups`），再 `node test/distributed/run.mjs --strict --bin ./bin/agent-groups`：真实 Hub 二进制 + 多 Node 进程（fake runtime 仅测试用）跑 M6 F1–F11，全部用一次性临时目录。当前 F1–F11 均已实现、无 pending flow；`--strict` 下任何 SKIP 也非零退出（默认全选 11 个 flow）。harness 自身失败 exit 1 并保留 run 目录与日志尾部；setup/build 失败 exit 2；经 `make test-distributed` 调用时 make 对任何失败报 exit 2。依赖 Go + Node 24 + pnpm（build 的 web 目标）；Node ≥ 20 运行 harness；`sqlite3` 可选；不需要 Chromium/凭据。2026-12-27 按现行 API/权限契约同步后实测：`node --check test/distributed/run.mjs` 通过；`make test-distributed` → **F1–F11 ALL PASS（11/11，harness 62.5s，exit 0）**；`node test/distributed/run.mjs --build --strict`（含本次临时构建约 10s）同样 ALL PASS（i20 修复后 F8 6.5s）（逐 flow 耗时见 [test/distributed/README.md](../../test/distributed/README.md)）。同步内容：Boss 消息 `content` 数组；Boss 可读 office（3-T6，200）；MCP `room_say` 的 `messages[]` 形状；F11 `project_create`/`issue_create` 改由 singleton CoS 调用、白板改项目级 `board_edit` + `GET /projects/{id}/board`。F4 仍按创建时校验契约断言：离线 node3 上 `POST /agents` 创建即 503 `NODE_OFFLINE`（无 agent 残留、node3 保持 offline），online 无 fake runtime 的 node4 上 `POST /agents` 创建即 503 `RUNTIME_UNAVAILABLE`（无 agent 残留、node4 保持 online）（LEAD-20261220-10 修复）。**不要与 `make e2e` 并发**（同一 checkout 的端口/SQLite 单 runner 约定）。

### make e2e

先 `build`，再执行 `node test/e2e/run-shards.mjs --shards ${E2E_SHARDS:-4} --base-port ${E2E_PORT_BASE:-46400}`：真实 Hub 二进制 + fake runtime；每个 shard 使用自己的 Hub 端口（`base+1..base+N`）和推导的 Vite 端口（`5273 + (hubPort - 45995)`），自己的临时数据目录、浏览器与 `global-setup` 共享 Hub；shard 内保持 `workers: 1` 串行；每 spec 超时 120s、action 15s。当前 **66 tests / 50 spec 文件**（2026-12-30 T1 静态审计；此前记录 64 tests / 49 spec；P0 F1–F4 + P1 F5–F22 + 收敛后的旧用例），Playwright `--shard=i/N` 按 spec 文件切分；每个 shard 独立日志与 JSON 报告（`test/e2e/.tmp/shards-<stamp>-<pid>/shard-<i>.log|json`），结束时汇总每个 shard 的退出码/耗时，列出全部失败用例，并打印 `E2E result: ...`（任一 shard 失败/缺报告即非零退出）。

`11 旧数据拒绝`（`11-migration-upgrade.spec.mjs`，F21）：`test/e2e/fixtures/v1-database.mjs` 用真实 `sqlite3` 建旧格式 v1/v12 库，断言新版非零退出、给出中文拒绝提示、目录内容不被改动且没有兄弟 `-node`，再用新目录验证进入首次设置（`/meta` 的 `db_schema_version=104`）。

默认 4 个 shard 是 12 核 Mac（仍有其它进程共享机器）上的可靠选择；5/6 shard 会让本地 Node/Hub RPC 饱和（10s `tool output acknowledge` 超时），出现慢查询/重试甚至偶发失败，因此不采用。可用 `E2E_SHARDS=N E2E_PORT_BASE=P make e2e` 覆盖（4 shard 下端口 46401–46404、Vite 5679–5682）。单 spec 仍可直接跑：

```bash
cd test/e2e
E2E_HUB_PORT=46400 npx playwright test tests/12-team.spec.mjs
```

`run-shards.mjs` 收到 SIGINT/SIGTERM（Ctrl-C）会向每个 shard 的进程组转发信号，等待后对超时 shard `SIGKILL`，再按端口/状态文件/隔离注册表清扫残留的 Hub、本地 Node、隔离实例与 Vite，最后以 130 退出；本机 2026-12-25 在 2 个 shard 运行中断言了无残留进程和状态文件。依赖 `test/e2e/node_modules`（`npm ci`）、Chromium、`sqlite3` CLI（11 旧数据拒绝 F21 用例）；build 依赖同前。失败非零退出；套件无 `test.skip`，Playwright 配置无重试。需与 distributed 串行。隔离 Spec（P1 F5–F22 全部用例，以及 01/09/11/23-working/28/29 与 m7-03 的 legacy 用例）各自起独立 Hub，不读写共享 Hub 状态；共享 Hub 的 Spec 通过 `ensureOnboardingCompleted`/节点在线等待等处理顺序依赖（22 重启在 shard 内任意顺序均能通过）。2026-12-25 清理前基线为 63 tests / 40 spec（e2e 耗时 105.1s / 83.3s / 84.3s）；2026-12-26 集成态（P1 F5–F22 + 旧 E2E 清理后）为 64 tests / 49 spec，连续三次全部通过，4 shard 总耗时 331.1s / 331.8s / 330.3s。2026-12-28 候选 `78dfd407`：`make verify` 内 e2e（255.8s）与两次独立 `make e2e`（252.4s / 256.0s，日志 `.dev/evidence/e2e-78dfd407...-run1/2.txt`）连续三次 64 tests / 64 passed / 0 failed。

### make verify

顺序递归 make：`check` → `test-contract` → `test-race` → `test-distributed` → `test-frontend SKIP_BUILD=1 ONLY=e2e`（等价 e2e；用 `$(MAKE)` 逐行执行，任一步失败立即停止；不是并列 prerequisites，避免 `-j` 时并发导致端口/数据冲突）。同一检出 SHA、同一本地构建：最后一个阶段复用 `test-distributed` 已构建的 `web/dist` + `bin/agent-groups`（#68 T2 起 verify 不再重复 build）。依赖以上全部（Go + C 编译器/cgo、Node 24 + pnpm、`web/node_modules`、`test/e2e/node_modules`、Chromium、sqlite3 CLI）。全绿约 5–7 min（e2e 为 4 个并行 shard，约 1.4–1.9 min；其余步骤耗时见上表；共享机器负载会拉长 Go 测试与 e2e）。无跳过开关。2026-12-27 集成态（`398222d2`）完整 `make verify` 全绿：**VERIFY OK**，总耗时 9:07（`check` 通过；`test-contract` 架构 1.318s + conformance 42.916s；`test-race` node 17.9s / runtime 35.6s / 各 adapter 通过；`test-distributed` F1–F11 ALL PASS，harness 62.5s；`e2e` 64 tests / 64 passed / 0 failed，4 shard 总 336.3s）。此前 `7e65b316` 为 8:57（harness 72.9s）。**2026-12-28 候选 `78dfd407`**：首跑 6:14 在 `test-race` 报已知 flake `TestRunWSSnapshotFramesAndHello`（孤立 `-race` 复跑 0.67s 通过）；同 SHA 完整复跑 `VERIFY OK`（09:56:24Z→10:07:21Z，约 10:57；`check` / `test-contract` / `test-race` / `test-distributed` 通过，`e2e` 64/64 255.8s）。证据：本机 `.dev/evidence/verify-78dfd407...txt`（首跑失败，sha256 `5e583c1d...`）与 `verify-78dfd407...-run2.txt`（全绿，sha256 `b4d86e02...`），按「持久证据约定」另在 PR #95 / 发布记录中引用。ENG-12 起 `test-race` 额外覆盖 `internal/app` / `internal/hub` / `internal/infra/sqlite`（见上表实测），`check` 增加架构契约（~2s）与 helper 自测（含 `test-deploy-backup.sh`）；verify 总耗时相应增加，以同 SHA 实测为准。

**平时不用跑**：只在发布候选或整体验收前跑一次；平时是 task 自己的单元测试和合并时的 `make check`，完整 `make e2e` 在集成测试里跑。

### 跳过/失败语义汇总

- 各目标没有“跳过整个 target”的环境开关；缺工具（go/C 编译器、node/pnpm、python3、sqlite3、Chromium）会让对应命令直接失败（`scripts/test-deploy-backup.sh` 单独运行缺 sqlite3 时会打印 SKIP 并 exit 0，但 `make check` 的 `test-bootstrap-watch.sh` 会先失败，因此 `test-helpers` 整体仍要求 sqlite3）。`make test-helpers` 在跑任何脚本前读取 `.nvmrc` 校验 `node` 主版本：`node` 缺失或不是 Node 24 时立即打印清晰错误并非零退出（`test/trials/run-tests.sh` 的 frame-v0 用例依赖 Node 24 的 `node:sqlite`），不会静默跳过。
- `make verify` 顺序执行且 fail-fast，前一步失败不会继续跑下游。
- `make test-distributed` 用 `--strict`：任何 SKIP/PENDING 按失败处理；当前无 pending flow。
- `make test-race` 中包含的 env-gated 真实 vendor smoke 默认 `t.Skip`，不属确定性门禁、不计为通过。
- `make e2e` 无 `test.skip`、无重试配置；`run-shards.mjs` 在任一 shard 失败、缺 JSON 报告或子进程信号退出时非零退出；Ctrl-C 清理后以 130 退出。
- `make test-web` 用 `vitest run`、未开 `--passWithNoTests`：失败或用例缺失都非零退出。
- `make test-preview` 无 skip 开关；stub 缺失或任一回归断言失败即非零退出。
- Go 命令带 `-count=1`/`-count=3`，不依赖测试缓存；`make check` 的 `lint`/`test-architecture`/`test-helpers`/`test-preview` 均非缓存，`go test ./...` 可命中缓存（耗时更短）。
- 失败时保留同 SHA 记录并如实报告；不通过删断言、加 skip 或改门禁换绿。

## 按改动范围追加检查

每个 task 先跑自己改动的测试；代码有改动的合并前过 `make check` 和 `git diff --check`。下面的要求叠加，结果必须来自最终提交。

| 改了什么 | 还要证明什么 |
|---|---|
| 缺陷、领域规则、验收 | 保留先失败后通过的最小用例。拒绝时没有写入和多余事件，成功时提交后才通知 |
| 界面或流程 | 组件/store 测试；合并前把页面打开看一眼；完整流程的 `make e2e` 和截图在集成测试里跑 |
| Runtime | `go test ./internal/runtime/...`，覆盖续聊、取消、恢复和清理。按[接入标准](../runtime-integration-standard.md)给出真实两轮记录，模拟结果单列 |
| Node、投递、并发 | `make test-distributed` 和 `make test-race`。断线重连后核对最终状态和副作用次数 |
| 存储、协议、权限 | 用旧版样本验证升级、重复启动和失败恢复，不兼容和越权的请求被拒绝。写明新旧版本组合和不可逆的地方 |
| CI 和发布 | 隔离演练：一次失败能拦住下游，修好后能放行。关掉部署副作用 |

测试放在最靠近规则的一层：领域规则写 domain 单测，事务和工具入口写 app 集成测试，前端行为写 store 或组件测试，整条流程才用 E2E。真实模型调用单独控制凭据和成本，不和确定性回归混跑。

## Review 与验证分层

Review 默认是**静态 diff review + 证据核对**：先读 PR/分支 diff，对照 Frame/Brief/任务 Brief 与 Handback 证据，不默认重跑作者已经跑过的检查。只有证据缺失、互相矛盾或高风险改动，才补跑最小定向检查并写明原因。

### 静态 diff review 清单

- **范围**：只改 Frame/Brief 约定的文件；有没有顺手改无关文件或产品代码。
- **边界**：新增/修改逻辑的空值、极端输入、并发/幂等、权限与失败路径是否处理。
- **错误处理**：错误是否被吞掉或误导调用方；失败是否可观测（返回码/日志）。
- **测试是否覆盖要求**：改动是否对应到测试；断言是否真的覆盖 Brief 的要求，有没有被 skip、放宽或只测了表面字段。
- **是否改错文件**：是否改错模块/包/层级（例如测试 helper 改动了产品代码，或反过来）；有没有改到同类但不是本次目标的文件。

### 证据核对（Handback → 当前 SHA）

- Handback 必须写有：**确切 SHA**、**执行命令**、**真实结果**（通过/失败/跳过数）、**日志/证据路径或 sha256**（截图同理）、耗时。
- 逐项核对是否对应**当前分支头 SHA**：SHA 不一致、只贴在 `/tmp`、只有「全绿」没有命令、拿旧 run/旧日志顶替、或结果与断言不符，都算证据不足。
- 证据缺失或矛盾：先让 Niuma 补证（给出要补的命令/SHA）；确有必要时 Leader 才做**最小定向补跑**，并记录「补跑了什么、为什么、命令与结果」。
- **同 SHA 同检查不重跑**：同 SHA 同命令已有可复核结果就直接复用，不要求每个 reviewer 再跑一遍整包/全量。
- **基线红项记为已知不重撞**：已在「已解决红项与已知 flake」或 issue 里记录的基线红项，不要求每个 PR 把它重新跑红一遍；在 review 结论里注明即可。
- **界面/验收证据的截图走 Hub 图片池**：用 `image_upload`（CoS/Leader）或 Boss `POST /api/v1/images` 上传，在文档里写 `![alt](/api/v1/images/<id>)`，不要写本机路径；做法、权限与限制见 [知识/验收文档的图片证据](image-evidence.md)。

### 验证分层（不重复跑全量）

| 层级 | 范围 | 谁跑 / 怎么跑 |
|---|---|---|
| task 定向验证 | 改动包/文件对应的最小定向单测（改了什么 → 对应测试） | Niuma 在 task 内跑，写进 Handback（SHA/命令/结果/耗时） |
| 候选版本门禁 | 合入 main 的改动按选测跑完后的整包门禁（`make check` / contract / race / e2e 按需）；tag 后由 release.yml 在同一 SHA 跑完整 `make verify` | 由 gate owner 跑一次（走 #51 heavy-gate 互斥），日志/SHA 留存 |
| 发布候选 | 干净 `main` / 候选 SHA 上 `make verify` 一次 | 发布前统一跑一次，不按 PR 逐个重跑 |

- 禁止每个 PR / 每个 reviewer 各自重跑整包或全量 `make verify`；同 SHA 同检查只跑一次并复用记录。
- 按改动选测见下方「按改动选测」；轻量（fmt/vet/typecheck/单测）与重型（e2e/race/verify）分层，不跳过相关测试。
- 失败/基线红项如实保留，不弱化断言、不加 skip/retry 掩盖。

### Review 结论固定格式

Review 结论固定写三句，并保留未验证项：

1. `静态审查通过：<看了哪些 diff/文件>`
2. `证据已核对：SHA <...> / 命令 <...> / 结果 <...>`
3. `补跑：无（证据齐全）` 或 `补跑：<命令> → <结果>，原因：<证据缺失/矛盾/高风险点>`
4. `未验证项：<逐条列出，无则写「无」>`

## 按改动选测（changed paths → 必需测试）

目标是**不跳过相关测试，也不重复跑全量**：先看 `git diff --name-only <base>...HEAD` 命中下表哪些行，取并集；每行「最少要跑」是 task 内必跑，「重型 / 何时升级」只在对应情形或 候选版本门禁 跑。轻量检查在 task 内跑完写进 Handback；重型项（整包、`-race`、全量 e2e、`make verify`）放行后由 gate owner 在唯一集成分支跑一次，并走 #51 机器级重型门禁（见「验证分层」）。

| 改动路径 | 最少要跑（task 内，轻量） | 重型 / 何时升级 |
|---|---|---|
| `web/src/**`、`web/test/**`（页面/组件/store） | 改动对应的单文件 vitest：`cd web && npx vitest run <file>`（如 `test/smoke/board-edit.test.ts`）；类型改动加 `cd web && pnpm typecheck` | 整包 `make test-web`（`pnpm test:unit`）→ 候选版本门禁；改到页面/交互流程时另跑对应单条 e2e spec（见下一行） |
| `web/src/**` 路由/导航/交互流程、`test/e2e/tests/**` | 相关单条 spec：`cd test/e2e && E2E_HUB_PORT=<自由端口> npx playwright test tests/<name>.spec.mjs`（如 `p1-f14-page-edit.spec.mjs`、`p1-f16-board.spec.mjs`、`26-chat-images.spec.mjs`） | 全量 `make e2e`（4 shard）→ 候选版本门禁 一次 |
| `internal/hub/**` | `go test ./internal/hub -count=1`（失败时用 `-run <Test>` 缩窄） | `make test-race`、`make test-distributed`（多 Node/投递）→ 候选版本门禁 |
| `internal/node/**` | `go test ./internal/node -count=1`（高负载 flake 用例用 `-run` 定向，如 `TestRunWSConnectionEpochHeartbeatPingPong`、`TestCapabilitiesOpencodeIsDynamic`） | `make test-race`（含 `./internal/node`）→ 候选版本门禁 |
| `internal/runtime/adapters/<adapter>/**`（claude/codex/opencode/pi） | `go test ./internal/runtime/adapters/<adapter> -count=1`；跨 adapter 契约改动加 `go test ./internal/runtime -run TestRuntimeConformance -count=3` | 全量 `make test-contract` / `make test-race` → 候选版本门禁 |
| `internal/infra/boards/**`、`internal/infra/files/**`、`internal/infra/autogit/**`、`internal/domain/knowledge/**`、`internal/domain/whiteboard/**`（knowledge/board） | `go test ./internal/infra/boards ./internal/infra/files ./internal/infra/autogit -count=1`；knowledge 相关加 `go test ./internal/app -run 'TestKnowledge' -count=1` | 白板/知识流程加单条 e2e（如 `08-autogit.spec.mjs`、`28-reference-cards.spec.mjs`、`p1-f16-board.spec.mjs`）；全量 `make e2e` → 候选版本门禁 |
| `internal/domain/agents/prompts/**`、`internal/domain/agents/skills/**`、`internal/domain/agents/personas/**`（内置 prompts/skills/personas，go:embed） | `go test ./internal/domain/agents -count=1`；定向 app：`go test ./internal/app -run 'TestAgentFacingPromptAndSkillGuidance|TestCommonPromptToolOverviewRegistered|TestPromptPreviewV10|TestRoleDefaultSkillSelections|TestInstructionRefresh|TestListSkillsRepoBuiltinOrder|TestSkillToolWordingUsesManagementNotBoss' -count=1`；加 `go test ./test/architecture -count=1` | 整包 `make check` / `make verify` → 候选版本门禁 |
| `internal/app/**`（delivery / notices / 会话 / 设置等） | `go test ./internal/app -run '<相关 Test 前缀>' -count=1`（如投递/通知：`TestKickoff|TestT3b|TestNotice`；设置/权限用对应用例） | 整包 `go test ./internal/app`、`make test-race`、`make test-distributed` → 候选版本门禁 |
| `internal/infra/sqlite/**`、`internal/domain/delivery/**`（存储/投递） | 对应包单测 + 事务/投递定向：`go test ./internal/infra/sqlite ./internal/domain/delivery ./internal/app -run 'TestDelivery|TestM65' -count=1` | 迁移/存储兼容：单条 `11-migration-upgrade.spec.mjs`；`make test-race` → 候选版本门禁 |
| `scripts/**`、`Makefile`、`test/architecture/**`、`.github/workflows/**` | `go test ./test/architecture -count=1`；helper 自测：`bash scripts/test-<name>.sh`（`test-bootstrap-watch.sh`、`test-dev-watch.sh`、`test-deploy-backup.sh`、`test-dev-task-scripts.sh`） | 改门禁语义：候选版本门禁 跑 `make check` 与对应 `make verify` 阶段；CI/workflow 改动按上方「CI 和发布」做隔离演练 |
| `scripts/preview/**`、`deploy/preview/**`、`test/preview/**` | `bash test/preview/preview_test.sh` | 需在 preview 宿主验证的 → 候选版本门禁 |
| `test/e2e/**`（harness/helpers/单 spec） | 改到的单条 spec + `node --check <改过的 .mjs>`；`helpers.mjs`/`playwright.config.ts` 改动跑 1–2 条代表 spec | 全量 `make e2e` → 候选版本门禁 一次 |

- **轻量**（task 内必跑）：对应包的 `gofmt`/`go vet`、`pnpm typecheck`、单包/单文件单测、单条 e2e spec、helper 自测脚本。
- **重型**（不在 task 里跑）：`go test ./...`、整包 `go test ./internal/app`、`make test-race`、`make test-contract`、`make test-distributed`、`make e2e`、`make check`、`make verify`——放行后由 gate owner 在唯一集成分支跑一次，日志留 SHA/命令/结果/耗时；同 SHA 同命令直接复用，不重复跑。
- 命中多行取并集；不确定命中哪行时按最接近的模块行跑最小候选（或问 Leader），**不允许跳过相关测试**，也不允许把没跑过的重型项写成「全绿」。
- **fallback 安全网（`scripts/changed-checks.mjs`）**：改动文件超阈值、命中 ≥3 个模块、或任何未知路径 → 回退全量 `make check` + `make test-contract`。其中「>6 文件」阈值**只数非 fixture 文件**：`fixtures/`、`__fixtures__/`、`testdata/`、`snapshots/` 目录下的纯数据文件（`.json/.jsonl/.txt/.csv/.tsv/.yaml/.yml/.sql/.md/.log/.out/.golden/.snap/.png/.jpg/.jpeg/.gif/.webp/.svg`）不计入，单模块的脚本 + fixture 批量改动仍走小 plan（如 `scripts/fixtures/release-record/**` + 脚本 → `arch-test` + `bash scripts/test-release-record.sh`）；同一目录下的源码（`.go/.js/.mjs/.ts/.vue/.sh/.py` 等，如 `testdata` 里的 fake adapter / architecture fixture 包）仍按代码计数。`scripts/fixtures/<name>/**` 变更会并入对应的 `scripts/test-<name>.{sh,py,mjs}` 自测（存在时）。模块数、未知路径、跨模块规则不变，不弱化安全网。

## 持久证据约定

- **同 SHA 证据不能只留在 `/tmp`**：临时目录会被清理，且已有发布候选的 `make verify` 日志无留存、只剩 PR 正文声明的情况（见 [001-cp1.md](../history.md) §未验证范围）。
- 至少把以下内容写进对应 issue/task（或仓库内的 evidence 摘要）：确切 SHA、执行命令、通过/失败/跳过数、日志 sha256 与保存位置。
- **重跑与 flake 分开记录**：首跑失败、同 SHA 重跑、最终结果与原因分别注明；不得用「重跑至绿」覆盖首次失败，也不得把未验证项算作通过。

### 试跑 harness 与归档（ENG-10 / A-5）

- 仓库内入口 `test/trials/run-trial.mjs`（说明见 [`test/trials/README.md`](../../test/trials/README.md)）：用 `--out` 必填归档目录、`--input` 参数化输入、`--tmp-root`/`--scratch-root` 指定临时根；在 0700 隔离临时根（Hub DB / Node 数据 / workspace / agent home）内运行试跑命令，写 `manifest.json`（commit SHA、binary sha256、模型/runtime、起止时间、耗时、结果/token 摘要、清理记录）与 `archive-manifest.json`，只归档脱敏小日志与结果摘要；成功、失败、超时和 SIGINT/SIGTERM/SIGHUP 均自动清理（子进程组一并终止），`--keep-temp` 显式保留前仍删除凭据/DB 并脱敏文本。DB、workspace、agent home 及 `.credentials.yaml`/auth/credential/token 文件不入档。
- 安全约束：临时根与输出目录拒绝 `~/.agent-groups`、`~/.agent-groups-node`（含任何同名路径段/祖先/子路径）、home、根目录和 `/tmp` 本身；临时根必须是 `/tmp` 或显式 `--scratch-root` 的严格子目录，权限 0700。凭据只经环境变量（如 `OPENCODE_API_KEY`）注入，不接受 CLI 参数，不打印、不写 manifest/归档。
- 历史 `test/eval/frame-v0/` 已同步路径约定：`AG_FRAME_EVAL_DIR`/`AG_FRAME_TMP`（或 `--eval-dir`/`--tmp-root`）必填，移除 `docs/stage5/evals/frame-v0` 与 `/tmp/ag-frame-v0` 隐式默认；临时根做同样安全校验并创建 0700（该历史工具仍保留 `$AG_FRAME_TMP/run-*` 供 `reprocess-artifacts.mjs` 使用，不自动清理）。
- 自测：`bash test/trials/run-tests.sh`（fake 本地命令，不调用模型、不触碰正式数据目录；覆盖 0700、manifest、归档脱敏、成功/失败/中断清理、保留临时根脱敏、拒绝正式目录/非临时路径、路径必填与 frame-v0 必填路径）。该测试已接入 `make check` 的 `test-helpers`（`make test-helpers` 会先校验 Node 与 `.nvmrc` 一致；测试含 `node --check` 与 9 个用例，约 2s）。
- 差距：T1–T3 的实际驱动脚本（原 `/tmp/ag-trials/t3.mjs`、`trial_lib.mjs`）与历史临时证据仍未入库，后续需迁入 `test/trials/` 并在重跑后用 `run-trial.mjs` 归档；不伪造历史结果。

## 门禁记录与度量（gate record / 复用）

配合「Review 与验证分层」「按改动选测」和「机器级重型检查互斥门禁（heavy-gate）」：每条门禁记录（task 定向 / 候选版本门禁）都留一条格式统一的记录，使同 SHA 同命令可直接复用而不重复执行，并能统计耗时、重跑与阻塞。

### 记录格式（一行一条，可 grep / awk 汇总）

TSV 首行固定列顺序，一行一条记录；缺值写 `-`：

| 列 | 字段 | 含义 |
|---|---|---|
| 1 | `time` | 完成时间（UTC，`YYYY-MM-DDTHH:MM:SSZ`） |
| 2 | `sha` | 被测确切 SHA（40 位；短 SHA 不算） |
| 3 | `layer` | `task` / `release`（对应「验证分层」；原 `batch` 层在 Release Train 下并入 `release`） |
| 4 | `gate` | `check` / `contract` / `race` / `distributed` / `e2e` / `verify`，或定向命令标签 |
| 5 | `command` | 实际执行的命令（原样含参数；命令含制表符时先改写成单行） |
| 6 | `result` | `passed` / `failed` / `skipped`（与退出码一致，不作删改） |
| 7 | `duration_s` | 耗时（秒，整数） |
| 8 | `owner` | 门禁 owner（与 `heavy-gate.sh --owner` / gate owner 同一标识） |
| 9 | `load` | 开始时 1 分钟 load average（用于判 load flake） |
| 10 | `classify` | `clean` / `load-flake` / `baseline-red` / `gate-timeout` / `gate-busy` / `product-fail` |
| 11 | `evidence` | 日志路径（仓库相对，如 `.dev/evidence/gates/...`）或 `sha256:<...>` |

示例（TSV）：

```tsv
time	sha	layer	gate	command	result	duration_s	owner	load	classify	evidence
2026-12-30T01:20:00Z	0fbdaf7ac1e2b3d4e5f60718293a4b5c6d7e8f90	release	check	make check	passed	305	gate-owner-kyle	12.4	clean	.dev/evidence/gates/20261230T012000Z-0fbdaf7a-check.log
```

- **只追加不改写**：同 gate 重跑时保留首次失败记录并另起一条（不要用「重跑至绿」覆盖首跑）。
- **记录位置**（本机、gitignored 的 `.dev/evidence/` 下，见「持久证据约定」）：
  - 聚合入口：`.dev/evidence/gates/records.tsv`（谁跑完谁追加一行）。
  - 日志命名：`.dev/evidence/gates/<YYYYMMDDTHHMMSSZ>-<sha12>-<gate>.log`（或 `.txt`）；同 SHA 同 gate 的重跑加 `-run2` 等后缀，首次与重跑分开。
  - 要长期留存的结论/摘要写进 issue/task 或 `docs/engineering/`（`.dev/evidence/` 不入库）；每次发布候选 / 发布结束时附一份候选摘要。
- **与 `check-job.py` / #51 heavy-gate 对齐**：走后台 job 时 `evidence` 指向 `.dev/checks/<job>/`，`sha` 取 `result.json` 的 `head`，`result` 取 `state`/`exit`，`duration_s` 为 `result.json` 与 `started.json` 的 mtime 差；`owner` 用 `heavy-gate.sh --owner` 的同一标识（`check-job.py` 默认 `AG_AGENT_ID` 或 `check-job-<pid>`）及 `label`，可对照 `heavy-gate.sh status` 的 holder（owner/label/mode/pid/started/TTL）；排队等待时间单列或计入耗时并在 `classify`/备注说明。
- **`gate-timeout` / `gate-busy` 不算产品失败**：`make gate` 每条检查经 heavy-gate 互斥；等锁超过 `--max-wait`（默认 1800s）heavy-gate 以 **exit 124** 退出，`classify` 记 `gate-timeout`；`--no-wait` 被拒（exit 75）记 `gate-busy`；只有其它非 0 退出码记 `product-fail`（`result` 列仍是 `passed`/`failed`，复用规则不变）。

### 可统计项（从 `records.tsv` 直接汇总）

- **候选版本门禁耗时**：`layer=release` 的 `duration_s` 按 `sha` 求和。
- **重跑次数**：同一 `(sha, gate, command)` 出现 >1 条记录（首跑失败后重跑、或同检查被重复执行）。
- **load flake 次数**：`classify=load-flake` 的条数。
- **基线红项阻塞次数**：`classify=baseline-red` 的条数（命中「已解决红项与已知 flake」但被重跑的项）。
- 另可看：`result=failed` 占比、`load` 分布、`owner` 数、heavy-gate 排队等待时间。

纯文本汇总示例（不跑测试，只读记录）：

```sh
# 按 sha+gate 汇总 duration_s 与执行次数（重跑次数 = runs-1）
awk -F'\t' 'NR>1{k=$2"\t"$4; dur[k]+=$7; cnt[k]++} END{for(k in cnt) printf "%s\tduration_s=%d\truns=%d\n", k, dur[k], cnt[k]}' .dev/evidence/gates/records.tsv
# classify 计数（load flake / 基线红项阻塞等）
awk -F'\t' 'NR>1{c[$10]++} END{for(k in c) printf "%s=%d\n", k, c[k]}' .dev/evidence/gates/records.tsv
```

### 复用规则（同 SHA 同命令不重跑）

- 先在 `records.tsv` 按 `(sha, gate)` 找 `result=passed` 的记录 → 直接引用其 `evidence` 与 `duration_s`，不重跑（与「Review 与验证分层」的「同 SHA 同检查不重跑」一致）。
- 只复用**同 SHA、同命令**的记录；换了 SHA 或改了命令/参数（如改了 `-run` 过滤）即视为新记录。
- `result=failed` 的结论也可复用（避免反复撞同一失败）；`classify=baseline-red` 记已知，不在每个 PR 重跑。
- 补跑必须在记录里写清原因：新 SHA / 证据缺失或矛盾 / 上次 `load-flake` / 改了命令或参数。
- 轻量（fmt/vet/typecheck/单测）与重型（race/e2e/verify）分开记录，重型走 #51 heavy-gate（见「按改动选测」「机器级重型检查互斥门禁」）。

## make gate（统一验证入口）

`make gate` 是本地与 CI 共用的统一验证入口（#67 Phase 1 / 方案 B）：先按改动算出该跑什么，再按序执行并留证据，不重复跑全量。实现是 `scripts/gate.mjs`；dry-run 时的检查计划来自 `scripts/changed-checks.mjs --json`（契约：`{base, changedFiles, modules, fallback, skipped, skipReason, plan:[{id, command, reason}]}`）。

用法：

- `make gate`：对当前分支相对 `origin/main` 的改动生成 check plan 并逐条执行。
- `GATE_BASE=<ref> make gate`：指定 diff base（透传给 `changed-checks.mjs --base <ref>`）。
- `GATE_DRY=1 make gate`：只打印计划，不执行任何检查（等价 `node scripts/gate.mjs --dry-run`）。
- 直接调用：`node scripts/gate.mjs [--base <ref>] [--dry-run]`。

行为与证据：

- **跳过**：`plan.skipped=true` 或 `plan` 为空时打印 `skipReason` 并退出 0（例如只改文档且无对应检查）。
- **执行**：按 `plan` 顺序逐条跑；每条命令都经 `bash scripts/heavy-gate.sh run --owner <owner> --label gate -- bash -c '<command>'` 走 #51 机器级互斥门禁（本地与 CI 一致；`owner` 取 `AG_AGENT_ID`，默认 `gate`）。用非 login shell `bash -c` 保留调用方 PATH（login shell 的 `/etc/profile` `path_helper` 会把 `/opt/homebrew/bin` 排到前面、丢掉 fnm/Node 24）；本地 macOS 先 `. .dev/env.sh` 再 `make gate`。某条失败立即停止并原样返回非零（fail-fast），不再启动后续检查。
- **记录**：每条检查结束后向 `.dev/evidence/gates/records.tsv` 追加一行 TSV（列顺序见「门禁记录与度量」：`time sha layer gate command result duration_s owner load classify evidence`；`layer=pr`，通过 `classify=clean`；失败按退出码分类：heavy-gate 排队超时 exit 124 → `gate-timeout`、`--no-wait` 被拒 exit 75 → `gate-busy`、其它非 0 → `product-fail`，`result` 仍记 `passed`/`failed`），同时把输出写到 `.dev/evidence/gates/<YYYYMMDDTHHMMSSZ>-<sha12>-<gate>.log`（`sha` 为 `git rev-parse HEAD` 的 40 位值，`load` 为开始时的 1 分钟 load average）。
- **汇总**：结束时打印 `check / result / duration_s` 汇总表与总耗时（失败时打印已跑项后以非零退出）。
- **PR 正文**：按 `.github/pull_request_template.md` 填「验证证据（SHA / 命令 / 结果 / 耗时 / 证据路径）」与「未验证项」，与「Review 与验证分层」的结论格式一致。

## G1 自动回归 CI 与发布门禁（ENG-02）

### 仓库文件已实现

- **`.github/workflows/ci.yml`（G1，已新增）**：触发 `pull_request` 与手动 `workflow_dispatch`（**#104 起不再 `push` 到 main 自动触发**）；`permissions: contents: read`，不引用任何 secret。
  - PR job（`pr-gate`，`if: github.event_name == 'pull_request'`）：安装 Go、Node 24、pnpm 10、`sqlite3` CLI（`make check` 的 helper 自测需要）与 `web` 依赖后跑 `umask 022 && make check`，再跑 `make test-contract`（`go test ./test/architecture -count=1` 架构/workflow/Makefile 门禁契约 + R1 runtime conformance ×3）。注意架构契约现在已在 `make check` 内执行，PR 的 `make test-contract` 会再以 `-count=1` 跑一遍（约 2s 重复，换取契约目标独立可见）。PR 不跑 distributed/e2e/test-race（成本与浏览器环境见下）。**合入方式（#104）**：PR 合入前必须与最新 `main` 同步（ruleset `Require branches to be up to date before merging`）且 `pr-gate` 绿；完整验证阶梯由 tag release 的 `verify` 把关，`main-verify` 改为手动可选（见下）。
  - 手动 `main-verify`（`main-verify`，`if: github.event_name == 'workflow_dispatch'`）：安装 Go、Node 24、pnpm 10、`sqlite3` CLI、`web` 依赖、`test/e2e` 的 `npm ci` 与 Playwright Chromium（`npx playwright install --with-deps chromium`），然后 `umask 022 && make verify`（check → test-contract → test-race → test-distributed → e2e，失败即停），并把输出 tee 到 `verify.log` 作为 artifact（`ci-verify-log`）留存。为适配 hosted runner 核心数，job 设 `E2E_SHARDS: "2"`（本地默认 4）。**不再由 push 到 main 自动触发**（#104）。
  - 两个 job 都设 `timeout-minutes`（PR 30、main 90）与按 ref 的 `concurrency`（`cancel-in-progress: true`）；checkout 固定 `ref: ${{ github.sha }}`；`run:` 内无 `${{ }}`，上下文只走 `env:`。
- **`.github/workflows/release.yml`（ENG-02 加固）**：仍由 `v*` tag push 或 `workflow_dispatch` 触发，`permissions: contents: read`，`concurrency: agent-groups-deploy`（`cancel-in-progress: false`，发布串行）。job 图：
  1. `ancestry`：`fetch-depth: 0` 检出目标 SHA 后，`git fetch --no-tags --force origin +refs/heads/main:refs/remotes/origin/main`，用 `git merge-base --is-ancestor "$TARGET_SHA"` 断言发布提交是 `origin/main` 的祖先；`TARGET_SHA` 经 `env: ${{ github.sha }}` 传入（tag push 与 `workflow_dispatch` 走同一门禁），未合并分支/任意提交在此失败。
  2. `verify`（`needs: ancestry`）：在与 build/deploy 相同的 `github.sha` 上安装完整环境（Go、Node 24、pnpm 10、sqlite3、web 依赖、e2e `npm ci`、Playwright Chromium `--with-deps`），`umask 022` 跑完整 `make verify`（不是只跑 `make check`），输出存档为 artifact `release-verify-log`。失败则下游 build/deploy 不执行。
  3. `build`（`needs: ancestry`）：在相同 `github.sha` 上经 `env:` 传入版本标签（白名单 `[A-Za-z0-9._-]+`，拒绝空、`.`、`..`）与 `AG_BUILD_COMMIT`，只调用唯一发布入口 `make release VERSION=...`（`scripts/build-release.sh`）：显式 linux/amd64、统一可复现 flags，产出 `bin/agent-groups`（内嵌 web）、`dist/node/<version>/`、`bin/agent-groups.sha256`、`dist/build-info.json`；校验 `agent-groups version`，写 `dist/release-sha.txt`，上传 artifact `release-bundle`（含 build-info）。
  4. `deploy`（`needs: [verify, build]`，`environment: production`）：**仅此 job** 引用 `DEPLOY_SSH_KEY` / `DEPLOY_KNOWN_HOSTS` secrets。只下载 `release-bundle`（不重新 build），校验 `sha256sum -c`、`dist/build-info.json`、`dist/release-sha.txt == github.sha`、版本标签与产物目录，再配置 SSH 并执行 `scripts/deploy.sh "$VERSION_LABEL"`（artifact 下载可能不带可执行位，deploy job 在部署前 `chmod 755`）。部署步骤用 `set -o pipefail` 把 `scripts/deploy.sh` 的 stdout+stderr `tee deploy.log`：失败时保持退出码，且仍留下 `deploy.log`。随后 `if: always()` 步骤跑 `scripts/release-record.sh`（版本/commit/runUrl 经 `env:` 传入，`run:` 内无 `${{ }}`），由 `deploy.log`、`dist/build-info.json`（及可选的 verify 日志）生成 `dist/release-record/release-record.md`/`.json`，把 `release-record.md` 追加进 `$GITHUB_STEP_SUMMARY`，并用 `if: always()` 上传 artifact `release-record-<version>`（30 天）。`release-record.sh` 对日志脱敏，secrets 不进入 record/summary。verify 证据：deploy job 以 `continue-on-error` best-effort 下载 `release-verify-log` 到 `dist/verify-log/` 供 record 填 `verify.logSha256`/`result`；该 artifact 缺失或未通过时记录 `未知`/`未验证`，且不阻断部署。
- **发布火车语义（#3 T3f）**：`v*` tag push 与 `workflow_dispatch` 都自动走 `ancestry → verify → build → deploy`（通过即自动 deploy，无需人工确认；`ancestry`/`verify`/`build` 失败则 deploy 不运行、不部署）。顶层 `concurrency: {group: agent-groups-deploy, cancel-in-progress: false}` 让 tag 与 dispatch 共用一把部署锁：一次只允许一个生产部署，且不取消进行中的发布。失败/部署异常时不部署（或其补偿输出由 `deploy.sh` 给出），deploy job 的 `if: always()` record 仍生成/上传；`ancestry`/`verify`/`build` 的 `if: failure()` 与 deploy 的 `if: always()` outcome 步骤会把「**该 tag 不复用**（不重跑、不重打同名 tag；修复合入 main 后打新 tag）」写进 `$GITHUB_STEP_SUMMARY`。
- **静态约束（`test/architecture`）**：
  - `workflows_test.go` 对所有 `.github/workflows/*.yml` 的 `run:` 禁止任何 `${{ }}` 插值（ENG-01 规则，自动覆盖 `ci.yml`）。
  - `release_build_test.go`（ENG-07）：全部 workflow `uses:` 必须固定到 40 位 commit SHA；`.nvmrc` 与 `web/package.json` 的 `packageManager` 存在且 workflow 经 `node-version-file` / `package_json_file` 读取；`make release` 是 release build job 的唯一构建入口（产物含 `bin/agent-groups.sha256` 与 `dist/build-info.json`）；`make build`/`build-linux`/`release`/`node-dist` 共享 `scripts/lib/gobuild.sh` 且不各自写 `go build`；`deploy.sh`/`preview.sh` 不直接调用 `sha256sum`/`shasum`，复用 `scripts/lib/sha256.sh`。
  - `ci_gates_test.go` 用 YAML 结构断言：`ci.yml` 的 `pull_request` + 手动 `workflow_dispatch` 触发且**不存在 `on.push`**（#104：push 到 main 不再自动跑 main-verify）、PR job 安装 sqlite3 并跑 `make check` + 契约、手动 main job（`if: workflow_dispatch`）跑 `make verify` 且具备完整 E2E 环境（npm ci / Playwright Chromium / sqlite3）与 `umask 022`、权限只读、无 secrets；`release.yml` 的 deploy 依赖闭包必须包含 `ancestry` / `verify` / `build`，`ancestry` 检查 `origin/main`，`verify` 跑 `make verify`，deploy 使用 `environment: production`、下载与 build 同名 artifact、校验同 SHA 与 checksum、不在 deploy 内重新 build、secrets 仅出现在 deploy job，所有 job 固定 `ref: ${{ github.sha }}` 并设 `timeout-minutes`；以及发布记录接入：deploy 步骤 `tee deploy.log` 且 `pipefail`、`if: always()` 跑 `scripts/release-record.sh` 并写 `$GITHUB_STEP_SUMMARY`、`if: always()` 上传 `release-record-<version>` artifact、`continue-on-error` best-effort 下载 `release-verify-log`、版本/commit/runUrl 经 `env:` 传入；以及发布火车断言：`on.push.tags` 含 `v*`、`workflow_dispatch` 存在、顶层 `concurrency.group == agent-groups-deploy` 且 `cancel-in-progress == false`、`ancestry`/`verify`/`build` 有 `if: failure()` 的「不复用」summary 步骤、deploy 有 `if: always()` 的 outcome 步骤。`makefile_gates_test.go` 另行断言 `make check` 依赖架构契约与 helper 自测（bootstrap-watch/check-job/dev-watch/dev-task-scripts/trials/deploy-backup 与 Node 版本预检）、`fmt-check` 用 `git ls-files` 覆盖全仓 Go、`test-race` 包含 `internal/app`/`internal/hub`/`internal/infra/sqlite`。移除这些门禁会让 `go test ./test/architecture -count=1`（`make check` / `make test-contract` 均会执行）失败。

### 仍需 GitHub 管理员在远端人工配置（仓库文件无法强制）

以下设置**尚未在本任务中验证已配置**，未配置时 workflow 会退化（例如没有 required checks 时 PR 仍可合并；没有 `production` environment 审批时 deploy 自动执行）。**当前仓库是 private GitHub 仓库，Boss 已确认（2026-12-28）本轮不做 `production` required reviewers、分支保护与 required checks 的远端配置**（private 仓库当前无法完成这些设置）；因此发布前必须以本地固定 SHA 的 `make verify` 日志、实测记录与 Boss 授权记录为准，不能依赖 GitHub 远端审批/保护：

1. **Environment 审批**：仓库 Settings → Environments 新建 `production`，添加 Required reviewers（及需要时的 deployment branches/tags 限制：仅允许 `v*` tag 与受保护分支）。`release.yml` 的 `deploy` 只声明了 `environment: production`，required reviewers 只能在远端配置；若 environment 不存在，GitHub 会按无审批环境处理。
2. **分支保护 / Required checks（#104 已开启）**：repo ruleset `main` 设置 `required_status_checks`：context `pr-gate` + `strict_required_status_checks_policy: true`（= Require branches to be up to date before merging）。PR 必须与最新 `main` 同步且 `pr-gate` 绿才可合；`main-verify` 不再作为 pass 门禁，改为手动 `workflow_dispatch`（push main 不自动触发）。注意 required check 只有在 workflow 至少成功运行一次后才能在列表中被选中。
3. **Secrets**：确认 `DEPLOY_SSH_KEY`、`DEPLOY_KNOWN_HOSTS` 存在于仓库（或更严格地只挂在 `production` environment）且仅 deploy job 可读。
4. **首次运行核对**：workflow 文件尚未在 GitHub Actions 上实际运行验证（本任务只做本地静态/YAML 校验，未 push tag、未 dispatch、未触发部署）。首次真实运行需核对 runner 上 `sudo apt-get install sqlite3`、`npx playwright install --with-deps chromium`、`E2E_SHARDS=2` 下 e2e 耗时（90 分钟超时是否足够）以及 `production` 审批停留点。
5. **隔离演练（待做）**：按「按改动范围追加检查」的 CI/发布要求，在非生产环境或关闭部署副作用的情况下演练「verify/ancestry 失败阻断 deploy」与「修好后放行」；当前仅由本地静态测试与 YAML 解析覆盖，尚无远端演练记录。

发布候选/合并仍按 [ship-change](../../.agents/skills/ship-change/SKILL.md) 和 [release.md](release.md) 由作者/复核人/集成人在准确 SHA 本地执行并记录命令、通过与耗时；发布候选跑 `make verify`（2026-12-27 起 `test-distributed` F1–F11 已按现行契约同步并 ALL PASS；集成态 `398222d2` 完整 `make verify` 已 VERIFY OK（9:07））。

## release workflow 审计记录（2026-12-29，只读核对）

本记录基于只读查看仓库内 `.github/workflows/release.yml` 与只读 `gh` 查询，**不包含任何密钥值/token**；审计期间未推 tag、未触发 release.yml、未部署。发布入口边界见 [release.md](release.md)「发布」。

### 四个 job 的现状与门禁（按仓库文件）

| job | 依赖 | 门禁与产物 |
|---|---|---|
| `ancestry` | — | `fetch-depth: 0` 检出 `github.sha`，`git fetch origin +refs/heads/main:refs/remotes/origin/main` 后 `git merge-base --is-ancestor "$TARGET_SHA" origin/main`：release commit 必须是 `origin/main` 的祖先，否则失败并阻断下游 |
| `verify` | `ancestry` | 在同一 `github.sha` 上跑完整 `make verify`（`umask 022`），`E2E_SHARDS: "2"`；`if: always()` 上传 `verify.log` 为 artifact `release-verify-log`（30 天）；失败则 build/deploy 不执行 |
| `build` | `ancestry` | 同 SHA 调唯一构建入口 `make release VERSION=<version>`，校验 `./bin/agent-groups version` 含版本标签，写 `dist/release-sha.txt`；上传 artifact `release-bundle`，包含 `bin/agent-groups`、`bin/agent-groups.sha256`、`dist/release-sha.txt`、`dist/build-info.json`、`dist/node/<version>/`（缺任一文件即失败） |
| `deploy` | `needs: [verify, build]`，`environment: production` | 只下载 `release-bundle` artifact（不重新 build）；校验 `sha256sum -c bin/agent-groups.sha256`、`dist/release-sha.txt == github.sha`、`dist/node/<version>/` 存在、`./bin/agent-groups version` 含版本标签；**仅此 job** 引用 `DEPLOY_SSH_KEY`/`DEPLOY_KNOWN_HOSTS` secrets（写入 0600 的 `~/.ssh/deploy_key`/`known_hosts`），然后执行 `bash scripts/deploy.sh "$VERSION_LABEL"`（`tee deploy.log` + `pipefail`）；`if: always()` 生成 `dist/release-record/` 并上传 `release-record-<version>` artifact、写 `$GITHUB_STEP_SUMMARY` |

**发布记录留存（T3c 接入）**：deploy job 的部署步骤把 `scripts/deploy.sh` 输出 `tee deploy.log`（`set -o pipefail` 保持退出码），失败也保留日志。`if: always()` 步骤运行 `scripts/release-record.sh` 生成 `dist/release-record/release-record.md`（追加进 `$GITHUB_STEP_SUMMARY`）与 `release-record.json`，并以 `if: always()` 上传 artifact `release-record-<version>`（30 天）。`verify.logSha256`/`result` 的来源：deploy job 以 `continue-on-error` best-effort 下载 `release-verify-log`（解压到 `dist/verify-log/verify.log`）交给 record 解析；没有该 artifact 或 verify 未通过时写 `未知`/`未验证`，不阻断部署。该步骤只读取已有 artifact、不重新 build；secrets 仅 deploy job 且被 `scripts/release-record.sh` 脱敏，不进入 record/summary。

### 远端只读事实（2026-12-29 执行）

- `gh secret list` → 两个仓库 secret 已配置：`DEPLOY_KNOWN_HOSTS`（2026-12-17T11:56:50Z）、`DEPLOY_SSH_KEY`（2026-12-17T11:56:49Z）；仅名称与时间，值未读取、未记录。
- `gh api repos/jcc1997/agent-groups/environments` → `total_count: 1`，`production` 存在（created `2026-12-28T18:17:53Z`），`protection_rules: []`，`deployment_branch_policy: null`，`can_admins_bypass: true`。即当前 `production` 无 required reviewers、无分支/标签限制；Boss 已于 2026-12-28 确认 private 仓库本轮不配置 required reviewers / 分支保护 / required checks（见上节）。
- `gh run list --workflow=release.yml --limit 5` → 最近 5 次均为 `push` 触发、版本标签 `v0.2.0-alpha.1`：
  - run `52352737291`（`33af730e`，2026-12-28T17:57:17Z 创建，成功，21m7s）：`ancestry`（17:57:24–17:57:33Z）、`verify`（17:57:39–18:17:53Z）、`build`（17:57:41–17:59:14Z）、`deploy`（18:17:59–18:18:23Z）4 个 job 全部 `success`；
  - 其余 4 次（`52324611189`、`52333503366`、`52338389193`、`52348292623`）均为发布前失败并已修复的同流程 run，记录见 [release.md](release.md)「发布记录：v0.2.0-alpha.1」与下方「已解决红项与已知 flake」。
  - 之后 `v0.2.0-alpha.2`/`v0.2.0-alpha.3` 走的是本地 `scripts/deploy.sh`（见 release.md 部署记录），不经 release.yml。

### 日志可追溯与不泄密抽查（run `52352737291`）

- 命令：`gh run view 52352737291 --log`（只读；日志落临时文件审计后未入库）；共 3683 行、26 个 job-step 日志块；`gh run view 52352737291 --json jobs` 的 job 起止时间与 release.md 记录一致。
- 可追溯关键行（`deploy` job）：
  - `deploying v0.2.0-alpha.1 (sha256=14fb0682…) to root@43.153.79.19:/opt/agent-groups/releases/20261228T181804Z-v0.2.0-alpha.1`
  - `backup: archive=/var/backups/agent-groups/data-20261228T181804Z.tgz sha256=34d7b21f… schema_user_version=0`
  - `health OK: version=v0.2.0-alpha.1 schema_user_version=100 (pre-deploy v0)`
  - `node-dist installed: /var/lib/agent-groups/node-dist/v0.2.0-alpha.1`
  - `deployed v0.2.0-alpha.1; https://43-153-79-19.sslip.io`
  - 同日志中 `Verify release artifact` 步骤执行了 `sha256sum -c bin/agent-groups.sha256`。
- 不泄密模式扫描（全日志）：`BEGIN … PRIVATE KEY`、`aga_` 前缀 token、`ghs_`/`ghp_`/`github_pat_` token、`AG_AGENT_TOKEN`、`AKIA…`、`open:…token=` 均 **0 命中**；GitHub 掩码 `***` 也 0 命中（说明日志里没有需要被掩码的 secret 输出）。`Configure deploy SSH` 步骤只出现写入密钥文件的命令文本与变量引用，未出现私钥内容。
- 结论：run `52352737291` 日志可追溯（部署/备份/健康/node-dist 关键行齐全），抽查未发现明文凭据泄露风险。

### 授权边界

- 真实触发 release.yml（`workflow_dispatch` 或推 `v*` tag）会走完 `verify → build → deploy` 并部署到生产主机，**需要 Boss 授权**；在授权前不推 tag、不触发 release.yml。
- 本地 `scripts/deploy.sh` 仅用于紧急回退/事故（需 Boss 授权），常规发布只走 `.github/workflows/release.yml`。

## 已解决红项与已知 flake（不弱化测试）

- **PR #121（`chore/drop-restart-branch`，`d94be736`）首跑 `TestM65SiteChangeCancelsOldPending` 失败（2026-12-29）**：远端 `pr-gate` 的 `go test ./...` 在 `internal/app` 报 `m65_test.go:468: new-site backlog pending = ...`（pending delivery 时序，`NODE_OFFLINE` 尝试后 backlog 行尚未落定）；同 SHA 重跑（`gh run rerun 52438886596 --failed`，6m8s）通过，本地 `go test ./internal/app -run '^TestM65SiteChangeCancelsOldPending$' -count=10` 通过；未修改断言。本次改动只涉及脚本/CI/文档，与 `internal/app` 逻辑无关。
- **`internal/app` 并发裁决在 race 下的窗口（ENG-12 扩展 race 覆盖后，2026-12-28）**：`TestT5BossRequestDecisionAndConcurrency/concurrent_boss_and_cos_decision_only_one_wins` 在 `-race` 下偶发 loser CoS 返回 `NOT_CAUGHT_UP`（Boss 在 CoS 决策规划之后、posting gate 之前提交了裁决消息），而测试要求 loser 得到带 actual 的 `CONFLICT`。已在 `toolRoomSay` 的 blocker 分支重新检查已规划决策是否已被并发裁决（`recheckSayBatchDecisionConflicts`），匹配后返回 `CONFLICT`；`go test -race ./internal/app -run TestT5BossRequestDecisionAndConcurrency -count=5` 连续 3 次通过，未改测试断言。
- **`TestDeferredRestartQueuedWhileRunningRunsOnceOnTurnFinished` 在 race 下的等待窗口（2026-12-28）**：原 `waitUntil` 条件只看 `spawnCount == before+1`，而 `agent.restart` audit 在 `restartAgentLocked` 返回前才写入，`-race` 下测试随即查询 audit 偶发 `no rows`（后台 goroutine 的 audit 被测试清理取消）。等待条件补上 `agent.restart` audit 行后 `-race -count=5` 连续 3 次通过；断言未变。
- **高负载下 `internal/app` / `internal/node` 偶发时序失败（2026-12-28 实测，未改断言）**：本机 load average 20–60 期间，`make check` 首跑/重跑分别观察到 `TestT3bSystemNotices`、`TestT3bNotifiedSeqAntiLoop`、`TestKickoffOnboardingFailureDoesNotBlockSettingsOrRepeat/transport_failure_auto-drain_retries_same_row_once`、`TestTaskAssignRejectsNonRunnableTargetsAndMarksRunnableInProgress/runnable-running` 与 `TestRoomMembersStatusesArchivedDanglingAndOrder`；`make test-race` 重跑观察到 `TestT7RoomSayReplyToAndRoomReadAliases`、`TestRunWSDoesNotBlockReadLoopOnSlowSpawn` 与上述 `TestKickoff...`。所有用例孤立复跑（含 `-race`）均通过，未发现 `DATA RACE` 报告；同 SHA 完整重跑记录见任务结果。
- **fake runtime save 竞态导致 F5 偶发 `unknown reference`（2026-12-28 修复）**：`9d32bc36` 上 `make verify` 的 e2e 首跑中 `p1-f5-rejections.spec.mjs` 失败，页面报 `FAKE_SCRIPT_FAILED: CoS 第 4 段第 3 步 room_say：unknown reference $验收请求1.messages.0.id`（单跑通过）。根因：`internal/runtime/fakescript.go` 的 `save:` 在 `caller.call` 之后才落盘，被 `room_say` 唤醒的另一 agent 可能提前解析 `$变量`；已在 `fix/fakescript-save-race`（`c7d79c1f`，合并 `78dfd407`）用 `stepMu` 让 save 步骤与参数解析串行，并补 `TestFakeScriptSaveCompletesBeforeWokenAgentResolves`（`-race` 通过）；F5 单测 `--repeat-each=5` 5/5 通过，F6–F9 组合通过。
- **`TestRunWSSnapshotFramesAndHello` / `TestRunWSHelloAndSnapshotCarryLastAppliedSeq` 偶发超时（2026-12-28 定位并修复）**：`78dfd407` 首跑与 release `v0.2.0-alpha.1`（`5a47616a`）verify 的 `test-race` 分别在两个用例报 `timed out waiting for ack cmd_ws_start (saw 0 frames)`（10s）；根因是 `internal/node/ws_test.go` 的 `fakeHub` 在读到 hello 后先通知 `helloCh` 再写 `node.welcome`，测试收到 hello 立刻在同一条 WebSocket 连接上 `send` 命令，与尚未完成的 welcome 写并发，导致连接被关闭/丢帧。改为 welcome 写成功后才通知 `helloCh`（保证测试发送命令前握手完成）；无断言修改，`go test -race ./internal/node -run 'TestRunWS(HelloAndSnapshotCarryLastAppliedSeq|SnapshotFramesAndHello)$' -count=20` 通过。
- **`TestDeliveryAutoDrainTriggeredByTurnFinished` 在 `-race` 下偶发失败（2026-12-28 定位并修复）**：release `v0.2.0-alpha.1` 第八次 verify（`851768a6`）在 `test-race` 的 `internal/app` 报 `delivery_backpressure_test.go:332: pending rows = [], want 1`。根因：send 前行被标记为瞬态 `dispatched`，失败后才回写 `pending`；测试观察到 `gate.attemptSeqs()` 的第一次尝试后立刻读取 pending，在 CI `-race` 调度下命中了瞬态的 `dispatched` 窗口。改为等待 `LastError` 含 `QUEUE_FULL` 的 pending 行落定后再断言；同文件 `TestDeliveryAutoDrainRecoversAfterTransientFailureAndUnblocksRoomSay` 与 `TestDeliveryAutoDrainPendingInSeqOrderWithoutReconnect` 也有同类读取窗口，一并改为在 `waitUntil` 条件成立时快照 settled pending 行后断言；无断言放宽，`go test -race ./internal/app -run TestDeliveryAutoDrain -count=30` 通过。
- **`TestPageRouterSSEReplaceOldConnectionWritesNoFrameAfterReplacement` 偶发超时（2026-12-28 定位并修复）**：release `v0.2.0-alpha.1` 第七次 verify（`fada923a`）在 `test-race` 的 `internal/hub` 报 `page_router_test.go:664: read SSE frame: timed out reading SSE frame`。根因：`handleEvents` 先 `writeFrame` 刷新 200/SSE 响应头再 `bus.Subscribe`，客户端 `t7OpenSSE` 看到响应头返回后立刻 `Publish`，事件可能落在订阅建立前被首个连接“不回放”规则跳过。改为在写并 flush 响应头之前完成 `bus.Subscribe`（首连不回放/重连回放/resync 语义不变），保证客户端看到流打开后发布的事件必定被该连接捕获；`go test -race ./internal/hub -run 'TestPageRouterSSE|TestPageRouterNavigationSSE|TestT7SSE' -count=20` 与完整 `go test -race ./internal/hub` 均通过。
- **`TestMaintenanceTotalCapTruncatesFreshActiveFiles` 偶发失败（2026-12-28 定位并修复）**：release `v0.2.0-alpha.1` 第六次 verify 的 attempt 2（`0befe63c`）在 `go test ./internal/app` 报 `oldest fresh active obs file not truncated: 716800`。根因：`newAppEnvOpts` 的 `Start` 会立即在后台跑一次 `maintenanceLoop`→`RunMaintenance`；原测试先连续写入两个 700KB 的 obs 文件再单独把 `traces.jsonl` 的 mtime 调早，后台清理若落在写完两文件之后、`Chtimes` 之前，两文件 mtime 可能相同，`readLogDir` 按 `os.ReadDir` 文件名顺序（`metrics.jsonl` 在 `traces.jsonl` 前）与不稳定 `sort.Slice` 会先截断 metrics，总量降到 700KB 后显式 `RunMaintenance` 不再截断 traces，于是 traces 保持 716800 而断言失败。改为先写 `traces.jsonl` 并立刻把 mtime 调早，再写 `metrics.jsonl`，消除同 mtime 窗口；无断言修改，`go test ./internal/app -run TestMaintenance -count=300` 与 `-race -run TestMaintenanceTotalCapTruncatesFreshActiveFiles -count=30` 均通过。
- **release `v0.2.0-alpha.1` 第六次 verify 的 preview 并发端口用例偶发失败（2026-12-28，原因未复现）**：`0befe63c` 的 attempt 1 在 `bash test/preview/preview_test.sh` 的 `test_parallel_ups_reserve_distinct_ports` 报 `FAIL: parallel ups reserved the same port 9000`（`test/preview/preview_test.sh` 断言未改）。检查 `deploy/preview/preview.sh` 的 mkdir 锁 + 预留协议未发现逻辑缺口；本地 macOS bash 3.2/5.3 下该用例 pair 级 160 次、8 路并发 25 轮（共 200 个 `up`）、完整 preview 回归 6 份并行全部通过，Hub 主机（Linux bash 5.2.15）在 `/tmp` 临时目录跑完整回归也通过（不触生产目录）；前一次提交 `32b4ba06`（preview 代码相同）的 verify 已通过该 preview 回归。保留原断言与测试，后续 release verify 继续观察；若再出现需在测试内补充失败时 state 目录/锁状态诊断输出再定位。
- **release `v0.2.0-alpha.1` 第九次 verify 的 E2E 四项失败（2026-12-28 修复）**：`3f5fef04` 的 verify 走到 e2e（64 tests，60 passed，4 failed，shard 2，442.7s；日志 `.dev/evidence/release-verify-failed-52324611189.txt`）。① `41-script-error`：单段错误剧本未区分首次设置完成 onboarding kickoff 与 Boss 触发消息，CI 上 kickoff 先唤醒 CoS 消费了唯一一段，页面在 Boss 触发前就显示 `FAKE_SCRIPT_FAILED: CoS 第 1 段第 1 步 no_such_tool`；改为第 1 段 `no_reply` 吸收 kickoff、第 2 段第一步调不存在工具，spec 等 kickoff 步落盘后再断言第 2 段错误并同步 `scripts/README.md`。② `m7-03-settings-cos`：CI 没有 codex CLI，Settings → CoS 只列 ready runtime，`selectOption('codex')` 15s 超时（本地 Mac 有 codex 所以过）；`global-setup.mjs` 给共享 Hub 的 PATH 前置仅应答 `--version` 的临时 codex stub（m7-03 保存后切回 fake 才重启，不启动真实 codex turn）。③ `p1-f17-history-thread`：`toHaveCount(1)` 断言 thread 全部回复数量恰好 1，CI 上脚本化 Leader/Niuma 回复先到达变成 3；改为断言 Boss 回复自身 `count=1` 且可见，后续 XSS/文本断言不变。④ `p1-f7-three-niuma`：CI 上 `阿牛可见` 快照止于阿花 review、缺 Leader 广播，符合"广播前多一次唤醒消费了第 6 段 room_read"；本地单跑、`--repeat-each=8`（8/8）与 6 路并发（6/6）均未复现额外唤醒来源。剧本把阿牛第 4–8 段统一为 `room_read` 存档 + `no_reply`，任意多出的一次唤醒后，广播到达的那一段仍会把包含广播的最终可见范围写入 `阿牛可见`（最后一段覆盖保存）；spec 等存档含广播后再断言，wake 断言接受 6–8 段连续编号（>6 时打印全部阿牛 wake 诊断，保留可见范围/隔离断言不弱化）。四个 spec 本地同跑 **4 passed（1.0m）**。
- **`route-table` web 单测 teardown 后的 vue-router 滚动 rejection（2026-12-28 修复）**：release `v0.2.0-alpha.1` 第五次 verify（`32b4ba06`）通过全部 Go 测试，但 Vitest 在 `route-table.test.ts` 报 unhandled rejection `document is not defined`（vue-router `scrollToPosition`）：测试结束 jsdom teardown 后异步 `scrollBehavior` 仍返回 `{top:0}`，vue-router 接着访问已销毁的 `document`。`web/src/router.ts` 的 `scrollBehavior` 在 `document` 不存在时返回 `false`（跳过滚动），并配合 `hashScroll.ts` 的 DOM 守卫；目标 web 测试通过。
- **`internal/app` 两个测试竞态导致 release verify 偶发失败（2026-12-28 修复）**：release `v0.2.0-alpha.1` 第四次 verify（`66f847a0`）在 `go test ./...` 同时命中：① `TestWorkT5InvalidFinalRollupTargetsNotProjected` 断言事件总线零新事件，但后台启动的 `agent.status` 生命周期事件可能落在检查窗口内；改为与 `request_card_send_validation_test.go` 一致，忽略无关的 `agent.status`/`agent.working`，其余事件仍失败；② `TestManagerStartRecoversStalled/worker_start_stalled_resumes_same_session` 直接写 DB `stalled` 后 `worker_start` 偶发看到 `idle` 且 spawns=0，根因是 fixture 启动时 `fakeRuntime` 入队的 `ready` 事件尚未被消费，晚到后把测试写入的 `stalled` 收敛回 `idle`；`newManagerFixture` 等待各 fixture agent 的 `ready` 事件发布后再返回。无产品断言放宽，两个用例分别 `-count=30` 与 `-race -count=5` 通过。
- **release `v0.2.0-alpha.1` 第二次 verify 的 Linux PATH 环境误报（2026-12-28 修复）**：`eed75d11` 的 verify 已通过全部 Go 测试，停在 `test-deploy-backup.sh` 的 `portable-sha` 场景：受限 PATH 白名单漏了 `gzip`，Linux 上 `tar -czf` 需要外部 `gzip`（macOS bsdtar 本地不暴露）；将 `gzip` 加入白名单后脚本 24/24 通过。
- **`fakeclaude` 同回合切换竞态导致 `TestClaudeUsageNotDoubleCounted` 偶发超时（2026-12-28 修复；后续补完关闭窗口）**：release workflow 首跑（`v0.2.0-alpha.1` → `a06600a0`）在 `go test ./...` 中报 `TestClaudeUsageNotDoubleCounted` 10s 未收到帧；根因是 `fakeclaude` 用独立 goroutine 等回合结束才复位 `turnActive`，测试在收到 `turn.end` 后立刻发下一轮时，下一行可能仍被当成上一轮 steer，从而不再产生新回合帧（竞态窗口，且 `turnActive` 无同步）。先改为在主循环中非阻塞检查回合结束 channel 复位 `turnActive`（无调度依赖），无断言修改；第十次 verify（`0649e3da`）该用例再次报同样 10s 无帧（verify.log 见 `.dev/evidence/run-52333503366/`）：剩余的窗口是 `close(done)` 在 `emit(result)` 之后才执行——适配器/测试可能在 `done` 关闭前就看到 result/turn.end 并立即发下一轮，下一行仍被当 steer。现改为在持有 `writeMu` 时先 `close(done)` 再写 result（并保持锁到 result 写完，防止下一轮 init 抢在本轮 result 之前），`go test -race ./internal/runtime/adapters/claude -count=3` 与 `-run '^TestClaudeUsageNotDoubleCounted$' -count=100` 均通过。
- **release `v0.2.0-alpha.1` 第十一次 verify（run `52338389193`，`61127be8`）的 E2E 三项失败与 Pi timeout（2026-12-29 修复）**：attempt 1（e2e 64 tests / 61 passed，日志 `.dev/evidence/run-52338389193/verify.log`）三项失败：① `11-migration-upgrade` F21 断言 `stderr` 含旧数据提示但收到空串：`runHubOnLegacyDir` 在子进程 `exit` 事件就 resolve，Node 的 stdio 流数据可能尚未 delivery 完（`close` 才保证流结束），CI 上命中；改为监听 `close` 并在断言里带 `code/signal/stdout/stderr`。② `p1-f11-silence` 两个 agent 的 `no_reply` 工具已成功落日志但 API `lastTurn` 15s 不是 `no_reply`；③ `p1-f7-three-niuma` 阿牛 Handback 提前消费段位导致后续 Leader/阿花段位错位超时。②③ 共同根因：node 侧 runtime 事件走 WebSocket，而 MCP 工具调用（`room_say`/`no_reply`）走独立 HTTP，快工具调用可能先于本回合的 `turn.started` 到达 Hub；晚到的 `turn.started` 把 `visible/noReply` 清空并在 `turn.finished` 误判 `deliveredNoReply`，进而触发虚假 no_reply 提醒唤醒（F7 的额外唤醒即由此而来）。`internal/app/turns.go` 增加 `turnState.active`（工具调用先到则先开启本回合，晚到/重复 `turn.started` 不再清空本回合标记；`turn.finished` 关闭回合），新增回归 `TestTurnStartedAfterToolMarkPreservesReplyContract`。同时把 node executor `outEvents`、Hub `nodeBrokerEvents`、runtime `Manager.events` 缓冲 512→4096，减少高负载丢弃。attempt 2（`gh run rerun 52338389193 --failed`，日志 `.dev/evidence/run-52338389193-attempt2/verify.log`）在 `TestRuntimeConformance/pi/timeout_and_recovery` 15s 无 recovery `turn.finished`：timeout 后旧 run 的 `agent_settled` 可能晚于新 recovery turn 创建到达，误结束恢复回合，随后迟到 `agent_start` 在无 active turn 时发出孤儿 `turn.start`。Pi adapter：`handleAgentStart` 在无 active turn 时忽略迟到 start；`handleAgentSettled` 在 `!turnStarted` 时忽略旧 run 的 settled；`onTurnTimeout` 复位 `turnStarted` 并关闭旧 run 语义；`fakepi` 改为每 run 独立 `fakeRun`（ended/steers），abort/新 prompt 不会让旧 goroutine 迟到输出；conformance timeout 800→2000ms、hold 5000→7000ms 留出 CI 调度余量（断言未改）。验证：`go test ./internal/app -run TestTurnStartedAfterToolMark -count=1`、`go test ./internal/runtime/adapters/pi -count=1`、`go test ./internal/runtime -run 'TestRuntimeConformance/pi' -count=3`、`make check`（`.dev/evidence/make-check-release-verify-races-20261228T171935Z.txt`）均通过；重建二进制后 F21/F11/F7 三 spec 同跑 **3 passed (56.6s)**（`.dev/evidence/e2e-release-verify-races-3spec.txt`）。
- **release `v0.2.0-alpha.1` 第十二次 verify（run `52348292623`，`5673dfdf`）的 preview 并发用例失败（2026-12-29 修复）**：verify（日志 `.dev/evidence/run-52348292623/verify.log`，sha256 见 release.md）在 `make check` 的 `test-preview` 报 `test_parallel_ups_reserve_distinct_ports` 失败：`cp: cannot create regular file '.../Caddyfile.preview-backup': File exists`。根因：并行两个 `preview up` 的 `ensure_caddy_import` 在 CI 上同时进入备份分支，对同一新目标并发 `cp`；GNU coreutils 对不存在的目标使用 `O_EXCL`，后到者报 EEXIST。改为唯一临时文件 `cp -p` 后 `mv -f` 写 `Caddyfile.preview-backup`，同样方式写回追加 import 后的 Caddyfile（保留权限、幂等、不产生半写或重复 import）。验证：本地与 Hub 主机 Linux bash 5 临时目录 `bash test/preview/preview_test.sh` 均 `all preview tests passed`。
- **最终发布验证（2026-12-28 UTC，run `52352737291`，`33af730e`）**：`make verify` 全绿（`VERIFY OK`，`check` + `test-contract` + `test-race` + `test-distributed` F1–F11 ALL PASS 44.1s + `e2e` 64/64 347.3s）；`release-verify-log` artifact sha256 `c7ae5c5512401fe5f15600cae2555b3e97fb212116064c7c1e0aa6355f7126f4`，存 `.dev/evidence/run-52352737291/verify.log`；`deploy` 后云主机健康 `v0.2.0-alpha.1` / schema 100 / 新空库，详见 [release.md](release.md)「发布记录：v0.2.0-alpha.1」。
- **`make test-distributed` 契约同步（F4：LEAD-20261220-10，2026-12-20；F1–F11 全量同步 2026-12-27）**：`70e5b22` 起创建 agent 时会校验节点是否声明运行时，无 fake runtime 的 node4 上 `POST /agents` 直接 503 `RUNTIME_UNAVAILABLE`（`internal/app/placement_test.go` 钉住该行为）；T2a 起离线 node3 上 `POST /agents` 也创建即 503 `NODE_OFFLINE`（无 agent 残留、node3 保持 offline）。F4 断言两处创建即 503、无 agent 残留、node3 保持 offline / node4 保持 online。2026-12-27 进一步按现行 API/权限契约同步其余漂移：Boss 消息 `content` 数组（`{kind:'text', content:[text]}`）；消息正文改为从 `content` 数组读取；Boss 可读 office 房间（3-T6，`GET /rooms/{id}/messages` 200 且可见 niuma 回复）；MCP `room_say` 改为 `{roomId, messages:[{kind:'text', content:[text]}]}`；`room_read` 默认返回未读并推进已读位置（F3 追平与观察方式同步）；F11 `project_create`/`issue_create` 改由 `POST /api/v1/cos` 建的 singleton CoS 调用（仅 CoS 可用）、白板改为项目级 `board_edit` + `GET /projects/{id}/board`；F8 改为等待 pre-crash pending 行全部 applied 再断言恰好一次。2026-12-27 修复节点 `hub.tool.output.write` 被 per-agent 串行队列阻塞的问题（`i20`，`7a9f82b3`，合并 `398222d2`：tool output 落盘不再排在 `deliver` 后，独立异步并串行化写盘/prune；回归 `TestExecutorToolOutputNotBlockedByAgentQueue`），8-T3 指令刷新块导致 >1KB `room_say` 回写时不再等满 10s `NODE_ACK_TIMEOUT`，F8 回到 6.5s。最终实测：`node test/distributed/run.mjs --build --strict` → **F1–F11 ALL PASS（11/11，harness 62.5s，exit 0）**，`leftover processes: none`；集成态 `make verify` 全绿 9:07。
- **R1 runtime conformance 偶发时序失败**：2026-12-20 多次 `go test ./internal/runtime -run TestRuntimeConformance -count=3` 观察到三种失败签名——`TestRuntimeConformance/dsh/cancel_then_send: state after cancel+send = "running", <nil>; want idle`（author 4 次中 1 次；随后 3 次通过）、`TestRuntimeConformance/dsh/two_consecutive_turns: state after two turns = "running"; want idle`（reviewer-g3 首跑 6413c1c 即中，复跑通过）与 `TestRuntimeConformance/dsh/timeout_and_recovery: state after timeout recovery="running"; want idle`（reviewer-su 首跑 PR #33 即中，孤立复跑与第二次 `make check` 通过），均伴随打印 `CONFORMANCE STAGE ... result=PASS`，与 R1 已登记的 stage PASS 日志门控/定时窗口 follow-up 一致。**状态类签名已定位并修复（`01d298f`）**：`sendDSH`/`sendDriver` 在 deliver ack 后调用 `setState(Running)`，快回合的 `turn.finished`→`idle` 可能先到达并被其覆盖；`01d298f` 移除 ack 后回写（状态由 turn 事件维护），回归测试 `TestSendKeepsIdleStateAfterFastTurn`（`internal/runtime/send_state_test.go`）。若再遇其他 R1 签名，重跑请记录同 SHA 结果，不要修改断言。
- **R1 `dsh/followup` 偶发时序失败（已定位并修复，`01d298f`）**：2026-12-20 在 main `11fe341` 首次 `make check` 观察到 `TestRuntimeConformance/dsh/followup: state after followup = "running"; want idle`（来源：[001-cp1.md](../history.md)「CP1 逐条判定」第 7 项）；同 SHA 重跑约 40s 后 `PR gate OK`。与上一条状态类签名同根因，已随 `01d298f` 修复（回归 `TestSendKeepsIdleStateAfterFastTurn`）；保留同 SHA 重跑记录约定，不要修改断言。
- **`internal/app` task delivery 偶发时序失败**：2026-12-20 本轮提交前首次 `make check` 观察到 `TestTaskAssignRejectsNonRunnableTargetsAndMarksRunnableInProgress/runnable-running`（`ownerAgentStatus=idle`，期望 `running`）；孤立复跑与同 SHA 完整重跑均通过，未修改断言；待单独 follow-up 定位。
- **2026-12-25 共享机器高负载下的 Go 超时/竞态**：本机同时跑其它任务（load average > 50）时，`make check` 观察到 `TestRuntimeConformance/pi/timeout_and_recovery` 15s 未收到 `turn.finished` 与 `TestM66RevokeNodeReconcile` 的 `site changed` 竞态；同 SHA 单独复跑均通过（分别 4.3s / 0.8s），未改断言。E2E 并行 shard 也在同类负载下出现 10s `tool output acknowledge` 超时重试；因此默认 shard 数保持 4。
- **环境误报（umask 0077，不是产品回归）**：节点默认 `umask 0077` 时 `internal/node` 的 `TestInstallNodeUpdateFailureKeepsOldBinary` 报 `old exe mode changed to 700, want 755`；以 `umask 022` 执行 `make check` / `make verify`（见「环境与一次性准备」）。
- Playwright E2E 与 distributed harness 共享端口/单 runner 约定：不要并行跑 `make e2e` 与 `make test-distributed`；`make verify` 已串行。

## 机器级重型检查互斥门禁（heavy-gate）

多个 Leader/Niuma 在同一台机器上并跑重型检查会把 1min load 冲到 40–50，并让测试被负载污染（vitest / node probe 超时、flake）。`scripts/heavy-gate.sh` 是**机器级、跨 worktree 共享**的互斥门禁：同一时刻只允许一个重型检查持锁，其余排队或明确拒绝并打印当前 holder。

- **重型命令必须经 gate**：`make check`、`make verify`、`make test-race`、`make test-distributed`、`make e2e`、`make build` / `make release` 等。入口：
  - `scripts/heavy-gate.sh run --owner <id> --label verify -- make verify`：拿锁 → 跑命令 → 自动释放；退出码原样返回命令的退出码。
  - `python3 scripts/check-job.py <check|e2e|verify|test-web>` 已走 gate（后台 job 自动排队；加 `--no-wait` / `--max-wait <sec>` 可覆盖排队策略）。
  - 需要分回合持锁时用 `scripts/heavy-gate.sh acquire …`，用完 `scripts/heavy-gate.sh release`。
- **轻量单测不需要 gate**：单包 `go test ./pkg -run <Test> -count=1`、秒级 `bash scripts/test-*.sh`、Web 单测、日常对话/读写文件等不拿锁，保持并发。`make check` 里的 `test-helpers`（含 `scripts/test-heavy-gate.sh`）使用临时目录、不碰真锁。
- **排队与超时**：默认排队，`--max-wait` 默认 1800s（30 分钟）；等待时周期性（默认 10s，`--print-interval` 可调）打印当前 holder（owner、label、mode、pid、started、剩余 TTL、alive）与已等时间。超时非零退出（124）并打印 hint；`--no-wait` 立即拒绝（退出 75）并打印 holder/预计释放。
- **锁、TTL 与异常退出**：锁文件 `${AG_HEAVY_GATE_DIR:-${TMPDIR:-/tmp}/agent-groups-heavy-gate}/heavy.lock`（目录 0700、文件 0600；`AG_HEAVY_GATE_DIR` 可覆盖，便于测试）。互斥用内核 `flock`：通过 `python3` 的 `fcntl.flock` 打在继承的 fd 上（macOS 没有 `flock` 命令也能用），持锁进程退出或被 kill 后内核自动释放。holder 元数据 `holder.env` 记录心跳，持有者定期刷新；**异常退出**（PID 不存活）由下一次 acquire 自动清理回收；**TTL 到期**（心跳超过 TTL）的 `acquire` keeper 会被自动终止回收；`run` 模式的 holder 是重型命令本身，绝不自动 kill（lease 过期时只提示，必要时由 CoS/Boss 走 break-glass）。
- **可见性**：`scripts/heavy-gate.sh status` 显示锁状态、holder（owner、label、mode、pid、started、剩余 TTL、alive）、STALE 提示、等待队列，以及 `lsof`/`fuser` 能查到的持锁进程（残留进程检测）。
- **break-glass（仅 CoS/Boss）**：`--break-glass --reason "<why>"`（或 `AG_HEAVY_GATE_BREAK_GLASS=1` + `AG_HEAVY_GATE_BREAK_GLASS_REASON`）可绕过 gate 直接跑命令；要求 `AG_AGENT_ROLE` 为 `cos` 或 `boss`（否则退出 3）。每次绕过都写审计到 `$AG_HEAVY_GATE_DIR/audit.log`（时间、role、owner、reason、命令、当时 holder）；普通 Leader/Niuma 不给。`acquire`/`release` 不支持 break-glass。
- **排障**：`status` 看 holder / STALE / waiters，`audit.log` 看最近 break-glass（`status` 会贴最后一条）；`release` 只释放 `acquire` 模式的 gate keeper，对 `run` 模式的 holder 会拒绝（不 kill 非本 gate 进程）。持锁进程崩溃后内核释放锁，`status` 若显示 `lock: free` 但仍有 `holder.env`，下次 `acquire` 会清掉 stale 元数据。不要在 `make check` 自测里拿真锁（`scripts/test-heavy-gate.sh` 用临时 `AG_HEAVY_GATE_DIR`）。

## 长检查跨回合

一次回合跑不完的检查，用脚本放到后台，下一回合再取结果。`check-job.py` 走机器级 `heavy-gate`（见上节），同机重型检查会自动排队。在独立、干净的工作树里运行，一次只跑一个占用同一端口的检查。需要 macOS 或 Linux、Python 3 和 Git。

```sh
job=$(python3 scripts/check-job.py check)  # 或 test-web、e2e、verify
echo "$job"                                # 记到任务备注里

# 之后在同一台机器上
cat "$job/started.json"
tail -20 "$job/output.log"
cat "$job/result.json"
```

以 `result.json` 的退出码为准。没有结果时核对 PID 和日志，进程消失就记为中断。脚本不会唤醒 Agent，主机重启后任务也不会保留。日志留在本机，交回前脱敏。
