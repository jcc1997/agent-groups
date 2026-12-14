# 执行节点（Nodes）

- 页面 ID：`settings/nodes`
- 版本：v1.0
- 状态：已确认方向，待原型
- 关联：[`../25-distributed-execution.md`](../25-distributed-execution.md)

## 目标

boss 能查看和接入执行机器，知道每台机器是否在线、能跑哪些 runtime，以及如何添加/撤销。

## 入口

- 设置 → 执行节点；
- 首次 setup 的「选择执行机」步骤；
- 创建 leader / niuma 的 Node 选择器旁「管理节点」链接。

## 结构

```
设置
├─ 执行节点
│  ├─ 节点列表
│  │  ├─ 名称 / online · recently lost · offline · revoked
│  │  ├─ 平台 / arch / daemon 版本
│  │  ├─ runtime + 版本
│  │  ├─ workspace root
│  │  ├─ idle 超时
│  │  └─ 当前 agent 数 / 最近心跳
│  ├─ [＋ 添加节点] [重命名] [撤销]
│  └─ 空状态：添加节点命令
```

## 添加节点

点击「添加节点」打开对话框：

- 节点名称（默认 hostname）；
- 一次性 join token；
- 命令：
  ```
  ag node join --hub https://... --token <token> --name mac-laptop
  ```
- 复制按钮；
- 状态：等待连接 / 已连接；
- token 过期/一次性语义。

## 节点行

- 名称可改；
- 状态点 + 文案；
- runtime 能力（只列可用）；
- 最近心跳；
- 当前 agent 数；
- 操作：重命名、撤销。

## 撤销

二次确认：

> 撤销后该节点上的运行中 agent 会停止；未投递消息保留在 Hub，不会自动迁移到其他节点。

## 无节点

- 引导运行 `ag node join ...`；
- 不允许创建/启动 agent；
- setup 可以跳过 leader，进入产品。

## 状态矩阵

| 状态 | 界面 |
|---|---|
| online | 绿点，可创建/启动 agent |
| recently_lost | 黄点，暂时不可新建，等待恢复 |
| offline | 灰点，agent 显示 offline，消息排队 |
| revoked | 红色/禁用，不可重连 |

## 验收

- 能生成 join token 并在目标机器接入；
- 能看清节点能力；
- 能撤销节点；
- 没有节点时有明确指引。
