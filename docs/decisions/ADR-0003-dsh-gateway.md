# ADR-0003：DSH Web 网关（MVP 历史废弃）

- 日期：2026-11-22 · 状态：**历史废弃，不是当前实现**
- 说明：MVP 后续验证认为网关是 Web UI 内部 API，正式实现改用 Host-only 插件 + unix socket。当前不要按本 ADR 实施；见 `docs/validation.md`、`docs/decisions/MVP-BASELINE.md`。

## 背景

ACP 是外部驱动 agent 的标准协议，DSH 实现了它。但 ACP 的模型是一轮一提示，没有「插入」：`session/steer` 方法不存在，in-flight 再发 prompt 会被直接拒绝。boss在 DSH Web 里能插话，说明能力在内核里有，只是 ACP 这一面没暴露。

## 选项

1. 继续用 ACP，DSH 放弃插入。
2. 改用 DSH 自己的网关（`dsh web` 的 HTTP/API），拿回插入。

## 决定

选 2。已实测：网关可被外部进程长期驱动，`session/prompt` 支持 `mode: queue|steer`，插入生效且不重启回合、已生成内容不丢；多会话与按会话挂 MCP 也验证过。

## 后果

- 拿到插入，三种投递在两家都真实可用。
- 代价一：网关是 DSH 内部 API，不是标准协议，要 pin 版本（0.2.2-rc.5）并做 contract 回归。
- 代价二：网关没有 close/delete，关闭会话只能弃用或结束进程。
- 代价三：按会话挂 MCP 要预置在平台自带的 profile/preset 里，不能按会话临时声明。

## 关联

`docs/runtime-gateway.md`、`spike/gateway/`
