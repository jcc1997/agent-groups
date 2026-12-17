# Extra-1：容器 / 镜像交付（延后）

- 状态：**延后，未排期；不属于 v1**
- 相关：[plugin-system.md](plugin-system.md)（未来能力索引：[README.md](README.md)）

## 1. 决定

**本期不实现容器 / 镜像 / exec 能力。**

容器/镜像/exec 能力已从 v1 移除：不进入 v1 的产品承诺、工具契约、数据表、实现、UI 权限、E2E 与发布门禁；只保留本未来能力规划（原 Stage Extra）。

## 2. 为什么延后

1. 只是增强 agent 能力，不是核心协作闭环；
2. 使用场景是否正确还未验证；
3. 完全可以单独上线，不需要绑 v1；
4. 本质上可能需要一套 AG 级插件/外挂能力系统来抽象，先做核心可避免错误抽象。

## 3. 未来目标（方向记录，不是合同）

如果重新启动，方向是：

> **Hub 作为 OCI 镜像源；agent 在 Node 构建/推送；其他 Node 或外部环境按需拉取；AG 可选托管部署到指定 Node。**

### 3.1 分工

| 层 | 职责 |
|---|---|
| Hub | OCI registry/镜像分发、tag/digest、权限、配额、GC、交付记录 |
| Node daemon | 本机 Docker：build / push / pull / run / logs / stop |
| Agent | 通过工具构建、推送、拉取、部署；决定目标环境 |
| 外部环境 | 用 Hub 提供的凭证/地址 pull；AG 不管理其容器生命周期 |

### 3.2 部署模式

- **AG 托管部署**：显式 `targetNodeId`，Hub 知道容器状态；
- **外部自行部署**：Hub 只做镜像源，提供 pull 命令/凭证；
- v1（如果启动）先做显式目标 Node，不做自动调度/迁移。

### 3.3 工具草案

- 镜像：`image_build`、`image_push`、`image_pull`、`image_list`、`image_remove`；
- 部署：`container_deploy`、`container_status`、`container_logs`、`container_stop`、`container_remove`；
- 所有工具仍经 Hub MCP → NodeBroker → 目标 Node/外部客户端；agent 不直连 daemon。

### 3.4 关键约束

- 镜像 digest 全局唯一；容器属于某个 Node；
- Node A 的镜像不会自动出现在 Node B；跨 Node 需 pull；
- Hub 不存容器文件系统；
- Docker socket 权限只在 Node；
- 需要配额/GC/安全策略（digest pin、可选签名、不可信镜像隔离）。

## 4. 启动前置（全部满足才重新评估）

- [ ] 有真实、可复现的使用场景与收益证据；
- [ ] 明确容器能力是核心还是 plugin；
- [ ] 明确 OCI registry 形态：Hub 内置 / 独立 registry / 外部 registry；
- [ ] 明确“外部部署”边界与凭证模型；
- [ ] 验证多 Node 拉取、离线、GC、镜像大小与带宽；
- [ ] 按正常需求迭代流程评估（需求、场景验证、必要 ADR/设计）。

## 5. 已从 v1 移除的内容（历史记录）

- 容器/镜像 MCP 工具注册与 handler；
- dockerRunner/container runner；
- `images` / `containers` / `container_execs` 表与迁移/读取（schema v6）；
- Leader 配置的「容器操作」权限与 UI；
- 容器相关 E2E / 单测 / fake docker；
- 相关旧阶段文档已随 M11 清理（git 历史可查）。

> 这些能力不属于 v1；本目录只是未来可能独立上线的规划，重新启动前必须重新做场景验证与设计。
