# Node 内置 keep-awake（macOS）

> 面向：部署 macOS 执行节点的运维。部署步骤见 [`distributed-node.md`](distributed-node.md)。

## 行为

- `agent-groups node run` 在 macOS 上启动时，会自动拉起
  `/usr/bin/caffeinate -i -s -w <node pid>`，在 node 进程的整个生命周期内阻止 idle sleep
  与 AC 电源下的系统 sleep；**没有开关**（无 flag / env / 配置）。
- 其它平台（Linux 等）为 no-op：服务器没有这种睡眠行为。
- 单机自动节点走同一条 `node run` 路径，行为一致。
- `caffeinate -w <node pid>` 在 node 进程消失后自然退出；`runNodeRun` 返回或收到
  SIGINT / SIGTERM 时也会主动结束 helper（最多等 500ms，不会卡住关闭流程）。
- helper 启动失败（例如 `/usr/bin/caffeinate` 缺失）时只记录一条 WARN
  （`keep-awake helper failed to start; continuing without it`），node 照常运行、重连。

## 为什么这样做

macOS 的 Idle / Deep Idle Sleep 会断开 node 到 Hub 的 WebSocket；主机醒来后 node 重新连接，
再由 pending replay 续投。之前用 LaunchAgent 外挂 `/usr/bin/caffeinate -i -s` 只是临时方案，
现在由 node 二进制自带。

直接调用系统自带的 `caffeinate` 不需要 cgo，也不影响 `CGO_ENABLED=0` 的
linux/darwin amd64/arm64 交叉编译。`-i` 防止 idle system sleep，`-s` 在 AC 电源下防止系统
sleep，`-w <pid>` 让 helper 在 node 进程退出后自行退出。

## 不覆盖的情况

- 合盖、手动睡眠、电池供电时 macOS 仍可能 sleep（`-s` 只在 AC 下生效）。
- sleep 期间的断线由现有的 WebSocket reconnect + pending replay 恢复；本行为不改协议、
  不改投递逻辑。
- `--once` 调试路径也会短暂启动 helper，并随命令退出。

## 验证

```bash
# 应看到 caffeinate -i -s -w <node pid>
ps -o pid,ppid,command -p "$(pgrep -f 'caffeinate -i -s -w' | head -1)"
# AC 下可见 caffeinate 持有的 sleep 断言
pmset -g assertions
```

node 日志中会出现 `keep-awake enabled` 及 helper 命令；失败时是上面那条 WARN。
