# 发布、回退和事故

合并不等于发布。发布、回退和正式数据操作都要 Boss 另行授权。部署命令与脚本见 `scripts/deploy.sh` 和 `deploy/`；可复制执行的安装、凭据注入、备份恢复、升级回滚与卸载步骤见 [运维 runbook](runbook.md)。

**运行用户与权限**：官方默认部署以 root 运行 Hub、本地 Node 与所有 Agent runtime（unit `User=root`、`HOME=/root`，`scripts/deploy.sh` 默认 `DEPLOY_USER=root`）；这是 Boss 2026-12-28 已接受的部署决策，风险、爆炸半径与部署者责任见 [SECURITY.md](../../SECURITY.md#部署运行用户与-root-运行风险已接受决策2026-12-28)，非 root 与 systemd 隔离只是可选加固（见 [runbook §5](runbook.md#5-运行用户与权限root-已接受可选加固)）。

## 发布

1. **定版本**。固定候选 SHA、目标环境、上一稳定版本和操作者。在这个 SHA 上跑 `make verify`，真实环境里测不到的逐条列出。必测的没完成，不发布。
2. **定退路**。确认备份能恢复、旧版能不能读新数据、出现什么就停。备份与回滚决策树见 [runbook §6–7](runbook.md#6-日常升级与回滚决策树)。
3. **拿授权**。Boss 同意版本、环境和回退边界后，才能推 `v*` 标签或手动触发发布，两者都会部署。`.github/workflows/release.yml` 已内置门禁：`ancestry`（发布提交须同时是 `origin/main` 与 `origin/restart` 的祖先）→ `verify`（同 SHA 跑完整 `make verify`）→ `build`（同 SHA 调 `make release` 产出 Linux/amd64 二进制、node-dist、checksum 与 `dist/build-info.json`）→ `deploy`（`environment: production`）。`production` 的 required reviewers、分支保护与 required checks 仍需 GitHub 管理员在仓库 Settings 中配置（仓库文件本身无法强制，未配置时不会产生审批或保护）；**当前为 private GitHub 仓库，Boss 已确认（2026-12-28）这些远端配置暂不做**，因此发布门禁依赖本地同 SHA `make verify` 证据与 Boss 授权记录；同 SHA 的 `make verify` 证据（workflow 会留存 `release-verify-log` artifact）与授权记录仍须随发布记录人工留存（见下方检查表）。
4. **发布后核对**。看实际版本、Hub 健康、Node 重连，再走一遍从请求到验收的最短路径。记录时间、版本、结果和脱敏证据。

不能拿正式标签试验发布流程。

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

## 当前候选记录（2026-12-28，已获授权，未发布）

- **代码候选**：生产代码候选 `78dfd40731d343fc80083ab0482a3cee4315d1c7`（架构整理 + B1/B3/A4 + fake script save race 修复）；最新分支提交 `44b6c600e9405e8f8b1f3c1a2aad91b393d8fd28`（`issue/10-integration`，仅新增/修改真实 runtime 门控测试与文档，不改生产代码）。仍需 PR #95 合并到 `restart` 与 `main`（`release.yml` 的 `ancestry` 要求），未推 `v*` 标签、未触发 deploy。
- **Boss 授权（2026-12-28）**：版本 `0.2.0-alpha.1`；**可合并到 `main`**；T5「危险或花钱要先问」按现有口径可接受；其余未验证项放到首版本发布后测试；其余事项 OK。Boss 同时确认：**当前部署的 hub 上的数据可以都清空，由 Boss 手动走创建流程**。发布/部署操作仍按下方检查表执行并留存记录。
- **验证证据**：同一代码候选上 `make verify` 首跑失败仅因已知 `TestRunWSSnapshotFramesAndHello` 超时（孤立 `-race` 0.67s 通过）；同 SHA 完整复跑 **VERIFY OK**（10:57：`check` web 95/1146 + preview 25 + PR gate OK；`test-contract` 架构 1.45s + conformance 55.2s；`test-race` 全通过；`test-distributed` F1–F11 ALL PASS 63.3s；`e2e` 64/64 255.8s）。`make e2e` 另连续两次 64/64（252.4s / 256.0s），与 verify 内 e2e 合计连续三次全通过。`44b6c600` 上已跑 `make check` 全绿（Go 全包、web 95 files / 1146 tests、preview 25 项、`PR gate OK`；日志 `.dev/evidence/make-check-real-runtime-20261228205417.txt`，Node 24 PATH）；release workflow 会在标签 SHA 上再跑完整 `make verify` 并留存 `release-verify-log` artifact。日志保存在本机 `.dev/evidence/`（`.gitignore`，不入库）并在 PR #95 记录 SHA/命令/sha256；按本地构建环境为准。
- **真实试跑（同一候选二进制，`bin/agent-groups` sha256 `759f1482b19cf3044062184c40f334e12a1b6de2be2b38a840214fbd1f080b87`）**：
  - T3 重跑通过：25m57s，2 项目各 2 issue 全部 `accepted`，Boss 仅 kickoff 1 条消息、零干预；记录 `docs/project/trials/2026-12-28-t3-rerun.md`，证据 `docs/project/trials/evidence/t3-rerun-20261228/`。
  - T4 通过：18m40s，改方向后旧 issue/2 task 取消、旧 Niuma 归档，新「番茄钟」issue accepted，25s 观察无回退，最终工作区仅 5 个番茄钟文件；记录 `docs/project/trials/2026-12-28-t4.md`，证据 `docs/project/trials/evidence/t4-attempt1-20261228/`。
  - T1/T2 候选重跑：T1 通过但有附加问题未附建议的小偏差（20s）；T2 通过（1m57s）；记录 `docs/project/trials/2026-12-28-t1-t2-rerun.md`，证据 `docs/project/trials/evidence/t1-rerun-20261228/`、`t2-rerun-20261228/`。
  - T5：`docs/project/trials/2026-12-28-t5.md`；4.14 约束中「危险或花钱的事要先问」未触发，Boss 已确认按现有口径可接受；T1 小偏差记录为观察项；其余约束守住。历史 T1/T2/T3（旧版本）记录保留不改。
- **真实 runtime 证据（ENG-06，2026-12-28 补齐）**：在 `44b6c600` 上运行门控矩阵（`AG_RUN_REAL_DRIVER_INTEGRATION=1 AG_RUN_DSH_INTEGRATION=1 OPENCODE_REAL_TEST=1`，`OPENCODE_API_KEY`/`OPENCODE_GO_API_KEY` 只经 env；Node 24 + 可用 pnpm），**17 项全部通过**（约 162s + 1.5s），证据 `.dev/evidence/real-runtime-matrix-20261228204847.txt`（sha256 `0602aa3571504e959588f480a32c81f6963397fbf7474af360c47b4e8f9c783a`）：
  - 版本：Claude Code 2.1.358（`haiku`）、`codex-cli 0.134.0`（`gpt-5.6-luna`）、`pi 1.6.0`、`dsh 0.2.2-rc.5`、`opencode v2.6.0`（后三者 `opencode-go/deepseek-v4.1-flash`）。
  - basic 两轮同 session：Claude/Codex/Pi/DSH/OpenCode 均通过；Pi/DSH/OpenCode 真实两轮 `PONG`/`PONG2` session 不变（4.05s/4.27s/4.33s）。
  - 忙时 steer：Claude/Codex/Pi/DSH/OpenCode 均 `applied=steer`，单 `turn.finished`、回复 `STEERED` 不含 `FIRST_DONE`，同 session 第二轮 `SECOND_DONE` 成功。
  - 忙时 cancel：Claude cancel（`cancelled`）、Codex/Pi/DSH cancel（`interrupted`/`aborted`）、OpenCode cancel（`cancelled`）均成功；`Cancel` ack <=5ms，取消事件 21–25ms，无 `FIRST_DONE`，只 1 个 `turn.finished`，同 session 下一轮 `AFTER_CANCEL` 成功。OpenCode cancel 稳定时机后 5/5 通过（`real-opencode-cancel-wait-exec-20261228203626.txt`，sha256 `977bb9fddd78b0ef8c0d17a19d01f270e2db363c5b72c4f178ac1237638cfbf1`），DSH cancel 5/5 通过（`real-dsh-cancel-6s-20261228204746.txt`，sha256 `7f247852e1f49482a4d63b9ae27457c897f26af2243b03cf794be13da46aacc0`）。
  - DSH 控制面 + MCP 真实 Host 测试通过；OpenCode 真实 v2.6 规则层测试通过。
  - 已知真实模型边界：OpenCode/DSH 在工具真正执行前极早取消时，cancel 仍立即成功、session 可继续，但下一轮模型可能继续旧指令；测试已按“工具开始执行后再取消”覆盖忙时取消，早期取消观察项留待首版本后评估（见 [runtime.md](../runtime.md)「真实 runtime 矩阵验证」）。
  - **首版本发布后确认/测试项**：T5「危险或花钱要先问」口径按 Boss 决定发布后测试；早期取消后的模型续跑观察项；其余未做真实环境项包括各 runtime 同 Hub+Node 的 stop→start 会话恢复专项（OpenCode 已有 M10 真实两轮含 stop→start）、Boss 插话的 Claude Code 真实 UI 场景（仅 E2E F13 fake runtime 与 T4 OpenCode 真机）、OpenCode `permission.asked→reply→ReadTool` 端到端与 own-tmp/symlink 拒绝、Pi reset-session 真实 smoke。
- **数据库与部署提醒**：相对 `restart`（`9dca50ba`）本候选 schema 含 `agents.restart_pending` 与 `agent_token_usage` 表（直接改 `schema.sql`，`user_version=100`）；若上一稳定版本没有这些 schema，切回旧二进制前需按 [runbook §6.3](runbook.md#63-回滚决策树) 处理（不能直接让旧二进制读新库）。`ENG-02` 远端 required reviewers / 分支保护 / required checks 按 Boss 2026-12-28 决定暂不配置（private 仓库），发布需依赖本记录与 Boss 授权。
- **发布前仍需**：PR #95 合并到 `restart`/`main`；推 `v0.2.0-alpha.1` 标签或在合并后手动触发 release workflow 执行 verify→build→deploy；按检查表完成部署前备份/恢复边界确认、部署后健康核对，并在确认后清空当前部署 hub 数据交 Boss 手动走创建流程。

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
