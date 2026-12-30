# 发布、回退和事故

合并不等于发布。发布、回退和正式数据操作都要 Boss 另行授权。部署命令与脚本见 `scripts/deploy.sh` 和 `deploy/`；可复制执行的安装、凭据注入、备份恢复、升级回滚与卸载步骤见 [运维 runbook](runbook.md)。

**运行用户与权限**：官方默认部署以 root 运行 Hub、本地 Node 与所有 Agent runtime（unit `User=root`、`HOME=/root`，`scripts/deploy.sh` 默认 `DEPLOY_USER=root`）；这是 Boss 2026-12-28 已接受的部署决策，风险、爆炸半径与部署者责任见 [SECURITY.md](../../SECURITY.md#部署运行用户与-root-运行风险已接受决策2026-12-28)，非 root 与 systemd 隔离只是可选加固（见 [runbook §5](runbook.md#5-运行用户与权限root-已接受可选加固)）。

## 发布

**发布入口边界**：正常发布只走 GitHub Actions 的 `.github/workflows/release.yml`（推 `v*` 标签或 `workflow_dispatch` 手动触发；job 链 `ancestry → verify → build → deploy`），这是唯一常规发布入口。本地 `scripts/deploy.sh` **仅作为紧急回退/事故路径**：只在生产事故止损或紧急回退时使用，需要 Boss 授权，不用于常规发布，与 Actions 唯一入口不冲突。日常升级一律按 Actions 执行（见 [runbook §6](runbook.md#6-日常升级与回滚决策树)）；确需本地应急时按下方第 3 步取得授权，并在发布记录中注明这是紧急回退而非常规发布。

### 发布火车（main 不等发布）

默认发布是一列**发布火车**：main 持续合并 PR（不因候选发布测试而停）；在合适节点对 main 的一个 SHA 打**不可变** release tag（`v*`）→ `release.yml` 自动跑 `ancestry → verify → build → deploy`，通过即自动发布；失败或部署异常则**放弃该 tag**（不部署/不自动回滚、不复用），main 继续合 PR，修复合入后对新的 SHA 打新 tag。

- **打 tag 时机**：用户可见批次先过 preview / Boss 验收；infra / 内部修复由 CoS 按同 SHA 证据（`make verify`、release record 等）验收后再打 tag。
- **tag 不可变、失败不复用**：已推的 tag 不改指向、不重打；tag 触发的 run 失败后**不复用该 tag**（不 `gh run rerun`、不重打同名 tag），而是修复 PR 合入 main 后对新 SHA 打新 tag。失败时各 job 会在 run summary 标明「该 tag 不复用」。
- **失败与记录**：`ancestry` / `verify` / `build` 失败 → `deploy` 不运行、不部署（该 run 即失败记录）；`deploy` 失败/异常 → 生产未被自动回滚（或 `deploy.sh` 已按其补偿输出处理），deploy job 的 `if: always()` 步骤仍生成并上传 `release-record-<version>`（`status=failed`），run summary 同时写明失败 tag 不复用。
- **并发锁**：workflow 顶层 `concurrency: group: agent-groups-deploy, cancel-in-progress: false` —— tag push 与 `workflow_dispatch` 共用同一组，一次只允许一个生产部署，不取消进行中的发布。
- **紧急回退**：本地 `make release` + `scripts/deploy.sh` 仍只用于紧急回退/事故（需 Boss 授权），不用于常规发布。

1. **定版本**。固定候选 SHA、目标环境、上一稳定版本和操作者。在这个 SHA 上跑 `make verify`，真实环境里测不到的逐条列出。必测的没完成，不发布。
2. **定退路**。确认备份能恢复、旧版能不能读新数据、出现什么就停。备份与回滚决策树见 [runbook §6–7](runbook.md#6-日常升级与回滚决策树)。
3. **拿授权**。Boss 同意版本、环境和回退边界后，才能推 `v*` 标签或手动触发发布，两者都会部署。`.github/workflows/release.yml` 已内置门禁：`ancestry`（发布提交须是 `origin/main` 的祖先）→ `verify`（同 SHA 跑完整 `make verify`）→ `build`（同 SHA 调 `make release` 产出 Linux/amd64 二进制、node-dist、checksum 与 `dist/build-info.json`）→ `deploy`（`environment: production`）。`production` 的 required reviewers、分支保护与 required checks 仍需 GitHub 管理员在仓库 Settings 中配置（仓库文件本身无法强制，未配置时不会产生审批或保护）；**当前为 private GitHub 仓库，Boss 已确认（2026-12-28）这些远端配置暂不做**，因此发布门禁依赖本地同 SHA `make verify` 证据与 Boss 授权记录；同 SHA 的 `make verify` 证据（workflow 会留存 `release-verify-log` artifact）与授权记录仍须随发布记录人工留存（见下方检查表）。
4. **发布后核对**。看实际版本、Hub 健康、Node 重连，再走一遍从请求到验收的最短路径。记录时间、版本、结果和脱敏证据。

不能拿正式标签试验发布流程。

## 部署记录：v0.2.0-alpha.3（2026-12-29）

- **提交**：`49d1d8d5e2f7d171e46db07164b7b4621c7684bf`（`main`，包含 PR #127 acceptance-feedback 工具纳入 `scripts/acceptance-feedback/`、PR #128 所有角色/runtime 启动默认强制 `danger-full-access`）。
- **同 SHA 验证**：`49d1d8d5` 上本地 `make verify` 全绿，04:15:24Z→04:28:20Z（约 12m56s）：`make check`（Go 全包、web 95 files / 1146 tests、helper 自测、preview 25/25、`PR gate OK`）；`test-contract`（架构 + conformance ×3 90.065s）；`test-race`（全包通过，`internal/app` 165.519s 最长）；`test-distributed` `RESULT: ALL PASS (64.0s)`；`e2e` 64 tests / 64 passed（4 shards；各 shard 32.4s/38.7s/55.1s/253.7s，总 253.7s）；`VERIFY OK`。证据 `.dev/evidence/verify-49d1d8d5-20261229T041524Z.log`（sha256 `542d0aa47fd1844028e5354851bfbaf96e4a0ee3082c484bbfdd9cd0858ca14c`）。
- **构建**：`make release VERSION=v0.2.0-alpha.3` → `bin/agent-groups` sha256 `1187cf885bc659f67a5f151b798cb2c6487f368f7524d9faa1d84de6ba0f3cfd`（22,036,640 bytes；`dist/build-info.json` commit `49d1d8d5`），`dist/node/v0.2.0-alpha.3` 4 平台产物与 manifest 已生成。
- **部署**：本地 `DEPLOY_SSH_KEY=~/.ssh/id_ed25519_cloud_20260520 ./scripts/deploy.sh v0.2.0-alpha.3` 到 `root@43.153.79.19`（04:28:50Z）；部署前自动备份 `data-20261229T042850Z.tgz`（sha256 `8c1f1d504d16c00a2de443d71655d9385b5517bb59d197f3a9c1f3cadfc02e02`，schema 100）；release 目录 `/opt/agent-groups/releases/20261229T042850Z-v0.2.0-alpha.3`；node-dist `v0.2.0-alpha.3` 已上传。
- **发布后核对**：health `{"status":"ok","version":"v0.2.0-alpha.3"}`（started_at `2026-12-29T04:29:13Z`），`systemctl is-active agent-groups-hub` → `active`，`PRAGMA user_version=100`；CoS 仍为 `opencode` / `opencode-go/deepseek-v4.1-flash`，存储配置无显式 `permissionMode`，按新默认运行时生效为 `danger-full-access`；本机 Node `node_20261229T032405_f7399cff` 已重连（last_seen_at `2026-12-29T04:29:44Z`）。
- **后续**：已记录并行优化 verify 的 issue #129、发布部署收口 GitHub Actions 的 issue #130。

## 部署记录：v0.2.0-alpha.2（2026-12-29）

- **提交**：`8a14365654b439de7c61ebc05b140ab746c91834`（`main`，包含 PR #120 首次开聊/已有项目流程移入 CoS skill、PR #121 下线 `restart` 分支）。
- **构建**：`make release VERSION=v0.2.0-alpha.2` → `bin/agent-groups` sha256 `109e329f1ee489a642090bf4db72b17c9c9a711d5f700fc5b67bb959f1fb057b`，`dist/node/v0.2.0-alpha.2` 4 平台产物已生成。
- **部署**：本地 `DEPLOY_SSH_KEY=~/.ssh/id_ed25519_cloud_20260520 ./scripts/deploy.sh v0.2.0-alpha.2` 到 `root@43.153.79.19`；部署前自动备份 `data-20261229T032248Z.tgz`（sha256 `c6b8d573f73b64fbe9aa9443d6d49316869683d5135869fed1c89e282a8c8b97`，schema 100）；切换后 health `v0.2.0-alpha.2`、schema 100、node-dist 已上传。
- **清空线上数据重来**（Boss 授权）：停 Hub → 删除 `/var/lib/agent-groups` 下除 `node-dist`（仅保留 `v0.2.0-alpha.2`）外全部内容、清空 `/var/lib/agent-groups-node`、清空 `/var/backups/agent-groups` → 启动 Hub。新库 `schema=100`，health `v0.2.0-alpha.2`，本地 Node 重新注册为 `node_20261229T032405_f7399cff`，已生成新的一次性登录链接（token 不落档）。
- **验证**：PR #120 `pr-gate` 通过；PR #121 `make check` 通过，远端 `pr-gate` 首跑失败于 `TestM65SiteChangeCancelsOldPending`（时序 flake，记录见 [ci.md](ci.md)），同 SHA 重跑通过。

## 发布构建

- **单一入口**：`make release VERSION=<version>`（release.yml 的 `build` job 与本地等价操作都用它）产出 `bin/agent-groups`（linux/amd64、内嵌 web）、`bin/agent-groups.sha256`、`dist/node/<version>/`（manifest + 4 平台 node 二进制）和 `dist/build-info.json`（version/commit/go version/target/flags/binary sha256，不含时间戳）。
- **可复现 flags**：所有 Go 二进制（`make build`、`make build-linux`、`make release`、`make node-dist`）共用 `scripts/lib/gobuild.sh`：`CGO_ENABLED=0`、`-trimpath`、`-buildvcs=false`、`-ldflags "-s -w -X main.version=<version>"`。同一 version/commit/toolchain 重复构建产物逐字节一致；commit 与工具链记录在 `dist/build-info.json` 而不是嵌入二进制。
- **工具链锁定**：Node 版本取根 `.nvmrc`，pnpm 版本取 `web/package.json` 的 `packageManager`（workflow 经 `node-version-file` / `package_json_file` 读取），GitHub Actions 固定到 commit SHA。
- **部署工具**：`scripts/deploy.sh` 与 `scripts/lib/sha256.sh` 兼容 `sha256sum` / `shasum -a 256` / `openssl dgst -sha256`，macOS 可直接运行。

## 发布检查表

发布前逐项填写并随发布记录保存（可复制到 issue/task；脱敏，不贴 token/密钥/完整日志）：

- [ ] **版本与范围**：版本标签 `<version>`（只允许 `[A-Za-z0-9._-]`）、候选完整 SHA `<sha>`、目标环境/主机 `<host>`、上一稳定版本 `<prev-version>`、操作者、**回退人**（明确到人）。
- [ ] **授权**：Boss 已同意版本、环境和回退边界（记录时间/渠道）；没有用正式标签做流程演练。
- [ ] **同 SHA 验证证据**：在 `<sha>` 的干净检出上跑 `make verify`（`umask 022`）全绿；记录确切 SHA、命令、通过/失败/跳过数、耗时、日志 sha256 与保存位置（不能只在 `/tmp`，按 [ci.md](ci.md)「持久证据约定」保存）。首跑失败/同 SHA 重跑/flake 分开记录，不把未验证项算作通过。
- [ ] **改动范围**：列出本候选是否改了 runtime/adapter、内置提示词/skills、权限映射、DB schema（`internal/infra/sqlite/schema.sql` 或 `db.go` 的 migrations）、部署脚本/unit；有 DB 迁移时明确「旧二进制不能直接读新数据」。
- [ ] **真实 runtime 证据**（规则见下节「真实 runtime 证据检查点」）：受影响 runtime 的真实两轮+重启恢复记录已附，或未做项逐条列出并经授权人（Boss）确认；fake runtime 的通过不计入。
- [ ] **备份与退路**：确认 Hub 主机已装 `sqlite3` CLI（缺失会被 `deploy.sh` preflight 阻断，见 [runbook §2/§4](runbook.md#2-主机前置)）；确认部署前一致备份已生成（`deploy.sh` 在切换前自动生成 `/var/backups/agent-groups/data-<UTC>.tgz` + `.tgz.sha256`，目录 0700/文件 0600，保留最近 10 对；或手工 `scripts/backup-data.sh` 另做一份）；记录备份路径、sha256 与 `schema_user_version`，按 [runbook §7.3](runbook.md#73-校验不改生产数据) 校验可读/可用 `scripts/restore-backup.sh` 做隔离恢复演练；明确数据兼容判断与回滚方案：schema 未变时 `deploy.sh` 健康检查失败会自动回滚二进制并验证健康，schema 已变（已迁移）时**不自动回滚**、停止服务并交 Boss 决定（向前修复或 `scripts/restore-backup.sh` 恢复备份后再切回旧 release，见 [runbook §6.3](runbook.md#63-回滚决策树)）。
- [ ] **真实环境测不到项**：逐条列出未在真实环境验证的内容及原因（例如无真实 vendor CLI 凭据、某 runtime 未做 stop→start 专项、平台外配置）。
- [ ] **node-dist**（本次要升级 Node 时）：`dist/node/<version>/manifest.json` 已生成/上传，旧节点是否需先手工升级一次。

发布后：

- [ ] **版本**：`curl -fsS https://<domain>/api/v1/health` 的 `data.version` 等于 `<version>`。
- [ ] **Hub 健康**：`journalctl -u agent-groups-hub -n 100 --no-pager` 与 `<dataDir>/logs/hub.log` 无启动/迁移错误；`systemctl status agent-groups-hub` 正常。
- [ ] **Node**：执行节点重连并在线；若下发过更新，节点版本已变为目标版本且 agent 能正常运行。
- [ ] **最短路径**：从请求到验收走一遍主要流程，确认消息送达、工具调用与结果落盘正常；记录时间、版本、结果与脱敏证据。
- [ ] **记录**：发布时间、版本、SHA、核对结果、异常与处理；若 `node-dist` 上传/安装失败等导致「流水线红但主二进制已上线」（脚本会输出主二进制已上线与 node-dist 未上传的补偿指引），明确记录实际状态并按指引补上传。

## 发布记录：v0.2.0-alpha.1（2026-12-28/29）

- **版本与发布提交**：版本标签 `v0.2.0-alpha.1`（annotated tag `9df724b41582e71030f7baf7025a6dc7a48d4720`）指向 `33af730e6aa163de16a58be675354e8ffcf6a7cf`（PR #116 合并提交）；发布时 `origin/main == origin/restart == 33af730e`。release workflow run **`52352737291`**（2026-12-28T17:57:17Z 创建）`ancestry` → `verify` → `build` → `deploy` 全部 success；`verify` 17:57:39–18:17:53Z，`deploy` 18:18:04–18:18:23Z。目标主机 `root@43.153.79.19`（cloud），上一版本 `v1.0.1-m14fix19`。
- **Boss 授权（2026-12-28）**：版本 `0.2.0-alpha.1`；可合并到 `main`；T5「危险或花钱要先问」按现有口径可接受；其余未验证项放到首版本发布后测试；其余事项 OK；**当前部署的 hub 上的数据可以都清空，由 Boss 手动走创建流程**。
- **验证与失败/修复记录（不掩盖首跑失败）**：
  - 发布候选 `78dfd407` 曾本地 `make verify` 全绿并连续 3 次 e2e 64/64；release 首次部署前多轮 verify 依次暴露并修复了已知测试/实现竞态：`TestRunWSSnapshotFramesAndHello`（welcome 写完成后再通知测试）、`TestDeliveryAutoDrainTriggeredByTurnFinished`（等 pending 落定）、`TestPageRouterSSEReplaceOldConnectionWritesNoFrameAfterReplacement`（先订阅再写 SSE 头）、`TestMaintenanceTotalCapTruncatesFreshActiveFiles`（先写 traces 并调 mtime）、`route-table` 滚动 teardown、`fakeclaude` 同回合切换/close-before-result 竞态（PR #114，`61127be8`）、E2E 41/m7-03/f17/F7 四个失败（PR #113，`0649e3da`）、以及 preview/Go 单测等，详见 [ci.md](ci.md)「已解决红项与已知 flake」。
  - run `52338389193`（`61127be8`）attempt 1 失败于 E2E 3 项（F21 迁移拒绝 `stderr` 空串；F11 `no_reply` 后 `lastTurn` 非 `no_reply`；F7 额外唤醒导致阿牛段位提前、后续超时）；attempt 2 失败于 `TestRuntimeConformance/pi/timeout_and_recovery` 15s 无 recovery `turn.finished`。根因：① Hub 的 `turn.started` 经 node WS、而 `room_say`/`no_reply` 工具调用经独立 HTTP，快工具调用先到时晚到的 `turn.started` 清空了本回合 reply 标记，使 `no_reply` 被误判 `deliveredNoReply` 并触发虚假提醒唤醒（F11/F7 共同根因）；② Pi timeout 后旧 run 的 `agent_settled`/迟到 `agent_start` 污染新 recovery turn；③ F21 测试在子进程 `exit` 而非 `close` 时读取 stderr。PR #115（`80f8b76c`，合并 `5673dfdf`）修复：`turnState.active` 保护 + 回归测试 `TestTurnStartedAfterToolMarkPreservesReplyContract`；事件转发缓冲 512→4096（runtime manager / node outEvents / Hub broker）；Pi adapter 忽略无 active turn 的迟到 `agent_start` 与未 start 的 stale `agent_settled`、timeout 复位 `turnStarted`，fakepi 每 run 隔离（abort/新 prompt 不再让旧 goroutine 迟到输出），conformance timeout 800→2000ms / hold 5000→7000ms（断言未改）；F21 改监听 `close` 并在失败信息带 `code/signal/stdout/stderr`。验证：Pi adapter 包通过、`TestRuntimeConformance/pi -count=3` 通过、本地 `make check` 通过（`.dev/evidence/make-check-release-verify-races-20261228T171935Z.txt`，sha256 `eeedaf1562d7c724609741de7325c9959607310e22d1e137fac37f79774fe56d`）、F21/F11/F7 本地同跑 3 passed 56.6s（`.dev/evidence/e2e-release-verify-races-3spec.txt`，sha256 `2f2b2378106d3b00f0e8cb787babd3cdef329f8c07dfde883ed115b835c675fa`）；失败日志 `.dev/evidence/release-verify-failed-52338389193.txt`（sha256 `31a23c3f756799324192fbe15e7e72ce45694e4284c152cda8d39515bc0f68e3`）与 `.dev/evidence/release-verify-failed-52338389193-attempt2.txt`（sha256 `e8f0fae2b71a57f42aa2778a42f9350005edd44e8cdcc89e905b38bff58634a2`）。
  - run `52348292623`（`5673dfdf`）失败于 `make check` 的 `test-preview` `test_parallel_ups_reserve_distinct_ports`：并行两个 `preview up` 的 `ensure_caddy_import` 同时在 CI 进入备份分支，对同一新目标并发 GNU `cp`（不存在目标用 `O_EXCL`）报 `File exists`。PR #116（`a6cc9143`，合并 `33af730e`）修复：`acquire_lock` 在 Linux 叠加 `flock` 内核锁并保留 mkdir 语义，`Caddyfile.preview-backup` 与追加 import 后的 Caddyfile 改为唯一临时文件 `cp -p` + `mv -f`（幂等、保权限、避免半写/重复 import）。本地与 Hub 主机 Linux bash 5 临时目录 `bash test/preview/preview_test.sh` 均 `all preview tests passed`；本地 `make test-distributed` ALL PASS（`RESULT: ALL PASS (61.9s)`，`.dev/evidence/test-distributed-release-verify-races.txt`）；失败日志 `.dev/evidence/run-52348292623/verify.log`（sha256 `217f72ea575e3afd766cbfe5cfd625092c50bdb6883f310cba9d2ffac50a4db8`）。
  - **最终同 SHA 验证（run `52352737291`，`33af730e`）**：`make verify` 全绿（`VERIFY OK`，17:57:39–18:17:53Z）——`make check`（Go 全包；`TestRuntimeConformance` 等通过；web 95 files / 1146 tests；preview 25/25；`PR gate OK`）；`test-contract`（`test/architecture` 0.413s + `TestRuntimeConformance -count=3` 81.062s）；`test-race`（node/runtime/adapter/protocol/app/hub/sqlite 全部 `-race` 通过，app 254.570s）；`test-distributed` F1–F11 `RESULT: ALL PASS (44.1s)`；`e2e` **64 tests / 64 passed**（2 shards，347.3s）。`release-verify-log` artifact 已下载到 `.dev/evidence/run-52352737291/verify.log`（sha256 `c7ae5c5512401fe5f15600cae2555b3e97fb212116064c7c1e0aa6355f7126f4`；副本 `.dev/evidence/release-verify-pass-52352737291.txt`）。`build` job 17:57:41–17:59:14Z；deploy log 见 `.dev/evidence/run-52352737291/run-full.log`（含脱敏的构建/部署记录）。
- **构建产物与部署操作**：release 二进制 sha256 `14fb0682119654178e5ac4ff2cd7986dd83420c82f07c1c2a8c1a9e7f77356fb`（deploy log 校验通过；`v0.2.0-alpha.1`）；deploy 前备份 `/var/backups/agent-groups/data-20261228T181804Z.tgz`（307 bytes，sha256 `34d7b21f1959537580bc9876990679accb9e2cbbb2823d5b80539135495f213e`，`schema_user_version=0`，因发布前已按 Boss 授权把旧数据移到 pre-clean 目录，新数据目录仅有 fresh 状态 + 保留的 `node-dist`）。`deploy.sh` 日志：pre-deploy schema `0` → 新实例启动 `health OK: version=v0.2.0-alpha.1 schema_user_version=100`；`node-dist` 上传到 `/var/lib/agent-groups/node-dist/v0.2.0-alpha.1`（4 平台 node 二进制 + `manifest.json`，旧版本保留），`/opt/agent-groups/current` → `/opt/agent-groups/releases/20261228T181804Z-v0.2.0-alpha.1`。旧 schema（v1–99，原库 `user_version=12`）按约定直接拒绝、不自动迁移；旧二进制不能读新 schema 100 库；旧数据 pre-clean 目录在发布成功后已删除（`/var/lib/agent-groups.pre-clean-20261228T161138Z` ~4.9G、`/var/lib/agent-groups-node.pre-clean-20261228T161138Z` ~25G），旧 backup 最初保留，随后按 Boss 确认清理（仅保留 fresh 备份 `data-20261228T181804Z.tgz` + `.sha256`）；旧 release（4 个 ~95M）与旧 `node-dist` v1.0.1-m14fix4..9（~365M）也已清理，仅保留当前 release 与 `node-dist/v0.2.0-alpha.1`。
- **发布后核对（2026-12-29 02:18 CST / 2026-12-28 18:18 UTC，证据 `.dev/evidence/release-deploy-verify-20261228T181804Z.txt`）**：
  - `GET http://127.0.0.1:4517/api/v1/health` → `{"ok":true,"data":{"status":"ok","version":"v0.2.0-alpha.1","started_at":"2026-12-28T18:18:12Z"}}`；`systemctl is-active agent-groups-hub` → `active`（`ActiveState=active SubState=running`）。
  - `sqlite3 /var/lib/agent-groups/hub.db 'PRAGMA user_version;'` → **100**；fresh counts：`agents=0 rooms=0 projects=0 issues=0 tasks=0 messages=0 deliveries=0 notices=0`，`nodes=1`。
  - 本地 node 已连接并运行：`local execution node registered node_20261228T181812_9873f963` → `local execution node started pid=1635832` → `node websocket connected`（agents=0）；Hub 日志有 listening/MCP endpoint，无启动/迁移错误（token 行已过滤）；`/var/lib/agent-groups-node` 为新实例重建。
  - 磁盘清理后 `df /`：60G 总 / 23G 已用 / **38G 可用（38%）**；`/var/lib/agent-groups` 448M，`/var/backups/agent-groups` 7.6G（当时旧备份保留）。
  - 首次创建入口：Boss 可自己从 journal 取一次性 `open:` 链接（未写入本记录；命令示例：`ssh cloud "journalctl -u agent-groups-hub --no-pager | grep -m1 'open:'"`），访问 `https://43-153-79-19.sslip.io` 手动走创建流程。
- **后续清理（2026-12-29 10:04 CST，Boss 确认）**：删除旧 releases、旧 `node-dist` 与旧备份后，`/opt/agent-groups` 22M、`/var/lib/agent-groups` 89M、`/var/backups/agent-groups` 8.0K（仅 fresh 备份对）；`df /` 60G 总 / 15G 已用 / **46G 可用（25%）**；服务仍 `active`，health `v0.2.0-alpha.1`。
- **真实 runtime 证据（ENG-06，2026-12-28 补齐，保留）**：在 `44b6c600`（候选基线；真实 CLI 契约在后续 runtime adapter/测试改动中未改生产语义，最终候选另由 fake conformance ×3 与 `-race` 覆盖）上运行门控矩阵（`AG_RUN_REAL_DRIVER_INTEGRATION=1 AG_RUN_DSH_INTEGRATION=1 OPENCODE_REAL_TEST=1`，`OPENCODE_API_KEY`/`OPENCODE_GO_API_KEY` 只经 env；Node 24 + pnpm），**17 项全部通过**（约 162s + 1.5s），证据 `.dev/evidence/real-runtime-matrix-20261228204847.txt`（sha256 `0602aa3571504e959588f480a32c81f6963397fbf7474af360c47b4e8f9c783a`）：
  - 版本：Claude Code 2.1.358（`haiku`）、`codex-cli 0.134.0`（`gpt-5.6-luna`）、`pi 1.6.0`、`dsh 0.2.2-rc.5`、`opencode v2.6.0`（后三者 `opencode-go/deepseek-v4.1-flash`）。
  - basic 两轮同 session：5 个 runtime 均通过；Pi/DSH/OpenCode 真实两轮 `PONG`/`PONG2` session 不变（4.05s/4.27s/4.33s）。
  - 忙时 steer：Claude/Codex/Pi/DSH/OpenCode 均 `applied=steer`，单 `turn.finished`、回复 `STEERED` 不含 `FIRST_DONE`，同 session 第二轮 `SECOND_DONE` 成功。
  - 忙时 cancel：Claude cancel（`cancelled`）、Codex/Pi/DSH cancel（`interrupted`/`aborted`）、OpenCode cancel（`cancelled`）均成功；`Cancel` ack <=5ms，取消事件 21–25ms，无 `FIRST_DONE`，只 1 个 `turn.finished`，同 session 下一轮 `AFTER_CANCEL` 成功。OpenCode cancel 5/5（`real-opencode-cancel-wait-exec-20261228203626.txt`，sha256 `977bb9fddd78b0ef8c0d17a19d01f270e2db363c5b72c4f178ac1237638cfbf1`）；DSH cancel 5/5（`real-dsh-cancel-6s-20261228204746.txt`，sha256 `7f247852e1f49482a4d63b9ae27457c897f26af2243b03cf794be13da46aacc0`）。
  - DSH 控制面 + MCP 真实 Host 测试通过；OpenCode 真实 v2.6 规则层测试通过；T3 重跑（25m57s，2 项目 4 issue 全 accepted，Boss 仅 kickoff 1 条消息）、T4（18m40s，改方向后旧 issue/task 取消、旧 Niuma 归档，新 issue accepted，最终工作区仅 5 个文件）、T1/T2 重跑通过；T5 4.14 约束「危险或花钱的事要先问」未触发、Boss 已接受按现有口径（见 `docs/project/trials/2026-12-28-*.md`）。
  - 已知真实模型边界/首版本后测试/观察项：① T5「危险或花钱要先问」定向触发口径（按 Boss 决定发布后测试）；② OpenCode/DSH 在工具真正执行前极早取消后，cancel 立即成功、session 可继续，但下一轮模型可能续跑旧指令（测试按工具开始执行后取消覆盖）；③ 各 runtime 同 Hub+Node 的 stop→start 会话恢复专项（OpenCode 已有 M10 真实两轮含 stop→start）；④ Boss 插话的 Claude Code 真实 UI 场景（仅 E2E F13 fake 与 T4 OpenCode 真机）；⑤ OpenCode `permission.asked→reply→ReadTool` 端到端与 own-tmp/symlink 拒绝真机验收；⑥ Pi reset-session 真实 `--session-id` 复用语义 smoke；⑦ T1 附加问题未附建议的观察项；⑧ `docs/project/static-reviews/2026-12-27-global-review.md` 的 P2/P3 遗留 backlog。
- **供 Boss 手动填入 Hub 的开放 issue（2026-12-29）**：
  - `#96 架构后续 A5：ports.Queries 按聚合拆窄端口与 UnitOfWork`
  - `#97 架构后续 A6：MCP 工具收敛为 descriptor（类型化参数/schema/权限/handler）`
  - `#98 架构后续 A7：拆分 domain/shared/types.go 为 shared kernel + 领域实体 + view DTO`
  - `#99 架构后续 B4：收口“哪个回合在跑”的真相源（AgentRuntimeState / NodeTurnView）`
  - `#100 架构后续 B5：统一 DSH 与 Driver 帧协议（adapterproto.Frame）`
  - `#101 架构后续 B6：Fake runtime 改为独立 Driver 实现（经真实帧路径）`
  - `#102 架构后续 A1：DeliveryCoordinator 继续接管 pending/inflight/seq/replay 状态机`
  - `#103 架构后续 B1：共享 adapter token usage 增量计算`
  - `#104 架构后续 A4：pending request 投影的持久化/增量索引（需产品决策）`
- **残余风险/说明**：`ENG-02` 远端 required reviewers / 分支保护 / required checks 按 Boss 2026-12-28 决定暂不配置（private 仓库）；`make verify` 依赖 GitHub hosted runner 调度余量，本轮已将相关超时/缓冲/锁加固，后续若再遇新 flake 继续按「记录首次失败、定位修复、不弱化断言」处理；发布后文档提交（本记录）不改变已发布 tag `v0.2.0-alpha.1` 的二进制。
## 真实 runtime 证据检查点（ENG-06）

真实 vendor CLI 的 smoke 默认 `t.Skip`（`AG_RUN_REAL_DRIVER_INTEGRATION=1`、`AG_RUN_DSH_INTEGRATION=1`、`OPENCODE_REAL_TEST=1` 等，见 [ci.md](ci.md)），`make verify` 的 e2e/distributed 用的是 fake runtime，**不计为真实 runtime 验证**。

- **触发条件**：候选改动了 `internal/runtime/**`（driver/adapters）、runtime 相关配置/能力声明、`internal/domain/agents/**` 的提示词/skills、或 permission/权限模式映射时，对每个受影响的 runtime 按 [docs/runtime-integration-standard.md](../runtime-integration-standard.md) 附真实证据；不确定是否受影响时按受影响处理，并在检查表里说明理由。
- **每条记录必须包含**：
  - 候选完整 SHA 与版本标签；
  - runtime 与 vendor CLI 版本（如 `opencode` v2.6.0、`claude`/`codex`/`pi`/`dsh` 的 `--version`）；
  - 同 Hub+Node 上**同 session 的 2 个真实 turn**（如 `whoami`/`room_say`、系统提示 marker、工具事件、Turn record），以及 **stop→start 重启恢复同一 session** 的记录；
  - 第二 turn 不冷启动的延迟（接入标准第 10 条要求记录）；
  - 脱敏日志/证据保存位置（不贴 token 或完整日志；注明是否临时目录已归档）。
- **未做项**：逐条显式列出（例如某 runtime 缺真实 vendor CLI 凭据、某 runtime 未做 stop→start 专项，见 [runtime.md](../runtime.md) 状态表），由授权人（Boss）确认后才能发布；不得写成通过或省略。
- 本检查点只规定发布证据要求，不改 `Makefile`/CI 门禁逻辑；`ci.yml` 与 release 门禁接线见 [ci.md](ci.md)（ENG-02）。

## 回退

版本不符、主路径失败、重复副作用或异常写入时，停止推广。

- 数据兼容（部署前后 `PRAGMA user_version` 未变）且已获授权：健康检查失败时 `deploy.sh` 自动切回上一 release、重启并轮询验证健康；健康通过但业务需回退时手工切回上一稳定版本，重跑同一套核对。
- 数据不兼容（schema 已前向迁移）：`deploy.sh` 不自动回滚，会停止服务并输出备份路径、上一 release、`scripts/restore-backup.sh` 与 runbook 指引；先停止写入，交 Boss 决定。向前修复，或在明确授权后用 `scripts/restore-backup.sh <部署前备份> /var/lib/agent-groups --force` 恢复备份（会丢失快照后写入）再切回旧二进制。不直接覆盖数据库，也不把旧二进制指向已迁移的库。
- 代码可以单独回退，已经合入的回归测试要保留。
- 具体命令与决策树见 [runbook §6](runbook.md#6-日常升级与回滚决策树) 与 [§7](runbook.md#7-备份校验与恢复)。

## 事故

| 遇到 | 马上做 | 怎样算恢复 |
|---|---|---|
| 主干坏了、疑似泄密、数据损坏 | 暂停相关合并和发布，记录影响和最后正常的版本。安全问题按[安全说明](../../SECURITY.md)私下报告 | 止损完成，由另一人验证，补上回归测试 |
| 消息没送到、队列满、没有回复 | 停止催促和重复执行，记下时间、节点、issue、seq 和错误码 | 核对实际送达和副作用，只补没执行的部分 |
| 缺权限、依赖或账号 | 报 BLOCKED，写明要谁提供什么、什么时候再看，Leader 先安排别的 | 条件到位，重跑被挡住的检查 |
| Boss 叫停或改范围 | 安全结束手上这一步，列出还在进行的外部动作，确认已停 | Boss 明确恢复，Leader 重新 Frame |
| 凭据疑似泄露 | 按 [runbook §8](runbook.md#8-凭据与-token-轮换) 轮换对应凭据（provider key / boss token / 撤销并重建节点），按 [安全说明](../../SECURITY.md) 私下报告 | 旧凭据失效，核查日志与影响范围，记录处理结果 |

房间写不进去时先在别处记下，恢复后补报。
