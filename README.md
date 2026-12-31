# Agent Groups

**让一个人带起一支会自己往前走的 AI 团队。**

你是 Boss：说清想要什么，做取舍、看结果。CoS 陪在身边推进；Leader 对结果负责，组织 Niuma 完成具体工作，再把结果和新想法带回给你。

它运行在你自己的机器上，支持 Claude Code、Codex、Pi、DSH 和 OpenCode，数据默认留在本地。

## 怎么开始看

| 你想 | 看这里 |
|---|---|
| 查所有文档 | [文档索引](docs/README.md) |
| 参与开发（人或 Agent） | [AGENTS.md](AGENTS.md) |
| 用哪些词、什么意思 | [术语](docs/glossary.md) |
| 产品怎么协作 | [协作指引](docs/collaboration.md) |
| 整体架构 | [架构](docs/architecture.md) |

## 开发入口

需要 Go 1.27+、Node 24、pnpm、git，以及至少一个已登录的 Agent Runtime（见 [Runtime](docs/runtime.md)）。

```bash
make build
./bin/ag --data-dir ./data
```

`bin/ag` 与 `bin/agent-groups` 是同一个二进制（`make build` 同时产出，`ag` 是指向 `agent-groups` 的相对 symlink）——`ag` 与 `agent-groups` 两个名字等价，argv[0] 不影响行为。

- `make dev` 启动 Vite + Hub，固定使用 `.dev/data`（仅测试）；改 `cmd/`、`internal/`（含嵌入的提示词、skill、schema 与 `webdist/files`）或 `go.mod`/`go.sum` 会自动重建重启 Hub。
- 不带 `--data-dir` 时，构建出的 binary 默认使用 `~/.agent-groups`，这是正式数据目录，不要用测试数据覆盖。
- 检查与发布流程见 [验证入口](docs/engineering/ci.md) 和 [发布、回退和事故](docs/engineering/release.md)。
- 正式部署的安装、凭据注入、备份恢复、升级回滚与卸载见 [运维 runbook](docs/engineering/runbook.md)。
- 远端执行节点（Node）安装/卸载：`scripts/install-node.sh` 一次装好 `ag`/`agent-groups`、macOS launchd 或 Linux systemd 服务和 PATH，并可用 join token 直接接入 Hub；`scripts/uninstall-node.sh` 对口卸载（默认保留数据，仅 `--purge-data` 才删），见 [运维 runbook §9](docs/engineering/runbook.md#9-node-部署与升级)（安装 §9.1、卸载/重装 §9.4、逐项检查清单 §12）。
- 仓库目前没有 LICENSE 文件，添加之前请勿假定可以复制或分发。

安全边界和报告方式见 [SECURITY.md](SECURITY.md)。
