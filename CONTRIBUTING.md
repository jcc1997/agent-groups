# Contributing to Agent Groups

感谢参与！本项目是自托管的 AI 团队协作平台（Go Hub + Node 执行面 + 内嵌 Web UI）。

## 环境与命令

需要 Go 1.27+、Node 24 + pnpm、git；至少一个 runtime CLI 可选（Claude / Codex / Pi / DSH / OpenCode）。开发/测试使用 `.dev/data`、`./data` 或一次性临时目录；**不要用测试数据覆盖 `~/.agent-groups`**。

```bash
make build       # 构建前端并内嵌 → bin/agent-groups
make check       # gofmt / go vet / Go 全测 / 前端 typecheck（PR gate；尚未接 test:unit，见 G3）
(cd web && pnpm test:unit)            # W1 Vitest 单测（16 tests；CI 接线前显式执行）
make e2e         # 构建后 40 个 Playwright E2E（含 E1 隔离；单 runner；端口 45990）
make test        # go test ./...
go test ./test/architecture -count=1  # G2 架构边界测试
go test ./internal/runtime -run TestRuntimeConformance -count=3 -v  # R1 五 runtime 契约
make dev         # Vite HMR + hub 热重载（.dev/data）
```

- 涉及前端/流程：至少跑 `make check`，必要时 `make e2e`；涉及分布式：先 `make build`，再跑 `node test/distributed/run.mjs --bin ./bin/agent-groups --strict`；N1 窗口：`node test/distributed/delivery-windows.mjs --bin ./bin/agent-groups --timeout 25`（`--retry-max 0` 可加）。
- 测试快速索引：单测/组件在 `web/test/`（[README](web/test/README.md)）；架构边界在 `test/architecture/`；关闭走查与隔离在 `test/e2e/`（[e2e-isolation](docs/engineering/e2e-isolation.md)）；投递语义见 [delivery-semantics](docs/engineering/delivery-semantics.md)；R1 契约见 [conformance README](internal/runtime/testdata/conformance/README.md)。当前仍无 PR/main CI 工作流（G1/G3 待做），本地证据需挂确切 SHA。
- 只改文档时：`git diff --check` + 相对链接检查即可；不需要跑完整门禁。

## 仓库约定（先读）

- [AGENTS.md](AGENTS.md)：架构分层（Hub 提供能力，协作习惯放指引）、数据目录规则、runtime 接入标准（**per-agent 常驻 driver；不接受 one-shot，不保留 fallback**）。
- [docs/README.md](docs/README.md)：v1 文档索引；[docs/architecture.md](docs/architecture.md)、[docs/collaboration.md](docs/collaboration.md)、[docs/runtime.md](docs/runtime.md) 是当前实现摘要。
- [docs/engineering/improvement-plan.md](docs/engineering/improvement-plan.md)：整改计划与 **2026-12-18 执行状态**（W1/A1/G2/E1/N1/R1、SQLite/node-local 已合入；G1/G3 等待做；复核 follow-ups 见 [self-bootstrap-case §7](docs/engineering/self-bootstrap-case.md)）。
- 文档与代码行为同步更新；不要写未完成功能为已完成（M10、M12、M13 已完成；M14 自举已于 2026-12-18 开始，生产 `v1.0.1-m14fix7`；见 [M10 收口](docs/stage5/m10-closeout.md)、[M12 验收](docs/stage5/m12-acceptance.md)、[release notes](docs/release-notes/v1.0.0.md) 与 [自举案例](docs/engineering/self-bootstrap-case.md)）。

## 开发原则

- 领域层不直接依赖 SQLite/HTTP/runtime 实现；能力放 Hub，协作方式写 skills/prompt（见 AGENTS.md）。
- 数据库迁移 append-only（`schema_vN.sql`）；不要修改已发布 schema 文件。
- 不提交构建产物、`.dev/`/`data/`、日志、凭据或 token；测试只用 `.dev/data` / 临时目录。
- 新 runtime 按 [docs/runtime-integration-standard.md](docs/runtime-integration-standard.md) 的 10 条标准接入；必须有 fake long-lived driver 单测 + 真实 2-turn smoke。
- 改动涉及权限/知识根时同时更新 [docs/architecture.md](docs/architecture.md) 与 [docs/collaboration.md](docs/collaboration.md)。

## 提交与 PR

- 小步提交，说明动机/行为变化/验证命令与结果；不伪造测试证据。
- 不把内部过程文档（`docs/stage5/` 的 milestone 记录）当对外合同；v1 文档入口是 [docs/README.md](docs/README.md)。
- 题目/分支/提交信息用清晰的英文或中文均可；涉及 UI 变更请附前后行为说明。

## 许可证

仓库当前**没有 LICENSE 文件**（待 boss 决定）；在添加 LICENSE 前，请勿假定任何开源许可或复制分发本仓库代码。
