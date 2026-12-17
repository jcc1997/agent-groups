# M13 验收记录：v1.0.0 发布（2026-12-17）

- 状态：**M13 完成（2026-12-17）**。`v1.0.0` tag + GitHub Release + release notes；生产部署验证通过且可回滚；发布目标达成。
- 生产实例：`https://43-153-79-19.sslip.io`（`43.153.79.19`，systemd + Caddy + Let's Encrypt）。
- 前置：[M12 验收记录](m12-acceptance.md)（流水线/TLS/公网 Node/备份回滚已通过）。
- 用户文档：[v1.0.0 release notes](../release-notes/v1.0.0.md)、[CHANGELOG](../../CHANGELOG.md)、[部署指南](../guide/deploy.md)。

## 1. 发布产物

| 项 | 结果 |
|---|---|
| Git tag | **`v1.0.0`** → commit `b31ff8aa4a3e714b70edc3efc2963b4c25afa257`（`docs(release): close out M10/M12 and prepare v1.0.0`） |
| GitHub Release | <https://github.com/jcc1997/agent-groups/releases/tag/v1.0.0>（published 2026-12-17T12:44:28Z，非 draft / 非 prerelease） |
| Release notes | [docs/release-notes/v1.0.0.md](../release-notes/v1.0.0.md)；同时更新 `CHANGELOG.md` 为 `v1.0.0 — 2026-12-17` |
| Release workflow | run `50055180011`：**success**（PR gate → Linux build → version verify → SSH deploy → health） |
| 生产 release | `/opt/agent-groups/releases/20261217T124340Z-v1.0.0`（`current` 指向它；上一版 `v1.0.0-rc.6` 保留） |
| 公网 health | `GET https://43-153-79-19.sslip.io/api/v1/health` → **200**，`version=v1.0.0`，`started_at=2026-12-17T12:43:43Z`；首页 HTTP 200 / TLS verify 0 |
| 部署前备份 | `/var/backups/agent-groups/data-20261217T124340Z.tgz`（49K） |
| 生产数据 | 干净初始状态：`onboardingCompleted=false`、agents 0 / rooms 0 / projects 0 / nodes 1（本机）、schema 9；`server.public_url` 已持久化；重启后 boss token 仍有效 |

## 2. v1.0.0 最终门禁（本地，2026-12-17）

- `make check`：**PR gate OK**（gofmt / go vet / `go test ./...` / 前端 typecheck）。
- `make e2e`：**32/32 passed**（1.3m，单 runner，`E2E_HUB_PORT=45990`）。首次跑为 **31/32**，命中已知 `08-autogit` SQLite `database is locked (517)` 偶发竞态；立即复跑 32/32。**该偶发问题未在本版修复**（已知项，后续自举 backlog）。
- 分布式 F1–F11：**ALL PASS，65.3s**（`node test/distributed/run.mjs --bin "$PWD/bin/agent-groups" --strict --timeout 40`）。
- M10 真实 OpenCode 2-turn smoke：PASS（见 [m10-closeout.md](m10-closeout.md)）。
- M12 验收：PASS（见 [m12-acceptance.md](m12-acceptance.md)）。
- 本轮新增的测试稳定性修复：`internal/runtime/adapters/claude/claude_test.go` 读取 fake CLI 的 args dump 前改为 5s 轮询（原测试假定 child 早已启动，机器忙时偶发 `no such file`）；opencode 的 server-crash fake 修复已在 rc.6（`4075109`）。两者反复压力通过。

## 3. 发布流程与回滚

1. 收口文档、测试修复与 release notes 提交到 `main`（`b31ff8a`），本地 `make check` / E2E / distributed 通过。
2. 打 `v1.0.0` annotated tag 并 push → `.github/workflows/release.yml` 自动运行并通过 → 生产切到 `v1.0.0` → health 返回 `v1.0.0`。
3. 创建 GitHub Release v1.0.0（notes 来自 `docs/release-notes/v1.0.0.md`）。
4. 可回滚性：M12 已验证手工切 release + 两次自动回滚（不兼容二进制 / 版本不匹配）；本次发布前快照保留。回滚上一版为 `v1.0.0-rc.6`，但其前为 `rc.4`（缺公网 Host guard）；**正式 v1 之后的正常回滚目标是已修复的 v1 系列**。

## 4. 发布后状态与后续

- 生产实例干净待用：未通过验收探针留下 agent / room / 节点；首次登录后按 `/setup` 8 步 onboarding 完成设置（boss 登录链接只在服务器 journal：`journalctl -u agent-groups-hub | grep 'open:'`）。
- **M14 自举待开始**：等 boss 实际开始使用生产实例后触发；工程侧自举 skill 尚未交付；真实迭代由 boss 操作，不由 lead 代跑。**Stage 5 仍进行中，boss 验收 M14 后关闭**。
- 已知项/未覆盖：无 HA、无异地备份、无自动 token 轮换计划；`08-autogit` E2E 偶发锁未修复；OpenCode 真实 steer/cancel/permission 等未真机实测；Pi 真机回合未验收；**无 LICENSE 文件，待 boss 决定**。
