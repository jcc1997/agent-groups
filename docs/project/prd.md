# Agent Groups restart PRD

2026-12-25 · **第一轮评审：第一到第四部分** · 确认后再写后五部分

> 流程是 PRD → TD → 研发。PRD 讲为什么做、给谁用、怎么用、做到什么样。PRD 确认后，TD 接着写在本文后面。
>
> 图里的颜色：黄色是 Boss，蓝色是 CoS，绿色是 Leader，灰色是 Niuma。

---

# 一、背景

## 1.1 为什么 restart

**根源是产品模型错了，所以跑不起来。**

旧模型以 Boss 为中心：Boss 带着一群 Agent，在一个个房间里聊天，Secretary 在旁边帮忙。Agent 做完一步就停下，等 Boss 看、等 Boss 说下一步。Boss 一走，团队就停。

**旧模型**：每一圈都要经过 Boss。

```mermaid
flowchart LR
  B["Boss 说下一步"] --> A["Agent 做一步"] --> W["停下，等 Boss 看"] --> B
  class B boss
  class A,W niuma
  classDef boss fill:#fde68a,stroke:#b45309,color:#1f2937
  classDef cos fill:#bfdbfe,stroke:#1d4ed8,color:#1f2937
  classDef leader fill:#bbf7d0,stroke:#15803d,color:#1f2937
  classDef niuma fill:#e5e7eb,stroke:#4b5563,color:#1f2937
```

**新模型**：Boss 在圈外，圈自己转。

```mermaid
flowchart LR
  B["Boss 说清想要什么"] -->|开工| C["CoS 派 issue"]
  C --> L["Leader 框定、拆开"] --> N["Niuma 干活"] --> R["Leader 检查、汇报"] --> V["CoS 验收"]
  V -->|下一个| C
  B -.->|随时能看、能插手| C
  class B boss
  class C,V cos
  class L,R leader
  class N niuma
  classDef boss fill:#fde68a,stroke:#b45309,color:#1f2937
  classDef cos fill:#bfdbfe,stroke:#1d4ed8,color:#1f2937
  classDef leader fill:#bbf7d0,stroke:#15803d,color:#1f2937
  classDef niuma fill:#e5e7eb,stroke:#4b5563,color:#1f2937
```

这不是少几个功能的问题。模型不变，加再多房间、会议和验收卡，也只是让 Boss 有更多地方要盯。

| | 旧模型 | 新模型 |
|---|---|---|
| 谁推动 | Boss | CoS |
| Boss 的位置 | 每一步都要经过 | 说清想要什么，之后能看、能插手 |
| 团队的上级 | Boss，旁边有个 Secretary | CoS |
| 围绕什么转 | 房间里的对话 | issue 从提出到完成 |
| 怎样算做完 | Boss 看了说行 | 开工前 Frame 说好，验收照着对 |
| 每个项目的做法 | 靠口头教 | 写在项目自己的 Playbook 里 |
| 做完一件之后 | 等 Boss | CoS 派下一件 |

## 1.2 旧的东西怎么办

像把一辆 SUV 改成轿车：底盘和发动机能用就接着用，车身要重做。

| | 有哪些 |
|---|---|
| **接着用** | 让各种 Agent 常驻运行；多台机器接入；消息可靠送达；项目文档、知识和白板；skill 库；创建和停止 Leader、Niuma |
| **改了再用** | 需求改成 issue，加上 Track 和新状态；房间改成团队干活的地方；首次设置；整个界面 |
| **不要了** | Secretary、会议、Boss 验收页和验收卡、旧数据 |

每一步具体用到哪些，见第四部分。

## 1.3 目标

让人把一件事交给一群 Agent 后，**不盯着，事情也能一件接一件做完**。

**怎样算成功**：在一个全新的 Hub 上，同时有一个软件项目和一个非软件项目。Boss 说清想要什么，说「开工」，然后离开。回来时，两个项目都至少做完了两个 issue，中间没有人催过，每个结果都能对上当初说好的标准。

---

# 二、方法论

产品的中心是一套方法论，Hub 是照着它做的工具。**工具帮人这样做事，不强迫人这样做事。**

## 2.1 怎么组织人

```mermaid
flowchart TB
  B["Boss"] <-->|"聊需求、看结果"| C["CoS，只有一个"]
  C <-->|"派 issue / 汇报"| L1["Leader A"]
  C <-->|"派 issue / 汇报"| L2["Leader B"]
  L1 <-->|"派 task / 交回"| N1["Niuma"]
  L1 <-->|"派 task / 交回"| N2["Niuma"]
  L2 <-->|"派 task / 交回"| N3["Niuma"]
  class B boss
  class C cos
  class L1,L2 leader
  class N1,N2,N3 niuma
  classDef boss fill:#fde68a,stroke:#b45309,color:#1f2937
  classDef cos fill:#bfdbfe,stroke:#1d4ed8,color:#1f2937
  classDef leader fill:#bbf7d0,stroke:#15803d,color:#1f2937
  classDef niuma fill:#e5e7eb,stroke:#4b5563,color:#1f2937
```

| 角色 | 像公司里的谁 | 负责 | 不做 |
|---|---|---|---|
| **Boss** | 老板 | 说清想要什么；想看就看，想插手就插手 | 不用派活、催进度、逐个审批 |
| **CoS** | 替老板管事的人，只有一个，管所有项目 | 聊清需求，安排人和事，看 Frame，验收，推下一件 | 不亲自干活，再小也派下去 |
| **Leader** | 带团队的负责人 | 框定任务，拆开，交给 Niuma，检查，汇报 | 不自己新增 issue，想做新的就提 Proposal |
| **Niuma** | 干活的人 | 做完一个 task，交回结果 | 不改 task 的范围 |

- **Boss 是需求的来源，CoS 是主角。** 整个流程由 CoS 转起来，不等 Boss。
- **团队只认得 CoS。** Boss 插手时，就是坐到 CoS 的位置上说一句，团队照做，不用分辨是谁说的。
- **Leader 之间不直接商量。** 需要协调的事由 CoS 安排。

## 2.2 怎么推进事

**东西怎么分层**：

```mermaid
flowchart TB
  P["项目：记账本"] --> T1["Track：记账"]
  P --> T2["Track：同步"]
  P --> T3["Track：报表"]
  T1 --> I1["issue：断网也能记账"]
  T2 --> I2["issue：联网后自动同步"]
  I1 --> K1["task：把账先存在手机上"]
  I1 --> K2["task：断网时给出提示"]
```

Track 是业务线，长期维护；issue 是要做的一件事；task 是拆出来的一份活。

**六个词怎么串起来**：Track 定好业务线，其余五个词是围着 issue 的动作。

```mermaid
flowchart LR
  C["CoS"] -->|派 issue| L["Leader"]
  L -->|Frame| C
  L -->|Brief| N["Niuma"]
  N -->|Handback| L
  L -->|Rollup| C
  L -.->|Proposal| C
  class C cos
  class L leader
  class N niuma
  classDef boss fill:#fde68a,stroke:#b45309,color:#1f2937
  classDef cos fill:#bfdbfe,stroke:#1d4ed8,color:#1f2937
  classDef leader fill:#bbf7d0,stroke:#15803d,color:#1f2937
  classDef niuma fill:#e5e7eb,stroke:#4b5563,color:#1f2937
```

| | 是什么 | 谁对谁 |
|---|---|---|
| **Track** | 项目分成哪几条业务线。和 Leader 没有固定对应，一位 Leader 可以管几条 | CoS 和 Boss 商定 |
| **Frame** | 框定一个 issue：怎样算完成、动哪里、拆成哪些 task。先想好怎样算完成，再倒推要做什么 | Leader 给 CoS 看 |
| **Brief** | 把一个 task 交代清楚 | Leader → Niuma |
| **Handback** | 对照 Brief 交回成果 | Niuma → Leader |
| **Rollup** | 对方需要知道的事一有更新，就告诉对方 | Leader → CoS |
| **Proposal** | 提议新增一个 issue | Leader → CoS |

## 2.3 Playbook：每个项目自己的写法

六个词是什么意思，所有项目都一样。**在这个项目里具体是什么，写在它的 Playbook 里。**

| | 软件项目「记账本」 | 研究项目「行业跟踪」 |
|---|---|---|
| **Track** | 记账、同步、报表 | 竞品、政策、用户 |
| **Frame** 怎样算完成 | 哪些测试通过、在手机上走一遍看到什么 | 要回答哪个问题、查过哪些来源 |
| **Brief** | 用哪个分支、改哪些部分、过哪些测试 | 查哪段时间、哪些来源、不查什么 |
| **Handback** | PR、测试报告 | 结论、原文链接、反面证据 |
| **Rollup** | 验收环境、PR 列表、谁在做什么 | 哪个判断变了、依据是什么 |
| **Proposal** | 背景、几个方案、推荐 | 新问题、为什么值得查 |

---

# 三、用户故事

用户是**手上有好几件事、想交给 Agent 团队去做的人**。下面用「记账本」和「行业跟踪」两个项目来说。

## 3.1 Boss

**开始**

1. 我第一次打开 Hub，接上自己的电脑、创建好 CoS，就能开始聊，不用先学一堆概念。
2. 我只有一个模糊的想法，CoS 会一轮轮问我，每个问题都带建议，直到我们俩理解一致。能查到的它自己去查，不来问我。
3. 聊的时候，我能看到项目、Track 和 issue 一点点成形，觉得不对当场就能改。
4. 我说「开工」之前，没有任何 Agent 开始干活、花钱。

**离开和回来**

5. 开工后我可以关掉页面去忙别的，事情照样往下走。
6. 我回来能很快看懂：做完了什么、正在做什么、卡在哪里。
7. 我问 CoS「记账本怎么样了」，它直接说结论，不甩给我一堆记录。
8. 我能看任何一个 Leader 和 Niuma 的房间，知道他们到底在干什么。

**插手**

9. 我看到方向不对，可以跟 CoS 说，也可以在房间里直接说，或者直接改 issue。哪种都立刻生效。
10. 我插完手就可以走，不用跟到底。CoS 知道我说过什么，不会又改回去。
11. 我正在看一个页面时，CoS 不会突然把页面切走。

**管多个项目**

12. 我只跟一个 CoS 聊，不用想该找谁。它不会把两个项目的事搞混。
13. issue 多了以后，我能按项目、Track、Leader、状态和优先级筛选，做完的默认不占地方。
14. 我在手机上也能聊、能看、能插手，不是把电脑页面缩小。

## 3.2 CoS

15. 任何一个 Leader 找我，不管 Boss 在不在、在看哪里，我都收得到。
16. 我能同时管很多条线：派出去就去办下一件，有回音了再接着办，每条线都记得走到哪了。
17. 我正在看一份很长的 Frame 时 Boss 开口了，我能先停下来答他，再接着看。
18. 我能看代码、跑检查、打开验收环境，亲自判断结果，而不是只听汇报。
19. 我有地方记自己学到的东西，换了模型或机器也不丢；做法不好用，我能改自己的 skill。

## 3.3 Leader

20. 我收到 issue 时，背景、想要的结果和这个项目的 Playbook 都在一起，不用到处找。
21. 我的 Frame 没说清，CoS 会告诉我是哪一条，而不是一句「不行」。
22. 我把 task 派出去，Niuma 就开始干，不用我再去喊一遍。
23. 我发现一件值得做的事，可以提 Proposal，手上的活不用停。

## 3.4 Niuma

24. 我拿到的 Brief 不看聊天记录也能照着做，知道做到哪里为止、要交什么。
25. 我卡住了，说清卡在哪里就有人处理，不会一直干等。

---

# 四、核心流程

## 4.1 总览

```mermaid
flowchart TB
  S1["① 首次设置"] --> S2["② 聊需求"] --> S3["③ 建项目、写 Playbook"] --> S4{"④ Boss 说开工？"}
  S4 -->|还没说清| S2
  S4 -->|开工| S5["⑤ CoS 派 issue"]
  S5 --> S6["⑥ Leader Frame"] --> S7{"⑦ CoS 看 Frame"}
  S7 -->|退回| S6
  S7 -->|通过| S8["⑧ Leader Brief"]
  S8 --> S9["⑨ Niuma working"] --> S10{"⑩ Handback<br/>Leader 看成果"}
  S10 -->|退回| S9
  S10 -->|"接受，还有 task"| S8
  S10 -->|task 都完成| S11["⑪ Leader Rollup<br/>请 CoS 验收"]
  S11 --> S12{"⑫ CoS 验收"}
  S12 -->|退回| S8
  S12 -->|通过| S13{"⑬ 还有下一个？"}
  S13 -->|有| S5
  S13 -->|都做完了| E["告诉 Boss，建议接下来做什么"]
  E --> S2
  class S1,S4 boss
  class S2,S3,S5,S7,S12,S13,E cos
  class S6,S8,S10,S11 leader
  class S9 niuma
  classDef boss fill:#fde68a,stroke:#b45309,color:#1f2937
  classDef cos fill:#bfdbfe,stroke:#1d4ed8,color:#1f2937
  classDef leader fill:#bbf7d0,stroke:#15803d,color:#1f2937
  classDef niuma fill:#e5e7eb,stroke:#4b5563,color:#1f2937
```

⑭ Boss 插手可以发生在任何一步，见 4.4。

**issue 的状态跟着流程走**：

```mermaid
stateDiagram-v2
  state "待开始" as s1
  state "框定中" as s2
  state "待确认" as s3
  state "进行中" as s4
  state "待验收" as s5
  state "完成" as s6
  [*] --> s1
  s1 --> s2: CoS 派出
  s2 --> s3: Leader 交 Frame
  s3 --> s2: CoS 退回
  s3 --> s4: CoS 通过
  s4 --> s3: Frame 要改
  s4 --> s5: Leader 请验收
  s5 --> s4: CoS 退回
  s5 --> s6: CoS 通过
  s6 --> s4: Boss 重新打开
```

| 状态 | 意思 | 在谁手上 |
|---|---|---|
| 待开始 | 建好了，还没派 | CoS |
| 框定中 | 正在 Frame | Leader |
| 待确认 | Frame 交了，等 CoS 看 | CoS |
| 进行中 | Niuma 在干 | Leader |
| 待验收 | 做完了，等 CoS 验收 | CoS |
| 完成 | 验收通过 | — |

被退回就回到上一步，并标出「被退回」和原因。也可以取消。完成和取消的可以归档，归档后默认不显示。

**流程靠消息转**：每一步的结果都直接送到下一个人手上，并叫醒对方。没有人需要定时去看。

> 下面每一步都写明用到 Hub 的什么能力：**〔沿用〕** 现在就有，**〔改造〕** 有但不合用，**〔新增〕** 现在没有。

## 4.2 开始

```mermaid
sequenceDiagram
  actor B as Boss
  participant C as CoS
  participant H as Hub 页面
  participant L as Leader
  B->>H: ① 接入 Node，创建 CoS
  C->>B: 想做什么？
  loop ② 直到没有含糊的地方
    C->>B: 一轮问题，每个带建议
    B->>C: 可以，或者哪里不同意
    C->>H: ③ 更新项目、Track、Playbook、issue
    H-->>B: 当场看到，可以直接改
  end
  C->>B: ④ 复述一遍，可以开工吗？
  B->>C: 开工
  C->>L: 创建 Leader，派第一个 issue
  Note over B: 可以离开了
```

### ① 首次设置

Boss 打开全新的 Hub，跟着两步走：

1. **接入 Node**：Hub 所在的机器自动接入；想用别的机器，复制一条命令到那台机器上运行。
2. **创建 CoS**：选 Node、Runtime 和模型。

完成后聊天直接展开，CoS 先开口，问 Boss 想做什么。

- **没有可用的 Runtime**：说明缺什么、怎么装，装好后点一下重新检测，不用重来。
- **中途关掉**：下次从没做完的那一步继续。

**用到的能力**：接入 Node〔沿用〕· 检测 Runtime〔沿用〕· 选择模型〔改造，现在要手输名字〕· 创建 CoS〔新增，取代 Secretary〕

### ② 聊需求

> Boss：我想让记账本断网也能用。
> CoS：断网时是只能看，还是也要能记？我建议也要能记，因为记账多半发生在外面。

- CoS **一轮问几个当下能答的问题**，每个都带建议。同意就回「可以」，只说不同意的。
- 能自己查到的不问，比如现有代码是什么样。
- 问到没有含糊的地方为止。**Boss 说「开工」之前，CoS 不派任何活。**
- 不限于第一次。以后 Boss 有新目标，也从这一步开始，不影响正在做的事。

聊天只有一个，浮在每个页面上，关掉再打开还在。它是 Boss 和 CoS 之间的，团队看不到。

**用到的能力**：CoS Chat〔新增〕· CoS 用 shell 查资料〔改造，Secretary 没有 shell〕· CoS 自己的空间，记下聊定的事〔新增〕· CoS 的 skill，随时能改〔改造〕

### ③ 建项目、写 Playbook

聊的同时，CoS 把聊定的内容建出来，页面上随之出现：

- **项目**：名字、目标，用已有目录、新建目录还是 repo
- **Playbook**：六个词在这个项目里是什么。Track 和 Frame 必须聊清，其余由 CoS 拟好给 Boss 看
- **首批 issue**：每个写明背景、想要的结果、属于哪条 Track、优先级。不写怎么做，那是 Leader 的事

Boss 可以直接在页面上改，改了 CoS 马上知道。

- **已有的项目**：CoS 先读现有内容，提出 Track 分法，不让 Boss 从头说。
- **Boss 不想聊 Playbook**：可以跳过，CoS 先按通用意思拟一份，以后再改。

**用到的能力**：项目〔沿用〕· Track〔新增〕· Playbook，改动留版本〔新增〕· issue，Boss 和 CoS 都能新增和修改〔改造，现在 Boss 只能看〕· 页面自动更新〔改造〕

### ④ 开工

CoS 用自己的话说一遍：

> 我理解你要的是：记账本断网也能记，联网后自动同步，不重复。先做断网记账，再做同步。报表这次不动。我会请一位 Leader，放在你的 Mac 上，用 Opus。可以开工吗？

Boss 说「开工」，CoS 创建 Leader，派出第一件活。目录或 repo 还没准备好，**第一个 issue 就是把它准备好**，也由 Leader 去做。

这是流程里唯一需要 Boss 点头的地方。之后在聊定的目标里，CoS 自己往下推。

- **Leader 不够用**：CoS 自己加人，事后告诉 Boss。
- **选的机器离线或模型不能用**：CoS 说明原因并换一个，不会卡在那里。

**用到的能力**：创建 Leader〔改造，要能由 CoS 来做〕· 按机器列出可用模型〔新增〕

## 4.3 一圈

一个 issue 顺利走完时，谁跟谁说了什么：

```mermaid
sequenceDiagram
  participant C as CoS
  participant L as Leader
  participant N as Niuma
  C->>L: ⑤ 派 issue
  Note over C,L: 框定中
  L->>C: ⑥ 交 Frame
  Note over C,L: 待确认
  C->>L: ⑦ 看清楚了，通过
  Note over C,L: 进行中
  loop 每个 task
    L->>N: ⑧ Brief
    N->>N: ⑨ working
    N->>L: ⑩ Handback
    L->>N: 接受，或者退回再改
  end
  L->>C: ⑪ Rollup，请验收
  Note over C,L: 待验收
  C->>C: ⑫ 照着 Frame 逐条对
  C->>L: 通过
  Note over C,L: 完成
  C->>L: ⑬ 派下一个 issue
```

### ⑤ CoS 派 issue

CoS 在 Leader 的房间里直接交代：做哪个 issue、为什么现在做、先 Frame 给我看。Leader 立刻收到，用自己的话复述一遍，开始 Frame。

issue：待开始 → **框定中**

- **Leader 正忙**：issue 排在后面，手上的做完自动接着做。
- **Leader 离线**：消息留着，上线就收到。CoS 能看到它还没收到，可以改派给别人。

**用到的能力**：Leader 房间〔沿用〕· 消息送达并叫醒〔沿用〕· CoS 在任何房间说话〔改造，Secretary 只能跟着 Boss 走〕· 派出 issue 就通知对方〔新增〕· 自动带上 Playbook〔新增〕

### ⑥ Leader Frame

Leader 先看真实的代码或资料，再写清：

- **怎样算完成**：每条都能回答「是」或「否」，并说明用什么证明
- **动哪里，不动哪里**
- **拆成哪些 task**：各自怎样算完成，谁先谁后

> 断网记账 · 怎样算完成：飞行模式下记三笔，重启应用后三笔都在；联网后账本里正好多三笔，不重复。

issue：框定中 → **待确认**

- **issue 本身没说清**：Leader 问 CoS，CoS 能答就答，答不了再问 Boss。
- **发现这件事比想的大**：Leader 建议拆成几个 issue，由 CoS 决定。

**用到的能力**：Leader 读代码和资料〔沿用〕· issue 上有一份 Frame〔新增〕· task〔沿用〕

### ⑦ CoS 看 Frame

CoS 收到后看三点：做完是不是 Boss 要的结果；怎样算完成能不能直接检查；Niuma 拿到 task 会不会要猜。

- **通过**：Frame 定下来，留在 issue 上，以后验收照着它对。issue：待确认 → **进行中**
- **退回**：写明哪一条不清楚。issue：待确认 → **框定中**

等的时候，Leader 可以先去框下一个 issue。

- **做到一半发现 Frame 错了**：Leader 说明原因，改了重新给 CoS 看。旧的那份还能查到，不能悄悄放宽标准。
- **Leader 没等通过就派活**：Hub 不硬拦，但页面上看得出来，CoS 会知道。

**用到的能力**：Leader 的消息送到 CoS，不管 Boss 在不在〔新增〕· 通过和退回 Frame，保留历史〔新增〕· CoS 查看代码〔新增〕

### ⑧ Leader Brief

Leader 给每个 task 写一份 Brief，交给一位 Niuma。Brief 不靠聊天记录也能看懂：要什么结果、只改哪里、不能动什么、要通过什么检查、交回什么。

互不影响的 task 可以同时派给几位 Niuma。派出后 Niuma 立刻收到，复述一遍，开始干。

**用到的能力**：创建 Niuma〔沿用〕· 派出 task 就通知对方〔新增，现在只改记录，对方不知道〕· Brief 留在 task 上〔新增〕

### ⑨ Niuma working

Niuma 在自己的工作区里干活。Boss、CoS 和 Leader 都能看到它在忙什么。干不下去时，按下面的路走，**每条路都有人接，不会停在那里等 Boss**：

```mermaid
flowchart LR
  W["Niuma 干不下去"] --> Q{"为什么"}
  Q -->|需要权限| P["CoS 批或不批"]
  Q -->|卡住了| L["Leader 处理"]
  Q -->|超时、断线| R["Hub 自动恢复"]
  Q -->|模型不能用| M["CoS 换一个模型"]
  L -->|解决不了| C["CoS 处理"]
  R -->|恢复不了| L
  P --> G["接着干"]
  L --> G
  R --> G
  M --> G
  C --> G
  class W,G niuma
  class P,M,C cos
  class L leader
  classDef boss fill:#fde68a,stroke:#b45309,color:#1f2937
  classDef cos fill:#bfdbfe,stroke:#1d4ed8,color:#1f2937
  classDef leader fill:#bbf7d0,stroke:#15803d,color:#1f2937
  classDef niuma fill:#e5e7eb,stroke:#4b5563,color:#1f2937
```

- **需要权限**：请求送到 CoS，CoS 批或不批，Niuma 接着干。不用等 Boss。
- **卡住了**：告诉 Leader 卡在哪里、需要什么。Leader 解决不了再找 CoS。
- **超时、断线、重启**：恢复后接着做，不丢、不重做。实在恢复不了，Leader 马上知道。
- **模型下线了**：CoS 马上知道，换一个继续。

**用到的能力**：各种 Agent 常驻运行〔沿用〕· 显示在忙什么〔沿用〕· CoS 批权限〔改造，现在等 Boss〕· 出错后恢复〔改造〕· 模型不可用时告警〔新增〕· 用 git 提交代码〔改造，现在常常没有身份〕

### ⑩ Handback

Niuma 对照 Brief 逐条交回：做到了没有、在哪里看、哪些没验证。交的东西必须在别的机器上也能打开，比如 PR、链接、截图，不能只是自己机器上的一个文件。

Leader 逐条看：

- **接受**：这个 task 完成。
- **退回**：写明差在哪里，Niuma 接着改。

代码这类需要复核的，由另一位 Niuma 来看，做的人不能自己说通过。

**用到的能力**：Niuma 的消息送到 Leader 并叫醒〔沿用〕· Handback 留在 task 上，能接受和退回〔新增〕

### ⑪ Leader Rollup

CoS 需要知道的事一有更新，Leader 就告诉它，比如可以验收了、卡住了、计划变了。具体什么时候说、说什么，看项目的 Playbook。

> 记账本：断网记账做完了，请验收，PR 和体验地址在这里。同步功能 Niuma 小李在做，明天能给你看。

issue 的 task 都做完后请 CoS 验收：进行中 → **待验收**。几个 issue 可以攒在一起验收。

**用到的能力**：Leader 的消息送到 CoS〔新增，同⑦〕· 引用 issue 和文档〔改造〕

### ⑫ CoS 验收

CoS **照着通过的那份 Frame 逐条对**，亲自打开看，不只听汇报。

- **通过**：issue 完成。合并、发布怎么做，看项目的 Playbook。待验收 → **完成**
- **退回**：写明哪一条没达到。待验收 → **进行中**

Boss 觉得不行，随时可以把完成的 issue 重新打开，写明原因。

**用到的能力**：CoS 通过和退回〔改造，现在走 Boss 的验收卡〕· CoS 打开验收环境、跑检查〔新增〕

### ⑬ 接着做下一个

issue 完成后 CoS 立刻派下一个，按优先级来，不等 Boss。

**Proposal 从这里接回来**：Leader 发现值得做的新东西，写明背景、几个方案和推荐，手上的活不停。CoS 看完：

```mermaid
flowchart LR
  F["Leader 发现一件事"] --> Q{"影响手上的 issue？"}
  Q -->|影响| K["加一个 task 修掉"]
  Q -->|不影响，值得做| P["提 Proposal"]
  P --> D{"CoS 看"}
  D -->|在目标内，值得做| I["变成 issue，排进去"]
  D -->|不做| N["写明原因，留着备查"]
  D -->|超出聊定的目标| B["告诉 Boss，由 Boss 决定"]
  B -->|做| I
  B -->|不做| N
  class F,K,P leader
  class D,I,N cos
  class B boss
  classDef boss fill:#fde68a,stroke:#b45309,color:#1f2937
  classDef cos fill:#bfdbfe,stroke:#1d4ed8,color:#1f2937
  classDef leader fill:#bbf7d0,stroke:#15803d,color:#1f2937
  classDef niuma fill:#e5e7eb,stroke:#4b5563,color:#1f2937
```

- **采纳**：变成一个 issue，排进去
- **不采纳**：写明原因，以后还能查到
- **超出聊定的目标**：CoS 在聊天里告诉 Boss，其他事照常推进

手上正在做的 issue 里发现问题，直接加一个 task 修掉，不用提 Proposal。

- **聊定的都做完了**：CoS 告诉 Boss 做成了什么，建议接下来做什么，然后停下。不为了忙而找活。

**用到的能力**：Proposal〔新增〕· issue 按优先级排列〔新增〕

## 4.4 ⑭ Boss 插手

```mermaid
sequenceDiagram
  actor B as Boss
  participant C as CoS
  participant L as Leader
  Note over B,L: 在 CoS Chat 里说
  B->>C: 同步先别做了
  C->>L: 停下同步，先做报表
  L->>C: 收到
  Note over B,L: 直接在团队房间里说
  B->>L: 按钮放底部（团队看到的是 CoS）
  L->>C: 收到，已经加进 task
  Note over C: 知道这句是 Boss 说的，后面由 CoS 跟
```

| 在哪里 | 怎么插手 | 会发生什么 |
|---|---|---|
| **CoS Chat** | 「同步先别做了」 | CoS 去安排：通知 Leader，调整 issue |
| **团队的房间** | 直接对 Leader 或 Niuma 说 | 团队看到是 CoS 在说，照做。CoS 知道这句是 Boss 说的 |
| **页面上** | 改 issue、Track 或 Playbook | 立刻生效，正在做它的人和 CoS 都收到通知 |

- Boss 说完就可以走，后面的回复都由 CoS 接。
- Boss 和 CoS 说法不一样时，以 Boss 为准，CoS 照着调整。
- 页面上能分清哪句是 Boss 说的、哪句是 CoS 说的。
- CoS 建好东西想让 Boss 看：Boss 正在聊这件事，就直接打开；在看别的，只给一个「去看看」。

**用到的能力**：Boss 能看所有房间〔改造，现在看不到 Leader 和 Niuma 的房间〕· 以 CoS 的名义说话，并记下是 Boss 说的〔新增〕· 改动通知到相关的人〔新增〕

## 4.5 CoS 同时管很多条线

CoS 只有一个，项目有很多个。它像人一样工作：**派出去就办下一件，有回音再接着办，Boss 开口先答 Boss。**

```mermaid
sequenceDiagram
  actor B as Boss
  participant C as CoS
  participant L1 as 记账本 Leader
  participant L2 as 行业跟踪 Leader
  C->>L1: 派 issue
  Note over C: 不等，去办下一件
  C->>L2: 派 issue
  L1->>C: 交 Frame
  C->>C: 开始看记账本的 Frame
  L2->>C: 行业跟踪请验收
  Note over C: 记下来，排在后面
  B->>C: 记账本怎么样了？
  Note over C: 先停下来答 Boss
  C->>B: 刚交了 Frame，我在看
  C->>L1: 接着看完，通过
  C->>L2: 开始验收
```

- **先后顺序**：Boss 说的话 → 卡住别人的事（等看 Frame、等批权限、等验收）→ 其他。
- **每条线走到哪了**，记在 CoS 自己的空间里。重启或换模型后接着办，不用 Boss 再说一遍。
- **很长的东西**可以让帮手先读，由 CoS 自己下判断。
- **两个项目的事不混**：每句话都带着是哪个项目、哪个 issue。

**用到的能力**：Boss 开口时能打断 CoS〔改造〕· 多条消息排队，不丢〔改造〕· CoS 自己的空间〔新增〕· 临时帮手〔新增〕

## 4.6 能力汇总

| 能力 | 用在哪几步 | |
|---|---|---|
| 各种 Agent 常驻运行、多机器接入 | ①④⑨ | 沿用 |
| 消息可靠送达并叫醒 | ⑤⑩ | 沿用 |
| 项目、文档、知识、白板 | ③⑥ | 沿用 |
| 创建 Leader 和 Niuma | ④⑧ | 改造 |
| issue 和 task | ③⑤⑥⑧ | 改造 |
| 房间 | ⑤⑩⑭ | 改造 |
| 权限请求 | ⑨ | 改造 |
| 出错恢复、git 身份 | ⑨ | 改造 |
| skill | ②⑤⑥⑧⑩⑫ | 改造 |
| **CoS**：自己的位置、空间、shell、帮手，收到所有 Leader 的话，能被 Boss 打断 | 几乎每一步 | 新增 |
| **CoS Chat** | ②③④⑬⑭ | 新增 |
| **Track、Playbook** | ③⑤⑥⑪⑫ | 新增 |
| **Frame、Brief、Handback 留在 issue 和 task 上** | ⑥⑦⑧⑩⑫ | 新增 |
| **派活就通知** | ⑤⑧ | 新增 |
| **Proposal** | ⑬ | 新增 |
| 选择模型、模型不可用告警 | ①④⑨ | 新增 |

---

# 后五部分（第一轮确认后写）

5. 东西的定义：项目、Track、issue、task、Frame、Playbook 各有什么内容
6. 页面：PC 和手机
7. 能力要做到什么程度
8. 任务拆解：Track 和 issue
9. 不做什么，有哪些风险
