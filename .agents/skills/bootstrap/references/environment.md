# 准备环境

需要 Go 1.27+、Node 24、pnpm 10、make、Git、sqlite3。

```bash
# 自己的检出
git status -sb
git fetch origin
git rev-parse origin/main
git worktree add ../ag-<slug> -b <分支名> origin/main

# 在新工作树里
(cd web && pnpm install --frozen-lockfile)
make check

# 要跑浏览器测试时
(cd test/e2e && npm ci && npx playwright install chromium)
```

- 开发用 `make dev`（数据在 `.dev/data`），`make run` 用项目内 `./data`。
- `make e2e` 使用固定端口 45990，同一台机器上只能串行跑。
- 日志、截图和测试数据先脱敏。构建产物、密钥和测试输出不进仓库。
- 缺写权限时继续做只读分析，明确说明交付受阻。

## 在一台新节点上开工

1. **平台**：节点在线，能力上报里有可用的 Runtime。没有就记录具体错误。
2. **路径**：Node 由 fnm 管理时，确认它在节点进程的 PATH 里。umask 不同（077 和 022）会让文件权限测试误报。
3. **凭据**：每个节点用自己的 SSH key，`git fetch` 能非交互跑通。模型凭据由平台注入，不落盘。
4. **仓库**：每台机器自己 clone，工作树不跨机器共享。跨机交付时，从接收方节点实际打开一次成果。
5. **冒烟**：`make check` 通过，并在获准的测试环境完成一次最小收发。
