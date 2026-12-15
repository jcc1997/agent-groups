# CR-002：容器 / 镜像能力移出 v1，转入 Stage Extra

- 日期：2026-12-15
- 状态：已决定，文档 + 代码清理完成（2026-12-15）

## 决定

容器 / 镜像 / exec 能力本期不实现，从 Stage1–5 移出，放进 [Stage Extra](../stage-extra/README.md)。

原因：

1. 只是 agent 能力增强，不是核心协作闭环；
2. 使用场景和收益未验证；
3. 可以独立上线；
4. 可能需要 AG 级插件系统来抽象外挂能力，不应先硬编码进核心。

## 未来方向

Hub 作为 OCI 镜像源；agent 在 Node 构建/推送；其他 Node/外部环境拉取；可选 AG 托管部署到显式 Node。详见 [container-delivery.md](../stage-extra/container-delivery.md)。

## 影响

- Stage1：移除容器操作权限/产品承诺；
- Stage3：移除 containers 领域、容器工具契约、D4 记录、D5 安全、D6 测试、D8 容器章节；
- Stage4：容器实现属于 as-built，需在 M6 清理后重新 v1；
- Stage5：文档重建不包含容器能力，只链接 Stage Extra；
- ROADMAP：增加 Stage Extra 与决策记录。
