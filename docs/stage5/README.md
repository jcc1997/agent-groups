# Stage 5：v1 发布与持续交付

- 状态：目标已确认（2026-12-14），待 Stage4 M6 + M7（CR-003 SECRETARY）完成后启动
- 上游：Stage 1–4 过程文档 + 当前 v1 实现
- 关联：[ROADMAP](../../ROADMAP.md)、[CR-001](../changes/CR-001-distributed-execution.md)、[CR-003 SECRETARY](../changes/CR-003-secretary-role.md)

## 核心目标

- v1 必须包含 **SECRETARY**（CR-003，M7）：全局唯一秘书、boss room、多 leader 会议、site、自由知识目录；

把 Agent Groups 从“开发过程项目”整理为可发布、可持续开发、可对外介绍的 v1 开源产品：

1. **移除 v1 开发过程文档**：MVP、原型、Stage1–4 过程文档、review 文档不再作为仓库主线；
2. **按 v1 实现重新规划文档**：README、架构、流程图、使用/部署/运维、贡献指南、变更日志、License 等，面向持续开发和对外介绍；
3. **实际部署到 43.153.79.19**：GitHub Actions 打 tag 自动构建/测试/部署到该机器；
4. **自举迭代**：生产实例中创建 Agent Groups 项目，用 Agent Groups 自己规划、开发、建 MR、验收、上线。

## 1. 文档清理与重建

### 1.1 删除范围（v1 cutover 时）

- `mvp/`（MVP 冻结资产）；
- `docs/stage1/`（含 Vue 原型、过程需求）；
- `docs/stage2/`（ADR/spike 过程）；
- `docs/stage3/`（D1–D8 过程设计）；
- `docs/stage4/`（里程碑/review/remediation）；
- `docs/changes/`（变更过程）；
- 仓库内不再保留“按 stage 组织”的过程文档。

### 1.2 新文档结构（v1）

```text
README.md                 产品介绍 / 快速开始 / 架构概览 / 链接
ARCHITECTURE.md           Hub/Node/Agent、房间/团队、数据与执行边界
docs/
  guide/                  安装、部署、使用、运维、升级
  flows/                  核心流程图（setup、对话、团队、Node、delivery、休眠）
  reference/              配置、API、MCP tools、数据目录、错误码
  contributing/           开发环境、代码结构、测试、发布流程
  changelog/              版本与迁移
LICENSE / NOTICE / SECURITY.md
```

- 所有流程用 Mermaid 或 SVG，面向长期维护；
- 不保留“阶段/里程碑/评审”叙述；
- 对外介绍与内部开发共用，避免两套文档。

### 1.3 迁移规则

- 先建新文档，再删旧文档；
- 删除前确认没有代码/构建引用旧文档；
- 旧文档在 git 历史中可追溯，不做归档目录；
- v1 tag 之后仓库主线只保留新文档。

## 1.4 v1 范围外

- 容器 / 镜像 / exec 能力 **不属于 v1**，已转入 [Stage Extra](../stage-extra/README.md)；v1 新文档不包含该能力。

## 2. 发布与部署

- 远程主机：`43.153.79.19`（SSH config `cloud`）；
- GitHub Actions：
  - tag `v*` 触发；
  - build hub/node Linux 二进制 + web 嵌入；
  - `make check` / flow tests；
  - 通过 SSH 部署到远程主机，重启 systemd 服务；
  - 部署后健康检查与版本校验；
- Hub 远程部署；Node 可本机/远程接入；
- 部署目录/端口/备份/回滚策略写入 `docs/guide/deploy.md`；
- 不在 CI 中触碰现有 Multica 服务；隔离端口/目录。

## 3. 自举迭代

v1 上线后：

1. 生产 Hub 中创建项目「Agent Groups」；
2. 用 leader/niuma 规划、拆分、开发、建 MR；
3. boss 验收、合并、打 tag、自动部署；
4. 下一轮迭代继续用同一生产实例；
5. 开发过程本身只保留工程产物（issue/MR/changelog），不写回过程文档。

## 4. 执行顺序

1. 完成 Stage4 M6（Hub–Node）并验收；
2. 建新文档骨架，迁移仍有价值的内容；
3. 删除旧过程文档；
4. 配 GitHub Actions + 远程部署；
5. v1 发布；
6. 自举迭代。

## 5. 退出标准

- v1 文档完整、可对外、可持续开发；
- 旧过程文档全部移除；
- tag 部署流水线可重复执行；
- 43.153.79.19 上 Hub 正常，Node 可接入；
- 生产实例中完成一次“用 Agent Groups 开发 Agent Groups”的闭环。
