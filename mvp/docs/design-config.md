# 全局配置层设计

- 状态：初稿 · 2026-11-24
- 定位：配置层的存在方式就是「能在界面上看清楚、能改」。不引入新的运行时机制。

## 1. 配置分四层

| 层 | 管什么 | 谁改 |
|---|---|---|
| 平台全局 | 模型路由与凭据、默认权限策略、全局 MCP、全局 skill、平台基础提示词 | boss |
| 项目 | 项目知识库路径、项目级 MCP、项目级 skill、容器配置 | **任何 leader 及以上角色可改**；项目可标记「配置变更需boss审批」，标记后走审批 |
| 角色模板 | leader / niuma 各自的职责提示词、工具集、skill 集、默认模型 | boss |
| agent 实例 | 名字、角色、所属 leader、工作目录、继承配置 + 覆盖项（模型、额外 skill、额外 MCP、提示词补充、权限模式） | boss |

继承规则：**全局 < 项目 < 角色模板 < 实例**。实例只存覆盖项，不存全量；界面显示「生效值 + 来源」。

## 2. 配置项清单

### 平台全局

- `model.route`：provider + model（默认路由）
- `model.credentials`：凭据文件路径或环境变量名（不显示明文）
- `permission.mode`：默认 `workspace-write`
- `permission.approval`：默认 `ask`
- `mcpServers[]`：全局 MCP（名字、命令、参数、env）
- `skills.globalDirs[]`：全局 skill 目录
- `prompt.base`：平台基础提示词（房间礼仪、投递语义、工具使用规范、身份说明）

### 项目

- `knowledge.repoPath`：项目知识库 git 仓库路径
- `mcpServers[]`：项目级 MCP（比如该项目的 GitLab、Figma）
- `skills.dirs[]`：项目级 skill

### 角色模板

- `prompt.role`：职责说明（leader：统筹、派活、开会、验收；niuma：领活、干活、回报）
- `tools.allow[]`：角色可用的平台工具（见第 3 节矩阵）
- `skills.dirs[]`：角色默认 skill
- `model.override?`：角色级模型覆盖（比如 niuma 用便宜模型）
- `permission.override?`

### agent 实例

- 基础：`name`、`role`、`leaderId`（niuma）、`workdir`、`agentDir`
- 覆盖：`model`、`skills.extraDirs[]`、`mcpServers.extra[]`、`prompt.append`
- 状态（只读）：`status`、`sessionId`、`web?`、`subscribedRoomId`

## 3. 角色 × 工具矩阵

原则：**leader 有管理和验证工具，没有执行工具；niuma 有执行工具，没有管理和对外工具。容器服务两边都有，因为它是「运行和验证」的手段，不是「改代码」的手段。**

不给 leader 执行工具不是权限限制，是分工：改代码必须经过下属；但 leader 必须能读代码、看 diff、把应用跑起来体验。

### 平台工具

| 工具组 | leader | niuma |
|---|---|---|
| 房间：`room_read` `room_say` `thread_say` `room_enter` `room_leave` `whoami` | ✓ | ✓ |
| 通知：`notice_list` `notice_read` | ✓ | ✓ |
| 沟通：`notice_to_boss` `acceptance_submit` `meeting_close` | ✓ | ✗ |
| 需求：`requirement_read` | ✓ | ✓ |
| 需求：`requirement_create` `requirement_update` | ✓ | ✗ |
| 任务：`task_read` | ✓ | ✓ |
| 任务：`task_create` `task_update` `task_assign` `task_delete` | ✓ | ✗ |
| 任务：`task_status` `task_note`（仅自己负责的） | ✓ | ✓ |
| 下属：`worker_spawn` `worker_stop` `worker_list` `worker_config` | ✓ | ✗ |
| 知识：`kb_index` `kb_read` `kb_search` | ✓ | ✓ |
| 知识：写类（`kb_write` `note_edit` `link_add` `map_write` `kb_index_write` `kb_tidy` `memory_capture` `memory_promote`） | ✓ | ✗ |
| 会议：`meeting_record_write` | ✓ | ✗ |
| 白板：`whiteboard_read` `whiteboard_write` `block_*` | ✓ | ✓ |
| 仓库只读：`repo_tree` `repo_read` `repo_search` `repo_diff` `repo_log` | ✓ | ✗ |
| 容器服务：`image_*` `container_*` | ✓ | ✓ |
| 私人：`todo_*` `notebook_*` | ✓ | ✓ |

### 运行时内置工具

| 工具组 | leader | niuma |
|---|---|---|
| `bash` `read` `write` `edit` `glob` `grep` | ✗ | ✓ |
| `web_fetch` `web_search` | ✓ | ✓ |
| `skill` | ✓ | ✓ |
| `subagent` / `workflow` / 定时任务 | ✗ | ✗（平台统一管理） |

## 4. 存储与生效

配置以**文件为真相**，UI 直接读写：

```
~/.ag/
  config.json                 平台全局
  roles/leader.json           角色模板
  roles/niuma.json
  skills/                     全局 skill
  projects/<id>/project.json  项目配置
  agents/<name>/agent.json    实例配置（含覆盖项）
  agents/<name>/dsh-home/     运行时生成，不由 UI 直接编辑
```

启动 agent 时由 hub 归并四层，物化成：profile patch（MCP、工具）、系统提示词文件、skill 目录软链。

**生效方式**：提示词、工具、MCP、模型改动都需要重启该 agent 的 Host 才生效；界面标「需重启」，并给一个重启按钮。订阅与房间状态不受影响。凭据只显示是否配置、来源，不回显明文。

## 5. 界面

**全局设置页**：模型路由、默认权限、全局 MCP 列表、全局 skill 目录、平台基础提示词（可编辑）。

**角色模板页**：leader / niuma 两个页签；提示词编辑框、工具勾选矩阵、skill 目录、默认模型。改动影响所有该角色实例，保存前提示影响范围。

**agent 详情页**：基础信息（名字、角色、所属 leader、工作目录）、继承的配置（带来源标注）、覆盖项编辑、状态与订阅房间、重启按钮。

**项目设置页**：知识库仓库路径、项目级 MCP、项目级 skill。

**一页提示词组装预览**：把「平台基础 + 角色模板 + 实例补充 + 自动注入」拼出来给人看，避免改了不知道最终发给模型的是什么。

## 6. 已定的三个点

1. **leader 可以改自己下属（niuma）的部分配置**。范围见下；修改通过平台工具执行，不做手工编辑。
2. **角色模板不版本化**。改了就生效，没有回滚；出问题靠 git/备份。
3. **凭据不在界面里填 key**。只显示「已配置 / 来源」（凭据文件或环境变量名），不回显内容。

### 6.1 leader 可改下属配置的范围

| 配置项 | leader 可改 | 说明 |
|---|---|---|
| 模型与推理强度 | ✅ | 按任务调节成本/质量 |
| 额外 skill | ✅ | 只能从平台已允许的 skill 集合里选 |
| 提示词补充 | ✅ | 追加到角色模板之后；不能删改角色模板本身 |
| 额外 MCP | ❌ | 工具面由boss控制，防止它给下属开洞 |
| 权限模式（沙箱/审批） | ❌ | 安全边界只归boss |
| 名字、角色、所属 leader、工作目录 | ❌ | 身份与归属稳定，不能改 |
| 删除下属 | ✅ | 通过停进程释放，不做物理删除 |

生效方式：改动在下次启动该 niuma 时生效；leader 用既有的停/起能力完成（不需要新增「重启配置」按钮）。

### 6.2 leader 对项目级配置的权限

leader 是项目的负责人，所以它可以在**项目范围内**创建和维护：

| 操作 | leader | 说明 |
|---|---|---|
| 新增/删除项目 MCP | ✅ | 给这个项目的 agent 增加工具能力；配置进项目级，只影响本项目 |
| 新建/修改/删除项目 skill | ✅ | 项目专用技能，内容由它编写 |
| 修改项目知识库路径 | ❌ | 归boss |
| 修改平台全局 MCP / skill / 模型路由 | ❌ | 归boss |

安全与审计：项目级 MCP 与 skill 的每次增删改都记审计事件，boss在「项目设置」里能看到清单和变更记录；leader 不能给 MCP 配明文凭据，只能引用已登记的凭据名。

### 6.3 对应工具

- `worker_spawn({ name, skills?, model?, promptAppend? })`：创建时带上初始配置
- `worker_config({ workerId, model?, skills?, promptAppend? })`：改可改项
- `worker_stop/worker_list`：已有
- 项目配置：`project_mcp_add({ name, command, args, credentialRef? })` / `project_mcp_remove` / `project_mcp_list`
- 项目 skill：`project_skill_create({ name, description, instructions })` / `project_skill_update` / `project_skill_remove` / `project_skill_list`
