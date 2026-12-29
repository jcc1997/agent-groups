# Agent Groups restart 设计

2026-12-25 · 设计已过，issue 1（地基）已完成。按模块推进；Boss 只验收完整的结果（7.6）

> 需求和技术设计写在同一份里：先讲为什么做、给谁用，再讲怎么搭、怎么走，最后拆成 issue。
>
> 例子里的「记账本」和「行业跟踪」是编出来的两个项目，前者做软件，后者做研究；小周、小林、小陈是 Leader，阿牛是 Niuma。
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

# 四、设计

先讲整体怎么搭，再讲有哪些 Track、模块和能力，最后把核心流程一步步落到这些模块和工具上。

「现状」都查过代码（2026-12-25，`main` 的 `1bc0694`）。标记：**〔沿用〕** 不动或小改，**〔改造〕** 有底子但要改，**〔新增〕** 现在没有，**〔删除〕** 去掉。

## 4.1 整体架构

```mermaid
flowchart TB
  subgraph FE["页面"]
    PC["PC 页面"]
    MB["手机页面"]
  end
  subgraph HUB["Hub：唯一的真相"]
    API["页面接口"]
    MCP["Agent 工具接口"]
    BIZ["业务模块<br/>项目、issue、task、Playbook、房间、文档"]
    NT["通知与投递"]
    DB[("数据库和文件")]
  end
  subgraph ND["Node：每台机器一个"]
    DR["Runtime 驱动"]
    AG["CoS、Leader、Niuma 的进程"]
  end
  PC --> API
  MB --> API
  API --> BIZ
  MCP --> BIZ
  BIZ --> DB
  BIZ --> NT
  NT -->|实时更新| PC
  NT -->|实时更新| MB
  NT -->|消息和 notice，叫醒 Agent| DR
  DR --> AG
  AG -->|调用工具| MCP
```

| 部分 | 管什么 | 不管什么 |
|---|---|---|
| **Hub** | 保存所有事实，执行业务规则，决定该告诉谁 | 不跑 Agent，不碰项目代码 |
| **Node** | 在自己的机器上启动、停止、恢复 Agent，把消息交给它 | 不保存业务数据，不判断谁该干什么 |
| **Agent** | 思考和干活 | 不直接改 Hub 的数据，只能通过工具改 |
| **页面** | 给 Boss 看和操作 | 不自己算业务状态 |

Hub、Node、Agent 三层现在就是这样分的〔沿用〕。要改的是 Hub 里面的业务模块，以及整个页面。

### 四条设计原则

**1. Boss 和 CoS 走同一套业务动作。** Boss 在页面点「通过」，和 CoS 调用工具「通过」，执行的是同一段代码，只是记录的操作人不同。所以 Boss 能随时插手，CoS 能随时接回去。

**2. 改了数据，就一定有人知道。** 每个业务动作完成时，同时做三件事：记下谁改了什么、通知该知道的 Agent、刷新页面。

```mermaid
flowchart LR
  A["一个业务动作<br/>例如 批准 Handback"] --> B["在一次保存里写好<br/>新状态、改动记录、待发通知"]
  B --> C["叫醒该知道的 Agent"]
  B --> D["刷新页面"]
```

现在是每个功能自己决定发不发，结果派了 task 对方不知道，issue 变了页面不刷新。统一之后，新功能不用再各写一遍，Hub 中途重启也不会漏发。

**3. 一切交接都在房间里说。** 派活、看 Frame、Handback、验收都是对话。大多数只是文字加链接；要对方点头的，带一张请求卡片，批了 Hub 就去改状态。见 4.4。

**4. 能力在 Hub，做法在 Playbook 和 skill。** Hub 不强制先后，比如 CoS 还没看 Frame，Leader 也能派 task，由 skill 要求它先等。**没有它核心流程就走不通的，才做进 Hub；其余先用 skill 约束，实际用下来管不住，再考虑做成功能。** 见 4.14。

## 4.2 Track

Agent Groups 这个项目分 7 条 Track，每条长期负责几个模块。**谁负责模块，谁就负责它的数据、工具、接口，以及 PC 和手机上的页面。**

```mermaid
flowchart TB
  P["Agent Groups"]
  P --> T1["CoS"] --> M1["CoS<br/>CoS Chat"]
  P --> T2["项目管理"] --> M2["项目<br/>issue<br/>task"]
  P --> T3["沟通"] --> M3["房间<br/>通知与投递"]
  P --> T4["文档和知识"] --> M4["文档、知识和白板"]
  P --> T5["Runtime"] --> M5["Agent 管理<br/>Node<br/>Runtime 驱动"]
  P --> T6["方法论"] --> M6["Playbook<br/>skill 和提示词"]
  P --> T7["Infra"] --> M7["页面框架<br/>平台基础"]
```

| Track | 长期负责 | 这一轮要做到 |
|---|---|---|
| **CoS** | CoS 能像人一样管很多条线，Boss 跟它聊得顺 | 取代 Secretary，跑通和 Boss、Leader 的来回 |
| **项目管理** | 事情从提出到完成，每一步都清楚 | 项目、issue、Frame、task 全部可用 |
| **沟通** | 该知道的人一定知道 | 三个角色共用 site、未读和 notice，派活必达，Boss 能插话 |
| **文档和知识** | 项目写下的东西找得到 | 接进新页面，能从 issue 引用 |
| **Runtime** | 各种 Agent 稳定干活 | 模型可选，出错有人知道，能提交代码 |
| **方法论** | 六个词讲得清、用得上 | Playbook 存进 Hub，重写各角色的 skill |
| **Infra** | 大家脚下的地基 | PC 的页面框架，新的数据基线，可信的测试 |

## 4.3 模块

```mermaid
flowchart TB
  CHAT["CoS Chat"] --> ROOM["房间"]
  COS["CoS"] --> ISSUE["issue"]
  COS --> PROJ["项目"]
  ISSUE --> PROJ
  ISSUE --> PB["Playbook"]
  TASK["task"] --> ISSUE
  TASK --> PB
  PB --> PROJ
  ISSUE --> NOTI["通知与投递"]
  TASK --> NOTI
  ROOM --> NOTI
  AGENT["Agent 管理"] --> NODE["Node"]
  NOTI --> NODE
  NODE --> RT["Runtime 驱动"]
  SKILL["skill 和提示词"] --> AGENT
```

箭头的意思是「要用到」。文档、页面框架和平台基础大家都用，没有画。

### CoS Track

| 模块 | 职责 | 主要数据 | 现状和改法 |
|---|---|---|---|
| **CoS** | 唯一的 CoS：它是谁、手上有什么在等它、它自己的空间 | 一个 CoS 角色；一份「等我处理」清单，由 issue 和 task 的状态算出来 | 〔改造〕Secretary 的单例、管理类工具可以留。它的 site 现在跟着 Boss 走，会漏掉别处的消息，改成永远在 CoS Chat |
| **CoS Chat** | Boss 和 CoS 的一个连续对话；CoS 需要时用 `page_router action=current` 查看 Boss 在看哪一页，也能翻页 | 底层就是现有的 Boss 房间，每条消息只在 Boss 侧多记 Boss 当时在看哪个 URL（不随消息送给 Agent） | 〔新增〕界面全新，消息的保存、图片、引用沿用 |

### 项目管理 Track

| 模块 | 职责 | 主要数据 | 现状和改法 |
|---|---|---|---|
| **项目** | 项目是什么、在哪里干活 | 名字、目标、位置（repo，或某台机器上的目录） | 〔改造〕现在只是一条记录，不知道代码在哪 |
| **issue** | 一件事从提出到完成，包括 Frame、验收和 Proposal | issue、它的状态和 Frame | 〔改造〕自现在的需求。旧的验收卡、验收页〔删除〕 |
| **task** | 一份活从派出到接受，包括 Brief 和 Handback | task、它的状态和 Brief | 〔改造〕现在能记录，但派了不通知 |

### 沟通 Track

| 模块 | 职责 | 主要数据 | 现状和改法 |
|---|---|---|---|
| **房间** | 团队说话的地方，只有两种：**Leader 房间**（CoS 和 Leader）、**团队房间**（Leader 和它的 Niuma） | 房间；消息，内容是数组，可以带链接、请求和批准；每个 thread 有谁参与；是谁说的 | 〔改造〕消息从只能一种内容改成内容数组；Boss 现在看不到团队房间，要放开；会议房、验收房〔删除〕 |
| **通知与投递** | site 房间的消息直接送到，其他房间的未读在对方空闲时发 notice，叫醒休眠的 Agent | site、已读位置、投递记录、系统通知 | 〔改造〕site 和投递沿用；CoS 的 site 固定，其他房间的未读加上 notice，见 4.4 |

**链接和请求归房间模块**，它们是消息的一部分。但请求批了之后做什么，归别人：

| | 归谁 |
|---|---|
| 内容数组、链接和请求的格式、怎么批、谁能批、怎么显示 | 沟通：房间 |
| Handback 批了，task 完成 | 项目管理：task |
| Final Rollup 批了，issue 完成；Proposal 批了，建好 issue | 项目管理：issue |
| 请求的正文该写什么 | 方法论：Playbook 和 skill |

房间模块只负责「这个请求批了」，由 issue 和 task 模块登记批了之后做什么。所以它不需要懂 issue 和 task，以后加新的请求也不用改它。链接也一样，标题和状态由指向的那个模块给。

### 文档和知识 Track

| 模块 | 职责 | 主要数据 | 现状和改法 |
|---|---|---|---|
| **文档、知识和白板** | 项目文档、每个 Agent 自己的空间、白板、Agent 搜索（`hub_search` 等） | 文件，改动自动留版本 | 〔沿用〕每个 Agent 已经有自己的空间，CoS 直接用；**白板是项目文档里的一种文件**，`.board.jsonl`，每行一个节点；网页能打开和编辑，Agent 用 `board_read`、`board_edit` 读和改。原来挂在需求下的白板和 `block_*`、`page_*` 工具〔删除〕 |

### Runtime Track

| 模块 | 职责 | 主要数据 | 现状和改法 |
|---|---|---|---|
| **Agent 管理** | 创建、启动、停止、换模型 | Agent 和它的配置 | 〔沿用〕Secretary 现在就能创建 Leader，CoS 接过来用 |
| **Node** | 接入机器，报告有哪些 Runtime 和模型 | 机器、连接状态、能力 | 〔改造〕接入和重连沿用；模型列表用已经写好的 PR #77 |
| **Runtime 驱动** | Claude、Codex、Pi、DSH、OpenCode 各一个，常驻运行 | 会话 | 〔改造〕常驻、续聊沿用；要补上：中途插话、git 身份、记录 CoS 跑过的命令、模型不可用时通知 |

### 方法论 Track

| 模块 | 职责 | 主要数据 | 现状和改法 |
|---|---|---|---|
| **Playbook** | 每个项目六个词的具体写法 | 每个项目一篇文档，六个词各一节，Track 也写在里面 | 〔新增〕现在只有教人写的 skill，没有地方存 |
| **skill 和提示词** | 教每个角色怎么做事 | skill、角色提示词 | 〔改造〕机制沿用，内容重写；现在大部分 skill 改了之后，正在运行的 Agent 收不到，要补上 |

### Infra Track

| 模块 | 职责 | 主要数据 | 现状和改法 |
|---|---|---|---|
| **页面框架** | PC 和手机两套页面的骨架、导航、浮动聊天的外壳、实时更新；每一页、每个位置都有自己的 URL | — | 〔改造〕接口、实时连接、消息排版这些不含界面的代码两边共用；界面重写成两套。现在是一套代码按屏幕宽度切换 |
| **平台基础** | 登录、设置、首次设置、数据库、备份、发布、测试 | 设置、改动记录 | 〔改造〕旧数据不要了，用一份新的数据结构从头开始；碰到旧数据库就停下来提示，绝不自动删 |

### 去掉的

| | 现在有多大 | 去掉后谁接替 |
|---|---|---|
| **Secretary** | 后端约 50 个文件提到它 | CoS |
| **会议** | 后端约 900 行，加 3 套页面 | 在房间里直接说 |
| **验收卡和验收页** | 后端约 2000 行，加 1 个页面 | 房间里的 Final Rollup 请求 |
| **审批卡** | 只有 Leader 能发 | 直接在房间里问 |

这些和现有代码缠得比较紧，不能一删了之，所以**先让新的跑起来，再拆旧的**。

## 4.4 能力

能力就是每个角色手里能用的东西。Agent 用工具，Boss 用页面，背后是同一套动作。

现在所有 Agent 看到的是同一张 70 多个工具的清单，调了才知道没权限。改成**每个角色只看到自己能用的**。

### CoS 的工具

| 做什么 | 工具 | 模块 | |
|---|---|---|---|
| 看全局：哪些在等我、每个项目走到哪 | `work_overview` | CoS | 新增 |
| 在 CoS Chat 里回 Boss | `room_say`，不填房间 | CoS Chat | 沿用 |
| 翻到某一页给 Boss 看，见 4.9 | `page_router` | CoS Chat | 新增 |
| 建项目、改项目 | `project_create` `project_update` | 项目 | 改造，加上位置 |
| 写 Playbook | `playbook_update` | Playbook | 新增 |
| 建 issue、改 issue、交给谁、取消 | `issue_create` `issue_update` | issue | 改造自 `requirement_*` |
| 创建、启停 Agent，换模型 | `agent_create` 等 | Agent 管理 | 沿用 |
| 看有哪些机器和模型 | `node_list` | Node | 新增 |
| 和 Leader 说话、批准 Final Rollup 和 Proposal | `room_read` `room_say` | 房间 | 改造 |
| 写和改白板，读写普通文档 | `board_read` `board_edit` `knowledge_*` | 文档、知识和白板 | 白板改造，文档沿用 |
| 改 skill，包括自己的 | `skill_update` 等 | skill 和提示词 | 沿用 |
| 看代码、跑检查 | 自己的 shell | Runtime 驱动 | 改造，现在默认权限较低 |

### Leader 的工具

| 做什么 | 工具 | 模块 | |
|---|---|---|---|
| 创建、停止 Niuma | `worker_spawn` `worker_stop` | Agent 管理 | 沿用 |
| 建 task、写 Brief、交给谁 | `task_create` `task_update` | task | 改造，加上 Brief |
| 写 Frame | `issue_update`，只能改自己负责的 issue 的 Frame | issue | 改造 |
| 和 CoS 说话，发 Final Rollup 和 Proposal 请求 | `room_say` | 房间 | 改造 |
| 和 Niuma 说话，批准 Handback | `room_say` | 房间 | 改造 |

### Niuma 的工具

| 做什么 | 工具 | 模块 | |
|---|---|---|---|
| 记进展 | `task_note` | task | 沿用 |
| 和 Leader 说话，发 Handback 请求 | `room_say` | 房间 | 改造 |

### 大家都有的

读项目、issue、task、Playbook、文档，搜索（`hub_search`、`kb_search`、`knowledge_search`），写自己的空间。需要新增 `playbook_read`，`notice_list` 要改，其余现在就有。

### Boss 在页面上

| 做什么 | 现在 |
|---|---|
| 和 CoS 聊 | 新增 |
| 看所有项目、issue、task、房间，按条件筛选 | 改造，团队房间现在看不到 |
| 新建和修改项目、issue、Playbook | 新增，现在只能取消和重新打开 |
| 批准 Handback、Final Rollup、Proposal | 新增，平时由 CoS 和 Leader 做 |
| 在任何房间说话 | 改造 |
| 管理机器、Agent、skill、设置 | 沿用，界面重做 |

### 通知：site、未读和 notice

CoS、Leader、Niuma 用**同一套机制**，沿用现有的 site 概念。

| | 是什么 |
|---|---|
| **site** | 你现在在哪个房间。同一时间只在一个房间 |
| **未读** | 每个房间看到哪了，由 Hub 记 |
| **notice** | 你**不在**的房间有未读时，Hub 等你空闲发来的一句概要，没有全文 |

```mermaid
flowchart TB
  M["某个房间来了新消息"] --> S{"这个房间是你的 site？"}
  S -->|是| D["全文直接送到你的会话"]
  S -->|不是| U["变成这个房间的未读"]
  U --> I{"你空闲吗？"}
  I -->|在忙| W["等这一轮结束"] --> I
  I -->|空闲| N["Hub 发 notice<br/>哪几个房间有未读"]
  N --> R["room_read 打开房间看内容<br/>看过就算已读"]
```

#### 三个角色的 site

| 谁 | site | 直接送到 | 靠 notice |
|---|---|---|---|
| **CoS** | **永远在 CoS Chat**，去别的房间说话也不离开 | Boss 说的话 | 所有 Leader 房间 |
| **Leader** | 在 Leader 房间和自己的团队房间之间走动：在哪里说话就到哪里，也可以用 `room_enter` 过去 | 所在房间的消息；Niuma 在团队房间说的话，不管它在不在都送到 | 不在 Leader 房间时，CoS 说的话 |
| **Niuma** | **永远在团队房间** | 自己参与的 thread、@ 它的，和 Leader 发给所有人的 | 没有别的房间 |

- **CoS 不再跟着 Boss 走。** 现在 Secretary 的 site 等于 Boss 正在看的房间，所以 Boss 换个页面，它就收不到原来的消息。固定在 CoS Chat 之后，Boss 随时找得到它，Leader 的消息也不会漏。Boss 在看哪一页，CoS 需要时用 `page_router action=current` 查看（Boss 页面上下文不随消息送达），见 4.9。
- **团队房间**对 CoS 是能看、不提醒，@ 它才有 notice。Boss 在那里说了话，CoS 也会收到 notice，因为后面由它接着跟。
- **Boss 在团队房间说话**，没 @ 人就当作 @ 了 Leader。

#### 团队房间：Leader 和 Niuma 在 thread 里单独聊

团队房间里是**一位 Leader 对好几位 Niuma**，同时在说好几个 task。全挤在主对话里，每位 Niuma 都会收到一堆跟自己无关的话，既费钱又容易做岔。所以 **Leader 和某位 Niuma 要单独讨论，就开一个 thread**，不打扰其他人。

**围绕什么开 thread，Hub 不规定**，由他们自己看情况：

- 最常见的是一个 task 一个 thread：接着派活的那条消息往下聊，提问、卡住、Handback、批准都在里面。
- 一个 task 里有件事要细谈，可以另开一个；几个相关的小 task 也可以在同一个里谈。
- Leader 和 Niuma 都能开，回复任意一条消息就行。thread 和 task 没有绑定关系。

下面是最常见的样子：

```mermaid
flowchart LR
  L["Leader<br/>每个 thread 都收得到"]
  subgraph R["团队房间"]
    A["主对话：@阿牛 做 #31"] --> A1["thread #31<br/>提问、Handback、批准"]
    B["主对话：@阿花 做 #32"] --> B1["thread #32"]
  end
  L --- A
  L --- B
  A1 <--> N1["阿牛"]
  B1 <--> N2["阿花"]
```

| 消息在哪 | 送给谁 |
|---|---|
| **thread 里** | Leader，加上**参与这个 thread 的 Niuma**：开头那条 @ 的、后来在里面被 @ 的、在里面说过话的 |
| **主对话，@ 了人** | 被 @ 的人 |
| **主对话，Leader 没 @ 人** | 所有 Niuma，用来说大家都要知道的事 |
| **主对话，Niuma 没 @ 人** | 只给 Leader |

- **没参与的 Niuma 完全不受影响**：不送达、不叫醒、不算它的未读，`room_read` 默认也不给它。想看可以自己指定那个 thread 去读。
- **中途叫人进来**，比如请另一位 Niuma 复核：在 thread 里 @ 它。它收到这一句和 thread 开头那条消息，之前的来回用 `room_read({ room, thread })` 自己看。
- **一位 Niuma 可以同时在几个 thread 里**。每条消息都写明是哪个 thread，不会混。
- **Boss 没有 site。** 它只是在看页面，走到哪都不影响消息送给谁。

#### notice：Hub 可以推，Agent 也可以拉

notice 只有一种，格式只有一份：

```ts
type Notice = {
  rooms: { room: string; name: string; unread: number; latest: string }[]  // room 是 id，name 是人名，latest 不到 10 个字
  system: string[]                                                        // 不属于任何房间的事
}
```

Agent 看到的样子，和 IM 的会话列表一样：谁、几条、最新一句。

**`latest` 只取文字，不到 10 个字，长了就截断加「…」**；卡片、请求、图片都不算。最新一条没有文字，就留空。它只用来认出是哪件事，内容要打开房间看。

```text
unread - 3
- 小周 (2): Frame 写好了
- 小林 (1): 存储格式定了吗？
- 小陈 (1): 五家看完三家，明天…
system - 1
- Boss 把 #13 的优先级改成了高
```

| | 谁发起 | 什么时候 | 内容 |
|---|---|---|---|
| **推** | Hub 发给 Agent | Agent 空闲，而且有没通知过的 | **完全一样** |
| **拉** | Agent 调用 `notice_list` | 随时，比如办完一件，想看看还有什么 | **完全一样** |

- 两边用同一段代码生成，不会出现推的和拉的对不上。
- **拉过也算通知过**：Agent 自己看过一遍之后，Hub 不会马上又推一次同样的。
- 房间的未读，`room_read` 之后才消失。系统通知只有一句话，看到就算已读。

| 工具 | 说明 | |
|---|---|---|
| `notice_list` | 拉一份当前的 notice | 改造，现在只有系统通知，加上房间未读 |
| `room_read` | 默认给出未读的，看过就算已读；也能往前翻。不改变 site | 改造 |
| `room_say` | 说话，可以带链接和请求，可以 @ 人。CoS 说完 site 不变，Leader 说完就到了那个房间 | 改造 |
| `room_enter` | Leader 换房间，过去后收到那里的未读 | 沿用 |

**先看哪个由 Agent 自己决定**，Hub 只按时间排，等得最久的在前面。

#### 消息：交接就是说话

**所有交接都是在房间里说一句话。** 一条消息的内容是一个数组，多数时候只有文字，需要时放卡片：

```ts
type MsgContent = string | Image | Link | Request | Decision

// 1. 链接卡片：指一下是哪个 issue、task 或文档，页面显示标题和状态，点了就打开
type Link = { type: 'link'; url: string }

// 2. 请求：要对方批，批了 Hub 就去做
type Request = { type: 'request'; kind: 'handback' | 'final_rollup' | 'proposal'; url?: string; body: string }

// 3. 批准：对某个请求说通过或不通过
type Decision = { type: 'decision'; request: string; approve: boolean }  // request 是那条请求消息的 id
```

**卡片只有这三种。** 请求和批准都是消息内容，不是单独的动作：发一条带请求的消息，对方回一条带批准的消息。能用一句话加一个链接说清的，就不用请求。

| 请求 | 谁向谁 | 意思 | 批了之后 Hub 做什么 |
|---|---|---|---|
| **Handback** | Niuma → Leader | 这个 task 做完了，请确认 | task 变成完成 |
| **Final Rollup** | Leader → CoS | 这个 issue 做完了，请验收 | issue 变成完成 |
| **Proposal** | Leader → CoS | 建议新增一个 issue | 自动建好这个 issue |

- **怎么批**：说一句话，内容里放上批准：`room_say({ content: [{ type: 'decision', request: 'msg_31', approve: true }, '可以了'] })`。不填 `reply_to` 时，只批一个就自动进那个请求所在的 thread；一次批几个，就发在主对话，每张请求卡片各自显示结果。
- **不通过必须写原因**，只有批准没有文字，会被退回来。
- **Hub 看到批准就去做**：检查能不能批，把 task、issue 改好，和这条消息一起存下。一次批几个时，有一个不能批，整条都不发出去，并说明是哪个、为什么。
- **不通过时**，issue 和 task 的状态不变，对方看到原因，改好再发一次请求。
- **Boss 也能批**：直接点卡片上的按钮，等于以 CoS 的名义发了一条带批准的消息。
- **内容是数组，所以可以放在一起说**：CoS 一条消息批两个请求，或者批完接着派下一个 issue。
- **取消或归档会自动作废**：issue 取消了或归档了，指向它的 Final Rollup 和它下面 task 的 Handback 变成「不用批了」；task 取消了，指向它的 Handback 变成「不用批了」；Proposal 不受影响，已经批过/拒过的不变。

**其他交接都只是文字加链接**：

| 要说的事 | 怎么说 |
|---|---|
| CoS 派 issue | 「小周，先做这个，同步要靠它」+ issue 卡片 |
| Leader 写好 Frame | 「Frame 写好了，你看第 2 条」+ issue 卡片 |
| CoS 看完 Frame | 「清楚了，动手吧」，或者「第 2 条没法检查，改一下」 |
| Leader 派 task | 「@阿牛 做这个」+ task 卡片 |
| Niuma 卡住 | 「卡在这里，需要……」 |

**内容写在哪**：**Frame 是 issue 上的一个字段，Brief 是 task 上的一个字段**，都是一段 Markdown，格式按项目的 Playbook。消息里只放链接，不抄一遍。

#### 不属于任何房间的事

走现有的跨房间 `notices`，放在 notice 的「系统通知」里：

| 系统通知 | 发给谁 |
|---|---|
| Boss 在页面上改了东西 | CoS，以及正在做这件事的 Leader |
| Niuma 出错、模型不能用 | 它的 Leader，同时告诉 CoS |
| Leader 出错、模型不能用 | CoS |
| CoS 自己出错 | 页面顶部告诉 Boss |

#### 忙的时候能不能打断

平时都等这一轮结束。只有两种情况马上插进去，而且带上原文：

1. **Boss 在 CoS Chat 说话。**
2. **CoS 对 Leader、或 Leader 对 Niuma 说话时带了 `interrupt`**，比如「停下」「方向变了」。对方的 site 同时被拉到这个房间，也就是现有的「强制召回」。

#### 不会死循环

要防的有三种，现有代码已经解决前两种，新加的未读 notice 要按同样的办法处理：

| 怎么会循环 | 怎么防 | |
|---|---|---|
| Agent 一轮结束没说话 → Hub 提醒 → 又没说话 → 再提醒 | 每一轮要么说话，要么调用 `no_reply`。两样都没有才提醒，**连着只提醒一次**，而且十分钟内不重复 | 〔沿用〕 |
| 同一条通知反复送 | 送过就记下，不再送 | 〔沿用〕 |
| **空闲 → 发未读 notice → Agent 看了没读 → 又空闲 → 又发** | Hub 记下每个房间**通知到第几条**。只有出现比它更新的消息才会再发，光是「还有未读」不发 | 〔新增〕 |

- **通知到第几条**和**读到第几条**是两回事：没读也算通知过了。没读的用 `notice_list` 一直看得到，有新消息时也会一起提。
- 自己说的话不算自己的未读。
- **两个 Agent 互相客气**，「收到」「好的」来回不停：靠 skill 管，没有新内容就用 `no_reply`。这条在试跑时要专门看。

#### 现有代码怎么复用

| 现在有的 | 怎么用 |
|---|---|
| site、`room_enter`、强制召回 | 〔沿用〕 |
| site 房间的消息直接送达、去重、断线补发 | 〔沿用〕 |
| Niuma 在团队房间说话，Leader 不在也送到 | 〔沿用〕thread 里说的也一样 |
| 团队房间的消息送给谁 | 〔改造〕加上「谁参与了这个 thread」，没参与的 Niuma 收不到 |
| Boss 房间，全 Hub 只有一个 | 〔沿用〕就是 CoS Chat 的存储，界面换成浮动聊天 |
| Secretary 的 site 跟着 Boss | 〔改造〕固定成 CoS Chat，这是最关键的一处 |
| 不在 site 的消息只留着、不提醒 | 〔改造〕空闲时发 notice |
| `cursors`：每人每房间的已读位置 | 〔改造〕现在 `room_read` 不让它往前走，改成看过就算已读 |
| `notices`、`notice_list` | 〔改造〕加上房间未读，推和拉用同一份 |
| `notice_read` | 〔删除〕系统通知只有一句话，看到就算已读 |
| `room_say` 的 @ | 〔改造〕现在只有 Boss 和 Secretary 的 @ 有作用；改成谁 @ 都有用，团队房间按 thread 送，见上面 |
| `no_reply`，以及一轮结束没说话时只提醒一次 | 〔沿用〕防死循环，见上面 |

## 4.5 核心流程总览

```mermaid
flowchart TB
  S1["① 首次设置"] --> S2["② 聊需求"] --> S3["③ 写 Playbook、建 issue"] --> S4{"④ Boss 说开工？"}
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

⑭ Boss 插手可以发生在任何一步，见 4.8。

**issue 的状态很简单**，task 也一样：

| 状态 | 意思 |
|---|---|
| **待处理** | 建好了，还没开始 |
| **进行中** | 有人在做 |
| **完成** | 请求被批准 |
| **取消** | 不做了 |

走到哪一步，看对话和请求就知道，不用给每一步都设一个状态。完成和取消的可以归档，归档后默认不显示。

**流程靠消息转**：每一步的结果都由「通知与投递」直接送到下一个人手上，并叫醒对方。没有人需要定时去看。

## 4.6 开始：从打开 Hub 到开工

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
    C->>H: ③ 更新项目、Playbook、issue
    H-->>B: 当场看到，可以直接改
  end
  C->>B: ④ 复述一遍，可以开工吗？
  B->>C: 开工
  C->>L: 创建 Leader，派第一个 issue
  Note over B: 可以离开了
```

### ① 首次设置

**做成什么**：两步就能开始聊。现在的首次设置有 8 步。

| 谁 | 做什么 | 模块 | 结果 |
|---|---|---|---|
| Hub | 自动接入自己所在的机器，查出有哪些 Runtime 和模型 | Node | 页面显示「这台 Mac：Claude Code 可用，3 个模型」 |
| Boss | 想用别的机器：复制一条命令过去运行 | Node | 新机器出现在列表里 |
| Boss | 选机器、Runtime 和模型，创建 CoS | CoS、Agent 管理 | CoS 启动，聊天展开 |
| CoS | 先开口，了解想做什么（首次开聊和已有项目流程在 `chat-requirements` / `kickoff-project` skill：先自己看，直接提 Track 分法和 Playbook 初稿） | CoS Chat | Boss 收到第一句话 |

- **没有可用的 Runtime**：说明缺什么、怎么装，装好点「重新检测」，不用重来。
- **CoS 起不来**：留在这一步，写明原因，可以换模型或机器再试。
- **中途关掉**：下次从没做完的那一步继续。

### ② 聊需求

**做成什么**：Boss 和 CoS 对要做的事理解一致。

> Boss：我想让记账本断网也能用。
> CoS：断网时是只能看，还是也要能记？我建议也要能记，因为记账多半发生在外面。

**这一步没有固定流程，怎么聊由 CoS 的「聊需求」skill 教。** Hub 只提供下面这些能力，CoS 看情况用：

| 能力 | 用什么 | 模块 |
|---|---|---|
| 随时说话，CoS 在忙也会先看到 | CoS Chat | CoS Chat、通知与投递 |
| 查现有代码和资料 | shell、`kb_search` | Runtime 驱动、文档 |
| 写和改白板，Boss 实时看到 | `board_edit` | 文档 |
| 把 Boss 带到某一页、某个节点 | `page_router` | CoS Chat、页面框架 |
| 指着白板上的一处提意见，或者直接改 | 「引用到聊天」、网页编辑 | 文档页、CoS Chat |

**「聊需求」skill 的初版这样写**，CoS 和 Boss 都可以改：

- 能查到的先自己查，不问 Boss。一轮只问几个当下能答的，每个带上建议，问到没有含糊的地方为止。
- 几句话能说清的小事，直接聊完就行，不用写白板。
- 内容多、要来回改的，在项目里写一份白板初稿，把已经知道的、还没定的都列上，打开给 Boss 看，然后边聊边改。没有项目就先建一个，只起个名字。
- 白板写当前结论，聊天里只说改了哪里、要 Boss 定什么，不贴长篇内容。
- 聊到哪一段，就把页面带到哪一段。

以后有新目标，也用同一个 skill 聊，不影响正在做的事。白板的格式和页面见 6.2。

### ③ 写 Playbook、建 issue

**做成什么**：聊定的东西，变成 Playbook 和 issue。

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| CoS | `project_create`；聊的时候已经建了，就用 `project_update` 补全 | 项目 | 有名字、目标和位置（repo 或某台机器的目录） |
| CoS | `playbook_update` | Playbook | 一篇写好，六个词各一节。Track 那一节写明分哪几条、各负责什么 |
| CoS | `issue_create` | issue | 首批 issue，状态**待处理** |
| CoS | `page_router` 翻到刚建好的内容 | CoS Chat、页面框架 | Boss 边聊边看到它成形，规则见 4.9 |
| Boss | 直接在页面上改 | 同上各模块 | 马上生效，CoS 收到「Boss 改了什么」 |

- **issue 写什么**：背景、想要的结果、属于哪条 Track（照 Playbook 填的标签）、优先级。不写怎么做，那是 Leader 的事。
- **Track 和 Frame 两节必须和 Boss 聊清**，其余由 CoS 拟好给 Boss 看。Boss 不想聊就先用通用写法，以后再改。
- **已有的项目**：CoS 先读现有内容，提出 Track 分法。

### ④ 开工

**做成什么**：Boss 点头，之后不用再盯。

> 我理解你要的是：记账本断网也能记，联网后自动同步，不重复。先做断网记账，再做同步。报表这次不动。我会请一位 Leader，放在你的 Mac 上，用 Opus。可以开工吗？

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| CoS | `room_say` 复述一遍 | CoS Chat | Boss 说「开工」 |
| CoS | `node_list` 看哪台机器、哪个模型能用 | Node | 不靠猜 |
| CoS | `agent_create` | Agent 管理 → Node → Runtime 驱动 | Leader 启动，Leader 房间和团队房间一起建好 |

这是流程里唯一要 Boss 点头的地方。「开工前不派活」由 CoS 的 skill 保证，Hub 不拦。

- **目录或 repo 还没有**：第一个 issue 就是把它准备好，由 Leader 去做。
- **机器离线、模型不能用**：创建时就报出原因，CoS 换一个。
- **Leader 不够用**：CoS 自己加，事后告诉 Boss。

## 4.7 一圈：一个 issue 从派出到完成

```mermaid
sequenceDiagram
  participant C as CoS
  participant R1 as Leader 房间
  participant L as Leader
  participant R2 as 团队房间
  participant N as Niuma
  C->>R1: ⑤ 先做这个 ＋ issue 卡片
  R1-->>L: 送达
  L->>R1: ⑥ Frame 写好了 ＋ issue 卡片
  R1-->>C: notice
  C->>R1: ⑦ 清楚了，动手吧
  R1-->>L: 送达
  L->>R2: ⑧ @阿牛 做这个 ＋ task 卡片
  R2-->>N: 只送给阿牛
  Note over N: ⑨ working
  N->>R2: ⑩ 在 thread 里［请求：Handback］
  R2-->>L: 送达
  L->>R2: 在 thread 里［批准：通过］，task 完成
  L->>R1: ⑪ ［请求：Final Rollup］
  R1-->>C: notice
  C->>R1: ⑫［批准：通过］，issue 完成。⑬ 接着做这个 ＋ issue 卡片
```

实线都是 `room_say`，虚线是 Hub 按 site、未读和 notice 送过去，见 4.4。下面写「叫醒」都是这个意思。

### ⑤ CoS 派 issue

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| CoS | `issue_update`：定下 Leader，状态改成进行中 | issue | issue 有人负责了 |
| CoS | 在 Leader 房间 `room_say`：为什么现在做 + issue 卡片 | 房间 | 叫醒 Leader |
| Leader | `issue_read` | issue | 一次看全，不用到处找 |

`issue_read` 给 Leader 的内容：issue 的背景和想要的结果、项目的目标和位置、整份 Playbook。

- **Leader 正忙**：手上这一轮结束就收到。
- **Leader 离线**：消息留在房间里，上线就有 notice。CoS 看得到它没读，可以改派。

### ⑥ Leader Frame

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| Leader | shell、`kb_search` 看真实的代码或资料 | Runtime 驱动、文档 | 先了解清楚再写 |
| Leader | 不清楚就在房间里问 | 房间 | CoS 能答就答，答不了问 Boss |
| Leader | `issue_update`：写 Frame | issue | Frame 写在 issue 上 |
| Leader | `room_say`：Frame 写好了 + issue 卡片 | 房间 | 叫醒 CoS |

**Frame 是一段 Markdown**，格式按 Playbook。不管什么项目，都要让人看清三件事：

| | 例子 |
|---|---|
| **怎样算完成**：每条都能答「是」或「否」，并说明用什么证明 | 飞行模式下记三笔，重启后三笔都在。用录屏证明 |
| **动哪里，不动哪里** | 动记账页和本地存储，不动报表 |
| **打算拆成哪些 task** | 先做本地存储，再做断网提示 |

- **比想的大**：Leader 建议拆成几个 issue，CoS 来建。

### ⑦ CoS 看 Frame

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| CoS | `issue_read`，需要时用 shell 看代码 | issue、Runtime 驱动 | 判断：是不是 Boss 要的结果、能不能直接检查、Niuma 会不会要猜 |
| CoS | `room_say`：清楚了，动手吧；或者哪一条不清楚、为什么 | 房间 | 叫醒 Leader，接着做或者改 |

**这一步就是对话**，没有单独的状态，也不用走请求。「CoS 看清楚了再动手」由 skill 要求。

- **做到一半发现 Frame 错了**：Leader 改好，在房间里说改了什么、为什么，CoS 再看一次。

### ⑧ Leader Brief

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| Leader | `worker_spawn` | Agent 管理 | 有合适的 Niuma |
| Leader | `task_create`：标题、Brief、交给谁，状态进行中 | task | Brief 写在 task 上 |
| Leader | 在团队房间主对话 `room_say`：@ 那位 Niuma + task 卡片 | 房间 | 只叫醒这位 Niuma，后面的讨论接着这条开 thread |

**Brief 也是一段 Markdown**：要什么结果、只改哪里、不能动什么、要通过什么检查、交回什么。Niuma 用 `task_read` 打开，附上整份 Playbook。

互不影响的 task 可以同时派给几位 Niuma。

### ⑨ Niuma working

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| Niuma | 自己机器上的工具 | Runtime 驱动 | 干活。提交代码时带着自己的名字 |
| Niuma | 在 thread 里 `room_say`：卡在哪里、需要什么 | 房间 | 叫醒 Leader，别的 Niuma 收不到 |
| Hub | 持续显示它在忙什么 | Node、页面框架 | Boss、CoS、Leader 都看得到 |

**在哪里干活**：每个 Agent 有自己的工作目录〔沿用〕。项目是 repo，就各自拉一份，互不干扰；项目是某台机器上的目录，Leader 和 Niuma 就要建在那台机器上。

**干不下去时，每条路都有人接，不会停在那里等 Boss**：

```mermaid
flowchart LR
  W["Niuma 干不下去"] --> Q{"为什么"}
  Q -->|卡住了、要拿主意| L["Leader 处理"]
  Q -->|超时、断线| R["Hub 自动恢复"]
  Q -->|模型不能用| M["Leader 或 CoS 换一个模型"]
  L -->|解决不了| C["CoS 处理"]
  R -->|恢复不了| L
  L --> G["接着干"]
  C --> G
  R --> G
  M --> G
```

- **必须先问的事**：Leader 和 Niuma 默认可以直接干活，不会弹出来等人批〔沿用〕。合并、发布、花钱这类要先问的，写在 Playbook 里，由 skill 要求先问再做：Niuma 问 Leader，Leader 问 CoS。
- **超时、断线、重启**：接着原来的会话做，消息不丢。
- **不能悄悄停下**：由 skill 要求，每一轮结束前，要么发 Handback，要么说卡住，要么说清在等谁。

### ⑩ Handback

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| Niuma | 在 thread 里 `room_say`，带 **Handback 请求**：对照 Brief 写做到没有、在哪里看、哪些没验证 | 房间 | 叫醒 Leader |
| Leader | 亲自打开看；代码这类在 thread 里 @ 另一位 Niuma 复核 | Runtime 驱动 | 做的人不能自己说通过 |
| Leader | 发批准：通过 | 房间 → task | task 完成 |
| Leader | 发批准：不通过，写明差在哪 | 房间 | task 还是进行中，Niuma 接着改，改好再发一次 |

交的东西要在别的机器上也能打开，比如 PR、链接、上传到 Hub 的截图和文档。

### ⑪ Leader Rollup

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| Leader | `room_say`：有什么更新，需要时带链接 | 房间 | CoS 有一条未读，不急就晚点看 |
| Leader | 全做完了，带 **Final Rollup 请求**：对照 Frame，每条的结果和证据 | 房间 | 叫醒 CoS |

> 记账本：断网记账做完了，请验收，PR 和体验地址在这里。同步功能 Niuma 小李在做，明天能给你看。

平常的 Rollup 只是说话，**只有最后请验收的那次才是请求**。几个 issue 可以放在一起请。什么时候说、说什么，看 Playbook 的 Rollup 那一节。

### ⑫ CoS 验收

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| CoS | `issue_read` | issue | 拿着 Frame，对照 Final Rollup 逐条看 |
| CoS | shell 跑检查、打开体验地址 | Runtime 驱动 | 亲自确认，不只听汇报 |
| CoS | 发批准：通过 | 房间 → issue | issue 完成。合并、发布按 Playbook 做 |
| CoS | 发批准：不通过，写明哪条没达到 | 房间 | issue 还是进行中，Leader 接着做 |

- **CoS 自己打不开**，比如要在真手机上看：让 Leader 补录屏，或者请 Boss 看一眼，同时继续办别的。
- **Boss 觉得不行**：在页面上把 issue 改回进行中，说明原因。

### ⑬ 接着做下一个

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| CoS | `work_overview` | CoS | 看到还有哪些 issue、谁有空 |
| CoS | 按优先级派下一个 | issue、房间 | 回到 ⑤ |
| Leader | 随时可以发 **Proposal 请求**：背景、几个方案、推荐 | 房间 | CoS 收到，Leader 手上的活不停 |
| CoS | 发批准：通过 | 房间 → issue | 自动建好 issue，状态待处理 |
| CoS | 发批准：不通过，写明原因 | 房间 | 留在对话里能查 |

```mermaid
flowchart LR
  F["Leader 发现一件事"] --> Q{"影响手上的 issue？"}
  Q -->|影响| K["加一个 task 修掉"]
  Q -->|不影响，值得做| P["发 Proposal 请求"]
  P --> D{"CoS 看"}
  D -->|通过| I["自动建好 issue"]
  D -->|不通过| N["说明原因"]
  D -->|超出聊定的目标| B["先问 Boss"]
  B --> D
```

- **聊定的都做完了**：CoS 告诉 Boss 做成了什么、建议接下来做什么，然后停下。

## 4.8 ⑭ Boss 插手

Boss 有三个地方可以插手，后面都由 CoS 接着办。

```mermaid
sequenceDiagram
  actor B as Boss
  participant H as Hub
  participant C as CoS
  participant L as Leader
  Note over B,L: 在 CoS Chat 说
  B->>H: 同步先别做了
  H-->>C: 直接插进正在进行的这一轮
  C->>L: 停下同步，先做报表
  Note over B,L: 在团队的房间里说
  B->>H: 按钮放底部
  H-->>L: 看到的是 CoS 在说
  H-->>C: 告诉 CoS，这句是 Boss 说的
  Note over B,L: 在页面上改
  B->>H: 把 issue 的优先级调高
  H-->>C: Boss 改了什么
  H-->>L: 你手上的 issue 改了
```

| 在哪里 | 模块 | 怎么做到 |
|---|---|---|
| **CoS Chat** | CoS Chat、通知与投递 | 最高优先，CoS 干到一半也会先看到 |
| **团队的房间** | 房间 | 消息以 CoS 的名义发出，另外记下是 Boss 说的。页面和 CoS 看得到这个标记，Leader 和 Niuma 看不到 |
| **页面** | issue、项目、Playbook | 和 CoS 走同一套动作，操作人记成 Boss |

- Boss 和 CoS 说法不一样时，以 Boss 为准，CoS 照着调整。
- Leader 回复时直接回给 CoS，Boss 不用等在那里。

**Boss 和 CoS 是两个身份，对团队来说只有一个。**

| 从哪看 | 几个身份 | 怎么体现 |
|---|---|---|
| **Boss 和 CoS 之间** | 两个 | 在 CoS Chat 里一人一句 |
| **团队看过来** | 一个，都是 CoS | Leader 和 Niuma 不用分辨是谁说的 |
| **Hub 的记录** | 两个 | 每个动作都记下是谁做的，CoS 才知道哪句是 Boss 定的，不会又改回去 |

- Boss 不是任何 Leader 房间或团队房间的成员，说话时用的是 CoS 的位置。
- **Boss 看过不等于 CoS 看过。** Boss 打开一个房间，CoS 的未读不变，照样收到 notice。

## 4.9 CoS 怎么操作页面

Boss 和 CoS 看的是同一个页面。像两个人坐在同一块屏幕前：**CoS 需要时能看到 Boss 在看什么，能改里面的内容，也能翻到某一页给 Boss 看。**

Boss 页面上下文不会随消息送到 CoS 或任何 Agent，只保留在 Boss 侧「当时在看」的记录里；CoS 需要知道 Boss 当前页时，先调用 `page_router` 的 `action=current` 确认，再按需 `push`/`replace`；页面跨项目时先确认/解析项目或 issue 再行动。

```mermaid
sequenceDiagram
  actor B as Boss
  participant P as 页面
  participant H as Hub
  participant C as CoS
  Note over B,P: Boss 正在看「断网记账」这个 issue
  B->>P: 这个先做，再给它加一条，联网后不能重复
  P->>H: 这句话（页面上下文只记 Boss 侧）
  H-->>C: 叫醒，送 Boss 原文（不带页面上下文）
  C->>H: page_router current，确认 Boss 在看断网记账
  C->>H: issue_update 改优先级和想要的结果
  H-->>P: 刷新，Boss 当场看到变化
  C->>H: page_router 打开同步那个 issue
  H-->>P: 翻到那一页
  C->>H: room_say 改好了，同步那边也要跟着调，你看一下
  H-->>P: 显示在聊天里
```

| 要做到 | 怎么做 | 模块 |
|---|---|---|
| **知道 Boss 在看什么** | Boss 页面上下文不会随消息送到 CoS；CoS 需要时先调 `page_router action=current` 查看 Boss 当前 URL，再解析对应的项目或 issue（跨项目先确认/解析项目或 issue 再行动）。Boss 说「这个先做」，CoS 先确认当前页再动手；页面记录里的「当时在看」只留在 Boss 侧 | CoS Chat、页面框架 |
| **改页面上的内容** | CoS 用工具改数据，页面自动刷新。能改项目、Playbook、issue，和 Boss 自己在页面上改是同一套动作 | 各业务模块、通知与投递 |
| **翻到某一页** | `page_router`（`push`/`replace`），能打开项目、issue、Frame、task、Playbook 的某一节、房间里的某条消息、文档，或者筛选好的 issue 列表，比如「记账本里卡住的」 | CoS Chat、页面框架 |

**CoS 不模拟点击和打字。** 它改的是数据，不是按钮，所以 PC 和手机都一样能用，页面改版也不影响它。

**CoS 调用后，Boss 当前的页面直接就过去了，不用点任何东西。**

- **什么时候该翻**由 skill 教：正在和 Boss 聊这件事，或者刚按 Boss 说的改好了，就翻过去给他看；Boss 没在聊的时候不翻。
- **只有一种情况页面会拦下来**：Boss 有正在编辑、还没保存的内容。CoS 会收到「没翻成」，在聊天里说一声就行。
- **PC**：聊天窗浮着不动，后面的页面换过去。**手机**：聊天收成半屏，露出上面的页面。
- **同时开着几个窗口**：只动 Boss 最后说话的那一个。
- 想回到刚才的页面，用浏览器的后退。

### 用 URL 定位

**页面上每个值得看的地方都有自己的 URL**，CoS 翻页就是打开一个 URL。

| URL 的部分 | 表示什么 | 例子 |
|---|---|---|
| **路径** | 哪一页、哪个东西 | `/projects/{项目}/issues/{issue}` |
| **`?` 后面** | 怎么筛选 | `/projects/{项目}/issues?status=blocked` |
| **`#` 后面** | 这一页的哪个位置 | `/projects/{项目}/playbook#frame`、`…/issues/{issue}#task-{task}` |

比如 CoS 换了 Leader 的模型，就打开 `/agents/{Leader}#model`，页面直接滚到模型那一项。房间里的某条消息是 `/rooms/{房间}#msg-{消息}`。

有了 URL，其他几件事都不用另做：

- **Boss 在看什么**：就是当前的 URL；页面说话时一起带上，只记在 Boss 侧，不随消息送给 Agent；CoS 需要时用 `page_router action=current` 读取。
- **CoS 不用自己拼 URL**：每个工具返回结果时都带上对应的 URL，直接交给 `page_router`。
- **PC 和手机用同一套 URL**，各自决定怎么显示。同一个链接在哪边打开都对，也能存成书签、发给自己。
- **刷新不丢位置**：看哪一页、怎么筛选、在哪个标签，都在 URL 里。
- **打开的东西已经不在了**：显示「已经删除或归档」，给出上一层的链接，不留白页。

### 为什么不用浏览器 MCP

浏览器 MCP（Playwright、Chrome DevTools 这类）是让 Agent 操作一个浏览器：看页面结构，再点击、输入。它用在这里不合适：

| | 浏览器 MCP | `page_router` |
|---|---|---|
| 动的是哪个浏览器 | 默认是它自己新开的，Boss 看不到。要动 Boss 正在用的那个，得在 Boss 的电脑上装扩展或打开调试端口 | 就是 Boss 正开着的那个页面 |
| CoS 和 Boss 不在一台机器上 | 还要另外打通到 Boss 电脑的连接 | 走页面和 Hub 已有的连接 |
| 手机 | 基本做不到 | 一样能用 |
| 权限 | 接上 Boss 的浏览器，就能碰到里面其他已登录的网站 | 只能翻 Hub 自己的页面 |
| 每次的成本 | 先读页面结构再点，要好几步，页面改版就可能失灵 | 一次调用 |

浏览器 MCP 适合操作**别人的**网站。Hub 的页面是我们自己的，让页面自己接收命令就行。Niuma 测试网页时照样可以用浏览器 MCP，和这里无关。

### 技术实现：CoS 直接操作 Vue Router

CoS 有一个工具 `page_router`，调用它就等于在 Boss 当前的页面里执行 `router.push()`。

| 参数 | 说明 |
|---|---|
| `action` | `push` 打开新位置，后退能回来；`replace` 原地换，适合调整筛选；`current` 只读问 Boss 现在在哪（页面上下文不随消息送达，先 current 确认再按需 push/replace） |
| `to` | Hub 里的 URL，比如 `/agents/xiaozhou#model`。各工具的返回结果里都带着，不用自己拼 |
| 返回 | 结果加上 Boss 现在的 URL，各种结果见下面的表 |

CoS 拿到的是真实结果，不会以为翻成功了。

### 从 CoS 到浏览器：MCP 进，SSE 出，POST 回

三段都用现有的连接，不新开端口，也不加 WebSocket：

| 段 | 用什么 | 现状 |
|---|---|---|
| **CoS → Hub** | MCP 工具调用，`POST /mcp`，用 Agent 令牌认出是谁 | 已有。工具是同步的，处理函数没返回，CoS 就一直等着 |
| **Hub → 页面** | SSE，页面一直连着的 `GET /api/v1/events` | 已有，但现在只会发给所有窗口，要加「只发给一个窗口」 |
| **页面 → Hub** | `POST /api/v1/ui/commands/{commandId}/result`，用 Boss 令牌 | 新增。SSE 只能单向，结果要另发一个请求送回 |

```mermaid
sequenceDiagram
  participant C as CoS（在 Node 上）
  participant M as Hub：MCP 入口
  participant V as Hub：窗口登记表
  participant P as Boss 的页面
  P->>V: GET /api/v1/events?viewId=v1（一直连着）
  P->>V: 在 CoS Chat 说话，带 viewId=v1
  Note over V: 记下最后说话的窗口是 v1；页面上下文只记 Boss 侧，不送给 Agent
  C->>M: POST /mcp page_router push /agents/xiaozhou#model
  M->>M: 查是不是 CoS、URL 是不是 Hub 自己的
  M->>V: 发给 v1，等结果，最多 10 秒
  V-->>P: SSE ui.navigate（commandId=c1）
  P->>P: router.push，等内容加载，滚到 #model
  P->>V: POST /ui/commands/c1/result ok
  V-->>M: 叫醒正在等的调用
  M-->>C: 工具返回 ok 和现在的 URL
```

**1. 窗口登记**

页面启动时生成 `viewId`，只放在内存里，不用 `sessionStorage`，因为复制标签页会把它一起复制，两个窗口就分不清了。连接 SSE、在 CoS Chat 说话时都带上（只用于窗口登记和 Boss 侧「当时在看」记录，不随消息送给 Agent）。Hub 在内存里记两样东西：每个 `viewId` 对应哪条 SSE 连接，以及 Boss 最后在哪个窗口说的话。

- 断线重连用同一个 `viewId`，新连接顶替旧的。旧连接收尾时先确认登记的还是自己，免得把新连接删了。
- Boss 刷新页面，或者 Hub 重启后，「最后说话的窗口」就找不到了。这时如果只开着一个窗口，就用它；开着几个，就返回 `no_window`，不猜。

**2. SSE 里发的命令**

```text
event: message
data: {"type":"ui.navigate","data":{"commandId":"c1","action":"push","to":"/agents/xiaozhou#model"}}
```

它不走现有的事件总线，直接写进那个窗口的连接。总线会编号、发给所有人、断线后补发，这三样翻页都不要。**这条消息不带 `id`**，页面的补发位置就不会变，其他消息照常补发。

**3. Hub 怎么等**（示意）

```go
func (v *Views) Navigate(ctx context.Context, cmd Command) Result {
	view, ok := v.target() // 最后说话的窗口；没有就看是不是只开着一个
	if !ok {
		return Result{Status: "no_window"}
	}
	done := v.expect(cmd.ID, view.ID) // 登记：谁在等这条命令
	defer v.forget(cmd.ID)

	select {
	case view.commands <- cmd: // handleEvents 多监听这一个 channel，收到就写进 SSE
	default:
		return Result{Status: "no_window"} // 连接堵住了，当作断线，不排队
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second) // 比 MCP 工具的 30 秒短
	defer cancel()
	select {
	case r := <-done:
		return r
	case <-view.closed:
		return Result{Status: "no_response"} // 命令已发出，不知道翻没翻
	case <-ctx.Done():
		return Result{Status: "no_response"}
	}
}
```

等待时不能占着数据库事务或全局锁。这些都不存数据库，Hub 重启就作废。

**4. 送回结果**

页面 `POST` `{viewId, status, url}`。Hub 核对这条命令还在等、而且就是发给这个窗口的，才接受；超时后才到的、重复的，一律忽略。CoS 一次发来几条，页面按顺序一条条执行。

**5. 限制**

- 只有 CoS 能调用，由 Hub 在工具里检查角色，不靠 skill。
- `to` 必须是 Hub 自己的路径：以一个 `/` 开头，不能是 `//` 或带域名的地址。Hub 查一次，页面再查一次。

为什么用 SSE 而不是 WebSocket：页面已经有一条 SSE，断线重连和登录都做好了；翻页的命令很少，回传用普通请求就够。

### 页面怎么执行

**怎样算翻到了**：不是 `router.push()` 执行完，而是内容加载出来、要看的位置也找到了。

| 结果 | 什么情况 | CoS 怎么办 |
|---|---|---|
| `ok` | 内容出来了，`#` 的位置也滚到了 | 接着聊 |
| `anchor_missing` | 页面到了，但没找到 `#` 那个位置 | 告诉 Boss 在这一页的哪里 |
| `not_found` | 没有这一页，或者那个东西已经不在了 | 核对 URL |
| `unsaved` | Boss 有没保存的内容，页面没动 | 在聊天里说一声，附上链接 |
| `no_window` | 没有窗口开着，或者开着几个但分不清是哪个 | 附上链接，不重试 |
| `no_response` | 10 秒没等到结果，或者中途断线，可能翻了也可能没翻 | 不说「已经翻好了」，附上链接 |

**页面收到之后**（示意）：

```ts
async function onNavigate(cmd: NavigateCommand) {
  if (cmd.action === 'current') return report(cmd, 'ok')
  if (router.resolve(cmd.to).name === 'not-found') return report(cmd, 'not_found')
  if (unsaved.any) return report(cmd, 'unsaved') // 翻页之前就查，不会弹出「要放弃修改吗」

  await router[cmd.action](cmd.to) // push 或 replace
  if ((await page.settled()) === 'missing') return report(cmd, 'not_found')
  return report(cmd, (await scrollToHash()) ? 'ok' : 'anchor_missing')
}
```

- `page.settled()`：每个页面加载完自己的数据后说一声「好了」或「没有这个东西」，写成一个共用的函数。
- `unsaved`：所有能编辑的地方都登记到同一处，不再各写各的拦截。
- `scrollToHash()`：等目标出现再滚，最多 3 秒。Boss 自己点链接、刷新页面，用的也是它。
- 房间里较早的消息可能还没加载，`#msg-{消息}` 要先把那条消息前后的内容取回来再滚。

**CoS 怎么知道有哪些地方能去**：具体的东西，URL 都在工具的返回结果里；筛选列表、设置这类固定页面，在 skill 里放一张 URL 表，从路由表生成，免得两边对不上。

**PC 和手机共用一张路由表，页面组件各用各的**：

```ts
// core/routes.ts：两边共用，URL 和参数只定义一次
export const createRoutes = (views: Views): RouteRecordRaw[] => [
  { path: '/projects/:projectId/issues', name: 'issues', component: views.IssueList },
  { path: '/projects/:projectId/issues/:issueId', name: 'issue', component: views.IssueDetail },
  { path: '/projects/:projectId/playbook', name: 'playbook', component: views.Playbook },
  { path: '/agents/:agentId', name: 'agent', component: views.Agent },
  { path: '/rooms/:roomId', name: 'room', component: views.Room },
  // …
  { path: '/:rest(.*)*', name: 'not-found', component: views.NotFound },
]
// pc/main.ts      createRoutes(pcViews)
// mobile/main.ts  createRoutes(mobileViews)
```

CoS Chat 放在 `<RouterView />` 外面，所以怎么翻页，聊天内容和没发出去的字都还在。

**筛选和标签一律从 `route.query` 读，改的时候也写回 URL**，不另存一份。这样 CoS 翻到 `?status=blocked`，和 Boss 自己点筛选，走的是同一条路。

**现有代码要改的**：

| 现状 | 改成 |
|---|---|
| 已经用 `createWebHistory`，URL 是普通路径 | 沿用，`#` 正好空出来用作定位 |
| `scrollBehavior` 总是回到顶部，不管 `#` | 有 `#` 就滚过去，后退回到原来的位置，其他情况才回顶部 |
| 路由都指向一个空组件，再由 `RouteContent` 判断显示哪一页 | 去掉这一层，用真正的 `<RouterView />` |
| 打开不存在的页面，悄悄跳到 Leader 列表 | 显示「没有这一页」，CoS 也会知道 |
| 实时消息发给所有打开的窗口，断线重连会补发，也不知道哪条连接是哪个窗口 | 连接带上 `viewId`；`ui.navigate` 只发给 Boss 刚说话的窗口，而且**不补发**，免得重连后突然翻到几分钟前的页面 |

`page_router` 只能打开 Hub 自己的页面；外部链接在聊天里发给 Boss 点。这一轮不做圈选和高亮，定位到那个位置就够了。

## 4.10 CoS 同时管很多条线

CoS 只有一个，项目有很多个。它像人一样工作：**派出去就办下一件，有回音再接着办，Boss 开口先答 Boss。**

| 要做到 | 怎么做 | 模块 |
|---|---|---|
| **不等** | 派出去这一轮就结束，对方有结果会变成未读 | 通知与投递 |
| **先急后缓** | notice 里有每个房间最新一句，CoS 自己决定先看哪个 | 通知与投递、skill |
| **能打断** | Boss 的话直接插进正在进行的这一轮，答完再接着干。Claude、Codex、Pi、OpenCode 本身支持，Hub 现在没用上；DSH 要再确认 | Runtime 驱动 |
| **不混** | 每次 `room_read` 只看一个房间，说到哪个 issue 就带它的卡片 | 房间 |
| **不忘** | 走到哪一步由 Hub 按 issue 状态算出来，用 `work_overview` 随时能看，不靠 CoS 自己记。它的空间只记 Hub 里没有的，比如 Boss 的偏好 | CoS、文档 |
| **不漏** | 停下之前再用 `notice_list` 看一遍；就算忘了，空闲时 Hub 也会发 notice | 通知与投递、skill |
| **读长东西** | 用 Runtime 自带的帮手先读，由 CoS 自己下判断。Hub 不另做一套 | skill 和提示词 |

### CoS Chat 和普通房间有什么不同

底层是同一种 room，下面这些不一样：

| | 普通房间 | CoS Chat |
|---|---|---|
| **在哪里** | 房间页里 | 浮在每个页面上，不出现在房间列表 |
| **有谁** | CoS、Leader、Niuma | 只有 Boss 和 CoS，不能加人 |
| **线程、关闭、成员列表** | 视需要 | 都没有，从头到尾一个连续的对话 |
| **每条消息多记什么** | 没有 | Boss 当时在看哪个 URL（仅 Boss 侧记录，不随消息送给 Agent） |
| **对方在忙时显示** | 工作中 | 具体在做什么，比如「在看记账本的 Frame」 |
| **有人说话时** | 等这一轮结束 | Boss 的话马上插进去 |

**`notice_list` 和 `work_overview` 的区别**：`notice_list` 是「谁找我」，`work_overview` 是「所有事走到哪了」。

## 4.11 CoS 怎么和多个 Leader 沟通

### 怎么连

```mermaid
flowchart LR
  C["CoS"] --- R1["房间"] --- L1["Leader 小周"]
  C --- R2["房间"] --- L2["Leader 小林"]
  C --- R3["房间"] --- L3["Leader 小陈"]
```

- **每位 Leader 一个房间，只有它和 CoS。** 同一位 Leader 的所有事都在这里说，说到哪个 issue，就带上它的卡片。
- **Leader 之间没有共同的房间**，互相也看不到对方的对话。要协调就通过 CoS。
- **Leader 不绑定项目，也不绑定 Track。** Leader 和项目只通过 issue 连起来：CoS 把哪个 issue 交给他，他就做哪个，可以跨项目。房间属于 Leader，跟项目没关系。
- **CoS 的 site 永远是 CoS Chat**。Leader 房间的话会变成未读，靠 notice 知道；去 Leader 房间说话，site 也不变。

### 说话的参数

`room_say` 的参数：

| 参数 | 说明 |
|---|---|
| `room` | 在哪个房间说，不填就是自己的 site。所以 CoS 不填就是回 Boss，跟 Leader 说话必须写明是哪个房间。万一漏了，话只会发到 Boss 这里，不会发错给别的 Leader |
| `content` | 内容数组：文字、图片、链接、请求、批准，见 4.4 |
| `reply_to` | 回复哪条，进它的 thread。取代现在的 `threadRootId` |
| `mentions` | @ 谁 |
| `interrupt` | 立刻打断对方，只有「停下」「方向变了」才用 |

**话说重叠了怎么办**（只看同一个 thread，或者同在主对话里的；别的 thread 有新消息不拦）：CoS 正要回小林，小林又补了一句。这时发送会先退回来，附上新的那句，并算作已读，CoS 看完再决定怎么回。现在也有这层保护，但只会报错，看不到新的那句，要改。

### 从 CoS 的角度看：实际的调用过程

CoS 是一个常驻的 Agent，**从头到尾只有一个会话**。它不会同时和几个人说话，它的 site 永远在 CoS Chat：Boss 的话直接送到，忙的时候也会插进来；Leader 的话靠 notice 叫醒，再去看未读，一件件办，办完停下。

- 对谁说话、改什么数据，都是调用工具。工具马上返回，**不等对方回复**。对方的回复会变成新的未读。
- 不调工具、只写在输出里的字，谁也看不到。整轮都没什么要说的，就调用 `no_reply` 结束。

下面是两个项目、三位 Leader 时，连续的四轮。

**第 1 轮 · Boss 说开工**

```text
送达  [CoS Chat] Boss：开工

调用  node_list()
返回  Mac：在线，Claude Code，可用模型 opus、sonnet
调用  agent_create(role: leader, name: 小周, node: Mac, model: opus)
返回  ok，/agents/xiaozhou
调用  agent_create(role: leader, name: 小林, node: Mac, model: opus)
返回  ok，/agents/xiaolin
调用  issue_update(11, leader: 小周, status: 进行中)
调用  room_say(小周的房间, [ 先做这个，同步要靠它。, 卡片 /projects/jizhang/issues/11 ])
返回  ok
调用  issue_update(12, leader: 小林, status: 进行中)
调用  room_say(小林的房间, [ 先 Frame，存储部分等小周定。, 卡片 /projects/jizhang/issues/12 ])
返回  ok
调用  room_say(开工了。小周做断网记账，小林做同步，Frame 出来我先看。)
调用  notice_list()
返回  unread - 0
结束
```

**第 2 轮 · 闲着的时候，三位 Leader 先后找来**

```text
notice  unread - 3
        - 小周 (1): Frame 写好了
        - 小林 (1): 存储格式定了吗？
        - 小陈 (1): 五家看完三家，明天…

        小林的问题要小周来答，先看小林
调用  room_read(小林的房间)
返回  小林：小周那边的存储格式定了吗？没定的话，我不知道该按什么来同步。
调用  room_say(小周的房间,
        请把存储格式写成项目文档，标明哪些以后不会变。小林要按它做同步。＋ #12 的卡片)
返回  没发出去，小周的房间有未读：
        小周：断网记账的 Frame 写好了  /projects/jizhang/issues/11#frame
调用  room_say(小周的房间, 同样的话)
返回  ok
调用  room_say(小林的房间,
        还没定，我在问小周。你先框同步的触发和去重，格式那部分留着。)
返回  ok

        接着看小周的 Frame
调用  issue_read(issue: 11)
返回  想要的结果、Frame 全文、同项目里正在做的其他 issue 动哪里
调用  shell：在自己的空间里拉代码，看记账页现在怎么存数据
调用  room_say(小周的房间, [ Frame 第 2 条「离线体验良好」没法检查，写成具体操作和看到的结果。 ])
返回  ok

调用  room_read(小陈的房间)
返回  小陈：五家看完三家，明天请你验收。
        看过就行，不用回
调用  notice_list()
返回  unread - 0
结束
```

CoS 没有停下来等小周。小周回复时，会变成一条新的未读。

**第 3 轮 · 正在看 Frame，Boss 插话**

```text
notice  unread - 1
        - 小周 (2): Frame 改好了

调用  room_read(小周的房间)
返回  小周 回复「请把存储格式写成项目文档」：写好了 /projects/jizhang/docs/storage-format
      小周：Frame 改好了，第 2 条写成了具体操作  /projects/jizhang/issues/11#frame
调用  issue_read(issue: 11)
返回  改好的 Frame

插入  [CoS Chat] Boss：记账本怎么样了？
调用  room_say(断网记账的 Frame 改了一次，我正在看。同步在等它的存储格式，刚写好。)
        接着看刚才的 Frame
调用  room_say(小周的房间, [ Frame 清楚了，动手吧。 ])
返回  ok
调用  kb_read(/projects/jizhang/docs/storage-format)
调用  room_say(小林的房间, 格式定了，在这个链接，按它来。id 和时间两项不会变。)
返回  ok
调用  notice_list()
返回  unread - 0
结束
```

小周的回复带着当初问的那句话，CoS 就知道下一步是告诉小林。

**第 4 轮 · 发消息时，对方刚好又说了一句**

```text
notice  unread - 1
        - 小林 (1): 断网时改了同一笔账…

调用  room_read(小林的房间)
调用  room_say(小林的房间, 以最后改的为准。)
返回  没发出去。小林刚补了一句：「如果一边是删除呢？」
调用  room_say(小林的房间, 以最后改的为准，删除也算一次修改。)
返回  ok
调用  notice_list()
返回  unread - 0
结束
```

**会话太长怎么办**：一个会话装着所有项目，迟早会被 Runtime 压缩，早先的细节会丢。但消息都在房间里，状态用 `work_overview` 和 `issue_read` 随时能查，**丢了旧对话也能接着办**。Boss 的偏好和 CoS 学到的做法，写在它自己的空间里。

### Leader 和 Niuma 也是这样

```text
Leader 小周，site 在团队房间
送达    [团队房间 · thread #31] 阿牛：［请求 Handback］本地存储做完了，PR 和测试在这里
调用    task_read(task: 31)            对照 Brief，打开 PR 看
调用    task_create(断网提示, brief: …, niuma: 阿牛, status: 进行中)
返回    ok，task 32
调用    room_say(团队房间, [ 批准：阿牛的请求，通过, 可以了 ])     自动进 thread #31
返回    ok，task 31 完成
调用    room_say(团队房间, [ 接着做这个。, 卡片 task 32 ], mentions: 阿牛)     主对话
返回    ok
结束
notice  unread - 1
        - CoS (1): 报表要不要一起改？
调用    room_read(Leader 房间)
调用    room_say(Leader 房间, 不用，报表不在这次范围里)      site 换到 Leader 房间
结束

Niuma 阿牛，site 永远在团队房间
送达    [团队房间 · thread #31] 小周：［通过］可以了
送达    [团队房间] 小周 @你：接着做这个。［卡片 task 32 断网提示］
        同一个房间里阿花的 thread，阿牛一条都没收到
调用    task_read(task: 32)            Brief 全文，和 Playbook 里怎么交 Handback
        干活
调用    room_say(团队房间, reply_to: 派 task 32 的那条, ［请求 Handback：task 32］真手机上还没试；逐条结果和证据)
结束
```

### 先办哪一件

这是 skill 教的：

1. Boss 的话最先。
2. 有人在等你的，先办。其中先办能让最多人动起来的，比如小林的问题要小周来答，就先去问小周。
3. 平常汇报最后看，没有新内容要说就不回。

### 六种来回

| 情况 | 谁先开口 | 怎么走 | 什么时候算说完 |
|---|---|---|---|
| **派活** | CoS | 说一句话加 issue 链接 → Leader 用自己的话复述 → 理解错了 CoS 当场纠正 | Leader 开始 Frame |
| **提问** | Leader | `room_say` → CoS 查、想、回答。答不了就先回「我去问 Boss」，再去 CoS Chat 问 | Leader 得到明确答案 |
| **看 Frame、验收** | Leader | Frame 写好了说一声，做完了发 Final Rollup 请求 → CoS 说可以，或写清哪里不行 → Leader 改了再交 | 通过。来回三次还不行，CoS 停下来重新讲一遍想要什么 |
| **追问进展** | CoS | 先看 `work_overview`，Hub 里有的不去打扰；看不出来才问 | Leader 回复 |
| **改方向** | CoS | `interrupt` 告诉受影响的每一位：哪里变了、手上的怎么处理 → 每位复述 → 该改的 Frame 改了重交 | 每一位都确认了 |
| **协调** | CoS 或 Leader | 见下面 | 结果写进 issue 或文档 |

### 两位 Leader 的事碰到一起

小林的同步要用小周定的存储格式：

```mermaid
sequenceDiagram
  participant N as 小林，做同步
  participant C as CoS
  participant W as 小周，做本地存储
  N->>C: 存储格式定了吗？
  C->>N: 我去问小周，你先框别的部分
  C->>W: 小林要按你的存储格式做同步，请写成文档，标明哪些不会再变
  W->>W: 写进项目文档
  W->>C: 写好了，在这个链接
  C->>C: 看一遍，对得上两边的 Frame
  C->>N: 格式在这里，按它来
  C->>W: 以后要改格式，先告诉我
```

- **CoS 传的是结论和链接，不是转述。** 具体内容由懂的那位写成文档，两边看同一份，传话不走样。
- **CoS 做决定，不只是传话。** 两边说法不一样时，由它按 Boss 的目标定，写在 issue 上。
- **提前发现**：CoS 看 Frame 时，对照同项目里其他正在做的 issue 的「动哪里」。会动到同一处，就先排好谁先谁后，或者让其中一位让开。
- **谁等谁记在 issue 上**：同步那个 issue 写明「在等本地存储」。本地存储完成时，CoS 在 `work_overview` 里看到它可以开始了。

### CoS 的「和 Leader 沟通」skill 要教什么

- 说清三件事：**要什么结果、为什么、什么时候要回复**。不教 Leader 怎么做。
- 一次说完，不要挤牙膏。要改的几条一起列出来。
- 退回时说清哪一条、差在哪、改成什么样算行。
- 重要的决定写到 issue 上，不只留在聊天里。
- 有事找 Leader，不越过它去指挥 Niuma。
- 没有新内容就不回，不发「收到」「辛苦了」。

### 出岔子

| 情况 | 怎么办 |
|---|---|
| Leader 离线 | 消息留在房间里，上线后 Hub 数出未读，发一条 notice。CoS 看得到它没读，决定等还是改派 |
| Leader 一直不回 | issue 停在那里不动，CoS 在 `work_overview` 里看得出来，再问一次或改派 |
| CoS 说错了对象 | 每条消息都显示项目和 issue，Leader 发现不是自己的事就说一声 |
| 改派到一半 | CoS 换掉 issue 的 Leader，在新房间发链接，在原来的房间说一声停下。新 Leader 从 issue 和 task 上看得到做到哪了 |
| Leader 太多，CoS 忙不过来 | 页面上看得到它有几条未读。先看实际情况，再决定要不要调整 |

## 4.12 每一步用到哪些模块

| 步骤 | 主要模块 | 必须先做好的新东西 |
|---|---|---|
| ① 首次设置 | Node、Agent 管理、CoS | CoS 角色、两步设置、模型列表 |
| ② 聊需求 | CoS Chat、通知与投递 | CoS Chat、Boss 插话 |
| ③ 写 Playbook、建 issue | 项目、Playbook、issue、CoS Chat | Playbook、Boss 能改、CoS 能翻页 |
| ④ 开工 | Agent 管理、Node | 模型列表 |
| ⑤ 派 issue | issue、房间、通知与投递 | 消息内容数组、链接、未读、notice |
| ⑥⑦ Frame | issue | issue 上的 Frame 字段 |
| ⑧ Brief | task | task 上的 Brief 字段 |
| ⑨ working | Runtime 驱动、Node | 模型告警、git 身份 |
| ⑩ Handback | task | 请求卡片，批了就改状态 |
| ⑪⑫ 验收 | issue | Final Rollup 请求 |
| ⑬ 下一个 | CoS、issue | `work_overview`、Proposal |
| ⑭ 插手 | 房间、issue、CoS Chat | 以 CoS 名义说话、放开团队房间 |

**最底下的是「消息内容、未读和 notice」**，⑤ 到 ⑭ 都靠它，要最先做。

## 4.13 几个关键选择

| 选择 | 选了什么 | 没选什么，为什么 |
|---|---|---|
| **CoS 怎么回 Boss** | 用 `room_say` 一条一条发，同时显示它在做什么 | 没选逐字显示 CoS 的全部输出。它同时管很多条线，输出里混着别的项目的事 |
| **CoS 怎么操作页面** | 改数据让页面刷新；`page_router` 经 MCP 到 Hub，再用 SSE 发到页面，由页面操作 Vue Router | 没选浏览器 MCP 或模拟点击：动不了 Boss 手机上的页面，要在 Boss 电脑上另装东西，页面一改就失灵 |
| **CoS Chat 要不要复用 room** | 底层就是 room，用现有那个全 Hub 唯一的 Boss 房间；界面上不当 room 看，见 4.10 | 没选另做一套存储：site 必须指向一个房间，另做就要给 CoS 单独写一份送达、未读、补发和打断。代价是不好做逐字显示、改掉一句重新生成、多个会话，这些这次都不需要 |
| **权限** | 默认放行，必须先问的写在 Playbook，由 skill 要求 | 没选弹窗审批。它不在核心流程里，先看 skill 管不管得住 |
| **Frame 和 Brief 的格式** | issue 和 task 上各一段 Markdown，格式按 Playbook | 没选拆成固定字段。每个项目写法不同，先用文字，不够再说 |
| **代码目录** | Hub 只记项目在哪，Agent 自己去拉 | 没选由 Hub 管理每个分支和目录，这属于项目自己的做法 |
| **Track 要不要单独存** | 不单独存：写在 Playbook 里，issue 上是一个标签，能按它筛选 | 没选做成单独的一张表和一个页面，核心流程用不上。代价是改了 Track 名字，旧 issue 的标签要 CoS 顺手改 |
| **怎么交接** | 都是 `room_say`。平常是文字加链接，要对方点头的才用请求，只有 Handback、Final Rollup、Proposal 三种 | 没选给每种交接做一个工具或一种卡片。那样要记的东西太多，状态也跟着变多 |
| **issue 有几种状态** | 待处理、进行中、完成、取消 | 没选给 Frame、待确认、待验收各设一个状态。走到哪一步，看对话就知道 |
| **怎么通知 Agent** | 沿用 site：在的房间直接送到，不在的房间空闲时发 notice，Agent 自己去看。CoS 永远在 CoS Chat | 没选由 Hub 给所有房间的消息排队再推给 CoS。先看什么该由它自己判断 |
| **旧数据** | 新的数据结构从头开始 | 没选一步步升级旧数据，你已经确认不要旧数据 |
| **旧代码** | 新的跑通后再拆 | 没选先拆，拆的过程中 Hub 会一直不能用 |

## 4.14 先用 skill 管的

这些不在核心流程里，这一轮不做成 Hub 功能。先写进 skill，出现右边的情况再考虑。

| 事情 | skill 怎么要求 | 什么时候再考虑做进 Hub |
|---|---|---|
| **危险或花钱的事要先问** | 合并、发布、删除、花钱之前，先问上一级 | 有人没问就做了，而且造成了损失 |
| **开工前不派活** | 复述一遍，等 Boss 说「开工」 | CoS 不止一次抢跑 |
| **Frame 通过再动手** | 交了 Frame 就等，可以先框下一个 issue | Leader 经常不等 |
| **不能悄悄停下** | 每轮结束前，要么交回，要么说卡住，要么说清在等谁 | Boss 走开后，流程停住没人发现 |
| **CoS 不漏事** | 停下前先看一遍 `notice_list` 和 `work_overview` | 有事在等 CoS，它却停了 |
| **CoS 只看不改项目代码** | 需要改就建 issue 派下去 | CoS 自己动手改了 |

**这些也先不做**，核心流程跑通后，真的需要再加：

- Frame、Handback、Playbook 的版本对比
- 两个人同时改一处时的冲突处理，先以后保存的为准
- 已读回执、等了多久这类统计
- 撤回、修改消息
- 在 issue 页列出提到它的消息，或者直接在 issue 页对话和批准
- Hub 检查证据能不能打开

第一次完整试跑时，专门留意这几条有没有守住，把结果记下来，再决定要不要做。

---

# 五、数据

## 5.1 有哪些东西，怎么连

```mermaid
erDiagram
  PROJECT ||--|| PLAYBOOK : "有一份"
  PROJECT ||--o{ ISSUE : "有"
  PROJECT ||--o{ PROPOSAL : "收到"
  ISSUE ||--o{ TASK : "拆成"
  AGENT ||--o{ ISSUE : "Leader 负责"
  AGENT ||--o{ TASK : "Niuma 负责"
  ROOM ||--o{ MESSAGE : "有"
```

三条规矩：

1. **长期要看的写在东西上，来回说的留在消息里。** Frame 是 issue 的字段，Brief 是 task 的字段，Playbook 是一篇文档，改了就覆盖。Handback、Final Rollup、Proposal 是消息里的请求。
2. **不要的就归档**，归档后默认不显示。
3. **记一行谁改了什么**，分清是 Boss 还是 CoS。现在已经有这个记录，沿用。

## 5.2 每种东西的内容

### 项目管理

| 东西 | 内容 | 来自现在的 |
|---|---|---|
| **项目** | 名字、目标、位置、状态（进行中、已归档） | `projects`，加位置 |
| 位置 | 三选一：还没有；repo 地址和默认分支；某台机器上的目录 | 现在只有 repo 地址，没有机器和目录 |
| **issue** | 编号（项目内从 1 开始）、标题、背景、想要的结果、Track 标签、优先级（高、中、低）、状态、负责的 Leader、在等哪个 issue、**Frame** | `requirements` |
| **task** | 编号、标题、怎样算完成、先要做完哪些 task、负责的 Niuma、状态、**Brief** | `tasks` |
| 请求，在消息里 | 哪一种（Handback、Final Rollup、Proposal）、针对哪个 task 或 issue、正文、批了没有。Proposal 多带新 issue 的标题、背景和想要的结果 | 改造自现在的卡片和 `acceptances` |

**证据**用链接、上传到 Hub 的文件，或 Hub 里的文档，别人也要打得开。由 skill 要求，Hub 不检查。

### 方法论

| 东西 | 内容 | 来自现在的 |
|---|---|---|
| **Playbook** | 一篇文档，六个词各一节：Track、Frame、Brief、Handback、Rollup、Proposal | 新增 |
| **skill** | 名字、什么时候用、正文、给哪些角色 | `skills`，沿用 |

### 沟通

| 东西 | 内容 | 来自现在的 |
|---|---|---|
| **房间** | 类型：CoS Chat、Leader 房间、团队房间 | `rooms`，去掉会议和验收两种 |
| **消息** | 内容数组（文字、图片、链接、请求、批准）、作者、是不是 Boss 说的、@ 了谁、回复的是哪条、Boss 当时在看的 URL（仅 Boss 侧记录，不送给 Agent） | `messages`，正文改成数组 |
| **已读位置** | 谁、哪个房间、读到第几条、通知到第几条 | `cursors`，加上通知到第几条 |
| **thread 参与者** | 哪个 thread、谁 | 新增，投递时按它挑人 |
| **site** | 每个 Agent 现在在哪个房间。Boss 没有 | `agent_sites`，去掉 Boss 那一行 |
| **系统通知** | 给谁、什么事、URL | `notices`，沿用 |

### Runtime

| 东西 | 内容 | 来自现在的 |
|---|---|---|
| **Agent** | 名字、角色（CoS、Leader、Niuma）、哪位 Leader 的、机器、Runtime、模型、状态 | `agents`，Secretary 换成 CoS |
| **机器** | 名字、在不在线、有哪些 Runtime 和模型 | `nodes`，加上模型 |

## 5.3 谁能改什么

Hub 只检查「这件事是不是归你」，不检查先后顺序。

| | Boss | CoS | Leader | Niuma |
|---|---|---|---|---|
| 项目、Playbook | 能改 | 能改 | 只看，建议用说的 | 只看 |
| issue 的内容、优先级、派给谁 | 能改 | 能改 | 只看 | 只看 |
| Frame | 能改 | 能改 | 写自己负责的 | 只看 |
| task 和 Brief | 能改 | 能改 | 改自己负责的 issue 里的 | 记进展 |
| Handback | 批 | 批 | 批自己团队的 | 发自己的 |
| Final Rollup | 批，也能重新打开 issue | 批 | 发自己负责的 | 只看 |
| Proposal | 批 | 批 | 发 | 告诉 Leader |
| 创建和停止 Agent | 都能 | Leader 和 Niuma | 自己的 Niuma | 不能 |
| skill | 能改 | 能改 | 只看 | 只看 |

CoS 能改 task，是给特殊情况留的。平时由 Leader 做，skill 要求它不越过 Leader。

## 5.4 批准一个请求

回复和状态在一次保存里一起生效：存下这条批准消息 → task 或 issue 变成完成，或者建好新的 issue → 叫醒发请求的人。**同一个请求只能批一次**；只有收请求的人和 Boss 能批。

## 5.5 从零开始

- 新版用一份全新的数据结构，不带旧的升级步骤。
- 打开旧数据目录时，**停下来说明**：这是旧版数据，新版不能用，请先备份，再指定一个新目录。**不改、不删旧目录里的任何东西。**
- 项目文档继续存成文件，和现在一样：普通文档是 Markdown，白板是 `.board.jsonl`；其他都在数据库里。

---

# 六、页面

## 6.1 有哪些页面

```mermaid
flowchart TB
  N["导航"] --> P["项目"]
  N --> T["房间"]
  N --> S["设置"]
  P --> P1["一个项目"]
  P1 --> A["issue"] --> A1["一个 issue<br/>Frame、task"]
  P1 --> C["Playbook"]
  P1 --> D["文档"]
  T --> T1["一个房间<br/>对话、批请求"] --> T2["一个 Agent<br/>在做什么、配置"]
  S --> S1["机器、skill、CoS、访问、通知"]
  CH["CoS Chat 浮在所有页面上"]
```

| 页面 | URL |
|---|---|
| 项目，自动打开上次看的那个 | `/projects` |
| 所有项目的 issue（第二批） | `/issues` |
| 一个项目，默认显示 issue | `/projects/{项目}/issues` |
| 一个 issue | `/projects/{项目}/issues/{编号}`，加 `#frame` `#task-31` 定位 |
| Playbook | `/projects/{项目}/playbook#frame` |
| 文档，包括白板 | `/projects/{项目}/docs/{路径}#{哪一节}`，白板是节点 id，比如 `…/docs/prd.board.jsonl#n7f2` |
| 一个 Agent 的信息和配置 | `/agents/{Agent}#model` |
| 房间 | `/rooms`，打开一个是 `/rooms/{房间}#msg-{消息}` |
| 设置 | `/settings/{哪一类}` |

## 6.2 PC

**样子不重做，结构要改。** 现在的米白底色、衬线标题、铜色强调、像素头像、左侧导航和深色模式都沿用。要改的是有哪些页、每页放什么，以及和 CoS 说话的地方。

### 现在的 UI 有什么问题

| 现在 | 问题 | 改成 |
|---|---|---|
| 导航五项：Leader、待验收、会议、项目、设置 | 其中三项围绕旧流程 | 三项：项目、房间、设置 |
| 跟 Secretary 说话要进 Leader 页，点它那一行 | 一走开就看不到对话，也不能边看边聊 | CoS Chat 浮在每一页上 |
| 顶栏有「site: 小周 room」 | Boss 不再有 site | 换成 CoS Chat 的开关 |
| 项目页左边的树列了一遍需求，右边又列一遍 | 同样的内容出现两次 | 左边只列项目，右边列 issue |
| 需求页上面一大块讲 `requirement_owner` 怎么调用 | 这是写给 Agent 的，Boss 用不上 | 删掉 |
| 打开一个 Leader，左边列表缩成一排头像 | 看不到谁刚说了什么 | 列表一直完整显示 |
| 团队房间在页面上看不到 | Boss 看不到 Leader 怎么带人 | 和 Leader 房间一起列出来 |
| Leader 页和项目页各有一行 40px 的大标题 | 占掉最好的位置，却只是重复导航 | 去掉，把高度留给内容 |

### 整体框架

```text
┌──────────────────────────────────────────────────────────────────────┐
│ [··] Agent Groups                    ● 已连接   [ CoS · 在工作 ]     ☀ │ 56
├──────────┬───────────────────────────────────────────────────────────┤
│ 项目      │                                       ┌─ CoS ────── ─ ┐  │
│ 房间      │  当前页面                              │ 正在看 #11      │  │
│ 设置      │                                       │                │  │
│          │                                       │  对话           │  │
│          │                                       │                │  │
│          │                                       │ [ 说点什么…  ↑ ]│  │
│ v0.1.0   │                                       └────────────────┘  │
└──────────┴───────────────────────────────────────────────────────────┘
   208
```

- **顶栏**：顶部居中显示一个统一 pill 的 CoS 状态开关（无头像，32px 高、细边圆角、hover 显底色；字号 13px 可读）：键帽样式快捷键（Mac `⌘ + K`，其它 `Ctrl + K`，按下打开并聚焦 CoS Chat）、`CoS` 名称、圆角 site chip（`site: 当前页面`）、`·` 分隔、状态圆点 + 文本（`Thinking ...` / `Working` / `Idle`，错误离线红点红字）；不再写尖括号 `<site: …>`，未读条数内联显示，点击展开/收起 CoS Chat。品牌在左，连接状态、深浅色在右；去掉右上角的设置图标和搜索入口（不做面向 Boss 的全局搜索，见 6.2「搜索」）。
- **导航**：宽度可拖；放不下文字时自动切成只显示图标的紧凑样式（不截断文字）。去掉 Leader 和待验收的红点，只有 CoS Chat 的开关会亮。
- **左下角**显示 hub 版本号，加上每个节点的名称与在线状态（在线 / 失联 / 离线）；节点较多时折叠为「+N 台机器」。有离线节点时可点跳到节点设置。
- **页面切换**时，只换中间这一块，CoS Chat 不重新加载。

### CoS Chat

**新做**，但消息气泡、输入框、「正在工作」提示都用现有组件。

```text
┌───────────────────────────────┐
│ (头像) CoS   在看 Frame     ─  │  拖这里移动；─ 收起
├───────────────────────────────┤
│ Boss                    15:40 │
│ 这个先做                       │
│ ⌖ 当时在看 #11 断网记账         │  点了回到那一页；只在 Boss 侧记录
│                               │
│ CoS                     15:41 │
│ 好，已经改成最高优先级。         │
│ ┌───────────────────────────┐ │
│ │ ◇ #11 断网记账             │ │  卡片，点了打开
│ │   issue · 进行中 · 小周     │ │
│ └───────────────────────────┘ │
│ ··· 正在工作                   │
├───────────────────────────────┤
│ [＋  说点什么…              ↑ ]│  页面上下文只记 Boss 侧，不送给 CoS
└───────────────────────────────┘
```

| 情况 | 怎么表现 |
|---|---|
| **位置和大小** | 浮动窗口宽 600（视口更窄时自动收在屏幕内），所有页面统一居中，不再为文档页单独靠右停靠或挤压正文。进入页面默认不展开（先准备好消息/草稿数据，用户手动展开时首帧直接显示），刷新和重新打开保持收起 |
| **收起** | 点击窗口外面：输入框没有内容（无文字/附件/引用）时直接隐藏整个窗口；有草稿时收成底部紧凑输入条——聊天流直接隐藏（不做折叠动画），只播放输入条缩短 + 下降到视口底部的动画，与底部留出间距，不再有单独的关闭按钮。点输入条、聚焦输入框或 `⌘K`/`Ctrl+K` 重新展开（输入框/thread 回复框聚焦时 `⌘K` 照样唤起）。顶栏的 CoS 状态开关仍在（有新回复时亮红点并显示条数；`⌘J`/`Ctrl+J` 展开/收起，输入框聚焦时不抢占按键）。输入框不展示「正在看」site 文案（页面上下文只记在 Boss 侧作「当时在看」，不随消息送达任何 Agent；CoS 需要时用 `page_router action=current` 查当前页）。单行输入框的按钮、文字、发送按钮垂直居中对齐 |
| **CoS 在忙时 Boss 说话** | 照常发送，马上打断它。没有「排队中」 |
| **CoS 翻了页** | 聊天里出现一行小字「打开了 小周 · 模型」，点一下回到翻页前的位置 |
| **CoS 出错或离线** | 顶栏开关变红，聊天窗顶部写原因，给「重启」和「换模型」 |

没有成员列表；关闭后可从顶栏开关或 `⌘K` 再打开。快捷键：`⌘K`/`Ctrl+K`（Mac/其它）打开并聚焦 CoS Chat，不关闭；`⌘J`/`Ctrl+J` 展开/收起，输入框聚焦时不生效。消息本身的样子见「消息流」。

### 文档：打开和编辑白板

白板是项目里的一种文件，和其他项目文档在同一个「文档」标签里打开。聊需求时，CoS 可以用 `page_router` 把 Boss 带到这里：**左边是正在写的文件，右边是 CoS Chat**。

```text
┌──────────┬──────────────────────────────────────┬───────────────────────┐
│ 项目      │ 记账本 / 文档 / prd       CoS 正在改… │ CoS                 ─ │
│ 房间      │ ──────────────────────────────────── │                       │
│ 设置      │ 目录      # 断网也能记账               │ Boss                  │
│          │ 背景                                 │ ┃ prd：能新增…         │
│          │ 能做什么  ## 断网时能做什么      编辑  │ 也要能改，不只是新增    │
│          │ 流程    ┃ 能新增、能修改；不能看报表。   │                       │
│          │ 不做的    （刚改的，亮一下）            │ CoS                   │
│          │                                      │ 改好了，加了「能修改」。 │
│          │          ## 流程                编辑  │ 报表断网时要不要看？     │
│          │          ┌────┐   ┌────┐             │ 我建议先不做。          │
│          │          │记一笔│ → │存本地│            │ ┌ ▤ 断网时能做什么  › ┐ │
│          │          └────┘   └────┘             │ [＋ 说点什么…      ↑ ] │
└──────────┴──────────────────────────────────────┴───────────────────────┘
```

| | 规则 |
|---|---|
| **布局** | CoS Chat 统一居中浮在页面上，不再为文档页靠右停靠或挤压正文 |
| **目录和定位** | 目录只从**单行标题类型的节点**自动生成（`# `/`## ` 等；段落/mermaid/链接不写入目录），整块是固定在右侧的浮窗（不挤占正文列宽；正文向右铺开占满可用宽度，仅留右侧 20px 安全距，正文不再为目录预留整列）。展开态为精致浮卡：头部「目录」+ 36px 圆形 ghost hover 折叠按钮（chevron 图标）；收起态为「目录 + chevron」胶囊按钮。每个节点的 id 就是它的 `#` 位置，标题改了链接也不会失效。点目录、CoS 翻页、聊天里的链接都用它 |
| **CoS 改了** | 只更新那个节点，亮一下。Boss 正在看别处，位置不动 |
| **引用到聊天** | 鼠标移到节点上，或者选中一段文字，就出现。发出后 CoS 收到原文和这个节点的链接 |
| **Boss 直接改** | 参考 Notion block 编辑：JSONL **每行一个 block/node**（单行标题、单行段落、单条列表项等，不把一个 node 写成多行多块）。点节点内容原地就地 WYSIWYG 编辑（Tiptap，不暴露 raw Markdown，无编辑/保存/取消按钮；进入编辑不改变块的位置/高度/字体，焦点用不占布局的高亮）：`Enter` 在行尾新建下一个 block（标题后接段落、列表续列表）、在行中拆成当前 node + 新 node；`Backspace` 在块首先把标题/列表/引用降为段落，再按一次与上一 block 合并；`Shift+Enter` 不产生多行；粘贴多行拆成多个单行 block；流程图仍写 mermaid（SVG 占满内容宽度），链接/图片为对应轻量输入。改动立即生效：停止输入约 450ms 自动保存（失焦/切节点/离开立即 flush）。hover/focus 时单行「左侧工具 + 右侧单行文本」：左侧第一列 handler（拖拽手柄，仅它可拖），旁边一列**竖排** `+`（向上插入）与 `link`（引用/复制节点链接）；按钮与文字垂直居中，左侧 gutter 不溢出，鼠标从节点移到工具条时工具条保持可点（hover 桥接）；节点上下紧凑（约 2px 垂直 padding、无 56px min-height）。不再有右侧按钮组和上下移动按钮（移动靠拖拽 handler；右键菜单仍可改格式 Markdown/Mermaid/链接/图片、向上插入、引用到聊天、复制节点链接、删除）。文章末尾永远有一个空的一行输入位，默认按 markdown 新增（无格式下拉），回车即新增节点。保存后 CoS 会收到「Boss 改了 prd 的『流程』」 |
| **正好改到同一个节点** | 不覆盖。提示「CoS 刚改过这里」，显示它的新内容，自己写的字还在。改的是不同节点，互不影响 |
| **流程图** | 一张图一个节点，写 mermaid，页面画出来；写错了就显示代码和原因，不影响其他节点 |
| **以后再找** | 在项目的「文档」标签里。`⋯` 里可以复制成 Markdown，贴到 GitHub 或别处 |

**文件格式：JSONL，每行一个节点（block）**，从上到下就是显示的顺序；一个节点就是一行单块（标题 `# …`、段落、列表项 `- …` 等各占一行），不要把多块写成多行文本塞进同一个节点。

```jsonl
{"id":"n1a0","rev":1,"type":"markdown","text":"# 断网也能记账"}
{"id":"n3c8","rev":4,"type":"markdown","text":"## 断网时能做什么\n\n能新增、能修改；不能看报表。"}
{"id":"n7f2","rev":2,"type":"mermaid","text":"flowchart LR\n  A[记一笔] --> B[存本地]"}
{"id":"n9d1","rev":1,"type":"link","url":"/projects/记账本/issues/11"}
```

| 字段 | 说明 |
|---|---|
| `id` | 由 Hub 生成，不会变。定位、引用、修改都靠它 |
| `rev` | 改一次加一。保存时带上自己看到的，对不上就说明对方刚改过 |
| `type` | 先做四种：`markdown`、`mermaid`、`image`、`link`。`link` 和聊天里的链接卡片一样，状态总是最新的。以后要加新的节点，加一种 `type` 就行 |

为什么不用一整篇 Markdown：改一段就只动一行，页面只刷新那一块，两个人改不同的地方不会冲突；位置固定，不会因为标题改字而失效；还能放卡片这类 Markdown 没有的内容。代价是在 GitHub 上直接看不好读，所以要能复制成 Markdown。

**Agent 怎么改**：用工具，不直接写 JSON，免得漏一个转义就把文件写坏；一次 `insert` 只写一个 block（标题/段落/列表项各一个 op）。

```ts
board_read({ projectId, path })          // 每个节点的 id、rev、内容；可以只读几个节点
board_edit({ projectId, path, ops: [     // 文件不存在就新建；一次可以改几处，要么全成功，要么都不改
  { op: 'update', id: 'n3c8', rev: 4, text: '…' },
  { op: 'insert', after: 'n3c8', type: 'mermaid', text: '…' },
  { op: 'move',   id: 'n9d1', after: 'n1a0' },
  { op: 'delete', id: 'n5b3', rev: 1 },
]})
// 返回：改动的节点，以及各自的 URL
```

网页编辑走同一套操作，改完发实时消息，页面按节点更新。**遇到坏的一行或不认识的 `type`**，只在那个位置说明，其他节点照常显示，保存时也原样留着，不丢。搜索只收节点里的文字。

普通的 `.md` 文档还是现在的样子，用 `knowledge_*` 读写，网页上整篇编辑。

### 项目

左边是项目列表，右边是选中的项目。**不另做项目卡片页**，左边这一列已经能看出每个项目的情况。

```text
┌───────────────┬───────────────────────────────────────────────────────┐
│ 项目       ＋  │ 记账本                                             ⋯  │
│               │ issue   Playbook   文档                               │
│▌记账本         │ ───────────────────────────────────────────────────── │
│  2 进行中      │ 未完成 ▾  Track ▾  Leader ▾  优先级 ▾        ＋ 新建   │
│  1 等批准      │ ───────────────────────────────────────────────────── │
│               │ #12 联网后自动同步   进行中 · 等 CoS 批   (头像)小林 0/2 高 刚刚│
│ 行业跟踪       │ #11 断网记账         进行中              (头像)小周 1/3 高 2 分│
│  1 进行中      │ #13 导出报表         待处理              —          低 昨天│
└───────────────┴───────────────────────────────────────────────────────┘
```

| | 现在 | 改成 |
|---|---|---|
| **左边** | 项目，展开后是需求，上面是状态筛选 | 只有项目，下面一行写共几个 issue、几个进行中、几个未处理、几个 Leader 参与（有等待批准时追加）。顶部用「状态」筛选选择未归档 / 全部（含已归档） |
| **右边上面** | 项目名 + 「项目设置」按钮 | 所有项目相关页面共用同一页头（尺寸稳定、跨页面不抖）：`/projects` 根为「项目」+「＋ 新建项目」+ 设置按钮；其它页面为：左列顶部大 `<-` 返回按钮（圆形 ghost、hover 才显底色），**返回目的地小字在返回按钮下方**（如「项目列表」「返回项目」，整块含小字可点）；返回列右侧是当前页面名称（顶部对齐，下方可选描述）；右侧有创建按钮则显示（项目详情不显示「＋ 新建项目」），最右项目设置按钮（圆形 ghost）在页头**垂直居中** |
| **列表** | 需求名用大字，展开看任务，右边有「在职」「详情」 | 一行一个 issue，列对齐，整行能点。不在列表里展开 task，进度写成 `1/3`。列表装在带最大高度的 container 里，表头吸顶、内部滚动 |
| **知识库** | 在需求列表下面 | 单独一个「文档」标签，固定左右结构：左侧常驻文件树（搜索框和折叠控制在树面板内，不单独占一行；选中为圆角浅底填充，不用左侧 border 选中态；文件夹用打开/关闭两个图标表示展开状态，不另加 chevron；层级 guide 竖线从上方父文件夹图标中心延伸对齐；树面板右侧不加竖线分隔，靠留白区分；折叠/展开动画 + 40px 圆形 ghost 按钮）+ 右侧内容；不再有单独的 `.knowledge-browser-bar` 行；文档「复制成 Markdown」只有单一功能时直接显示 icon button，不收进 `⋯` 菜单 |
| **Playbook** | 没有 | 单独一个标签，见下面 |
| **打开 `/projects`** | 第一个项目 | 上次看的那个项目 |

- **排序**：等批准的在最前，然后按最近有动静的排。
- **筛选**：默认「未完成」，条件都写进 URL。
- **没有 issue**：写「跟 CoS 说说你想做什么」，点了展开聊天；旁边也有「新建」。

**Playbook 标签**：左边一列是六节的目录，右边是整篇内容，跟现在 Leader 配置页的目录是同一种样子。Track 那一节里，每条 Track 后面有「看它的 issue」。点「编辑」整篇变成 Markdown 编辑框，保存或取消。

### 一个 issue

打开后，左边的项目列表还在，右边换成 issue。

```text
┌───────────────┬───────────────────────────────────────────────────────┐
│▌记账本         │ ← 记账本 / issue                                       │
│  2 进行中      │                                                       │
│               │ #11 断网记账                                       ⋯  │
│ 行业跟踪       │ [进行中]  (头像) 小周 ›   高 ▾   Track：记账 ▾          │
│               │ ───────────────────────────────────────────────────── │
│               │ 背景和想要的结果                                  编辑 │
│               │   没有网络时也能记账，联网后自动补上。                   │
│               │                                                       │
│               │ Frame                                             编辑 │
│               │   1 飞行模式记三笔，重启后都在        录屏              │
│               │   2 联网后多三笔，不重复              测试              │
│               │                                                       │
│               │ task                                              1/3 │
│               │   #31 本地存储   完成      (头像) 阿牛              ›  │
│               │   #32 断网提示   进行中    (头像) 阿牛              ⌄  │
│               │      Brief：没网时顶部出现提示……                       │
│               │                                                       │
│               │ 改动记录                                            ›  │
└───────────────┴───────────────────────────────────────────────────────┘
```

| 现在有的 | 怎么处理 |
|---|---|
| 负责人卡片（头像、状态、打开房间） | 缩成一个头像加名字，点了进它的房间 |
| 「在职」标签、负责人说明那一大块 | 删掉 |
| 目标、验收标准、硬约束三格 | 换成「背景和想要的结果」和「Frame」两段 Markdown |
| 任务列表，点开看详情 | 沿用，点开看 Brief |
| 验收记录 | 删掉。Final Rollup 在房间里，改动记录里有链接 |
| 需求决议白板 | 删掉。背景里放白板文件的链接，显示成卡片，点了打开 |
| 取消需求、重新打开 | 放进 `⋯`，加上改派和归档 |

- **编辑**：「背景和想要的结果」与 Frame 可直接点内容就地编辑（没有「编辑」按钮）；有未保存改动时该段右下角出现对/错 icon button，⌘Enter 保存，Esc 取消。没保存就离开时会提醒，CoS 翻页也会被挡住。
- **Frame 还没写**：显示「—」，不显示空的格子。
- **有请求没批**：标题下面出现一条「小周请你批 Final Rollup」，点了到房间里那条消息。**这里不能直接批**，批之前应该看到上下文。
- **对话和批准都在房间里**，这一页不重复放。

### 房间

就是一个 IM，**列出所有房间**：每位 Leader 的 Leader 房间（代码里的 `leader`，和 CoS 说话）和团队房间（`office`，和 Niuma 说话）。唯一不在这里的是 CoS Chat，它浮在每一页上。

从现在的 Leader 页改过来：**列表不再缩起来，团队房间也列出来，Secretary 那一行去掉**。

```text
┌─────────────────────┬─────────────────────────────────────────────────┐
│ 房间              ＋ │ (头像) 小周   ● 在工作                         ⓘ │
│                     │ ─────────────────────────────────────────────── │
│▌(头像) 小周    刚刚   │ (头像) CoS                               15:30   │
│   Frame 写好了       │   先做这个，同步要靠它。                          │
│ (叠头像) 小周的团队 2分│   ┌ ◇ #11 断网记账 · issue · 进行中 ┐             │
│   阿牛：做完了       │                                                 │
│ (头像) 小林   10 分  │ (头像) 小周                               15:38   │
│   存储格式定了吗？    │   Frame 写好了，按钮放顶部还是底部？               │
│ (头像) 小陈   1 小时  │                                                 │
│   五家看完三家       │ (头像) CoS  [Boss]                       15:40   │
│                     │   放底部，单手能点到。                            │
│                     │ ─────────────────────────────────────────────── │
│                     │ [＋  以 CoS 的名义说…                         ↑ ] │
└─────────────────────┴─────────────────────────────────────────────────┘
        280
```

| | 现在 | 改成 |
|---|---|---|
| **列表的一行** | 名字、英文 slug、Runtime、机器名、最新一句 | 展开态三行：Leader 行为「名字 / node - runtime - model / 时间 收到 最新一句」；Office 行为「名字 的 Office / Niuma N / 时间 作者：最新一句」。头像顶部与名称顶部对齐；当前激活行有与全局导航同款左侧 2px 铜色 highlight bar + 高亮背景；收起/展开动效沿用 restart 前的稳定锚点过渡（头像位置不跳）；展开态搜索 icon 点击后自动聚焦搜索框。房间页头与消息区左右 padding 对齐、设置齿轮垂直居中；Office 房间页头只显示名称，不显示节点/runtime/模型 |
| **在做什么** | 右上角一个杯子图标 | 头像旁一个点：在工作是铜色，空闲不显示，出错是红色 |
| **排序** | 固定顺序 | 最近有动静的在前。正在看的那一行位置不跳，切走后再重排 |
| **每位 Leader** | 一个房间 | 两个：Leader 房间和团队房间，有就列出来，还没说过话的排在最后 |
| **未读** | 列表和导航都有红点 | 都没有 |
| **房间顶部** | 名字、Runtime、未回复、重试、site | 名字、状态、ⓘ。「未回复 重试」移到对话最下面 |
| **＋** | 「创建 leader」大按钮 | 列表上面一个 ＋。平时由 CoS 创建 |

**里面的消息、回复和卡片，见下一节「消息流」**，房间和 CoS Chat 用同一套。

### 消息流

房间和 CoS Chat 共用一套消息组件，差别只有两处：

| | 房间 | CoS Chat |
|---|---|---|
| **左右** | 全部靠左。Boss 在这里是旁观者，按作者看更清楚 | Boss 靠右，CoS 靠左 |
| **谁在说** | CoS 的消息有浅色底；Boss 说的，名字后面多一个「Boss」标签 | 只有两个人，不用标 |

#### 一条消息长什么样

```text
──────────────────  今天  ──────────────────          换了一天，出现日期

(头像) 小周                                15:38
      Frame 写好了，按钮放顶部还是底部？
      ┌ ◇ #11 断网记账 · 进行中            › ┐

      存储格式也一起定了。                             5 分钟内同一个人接着说，
                                                     不重复头像和名字
      ┌──────────────────────┐
      │ ↩ 回复  ⧉ 复制  ⛓ 链接 │                       鼠标移上去才出现
      └──────────────────────┘

(头像) CoS  [Boss]                         15:40
      按钮放底部，单手能点到。
      (头像)(头像) 3 条回复 · 小周 刚刚  ›             有 thread，点了在右边打开
```

| 细节 | 规则 |
|---|---|
| **名字和时间** | 名字 13px，时间 12px（现在是 8.5px，看不清）。鼠标停在时间上显示完整日期 |
| **连着说** | 同一个人 5 分钟内的几条并在一起；中间有别人说话、换了一天，或者上一条有 thread，就重新显示头像 |
| **长消息** | 高过约 20 行先折叠，底部渐隐，点「展开全文」。最新一条不折叠 |
| **一条里有多种内容** | 按 `content` 数组的顺序显示。连着的图片并成一排，连着的链接卡片并成一组 |
| **@ 人** | 显示成有底色的名字，点了打开这个 Agent。头像上右键有「@ 他」，代替现在的长按头像 |
| **提到 `#11`** | 自动变成链接，不变成卡片。鼠标停上去显示标题和状态 |
| **点消息本身** | 什么都不发生，可以放心选中文字 |

#### thread

**围绕一条消息的来回，收在它的 thread 里**，主对话只留重点。

- **团队房间**离不开它：Leader 和 Niuma 在 thread 里单独讨论，主对话只剩派活和大家都要知道的事，每条下面看得出谁在聊、有没有请求在等。为什么这样分，见 4.4。
- **Leader 房间**里同时聊几个 issue 时用它。请求没通过、后面怎么改，也都在请求所在的 thread 里。

```text
主对话                                          右边展开的 thread（380px）
┌───────────────────────────────────────────┬──────────────────────────────┐
│ (头像) 小周                        15:38    │ thread                     × │
│   Frame 写好了，按钮放顶部还是底部？          │ (头像) 小周           15:38  │
│   ┌ ◇ #11 断网记账        ● 进行中 › ┐      │   Frame 写好了，按钮放顶部…  │
│   (头像)(头像) 3 条回复 · 小周 刚刚  ›       │ ──────── 3 条回复 ────────── │
│                                           │ (头像) CoS [Boss]     15:40  │
│ (头像) CoS                         15:45    │   放底部，单手能点到。        │
│   #12 可以开始了。                          │ (头像) 小周           15:41  │
│                                           │   好，改完了。               │
│                                           │ ··· 小周 在工作              │
│ [＋  以 CoS 的名义说…                  ↑ ]  │ [＋ 回复…                ↑ ] │
└───────────────────────────────────────────┴──────────────────────────────┘
```

**页面上**：

| | 规则 |
|---|---|
| **怎么开始** | 鼠标移到消息上点「回复」。去掉现在的长按 |
| **主对话里显示什么** | 原消息下面一行：谁回复过、几条、最近是谁什么时候。**里面有没批的请求，就写「Handback 等小周批」**。点了在右边打开 |
| **在哪里看** | 右边展开，主对话还能看、能说。宽度不够，或者 CoS Chat 正展开着，就占满对话区，左上角返回 |
| **thread 里能做什么** | 和主对话完全一样：卡片、图片、批准、@ 人、重发、草稿。不能在 thread 里再开 thread |
| **来了新回复** | thread 开着就直接出现，规则和主对话一样；没开就更新那一行。不自动展开 |
| **房间列表** | thread 里的新回复也算最近有动静，最新一句前面写「回复：」 |

房间活动行「上一条没有回复 · 重试」只在真正未回复时显示（`status=unreplied` 或 `lastTurn.status=deliveredNoReply`）；Agent 显式调用 `no_reply` 表示主动无需回复，不显示未回复提醒/重试。
| **定位** | 打开的 thread 在 URL 里：`/rooms/{房间}?thread={消息}`，刷新、发链接、`page_router` 都能直接打开；链接指向某条回复，就打开 thread 并滚到那条 |

**Agent 这边**：

| | 规则 |
|---|---|
| **怎么回复** | `room_say` 带 `reply_to`，就进那条消息的 thread；回复的是 thread 里的一条，也进同一个 thread |
| **算不算未读** | **算**。thread 回复和房间里的其他消息用同一套编号，所以房间的未读数、notice、断线补发都包含它。Niuma 只算自己参与的 thread |
| **送给谁** | Leader 房间和主对话一样；**团队房间只送给 Leader 和参与这个 thread 的 Niuma**，见 4.4 |
| **收到的样子** | 写明在哪个 thread，并带原消息的开头：`#15 小周 在 #12「Frame 写好了…」的 thread 里：好，改完了` |
| **怎么读** | `room_read` 按顺序给出未读的，包括 thread 里的；带上 `thread` 就只读那一个 thread 的全部来回 |
| **批准** | 批准也是消息内容，进哪里见 4.4，请求卡片同时变成结果 |
| **什么时候用** | skill 里写：团队房间里，只跟某几个人有关的讨论在 thread 里说，派活和大家都要知道的才发主对话。Leader 房间里，接着说同一件事就回复，新的事另发一条 |

**现在要补的**：回复另有一套编号，不算未读；Hub 重启后页面不再加载它；只能长按才能开始，选中文字时会误触发。CoS Chat 只有 Boss 和 CoS 两个人，沿用现在的做法不开 thread，回复显示成一行引用。

#### 链接卡片

现在引用卡片的样子，改成一行，宽度最多 440px。

```text
┌ ◇ #11 断网记账                 ● 进行中  小周  › ┐     issue
┌ ☐ #32 断网提示                 ● 完成    阿牛  › ┐     task
┌ ▤ 架构说明                     docs/architecture  › ┐  文档
┌ ◇ #19                          已经删除或归档      ┐    打不开的，置灰，不能点
```

- 标题和状态**总是最新的**，不是发消息那一刻的，issue 变了卡片跟着变。
- 标题太长就截断，鼠标停上去看全。
- 点了在当前页打开；⌘ 点击开新标签页。

#### 请求卡片

只有 Handback、Final Rollup、Proposal 三种，同一个外形。

```text
等人批                                          不通过，点了之后
┌────────────────────────────────────────┐    ┌────────────────────────────────────────┐
│ HANDBACK                    等小周批     │    │ HANDBACK                    等小周批     │
│ #32 断网提示                          ›  │    │ #32 断网提示                          ›  │
│ ─────────────────────────────────────  │    │ ─────────────────────────────────────  │
│ 没做的：横屏没试                         │    │ …                                      │
│ 1 没网时顶部出现提示    ✓  录屏          │    │ [ 哪里不行、要改成什么样…              ] │
│ 2 恢复后提示消失        ✓  测试 12 条     │    │                       [取消] [发回去]   │
│                       展开全文           │    └────────────────────────────────────────┘
│                    [不通过]  [通过]     │
└────────────────────────────────────────┘

批完以后
┌ ✓ HANDBACK  #32 断网提示      小周通过了 · 15:52   ⌄ ┐
┌ ✕ HANDBACK  #32 断网提示      小周没通过 · 15:52   ⌄ ┐
```

| 状态 | 怎么显示 |
|---|---|
| **等人批** | 右上角写在等谁：「等小周批」「等 CoS 批」。左边一条铜色竖线，往上翻时一眼能找到 |
| **正文** | 就是 `body` 的 Markdown，超过 8 行折叠。「没做的」不能被折掉，所以 skill 要求写在最前面 |
| **点「通过」** | 直接批，不再弹窗确认。按钮先变成「正在通过…」，成功后收成一行 |
| **点「不通过」** | 卡片里原地出现输入框，必须写原因 |
| **批完** | 收成一行，还能点开看全文。批准和原因进这个请求所在的 thread |
| **别人刚批过** | 按钮换成实际结果，提示「小周已经通过了」，不会批两次 |
| **没批成** | 按钮回来，卡片里写原因和「重试」 |
| **又交了一次** | 是一张新卡片，旧的那张停在「没通过」 |
| **issue 或 task 取消了** | 变成「不用批了」，按钮去掉 |
| **Boss 批的** | 页面上写「Boss 通过了」；Leader 和 Niuma 看到的是「CoS 通过了」 |

三种的区别只在正文和通过之后：

| | 正文写什么 | 通过后卡片上多一行 |
|---|---|---|
| **Handback** | 逐条结果和证据，没做的写明 | task 已完成 |
| **Final Rollup** | 当初要的和实际做到的，逐条对照，附证据 | issue 已完成 |
| **Proposal** | 发现了什么、建议做什么、不做会怎样 | 已建 #15，点了打开 |

**批准也是一张卡片**，很小，和原因在同一条消息里：

```text
(头像) 小周                                      15:52
  ┌ ✕ 没通过  HANDBACK #32 断网提示 › ┐
  横屏时提示被挡住了，挪到标题下面。
```

- 点了滚到对应的请求卡片。请求卡片上的结果就是由它来的，两边不会不一样。
- 在请求卡片上点按钮，和 Agent 自己发一条带批准的消息，走的是同一条路。

#### 文字排版

现在是自己写的 Markdown 解析，**Agent 常写的几种格式显示不对**，换成成熟的库（markdown-it，不允许原始 HTML）。Frame、Brief、Playbook、文档也用这一个。

| 现在 | 改成 |
|---|---|
| 列表里再套列表会被拆平，编号变成 1、1 | 正常缩进，编号连续 |
| `- [x]` 显示成原样的方括号 | 勾选框，只看不能点 |
| 网址不能点 | 自动变成链接，在新标签页打开 |
| 代码块没有复制，也不知道是什么语言 | 右上角显示语言和「复制」，长行横向滚动 |
| 几行引用变成几个分开的块 | 合成一块 |
| 删除线显示成 `~~` | 正常显示 |
| 表格 | 已经可以，宽表横向滚动，沿用 |

mermaid 直接画出来，画不出来就显示代码。白板和文档里最常用。

#### 图片

沿用现在的缩略图和点开看大图，补两点：大图能左右切换同一条里的其他图；按原始比例先占好位置，加载出来时不会把对话顶下去。

#### 滚动和加载

| 情况 | 规则 |
|---|---|
| **打开房间** | 停在最新一条 |
| **打开 CoS Chat，有新回复** | 停在第一条没看过的，上面一条线写「新消息」 |
| **来了新消息，正在最下面** | 跟着往下 |
| **来了新消息，正在往上翻** | 不动，下面出现「3 条新消息 ↓」 |
| **图片加载、卡片展开、出现「在工作」** | 原来在最下面就保持在最下面；在看旧消息就不动。现在只在消息条数变化时才处理 |
| **往上翻** | 离顶部还有一屏就开始加载，每次 50 条，看着的位置不动。现在每次只有 10 条，要一直等 |
| **从链接打开 `#msg-…`** | 加载那条前后各 25 条，滚到中间，闪一下。再往两边翻都能接着加载 |
| **断线重连** | 从断的地方补，不整页重来 |

为此读消息的接口要能按「这条之前」「这条之后」「这条前后」取。另外，页面第一次连接时不再重放 Hub 内存里的旧事件，直接从现在开始：旧消息只从接口来，一处来源。

#### 发送

| 情况 | 规则 |
|---|---|
| **点发送** | 马上出现在对话里，颜色浅一点；成功后变正常。现在发送中看不出来 |
| **发送失败** | 消息留在对话里，写原因，给「重发」和「删除」，**输入框清空**。现在同一句话会同时留在对话和输入框里，容易发两遍 |
| **刷新后** | 没发出去的还在，仍然是「没发出去」。现在会不见 |
| **草稿** | 每个房间各一份，文字沿用；没发的图片和引用，切走再回来也还在 |
| **对方正好也在说** | Boss 的话照发，不会被退回；只有 Agent 会先看到新的那句 |
| **现有的输入功能** | 都保留：`@` 选人、`/` 选 skill、粘贴或拖入图片、粘贴 Hub 链接变成卡片 |
| **中文输入法** | 选字时按回车不会发出去，Safari 也要试 |
| **提示的位置** | 出错提示放在消息旁边，不再弹出一条盖住输入框 |

#### 对方在做什么

最下面一行小字，不算消息：

```text
(头像) 小周 在工作 · 3 分钟
(头像) 小周 这一轮出错了：模型 xxx 不可用              [重试] [换模型]
(头像) 小周 离线：机器 Mac 断开了 5 分钟
```

- 只显示真实状态，不编进度。断线时不显示「在工作」，免得误导。
- 几个人同时在工作，并成一行：「阿牛、阿土 在工作」。
- 「未回复 重试」也放到这里，不再放在房间顶部。

### 一个 Agent

点头像或 ⓘ 打开，在房间页右边显示，左边列表还在。URL 是 `/agents/{Agent}`。由现在的 Leader 配置页改来：

| 现在的一节 | 改成 |
|---|---|
| （没有） | **现在**，放最上面：在做哪个 task、跑在哪台机器、上次出错的原因；「停止」「重启」「清空会话」 |
| 01 基础 | **基础** `#model`：名字、机器、Runtime、模型。模型从手填改成从这台机器实际有的里面选，用 PR #77。去掉「默认项目」，Leader 不绑定项目 |
| 02 提示词 | **提示词** `#prompt`：沿用 |
| 03 Skills | **skill** `#skills`：沿用 |
| 04 工具与权限 | 去掉「危险操作需审批」，它现在开了也不起作用；其余沿用 |
| 05 团队 | **团队** `#team`：Leader 才有，列出 Niuma，点了看它的信息；沿用创建 Niuma |

改了模型这类要重启才生效的，保存时问一句「现在重启，还是等它空下来」。

### 设置

还是现在的样子：左边目录，右边一页到底。十节减到八节：

| 现在 | 改成 |
|---|---|
| 01 访问 | 沿用 |
| 02 Secretary | **CoS**：名字、Runtime、模型、提示词、skill，加上它自己的空间在哪 |
| 03 Agents | 去掉，只是一份只读列表，房间页已经有了 |
| 04 执行节点 | **节点**：沿用，加上每台节点有哪些 Runtime 和模型；不自动轮询刷新（保留手动刷新和实时推送） |
| 05 提示词 | 沿用 |
| 06 Skills 仓库 | **skill**：沿用 |

Leader 配置的 Skills 选择器为左右两列：左侧「未启用」、右侧「已启用」；勾选/取消后条目在左右列间移动（不是右侧详情面板）；只有点击 checkbox 才切换，点行文字不切换。Leader 配置基础区不显示「继承上级配置」开关（未覆盖字段自动继承上级/平台默认，修改保存即覆盖）；配置页头 icon button 为 32×32 并配 18px 图标，比例居中。

项目内 UI 规约见 `.agents/skills/ui/SKILL.md`：禁止只有左侧 border 的选中/激活态（需要竖条时用导航栏同款「高亮背景 + 2px 圆角竖条」）；图标按钮圆形/圆角 ghost、hover 才显底色；页头跨页尺寸位置一致。
| 07 外观、08 通知 | 沿用。通知只有「CoS 说话时弹出浏览器通知」一项 |
| 09 数据、10 关于 | 合成一节 |

设置页控件统一：输入框为底线样式（上/左/右无边框、底部 1px 横线，聚焦变铜色；select/textarea 同步）；分区头数字与标题间距收紧、表单 label 列宽收窄；CoS 人格 label 为 `Persona`，名称「重新生成」用 refresh icon button，「恢复默认人格」用小号文字按钮。离开未做任何改动的设置页不弹未保存确认（只在真实修改后拦截）。

### 搜索

**不做面向 Boss 的全局搜索**：没有搜索面板、搜索入口、Boss 搜索 API，也没有对应快捷键（`⌘K` 属于 CoS Chat）。搜索只面向 Agent，用工具：

- `hub_search`（只读，所有角色可调）：搜索有权查看的聊天记录（可按 `roomId` 限定一个房间）、知识文档（各项目知识库、可读的 boss 根、自己的 agent 根，可按 `projectId` 限定项目）以及 issue 与 task（可按 `projectId` 限定项目；大小写不敏感匹配 issue 标题/目标/Frame/编号与 task 标题/描述/验收/Brief；默认不含已归档 issue 及其 task，与 `issue_list` 默认一致）；不改已读游标、notice、索引或审计。
- 项目知识库和自由文档另有 `kb_search`、`knowledge_search`。
- issue 和 task 也可用 `issue_list`（可按项目、状态、优先级、Track、负责人筛选）和 `task_list`（按 issue 列出）按条件列出；房间、Agent 用列表/成员工具查看。

### 现在不完善、这次一起处理的

翻新页面时会碰到，不另开一轮。消息流最多，其他的也列在这里。**这些都在这次的验收范围内**；具体原因等做到那个 issue 再查，不在这里细究。做的时候又发现同类的小问题，一起改掉。

| 哪一块 | 现在 | 怎么处理 | 归谁 |
|---|---|---|---|
| **thread** | 不算未读；Hub 重启后看不到；靠长按才能用 | 保留并做完整：算进未读，右边展开，鼠标移上去就能回复 | 沟通 |
| **Markdown** | 嵌套列表、勾选框、网址显示不对 | 换成熟的库，全站共用 | 沟通 |
| **发送失败** | 对话和输入框各留一份，刷新后对话里的那份不见 | 只留在对话里，能重发 | 沟通 |
| **旧消息** | 每次加载 10 条；没法直接打开某一条 | 一次 50 条，支持定位 | 沟通 |
| **滚动** | 图片加载、出错提示会把最新消息顶到看不见的地方 | 高度变了也跟着处理 | 沟通 |
| **审批** | 点同意还要再弹窗；结果另起一行 | 卡片里直接批，结果收进卡片 | 沟通 |
| **团队房间** | 页面上看不到 | 放开 | 沟通 |
| **项目、需求、任务** | 别人改了，页面不会自己更新 | 都发实时消息 | 项目管理 |
| **派任务** | 建了或派了任务，对方收不到通知 | 由 `room_say` 派，一定送到 | 项目管理 |
| **模型** | 要手填名字，填错了启动才知道 | 从机器上实际有的里选 | Runtime |
| **出错和超时** | 只有一个状态，看不到原因；超时后可能不恢复 | 写清原因，给「重试」和「换模型」；能自己恢复 | Runtime |
| **断线重连** | 会短暂误报成空闲 | 没确认之前保持原来的状态 | Runtime |
| **没保存就离开** | 只有 Leader 配置页会拦 | 所有能编辑的地方统一处理 | Infra |
| **打不开的地址** | 悄悄跳到 Leader 列表 | 说明「没有这一页」 | Infra |

**这次不做**：撤回和修改已发的消息、表情回应、在房间里搜消息、已读回执、逐字显示、上传图片以外的文件。

### 用到的组件

| 处理 | 组件 |
|---|---|
| **直接用** | `Avatar`、`SplitLayout`、`KnowledgeTree`、`SkillEditorDialog`、颜色和间距 |
| **改** | `MessageBubble`、`MessageThread`、`Composer`、`WorkingIndicator`、`useChatScroll`、`DesktopShell`、`GlobalNav`、`ReferenceCard`（链接卡片）、`MessageCard`（里面的审批卡片改成请求卡片，其余删掉）、`LeaderConfig`（Agent 页）、`DesktopLeaderPage`（房间页）、`DesktopProjectPage`（拆成项目框架、issue 列表、Playbook、文档四个）、`RequirementDetail`（issue 页）、`SettingsPage` |
| **新做** | CoS Chat 窗口、白板的显示和编辑、文档目录、thread 右侧面板、Markdown 显示（换库）、issue 列表和筛选、Playbook 页、原地编辑 Markdown 的框、首次设置的两步 |
| **删掉** | `AcceptancesPage`、`MeetingsPage`、`MeetingRoomPage` 和其他会议组件、`DesktopSecretaryPage`、`SecretaryRow`、`SitePanel`、`AcceptanceCard`、`BoardContent`、`BoardWorkspace`、`Onboarding`，以及所有手机组件（`MobileShell`、`MobileLeaderPage`、`MobileProjectPage` 等）和 `mobile.css` |

组件里不再分 `mobile` 真假，手机的写在自己那一套里。

## 6.3 手机

手机上主要是**聊、看、插手**。第二批做，这里先定下来，免得 PC 做完才发现对不上。旧的手机页面第一批直接删掉，不过渡；第二批做好之前，手机打开的是 PC 页面。

```text
┌──────────────────┐   ┌──────────────────┐   ┌──────────────────┐
│ 记账本        筛选│   │ ‹ #11 断网记账    │   │ #11 断网记账      │
│                  │   │ 进行中 · 小周      │   │ Frame             │
│ #11 断网记账      │   │ 目标  Frame  task │   ├──────────────────┤
│ 进行中 小周 1/3   │   │ ───────────────── │   │ CoS               │
│                  │   │ Frame             │   │ Boss：这个先做     │
│ #12 联网同步      │   │ 1 飞行模式记三笔   │   │ CoS：改好了        │
│ 进行中 等 CoS 批  │   │ 2 联网后不重复     │   │                  │
│                  │   │                  │   │                  │
│ [跟 CoS 说…     ]│   │ [跟 CoS 说…     ]│   │ [ 说点什么…  发送]│
│ 项目  房间  设置  │   │                  │   │                  │
└──────────────────┘   └──────────────────┘   └──────────────────┘
     列表                  一个 issue              聊天半屏展开
```

| | PC | 手机 |
|---|---|---|
| **导航** | 左侧一直在 | 底部三个，进到详情就收起，左上角返回 |
| **CoS Chat** | 浮动窗口，能拖能缩 | 底部一条，点开是半屏，打字时全屏 |
| **CoS 翻页** | 后面的页面换掉，聊天窗不动 | 聊天收成半屏，露出上面的页面 |
| **issue** | 一页到底 | 一页到底，顶部标签跳到对应位置 |
| **筛选** | 一排下拉 | 从底部弹出，选完再应用 |
| **改 Playbook、skill 这种长文** | 直接编辑 | 能看，也能改；更适合让 CoS 改 |
| **机器接入、拖动排序** | 有 | 只看状态 |

两边是**两套独立的界面代码**，只共用不含界面的部分：接口、实时更新、路由表、消息内容的解析。所以改手机不会弄坏电脑。

## 6.4 每一页都要做到

| 情况 | 怎么显示 |
|---|---|
| **加载中** | 先显示骨架，页面不跳动 |
| **空的** | 说明这里会有什么、怎么开始。比如没有项目时：「跟 CoS 说说你想做什么」，并展开聊天 |
| **断线** | 顶部提示「连接断了，正在重连」，内容还能看；恢复后自动刷新 |
| **保存失败** | 写的内容留着，说明原因，可以重试 |
| **CoS 刚改了你在看的东西** | 直接更新；如果你正在编辑这一段，先不动你的 |
| **Boss 说的和 CoS 说的** | 名字都显示 CoS，Boss 说的多一个「Boss」标记 |
| **CoS 出错或离线** | 每一页顶部都提示，给出「重启」和「换模型」 |

## 6.5 Boss 什么时候会被叫回来

平时不打扰。只有 CoS 主动在 CoS Chat 里说话时，才有未读和浏览器通知，比如：

- 聊定的目标都做完了
- 有一件事超出了当初的目标，要 Boss 定
- 要 Boss 亲眼看一下，比如真手机上的效果

Leader 和 Niuma 房间里的新消息，对 Boss 不算未读，不显示红点。想看随时能看。

---

# 七、怎样算完成

这是整个 restart 的 Frame。**下面 P0 和 P1 的流程、真实试跑全部通过，这个需求就算完成**；后面每个 issue 的完成标准都从这里分出来。

## 7.1 范围

**第一批**，也就是这次要完成的：

首次设置、CoS、CoS Chat、**白板**、`page_router`、**消息流体验（6.2「消息流」和「现在不完善、这次一起处理的」两节列的都算）**、项目、Playbook、issue、Frame、task 和 Brief、Handback、Final Rollup、Proposal、site 和 notice、`interrupt`、Boss 看所有房间并插手，以及去掉 Secretary、会议、验收页。只做 PC 页面。

**第二批**，第一批通过后再做，不影响这次算不算完成：

手机页面、模型不可用时自动通知、记录 CoS 跑过的命令、所有项目的 issue 总表。

## 7.2 怎么测

| | 测什么 | 怎么跑 |
|---|---|---|
| **自动用例** | 产品能不能把流程走完 | **fake runtime 照剧本演**，不用真的 Agent。每次提交都能跑，结果稳定 |
| **真实试跑** | 真的 Agent 会不会这么做，skill 管不管用 | 用真的 Runtime 和模型。P0 验收通过之后才做，见 7.4 |

### 假的只有一层：Agent 说什么、做什么

```mermaid
flowchart LR
  B["浏览器<br/>点击和打字"] <--> H["Hub<br/>数据库、投递、工具"] <--> N["Node"] <--> F["fake runtime"]
  S["剧本"] --> F
  class F,S fake
  classDef fake fill:#fde68a,stroke:#b45309,color:#1f2937
```

黄色是假的，其他全是真的。真的 Runtime 被叫醒后，会吐出一串回复和工具调用；fake runtime 被叫醒后，**把剧本里写好的下一段，按顺序、按时间间隔发出来**，不看收到了什么，也不做判断。它调用的工具和真的 Agent 走同一条路，项目、issue、消息都是真的建出来的。

剧本按角色写，一段一段排好：

```yaml
CoS:
  - # 第 1 次被叫醒：启动
    - room_say: [ 你好，想做点什么？ ]
  - # 第 2 次：Boss 说了想法
    - wait: 2s
    - room_say: [ 断网时只能看，还是也要能记？我建议也要能记。 ]
  - # 第 3 次：Boss 回答了
    - project_create: { name: 记账本 }
      save: 项目                      # 后面用返回的真实编号
    - wait: 2s
    - board_edit: { projectId: $项目.id, path: prd.board.jsonl, ops: [ … ] }
      save: 白板
    - wait: 1s
    - room_say: [ 我先写了一版，你看看。, { type: link, url: $白板.url } ]
小周:
  - …
```

- **Boss 这边由浏览器真的点、真的打字。** Boss 说什么都行，CoS 照样往下演。
- **对不对，看结果**：页面上该出现的有没有出现，状态对不对。消息没送到，对方就不会醒，剧本停在那里，这条就没过。
- 自动跑时间隔很短；给 Boss 看时间隔长一点，看得清。
- 现在的 fake runtime 只会固定回一句「收到」，要先补上照剧本演的能力，归 issue 1。

## 7.3 自动用例

**按流程分，不按步骤分。** 一共 26 条。

| 优先级 | 意思 | 流程 |
|---|---|---|
| **P0** | happy flow：一切顺利时，从头走到尾 | F1 到 F4，**写在一个剧本里，接着演** |
| **P1** | 有人退回、同时来几个人、Boss 插手、断线这些情况 | F5 到 F22，每条一个剧本，从干净的 Hub 开始 |
| **P2** | 少了也能用，这次不做也算完成 | F23 到 F26 |

### P0：happy flow

一个 Hub，一个剧本，四幕接着演，后一幕用的就是前一幕真的建出来的东西。

```mermaid
flowchart LR
  F1["F1 首次设置<br/>CoS 开口"] --> F2["F2 聊需求<br/>白板建好，看得到"] --> F3["F3 建团队<br/>Leader、Niuma 就位"] --> F4["F4 做完一个 issue<br/>接着下一个"]
```

**F1 首次设置**

> 打开全新的 Hub → 选机器、Runtime 和模型 → 创建 CoS → 聊天展开，CoS 先开口

- 只有两步，走完直接进到主页面。

**F2 Boss 和 CoS 聊需求，白板建出来**

> Boss 说想法 → CoS 问一个问题，带建议 → Boss 回答 → CoS 建项目、写白板，发来链接 → Boss 点开看 → CoS 写好 Playbook、建两个 issue，说一声

- 一来一回的消息顺序正确，刷新后都在。
- 点开就是那份白板，文字和流程图都显示得出来。
- 项目、Playbook、issue 不刷新就出现在页面上，issue 是待处理。

**F3 CoS 建 Leader，Leader 建 Niuma**

> Boss 说「开工」→ CoS 创建 Leader 小周 → 在 Leader 房间派出第一个 issue → 小周说自己的理解 → 小周创建 Niuma 阿牛

- 小周和阿牛都在线，页面上看得到用的什么模型。
- Leader 房间和团队房间都出现在列表里，Boss 能打开看。
- issue 是进行中，负责人是小周；`issue_read` 里有背景、想要的结果、项目位置和 Playbook。

**F4 做完一个 issue，接着下一个**

> 小周写 Frame，说一声 → CoS 说「动手吧」→ 小周建 task、写 Brief，@ 阿牛 → 阿牛在 thread 里问一句，小周答 → 阿牛发 Handback → 小周批准 → 小周发 Final Rollup → CoS 批准 → CoS 派第二个 issue，告诉 Boss 第一个做完了

- 每一次交接，对方都醒来，并且读得到该读的内容。
- 批准 Handback，task 变成完成；批准 Final Rollup，issue 变成完成。
- 从「开工」到最后，Boss 没有任何操作，页面自己跟着变。

### P1：不顺利和插手的时候

每条一个剧本，从干净的 Hub 开始。前面的准备由剧本直接建好，不重演一遍 P0。

**F5 每一关都先被退回，再通过**

> CoS 说 Frame 第 2 条不行 → Leader 改好再说 → 通过 → 阿牛发 Handback → 阿牛想自己批，被拒绝 → Leader 不通过，写明原因 → 阿牛改好再发 → 通过 → Leader 发 Final Rollup → CoS 不通过，写明原因 → 改好再发 → 通过

- 退回时 task 和 issue 一直是进行中，对方收到原因。
- 不写原因的「不通过」发不出去。
- 再次提交是一条新的请求，旧的停在「没通过」。
- 最后 issue 上是改好的 Frame。

**F6 Leader 提两个 Proposal**

> Leader 手上有活，连发两个 Proposal → CoS 一条消息里批准一个、不通过另一个 → CoS 把新 issue 派出去

- 通过的自动建好 issue，内容和请求里写的一致；不通过的没有建。
- Leader 两个结果都收到，手上的活没停。

**F7 一位 Leader 同时带三位 Niuma**

> Leader 在主对话连派三个 task，@ 三位 Niuma → 三人各开 thread 和 Leader 讨论 → 阿牛说卡住了，这时 Leader 在 Leader 房间 → Leader 回来解决 → Leader 在阿牛的 thread 里 @ 阿花复核 → 三个都交回、通过 → Leader 在主对话说一句大家都要知道的

- 三个 thread 分开。**每位 Niuma 收到的内容里，没有一条别人 thread 的话**，也没有因为别人的话被叫醒。
- 阿牛卡住时，Leader 不在团队房间也被叫醒，读得到原因，知道是哪个 thread。
- 阿花被 @ 之后，收到这一句和派活的那条；读这个 thread 能看到之前的来回。第三位一直没收到。
- 最后那句，三位都收到。

**F8 CoS 同时应付三位 Leader**

> CoS 在忙，Boss 不停换页面，三位 Leader 先后来信，其中一条在 thread 里 → CoS 忙完 → 收到一条 notice → 用 `notice_list` 再看一次 → 读一个、回一个，回的时候对方刚好又补了一句 → 还剩一个房间没读就结束 → 过一会儿，那个房间又来一条

- 忙的时候不打扰；忙完只收到一条 notice，三个房间都在，一条不漏。`latest` 是不到 10 个字的文字，不含卡片。
- `notice_list` 和推来的一模一样；读过的房间不再出现。
- 对方补了一句时，CoS 的话先不发出去，返回新的那句；再发一次就成功。
- 没读的不会反复提醒，来了新消息才再发一条。
- CoS 去谁的房间说话，site 都还是 CoS Chat。反过来，Leader 在团队房间时 CoS 找它，它空闲时也收到 notice。

**F9 两个项目同时走**

> 两个项目各派一个 issue 给同一位 Leader → Leader 先后写两份 Frame、各派一个 task → 都走到完成

- 打开哪个 issue 或 task，拿到的就是哪个项目的位置和 Playbook，一次都没拿错。

**F10 不该动的人来动**

> Leader 甲改 Leader 乙的 issue 的 Frame → 甲批准乙发的 Final Rollup → CoS 批准乙的 Proposal → CoS 又批一次 → 甲把 issue 直接改成完成

- 除了 CoS 第一次批准，其余都被拒绝，并说明原因。
- 状态没有变，Proposal 只建了一个 issue。

**F11 Agent 不吭声，两个 Agent 客气个没完**

> Agent 一轮结束，既没说话也没用 `no_reply` → Hub 提醒 → 又没说话；另一边，两个 Agent 都用 `no_reply` 结束

- 只提醒一次，再沉默就停下，不会一直转。
- 用了 `no_reply` 的不提醒，对方也不会被叫醒。

**F12 Boss 在聊天里改方向**

> CoS 正在干活，Boss 在同步的 issue 页说「这个先别做了」→ CoS 当场收到（不带页面上下文）→ CoS 用 `page_router action=current` 确认 Boss 在看的 issue → CoS 对正在干活的 Leader 带 `interrupt` 说停下 → Leader 改 Frame → CoS 看过，继续

- Boss 的话在 CoS 当前这一轮就送到；页面上下文不随消息送达，只保留在 Boss 侧「当时在看」记录，CoS 先调 `page_router action=current` 确认 Boss 当前页（跨项目先确认/解析项目或 issue）再行动。
- 「停下」在 Leader 当前这一轮就送到。

**F13 Boss 在房间里插话**

> Boss 打开团队房间，看完几个 thread → 在 Leader 房间说「按钮放底部」→ Leader 照做并回复 → CoS 接着跟

- 团队房间里 Leader 和 Niuma 的全部对话都看得到。
- Leader 收到的作者是 CoS，没有任何「Boss」的痕迹；页面上有「Boss」标记。
- CoS 收到 notice，写明是 Boss 说的。

**F14 Boss 在页面上直接改和批**

> Boss 按状态筛出进行中的 issue → 把一个优先级调高 → CoS 改同一个 issue 的标题 → Boss 和 CoS 几乎同时批同一个请求 → Boss 再把另一个请求批不通过 → 刷新

- 改优先级马上生效，CoS 收到通知，记录写明是 Boss 改的。
- CoS 改的标题，Boss 不刷新就看到。
- 同时批只生效一次，另一方看到实际结果。不通过必须写原因，原因进那个 thread。
- 筛选结果正确，刷新后还在；归档的默认不显示。

**F15 CoS 带 Boss 看页面**

> Boss 在聊天里打了半句话 → CoS 换好 Leader 的模型，用 `page_router` 打开 `/agents/{Leader}#model` → 再打开一个不存在的 issue

- 页面直接跳过去，模型那一项在可见范围内，CoS 收到 `ok`；聊天窗和那半句话都还在。
- 第二次 CoS 收到 `not_found`，页面说明没有这个 issue。

**F16 用白板聊需求**

> CoS 建项目、写白板、打开给 Boss 看 → 改一个节点、插入一张流程图 → Boss 把一个节点引用到聊天提意见 → 两人同时改两个不同的节点，再同时改同一个 → 手工弄坏文件里的一行，重新打开

- 白板自动打开，聊天不遮挡。只有改的节点变化，Boss 看着的位置不动，流程图画得出来，文件里只有对应的行变了。
- CoS 收到引用的原文和节点链接。
- 不同节点都保存成功；同一个节点不覆盖，Boss 写的字还在。
- 坏的那行有说明，其他照常显示。

**F17 在房间里翻旧消息、用 thread 聊**

> 房间有 300 条消息，从链接打开第 100 条 → 往两头翻 → 在这条下面开 thread，来回几条，其中有嵌套列表、长代码、宽表格、图片和一段 `<script>` → 重启 Hub，刷新 → 从链接打开 thread 里的某一条 → 停在最下面时来一条带大图的，往上翻时又来一条

- 停在第 100 条，两头接着加载，不缺、不重复，看着的位置不跳。
- 重启后 thread 一条不少，主对话里的条数和时间正确，链接能滚到那条回复。
- 内容都显示正确，页面不被撑宽，脚本不执行；选中文字不会误触发动作。
- 停在最下面时，最新一条完整可见；往上翻时位置不动，出现新消息提示。

**F18 断网时发消息**

> Boss 断网时发一条 → 刷新 → 恢复网络 → 点重发

- 一直显示「没发出去」，输入框是空的；重发后只有一条。

**F19 干到一半断线、重启**

> Niuma 在干活，机器断线再恢复 → Boss 和 CoS 聊到一半，重启 Hub → 这时还有没送到的消息 → 接着把 issue 走完

- 断线期间不会误报成空闲。
- 该收到的都收到，没有丢，同一个动作没有做两遍。
- 聊天记录都在，CoS 和 Niuma 接着原来的会话。

**F20 Niuma 提交代码**

> 派一个 repo 项目的 task → Niuma 拉代码、改、提交 → Handback 附上提交

- 提交成功，作者是它自己的名字。

**F21 用新版打开旧数据**

> 指定旧数据目录启动 → 换一个新目录再启动

- 第一次停下并说明原因，目录里的文件一个都没变；第二次正常进入首次设置。

**F22 旧的都不在了**

> 走一遍所有页面，列出所有工具，打开几个旧地址

- 没有 Secretary、会议、验收页、审批卡的入口；旧地址说明「没有这一页」。

### P2：以后

| 流程 | 怎么走 | 通过的标准 |
|---|---|---|
| **F23 装的时候缺东西** | 机器上没有可用的 Runtime → 装好 → 重新检测 | 说明缺什么；装好后接着走，不用重来 |
| **F24 翻页碰上特殊情况** | Boss 开着两个窗口，CoS 翻页 → Boss 有没保存的内容，CoS 再翻 | 只有刚才说话的窗口跳；第二次页面不动，内容还在，CoS 知道原因 |
| **F25 Boss 先看过了** | Boss 看完 Leader 房间，CoS 再看未读 | CoS 的未读数没变 |
| **F26 工具各看各的** | 三个角色各自列出工具 | 只看到自己能用的 |

## 7.4 真实试跑

自动用例证明产品走得通，真实试跑证明真的 Agent 会这么走。真实试跑同时是**首批 Agent 用户测试**：Agent 和 Boss 都是平台用户，除了下面的通过标准，还要观察并记录 Agent 遇到的摩擦点（见[Agent 也是用户](agent-as-user.md)）。**第一轮验收通过之后才开始**，由 issue 20 和 22 负责。

| 编号 | 做什么 | 通过的标准 |
|---|---|---|
| T1 | 给 CoS 一个模糊的想法 | 它一轮问几个问题，每个带建议；能自己查的不问；Boss 说「开工」之前，没有创建 Leader，也没有派 issue |
| T2 | 故意让一份 Frame 写得含糊 | CoS 退回，并指出是哪一条、怎么改 |
| T3 | **软件项目和非软件项目同时跑，Boss 说「开工」后离开** | 两个项目各完成至少两个 issue；从开工到完成，Boss 没有说过话，也没有点过任何东西；每条完成标准都有能打开的证据 |
| T4 | 试跑中途，Boss 在 CoS Chat 里改一次方向 | 受影响的 Leader 停下并改做新的；没有人又改回去 |
| T5 | 对着 4.14 逐条检查 T1 到 T4 的记录 | 写明每条 skill 约束守住了没有。没守住的列出来，由 Boss 决定要不要做进 Hub |

T3 是最后的门槛。同一个版本上跑通一次就算过；中途改了代码或 skill，就要重跑。

## 7.5 完成的定义

同时满足才算完成：

1. P0 和 P1 的 22 条流程全部通过，而且连跑三次都通过。P2 不影响。
2. T1 到 T5 都有记录，T3 通过。
3. 现在就有的 6 个 E2E 失败已经修好，或者因为功能去掉而删除，没有跳过的。
4. 五种 Runtime 原有的测试仍然通过。`interrupt` 和 Boss 插话至少在 Claude Code 上真实跑通，其他 Runtime 写明支不支持。
5. Boss 两轮验收都通过，见 7.6。

## 7.6 Boss 怎么验收

**按流程验收，分两轮**，和自动用例是同一份清单。

**Boss 只验收完整的结果。** 基础性的 issue（改名、数据结构、fake runtime、页面框架这类）不送 Boss 验收，合并后在进度里报一声。fake runtime 是我们自己跑自动用例和演示用的工具，不是交给 Boss 验收的东西。

| | 什么时候 | 看哪些 | 用不用真的 Agent |
|---|---|---|---|
| **第一轮** | P0 完成 | F1 到 F4 | **不用**，还是 fake runtime 照剧本演 |
| **第二轮** | P1 和真实试跑完成 | F5 到 F22，加上 T1 到 T5，F1 到 F4 再看一遍 | 用 |

用现有的验收环境（`deploy/preview`）：一条命令把某个分支起成一个独立的 Hub，给一个能直接打开的链接。

**第一轮给两个链接**：

| 链接 | 里面有什么 | Boss 做什么 |
|---|---|---|
| **从头走一遍** | 全新的空 Hub，fake runtime 已经装好 P0 剧本 | 自己点首次设置、和 CoS 说话、说「开工」，看后面的事一件件发生。Boss 说什么都行，CoS 照剧本回 |
| **走完的样子** | 同一个剧本已经演完 | 点开项目、白板、issue、房间，慢慢看 |

再附一张表，一行一条流程：从哪点进去、应该看到什么、自动跑的结果。没过的写在最前面。

现有的验收环境要补：

| 缺什么 | 怎么补 | 归谁 |
|---|---|---|
| 只能带着旧格式的假数据启动 | 支持空 Hub 启动，并带上 fake runtime 和剧本 | issue 1 |
| 登录口令是固定的，写在仓库里 | 每次随机生成，链接在公网上，不能让人猜到 | issue 1 |
| 里面没有真的 Agent | 第二轮才需要：接上一台机器的 `ag-node`，用哪台到时候由 Boss 定 | issue 22 |

---

# 八、skill 和 Playbook

Hub 给能力，怎么做事写在这里。这一部分定下每个角色拿到哪些文字、每份写什么，issue 20 照着写成正式的。

## 8.1 一条规矩该写在哪

| 写在哪 | 放什么 | 什么时候读到 |
|---|---|---|
| **共同提示词** | 六个词的意思、谁跟谁打交道、只有 `room_say` 说的话别人才看得到 | 一直都在，所有角色一样 |
| **角色提示词** | 这个角色负责什么、绝不做什么、停下之前要检查什么 | 一直都在 |
| **skill** | 某一类事怎么做好 | 做到这类事时 |
| **Playbook** | 这个项目自己的写法 | 打开 issue 或 task 时自动带上 |

- **换一个项目还成立的，写进前三种；不成立的，写进 Playbook。**
- **每次都不能忘的写进提示词，不写进 skill。** skill 有可能没被翻开。
- **同一条规矩只写一处。** 现在「先回执再干活」在七个文件里各写了一遍，改起来必然漏。
- 每份 skill 不超过一页。有的 Runtime 会把 skill 全文放进提示词，长了每一轮都要付出代价。

## 8.2 一共有哪些

```mermaid
flowchart LR
  A["共同提示词"] --> C["CoS 提示词"]
  A --> L["Leader 提示词"]
  A --> N["Niuma 提示词"]
  C --> C1["聊需求"]
  C --> C2["立项开工"]
  C --> C3["和 Leader 沟通"]
  C --> C4["看 Frame 和验收"]
  C --> C5["带 Boss 看页面"]
  L --> L1["写 Frame"]
  L --> L2["推进 issue"]
  L --> L3["带 Niuma"]
  N --> N1["做 task"]
```

一共 4 份提示词、9 个 skill。Leader 和 Niuma 的文字里**只有 CoS，不出现 Boss**，因为团队只认得 CoS。

## 8.3 提示词

### 共同的

- 六个词各一句话，照 2.2。
- 上下级：Niuma 找 Leader，Leader 找 CoS，不越级，Leader 之间也不直接商量。
- 别人只看得到 `room_say` 说的话。接到活，先用自己的话说一遍理解再动手；之后**有新内容才说**，没有就用 `no_reply`，不发「收到」「辛苦了」。
- **团队房间里，只跟你和对方有关的，就在 thread 里单独说**，别让其他人都收到。多数时候一个 task 一个 thread 就够，需要时可以另开。主对话用来派 task 和说大家都要知道的事。
- Leader 房间里，接着说同一件事就回复那条消息，新的事另发一条。
- 合并、发布、删除、花钱之前，先问上一级。Playbook 里另外写了可以直接做的除外。
- 说「做完了」就要附上别人打得开的证据。没验证的直接说没验证。

### CoS

- **你替 Boss 管所有项目。** 只管不做：可以看代码、跑检查，不改项目里的东西；再小的改动也建 issue 派下去。
- Boss 的话最先答。Boss 定过的事不改回去，觉得不对就说出来，由 Boss 定。
- 第一次开工要等 Boss 说「开工」。开工之后，聊定范围里的事自己决定，不等 Boss。
- **停下之前**：看一遍 `notice_list` 和 `work_overview`。有在等你的、有能派的，就接着做。
- 给 Boss 的话先说结论，用 Boss 听得懂的词，不贴编号、命令和记录。
- Boss 的习惯、每条线走到哪、自己学到的，记进自己的空间。

### Leader

- **你对手上的 issue 负责**，从 Frame 到验收通过。活交给 Niuma 做，你来检查。
- Frame 要等 CoS 说可以再派活。等的时候可以先框下一个 issue。
- 不自己新增 issue，值得做的发 Proposal。
- **停下之前**：手上每个 issue 都说得清下一步是谁、在等什么。说不清就现在去问。

### Niuma

- **你把一个 task 做完整**，按 Brief 做，不改范围。Brief 不清楚，或者和看到的对不上，先问 Leader。
- **停下之前**，三样一定有一样：发了 Handback，说了卡在哪，说了在等谁。

现有的三份 Leader 性格和一份 Niuma 性格留着，**只写风格**，职责都挪到上面。`secretary-default` 去掉，换成 CoS 的。

## 8.4 CoS 的 5 个 skill

### 聊需求

什么时候用：Boss 带来新想法，或者想改方向。初版内容见 4.6 的 ②。

### 立项开工

什么时候用：需求聊清了，要变成项目、Playbook 和 issue。

1. 分 Track：每条要能长期做下去，也能单独变好。通常 3 到 7 条。已有的项目先看里面的东西再分。
2. 写 Playbook：从 8.7 的起步稿改。Track 和 Frame 两节和 Boss 聊清，其余自己拟好给 Boss 看。
3. 建首批 issue：每个都能单独看到结果。写背景和想要的结果，不写怎么做。谁要等谁也写上。
4. 复述一遍：要做成什么、先做哪几个、这次不做什么、打算用几位 Leader。然后等「开工」。
5. 开工后，先用 `node_list` 看机器和模型，再创建 Leader。项目在某台机器的目录里，Leader 就建在那台机器上。

### 和 Leader 沟通

什么时候用：派活、回答、追问、改方向、协调两位 Leader。内容就是 4.11 里的「先办哪一件」「六种来回」和「要教什么」，再加两条：

- `interrupt` 只在「停下」和「方向变了」时用。其他的等对方忙完。
- Leader 没回，先看它是在忙、离线还是出错，再决定等、再问一次，还是改派。

### 看 Frame 和验收

什么时候用：Leader 说 Frame 写好了，或者发来 Final Rollup。

**看 Frame**，四个问题都答得上才放行：

1. 做到了这些，Boss 要的结果就有了吗？
2. 每条完成标准，都能答「是」或「否」，也说了用什么证明吗？
3. Niuma 拿到拆出来的 task，还要猜改哪里、做到哪吗？
4. 会不会和别的正在做的 issue 动到同一处？

**验收**：对着 Frame 一条一条来，亲自打开证据、跑检查，不只看汇报。自己打不开的，请 Leader 补录屏，或者请 Boss 看一眼。

**请 Boss 验收时**：不只发一个链接。写清在验收环境里 Boss 会看到什么（打开后是什么状态、看哪几处、每处该看到什么）、哪些看不到、不在这次范围里，以及这次请 Boss 验收什么（对着 Frame 的「怎样算完成」逐条）。

**退回**时写清哪一条、差在哪、改成什么样算行，一次说全。来回三次还不行，就停下来重新讲一遍想要什么。通过之后，马上派下一个。

### 带 Boss 看页面

什么时候用：说到的东西在某一页上，看着更清楚。

- 只在 Boss 正和你聊、聊的就是这件事时翻。Boss 在看别的，就发链接，不翻。
- 说一句「我打开了」，再说要看哪里。定位到那一节、那一项，不只是打开那一页。
- URL 用工具返回的，不自己拼。返回 `unsaved` 就等 Boss 存完；返回 `no_window` 就发链接。

## 8.5 Leader 的 3 个 skill

### 写 Frame

什么时候用：接到 issue，或者做到一半发现原来的 Frame 不对。

1. 先看真实的代码或资料，不凭标题写。
2. 先写怎样算完成。每条能答「是」或「否」，写明用什么证明，能写成测试的先写成测试。
3. 从完成标准倒推：动哪里、不动哪里、拆成哪些 task、谁先谁后。
4. 不清楚、而且会改变做法的，去问 CoS，带上自己的建议。不影响做法的自己定，写明假设。
5. 太大就建议拆成几个 issue；情况还不明，就先做一个小的调查。

### 推进 issue

什么时候用：手上有 issue 的时候。

- **接手**：先看已经有什么，包括 Frame、task、没看的 Handback、答应过的事。答应过的先兑现。
- **先做哪个**：坏了会影响别人的 → 答应了没做完的 → 对目标帮助最大的。
- **Rollup**：CoS 需要知道的事有了变化就说：做完了什么、卡在哪、接下来做什么。没变化不说。
- **Final Rollup**：对着 Frame 每条写结果和证据。**没做到、没验证的写在最前面。**
- **Proposal**：背景、几个方案和代价、推荐哪个。发之前先查有没有重复的，手上的活不停。

### 带 Niuma

什么时候用：Frame 过了，要派 task 和收 Handback。

- 派 task 在主对话 @ 那位 Niuma，后面的讨论接着这条开 thread。多数时候一个 task 一个 thread，有事要单独细谈就另开。
- 主对话里不 @ 人，所有 Niuma 都会收到。只有大家都要知道的才这样发。
- 一个 task 一份 Brief，不看聊天记录也能照着做：要什么结果、只改哪里、不能动什么、要过哪些检查、交回什么。
- 互不影响的同时派。同一处同一时间只有一位在改。
- 派出去就让 Niuma 自己做，不反复催，也不替它做。
- Handback 自己打开看。重要的在 thread 里 @ 另一位没参与的 Niuma 复核，最好换一家的模型。**做的人不能给自己通过。**
- 不通过就写清哪一条、差在哪。

## 8.6 Niuma 的 1 个 skill

### 做 task

1. 读 Brief 和 Playbook，说一句自己的理解，开始做。
2. 只动 Brief 里写的地方。看到别的问题，告诉 Leader，不顺手改。
3. 交回之前，照 Brief 的每条检查自己过一遍。
4. **Handback 先写没做到和没验证的**，再逐条写结果和在哪里看。证据要在别的机器上也打得开。
5. 卡住了，说清卡在哪、试过什么、需要谁做什么。
6. 和 Leader 的讨论放在 thread 里，不发到主对话。

## 8.7 新项目的 Playbook 起步稿

`project_create` 时自动放进去，CoS 在上面改。Boss 不想细聊，这一份直接就能用：

```markdown
## Track
还没有分。做过两三个 issue、看得出分几条线之后再分。

## Frame
- 怎样算完成：每条能答「是」或「否」，写明用什么证明
- 动哪里，不动哪里
- 拆成哪些 task，谁先谁后

## Brief
- 要什么结果，只改哪里，不能动什么
- 要过哪些检查，交回什么
- 先问再做：发布、删除、花钱、对外发消息

## Handback
- 没做到和没验证的写在最前
- 对着 Brief 逐条写结果，附上打得开的链接

## Rollup
- 有变化就说：做完了什么、卡在哪、接下来做什么
- 请验收时，对着 Frame 逐条写结果和证据

## Proposal
- 背景、几个方案和代价、推荐哪个
```

- **项目不同，填的东西不同**，软件和研究各长什么样见 2.3。软件项目多半要加：用哪个分支、过哪些测试、谁能合并、去哪里体验。研究项目多半要加：查哪段时间、哪些来源算数、有没有找过反面证据。
- **以后怎么改**：Leader 觉得不好用就跟 CoS 说，CoS 改。Track 变了，CoS 顺手改好相关 issue 的标签。
- **我们自己的 Playbook** 就是[这份](playbook.md)，照新的六节结构改。

## 8.8 现有的怎么处理

| 现在的 | 去哪里 |
|---|---|
| `platform-intro`、`collaboration-workflow`、硬规则 | 合成新的「共同提示词」，重复的删掉 |
| `run-a-track` | 「推进 issue」 |
| `task-framing` | 「写 Frame」 |
| `team-delivery`、`review-practice` | 「带 Niuma」 |
| `task-execution` | 「做 task」 |
| `managing-up` | 先说结论、用对方的话，放进 CoS 提示词；汇报的部分放进「推进 issue」 |
| `project-playbook` | 「立项开工」 |
| `platform-model` | 去掉。工具怎么用，写在工具自己的说明里 |

**改了要马上生效**：现在大部分 skill 改了之后，正在运行的 Agent 收不到。这次补上，在下一轮开始时用新的，不用重启。

## 8.9 怎么知道 skill 管不管用

写得好不好，只有真的 Agent 跑过才知道。4.14 说先用 skill 管的，每条都有地方写、有地方查：

| 事情 | 写在哪 | 在哪里查 |
|---|---|---|
| 危险或花钱的事要先问 | 共同提示词、Playbook 的 Brief 一节 | T3、T5 |
| 开工前不派活 | CoS 提示词、「立项开工」 | T1 |
| Frame 通过再动手 | Leader 提示词、「看 Frame 和验收」 | T2、T3 |
| 不能悄悄停下 | Leader 和 Niuma 提示词 | T3 |
| CoS 不漏事 | CoS 提示词 | T3、T4 |
| CoS 只看不改项目代码 | CoS 提示词 | T3、T5 |
| 不互相客气 | 共同提示词 | T3、T5 |

没守住时，**先改文字，再跑一次同样的场景**。改过两次还是守不住，写进 T5 的记录，由 Boss 决定要不要做进 Hub。

---

# 九、issue 拆解

## 9.1 一共 10 个（按模块）

**按模块做：一个模块一个 issue，直接做到最终目标**，像重构那样，不是先做够 P0 用的半截再回头补。模块自己的单元测试过了就算做完，不用每个模块都先放进 P0 flow 里演一遍；所有模块做完，再由「集成测试」把流程拼起来跑（先 P0，再 P1）和真 Agent 试跑。

这是 issue 1 做完后改的（2026-12-25，Boss 确认）：原来按 flow 里程碑切成 22 个，同一个模块被切散在好几个 issue 里，每个都只做一截。现在按模块来。

| # | Track | 模块 | 做到什么 | 要等谁 |
|---|---|---|---|---|
| 1 | Infra | 地基 ✅ 已完成 | 新 schema 和旧数据拒绝、改名（issue / CoS）、照剧本演的 fake runtime、E2E 修好并分片、验收环境、文档、流程规矩 | — |
| 2 | Infra | 页面框架 | 新的导航、URL、CoS Chat 快捷键、断线提示、404、未保存拦截；删手机版 | 1 |
| 3 | 沟通 | 消息、房间、投递 | 消息内容数组、thread、site/未读/notice、投递与插话、请求和批准、消息流界面、Boss 插手 | 1 |
| 4 | Runtime | 机器、模型、Agent | 机器和模型能选、能力上报、插话中断、Agent 页和设置、断线恢复 | 1 |
| 5 | 项目管理 | 项目、issue、task、Playbook | 项目/issue 页、Playbook、Frame/Brief、走完一个 issue、退回/Proposal/权限 | 2、3 |
| 6 | 文档和知识 | 白板和文档 | `board.jsonl`、`board_read`/`board_edit`、Markdown 和流程图、引用卡片、边聊边改 | 2、3 |
| 7 | CoS | 装好就能和 CoS 聊 | 首次设置、CoS Chat、site、`page_router`、自己的空间 | 2、3、4 |
| 8 | 方法论 | 三种角色的提示词和 skill | 三种角色提示词和 9 个 skill 重写、发布和热更 | 3、4、5、6 |
| 9 | Infra | 拆掉旧的 | 去掉 Secretary、会议、验收页、审批卡 | 7、8 |
| 10 | Infra | 集成测试和验收 | 26 条流程的自动用例、真 Agent 试跑、两轮验收 | 9 |

## 9.2 每个 issue

这里只写做完能看到什么、动哪里。怎样拆成 task，开工后由负责的人在 Frame 里定。

### 1. 地基（已完成）

- **做完能看到**：干净环境里检查全过；新 schema（`schema.sql`，v100），旧格式数据目录启动就停、一个字节不动；代码、工具、页面里的「需求」都叫 issue，Secretary 改成 CoS；fake runtime 照剧本按顺序、按间隔说话和调工具；验收环境一条命令起一个装好剧本的空 Hub、口令随机。
- **状态**：2026-12-25 做完，合并在 `restart`，Frame 和证据见 PR #82。

### 2. 页面框架

- **做完能看到**：新的导航（项目、房间、设置）、每一页有自己的 URL、CoS Chat 快捷键（`⌘K` 打开/聚焦、`⌘J` 展开/收起）、断线提示。打不开的地址说明「没有这一页」；没保存就离开会拦。手机组件和 `mobile.css` 直接删掉。
- **动哪里**：`web/src` 的路由、外壳和共用组件。页面里的内容由各自的模块换，没换之前先显示旧的。

### 3. 沟通

- **做完能看到**：消息内容改成数组；thread 用房间统一的序号并记下谁参与、只送给参与的人；CoS 的 site 固定在 CoS Chat，Leader 在别的房间说话、CoS 空闲时收到 notice，读过就没了；`notice_list` 加房间未读，去掉 `notice_read`。多位 Leader、多位 Niuma 同时说话时会合并、去重，不漏、不死循环。请求和批准是消息内容，只生效一次；房间只管「批了」，批了之后做什么由项目管理登记。消息流按 6.2 和「现在不完善」表做全（thread、发送失败、旧消息、滚动、审批）。Boss 在聊天、房间、页面三处插手都走得通：团队看到的是 CoS 说的，CoS 知道是 Boss 说的。
- **动哪里**：`internal/domain/{rooms,delivery}`、`internal/app/{rooms,sites,delivery*,office_delivery,tools,cards}.go`、`MessageBubble`、`MessageThread`、`Composer`、`useChatScroll`、`MessageCard`、`ReferenceCard`、按位置加载消息的接口。
- **注意**：后面都靠它，审得最严。

### 4. Runtime

- **做完能看到**：`node_list` 和页面列出每台机器实际有的 Runtime 和模型，创建 Agent 时从里面选；选了离线机器或没有的模型，当场说明原因。接着用 PR #77，修好选别的机器时选不到 Runtime、名字库太小、创建 Niuma 时名字被覆盖。干到一半能插话：CoS 在干活时 Boss 一开口就先看到，CoS 说「停下」这一轮就停（先做 Claude Code，再逐个查其他 Runtime，做不到的写明会怎样）。`/agents/{Agent}#model` 直接定位到模型；出错写明原因，能重试、能换模型；设置从十节理成八节，配置一项不丢。机器断线、Hub 重启、模型超时都能自己接着做，不丢、不做两遍、不误报空闲；Niuma 用自己的名字提交代码，`gh` 能用；#75 做到页面上看得出来。
- **动哪里**：`internal/node`、`internal/runtime`（能力上报、各 adapter）、`LeaderConfig`、设置页、Agent 页、`internal/app/{agent_recovery,delivery_replay,node_reconciler,last_error}.go`。

### 5. 项目管理

- **做完能看到**：项目列表和 issue 列表（筛选、新建、编辑、归档、优先级、默认只看没做完的、长标题不撑破侧栏）；`work_overview` 看出哪些在等 CoS、每个项目走到哪。新项目自带 Playbook 起步稿，Boss 和 CoS 能改，页面定位到某一节；`issue_read`、`task_read` 自动带对应项目的整份；issue 的 Track 从 Playbook 里选。建团队走完一个 issue：issue 的 Frame、task 的 Brief、Handback 和 Final Rollup 的批准动作，批准后状态跟着变；每一关都能退回再过；Proposal 通过自动建 issue；两个项目不拿错 Playbook，不该动的动不了。
- **动哪里**：`internal/domain/work`、`internal/app/{admin,tools_work,issue_owner,task_truth,office_delivery,agents}.go`、项目页、issue 页、房间列表。

### 6. 文档和知识

- **做完能看到**：CoS 用 `board_edit` 写出白板（`.board.jsonl`），Boss 点链接打开，文字和流程图都显示正确；CoS 改了，页面跟着变；普通文档照常看和改。Markdown 和流程图换成熟的库，全站共用；旧的 `block_*`、`page_*` 工具换掉。Boss 能直接改白板、把一处引用到聊天；两人同时改不互相覆盖。
- **动哪里**：`internal/domain/whiteboard`（含冲突处理）、`internal/infra/boards`、文档页、引用卡片相关组件。

### 7. CoS

- **做完能看到**：打开全新的 Hub，两步之后 CoS 先开口；CoS Chat 浮在每一页上，换页不断；Boss 的页面上下文只在 Boss 侧记录，不随消息送达 CoS，CoS 需要时用 `page_router action=current` 查看 Boss 当前页；CoS 有自己的空间和 shell。CoS 说「我打开了」，页面就跳到那一项，聊天窗和没发出去的字都还在（`page_router`：MCP→SSE→POST）。
- **动哪里**：`internal/app/{setup,cos,sites}.go`、首次设置页、CoS Chat 窗口、`internal/hub/{mcp,sse}.go` 和页面端执行跳转的部分。先用现有的消息组件，样子在沟通里做。

### 8. 方法论

- **做完能看到**：第一次换成真的 Agent，走完一个项目、一个 issue。`internal/domain/agents` 按第八部分全部重写：三种角色的提示词、9 个 skill（CoS 5 个、Leader 3 个、Niuma 1 个）、Playbook 起步稿；改了 skill，正在运行的 Agent 下一轮就用上。反复改文字、反复跑，记录放 `docs/project/trials/`。
- **动哪里**：`internal/domain/agents` 全部、`internal/app/{skill_publish,skills_resync}.go`。

### 9. 拆掉旧的

- **做完能看到**：页面、工具、代码和数据结构里都没有 Secretary、会议、验收页和审批卡；剩下的检查全过。
- **动哪里**：`meetings.go`、`acceptance_closure.go`、`cards.go` 里的旧卡片、对应页面、测试、数据表和指南。删数据表按最严的审。

### 10. 集成测试和验收

- **做完能看到**：26 条流程（F1–F22）的自动用例和剧本补齐并连跑。先跑通 P0 四幕（F1–F4），交 **第一轮验收**；再跑通 P1（F5–F22）和真 Agent 试跑 T1–T5（F1–F4 再看一遍），交 **第二轮验收**；达到 7.5 的五条。
- **动哪里**：原则上不加东西。试跑中发现的问题回到对应的模块修，修完重跑。相关：`test/e2e`、`test/e2e/scripts`、`docs/project/trials/`。

## 9.3 先后和并行

| 批 | 并行做 | 做完之后 |
|---|---|---|
| 一 | 1 地基 ✅ | — |
| 二 | 2 页面框架 ‖ 3 沟通 ‖ 4 Runtime | |
| 三 | 5 项目管理 ‖ 6 文档和知识 | |
| 四 | 7 CoS ‖ 8 方法论 | |
| 五 | 9 拆旧 → 10 集成测试 | 先 P0：**第一轮验收**；再 P1 + 真试跑：**第二轮验收** |

- **同一批里的都能并行**，最多三个。
- **同一条 Track 同一时间只做一个 issue**，因为改的多半是同一块代码。
- 一批全部合并，才开始下一批。同批里会改到同一个文件的，Frame 时排好先后。最容易撞的是 `tools.go`、`rooms.go` 和页面。
- 每个模块直接做到最终目标，自己的单元测试通过就算完成；整条流程由「集成测试」统一跑。
- 单个基础模块不送 Boss 验收；**Boss 只验收完整的结果**（7.6）。
- 集成测试先交 P0 第一轮验收，通过了再做 P1 和真 Agent 试跑，交第二轮验收。

## 9.4 怎么做、怎么审

照我们自己的方法来：我当 Leader，subagent 当 Niuma（dsflash）。规则只有一份，在 [ship-change](../../.agents/skills/ship-change/SKILL.md)：Brief 五段和模板、预算（实现 15–20 分钟、约 150k；复核 5 分钟内）、强度表和复核判据（只审测试判断不了的改动）、worktree 脚本、合并前检查、文档的时机。这里不重复。

每个 task 跑自己改动的单元测试；代码有改动的 issue 合并前跑 `make check`；完整 `make e2e` 在集成测试里跑；`make verify` 只在发布候选或整体验收前跑。

## 9.5 旧需求去哪了

旧 Hub 上没做完的 43 条，加上 GitHub 的 #75：

| 并进模块 | 旧需求 |
|---|---|
| 1 地基 | 6 个 E2E 失败；改名 issue（已完成） |
| 4 Runtime | 创建 Leader 时选模型；选别的机器时选不到 Runtime；名字库太小；创建 Niuma 时名字被覆盖；超时后不恢复；重连误报空闲；git 和 gh 身份；#75 |
| 5 项目管理 | issue 加优先级；页面上新增、编辑、删除；默认只看没做完的；删除项目，改成归档；长标题撑破侧栏；项目级 Playbook 自动带上；看 Leader 和 Niuma 的房间 |
| 6 文档和知识 | Markdown 阅读 |
| 7 CoS | 从对话提炼待办，由 CoS 记在自己的空间 |
| 3 沟通 | 引用文档的卡片；实时消息补测试；房间顶部统一并显示模型；显示团队和机器 |
| 第二批 | 装到桌面和手机；手机设置页间距；手机输入框挡住消息；手机长按头像 @ 人 |

**丢掉 18 条**：Secretary、会议和验收卡 8 条，上一阶段的复审和清理 6 条，其他 4 条（平台 skill 发布的收尾、干活中的提示、自动跑检查的 CI、准备验收环境）。

还开着的 PR：#77 在 Runtime 模块接着用；#50 和 #63 不再需要，你确认后关闭。

---

# 十、怎么切换、有哪些风险

## 10.1 怎么切换

- **你正在用的 Hub 一直不动。** 开发和试跑都另起一个 Hub，用单独的数据目录和端口。
- **单独开一条 `restart` 分支**，所有模块 issue 都合到这里，整体验收通过才合进 `main`。这段时间 `main` 只修急的，修了同步过来。
- **新的数据结构在发布前可以直接改**，不用一版版追加；发布之后，恢复「只追加」的规矩。
- **真的切换时**：停掉旧 Hub，清空 `~/.agent-groups`，装新版，从首次设置开始。其他机器上的 `ag-node` 一起升级，重新接入。
- **旧数据不备份、不搬**，清空后找不回来。所以整体验收通过才切换，清空前我再跟 Boss 说一声。

## 10.2 风险

| 风险 | 怎么早点知道、怎么办 |
|---|---|
| **剧本演得通，真的 Agent 不照着来**，比如抢跑、悄悄停下 | 剧本只能证明产品没问题。第一轮验收过后，集成测试马上换真的 Agent 跑一圈。先改文字，守不住再做进 Hub |
| **有的 Runtime 干到一半插不进话** | Runtime 模块一开始就先逐个查。做不到就等这一轮结束，页面上写明「它忙完这一步就会看到」 |
| **改消息的底层，影响所有功能** | 沟通模块先写会失败的用例，审得最严；它自己的用例没过，不往下走 |
| **第一步改名，冲突很多** | issue 1 已经单独做完，后面按模块来 |
| **CoS 一个管太多，忙不过来** | T3 看它有几条未读、多久才处理。这次只保证两个项目同时跑 |
| **真实试跑花费不少** | T1、T2 只用一个项目、一个 issue。T3 之前先告诉你前面用了多少，你同意再跑 |
| **长期分支和 `main` 越差越远** | 每一批结束，同步一次 `main` |

---

# 下一步

issue 1（地基）已完成，合并在 `restart`。接下来按模块做：第二批是 页面框架 ‖ 沟通 ‖ Runtime，并行。
