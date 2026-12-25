# Agent Groups

**让一个人带起一支会自己往前走的 AI 团队。**

你是 Boss：给方向，做取舍。Leader 对结果负责，组织 Niuma 完成具体工作，再把结果和新想法带回给你。你不需要盯着每个 Agent，也不用一步步派活。

它运行在你自己的机器上，支持 Claude Code、Codex、Pi、DSH 和 OpenCode，数据默认留在本地。

> **状态：开发中。** 现在可以创建 Leader、派活、开会、验收和管理知识。正在做第一个完整可用的版本：长期 Track、Proposal，以及陪在你身边的 Chief of Staff（取代现在的 Secretary）。见[当前目标](docs/project/strategy.md)。

## 快速开始

需要 Go 1.27+、Node 24、pnpm、git，以及至少一个已登录的 Agent Runtime。OpenCode 的免费模型可以免登录，安装方法见 [Runtime 说明](docs/runtime.md)。

```bash
make build
./bin/agent-groups --data-dir ./data
```

终端会打印一个带一次性 token 的地址，形如 `http://127.0.0.1:4517/?token=agb_xxx`。打开它，跟着引导：

1. 接入执行节点。单机使用时会自动准备好。
2. 创建 Secretary，再创建第一个 Leader 和项目。
3. 进入 Leader 的房间，告诉 Leader 你想要什么。

只想看看界面，不想调用真实模型：

```bash
AG_E2E_FAKE_RUNTIME=1 ./bin/agent-groups --data-dir ./data
```

## 它怎么工作

```mermaid
flowchart LR
  Y[你的浏览器] --> H[Hub<br/>房间、项目、知识、记录]
  H --> A[本机 Node<br/>运行 Agent]
  H --> B[其他机器上的 Node]
```

- **Hub** 是团队协作的地方，保存消息、项目、知识和验收记录。
- **Node** 负责运行 Agent。单机时自动启动，也可以部署到多台机器。
- **协作方式由团队决定。** 产品提供能力，怎么分工、怎么汇报写在可以修改的 Skill 和 Playbook 里。

## 接下来读什么

| 你想 | 看这里 |
|---|---|
| 了解怎么带这支团队 | [核心概念](docs/concepts.md) |
| 学会日常操作 | [使用手册](docs/guide/boss-usage.md) |
| 安装、配置、升级、备份 | [运维手册](docs/guide/operator.md) |
| 把 Agent 放到其他机器上 | [分布式节点](docs/guide/distributed-node.md) |
| 解决问题 | [常见故障](docs/guide/troubleshooting.md) |
| 知道为什么做它 | [创始人来信](FOUNDERS-LETTER.md) |
| 参与开发 | [AGENTS.md](AGENTS.md)，人和 Agent 都从这里开始 |
| 查其他文档 | [文档索引](docs/README.md) |

## 使用前要知道

- **数据目录**：不带 `--data-dir` 时使用 `~/.agent-groups`，这是正式数据，不要用来试验。
- **备份**：文件型数据会自动提交到本地 git，数据库不会。请按[运维手册](docs/guide/operator.md)自行备份。
- **网络**：默认只监听 `127.0.0.1`。不要直接暴露到公网，需要远程访问时先看[部署指南](docs/guide/deploy.md)和[安全说明](SECURITY.md)。
- **Token**：丢失后暂时没有命令行找回方式，请妥善保存。
- **许可证**：仓库目前没有 LICENSE 文件，添加之前请勿假定可以复制或分发。

变更记录见 [CHANGELOG](CHANGELOG.md)。
