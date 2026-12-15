# S4 spike：Hub–Node 传输与注册

- 状态：**通过（2026-12-15，带待办）**
- 目标：证明 Node 出站 WSS 能在目标网络/进程中完成注册、心跳、能力上报、断线重连
- 关联：[ADR-0011](../decisions/ADR-0011-hub-node-execution.md)、[D8](../../stage3/D8-hub-node-execution.md)
- 代码：`internal/nodewire`、`internal/hub/nodews.go`、`internal/node/ws.go`、`internal/app/nodeconn.go`
- 测试：`internal/hub/nodews_test.go`、`internal/hub/nodes_test.go`

## 假设

1. Node 只需出站 WSS，不需要公网入站；
2. 单连接可承载多 agent 的 start/deliver/stop/event；
3. 心跳 15s、45s 判 offline 可满足；
4. 重复 commandId/deliveryId 可用幂等键去重；
5. TLS/WSS 可通过反向代理终止。

## 实验与证据

### A. 本机 WSS

命令：

```bash
go test ./internal/hub -run TestNodeWebSocketHelloAndHeartbeat -count=1 -v
```

结果（2026-12-15）：`PASS`。覆盖：

- node token 鉴权后建立 `/api/v1/nodes/ws`；
- `node.hello` → `node.welcome`；
- Hub 连接注册表可向该 node 下发 frame；
- 客户端断开后连接计数归零；
- 撤销节点会关闭其连接。

### B. 远程 Linux Node

环境：本机临时 Hub（端口 46123），远程 Linux `43.153.79.19` 作为 Node；测试期间用 SSH 反向隧道把远程 `127.0.0.1:46123` 转到本机 Hub（仅因为本机 Hub 没有公网入口，不代表产品需要隧道）。

步骤与结果：

1. 交叉编译 Linux 二进制，scp 到远程 `/tmp/ag-s4`；
2. 远程执行 `./agent-groups node join --hub http://127.0.0.1:46123 --token <join-token> --name linux-s4 ...`；
3. 远程执行 `node run`；
4. Hub 日志：`node websocket connected nodeId=node_... name=linux-s4 agents=0`；
5. `/api/v1/nodes`：`linux-s4 online linux amd64`；
6. kill 远程 node 进程后重新执行 `node run`；2s 内重新出现 `node websocket connected`，状态恢复 `online`。

结论：Node 只需出站连接，WSS 注册/心跳/重连在真实独立机器上可用。

### C. 错误 token / 重复命令

- join token 错误/过期/重复使用：HTTP 层测试拒绝（`nodes_test.go`）。
- node token 错误：WS handshake 401。
- 重复 commandId 幂等：**尚未实现**，只有 broker 下发通道和 ack 骨架；在 M6.3 的 agent 执行器中补持久化 commandId 去重。
- 版本不匹配：**尚未实现**；D8 协议保留版本协商，M6.3 前补。

## 通过标准对照

| 标准 | 结果 |
|---|---|
| 远程 Node 5s 内上线 | ✅ 约 2s |
| 断线 10s 内重连 | ✅ 约 2s |
| 重复命令不产生二次副作用 | ⚠️ 执行器待实现 |
| 错误 token 拒绝 | ✅ |
| 无入站端口要求 | ✅ Node 全出站 |

## 结论

- 采用 WSS 作为 Hub–Node 主通道；HTTP join/heartbeat 只作为 bootstrap/`--once` 调试。
- Node `run` 默认 WSS，断线后 2s 重试连接；首次心跳带重试，避免 Hub 启动竞态。
- 重复 commandId 去重与版本协商列为 M6.3 进入条件，不阻塞传输选型。
