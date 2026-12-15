# 访问与 token

## 1. 目标

- 没有账号/密码/权限体系；
- 用 token 保护本地/服务器实例；
- 体验尽量短：打开 URL 即用。

## 2. 首次访问流程

1. 命令行启动后打印访问 URL：
   `http://127.0.0.1:4517/?token=<TOKEN>`
2. 用户浏览器打开；
3. 前端读取查询参数 `token`；
4. 写入 `sessionStorage`；
5. 立即把 URL 中的 token 移除（`history.replaceState`）；
6. 后续请求带 token；
7. 服务端日志不记录完整 token。

## 3. token 生命周期

- token 在首次启动时生成，保存在实例数据目录；
- 不自动刷新；
- 平台内提供两个操作：
  - **复制当前访问链接**：复制带当前 token 的完整 URL；
  - **刷新 token**：生成新 token，旧 token 立即失效。
- 刷新由当前页面前端发起：
  - 当前页面的 sessionStorage 更新为新 token；
  - 其他标签页/设备在下一次请求时得到「token 已失效」，提示使用新链接；
  - 刷新前需要确认，说明其他设备会掉线。

## 4. 用户丢失访问链接

- 首次访问时用户需要自行保存 URL；
- 产品不提供账号找回、不提供云端恢复；
- 当前启动终端会打印访问 URL；
- 不额外设计「token 找回」流程。

## 5. 安全边界（产品层面）

- 默认只监听 `127.0.0.1`；
- 服务器模式由用户自行配置 HTTPS/反代/访问控制；
- token 等价于完整访问权限，产品不做细粒度权限；
- **SECRETARY 不是访问凭证**：它是平台内 `role=secretary` 的一等 agent，使用自己的身份行动，不持有、不冒用 boss token；其写操作审计 `actor=secretary`、`delegatedBy=boss`，消息标记 secretary（见 [26-secretary-role.md](26-secretary-role.md) §3）；
- 不记录完整 token 到日志/运行记录；
- 刷新 token 后旧链接立即失效。

## 6. 界面

「设置 → 访问」：

- 当前访问链接（默认隐藏 token）；
- 「复制访问链接」按钮；
- 「刷新 token」按钮（危险操作，二次确认）；
- 说明：不提供账号体系，复制/刷新是唯一的访问管理方式。
