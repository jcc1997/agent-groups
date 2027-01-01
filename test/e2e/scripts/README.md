# 剧本式假运行时（fake script）

这里的 YAML 给假运行时（`fake`）演一段预先写好的对话和工具调用。
假运行时只在 `AG_E2E_FAKE_RUNTIME=1` 且设置了 `AG_FAKE_SCRIPT=<yaml 路径>` 时启用；两个都没设时，`fake` 还是原来「收到: …」的复读行为。

假运行时只演剧本：它不看自己收到了什么，也不判断、不分支。每次被叫醒（Boss 发消息、收到 room 消息、被 @ 等），就按顺序演这个 agent 的下一段；没有下一段就安静结束这一轮，并记一条日志。

## 剧本格式

顶层是一个映射，键是 agent 名字：Leader / Niuma 用名字，CoS 写 `CoS`（对应 Hub 里的 `cos` 角色）。值是段（segment）的列表，每段是一串步骤，按顺序执行。

```yaml
CoS:
  - - wait: 500ms
    - room_say: 好，我先问一个问题：断网时也要能记吗？我建议也要能记。

  - - project_create: { name: 记账本 }
      save: 项目
    - issue_create: { projectId: $项目.id, title: 断网也能记账 }
      save: 议题
    - room_say: 建好了，项目编号 $项目.id，issue 编号 $议题.id。
```

用法：

- `wait: 2s`：等一下（`200ms`、`1.5s` 都行）。`AG_FAKE_SCRIPT_SPEED` 缩放等待时间：默认 1，`2` 表示快一倍，`0` 表示不等待。
- `<工具名>: { 参数 }`：通过 MCP 调用 Hub 工具。参数可以省略写成 `<工具名>:` 或 `<工具名>: {}`。工具失败（返回 `ok:false` 或协议错误）时该步骤失败，本段剩下的步骤不再执行。
- `save: 名字`：和工具步骤写在一起，把这一步的结果存进共享变量，后面的步骤、别的 agent 都能用；重启后还在。
- `room_say` 是给当前房间说话的简写：
  - `room_say: 文字`：发一条文字消息。
  - `room_say: [ 文字, { type: link, url: "..." } ]`：发多条，字符串当成文字消息，映射原样当成消息。
  - `room_say: { room: ..., content: [...] }`：需要指定房间、thread 或 @ 人时，按工具原本的参数写。
- 参数里的 `$名字` 或 `$名字.a.b`（整个值就是一个引用时保留原来的类型：数字、布尔、对象都行）读取保存的结果。指向 `{ok, data}` 时自动看 `data` 里的内容。嵌在长文字里的引用会替换成文字，对象按紧凑 JSON 写入。引用了不存在的名字或字段，这一步失败。
- 字符串里想写美元符号本身时没法转义；剧本里不要写。

不认识的键、拼错的名字、一段里写了多个动作、用了 `if` / `when` / `loop` 之类的分支或循环键，加载剧本时就会报错并带行号。

## 位置、日志和错误

- 位置与保存的值放在 node 数据目录的 `fake-script-state.json`。段开始时位置就先前进并写入磁盘，所以中途重启不会重放已经执行过的工具调用，而是从下一段继续。
- 每一步都写一行 JSON 到 node 数据目录的 `fake-script.log.jsonl`：每次被叫醒写 `type: "wake"`（收到的文字只留前 120 个字），每个步骤写 `type: "step"`（工具、参数、是否成功、错误），取消写 `type: "cancel"`，加载失败写 `type: "load"`。token 类内容会打码，不会进日志。
- 写 spec 断言「被叫醒」次数时：只在**语义上必须恰好一次**的场合用精确值（例如恢复后每段恰好一次、静默只提醒一次、空闲不重复提醒）；同一次投递可能被 coalescing 合并成一次 wake，也可能分成两次（例如 task_create 的【派工】锚点消息和紧随其后的 @ 派活消息），这类场景用区间加尾部 padding 段吸收，不写死上限。
- 步骤失败时，错误信息格式是「agent 第几段第几步 工具名：原因」，同时记日志并走运行时正常的报错路径（Hub 上这个 agent 显示异常），本轮以错误结束。
- `/stop` 或取消会立刻中止等待和后续步骤。

## 当前文件

- `start.yaml`：happy start，只用今天已有的工具，演一遍现在的产品能走到的流程。
- `p0.yaml`：P0 happy flow（F1–F4），用当前真实工具和参数演完四幕：F1 CoS 先开口；F2 聊需求、写白板（Markdown + mermaid）、发链接（Boss 点开看白板）、写 Playbook、建两个 issue；F3 Boss 说「开工」后 CoS 建 Leader 小周、小周建 Niuma 阿牛并写 Frame；F4 小周拆 task、阿牛 Handback、小周批准并 Final Rollup、CoS 批准并派第二个 issue、告诉 Boss。Boss 只在 F3「开工」前说话，之后全靠 `room_say` / request / decision 的投递和通知串联；末尾用 `no_reply` 收住批准和回应的空闲唤醒。`AG_FAKE_SCRIPT_SPEED=1` 时留 2s 给 Boss 看白板。预览里可用 `test/e2e/preplay-p0.mjs` 通过 Boss HTTP API 把全新空 Hub 驱动到这一完成态并校验最终状态（见 [deploy/preview/README.md](../../../deploy/preview/README.md)）。
- `error-unknown-tool.yaml`：E2E 错误用例；第 1 段接住 onboarding kickoff，第 2 段第一步调不存在的工具。
- P1 各流程的剧本与对应 spec 同名（`p1-f*.yaml` ↔ `test/e2e/tests/p1-*.spec.mjs`）；流程细节以每个 YAML 顶部注释为准：
  - `p1-f5-rejections.yaml`：F5 每一关先退回再通过（Frame、Handback、Final Rollup）；退回原因与自批拒绝由 spec 用真实 MCP 验证。
  - `p1-f6-proposals.yaml`：F6 一条消息两个 Proposal，CoS 一准一驳，批准的自动建 issue 并派出。
  - `p1-f7-three-niuma.yaml`：F7 一位 Leader 同时带三位 Niuma，三人各自 thread、Handback 和主对话广播。
  - `p1-f8-three-leaders.yaml`：F8 CoS 同时应付三位 Leader（忙碌中收到多条来信 / notice）；部分重叠回复由 spec 用 CoS 真实 MCP 驱动。
  - `p1-f9-two-projects.yaml`：F9 两个项目同时走（各自仓库、Track、issue、Handback、Final Rollup）。
  - `p1-f10-permissions.yaml`：F10 权限拒绝路径由 spec 用真实 MCP 直接触发；剧本只提供安静回合。
  - `p1-f11-silence.yaml`：F11 不吭声的 Agent（CoS 不发言被提醒一次、再沉默就停）与 `no_reply` 互相不叫醒。
  - `p1-f12-redirect.yaml`：F12 Boss 在聊天里改方向（CoS steer 到进行中的一轮，再带 interrupt 叫停小周）。
  - `p1-f13-boss-interject.yaml`：F13 Boss 在 Leader 房间插话（以 CoS 身份到达，CoS 收到 notice 后接话）。
  - `p1-f14-page-edit.yaml`：F14 页面上直接改和批（优先级、同期批 Final Rollup、驳回写原因）；页面操作由 spec 驱动。
  - `p1-f15-page-router.yaml`：F15 CoS 带 Boss 看页面（改模型后 `page_router` 到 `/agents/xiaozhou#model`，再到不存在的 issue）。
  - `p1-f16-board.yaml`：F16 用白板聊需求（CoS 建项目、写白板并 `page_router` 带 Boss 到白板，后续改节点 / 插流程图）。
  - `p1-f17.yaml`：F17 团队房间翻旧消息、用 thread 聊（`room_read` 从 seq 100 追平，再 `reply_to` 进同一 thread；重启后进度保留）。
  - `p1-f19-recovery.yaml`：F19 干到一半断线、重启（节点断线期间 Boss 消息、恢复后补投与续做）。
  - `p1-f20-repo-commit.yaml`：F20 Niuma 提交代码（真实 `claude` 适配器 + 测试替身 CLI 在节点 workspace 做真实 git 提交/推送）。
- F18（离线发消息）和 F22（旧页面消失）没有假剧本，由 spec 直接驱动页面 / API。
