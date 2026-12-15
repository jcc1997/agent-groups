# 产品形态

## 一句话

**开源、自托管、单二进制、Web 多端。**

![部署形态](diagrams/deployment.png)

*图：本地模式与服务器模式；agent runtime 由用户自行准备。*

## 1. 开源与自托管

- License：MIT；
- 用户自行部署在个人电脑或服务器；
- 产品不提供云端服务、不托管用户数据；
- 数据默认在用户本机 `~/.agent-groups`。

## 2. 单二进制

- 只提供一个命令行二进制（名称待定，暂定 `agent-groups`）；
- macOS + Linux 首发；
- 通过安装脚本下载对应平台二进制并放入 PATH；
- 不依赖用户预装 Node/Python/数据库。

## 3. 两种部署模式

| 模式 | 使用场景 | 监听 | 访问 |
|---|---|---|---|
| **本地模式** | 个人电脑 | 默认 `127.0.0.1` | 本机浏览器 |
| **服务器模式** | 部署在服务器/NAS | 用户显式配置监听地址 | 通过用户自己的域名/反代访问 |

- 默认安全：首次启动只监听 `127.0.0.1`；
- 服务器模式由用户自行负责 HTTPS/反代/防火墙；
- 产品不内置证书管理、域名、云托管。

## 4. Web 多端

- 响应式 Web：桌面浏览器为主，手机浏览器可用；
- 不做原生 App、不做小程序；
- 后续可考虑 PWA（离线壳、添加到主屏），但不是首版形态；
- 所有操作在浏览器完成，无需安装客户端。

## 5. 访问控制

- 没有账号、密码、组织或权限体系（平台内 secretary / leader / niuma 是 agent 角色，不是访问角色）；
- 只有 **token**：
  - CLI 启动后打印带 token 的访问 URL；
  - 首次访问 URL 携带 token；
  - 前端把 token 存入 `sessionStorage`，后续请求带 token；
  - token 不自动刷新；
  - 平台提供「复制当前访问链接」和「刷新 token」两个操作。
- 详见 [`04-access-and-token.md`](04-access-and-token.md)。

## 6. agent runtime

- 用户自行安装/登录/配置 agent 环境；
- 平台检测并接入多种 runtime：DSH、Codex、Claude Code、Pi；
- runtime 只是接入层，平台只有「agent」这一层；
- 平台不内置模型、不代管 key、不检测登录态；
- 详见 [`03-install-and-runtime.md`](03-install-and-runtime.md)。

## 7. 数据

- 固定数据目录：`~/.agent-groups`；
- 包含：SQLite、知识库、工作区、运行记录、agent 配置等；
- 长期记忆 / 知识以**纯 markdown 自由目录**保存：agent 个人（`knowledge/agents/<agentId>/`）、boss 偏好（`knowledge/boss/`）、项目知识（`projects/<projectId>/knowledge/`）；不建 `boss_memories` 等 DB 记忆表（见 [26-secretary-role.md](26-secretary-role.md) §7）；
- 首版不提供自动升级/迁移机制；
- 1.0 之后承诺数据向前兼容；
- 迁移可由「恢复 skill」辅助 AI 完成（后续设计）。

## 8. 后续扩展方向（已记录，不属于当前产品行为）

- 开机自启：macOS launchd / Linux systemd user service；
- 托盘/菜单栏：macOS menu bar、Linux tray；
- Docker 镜像；
- 一键备份/恢复；
- PWA / 移动端增强。

这些只作为方向记录，不进入当前产品行为定义。
