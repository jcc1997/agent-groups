# Agent Groups MVP

> **已冻结（2026-11-27）**：MVP 是验证原型，不是真实产品的前身。结论见 [`docs/mvp-final/`](docs/mvp-final/README.md)。

MVP 验证了「boss → leader → niuma → 房间/交付/验收 → 关闭」这条链路和角色模型；真实产品的工程实现另起。

## 代码结构

```
platform/    底座：store / bus / config / runtime-client / contracts
modules/     领域模块
hub/         hub 进程与 HTTP/SSE
web/         老板界面（Vue 3 + Vite + TS）
cli/         引导命令
driver/      DSH Host-only 插件
scripts/     开发与验证脚本
tests/       模块测试
docs/        MVP 文档与验证证据
legacy/      历史实现
mockups/     早期视觉
samples/     样例
spike/       技术验证（不纳入日常仓库）
```

## 运行

```bash
npm install
npm run typecheck
npm run build:web
npm run smoke
npm run hub
npm run cli -- hub status
```

要求 Node ≥24.9；数据目录默认 `~/.agent-groups`，可用 `AG_HOME` 覆盖。

## 文档

- [MVP 收口](docs/mvp-final/README.md)
- [MVP 报告](docs/mvp-report.md)
- [MVP PRD](docs/mvp.md)
