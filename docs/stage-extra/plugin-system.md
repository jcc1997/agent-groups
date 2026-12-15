# Extra-2：AG 能力插件系统（研究项）

- 状态：**未决策，未排期；不属于 v1**
- 日期：2026-12-15
- 关联：[container-delivery.md](container-delivery.md)

## 背景

DSH/Codex/Pi 有各自的插件/extension 体系，但那是 **runtime 内部** 的能力扩展。AG 自身如果需要“外挂增强能力”（容器交付、浏览器、外部服务、自定义工具），可能需要一套 **AG 级 capability plugin** 抽象，而不是把所有能力都硬编码成核心 MCP 工具。

## 要回答的问题

1. 哪些能力应该进核心，哪些应该是 plugin？
2. 插件是 Hub 级、Node 级，还是 per-agent / per-team？
3. 插件如何声明 tools、权限、配置、UI、凭证、依赖？
4. 插件运行在 Hub 进程、Node daemon，还是独立进程？
5. 插件能否提供 runtime 原生 tools，还是只提供 Hub MCP tools？
6. 版本、签名、安装、升级、禁用、卸载、审计怎么做？
7. 插件失败如何隔离，不能拖垮 Hub/Node/agent？
8. 与 DSH/Codex/Pi 自身插件的关系：互补、包装还是重复？

## 候选边界

- **核心**：身份、房间、团队、任务、验收、delivery、Node 执行；
- **plugin**：可选的 agent 能力增强（容器、浏览器、第三方系统连接等）；
- **runtime 原生插件**：继续由各自 runtime 管，AG 不强行统一。

## 结论

先不做。等有 2 个以上确认的增强能力需求后，再决定是否值得抽象；容器交付是候选验证场景，不是起点。
