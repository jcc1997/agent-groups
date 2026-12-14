# S5 spike：agent 进程休眠与 runtime session resume

- 状态：待执行（Stage 2 重新打开）
- 目标：证明 DSH/Claude/Codex/Pi 的 chat session 在进程退出后可 resume；确定 idle 休眠边界
- 关联：ADR-0011、D8

## 假设

1. runtime 自己持久化 session，session id 在进程退出后保持有效；
2. 用同一 session id 重启 CLI 可继续原对话；
3. 不同 runtime 的 session 目录/清理策略不同；
4. session 丢失可明确检测，不自动伪造上下文。

## 实验

对每个可用 runtime：

1. 启动 agent，进行一次对话，记录 session id；
2. 停止进程（非删除数据）；
3. 用同一 session id 启动，发第二条消息；
4. 验证回答依赖第一条上下文；
5. 删除/破坏 session 数据，验证启动/降级行为；
6. 记录 session 文件路径、清理策略、版本兼容性。

## 通过标准

- 至少 DSH 与 Claude 通过（本机/远程已有）；
- Codex/Pi 可用时通过；不可用记录环境阻塞；
- session 丢失时行为明确；
- 休眠/唤醒不丢 chat session，不依赖 Hub transcript。

## 风险

- runtime 版本升级可能使 session 不兼容；
- session 目录可能被 runtime 自动清理；
- 需要 Node 配置 session 保留策略。
