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

## 历史发布记录（v0.2.0-alpha.1 起）

2026-12-31（#84 T4）起，**版本历史 / 变更归 Hub 项目知识库**，本页不再维护逐版本明细（避免两套并行）：

- 版本历史与变更（已发布版本的日期、tag、run 链接与主要变更）：Hub 项目知识库 `operations/releases/changelog.md`
- 已合入 main、尚未发布的变更：Hub `operations/releases/incoming.md`
- Release Train 规则（main 不停 / 候选→tag→自动发布 / 授权 / 文档结构 / 维护者）：Hub `operations/releases/README.md`
- 完整验证 / 部署 / 产物证据：对应 GitHub Actions run 与 artifact（知识库不重复抄录）

历史 `v0.2.0-alpha.1` / `alpha.2` / `alpha.3` 的部署记录正文保留在 git 历史（本页 2026-12-31 之前的版本：`git log --follow -- docs/engineering/release.md`）。Hub `operations/releases/changelog.md` 目前记到 v0.2.0-alpha.6（2026-12-30 09:50Z，tag → GitHub Actions 发布火车）及 v0.2.0-alpha.5（2026-12-30 00:02Z，当时为本地 make release + deploy 的历史方式）。

**职责分工**：**CoS** 维护 Hub `operations/releases/**`（`README` / `incoming` / `changelog`）；**文档 Track** 维护仓库 `docs/engineering/` 下的流程页（本页、`ci.md`、`runbook.md`），与 Hub 互链、不重复正文。本页保留：发布火车 / 发布构建 / 发布检查表 / 真实 runtime 证据检查点 / 回退 / 事故。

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
