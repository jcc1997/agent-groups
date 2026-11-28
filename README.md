# Agent Groups

> **MVP 已冻结（2026-11-27）**：本仓库是验证原型，不是真实产品的前身。结论见 [`docs/mvp-final/`](docs/mvp-final/README.md)；真实产品另起仓库。

让一个人管理一支 AI 团队的单机平台。设计与 MVP 范围见 [`docs/mvp.md`](docs/mvp.md)。

## 当前状态

MVP 主线已走通：老板 ↔ leader ↔ niuma ↔ 房间 ↔ 工作区 ↔ 容器 ↔ 知识库。

- 八个领域模块：work / rooms / delivery / todos / inbox / agent / workspace / containers。
- 模块测试 66 个；driver 握手 18 项；M0–M5 各验收脚本全绿。
- 真实链路已验证：直聊与重启恢复（13/13）；真实 leader 建需求/任务/niuma、niuma 在 worktree 写代码并汇报（11/11）；端到端剧本 PASS 12/12（真实 leader + 2 niuma 从 PRD 建成 Todo App 并验收）。
- MVP 验收报告：`docs/mvp-report.md`。
- 全量检查：`bash scripts/test-all.sh`。

## 运行

默认 PATH 上的 Node 可能是 v20；平台要求 Node ≥ 24.9（`node:sqlite`）。脚本会自动解析可用的 Node。

```bash
npm install
npm run typecheck
npm run build:web
npm run smoke          # M0 冒烟：起 hub、验证 HTTP/SSE/DB，退出
npm run hub            # 前台起 hub（http://127.0.0.1:4517）
npm run cli -- hub status
```

数据目录默认 `~/.agent-groups`，可用 `AG_HOME` 覆盖；端口用 `AG_PORT`。

## 结构

```
platform/     底座：store / bus / config / runtime-client / contracts
modules/      领域模块（每个模块一个 index.ts）
hub/          hub 进程入口与 HTTP/SSE 服务
web/          老板界面（Vue 3 + Vite + TS）
cli/          引导命令
scripts/      开发与冒烟脚本
docs/         设计、PRD、MVP 文档
legacy/       历史实现（slice1 与 v0.1），仅供参考
spike/        技术验证脚本与证据
```
