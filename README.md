# Agent Groups

> 一个人管理一支 AI 团队的单机平台。**Stage 4 已完成：单二进制可运行，E2E E1–E10 全绿（ready to use）**。

## 目录

```text
ROADMAP.md          阶段进度 + 当前 handoff（先读）
cmd/                入口（agent-groups hub / adapter / version）
internal/           hub / 领域 / 平台 / infra（设计见 docs/stage3/D1）
docs/stage1~3/      产品定义、ADR、技术方案（已确认）
docs/stage4/        Stage 4 里程碑记录
mvp/                冻结的 MVP（只读参考）
```

## 开发

```bash
make build   # → bin/agent-groups
make test    # go test ./...
make run     # 本地启动 hub（数据目录 ./data）
```

`make build` 会先构建 Vue 前端并内嵌进 Go 二进制。首次启动在数据目录生成 `config.toml`、初始化 `hub.db`，打印带 boss token 的访问 URL（只显示一次），浏览器打开即可使用。
设计依据：[docs/stage3/D7-review-summary.md](docs/stage3/D7-review-summary.md)。

## 入口

- 路线图 / handoff：[ROADMAP.md](ROADMAP.md)
- Stage 1：[docs/stage1/README.md](docs/stage1/README.md)
- Stage 2 ADR：[docs/stage2/decisions/README.md](docs/stage2/decisions/README.md)
- Stage 3 设计：[docs/stage3/README.md](docs/stage3/README.md)
- Stage 4 里程碑：[docs/stage4/README.md](docs/stage4/README.md)
- MVP：[mvp/README.md](mvp/README.md)
