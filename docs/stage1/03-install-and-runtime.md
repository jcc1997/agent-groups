# 安装、启动与 agent runtime

> 本文只描述用户可见的安装/启动/runtime 行为，不定义 CLI 参数、配置文件格式等技术细节。

## 1. 安装

### 用户视角

1. 用户从产品主页/README 取得安装方式；
2. 命令行执行安装；
3. 安装完成，得到 `agent-groups` 命令（名称以最终发布为准）；
4. 用户执行启动命令。

要求：

- macOS + Linux；
- 单二进制，不要求用户预装 Node/Python/数据库；
- 安装失败时给出可操作提示；
- 安装完成后提示下一步。

## 2. 启动与首次访问

1. 用户执行启动命令；
2. 平台初始化数据目录并启动服务；
3. 命令行打印带 token 的访问 URL；
4. 用户用浏览器打开 URL；
5. 首次访问进入引导（onboarding，共 8 步）：
   - 01–04：品牌欢迎 + 角色 / 房间 / 注意力教育；
   - 05：接入当前设备为执行节点（可跳过）；
   - **06：创建秘书（必选，不能跳过）**——选择 runtime / model，system prompt 默认值，skills 默认含 `secretary-duty`；
   - 07：创建第一个 leader（最小表单：名称 + 默认 prompt + runtime；可跳过）；
   - 08：创建第一个项目（名称；可跳过）；
6. 进入 Leader 页，默认选中顶部秘书 tab 的 boss room（05 / 07 / 08 可跳过，但秘书必选，因此不会出现“没有任何 agent”的空实例）。

用户不需要在命令行里配置模型、runtime 登录等；这些由用户自己的 agent 环境负责。

## 3. agent runtime

### 平台支持

- DSH
- Codex
- Claude Code
- Pi

### 责任边界

| 谁负责 | 内容 |
|---|---|
| 用户 | 安装、登录、配置模型与 runtime 本身 |
| 平台 | 检测是否安装、版本是否可用；启动 agent；把目标/上下文/工具交给 runtime |

平台**不检测登录态、不管理模型 key、不代用户配置 runtime**。runtime 自己不可用时，是用户环境问题，平台只呈现「不可用」和原因，不自动修复/降级/重试。

### 用户可见状态

| 状态 | 含义 | 用户操作 |
|---|---|---|
| 可用 | 已安装且版本满足要求 | 可创建/启动 agent |
| 未安装 | 找不到 runtime | 用户自行安装 |
| 版本不支持 | 版本不在支持范围 | 用户自行升级/降级 |
| 启动失败 | 启动时 runtime 报错 | 查看错误，用户自行处理 |

不出现「未登录」状态——登录不属于平台职责。

## 4. agent 与 runtime

- 平台只有「agent」这一层，没有「DSH agent / Codex agent」之分；
- runtime 是接入层，负责抹平差异；
- 任意 agent 可以选择任意已检测可用的 runtime；
- boss 创建 leader 时可以选择 leader 的 runtime；
- 秘书在引导第 06 步与 Settings → Secretary 选择 runtime / model / provider；
- leader 可以在配置里指定自己创建 niuma 时使用的 runtime；
- runtime 不可用时：不能创建/启动该 agent，给出可操作提示，不自动重试/降级。

## 5. 数据目录

- 固定 `~/.agent-groups`；
- 包含：数据库、知识库、工作区、agent 配置、运行记录、日志等；
- 备份 = 复制整个目录；
- 首版不提供自动升级/迁移；1.0 后数据向前兼容；
- 后续可由「恢复 skill」辅助 AI 迁移（扩展方向）。

## 6. 后续扩展方向（非当前承诺）

- 开机自启（macOS launchd / Linux systemd user service）；
- 托盘/菜单栏；
- 备份/恢复命令；
- Docker 镜像。
