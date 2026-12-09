# ADR-0008：权限与安全（提议）

- 日期：2026-12-04 · 状态：**已定（boss，2026-12-07）：token-only**
- 决策人：boss
- 依据：Stage 1 `04-access-and-token.md`、`18-system-capabilities.md` §7；MVP agent token / 0700 / 0600 / 脱敏实证

## 决策问题

访问控制做到什么程度。

## 方案对比

### 方案 A（推荐）：token-only

- token 覆盖所有 HTTP / SSE / WS；默认只监听 127.0.0.1；服务器模式由用户负责 HTTPS / 反代；
- 不做账号 / RBAC / 多租户；
- token 刷新旧立即失效（C3）；token 只存哈希或安全存储，不进日志；
- Origin / Host 校验（防 DNS rebinding）；agent socket 沿用每 agent token；
- runtime 权限模式显式配置，默认不能 danger-full-access；审批只桥接 runtime，不替代 OS 沙箱。

好处：简单、符合自托管单用户；MVP 已验证 agent token / 文件权限 / 脱敏。
代价 / 问题：无 CSRF / 暴力破解防护要补；token 存储方式要定。

### 方案 B：账号 + RBAC / 完全无鉴权

- 问题：与产品定位冲突；服务器模式不安全。

## 已确认口径

04：token 等价完整权限、默认本机、无账号；18 §7：日志脱敏、数据目录 0700、配置 0600。

## 尚不明确

- token 存储（哈希 vs 文件 0600 明文）；
- 是否加 CSRF（建议 SameSite + Origin 校验）；
- 服务器模式是否强制 HTTPS（建议提示不强制）；
- runtime 权限模式默认值。

## 需要 spike

不单独立项：token 覆盖 SSE / WS、刷新失效、Origin 校验、脱敏，在 S2 / S3 顺带验证。

## 确认规则

你确认安全边界即可；技术细节随 spike / Stage 3 落。

## 决策

已定（boss，2026-12-07）：token-only。

- token 覆盖所有 HTTP / SSE / WS；默认只监听 127.0.0.1；不做账号/RBAC/多租户；
- 服务器模式由用户负责 HTTPS/反代；
- token 刷新旧 token 立即失效；token 不进日志；日志/数据目录权限按 18 §7；
- runtime 权限模式显式配置，默认不能 danger-full-access；
- 技术细节（存储方式、Origin/CSRF、认证覆盖测试）随 Stage 3 实现。
