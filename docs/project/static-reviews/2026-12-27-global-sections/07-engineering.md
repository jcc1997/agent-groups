# 07 项目工程 / DevOps / CI-CD 静态 review

基线：只读 worktree `.worktrees/issue-10-integration`，commit `ce38abc4`（2026-12-27）。范围：Makefile、`scripts/dev/**`、`scripts/deploy.sh`、`scripts/build-node-dist.sh`、`scripts/check-job.py`、`deploy/**`、`test/e2e/**`、`test/distributed/**`、`test/preview/**`、`test/architecture/**`、`test/eval/**`、`.github/**`、`docs/engineering/**`、`docs/README.md`、`README.md`、`SECURITY.md`、`docs/project/playbook.md`、`.agents/skills/{bootstrap,ship-change}/`、`.gitignore`、schema 迁移流程，以及只读观察 `.dev/acceptance-feedback/**` 与 `docs/project/trials/**`。

## 覆盖范围与方法

- **读代码/脚本**：逐行读 Makefile、`.github/workflows/release.yml`、`scripts/` 下发布与开发脚本、`deploy/` 下 systemd/Caddy/Docker/preview 工具链、`test/e2e/`（Playwright 配置、shards runner、global setup/teardown、fixtures、scripts README）、`test/distributed/` harness 与 README、`test/preview/preview_test.sh`、`test/architecture/README.md`、`test/eval/frame-v0/`、`internal/infra/sqlite/db.go` 与迁移测试、`internal/nodedist/**`、`deploy/preview/**`。
- **文档与流程一致性**：对照 `docs/engineering/ci.md`、`docs/engineering/release.md`、`docs/README.md`、`README.md`、`SECURITY.md`、`docs/project/playbook.md`、`AGENTS.md`、`.agents/skills/{bootstrap,ship-change}/`、`docs/project/trials/*.md`、`docs/project/static-reviews/2026-12-27-agent-surface.md`。
- **轻量验证（只读）**：`make -n check` / `make -n verify`；检查 `.github/workflows/release.yml` 触发与 shell 插值；`git check-ref-format` 验证合法 tag 可含 `$(...)`；统计核心目录实数（49 个 e2e spec / 64 个 test，与 ci.md 一致）；本地 Markdown 链接检查（关键文档 0 断链）；确认 `git ls-files` 未跟踪 e2e `.tmp`/`node-results`/`node_modules`/`.dev`/`bin`；查看当前 `.dev/acceptance-feedback/server.mjs`（只读，未启动、未写入）。
- **未做**：未运行完整 `make check` / `make verify` / `make e2e` / `make test-distributed`（按要求只做静态与轻量检查）；未执行任何部署、SSH、Docker、release 或 push；未修改基线任何文件；未接触 `~/.agent-groups`。

## 发现清单

### ENG-01 [P0 阻塞发布] release.yml 在校验前把 tag/输入直接插值进 `run:` shell，存在命令注入与部署私钥泄露

- **证据**：
  - `.github/workflows/release.yml:47-58`：`V="${{ inputs.version }}"` / `V="${{ github.ref_name }}"` 直接写在 `run:` 脚本里，**之后**才用 `case` 做字符集校验。
  - `.github/workflows/release.yml:76-94`：同一 job 随后写入 `DEPLOY_SSH_KEY` 到 `~/.ssh/deploy_key` 并执行 `bash scripts/deploy.sh`。
  - git 本身允许 tag 名含 `$()` 与反引号：`git check-ref-format 'refs/tags/v$(id)'` 与 ``refs/tags/v`id` `` 均合法，因此 `push: tags: 'v*'` 可注入；`workflow_dispatch` 的 `inputs.version` 更是任意字符串。
- **风险/影响**：拥有 tag push 权限的协作者（或任何能触发手动 dispatch 的写权限用户）可用 tag 名在 runner 上执行任意 shell。注入发生在写 deploy key 之前，但脚本可改写后续步骤会执行的 `scripts/deploy.sh`/`ssh`/`scp`、设置 `$GITHUB_ENV`/`$GITHUB_PATH`，或后台驻留进程在后续步骤读取 `~/.ssh/deploy_key`，导致以 root 部署到生产主机的 SSH 私钥被窃取，甚至直接以生产凭据横向操作。
- **建议**：把不可信输入通过 `env:` 传给步骤（例如 `VERSION_INPUT: ${{ github.ref_name || inputs.version }}`），在 shell 里用 `"$VERSION_INPUT"` 并先校验再使用，绝不在 `run:` 中直接插值 `github.*` / `inputs.*`；部署步骤使用最小权限、独立 job，并给生产部署加 environment 保护（见 ENG-02）。校验后输出到 `$GITHUB_OUTPUT` 的值只含白名单字符，后续引用可保留。
- **confidence**：高

### ENG-02 [P1 发布前应修] 发布流程可在没有 verify/分支追溯/审批的情况下把任意提交部署到生产，且 PR/main 自动 CI 仍缺失

- **证据**：
  - `.github/workflows/release.yml:3-12`：`push: tags: ["v*"]` 与任意 ref 的 `workflow_dispatch` 均直接进入部署 job；无 `environment:`、无 required reviewers、无分支/tag 归属校验。
  - `.github/workflows/release.yml:60-74`：只跑 `make check` 和 `make build` + `version` 校验；**不跑** `make verify` / `test-contract` / `test-race` / `test-distributed` / `make e2e`，也未校验当前提交在 `origin/restart`/`origin/main` 上。
  - `docs/engineering/ci.md:135-140` 自述：仓库只有 `release.yml`，**G1 `.github/workflows/ci.yml` 尚未实现**，无 PR/main 自动 CI、无 required checks/分支保护；"release.yml 接入 make verify / 同 SHA 门禁与失败阻断下游发布"仍列为剩余工作。
- **风险/影响**：任何有 tag 权限的人可以从任意分支/tag 把未经过 verify（甚至未合并）的提交直接发布到生产 `root` 主机；合并到主干的质量只能依赖人工在本地运行 `make check`，G2 架构边界、race、distributed、e2e 回归在合并时完全不可见，违约会直接进入发布候选。发布记录声称的"发布候选跑 make verify"无流水线强制，也没有产出的同 SHA 证据 artifact。
- **建议**：先落地 `ci.yml`：PR 跑 `make check` + 架构契约（可加核心 e2e），主干合并后跑完整 `make verify` 或 e2e/distributed；release job 改为 `needs` 一个针对同一 SHA 的 verify job 或消费其产物，部署前断言 tag 指向受保护分支的祖先；配置 GitHub Environment 审批与 required checks，并把 verify 日志/摘要作为 artifact 留存。
- **confidence**：高

### ENG-03 [P1 发布前应修] 健康检查失败时只回滚二进制，不回滚已前向迁移的数据；回滚后的旧二进制会拒绝新 schema

- **证据**：
  - `scripts/deploy.sh:49-76`：记录 `prev` 符号链接、切换 `current`、重启 systemd、轮询 `/api/v1/health`；失败时只 `ln -sfn "$prev" "$CURRENT"` 再 restart，**没有**恢复预部署数据备份，也没有判断新版本是否已经迁移 schema。
  - `internal/infra/sqlite/db.go:88-92`：发布后迁移约定为向 `migrations` 追加 v101…；`internal/infra/sqlite/db.go:143-149`：旧二进制打开 "newer than supported" 的数据库会直接报错拒绝启动（`CheckDataDir` 亦先拒绝，见 `version_test.go:242-300`）。
  - `docs/engineering/release.md:18-20` 自己要求"数据不兼容：先停止写入，交 Boss 决定，不直接覆盖数据库"，与脚本自动回滚二进制的行为不一致。
- **风险/影响**：一旦发布包含首个 post-release migration（v101），新版本启动完成迁移后若健康检查失败（或重启后 `/health` 版本不匹配），脚本自动切回旧版；旧版打开 v101 数据库失败退出，systemd 反复重启失败，生产从"新版本健康失败"变成"新旧都不能启动"的完全不可用，且仍需人工介入恢复备份。节点分布上传失败（`deploy.sh:90-131`）发生在主二进制已切换之后，也会让流水线红但生产已变更，回滚语义不清。
- **建议**：部署前记录当前数据目录的 `user_version`（或只对无迁移版本允许自动回滚）；健康检查失败时先查 schema 是否变化，若已迁移则**停止自动回滚**并输出明确人工/恢复指引（或仅在明确授权下恢复备份 + 旧二进制）；把"回滚 = 二进制回滚或备份恢复"的决策写进脚本与 `release.md`；node-dist 上传失败应显式标注主二进制已上线，并提供补偿步骤或先行上传。
- **confidence**：高

### ENG-04 [P1 发布前应修] 部署前备份是运行中 SQLite+WAL 的非一致性 tar，且备份目录/文件默认权限可被本机其他用户读取

- **证据**：
  - `scripts/deploy.sh:35`：在 hub 仍运行时直接 `tar -C ... -czf '/var/backups/agent-groups/data-${STAMP}.tgz'` 整个 `DATA_DIR`；没有停服务、`PRAGMA wal_checkpoint`、`sqlite3 .backup` 或 `VACUUM INTO`。
  - `internal/infra/sqlite/db.go:42-46`：数据库以 `journal_mode(WAL)` 运行；在线拷贝 `hub.db` 与 `-wal`/`-shm` 不是原子快照，可能得到撕裂页或缺失已提交事务。
  - `scripts/deploy.sh:35` 只对 `DATA_DIR` 做了 `chmod 700`，没有对 `/var/backups/agent-groups` 设 700、没有 `umask 077`、也没有对生成的 `.tgz` `chmod 600`；默认 umask 022 下备份文件为 0644、目录 0755，内含 `hub.db`、`agents/*.json`（agent token）、消息、知识与 `config.toml`。
  - `SECURITY.md:12` 承认"同机、最近 10 份；没有异地或周期备份，恢复为手工步骤"；仓库没有恢复脚本或恢复演练测试（`docs/engineering/release.md:8` 只写"确认备份能恢复"）。
- **风险/影响**：部署前备份本应是回滚保险，但非一致性 tar 可能在真正恢复时才暴露损坏，直接导致无法回退；同机备份且无验证无演练，磁盘故障/误删即丢；备份文件可被主机上任意本地用户读取，泄露全部 Hub 数据与 token 哈希/agent token。`tar` 失败虽会阻断部署（`set -euo pipefail`），但成功也不代表可恢复。
- **建议**：备份前短暂停写或使用 SQLite 在线备份 API / `sqlite3 "$DATA_DIR/hub.db" ".backup ..."` + 文件目录一致快照；`umask 077`，备份目录 0700、文件 0600，或加密备份；每次备份生成 sha256 并写入日志；提供并测试 `restore` 脚本/演练（至少在发布候选 checklist 中做一次恢复验证）；增加夜间/周期备份与异地副本。
- **confidence**：高（一致性与权限均来自脚本现状；默认权限取决于远端 umask，Linux root 通常为 022）

### ENG-05 [P1 发布前应修] 从干净机器无法按文档完成安装/升级/备份恢复/凭据注入：release.md 只有原则，没有可执行 runbook

- **证据**：
  - `docs/engineering/release.md:1-31`：全篇是原则性 4 步（定版本/定退路/拿授权/发布后核对），没有具体命令、备份恢复步骤、首次主机准备、回滚数据步骤、发布检查表/签字模板。
  - `scripts/deploy.sh:5-7` 前置条件写"systemd unit already installed on the host (`deploy/agent-groups-hub.service`)"，但仓库没有任何从干净主机安装 unit/Caddy/目录/密钥/首次启动的文档；`SECURITY.md:9` 只说"参考 `scripts/deploy.sh` 和 `deploy/`"。
  - `deploy/agent-groups-hub.service:6-15`：没有 `EnvironmentFile=`；`SECURITY.md:17` 明确 provider key/agent token"只经 env 或 0600 文件注入"，T3 记录也说明真实 OpenCode 运行需要 `OPENCODE_API_KEY` 注入 hub/node 进程（`docs/project/trials/2026-12-27-t3.md` 环境/模型结论段），但没有文档说明生产 systemd 如何安全提供并轮换这些凭据。
  - `README.md:20-32` 仅覆盖开发构建（`make build`），版本说明只留下"没有 LICENSE"的提示；没有安装、升级、备份、恢复、卸载说明。
- **风险/影响**：新操作者或新机器上只能靠口口相传拼装步骤；升级/恢复在没有命令与演练时容易误操作（直接覆盖 DB、漏放 systemd drop-in、把密钥写进 repo）；凭据可能被迫写进 unit 文件或 shell history；发布准备在"干净机器按文档重做一遍"这一关不通过。
- **建议**：补一份可复制的运维 runbook（可作为 `docs/engineering/runbook.md` 或在 release.md 内扩写）：主机前置、专用非 root 用户 + `/etc/agent-groups/env`（0600）+ systemd `EnvironmentFile`、首次启动拿 token、Caddy/TLS、备份/恢复/校验、升级与回滚决策树、节点升级、卸载与数据保留；配一页 release checklist（版本、SHA、verify 证据、备份校验、回退人、发布后核对项）。同时补 LICENSE（见 ENG-14）。
- **confidence**：高

### ENG-06 [P2 后续改进] 真实 runtime smoke 全部默认 skip，发布门禁仅覆盖 fake runtime，没有强制记录真实两轮证据的检查点

- **证据**：
  - `docs/engineering/ci.md:75`：`test-race` 中需要真实 vendor CLI 的 smoke 默认 `t.Skip`（`AG_RUN_REAL_DRIVER_INTEGRATION=1`、`AG_RUN_DSH_INTEGRATION=1`、`OPENCODE_REAL_TEST=1`），"不属于确定性门禁、不计为通过"；`ci.md:107` 重申。
  - `test/e2e/global-setup.mjs:93-101` 设置 `AG_E2E_FAKE_RUNTIME: '1'`；`test/distributed/run.mjs:236` 同样强制 fake runtime；`make verify`（`Makefile:81-87`）没有真实 runtime 环节。
  - `docs/engineering/release.md:7` 仅写"真实环境里测不到的逐条列出"，没有"每个改动过的 runtime 必须附真实两轮记录"的硬性检查表；唯一真实长流程证据是手工 T3 记录，脚本在 `/tmp`（见 ENG-10）。
- **风险/影响**：真实 CLI 版本变化、鉴权/模型不可用、permission 协议漂移、驱动进入真实环境后的兼容问题，在 `make verify` 全绿时完全不可见；发布候选可能在没有对受影响 runtime 做任何真实两轮验证的情况下被放行，直到生产首次被用户撞上。
- **建议**：在发布检查表加入"若本候选改动了 runtime/adapter/提示词/permission，则按 `docs/runtime-integration-standard.md` 附上各受影响 runtime 的两轮+重启恢复记录（SHA、版本、脱敏日志位置）"；把真实 smoke 做成带独立凭据与成本的按需 job（`workflow_dispatch`/nightly）或 release candidate 脚本，结果作为发布 artifact；未做某项必须显式列出并由授权人确认。
- **confidence**：高

### ENG-07 [P2 后续改进] 发布构建不可复现/与本地 helper 不一致；deploy.sh 还依赖 macOS 不存在的 `sha256sum`

- **证据**：
  - `Makefile:12-13`：`build` 未指定 `GOOS/GOARCH/CGO_ENABLED/-trimpath`；`Makefile:17-18` 的 `build-linux` 才使用 `GOOS=linux GOARCH=amd64 CGO_ENABLED=0`，注释还说"CI (ubuntu-latest) 可以 `make build` 直接"（`Makefile:15-16`）。
  - `.github/workflows/release.yml:63-64` 在 `ubuntu-latest` 执行 `make build`，默认 `CGO_ENABLED=1` 且架构依赖 runner；`scripts/build-node-dist.sh:48-50` 则跨平台 `-s -w` 构建；同一版本主二进制与 node 二进制构建标志不同。
  - `.github/workflows/release.yml:28-41`：`pnpm/action-setup` 指定浮动 `"10"`，`setup-node` 只指定 `"24"`，actions 只锁 major tag（`@v4/@v5`）；`web/package.json` 没有 `packageManager`/`engines`，而 `scripts/dev/task-new.sh:41,63` 硬编码 pnpm `10.18.3` 与 Node `v24.22.3`。
  - `scripts/deploy.sh:32` 直接调用 `sha256sum`；macOS 默认只有 `shasum -a 256`（`deploy/preview/preview.sh:102-108` 已做兼容封装），而仓库主开发机是 macOS，`release.md:3` 指引直接使用 `scripts/deploy.sh`。
- **风险/影响**：同一 SHA 在不同机器/runner 可能产出不同二进制（尤其 cgo 动态链接 glibc，部署到较旧 Linux 可能启动失败；runner 架构变化会静默产出 arm64）；本地按文档在 macOS 执行 deploy.sh 会在第一行 `sha256sum` 失败；浮动 action/包管理器版本使发布不可重复、供应链风险增大。
- **建议**：Makefile 收敛单一 release 构建入口（显式 `GOOS/GOARCH/CGO_ENABLED=0`、`-trimpath`、记录 `go version`/`go env`），主二进制与 node-dist 共用 ldflags 约定；release workflow 使用该入口并上传校验和/构建元数据；actions 锁 commit SHA，pnpm/Node 版本与 `packageManager`/`.nvmrc` 对齐并锁定；deploy.sh 复用 preview.sh 的 sha256 兼容函数或使用 Go 计算。
- **confidence**：高

### ENG-08 [P2 后续改进] `make dev` 热重载只监听 `*.go`，修改嵌入的 schema/提示词/skill/前端产物不会触发重建

- **证据**：
  - `scripts/dev.sh:93-102`：变化检测是 `find "$ROOT/cmd" "$ROOT/internal" "$ROOT/go.mod" "$ROOT/go.sum" \( -name '*.go' -o -name 'go.mod' -o -name 'go.sum' \) -newer "$STAMP"`。
  - 仓库通过 `go:embed` 嵌入这些非 `.go` 文件：`internal/infra/sqlite/db.go:20`（`schema.sql`）、`internal/domain/agents/config.go:12`（`skills/*.md`）、`internal/domain/agents/prompt_layers.go:23`（`prompts/*.md`、`personas/*.md`、`manifest.json`）、`internal/hub/webdist/embed.go:15`（`webdist/files/**`）。
- **风险/影响**：开发者在 `make dev` 修改提示词、内置 skill、schema 或 hub-only 模式下的静态前端文件时，watch 不会触发重建，浏览器/API 看到的仍是旧二进制内容；极易误判"改动无效/已生效"，浪费时间或带错状态自测。
- **建议**：把检测范围改为 `cmd/`、`internal/` 下所有非忽略文件（或按 `go:embed` 目录 + `git ls-files` 的 mtime），至少加入 `*.md`、`*.sql`、`*.json`、`*.yaml`、`*.toml` 及 `webdist/files/**`；在输出中列出触发文件。
- **confidence**：高

### ENG-09 [P2 后续改进] `task-new.sh` 默认从 `main` 开分支，与"开发分支是 `restart`、不是 `main`"矛盾；脚本硬编码本机 Node/pnpm 路径

- **证据**：
  - `scripts/dev/task-new.sh:3,13`：`base=${2:-main}`，usage 写"(base defaults to main)"；`AGENTS.md:81` 与 `ship-change` 也写 `task-new.sh <branch> [base]`（base 可选）。
  - `.agents/skills/bootstrap/SKILL.md:26`："开发分支是 `restart`，不是 `main`；整体验收通过才合进 `main`"；`.agents/skills/bootstrap/references/environment.md:8` 要求显式传 `origin/restart`。
  - 实测 ref：`origin/main` = `1bc06944`，`origin/restart` = `9dca50ba`，`git rev-list --left-right --count origin/main...origin/restart` = `0 338`（restart 领先 338 个提交）。
  - `scripts/dev/task-new.sh:41-42` 硬编码 `$HOME/.cache/node/corepack/v1/pnpm/10.18.3/bin/pnpm.cjs`；`task-new.sh:63-64` 生成 `.dev/env.sh` 硬编码 `$HOME/.local/share/fnm/node-versions/v24.22.3/installation/bin` 和当前 worktree 绝对路径；找不到时静默回退 PATH（可能是 Node 20，`test-web` 必挂）。
  - `scripts/dev/task-done.sh:33` 用 `git branch --merged`（相对主仓当前检出分支）判断是否删分支，而不是相对明确的 `origin/restart`/`origin/main`。
- **风险/影响**：按 ship-change/AGENTS 的默认用法（不传 base）开出的 task worktree 会基于落后 338 个提交的 `main`，导致任务在旧代码上开发、合并冲突或把旧行为带回；换机器/换 Node 小版本后 `.dev/env.sh` 失效并可能用错 Node；`task-done.sh` 在主仓当前分支不是合并目标时可能误留/误删分支。
- **建议**：默认 base 改为 `origin/restart`（或读取项目配置），与 bootstrap 文档统一，usage/文档同步；Node/pnpm 版本从仓库（`.nvmrc`/`packageManager`）解析或至少检测版本并在不符时明确报错，不硬编码本机缓存路径；`task-done.sh` 显式基于配置的集成分支判断 merged。
- **confidence**：高

### ENG-10 [P2 后续改进] A-5 试跑 harness 扩展风险：脚本与证据全在 `/tmp`、路径不可复现，临时根包含 DB/工作区/agent home 且无归档/清理/脱敏约定

- **证据**：
  - `docs/project/trials/2026-12-27-t3.md:6,119-124`：驱动脚本为 `/tmp/ag-trials/t3.mjs`、`trial_lib.mjs`（仓库中 grep 仅文档引用，**脚本不在仓库**）；二进制 `/tmp/ag-trials/bin-attempt3`；结果/日志在 `/tmp/ag-trials/t3-attempt*`；临时根 `/var/folders/ld/nf629s0n5_vb1xhhcf17j1_r0000gp/T/ag-t3-KVYwU0`（含 `hub.db`、`hub.log`、`workspace`、per-agent `opencode-home`）。
  - `docs/project/static-reviews/2026-12-27-agent-surface.md:50`（A-5）仅记为"后续 infra 项：harness 收进仓库、路径参数化"。
  - 同类历史工具 `test/eval/frame-v0/README.md:3,43,48,62-63`：默认 `AG_FRAME_TMP=/tmp/ag-frame-v0`，quickstart 命令仍写 `AG_FRAME_EVAL_DIR=docs/stage5/evals/...`（该目录已不在工作树）；`test/eval/frame-v0/run-pilot.mjs:24-25`、`run-judge.mjs:27` 仍以 `/tmp` 为默认值。
- **风险/影响**：除 A-5 已记录的"不可复现/unreviewable"外：① 证据在 macOS 自动清理的 `/var/folders` 与 `/tmp`，重启或系统清理即丢，文档里的路径全部变成死链，发布/验收依据无法复核；② `hub.db`、会话日志、workspace、per-agent `opencode-home` 含对话内容、agent token 或本地状态，驻留临时目录且无 0600/清理/脱敏约定，可能被同机其他用户或后续 dump 读取；③ 二进制从工作树构建到 `/tmp`，没有 sha256/commit 绑定，无法证明"基于 `77af3fb1`"；④ failover 依赖手工 PATCH/resume 与进程环境注入，换个操作者/机器无法重放，试跑结论不可比较；⑤ 与仓库内 `test/eval` 默认死路径一起，形成多套不可运行的历史 harness。
- **建议**：建立仓库内 `test/trials/`（或 `scripts/trials/`），所有脚本、模型/运行时参数从 env/CLI 传入（无裸 model 名、无硬编码 `/tmp`），输出根可配置并默认 0700；每次尝试写 `manifest.json`（commit、binary sha256、模型、参数、时间、结果）并把脱敏后的摘要与小日志纳入仓库/artifact 存储；提供 `--keep-temp` 与自动清理（清理前完成脱敏），临时根权限 0700、明确不保留凭据；`frame-v0` 默认路径移到不存在即报错的必填参数或归档说明，移除 quickstart 对已删目录的静默依赖。
- **confidence**：高

### ENG-11 [P2 后续改进] preview 工具链的失败清理、端口冲突、资源回收与默认安全配置存在缺口

- **证据**：
  - `deploy/preview/preview.sh:245-284`：容器启动后，健康检查失败会 `docker rm -f`（:267），但**读不到 token/校验 token 失败**（:283-284）直接 `die`，没有删除已启动容器；状态文件尚未写入（:287-299），此后 `down --name` 也找不到它，遗留孤儿容器与 backend 端口占用（重跑同名 `up` 才会在 :246 `docker rm -f` 兜底）。
  - `deploy/preview/preview.sh:193-201`：显式 `--port` 只校验范围，不检查该端口是否已被其他 preview state 使用或 backend 是否被占用（仅自动分配路径 `alloc_port` :110-127 检查）；并发 `up` 的扫描-分配也有 TOCTOU。
  - `deploy/preview/preview.sh:338-343`：`down` 不删除 `$PREVIEW_ROOT/scripts/<name>.yaml`（`--purge` 也只删 data/context/image），非 `--purge` 保留 data/context/image；仓库没有任何预览 TTL/回收机制，README 自述 3.5G 主机约只能放 2 个 1G 容器。
  - `deploy/preview/preview.sh:29-37` 默认 `root@43.153.79.19`、`$HOME/.ssh/id_ed25519_cloud_20260520`（个人日期命名密钥）、`StrictHostKeyChecking=accept-new`；:287-299 通过远程 `cat > state/<name>.env` 写含 boss `TOKEN` 的文件，remote 默认 umask 下可能为 0644（无 chmod）；:149 Caddy validate 日志写固定 `/tmp/preview-caddy-validate.log`。
  - `deploy/preview/Dockerfile:8` 使用浮动 `alpine:3.20`；`preview.sh:209-224` 用本机当前 Go/Node/pnpm 构建，与 release 构建工具链未对齐。
- **风险/影响**：失败路径孤儿容器会无账可查地占内存/端口；显式端口冲突导致两个 preview 抢 backend 端口或 Caddy 配置重复；长期运行后共享主机的容器/镜像/脚本/数据持续累积直至 OOM/磁盘满；state 文件中的 boss token 若权限过宽会被同机其他用户读取（虽然是一次性预览凭证）；默认个人路径与 accept-new 在主共享主机上不够严格；浮动基础镜像与本地工具链使预览二进制与候选发布构建不一致。
- **建议**：在 `cmd_up` 用 `trap`/统一 cleanup，对任何失败（含 token 失败、Caddy 失败）清理新容器/状态文件；显式端口做占用与 state 冲突校验并对锁文件串行化分配；`down` 同时删 script（或 `--purge` 清理全部含 image/context/script），增加按时间/标签的过期预览回收；state 目录 0700/文件 0600；SSH key/host 默认改为可配置项目/团队级并默认 `StrictHostKeyChecking=yes` + known_hosts；Dockerfile 基础镜像按 digest 锁定，构建工具链版本与发布一致。
- **confidence**：高

### ENG-12 [P2 后续改进] 测试门禁覆盖缺口：架构契约不在合并门禁、race 不覆盖 app/hub、helper 测试未接线、gofmt 只查 cmd/internal

- **证据**：
  - `Makefile:54`：`check: lint test web-check test-web test-preview`；`test-contract`（`Makefile:59-61`，含仅约 1.2s 的 G2 架构边界 `./test/architecture`）只在 `verify` 中执行（`Makefile:81-87`），不在合并前 `make check`。
  - `Makefile:69-70`：`test-race` 只跑 `./internal/node ./internal/runtime/...`，不包含承载投递/并发/恢复逻辑的 `internal/app`、`internal/hub`、`internal/infra/sqlite`。
  - `scripts/test-check-job.py` 与 `scripts/test-bootstrap-watch.sh` 存在自测但仓库中无任何 Makefile/CI/文档引用（grep 全仓无调用）；`Makefile:34` `fmt-check` 仅 `gofmt -l cmd internal`，不覆盖 `scripts/livecheck`、`test/architecture` 等 Go 文件。
  - `test/preview/preview_test.sh` 未覆盖 ENG-11 的 token 失败孤儿容器、显式端口冲突、`down` 脚本残留等路径。
- **风险/影响**：违反仓库强制架构分层（领域层不依赖 SQLite/HTTP）的改动可以在合并时不被发现，直到发布候选或验收才炸；`internal/app` 的并发/投递回归没有 race 保护；辅助脚本回归与格式问题无人守护；preview 新发现的失败路径无回归测试。
- **建议**：把 `go test ./test/architecture -count=1` 与 helper 脚本自测纳入 `make check`（成本极低）；把 race 扩展到 `./internal/app ./internal/hub ./internal/infra/sqlite` 或至少在 `verify` 增加该范围；gofmt 检查覆盖仓库全部 Go 文件（排除 testdata fixture）；为 preview 失败清理/端口冲突补回归用例。
- **confidence**：高

### ENG-13 [P2 后续改进] 已知 flake 与 umask 环境误报没有机制化处理，后台检查脚本也不统一环境

- **证据**：
  - `docs/engineering/ci.md:145-149`：登记了多处偶发/高负载失败——R1 conformance 历史时序签名（部分已修）、`internal/app` `TestTaskAssignRejectsNonRunnableTargetsAndMarksRunnableInProgress/runnable-running` 待定位（:147）、高负载下 `pi/timeout_and_recovery` 15s 超时与 `TestM66RevokeNodeReconcile` 竞态（:148）、E2E 10s tool-output ack 超时。
  - `docs/engineering/ci.md:15,149`：umask 0077 会让 `TestInstallNodeUpdateFailureKeepsOldBinary` 报 `old exe mode changed to 700, want 755`，要求人工 `umask 022 && make check`；`scripts/check-job.py:28` 调用 `subprocess.call(["make", target])` 不设置 umask，后台跑长检查时在不同节点会直接误报红；`CheckJob` worker 也无中断状态标记。
  - `test/e2e/playwright.config.ts:40-49` 无 retries（有意设计）；`run-shards.mjs:324-347` 把任何 unexpected 算失败。
- **风险/影响**：CI 落地后这些已知非确定性会持续产生红色主干，大家只能靠"重跑至绿"（文档自己禁止）或忽略红点；umask 误报会把环境差异当成产品回归，且在 `check-job.py` 后台任务里不可见；缺少 flake 统计/隔离会让发布候选判断变成人工记忆。
- **建议**：修掉剩余根因（同步点/超时预算/测试内显式 `Chmod` 或在 Makefile/脚本统一 `umask 022`）；让 `check-job.py` 启动 worker 时设置 `umask 022` 并记录中断/信号状态；建立 flake 清单与同 SHA 重跑记录模板（已有约定可机器化），对已知不稳定用例先修复再入 CI，不靠 retry 掩盖。
- **confidence**：高

### ENG-14 [P2 后续改进] 发布分发就绪：无 LICENSE，版本来源不单一，无变更日志/卸载说明

- **证据**：
  - `README.md:32` 明说"仓库目前没有 LICENSE 文件，添加之前请勿假定可以复制或分发"；根目录无 `LICENSE*` 文件。
  - 版本号多处独立：`web/package.json:4` 为 `0.1.0`；`cmd/agent-groups/main.go:37` 默认 `0.1.0-dev`；`Makefile:3` `VERSION ?= 0.1.0-dev`；`release.yml:10-12,55-57` 接受任意 `[A-Za-z0-9._-]+` 标签（文档示例 `v1.0.0-rc.1`，无格式/与代码版本一致性校验）；无 CHANGELOG/Release Notes 生成或归档。
  - 仓库无卸载/数据目录保留/迁移到新机器说明（`docs/` 文件清单中只有工程/release 与产品文档；README 只讲开发启动）。
- **风险/影响**：一旦按 `v1.0.0` 对外交付，缺少许可证会让使用/再分发处于法律不确定状态；发布标签与产品自报版本/前端包版本可任意漂移，排障与 node 自更新兼容判断（`internal/nodedist` 解析版本标签）缺少一致性保障；用户不知道如何安全卸载或保留数据。
- **建议**：发布前确定并添加 LICENSE；以单一来源（如 `VERSION` 文件或 tag 推导）生成二进制 ldflags、web 版本与 node-dist manifest，并在 release job 校验 tag/版本格式一致；补 CHANGELOG 模板与发布说明；在 runbook 增加升级/卸载/数据保留步骤。
- **confidence**：高

### ENG-15 [P2 后续改进] 运维可观测性缺口：无监控告警/日志轮转/周期备份/非版本维度健康检查；服务以 root 运行无加固，livecheck 工具未被文档接入

- **证据**：
  - `deploy/agent-groups-hub.service:6-17`：`User=root`、`Group=root`，无 `NoNewPrivileges`/`ProtectSystem`/`PrivateTmp`/`ReadWritePaths` 等隔离，无 `WatchdogSec`/健康探针；`Restart=on-failure` 是唯一自愈。
  - `scripts/deploy.sh:62-66`：部署健康检查只断言 `/health` 响应里出现 `"version":"<VERSION>"`（`internal/hub/server.go:193-201` 返回固定 `status: ok` + version），不校验节点重连、DB 可写、agent 状态或核心路径；`docs/engineering/release.md:10` 把节点重连/最短路径核对留作人工。
  - `SECURITY.md:12`：只有部署前同机快照，无周期备份/异地备份；仓库无监控、告警、日志轮转（journald 配置）或证书到期提醒配置；`deploy/Caddyfile:1-4` 仅 `encode` + `reverse_proxy`。
  - `scripts/livecheck/main.go:1-13` 提供对线上 Hub 的 guidance/playbook 漂移检查与 skill 同步（`check` 只读、token 从 env 读），但全仓文档/发布流程无一处引用（仅自身代码引用）。
- **风险/影响**：服务进程活着但本地 node 断开、DB 写入失败或关键路径故障时，监控与部署后检查都看不到；磁盘/日志/备份无治理，长期运行后可能填满磁盘；root 运行的 Hub+agent runtime（部分 runtime 按产品决策为 danger-full-access）一旦被利用等于整机权限；已有的 livecheck 漂移检查无人知道，线上 guidance 与 repo 漂移不会被发现。
- **建议**：systemd 改用专用用户并以绑定目录/能力最小化（或至少加 `NoNewPrivileges`、`ProtectSystem=strict`、`ReadWritePaths`、`PrivateTmp`）；加定时健康检查/告警（含 node 离线、schema、磁盘、Caddy 证书）与 journald 轮转配置；加周期+异地备份与恢复告警；部署后脚本增加核心 API/节点在线冒烟；在 release runbook/CI 中接入 `livecheck check`。
- **confidence**：中高（运维配置缺失为事实；具体 host 外部是否有监控在仓库内不可见）

### ENG-16 [P3 观察] 工程文档与现状已出现计数/耗时/配置清单漂移，且把滚动基线硬编码进规范文档

- **证据**：
  - `docs/engineering/ci.md:37,98`：同一节写"全绿约 5–7 min"同时记录实测 `VERIFY OK，9:07`；文档内嵌大量特定 SHA 的耗时/测试数历史（`fad94ebd`、`398222d2`、`7e65b316`、64 tests/49 specs 等），随每次变更需要人工同步（本已多版本并列）。
  - `docs/engineering/ci.md:36` 写 `make check` 为 "78 files / 919 tests"；本地对 `web/test/**/*.test.ts` 文件数为 78，但简单 grep 测试声明为 907（含 `test.each` 展开口径不同，文档未说明口径，读者无法复核；AGENTS.md:81 已改为不带计数的描述，正文其他旧计数仍需防漂移）。
  - `deploy/preview/README.md:40-42` 的"Environment overrides"只列 6 个，而 `deploy/preview/preview.sh:29-42` 有 `PREVIEW_CPUS`、`PREVIEW_SSH_OPTS`、`PREVIEW_BACKEND_OFFSET`、`PREVIEW_PORT_MIN/MAX`（部分只列了 `PREVIEW_PORT_MIN/MAX` 合并写法）等未列全；`README.md:22` 开发依赖未提 `make check` 需要的 Node 24 特殊要求（只在 ci.md:10 说明 Node 20 会挂 test-web）。
- **风险/影响**：维护者需要不断手改多处数字/耗时，读者遇到冲突时无法判断哪个是基线；文档把一次性运行耗时写成规范，降低可信度；环境变量清单不全让 preview 参数不可发现。
- **建议**：把"最近一次实测/基线"移到单独的历史记录或生成的 artifact（如 CI 输出），主文档只保留方法、命令与口径；删除/标注历史 SHA 段落为历史；README/预览 README 与脚本默认值做一次对齐或自动生成 env 表；明确测试计数口径（files vs tests vs each 展开）。
- **confidence**：高

### ENG-17 [P3 观察] 本地验收反馈服务器默认绑定 loopback 且路径校验良好，但无认证/Origin 检查、也允许通过 HOST 暴露到全网

- **证据**：
  - `.dev/acceptance-feedback/server.mjs:17-31,882-885`：默认 `HOST=127.0.0.1:4178`（好），但 `HOST` 可被环境改为 `0.0.0.0`，无任何认证；请求处理无 `Origin`/`Host` 白名单、不校验 `Content-Type: application/json`。
  - `.dev/acceptance-feedback/server.mjs:117-133,265-292`：POST 体上限 60MB/200MB 全部读入内存与 base64 解码；无频率/总量/磁盘配额，可被重复请求填满磁盘或耗尽内存；:198-199/:785-788 写入 records/shots。
  - `.dev/acceptance-feedback/server.mjs:850-851,204-214`：`DELETE /api/issues/:id` 无 CSRF/来源校验；:703-709 与 :217-219 的路径包含校验/文件名白名单良好（路径穿越已挡）；:568-595 输出 txt 的 DOM HTML 只落盘 `snapshots/*.html`，无 HTTP 路由直接回显（XSS 面小）。
  - `.dev/acceptance-feedback/extension/manifest.json:7`：扩展 `host_permissions: ["<all_urls>"]`，但 content script 的 `matches` 限定预览/本地地址（`EXTENSION-README.md` 已说明）。
- **风险/影响**：本机任意网页可通过简单请求（text/plain 无预检）向 127.0.0.1:4178 POST 写入大请求体造成磁盘/内存压力（属本地 DoS，影响单个开发者机器）；若有人按 HOST=0.0.0.0 启动，内网任何人均可读写验收记录、删除条目、读取截图/报告接口；默认配置安全，但缺少明确护栏与提示。
- **建议**：仅允许 loopback 绑定（非 loopback 时拒绝启动或要求显式 token）；校验 `Origin`/`Host` 与 `Content-Type: application/json`；加单请求/总计磁盘配额与连接限速；盘化保存前检查剩余空间；在 README/启动输出写明仅限本机验收使用。
- **confidence**：中高（本地工具、非产品代码，优先级低）

### ENG-18 [P3 观察] e2e/检查产物长期堆积，`make clean` 只清 `bin`

- **证据**：
  - `test/e2e/run-shards.mjs:77-78,99-100`：每次运行新建 `.tmp/shards-<stamp>-<pid>/` 保存 shard 日志/JSON，从不清理旧目录或旧 `hub-*.log`；本工作树已累积 20 个 `.tmp` 一级条目、3.3M，以及按端口分的 `test-results/<port>-<port>` 11 个目录（被 `.gitignore:16-19` 忽略但持续增长）。
  - `scripts/check-job.py:45-52`：每次在 `.dev/checks/` 创建 `job-*` 目录和 `output.log`，无保留策略或清理命令。
  - `Makefile:102-103`：`clean` 仅 `rm -rf bin`，不清理 `web/dist`、`internal/hub/webdist/files`（保留 `.gitkeep`）、`dist/`、`test/e2e/.tmp`、`test-results`、`.dev/checks`。
- **风险/影响**：长期开发机磁盘增长（E2E trace/screenshot 失败时更大）、旧日志/状态混淆排障；新机器"干净构建"需要手拼多个路径；`.dev/checks` 与 shard 产物无标识清理规则。
- **建议**：成功运行后自动裁剪（保留最近 N 次或失败才保留）旧 `.tmp/shards-*`/`test-results`/`hub-*.log`；`check-job.py` 启动时清理 N 天前 job 或提供 prune 子命令；扩展 `make clean`（安全范围：仅构建产物与测试缓存，不碰 `.dev/data`、`./data`、`~/.agent-groups`）并在 ci.md/README 说明。
- **confidence**：高

## 已核对良好项

- **本地验收/测试隔离与清理设计较完整**：e2e 使用 `os.tmpdir()/ag-e2e-*` 一次性目录、独立端口与进程组（`test/e2e/global-setup.mjs:5-16,78-101`），隔离断言检查目录/进程归属（`test/e2e/fixtures/isolation-assertions.mjs:26-79`），`run-shards.mjs:140-212` 处理 SIGINT/SIGTERM 并按端口/状态文件清扫；distributed harness 全部写入 `os.tmpdir()/ag-dist-*` 并覆写 `AG_HOME`/`AG_NODE_HOME`/workspace，避免触碰正式目录（`test/distributed/run.mjs:14-16,140-156,231-240,1956-2002`）；preview 回归测试完全使用本地 stub + 临时目录（`test/preview/preview_test.sh:1-16`）并已纳入 `make check`（`Makefile:49-50,54`）。
- **preview 输入/状态安全做得扎实**：`--name/--script` 白名单与 `--pr` 先 `rev-parse` 成 SHA 并禁止落地原始 ref（`deploy/preview/preview.sh:57-100,171-186`）、状态文件按行解析不 source、`CONTAINER/IMAGE/TOKEN` 形状校验（:66-91,334-337,347-377）、stdin 传值避免远端 shell 解释，并有 11 个回归用例覆盖注入/path traversal/格式校验。
- **测试与门禁核心目标齐全且失败语义明确**：`make verify` 顺序 fail-fast 组合 check/contract/race/distributed/e2e（`Makefile:81-87`）；`run-shards.mjs` 汇总缺报告/失败 shard 并非零退出（:302-347）；e2e 无 `test.skip`/无重试；distributed `--strict` 把 SKIP 也算失败；`test-web` 未开 `--passWithNoTests`；各工具链路真实验证过（ci.md 记录同 SHA 实测结果）。
- **架构契约与边界测试**：`test/architecture` 用 `go list` + AST 强制 domain 隔离、控制面无 exec、执行面隔离与 allowlist 无 stale（README 与 fixture 自测），并在 verify 中执行；`internal/infra/sqlite/migrations_test.go`、`version_test.go` 覆盖 fresh v100、旧版 v1–99/未来版本拒绝且目录字节不变、WAL-only 旧库、损坏库、迁移事务回滚、seed 幂等与 legacy skill 配置迁移，`TestAfterReleaseMigrations` 为 v101+ 预留了测试缝。
- **E2E 覆盖真实二进制与嵌入 SPA**：`10-embedded-spa.spec.mjs` 直接对 Hub origin 验证嵌入生产构建、assets、深路由与真实浏览器会话；`11-migration-upgrade.spec.mjs` 用真实 `sqlite3` 构造旧库验证拒绝且不改文件；其余流程用真实 Hub 二进制 + fake runtime 并覆盖 P0/P1、并发、重启、迁移、权限等 64 tests / 49 spec。
- **构建与交付脚本有基本防线**：`scripts/build-node-dist.sh` 用 Go manifest 生成 sha256/size（`internal/nodedist` 扫描校验文件名/版本/大小/hash，`/api/v1/node-dist` 需 node token 且只服务 manifest 列出文件）；`release.yml` 声明 `permissions: contents: read`、部署 concurrency 不取消在途、部署前用 `test -n` 校验 secret；`deploy.sh` 版本标签白名单、严格 host key、健康轮询与失败日志输出；preview 容器仅绑定宿主 127.0.0.1、资源上限、/data 隔离、禁用 obs/autogit。
- **依赖锁定与仓库卫生**：`go.mod/go.sum`、`web/pnpm-lock.yaml`、`test/e2e/package-lock.json` 均已提交；`.gitignore` 正确忽略 `node_modules`、`bin`、`dist`、`.dev`、`web/dist`、`internal/hub/webdist/files/*`、e2e `.tmp`/test-results/报告；未发现这些产物被 git 跟踪；AGENTS/README 明确 `~/.agent-groups` 禁止测试触碰，脚本用显式 `--data-dir`/环境隔离。
- **文档如实披露未完成项**：`ci.md:135-140` 明确写出 G1 CI 未落地、release.yml 未跑 verify、无分支保护；`ci.md:145-149` 记录已知 flake/环境误报；`release.md` 强调合并不等于发布、需 Boss 授权；A-5 已登记试跑 harness 归档项（本 review 扩展其具体风险见 ENG-10）。

## 局限

- 按任务要求未运行完整 `make check`/`make verify`/`make e2e`/`make test-distributed`，因此测试是否当前全绿、耗时与 flake 频率、preview 真实远程行为、GitHub Actions 实际运行/secret 配置均未实测；CI/release 结论基于仓库内文件与静态推演。
- 未连接或检查真实生产主机 `43.153.79.19`：远端 umask、`/var/backups` 权限、systemd 实际运行配置、Caddy/监控现状、`/tmp` 与 Docker 资源只能按仓库默认脚本推断（ENG-04 权限、ENG-15 运维缺口标注了"仓库内不可见"）。
- 未启动 `.dev/acceptance-feedback/server.mjs` 或 Chrome 扩展，未做动态安全测试；其结论来自代码阅读。
- 未逐一阅读 `scripts/livecheck`、`test/distributed` 全部 flow 断言与全部 49 个 e2e spec，只抽查关键夹具/配置/runner/迁移与嵌入 SPA 用例；行为层缺陷由其他模块 review 覆盖。
- 未检查 GPG/commit 签名、GitHub 组织级分支保护/secret 可见性、实际依赖漏洞扫描（`pnpm audit`/`go vulncheck`）与 LICENSE 法律判断；这些属于仓库外或需工具/人判断的项。
- 所有发现均针对基线 commit `ce38abc4`；后续提交可能已修复，复核时请以最新 SHA 为准。
