# 准备环境

需要 Go 1.27+、Node 24（根 `.nvmrc`）、pnpm 10（`web/package.json` 的 `packageManager`）、make、Git、sqlite3。

```bash
# 在仓库根（restart 分支）
git fetch origin
scripts/dev/task-new.sh <branch>        # 默认从 origin/restart 开；也可显式传 [base]

# 在新 worktree 里
. .dev/env.sh      # 按 .nvmrc / packageManager 选 Node 24 + pnpm 10，版本不符会报错
make check
```

- `task-new.sh` 默认 base 是 `origin/restart`（可用 `AG_TASK_BASE` 覆盖）；`.dev/env.sh` 按 `.nvmrc` 选择并校验 Node 大版本，找不到 Node 24 时可用 `AG_NODE_BIN` 指定 bin 目录（或先 `fnm use 24`）；`.dev/bin/pnpm` 按 `web/package.json` 的 `packageManager` 选择并校验 pnpm 版本，可用 `AG_PNPM` 指定（不硬编码本机缓存路径）。
- `task-done.sh` 默认按 `origin/restart` 判断任务分支是否已合并；集成分支不同时传 `[integration]` 或设置 `AG_INTEGRATION_BRANCH`（例如 `AG_INTEGRATION_BRANCH=issue/10-integration`）。

- 开发用 `make dev`（数据在 `.dev/data`），`make run` 用项目内 `./data`。
- `make e2e` 默认 4 个并行 shard（端口 46401–46404），不要和 `make test-distributed` 并发。
- 日志、截图和测试数据先脱敏。构建产物、密钥和测试输出不进仓库。
- 缺写权限时继续做只读分析，明确说明交付受阻。

## 在一台新节点上开工

1. **平台**：节点在线，能力上报里有可用的 Runtime。没有就记录具体错误。
2. **路径**：Node 由 fnm 管理时，确认它在节点进程的 PATH 里。umask 不同（077 和 022）会让文件权限测试误报。
3. **凭据**：每个节点用自己的 SSH key，`git fetch` 能非交互跑通。模型凭据由平台注入，不落盘。
4. **仓库**：每台机器自己 clone，工作树不跨机器共享。跨机交付时，从接收方节点实际打开一次成果。
5. **冒烟**：`make check` 通过，并在获准的测试环境完成一次最小收发。
