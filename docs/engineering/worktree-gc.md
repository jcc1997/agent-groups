# work-mac worktree / 分支自动清理（gc-worktrees.sh）

2026-12-30 · #81 T81a。背景：work-mac 磁盘曾用到 100%（458MiB free），手工清过一轮（33 个 merged+clean worktree、335 本地已合分支、395 远端已合分支）后到 106Gi free。本页把可重复的部分做成脚本：`scripts/dev/gc-worktrees.sh`。

> 仓库路径要迁出 Desktop（`~/Desktop/agent/agent-group` → `~/agent-group`，macOS TCC，见 [runbook §9.3](runbook.md) 的「work-mac 仓库路径与 macOS TCC 授权」）：迁移会改 `.worktrees/*` 的 gitdir 指针、`node_modules` 软链和 `.dev/env.sh`，用 `scripts/dev/migrate-repo.sh` 统一修复，不靠本页的 gc 脚本。

## 用法

```bash
# 默认 dry-run：只打印计划，不删任何东西
scripts/dev/gc-worktrees.sh

# 真的删：merged+clean worktree + 已合本地分支
scripts/dev/gc-worktrees.sh --apply

# 再加：删已合 origin 分支（opt-in）
scripts/dev/gc-worktrees.sh --apply --delete-remote

# 再加：pnpm store prune + 老 .dev/evidence 清理
scripts/dev/gc-worktrees.sh --apply --prune-caches --evidence-days 14

# 低磁盘阈值触发：可用空间 >= 10GiB 时直接退出，< 10GiB 才清
scripts/dev/gc-worktrees.sh --apply --min-free-gb 10 --prune-caches
```

| 选项 | 说明 |
|---|---|
| `--apply` | 真删（默认 dry-run，仅打印 `would ...`） |
| `--integration <ref>` | 合并基准，默认 `$AG_INTEGRATION_BRANCH` → `origin/main` |
| `--min-free-gb <n>` | 可用空间 ≥ n GiB 时整轮跳过（0=不检查，默认 0） |
| `--delete-remote` | 额外删 `origin/*` 已合分支（默认关；会先 `git remote prune origin`） |
| `--prune-caches` | 额外 `pnpm store prune` + 删 `.dev/evidence` 里超过 `--evidence-days` 的文件 |
| `--evidence-days <n>` | 证据保留天数，默认 14 |
| `--keep <substr>` | 保护路径/分支名包含 `<substr>` 的项（可重复） |
| `--no-inuse-check` | 跳过 `lsof` 进程检查（大主机上 lsof 慢）；默认检查 |

输出：每项动作一行（`removed worktree: <path> (<branch>)`、`removed local branch: <name>`、`removed remote branch: origin/<name>`，dry-run 为 `would ...`）；结尾 summary 给计数、kept 统计和 `disk free: before -> after`（`df -Pk`）。退出码：0 成功（含无可清理/阈值跳过）；1 有单项失败（其余继续）；2 参数错误。

## 安全边界（这些永远不删）

- 只处理 `<root>/.worktrees/*` 下的 worktree；主 checkout 与 `.worktrees` 之外的路径不碰。
- 一个 worktree 只有同时满足下列条件才会 `git worktree remove`：`git status --short` 为空（无 staged/unstaged/untracked 改动）、不在 `git worktree lock`、不是当前 cwd、没有进程 cwd 在其中（`lsof -d cwd`，可用 `--no-inuse-check` 关）、不是别的 worktree 的 `web/node_modules` 或 `test/e2e/node_modules` 软链目标、不匹配 `--keep`、且其分支 HEAD 已合入 integration ref（默认 `origin/main`，用 `git branch --merged <ref>` 判定）。
- dirty（modified/untracked）、unmerged、detached HEAD、locked 的 worktree 一律保留。
- 本地分支只在「已合入 integration ref 且没有被任何 worktree checkout」时 `git branch -D`（`main` 不动）。
- 远端分支默认不删；`--delete-remote` 才删，且只删「已合入 integration ref、本地无 checkout、不匹配 `--keep`」的 `origin/*`；删除前先 `git remote prune origin` 清掉远端已不存在的 stale remote-tracking ref。
- `--keep verify-alpha5-main` 可以显式保护软链源；现在即使不写，软链源也会自动保留（见上）。

## 定期运行（launchd / cron）

建议两条：

1. 每周一次做常规回收：`--apply --delete-remote`
2. 每小时做低磁盘水位触发：`--apply --min-free-gb 10 --prune-caches`

crontab 示例（在能拿到仓库绝对路径的机器上）：

```cron
17 3 * * 0  cd /path/to/agent-group && scripts/dev/gc-worktrees.sh --apply --delete-remote >> .dev/gc-worktrees.log 2>&1
7 * * * *   cd /path/to/agent-group && scripts/dev/gc-worktrees.sh --apply --min-free-gb 10 --prune-caches >> .dev/gc-worktrees.log 2>&1
```

launchd 示例：把 `scripts/dev/gc-worktrees.launchd.plist.example` 里的 `__REPO_ROOT__` 换成仓库绝对路径，拷到 `~/Library/LaunchAgents/com.agent-groups.gc-worktrees.plist`，再 `launchctl load -w ~/Library/LaunchAgents/com.agent-groups.gc-worktrees.plist`。

注意：cron/launchd 的 PATH 通常没有 Node 24/pnpm；`--prune-caches` 找不到 pnpm 时会打印跳过、不影响其余步骤。想包含 pnpm prune 就在命令前加 `. /path/to/repo/.dev/env.sh &&`（或设置 PATH）。

## 自测

```bash
bash scripts/test-dev-gc-worktrees.sh
```

在临时目录建 seed repo + bare remote + worktree，覆盖：默认 dry-run 不删；`--apply` 只删 merged+clean（dirty modified/untracked、unmerged、locked、`--keep`、当前目录、被进程当 cwd、作为 node_modules 软链源 均保留）；已合本地分支删除、未合保留；`--min-free-gb` 达标时跳过、低于阈值时执行；`--delete-remote` 只删已合远端分支；`--prune-caches --evidence-days` 只删老证据。全部在临时目录内完成，不碰真实仓库、真实 `.worktrees` 或网络。

## 与 task-done.sh 的关系

`scripts/dev/task-done.sh <branch>` 仍是「单个 task 完成后立刻清掉它的 worktree+分支」的手动入口（默认按 `origin/main` 判 merged）；`gc-worktrees.sh` 是周期性兜底，把漏掉的 merged+clean worktree / 已合分支 / 旧证据 / pnpm 缓存按同一套安全规则批量回收。
