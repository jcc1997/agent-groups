# 团队（niuma 管理）

- 页面：Leader 配置 → 团队
- 版本：v2.0
- 状态：初稿

## 目标

boss/leader 能查看和管理该 leader 的 niuma：状态、任务、配置、启停。

## 结构

```
Leader 配置 · 团队
├─ 说明：niuma 继承 leader 的 runtime/权限；skills 独立配置
├─ niuma 列表
│  ├─ 头像/名字/角色/状态/当前任务
│  └─ [启动/停止] [配置]
└─ [创建 niuma]
```

## 字段

- 名字、runtime、模型、角色（开发/QA/通用）、默认项目、当前任务；
- 继承 leader runtime/权限（默认开）；
- **skills：leader 创建 niuma 时从所属 leader 的 skill 仓库选择**；与 leader 的 skills 无继承关系，也不能跨 leader；
- 补充说明。

## 行为

- leader 默认最多 N 个 niuma（来自 leader 配置）；
- leader 创建 niuma 时选择该 niuma 的 skills（可参考默认选中项，但由 leader 决定）；
- leader 可在创建后继续修改 niuma 的 skills；保存后热更（下一次对话生效，不重启该 niuma）；
- 启动/停止；
- 配置修改只影响该 niuma；
- 删除/归档（后续）。

## 状态矩阵

| 状态 | 界面 |
|---|---|
| 空 | 引导创建 |
| 运行中 | 绿点 + 当前任务 |
| 空闲 | 灰点 |
| 停止 | 灰点 + 启动按钮 |
| runtime 不可用 | 不可启动 + 指引 |

## 验收标准

- 能创建/配置/启停 niuma；
- 能看到当前任务与状态；
- 继承关系可见；
- 手机可用。
