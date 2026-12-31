# 每个 task 的规则

- 只在自己的 worktree 里干活，不碰别的 worktree 和主目录。
- 每个 shell 先 `. .dev/env.sh`（按 `.nvmrc` / `packageManager` 选 Node 24、pnpm 10，版本不符会报错）。`.dev/` 是 git 忽略的，`.dev/brief.md` 就是你的 Brief。
- 绝不读、启动或改动 `~/.agent-groups`、`~/.agent-groups-node` 或正式 Hub；需要数据目录时用新建的 `mktemp -d`，并传 `--data-dir`。
- 不用 `git stash`。
- 只跑 Brief 写明的本 task 测试；Brief 没要求就不跑整套 E2E 或 `make check`。
- Brief 没说就不要再改别的文档，文档在批次末尾统一更新。
- 加测试先写会失败的测试；不跳过、不删、不削弱已有测试。必须去掉的，写清是哪条、为什么。
- 机械改动（改名、批量替换）按 Brief 写的映射用批量命令做（如 `git grep -l … | xargs perl -pi -e …`），让编译和测试列出剩下的；只修替换弄坏的地方。
- 时间目标约 15–20 分钟；卡住约 5 分钟就停下，交回 BLOCKED 并说明知道的。
- 在自己的分支上小步提交，提交信息用英文，只写标题/正文（不要 `Co-Authored-By` 行）。推送分支，不开 PR、不合并。
- 交回（Handback）写清：DONE / ISSUES / BLOCKED、提交、每条验收的真实结果和耗时、没验证的。失败就写成失败。
- 清理：单个 task 完成后用 `scripts/dev/task-done.sh <branch>`；批量回收 merged+clean worktree/已合分支用 `scripts/dev/gc-worktrees.sh`（默认 dry-run，`--apply` 才真删，支持 `--delete-remote` / `--prune-caches` / `--min-free-gb`；安全边界见 `docs/engineering/worktree-gc.md`）。
- 迁移仓库路径（出 `~/Desktop` TCC 区）：`scripts/dev/migrate-repo.sh` 先做 dry-run 清点（worktree/dirty/unmerged/绝对软链/`.dev/env.sh`），mv 后用 `--apply` 修 `git worktree repair` + 相对软链 + env.sh（#90，窗口内由 CoS 协调执行）。
