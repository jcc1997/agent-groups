# 知识库使用走查：一个 agent 进来、参与、补充

- 状态：设计走查 · 2026-11-24
- 样例仓库：`samples/kb-aigc/`（画坊 · 在线 AIGC 图片后台管理平台）
- 角色：leader `ada` 接手需求 req-21（队列优先级与限流）

这份走查只模拟一件事：**已经存在的知识库，agent 怎么读、怎么在干活过程中参与补充**。不模拟从零搭建。

---

## 第 0 步：进来（只读，不改任何文件）

agent 被认领到 req-21 时，平台通过认领接口下发注入包（内部就是一次 `kb_context({ scope: "req-21" })`）：

```text
MEMORY.md 摘要
  项目目标：后台管理 AIGC 图片任务全链路（提交/排队/审核/计费/归档）
  硬约束：积分账本只增不改；任务必须过审；不能改变已提交任务的顺序
  进行中需求：req-21 队列优先级与限流；req-22 审核双供应商
  地图入口：topic-pipeline / topic-audit / open-questions
  最近定过的事：m-4a1c 三档优先级；m-5b2d 免费每分钟 5 个；m-6c3e 甲→乙审核

当前需求 README
  目标：付费更快、限免费频率、不动已排队任务
  验收口径：三档顺序 / 免费每分钟 5 个 / 顺序不变
  硬约束：账本只增不改；不许为限流丢任务

最近记忆（req-21）
  m-4a1c 队列三档优先级
  m-5b2d 免费每分钟 5 个
  m-3f9e 旧队列 Redis 计数 TTL 30 分钟
  m-1d7a 疑问：要不要手动置顶

未决问题入口
  open-questions.md（3 条）
```

它拿到的不是全文，是索引和入口。接下来自己决定读什么：

```text
kb_search({ query: "限流 优先级", scope: "req-21" })
→ n-priority-model 不存在（还没写）
→ 命中 m-4a1c、m-5b2d、n-queue-structure

kb_open({ id: "n-queue-structure" })
→ 读到「准入队列 + 执行队列」的两层结构

kb_links({ id: "n-queue-structure" })
→ 出链：m-3f9e；入链：无（地图 topic-pipeline 指向它）
```

**这一步没有产生任何文件改动，也没有 commit。**

---

## 场景 A：开完一场会，把结论记下来

触发：和boss、小周开完「限流方案」会。会议记录由平台会议工具写，结论由 agent 写进知识库。

调用：

```text
meeting_record_write({ requirement: "req-21", roomId: "room-92", ... })
memory_capture({ text: "限流按用户维度算，不按 IP", kind: "decision", scope: "req-21", refs: ["mtg-20261124-限流方案"] })
memory_capture({ text: "Redis 限流计数 TTL 与窗口不一致，计数要迁到数据库", kind: "fact", scope: "req-21", refs: ["mtg-20261124-限流方案"] })
```

改了哪些文件：

| 文件 | 内容 |
|---|---|
| `requirements/req-21/meetings/mtg-20261124-限流方案.md` | 会议时间、参与者、房间号、消息范围、三条结论、待办 |
| `memory/2026-11/m-9k3p.md` | 新建，`kind: decision`，一句话「限流按用户维度算」 |
| `memory/2026-11/m-ak4q.md` | 新建，`kind: fact`，一句话「Redis TTL 漂移」 |

commit：`ec4dee2 meeting(record)+memory(capture): req-21 限流方案评审`

---

## 场景 B：口径变了，旧结论要作废（不删、不改旧条）

触发：会上把免费用户限流从「每分钟 5 个」改成「每 10 分钟 30 个」。

调用：

```text
memory_capture({
  text: "免费用户限流改为每 10 分钟最多 30 个",
  kind: "constraint",
  scope: "req-21",
  refs: ["mtg-20261124-限流方案"],
  supersedes: "m-5b2d"
})
```

改了哪些文件：

| 文件 | 内容 |
|---|---|
| `memory/2026-11/m-bl5r.md` | 新建，新口径，frontmatter `supersedes: m-5b2d` |
| `memory/2026-11/m-5b2d.md` | 旧文件被平台改状态：`status: superseded`，`supersededBy: m-bl5r`；正文不动 |

效果：默认检索不再返回旧条；查历史或 `status: superseded` 时仍能看到旧口径，知道它被谁取代。

commit：`b93f84d memory(capture): 免费限流口径调整（supersedes m-5b2d）`

---

## 场景 C：攒够了，把记忆提升成知识页

触发：优先级和限流的相关记忆已经三条，该写成一页给人看。

调用：

```text
note_write({
  title: "队列优先级模型",
  type: "decision",
  scope: "req-21",
  summary: "回答任务按什么顺序出队，以及三档优先级的边界与限流口径",
  body: "## 结论 ... ## 理由 / 反例 ... ## 关联 ...",
  refs: ["m-4a1c", "m-5b2d", "m-bl5r", "m-9k3p"]
})
memory_promote({ memoryId: "m-4a1c", title: "队列优先级模型", ... })
link_add({ from: "n-queue-structure", to: "n-priority-model", why: "出队顺序见这里" })
```

改了哪些文件：

| 文件 | 内容 |
|---|---|
| `notes/n-priority-model.md` | 新建知识页：结论、理由与反例、关联 |
| `memory/2026-11/m-4a1c.md` | `status: promoted`，`promotedTo: n-priority-model`；正文不动 |
| `notes/n-queue-structure.md` | `refs` 追加 `n-priority-model`，正文追加一行出链 |

commit：`596672a note(write)+memory(promote)+link(add): 队列优先级模型`

---

## 场景 D：更新入口

触发：新增了知识页，地图和常驻索引要跟上，否则下个人找不到。

调用：

```text
map_write({ name: "topic-pipeline", entries: [
  { target: "n-priority-model", why: "三档优先级 + 限流口径的完整结论" },
  { target: "m-bl5r", why: "免费限流口径（取代 m-5b2d）" },
  ...
]})
kb_index_write({ body: "..." })   // MEMORY.md 整页更新，≤120 行
```

改了哪些文件：

| 文件 | 内容 |
|---|---|
| `maps/topic-pipeline.md` | 入口增加 `n-priority-model`；旧条目注明「已提升」「已取代」 |
| `MEMORY.md` | 「最近定过的事」更新；新增「已知问题」段放 TTL 漂移 |

commit：`e78a1f2 map(write)+kb_index_write: 更新队列地图与常驻索引`

---

## 场景 E：收尾整理

触发：需求这一轮的工作告一段落，记忆开始重复、收件箱有碎片。

调用：

```text
kb_tidy({ scope: "project", dryRun: true })
→ 报告：1 组重复（m-7h1i / m-8i2j）、收件箱 3 条待处理、悬空链接 0
kb_tidy({ scope: "project" })
```

改了哪些文件：

| 文件 | 内容 |
|---|---|
| `memory/2026-11/m-7h1i.md` | `status: merged`，`mergedInto: m-8i2j`（正文不删） |
| `maps/topic-audit.md` | 重复条目合并为一条 |
| `inbox/2026-11-24-碎片.md` | 改为「已整理」：记录处理结果，原文保留追溯 |
| `memory/2026-11/m-cm6s.md` | 收件箱转出的疑问记忆（300 张未限流） |
| `memory/2026-11/m-dn7t.md` | 收件箱转出的事实记忆（测试环境单节点） |
| `maps/open-questions.md` | 增加一条未决问题 |

commit：`8924683 kb_tidy: 合并重复记忆、清理收件箱、补未决问题`

---

## 整条链长什么样

```text
agent 调工具
   → 平台校验（权限、格式、长度、引用是否存在）
   → 写文件（新建/改状态/追加，绝不物理删除）
   → 同一事务更新 SQLite 索引
   → git commit（作者 = agent，消息 = 工具动词 + 范围）
   → 返回 id / path / commit
```

读的时候反过来：`kb_search` 走索引找到 id 和路径，`kb_open` 读文件原文。

## 怎么判断它用得好不好

- 好的信号：一条记忆一句话；有来源引用；口径变更加了 supersede；知识页有结论、理由、反例；地图和索引跟着更新。
- 坏的信号：把会议原文粘进记忆；同一结论反复记；改了旧记忆的正文；知识页只有结论没有理由；一个月后 MEMORY.md 超长；收件箱从不清理。
