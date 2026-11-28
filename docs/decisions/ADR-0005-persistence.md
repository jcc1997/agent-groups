# ADR-0005：持久化用 SQLite（node:sqlite，WAL）

- 日期：2026-11-24 · 状态：已定

## 背景

Slice 1 的房间是内存态，hub 重启就丢。房间、消息、线程、水位、agent 注册这些都是「丢了就回不来」的数据；而 connector 的窗口、在途租约这类是「重启可以重算」的。混在一起存会把恢复逻辑搞复杂。

## 选项

1. 全部内存，重启丢。
2. append-only JSONL 事件日志 + 定期快照（我们自己重放）。
3. SQLite（node:sqlite，单文件，WAL），事件表 append-only + 投影表。

## 决定

选 3。

- 必须落库：房间、成员、消息、线程、水位、agent 注册（含 sessionId）、notice 队列。
- 不落库（重启重算）：connector 的窗口计时、在途批次与租约、渲染后的信封。
- 事件表只追加，作为审计与重放依据；投影表由事件写入时同步维护。

## 后果

- 单文件、事务、崩溃安全；查询（未读、范围、线程）直接走 SQL。
- 零 npm 依赖，但要求 Node ≥ 22.5（`node:sqlite`）；默认 PATH 上的 node 是 v20，所以平台脚本必须钉在 node 24（DSH 本来也要求 ≥24.9）。
- `node:sqlite` 目前是实验性 API，升级 Node 前要回归一次；我们本来就钉 DSH 版本，接受这个约束。

## 关联

`docs/td-runtime.md`、`docs/slice-1.md`
