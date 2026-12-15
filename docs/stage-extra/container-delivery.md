# Extra-1：容器 / 镜像交付（延后）

- 状态：**延后，未排期；不属于 v1**
- 日期：2026-12-15
- 相关：[CR-002](../changes/CR-002-container-deferred.md)、[plugin-system.md](plugin-system.md)

## 1. 决定

**本期不实现容器 / 镜像 / exec 能力。**

从 Stage1–5 移除：

- Stage1 的“容器操作”权限与产品承诺；
- Stage3 的容器/镜像工具契约、containers 领域、镜像/容器存储与测试；
- Stage4 的容器工具实现、UI 权限、E2E；
- D8 的容器/镜像执行位置章节。

容器实现已从 v1 代码清理（2026-12-15）：工具、docker runner、表、权限 UI、E2E、文档均已移除；只保留本 Stage Extra 规划。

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

## 5. 从 Stage1–5 移除的清单（计划）

### 文档

- [x] Stage1：`17-agent-configuration.md`、`screens/leader-config.md`、原型权限项；
- [x] Stage3：D1 containers 领域、D3 容器工具契约、D4 容器记录、D5 容器安全、D6 容器测试、D7 图、D8 §16；
- [x] Stage4：M6 增加“移除容器能力”清理项；
- [x] ROADMAP / 文档索引 / Stage5 说明；
- 历史 review/as-built 文档保留并标注已移出 v1（不再维护）。

### 代码（Stage4 清理）

- [x] 移除容器/镜像 MCP 工具注册与 handler；
- [x] 移除 dockerRunner/container runner；
- [x] 移除 `images/containers/container_execs` 表与迁移/读取（schema v6）；
- [x] 移除 Leader 配置的“容器操作”权限与 UI；
- [x] 移除容器 E2E/单测/fake docker；
- [x] 前端/文档/配置清理。

> 在代码清理完成前，容器代码只是历史 as-built，不得进入 v1 发布说明或验收。
