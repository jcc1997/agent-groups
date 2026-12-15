# 系统能力（v1.1）

- 状态：初稿（2026-12-15 CR-003 增补知识目录与 secretary 恢复）
- 范围：安装/启动、服务模式、数据版本管理（git）、日志/诊断、健康、版本、安全、崩溃恢复
- 原则：单机、自托管、单二进制、无云依赖；能力围绕 `~/.agent-groups` 展开

## 1. 安装与首次启动

- 单二进制，macOS / Linux；
- 首次运行 `agent-groups`：检测数据目录，生成 token，启动 HTTP 服务，终端打印访问 URL；
- 首次 URL 带 token；浏览器写入 sessionStorage；
- 不自动打开浏览器（可提示 URL）；
- 不安装系统服务，不写 `/etc`；
- 数据目录默认 `~/.agent-groups`，可用环境变量覆盖；
- 端口默认固定，冲突时提示并允许 `--port`；
- 失败场景：端口占用、目录无权限、数据损坏；给出可操作错误，不静默退出。

## 2. 服务模式

- 默认仅监听 `127.0.0.1`；
- 可选 `--host 0.0.0.0`；UI/文档提示安全风险；
- 反向代理：支持 `X-Forwarded-*`，文档给 Nginx/Caddy 示例；
- HTTPS 由反代负责，平台不内置证书管理；
- 无多用户、无账号体系、无权限角色；只有 token。

## 3. 数据目录

```
~/.agent-groups/
├─ config.json          # 端口、runtime、语言等
├─ data.db              # 元数据/消息/配置（SQLite WAL）
├─ projects/            # 项目与需求
│  └─ <projectId>/knowledge/                      # 项目知识（markdown）
├─ knowledge/
│  ├─ agents/<agentId>/                           # agent 个人长期知识（secretary 用 agents/<secretaryId>/）
│  └─ boss/                                       # boss 偏好（secretary 写；boss + 所有 leader 读）
├─ boards/              # 需求白板 pages/*.md（目标：projects/<projectId>/requirements/<requirementId>/board/）
├─ workspaces/          # 工作区/仓库
└─ logs/                # 运行日志
```

- 数据目录是唯一真源；不把状态放浏览器；
- 长期记忆 / 知识全部是**纯 markdown 自由目录**（见 [26-secretary-role.md](26-secretary-role.md) §7）；没有 `knowledge/secretary/`；没有 `boss_memories` 等 DB 记忆表；无自动 curator；
- 版本管理 = 平台可选托管 git；关闭时用户也可自行管理；
- 数据目录不可跨版本随意降级；1.0 前不承诺升级兼容。

## 4. 数据版本管理（git，可选）

- **不是必选功能**：首次引导提供「用 git 自动记录数据目录」勾选项，默认勾选，可取消；
- 启用后由**平台自行触发 git**，用户不需要手工 commit；
- 平台初始化 `~/.agent-groups/.git`，托管本地提交，不上传任何 remote；
- 提交时机：
  - 首次引导完成；
  - 需求创建/关闭、验收通过/打回；
  - 白板页/块写入（防抖 5–10 秒）；
  - 配置变更、项目归档；
  - 每日一次兜底快照；
- 同一分钟内合并提交，避免每个消息都产生一个 commit；
- `.gitignore`：`*.db-wal`、`*.db-shm`、`*.lock`、临时文件；数据库本体按快照提交；
- 设置页展示：是否启用、最近提交时间、开关；关闭后停止新提交，已有 `.git` 保留；
- 失败不阻塞业务：提交失败只记日志/设置页提示，不丢数据；
- 不做 remote、不做云备份、不内置恢复向导；恢复仍由用户 `git checkout`。

## 5. 内部日志（不做设置页诊断）

- 平台保留本地日志用于排障，但不做设置页「诊断」模块；
- 不提供日志查看 UI、诊断包、健康面板；
- 不上报遥测，不自动发送诊断信息；
- 日志不得包含 token/密钥；
- 后续是否需要诊断能力另议。

## 6. 版本与升级

- 1.0 前不提供自动升级；
- 版本号可见；提供检查更新（可选，默认关闭/手动）；
- 升级方式：替换二进制 + 数据迁移；
- 数据迁移前用户自行 git commit / 文件快照，失败可回滚；
- 1.0 前不做跨大版本兼容承诺；
- UI 不出现强制升级弹窗。

## 7. 安全

- token 是唯一凭证；sessionStorage，关闭标签即失效；
- 首次 URL token 只用于首次进入；访问后从地址栏移除；
- copy link/refresh token 在设置里；刷新后旧 token 失效；
- SECRETARY 是平台内 role，不是访问凭证；它独立身份行动，不持有 / 冒用 boss token；所有写操作审计 actor=secretary、delegatedBy=boss；
- 日志脱敏：token、密钥、webhook 不写日志；
- 文件权限：数据目录 0700，配置 0600；
- 不在前端暴露 runtime 凭据；
- 反向代理场景提示不要公开无认证端口。

## 8. 崩溃与恢复

- hub 崩溃：重启后恢复 agent 会话 / 未决卡 / site；未完成消息标记“发送失败”；
- agent 崩溃：状态 error/stalled；leader 汇总，不直接轰炸 boss；
- secretary 崩溃 / 停止：Settings → Secretary 与秘书入口显示状态，可启动 / 重启；boss room 历史仍可浏览；session 按 id resume；
- 浏览器断线：SSE 重连，补齐未读；
- 数据损坏：启动时检测，提示从 git/文件快照恢复；不自动删数据；
- 磁盘满：写操作失败提示，保留本地编辑；
- 时钟/时区：统一用本地时区展示，存储 UTC。

## 9. 验收标准

- 能在 macOS/Linux 启动并打印可用 URL；
- 端口冲突/无权限/数据损坏有明确错误；
- token 刷新后旧链接失效；
- 知识目录存在 `knowledge/agents/<agentId>/` 与 `knowledge/boss/`，无 `knowledge/secretary/`；无 `boss_memories` 表；
- 日志可查看且不含 token；
- 断网/重启后 agent 状态可恢复；
- 无云依赖、无遥测。

## 10. 待定

1. 升级检查是否默认关闭。
