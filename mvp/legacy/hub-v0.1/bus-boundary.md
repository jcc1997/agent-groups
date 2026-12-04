# 消息总线放哪层

**结论：A 的变体——日志、顺序、水位线、fan-out 策略归 hub；传输、唤醒、会话存活归 runtime。hub 不碰会话进程，runtime 不碰房间数据。**

## 耦合点

- **A**：只依赖一个很窄的 runtime 接口（send / wake / ack / status），接一种运行时写一个适配器；交付状态在 hub 可观测。
- **B**：每个 runtime 都要自己订阅 hub 事件、过滤房间、维护水位线、去重重试。房间成员权威在 hub，却由 runtime 各自解释，N 份实现会漂移；hub 的事件 schema 还会变成对所有运行时进程的公开协议，以后难改。

## 失败模式

- **A**：hub 挂 → 从快照 + 水位线重放 outbox，最多重复不丢；session 离线 → 水位线停住，消息自然积在日志里，重连再送。前提是 HTTP 请求路径**不同步等 send**（一个卡死的会话会拖垮接口），必须 outbox + 异步派发 + 超时；投递至少一次，靠 message id 在 runtime 去重。
- **B**：hub 挂没事，但 runtime 挂要靠自己持久化水位线，否则「它以为发过、hub 以为存过」对不上；多运行时重试语义不一致，没有单点能回答「谁收到了」。

## 换运行时 / 两种并存

A 明显好改：适配器插拔，总线逻辑只写一次；B 每接一种运行时等于重写一遍消费端。就算某运行时只能拉，也让它实现 hub 定义的 pull 接口（since-seq + ack），水位线仍归 hub。

## 落到现有代码

`agent.say` 只记事件 + 广播，正是 A 的插口：补 outbox（`delivery.queued / acked / failed`）和每 `(room, session)` 水位线，与消息同一条日志落盘、重启可续。**SSE 只服务 UI**，不能当进程间总线——单向、无 ack、无重放。
