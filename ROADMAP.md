# Agent Groups Roadmap

- 状态：执行中 · 逐 stage 推进
- 更新：2026-12-04
- 原则：MVP 只产出认知，不产出产品；每个 stage 完成并经确认后才进入下一个。

## 总览

| Stage | 内容 | 状态 | 目录 |
|---|---|---|---|
| 0 | MVP 收口 | ✅ 已完成（2026-11-27） | `mvp/`（冻结） |
| 1 | 产品定义 | ✅ 已完成（2026-12-04，boss 验收） | `docs/stage1/` |
| 2 | 架构与选型 | ⏳ 进行中 | `docs/stage2/` |
| 3 | 工程底座 | 未开始 | — |
| 4 | 按里程碑重建 | 未开始 | — |
| 5 | 真实使用与发布 | 未开始 | — |

## 当前 Handoff（Stage 2）

### 你在哪

- Stage 1 已验收，Vue 原型冻结，不再改交互；
- Stage 2 进行中：ADR 0001–0010 已落档，全部待评审或待 spike；
- 没有开始生产代码；不要基于 MVP 代码直接改产品功能。

### 先读什么

1. 本文件；
2. [`docs/stage2/plan.md`](docs/stage2/plan.md)；
3. [`docs/stage2/decisions/README.md`](docs/stage2/decisions/README.md)（要拍板的 ADR）；
4. 需要 MVP 证据时读 [`mvp/README.md`](mvp/README.md) 和 [`mvp/docs/mvp-final/decisions/MVP-BASELINE.md`](mvp/docs/mvp-final/decisions/MVP-BASELINE.md)。

### 当前阻塞 / 下一步

1. 逐条 review ADR 0001–0010，确认方向或提出修改；
2. 对未决项跑 spike：
   - hub 语言/打包（ADR-0001）；
   - 运行时适配器传输（ADR-0003）；
   - 安装/升级（ADR-0007）；
3. 结论回填 ADR，状态从「未决/提议」改为「已定」；
4. 经 boss 确认后进入 Stage 3。

### 不要做什么

- 不要继续扩 Stage 1 原型；
- 不要把 MVP 代码当产品底座；
- 不要把已经否决的 DSH Web 网关重新引入；
- 不要在 ADR 未定前写生产代码。

## 目录

```text
ROADMAP.md
mvp/                  冻结的 MVP 代码、文档、证据
docs/stage1/          Stage 1 产品定义、Vue 原型、交互规范
docs/stage2/          Stage 2 计划、当前 ADR
```

## 历史

- Stage 0 结论：`mvp/docs/mvp-final/`
- Stage 1 验收：`docs/stage1/acceptance.md`
- Stage 2 计划：`docs/stage2/plan.md`
