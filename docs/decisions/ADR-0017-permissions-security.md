# ADR-0017：权限与安全（提议）

- 日期：2026-12-04 · 状态：提议（待 spike + boss 确认）
- 先读：[MVP 技术基线](MVP-BASELINE.md)

## 需要你拍板

**访问控制做到什么程度？**

建议：token 覆盖所有 HTTP/SSE/WS；默认只监听 127.0.0.1；服务器模式由用户负责 HTTPS；不做账号/RBAC。

## MVP 实现事实

- 默认只监听 `127.0.0.1`；
- 产品文档要求 token 保护访问，token 启动时生成、前端存 sessionStorage、可刷新；
- MVP 是验证版本，HTTP API 未完成 token 鉴权属于预期内的未完成项；这里记录它是为了说明**不能把 MVP 现状当成 v2 的安全设计**，不是把缺口当发现；
- agent ↔ hub 的 unix socket 有 `hubToken` 握手校验；
- 运行时权限模式默认 `danger-full-access`（`AG_PERMISSION_MODE`），审批桥接存在；
- 没有账号/角色/多租户/RBAC。

证据：`platform/config.ts`、`hub/agent-manager.ts`、`hub/api.ts`、`product/04-access-and-token.md`。

## 目标

- 默认安全：本机访问；token 等价完整权限；
- 服务器模式由用户负责 HTTPS/反代；
- 不做账号体系/细粒度权限/多租户；
- 随时可撤销 token。

## 提议

- 所有 `/api`、SSE、WebSocket 必须校验 token；
- token 只存哈希/安全存储，不在日志/trace 明文；
- token 刷新使旧 token 立即失效；
- agent socket 继续使用每 agent token；
- 运行时权限模式显式配置，默认不能是 danger-full-access；
- 审批只桥接 runtime 的权限请求，不替代 OS 沙箱。

## Spike 必须验证

1. token 鉴权覆盖 HTTP/SSE/WS；
2. Origin/Host 检查（防 DNS rebinding）；
3. 反代/HTTPS 场景；
4. token 刷新/多标签页失效；
5. agent token 与 hub socket 鉴权；
6. 日志/trace 脱敏；
7. 本地文件权限（数据目录/agent 目录）。

## 未决

- token 存储方式；
- 是否加 CSRF 防护；
- 服务器模式是否强制 HTTPS；
- runtime 权限模式默认值。
