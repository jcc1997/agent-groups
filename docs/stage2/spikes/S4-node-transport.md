# S4 spike：Hub–Node 传输与注册

- 状态：待执行（Stage 2 重新打开）
- 目标：证明 Node 出站 WSS 能在目标网络/进程中完成注册、心跳、能力上报、断线重连、命令幂等
- 关联：ADR-0011、D8

## 假设

1. Node 只需出站 WSS，不需要公网入站；
2. 单连接可承载多 agent 的 start/deliver/stop/event；
3. 心跳 15s、45s 判 offline 可满足；
4. 重复 commandId/deliveryId 可用幂等键去重；
5. TLS/WSS 可通过 Caddy/Nginx 终止。

## 实验

- 本机 Hub + 本机 Node，临时端口/数据目录；
- 远程 Linux Node（`ssh cloud`）连接本机 Hub；
- 用 fake node client 模拟：
  - join token 成功/过期/错误；
  - 断线/重连；
  - 重复 hello/start/deliver；
  - 版本不匹配；
  - 心跳丢失。
- 记录连接日志、帧序列、重连时间、错误码。

## 通过标准

- 远程 Node 在 5s 内上线；
- 断线后 10s 内重连并上报 agent 快照；
- 重复命令不产生二次副作用；
- 错误 token/版本拒绝且不泄露；
- 无入站端口要求。

## 待记录

- 命令/结果/时间；
- 网络拓扑和代理限制；
- 结论与 D8 协议修订。
