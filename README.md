# Agent Groups

**让一个人带起一支会自己往前走的 AI 团队。**

你是 Boss：说清想要什么，做取舍、看结果。CoS 陪在身边推进；Leader 对结果负责，组织 Niuma 完成具体工作，再把结果和新想法带回给你。

它运行在你自己的机器上，支持 Claude Code、Codex、Pi、DSH 和 OpenCode，数据默认留在本地。产品正在按 restart 设计推进第一个可用版本（原 restart 设计稿与阶段目标 / 方法论等文档已于 2026-12-30 过期删除，历史见 Hub 项目知识库 git 历史）。

> 注：需求 / 概念 / 方法论 / 记录等正文在 Hub 项目知识库维护；仓库对应路径只留指针或索引，去哪看见 [文档索引](docs/README.md) 与 [文档分工与信息架构](docs/information-architecture.md)。

## 怎么开始看

| 你想 | 看这里 |
|---|---|
| 了解产品要做什么 / 当前目标 / 方法论 | 原 restart 设计、阶段目标、方法论三篇（`project/prd.md`、`project/strategy.md`、`concepts.md`）已过期删除；从 [文档索引](docs/README.md) 进入现行文档 |
| 参与开发（人或 Agent） | [AGENTS.md](AGENTS.md) |
| 查所有文档 | [文档索引](docs/README.md) |
| 知道为什么做它 | [创始人来信](FOUNDERS-LETTER.md)（正文在 Hub 项目知识库 `founders-letter.md`） |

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
- 正式部署的安装、凭据注入、备份恢复、升级回滚与卸载见 [运维 runbook](docs/engineering/runbook.md)；发布步骤和检查表见 [发布、回退和事故](docs/engineering/release.md)。
- 仓库目前没有 LICENSE 文件，添加之前请勿假定可以复制或分发。

安全边界和报告方式见 [SECURITY.md](SECURITY.md)。
