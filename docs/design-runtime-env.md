# agent 运行环境设计（参考 Multica / Linear 等）

- 状态：提案 · 2026-11-25
- 参考：Multica 文档（daemon-runtimes / environments / compare-worktree-managers / compare-linear-jira / compare-openhands-devin-factory）、Linear Agents 文档
- 结论：**不做「每个 agent 一个容器」。用「每任务一个工作目录 + 每环境一个端口块 + 环境声明与守护」；容器只作为整机可选的强隔离手段。**

## 1. 参考对象怎么做的

### Multica

- **daemon 与 runtime**：一台电脑上跑一个 daemon；runtime = 电脑 + 一个编码工具（Claude Code / Codex / Cursor / …）；agent 只是可复用的身份与配置，run 才是执行。
- **每个 run 一个工作目录**：默认在 `~/multica_workspaces` 下；仓库从共享缓存 checkout，通常用独立 git worktree，并行 run 不碰同一个 checkout。
- **执行留在本机**：工具、凭据、代码都在连接的电脑上；服务端只存 issue、评论、配置、run 记录。
- **环境（environments）**：仓库里放 `.multica/environments.toml` 声明开发服务器；**每个环境分配 10 个端口**（`MULTICA_PORT` 到 `+9`），两个 run、两个 issue 永不撞端口；daemon 负责 start/stop/restart/日志/TTL（默认 24h）；侧边栏直接给 URL。
- **端口冲突的解法不是容器，是端口块**：环境声明 + 端口分配 + daemon 监督。
- **容器是可选的整机隔离**：可以把 daemon 整个跑在 Linux 容器里（非 root、挂载工作区），不是每个 agent 一个容器。
- **并发**：单机默认最多 20 个 run，单 agent 最多 6 个；超出排队。
- **离线**：run 绑定 runtime，心跳 15s，约 3 分钟判离线；进行中的 run 在 3 小时宽限后才失败；排队的 run 一直等。

### Linear / Jira

- 是「带 agent 的 tracker」：issue 可以委派给 agent，但 agent 在哪跑由各家集成决定（通常是厂商云）。
- 对我们的价值是工作流参考（issue/委派/评论/状态），不是运行环境参考。

### OpenHands / Devin / Factory

- OpenHands：MIT，agent 本体，跑在本地 Docker/K8s、云或自托管。
- Devin：云 VM 每任务一个；Factory：自己的机器或托管电脑。
- 共同点：**每个任务一个隔离环境**；差异是环境在哪（云 VM vs 本机）。

## 2. 我们的设计

### 2.1 概念

| 概念 | 含义 |
|---|---|
| runtime | 本机 + 一个 agent 运行时（DSH / Codex / Pi） |
| agent | 可复用的身份与配置（leader / niuma） |
| run | 一次任务执行，对应一个工作目录、一个 worktree、一个分支 |
| environment | 从某个 checkout 启动的开发服务器/服务，带独立端口块与生命周期 |

### 2.2 工作目录

- 每个 run 一个目录：`~/.ag/workspaces/<project>/<run-id>/`。
- 仓库从共享缓存 checkout，用 git worktree；每个 niuma 的分支对应一个 worktree。
- leader 的集成分支也有自己的工作目录。
- 任务完成/需求关闭后目录与 worktree 清理。

### 2.3 端口

- 每个 environment 分配 **10 个连续端口**，注入 `AG_PORT`（到 `AG_PORT+9`）。
- 仓库里声明 `.ag/environments.toml`（格式仿 Multica）：

```toml
[environments.web]
label = "Web app"
start = "npm ci && npx vite --port $AG_PORT --strictPort"
ttl = "24h"
```

- daemon 负责 start/stop/restart/日志/TTL，界面显示 URL 与日志。
- 禁止硬编码端口；agent 必须用 `AG_PORT`。
- 没有声明的项目，daemon 可以扫描 run 目录内监听的端口，自动列出（仿 Multica 的 detected servers）。

### 2.4 容器

- **v1 不做每 agent 容器。** 端口冲突用端口块解决；依赖污染用每 worktree 独立依赖解决。
- 需要更强隔离时，把**整个 agent 运行时**放进一个 Linux 容器（每机器或每项目一个），而不是每 agent 一个。
- 本机已有 colima（4C/6G，里面跑着别的容器），如要容器化建议单独 profile/VM，别共用。

### 2.5 容器服务：每个项目自带的容器主机

定位：**项目配置的一大块**。每个项目有自己的镜像命名空间、端口段、资源默认值；leader 和 niuma 都能用，没有权限概念，平台只登记与资源管理。

#### 项目配置字段

| 字段 | 说明 |
|---|---|
| `container.enabled` | 是否启用 |
| `container.imagePrefix` | 镜像命名前缀，默认项目名 |
| `container.portRange` | 端口段，如 `41000-41099` |
| `container.cpus` / `container.memory` | 默认资源上限 |
| `container.allowNetwork` | 是否允许容器访问外网（装依赖一般需要） |
| `container.defaultImage` | 可选，创建容器时没指定就用它 |

#### 对象

- **镜像**：项目、标签、对应 commit、构建日志、大小。
- **容器**：项目、镜像、代码来源（挂载或 clone）、ref、状态、端口段、创建人、创建时间。
- **执行记录**：谁在哪个容器跑了什么、退出码、输出摘要（只登记，不限制）。

#### 工具

| 工具 | 作用 |
|---|---|
| `image_build({ project, dockerfile?, context?, ref?, tag })` | 用项目代码构建镜像并打标签 |
| `image_list({ project })` / `image_remove({ image })` | 镜像管理 |
| `container_create({ project, image, codeSource, ... })` | 创建容器（见下） |
| `container_exec({ id, command, timeout? })` | 在容器里执行命令 |
| `container_logs({ id, tail? })` | 容器日志 |
| `container_list({ project })` / `container_inspect({ id })` | 查看 |
| `container_start` / `container_stop` / `container_remove({ id })` | 启停与销毁 |

#### 代码来源：两种，调用方自己选

**挂载模式**：把宿主机上的工作目录挂进容器（读写）。niuma 在宿主机上改代码，容器里实时看到；依赖安装和运行都在容器里。适合「代码在宿主机、运行在容器」。

**clone 模式**：不挂载，平台在容器里 clone 项目仓库并 checkout 到指定 ref。适合「完全隔离、只在容器里跑」。

`container_create` 参数：

| 参数 | 说明 |
|---|---|
| `project` | 必填 |
| `image` | 镜像；省略则用项目默认镜像 |
| `mode` | `mount` 或 `clone` |
| `mounts` | mount 模式必填：`[{ source, target }]`，source 必须在该项目的工作目录范围内 |
| `ref` | clone 模式可选，默认当前分支 |
| `env` | 环境变量 |
| `ports` | 需要暴露的容器端口，平台从项目端口段分配宿主端口 |
| `cpus` / `memory` | 覆盖项目默认值 |
| `workdir` | 容器内工作目录 |

#### 生命周期

- 创建：分配端口段、启动容器、按模式挂载或 clone。
- 使用：任意 agent 可 `container_exec`；平台记录执行者与命令摘要。
- 销毁：只有手动 `container_remove`；不自动回收。
- 平台重启：按标签重新认领已有容器；孤儿容器在项目页面可见，可手动清理。

#### 界面

项目详情里增加「容器」区：镜像列表（标签、commit、构建时间、大小）、容器列表（状态、镜像、端口、创建人、日志入口、销毁）、构建记录。boss能看、能销毁；agent 通过工具操作。

### 2.6 并发与离线

- 单机并发上限（如 8 个 run），单 agent 上限（如 3 个），超出排队。
- 心跳与离线判定、进行中 run 的宽限、恢复后续跑，照 Multica 的做法。

## 3. 待定

已定：
1. 环境声明放仓库（`.ag/environments.toml`）。
2. v1 不做容器。
3. 端口块大小按项目配置。
4. 验收主路径是 e2e 集成测试；预览是可选，按项目。

待定：
已定：
- 容器服务作为平台工具，向 leader 和 niuma 提供：构建镜像、起容器、执行、日志、销毁。
- 基础镜像由 leader 在项目里写 Dockerfile 并构建，不是平台预设。
- 没有权限概念，任何 agent 都能用。
- 不自动回收，leader 自己销毁。

待定：
1. 一个容器里跑多进程（DB + 应用）够不够，还是要支持多容器组成一个环境（compose）？
2. 端口段按项目配置，具体默认大小？
3. 容器要不要默认限制 CPU/内存，还是让 leader 指定？
