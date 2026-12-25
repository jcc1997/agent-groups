# Agent Groups restart 设计

2026-12-25 · 第一到第六部分已过，**第七部分「怎样算完成」待评审** · 确认后再写后面的部分

> 需求和技术设计写在同一份里：先讲为什么做、给谁用，再讲怎么搭、怎么走，最后拆成 issue。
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
  A["一个业务动作<br/>例如 退回 Frame"] --> B["在一次保存里写好<br/>新状态、改动记录、待发通知"]
  B --> C["叫醒该知道的 Agent"]
  B --> D["刷新页面"]
```

现在是每个功能自己决定发不发，结果派了 task 对方不知道，issue 变了页面不刷新。统一之后，新功能不用再各写一遍，Hub 中途重启也不会漏发。

**3. 一切交接都在房间里说。** 派活、交 Frame、Handback、验收，都是往房间里发一条带卡片的消息，状态跟着卡片变。对话是主线，issue 和 task 的状态是对话的结果。见 4.4。

**4. 能力在 Hub，做法在 Playbook 和 skill。** Hub 不强制先后，比如 Frame 没通过也能派 task，但页面上看得出来。**没有它核心流程就走不通的，才做进 Hub；其余先用 skill 约束，实际用下来管不住，再考虑做成功能。** 见 4.14。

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
| **Infra** | 大家脚下的地基 | PC 和手机两套页面框架，新的数据基线，可信的测试 |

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
| **CoS Chat** | Boss 和 CoS 的一个连续对话；CoS 知道 Boss 在看哪一页，也能翻页 | 底层就是现有的 Boss 房间，每条消息多记 Boss 当时在看哪个 URL | 〔新增〕界面全新，消息的保存、图片、引用沿用 |

### 项目管理 Track

| 模块 | 职责 | 主要数据 | 现状和改法 |
|---|---|---|---|
| **项目** | 项目是什么、在哪里干活 | 名字、目标、位置（repo，或某台机器上的目录） | 〔改造〕现在只是一条记录，不知道代码在哪 |
| **issue** | 一件事从提出到完成，包括 Frame、验收和 Proposal | issue 和它的状态；Frame、验收、Proposal 是消息里的卡片 | issue〔改造〕自现在的需求；卡片〔新增〕。旧的验收卡、验收页〔删除〕 |
| **task** | 一份活从派出到接受，包括 Brief 和 Handback | task 和它的状态；Brief、Handback 是消息里的卡片 | task〔改造〕，现在能记录但派了不通知；卡片〔新增〕 |

### 沟通 Track

| 模块 | 职责 | 主要数据 | 现状和改法 |
|---|---|---|---|
| **房间** | 团队说话的地方，只有两种：**Leader 房间**（CoS 和 Leader）、**团队房间**（Leader 和它的 Niuma） | 房间；消息，内容是数组，可以带卡片；是谁说的 | 〔改造〕消息从只能一种内容改成内容数组；Boss 现在看不到团队房间，要放开；会议房、验收房〔删除〕 |
| **通知与投递** | site 房间的消息直接送到，其他房间的未读在对方空闲时发 notice，叫醒休眠的 Agent | site、已读位置、投递记录、系统通知 | 〔改造〕site 和投递沿用；CoS 的 site 固定，其他房间的未读加上 notice，见 4.4 |

### 文档和知识 Track

| 模块 | 职责 | 主要数据 | 现状和改法 |
|---|---|---|---|
| **文档、知识和白板** | 项目文档、每个 Agent 自己的空间、白板、搜索 | 文件，改动自动留版本 | 〔沿用〕每个 Agent 已经有自己的空间，CoS 直接用；白板从会议里拆出来，挂到 issue 上 |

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
| **验收卡和验收页** | 后端约 2000 行，加 1 个页面 | issue 上的验收 |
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
| 建 issue、改 issue、取消 | `issue_create` `issue_update` `issue_cancel` | issue | 改造自 `requirement_*` |
| 创建、启停 Agent，换模型 | `agent_create` 等 | Agent 管理 | 沿用 |
| 看有哪些机器和模型 | `node_list` | Node | 新增 |
| 和 Leader 说话、派 issue、看 Frame、验收、决定 Proposal | `room_read` `room_say`，带 `issue` 或 `decision` 卡片 | 房间 | 改造 |
| 改 skill，包括自己的 | `skill_update` 等 | skill 和提示词 | 沿用 |
| 看代码、跑检查 | 自己的 shell | Runtime 驱动 | 改造，现在默认权限较低 |

### Leader 的工具

| 做什么 | 工具 | 模块 | |
|---|---|---|---|
| 创建、停止 Niuma | `worker_spawn` `worker_stop` | Agent 管理 | 沿用 |
| 加 task、改 task | `task_create` `task_update` | task | 沿用 |
| 和 CoS 说话：交 Frame、请验收、提 Proposal、汇报、提问 | `room_say`，带 `frame`、`acceptance` 或 `proposal` 卡片 | 房间 | 改造 |
| 和 Niuma 说话：派 task、接受或退回 Handback | `room_say`，带 `task` 或 `decision` 卡片 | 房间 | 改造 |

### Niuma 的工具

| 做什么 | 工具 | 模块 | |
|---|---|---|---|
| 记进展 | `task_note` | task | 沿用 |
| 交 Handback、说卡住了、提问 | `room_say`，带 `handback` 或 `blocked` 卡片 | 房间 | 改造 |

### 大家都有的

读项目、issue、task、Playbook、文档，搜索，写自己的空间。需要新增 `inbox` 和 `playbook_read`，其余现在就有。

### Boss 在页面上

| 做什么 | 现在 |
|---|---|
| 和 CoS 聊 | 新增 |
| 看所有项目、issue、task、房间，按条件筛选 | 改造，团队房间现在看不到 |
| 新建和修改项目、issue、Playbook | 新增，现在只能取消和重新打开 |
| 通过或退回 Frame 和验收 | 新增，平时由 CoS 做 |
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
  M["某个房间来了新消息或卡片"] --> S{"这个房间是你的 site？"}
  S -->|是| D["全文直接送到你的会话"]
  S -->|不是| U["变成这个房间的未读"]
  U --> I{"你空闲吗？"}
  I -->|在忙| W["等这一轮结束"] --> I
  I -->|空闲| N["Hub 发 notice<br/>哪几个房间有未读"]
  N --> R["inbox 看列表，room_read 看内容<br/>看过就算已读"]
```

#### 三个角色的 site

| 谁 | site | 直接送到 | 靠 notice |
|---|---|---|---|
| **CoS** | **永远在 CoS Chat**，去别的房间说话也不离开 | Boss 说的话 | 所有 Leader 房间 |
| **Leader** | 在 Leader 房间和自己的团队房间之间走动：在哪里说话就到哪里，也可以用 `room_enter` 过去 | 所在房间的消息；Niuma 在团队房间说的话，不管它在不在都送到 | 不在 Leader 房间时，CoS 说的话 |
| **Niuma** | **永远在团队房间** | @ 它的，和没有 @ 任何人的 | 没有别的房间 |

- **CoS 不再跟着 Boss 走。** 现在 Secretary 的 site 等于 Boss 正在看的房间，所以 Boss 换个页面，它就收不到原来的消息。固定在 CoS Chat 之后，Boss 随时找得到它，Leader 的消息也不会漏。Boss 在看哪一页，由 URL 告诉 CoS，见 4.9。
- **团队房间**对 CoS 是能看、不提醒，@ 它才有 notice。Boss 在那里说了话，CoS 也会收到 notice，因为后面由它接着跟。
- **Boss 在团队房间说话**，没 @ 人就当作 @ 了 Leader。
- **Boss 没有 site。** 它只是在看页面，走到哪都不影响消息送给谁。

#### notice 长这样

```text
你有 3 个房间有未读，其中 2 个在等你回复：
· 小周 · 记账本      2 条  等你看：断网记账的 Frame
· 小林 · 记账本      1 条  等你回复：「存储格式定了吗？」
· 小陈 · 行业跟踪    1 条  汇报
用 inbox 看全部，用 room_read 打开。
```

| 工具 | 说明 | |
|---|---|---|
| `inbox` | 所有有未读的房间：谁、几条、最新一句、哪个 issue、是不是在等你回复 | 新增，把 `notice_list` 并进来 |
| `room_read` | 默认给出未读的，看过就算已读；也能往前翻。不改变 site | 改造 |
| `room_say` | 说话，可以 @ 人，可以标「等回复」。CoS 说完 site 不变，Leader 说完就到了那个房间 | 改造 |
| `room_enter` | Leader 换房间，过去后收到那里的未读 | 沿用 |

**先看哪个由 Agent 自己决定**，Hub 只把等回复的排在前面。

#### 消息和卡片：交接就是说话

**所有交接都是在房间里说一句话。** 派 issue、交 Frame、派 task、Handback、验收、提 Proposal，没有各自的工具，都是 `room_say`，内容里带一张卡片。

一条消息的内容是一个数组，多数时候只有文字，需要时放卡片：

```ts
type MsgContent = string | Image | Ref | Card

room_say({
  room: '小周的 Leader 房间',
  issue: 11,
  content: [
    '断网记账的 Frame 好了，存储格式我想先定下来，你看第 2 条。',
    { type: 'frame', issue: 11, done: [ /* 完成标准 */ ], scope: { /* … */ }, tasks: [ /* … */ ] },
  ],
})
```

**Hub 收到带卡片的消息时，在一次保存里做两件事**：存下消息，并按卡片改 issue 或 task 的状态。卡片不合规矩，整条消息都发不出去，并说明原因。

| 卡片 | 谁发给谁 | 里面有什么 | 状态怎么变 |
|---|---|---|---|
| `issue` | CoS → Leader | 哪个 issue | issue：待开始 → 框定中 |
| `frame` | Leader → CoS | 完成标准、范围、task 列表、其他 | issue：框定中 → 待确认 |
| `task` | Leader → Niuma | 哪个 task、Brief | task：待派 → 进行中 |
| `blocked` | Niuma → Leader | 哪个 task、卡在哪、需要什么 | task：进行中 → 卡住 |
| `handback` | Niuma → Leader | 哪个 task、逐条结果和证据、没验证的 | task：进行中 → 待检查 |
| `acceptance` | Leader → CoS | 哪些 issue、每条标准的结果和证据 | issue：进行中 → 待验收 |
| `proposal` | Leader → CoS | 背景、几个方案、推荐 | 等 CoS 看 |
| `decision` | 收到卡片的人 → 发卡片的人 | 回的是哪张卡片、通过或退回、原因 | 按那张卡片往前走或退回上一步 |

- **只有一种回应**：`frame`、`handback`、`acceptance`、`proposal` 都用同一张 `decision` 回。
- **一条消息可以放几样东西**。比如 Leader 一次说完：接受 Handback、派下一个 task，再加一句话。
- **卡片就是真相**。Frame 不另存一份，issue 上只记「现在用的是哪张 Frame 卡片」。重新交就是再发一张，旧的还在对话里，天然就有记录。
- **Boss 在页面上点「通过」**，就是以 CoS 的名义在房间里发一张 `decision`。
- **对方怎么知道**：和普通消息完全一样，按 site、未读和 notice 走。

**什么用卡片，什么用工具**：要交给另一个人、等对方接着办的，用卡片。只是改数据、没有对话对象的，用工具，比如建项目、写 Playbook、建 issue、创建 Agent。

现在的消息已经有 `kind` 和 `data`，也已经有 `decision` 回应卡片的做法〔改造〕：把一条消息只能是一种，改成内容数组；去掉旧的 `approval_request`、`meeting_request`、`acceptance` 三种。

#### 不属于任何房间的事

走现有的跨房间 `notices`，也在 `inbox` 里看得到：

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

#### 不会反复吵，也不会没人管

- 一秒内来的几条合成一条 notice。
- 同一批未读只发一次，有新消息时再一起提。
- 每个 Agent 有几条未读，页面上看得到。

#### 现有代码怎么复用

| 现在有的 | 怎么用 |
|---|---|
| site、`room_enter`、强制召回 | 〔沿用〕 |
| site 房间的消息直接送达、去重、断线补发 | 〔沿用〕 |
| Niuma 在团队房间说话，Leader 不在也送到 | 〔沿用〕 |
| Boss 房间，全 Hub 只有一个 | 〔沿用〕就是 CoS Chat 的存储，界面换成浮动聊天 |
| Secretary 的 site 跟着 Boss | 〔改造〕固定成 CoS Chat，这是最关键的一处 |
| 不在 site 的消息只留着、不提醒 | 〔改造〕空闲时发 notice |
| `cursors`：每人每房间的已读位置 | 〔改造〕现在 `room_read` 不让它往前走，改成看过就算已读 |
| `notices`、`notice_list`、`notice_read` | 〔改造〕并进 `inbox` |
| `room_say` 的 @ | 〔改造〕现在只有 Boss 和 Secretary 的 @ 有作用；改成谁 @ 都有用，团队房间里只送给被 @ 的人 |
| 一轮结束没回复时提醒一次 | 〔改造〕加上「还有未读」 |

## 4.5 核心流程总览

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

⑭ Boss 插手可以发生在任何一步，见 4.8。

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
| CoS | 先开口，问想做什么 | CoS Chat | Boss 收到第一句话 |

- **没有可用的 Runtime**：说明缺什么、怎么装，装好点「重新检测」，不用重来。
- **CoS 起不来**：留在这一步，写明原因，可以换模型或机器再试。
- **中途关掉**：下次从没做完的那一步继续。

### ② 聊需求

**做成什么**：Boss 和 CoS 对要做的事理解一致。

> Boss：我想让记账本断网也能用。
> CoS：断网时是只能看，还是也要能记？我建议也要能记，因为记账多半发生在外面。

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| Boss | 在 CoS Chat 说话 | CoS Chat → 通知与投递 | CoS 立刻被叫醒，正在忙也会先看到 |
| CoS | shell、`kb_search` 查现有代码和资料 | Runtime 驱动、文档 | 能查到的不问 Boss |
| CoS | `room_say` 一轮问几个当下能答的问题，每个带建议 | CoS Chat | Boss 回「可以」，或只说不同意的 |
| CoS | `knowledge_write` 记下聊定的事 | 文档 | 存在 CoS 自己的空间，重启、换模型都不丢 |

- **怎么问**由 CoS 的「聊需求」skill 教。问到没有含糊的地方为止。
- **以后有新目标**也从这里开始，不影响正在做的事。
- **CoS 在忙时**，聊天里显示它在做什么，比如「在看记账本的 Frame」，不让 Boss 干等。

### ③ 建项目、写 Playbook

**做成什么**：聊定的东西变成看得见、改得了的内容。

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| CoS | `project_create` | 项目 | 有了名字、目标和位置（repo 或某台机器的目录） |
| CoS | `playbook_update` | Playbook | 一篇写好，六个词各一节。Track 那一节写明分哪几条、各负责什么 |
| CoS | `issue_create` | issue | 首批 issue，状态**待开始** |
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
  C->>R1: ⑤ 做这个 ［issue 卡片］
  R1-->>L: 送达
  L->>R1: ⑥ Frame 好了 ［frame 卡片］
  R1-->>C: notice
  C->>R1: ⑦ 可以 ［decision 通过］
  R1-->>L: 送达，task 已按 Frame 建好
  L->>R2: ⑧ @阿牛 ［task 卡片，带 Brief］
  R2-->>N: 送达
  Note over N: ⑨ working
  N->>R2: ⑩ 做完了 ［handback 卡片］
  R2-->>L: 送达
  L->>R2: 接受 ［decision 通过］
  L->>R1: ⑪ 请验收 ［acceptance 卡片］
  R1-->>C: notice
  C->>R1: ⑫ 通过 ［decision］⑬ 接着做这个 ［issue 卡片］
```

实线都是 `room_say`，方括号里是带的卡片；虚线是 Hub 按 site、未读和 notice 送过去。状态跟着卡片变，见 4.4。下面写「叫醒」都是这个意思。

### ⑤ CoS 派 issue

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| CoS | 在 Leader 房间 `room_say`，带 `issue` 卡片，说明为什么现在做 | 房间 → issue | 状态变成**框定中**，记下 Leader |
| Hub | Leader 的 site 在这里就直接送到，不在就发 notice | 通知与投递 | Leader 用 `issue_read` 打开完整的一份 |

**`issue_read` 给 Leader 的一份**，不用再到处找：

- issue 的背景和想要的结果
- 项目的目标和位置
- 项目的整份 Playbook
- CoS 的交代

**页面**：issue 显示「框定中 · 小周」；Leader 还没读时显示「未读」。

- **Leader 正忙**：手上这一轮结束就收到。
- **Leader 离线**：卡片留在房间里，上线就有 notice。CoS 看得到它没读，可以改派。
- **改派**：原来的 Leader 也会收到通知，停下来。

### ⑥ Leader Frame

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| Leader | shell、`kb_search` 看真实的代码或资料 | Runtime 驱动、文档 | 先了解清楚再写 |
| Leader | 不清楚就在 Leader 房间问，`room_say` | 房间 | CoS 被叫醒，能答就答，答不了问 Boss |
| Leader | `room_say`，带 `frame` 卡片 | 房间 → issue | 状态变成**待确认**，叫醒 CoS |

**一份 Frame 的内容**：

| 部分 | 内容 | 例子 |
|---|---|---|
| 怎样算完成 | 一条一条写，每条都能答「是」或「否」，并说明用什么证明 | 飞行模式下记三笔，重启后三笔都在。用录屏证明 |
| 范围 | 动哪里，不动哪里 | 动记账页和本地存储，不动报表 |
| 拆成哪些 task | 每个 task 怎样算完成，谁先谁后 | 先做本地存储，再做断网提示 |
| 项目要求的其他内容 | 按 Playbook 的 Frame 那一节写 | 要跑哪些测试 |

前三部分每个项目都有，页面和验收会逐条用到。第四部分是自由文字，软件、研究、财务各写各的。

- **比想的大**：Leader 在房间里建议拆成几个 issue，CoS 来建。

### ⑦ CoS 看 Frame

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| CoS | `issue_read`，需要时用 shell 看代码 | issue、Runtime 驱动 | 判断：是不是 Boss 要的结果、能不能直接检查、Niuma 会不会要猜 |
| CoS | `room_say`，带 `decision` 卡片：通过 | 房间 → issue、task | 状态变成**进行中**，按 Frame 自动建好 task，叫醒 Leader |
| CoS | `room_say`，带 `decision` 卡片：退回，写明哪一条、为什么 | 房间 → issue | 状态回到**框定中**，叫醒 Leader |

**页面**：完成标准逐条显示，被退回时显示原因。

- **做到一半发现 Frame 错了**：Leader 改好重新交，说明改了什么、为什么，状态回到待确认，CoS 再看一次。已经在做的 task 由 Leader 决定停不停。
- **Leader 没等通过就派 task**：由 skill 要求先等通过，Hub 不拦。issue 还停在待确认、task 却在进行中，页面上一眼能看出来。

### ⑧ Leader Brief

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| Leader | `worker_spawn` | Agent 管理 | 有合适的 Niuma |
| Leader | 在团队房间 `room_say`，@ 一位 Niuma，带 `task` 卡片，里面写 Brief | 房间 → task | task 变成**进行中**，叫醒 Niuma |

**一份 Brief 的内容**：要什么结果、只改哪里、不能动什么、要通过什么检查、交回什么。具体按 Playbook 的 Brief 那一节写。Niuma 用 `task_read` 打开时附上整份 Playbook，skill 告诉它看 Brief 和 Handback 两节。

互不影响的 task 可以同时派给几位 Niuma。**task 的状态**是：

```mermaid
stateDiagram-v2
  state "待派" as t1
  state "进行中" as t2
  state "卡住" as t3
  state "待检查" as t4
  state "完成" as t5
  [*] --> t1
  t1 --> t2: Leader 派出
  t2 --> t3: Niuma 说卡住了
  t3 --> t2: Leader 处理好
  t2 --> t4: Niuma 交 Handback
  t4 --> t2: Leader 退回
  t4 --> t5: Leader 接受
```

### ⑨ Niuma working

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| Niuma | 自己机器上的工具 | Runtime 驱动 | 干活。提交代码时带着自己的名字 |
| Niuma | `task_note` | task | 记下重要进展 |
| Niuma | `room_say`，带 `blocked` 卡片：卡在哪里、需要什么 | 房间 → task | 变成**卡住**，叫醒 Leader |
| Hub | 持续显示它在忙什么 | Node、页面框架 | Boss、CoS、Leader 都看得到 |

**在哪里干活**：每个 Agent 有自己的工作目录〔沿用〕。项目是 repo，就各自拉一份，互不干扰；项目是某台机器上的目录，Leader 和 Niuma 就要建在那台机器上。

**干不下去时，每条路都有人接，不会停在那里等 Boss**：

```mermaid
flowchart LR
  W["Niuma 干不下去"] --> Q{"为什么"}
  Q -->|卡住了、要拿主意| L["Leader 处理"]
  Q -->|超时、断线| R["Hub 自动恢复"]
  Q -->|模型不能用| M["Hub 通知 Leader 和 CoS"]
  L -->|解决不了| C["CoS 处理"]
  R -->|恢复不了| L
  M --> X["换一个模型"]
  L --> G["接着干"]
  C --> G
  R --> G
  X --> G
```

- **必须先问的事**：Leader 和 Niuma 默认可以直接干活，不会弹出来等人批〔沿用〕。合并、发布、花钱这类要先问的，写在 Playbook 里，由 skill 要求先问再做：Niuma 问 Leader，Leader 问 CoS。
- **超时、断线、重启**：接着原来的会话做，消息不丢。有一种少见的情况可能会把同一条消息再处理一遍，所以派出、交回这些工具重复调用时结果不变。
- **不能悄悄停下**：由 skill 要求，每一轮结束前，要么交回，要么说卡住，要么说清在等谁。

### ⑩ Handback

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| Niuma | `room_say`，带 `handback` 卡片：对照 Brief 逐条写做到没有、在哪里看、哪些没验证 | 房间 → task | 变成**待检查**，叫醒 Leader |
| Leader | 亲自打开看；代码这类请另一位 Niuma 复核 | Runtime 驱动 | 做的人不能自己说通过 |
| Leader | `room_say`，带 `decision` 卡片：接受 | 房间 → task | 变成**完成** |
| Leader | `room_say`，带 `decision` 卡片：退回，写明差在哪 | 房间 → task | 回到**进行中**，叫醒 Niuma |

交的东西必须在别的机器上也能打开，比如 PR、链接、上传到 Hub 的截图和文档。

**页面**：task 上显示最新的 Handback；之前交过什么、为什么退回，在对话里都能翻到。

### ⑪ Leader Rollup

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| Leader | `room_say` 告诉 CoS 有什么更新 | 房间 → 通知与投递 | CoS 有一条未读，不急就晚点看 |
| Leader | `room_say`，带 `acceptance` 卡片：哪几个 issue、每条完成标准的结果和证据 | 房间 → issue | 状态变成**待验收**，叫醒 CoS |

> 记账本：断网记账做完了，请验收，PR 和体验地址在这里。同步功能 Niuma 小李在做，明天能给你看。

什么时候说、说什么，看 Playbook 的 Rollup 那一节。

- **还有 task 没完成就请验收**：不拦，但 CoS 会看到哪几个没完成。

### ⑫ CoS 验收

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| CoS | `issue_read` | issue | 看到 Frame 和每条证据，一一对应 |
| CoS | shell 跑检查、打开体验地址 | Runtime 驱动 | 亲自确认，不只听汇报 |
| CoS | `room_say`，带 `decision` 卡片：通过 | 房间 → issue | 状态变成**完成**，告诉 Leader。合并、发布按 Playbook 做 |
| CoS | `room_say`，带 `decision` 卡片：退回，写明哪条没达到 | 房间 → issue | 回到**进行中**，叫醒 Leader |

**页面**：每条完成标准旁边是证据和 CoS 的判断。Boss 不用点什么，想看就看；觉得不行，可以重新打开并写明原因。

- **CoS 自己打不开**，比如要在真手机上看：让 Leader 补录屏，或者请 Boss 看一眼，同时继续办别的。

### ⑬ 接着做下一个

| 谁 | 用什么 | 模块 | 结果 |
|---|---|---|---|
| CoS | `work_overview` | CoS | 看到还有哪些 issue、谁有空、什么在等它 |
| CoS | `room_say`，带 `issue` 卡片 | 房间 → issue | 按优先级派下一个，回到 ⑤ |
| Leader | `room_say`，带 `proposal` 卡片：背景、几个方案、推荐 | 房间 | CoS 收到，Leader 手上的活不停 |
| CoS | `room_say`，带 `decision` 卡片 | 房间 → issue | 采纳就建一个 issue；不采纳写明原因，留在对话里能查 |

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

Boss 和 CoS 看的是同一个页面。像两个人坐在同一块屏幕前：**CoS 知道 Boss 在看什么，能改里面的内容，也能翻到某一页给 Boss 看。**

```mermaid
sequenceDiagram
  actor B as Boss
  participant P as 页面
  participant H as Hub
  participant C as CoS
  Note over B,P: Boss 正在看「断网记账」这个 issue
  B->>P: 这个先做，再给它加一条，联网后不能重复
  P->>H: 这句话，加上正在看哪一页
  H-->>C: 叫醒，写明 Boss 正在看断网记账
  C->>H: issue_update 改优先级和想要的结果
  H-->>P: 刷新，Boss 当场看到变化
  C->>H: page_router 打开同步那个 issue
  H-->>P: 翻到那一页
  C->>H: room_say 改好了，同步那边也要跟着调，你看一下
  H-->>P: 显示在聊天里
```

| 要做到 | 怎么做 | 模块 |
|---|---|---|
| **知道 Boss 在看什么** | Boss 每说一句话，页面自动附上当时在哪一页、哪个项目、哪个 issue。所以 Boss 说「这个先做」，CoS 知道是哪个 | CoS Chat、页面框架 |
| **改页面上的内容** | CoS 用工具改数据，页面自动刷新。能改项目、Playbook、issue，和 Boss 自己在页面上改是同一套动作 | 各业务模块、通知与投递 |
| **翻到某一页** | `page_router`，能打开项目、issue、Frame、task、Playbook 的某一节、房间里的某条消息、文档，或者筛选好的 issue 列表，比如「记账本里卡住的」 | CoS Chat、页面框架 |

**CoS 不模拟点击和打字。** 它改的是数据，不是按钮，所以 PC 和手机都一样能用，页面改版也不影响它。

**CoS 调用后，Boss 当前的页面直接就过去了，不用点任何东西。**

- **什么时候该翻**由 skill 教：正在和 Boss 聊这件事，或者刚按 Boss 说的改好了，就翻过去给他看；Boss 没在聊的时候不翻。
- **只有一种情况页面会拦下来**：Boss 有正在编辑、还没保存的内容。CoS 会收到「没翻成」，在聊天里说一声就行。
- **PC**：聊天窗浮着不动，后面的页面换过去。**手机**：聊天收成半屏，露出上面的页面。
- **同时开着几个窗口**：只动 Boss 刚才说话的那一个。
- 想回到刚才的页面，用浏览器的后退。

### 用 URL 定位

**页面上每个值得看的地方都有自己的 URL**，CoS 翻页就是打开一个 URL。

| URL 的部分 | 表示什么 | 例子 |
|---|---|---|
| **路径** | 哪一页、哪个东西 | `/projects/{项目}/issues/{issue}` |
| **`?` 后面** | 怎么筛选 | `/projects/{项目}/issues?status=blocked` |
| **`#` 后面** | 这一页的哪个位置 | `/projects/{项目}/playbook#frame`、`…/issues/{issue}#task-{task}` |

比如 CoS 换了 Leader 的模型，就打开 `/team/{Leader}/config#model`，页面直接滚到模型那一项。房间里的某条消息是 `/rooms/{房间}#msg-{消息}`。

有了 URL，其他几件事都不用另做：

- **Boss 在看什么**：就是当前的 URL，说话时一起带上。
- **CoS 不用自己拼 URL**：每个工具返回结果时都带上对应的 URL，直接交给 `page_router`。
- **PC 和手机用同一套 URL**，各自决定怎么显示。同一个链接在哪边打开都对，也能存成书签、发给自己。
- **刷新不丢位置**：看哪一页、怎么筛选、在哪个标签，都在 URL 里。
- **打开的东西已经不在了**：显示「已经删除或归档」，给出上一层的链接，不留白页。

### 技术实现：CoS 直接操作 Vue Router

CoS 有一个工具 `page_router`，调用它就等于在 Boss 当前的页面里执行 `router.push()`。

| 参数 | 说明 |
|---|---|
| `action` | `push` 打开新位置，后退能回来；`replace` 原地换，适合调整筛选；`current` 只问 Boss 现在在哪 |
| `to` | Hub 里的 URL，比如 `/team/xiaozhou/config#model`。各工具的返回结果里都带着，不用自己拼 |
| 返回 | 成功就给出现在的 URL；没翻成就说原因：有没保存的内容、页面没开着、没有这一页 |

CoS 拿到的是真实结果，不会以为翻成功了。

```mermaid
sequenceDiagram
  participant C as CoS
  participant H as Hub
  participant P as Boss 说话的那个窗口
  participant R as Vue Router
  C->>H: page_router push /team/xiaozhou/config#model
  H->>P: 实时消息 ui.navigate，只发给这个窗口
  P->>R: router.push(to)
  R->>R: 换页，滚到 #model
  R-->>P: 成功，或者被拦下
  P-->>H: 回报结果和现在的 URL
  H-->>C: ok，/team/xiaozhou/config#model
```

**页面收到之后**（示意）：

```ts
// 每个浏览器窗口启动时生成一个 viewId，连接实时消息和发送聊天时都带上
async function onNavigate(cmd: NavigateCommand) {
  if (cmd.action === 'current') return report(cmd, 'ok')
  if (router.resolve(cmd.to).name === 'not-found') return report(cmd, 'not_found')
  if (unsaved.any) return report(cmd, 'unsaved')

  const failure = await router[cmd.action](cmd.to) // push 或 replace
  if (isNavigationFailure(failure, NavigationFailureType.aborted)) return report(cmd, 'unsaved')
  return report(cmd, 'ok')
}
```

**滚到 `#` 的位置**：内容往往是翻页之后才加载出来的，所以要等目标出现再滚。

```ts
// 页面里：<section id="model">…</section>
watch(() => route.fullPath, async () => {
  if (!route.hash) return
  const el = await waitForElement(decodeURIComponent(route.hash.slice(1)), 3000)
  el?.scrollIntoView({ block: 'start' })
}, { immediate: true, flush: 'post' })
```

**PC 和手机共用一张路由表，页面组件各用各的**：

```ts
// core/routes.ts：两边共用，URL 和参数只定义一次
export const createRoutes = (views: Views): RouteRecordRaw[] => [
  { path: '/projects/:projectId/issues', name: 'issues', component: views.IssueList },
  { path: '/projects/:projectId/issues/:issueId', name: 'issue', component: views.IssueDetail },
  { path: '/projects/:projectId/playbook', name: 'playbook', component: views.Playbook },
  { path: '/team/:agentId/config', name: 'agent-config', component: views.AgentConfig },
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
| 实时消息发给所有打开的窗口，断线重连会补发 | `ui.navigate` 只发给 Boss 刚说话的窗口，而且**不补发**，免得重连后突然翻到几分钟前的页面 |

`page_router` 只能打开 Hub 自己的页面；外部链接在聊天里发给 Boss 点。这一轮不做圈选和高亮，定位到那个位置就够了。

## 4.10 CoS 同时管很多条线

CoS 只有一个，项目有很多个。它像人一样工作：**派出去就办下一件，有回音再接着办，Boss 开口先答 Boss。**

| 要做到 | 怎么做 | 模块 |
|---|---|---|
| **不等** | 派出去这一轮就结束，对方有结果会变成未读 | 通知与投递 |
| **先急后缓** | `inbox` 把等回复的排在前面，CoS 自己决定先看哪个 | 通知与投递、skill |
| **能打断** | Boss 的话直接插进正在进行的这一轮，答完再接着干。Claude、Codex、Pi、OpenCode 本身支持，Hub 现在没用上；DSH 要再确认 | Runtime 驱动 |
| **不混** | 每次 `room_read` 只看一个房间，每条消息都标明是哪个 issue | 房间 |
| **不忘** | 走到哪一步由 Hub 按 issue 状态算出来，用 `work_overview` 随时能看，不靠 CoS 自己记。它的空间只记 Hub 里没有的，比如 Boss 的偏好 | CoS、文档 |
| **不漏** | 停下之前再看一遍 `inbox`；就算忘了，空闲时 Hub 也会发 notice | 通知与投递、skill |
| **读长东西** | 用 Runtime 自带的帮手先读，由 CoS 自己下判断。Hub 不另做一套 | skill 和提示词 |

### CoS Chat 和普通房间有什么不同

底层是同一种 room，下面这些不一样：

| | 普通房间 | CoS Chat |
|---|---|---|
| **在哪里** | 团队页里 | 浮在每个页面上，不出现在房间列表 |
| **有谁** | CoS、Leader、Niuma | 只有 Boss 和 CoS，不能加人 |
| **线程、关闭、成员列表** | 视需要 | 都没有，从头到尾一个连续的对话 |
| **每条消息多记什么** | 哪个 issue | Boss 当时在看哪个 URL |
| **对方在忙时显示** | 工作中 | 具体在做什么，比如「在看记账本的 Frame」 |
| **有人说话时** | 等这一轮结束 | Boss 的话马上插进去 |

**`inbox` 和 `work_overview` 的区别**：`inbox` 是「谁找我」，`work_overview` 是「所有事走到哪了」。

## 4.11 CoS 怎么和多个 Leader 沟通

### 怎么连

```mermaid
flowchart TB
  C["CoS"]
  subgraph P1["记账本"]
    R1["小周的 Leader 房间"] --- L1["Leader 小周<br/>断网记账"]
    R2["小林的 Leader 房间"] --- L2["Leader 小林<br/>联网同步"]
  end
  subgraph P2["行业跟踪"]
    R3["小陈的 Leader 房间"] --- L3["Leader 小陈<br/>竞品周报"]
  end
  C --- R1
  C --- R2
  C --- R3
```

- **每位 Leader 一个房间，只有它和 CoS。** 同一位 Leader 的所有事都在这里说，每条消息标明是哪个 issue，页面上可以只看一个 issue 的对话。
- **Leader 之间没有共同的房间**，互相也看不到对方的对话。要协调就通过 CoS。
- **一位 Leader 只在一个项目里**，可以管这个项目的几条 Track。跨项目就另请一位，免得它把两个项目搞混。
- **CoS 的 site 永远是 CoS Chat**。Leader 房间的话会变成未读，靠 notice 知道；去 Leader 房间说话，site 也不变。

### 说话的参数

`room_say` 的参数：

| 参数 | 说明 |
|---|---|
| `room` | 在哪个房间说，不填就是自己的 site。所以 CoS 不填就是回 Boss，跟 Leader 说话必须写明是哪个房间。万一漏了，话只会发到 Boss 这里，不会发错给别的 Leader |
| `issue` | 说的是哪个 issue，不针对某件事时可以不填 |
| `content` | 内容数组：文字、图片、引用、卡片，见 4.4 |
| `mentions` | @ 谁 |
| `needs_reply` | 要对方回复，对方的 `inbox` 里会排在前面 |
| `interrupt` | 立刻打断对方，只有「停下」「方向变了」才用 |

**话说重叠了怎么办**：CoS 正要回小林，小林又补了一句。这时发送会先退回来，附上新的那句，并算作已读，CoS 看完再决定怎么回。现在也有这层保护，但只会报错，看不到新的那句，要改。

### 从 CoS 的角度看：实际的调用过程

CoS 是一个常驻的 Agent，**从头到尾只有一个会话**。它不会同时和几个人说话，它的 site 永远在 CoS Chat：Boss 的话直接送到，忙的时候也会插进来；Leader 的话靠 notice 叫醒，再去看未读，一件件办，办完停下。

- 对谁说话、改什么数据，都是调用工具。工具马上返回，**不等对方回复**。对方的回复会变成新的未读。
- 不调工具、只写在输出里的字，谁也看不到。

下面是两个项目、三位 Leader 时，连续的四轮。

**第 1 轮 · Boss 说开工**

```text
送达  [CoS Chat] Boss：开工        Boss 正在看 /projects/jizhang

调用  node_list()
返回  Mac：在线，Claude Code，可用模型 opus、sonnet
调用  agent_create(role: leader, name: 小周, project: 记账本, node: Mac, model: opus)
返回  ok，/team/xiaozhou
调用  agent_create(role: leader, name: 小林, project: 记账本, node: Mac, model: opus)
返回  ok，/team/xiaolin
调用  room_say(小周的房间, [ 先做这个，同步要靠它。, {issue: 11 断网记账} ])
返回  ok，11 变成框定中
调用  room_say(小林的房间, [ 先 Frame，存储部分等小周定。, {issue: 12 联网同步} ])
返回  ok，12 变成框定中
调用  room_say(开工了。小周做断网记账，小林做同步，Frame 出来我先看。)
调用  inbox()
返回  没有未读
结束
```

**第 2 轮 · 闲着的时候，三位 Leader 先后找来**

```text
notice  你有 3 个房间有未读，其中 2 个在等你回复：
        · 小周 · 记账本    1 条  等你看：断网记账的 Frame
        · 小林 · 记账本    1 条  等你回复：「存储格式定了吗？」
        · 小陈 · 行业跟踪  1 条  汇报

        小林的问题要小周来答，先看小林
调用  room_read(小林的房间)
返回  小林：小周那边的存储格式定了吗？没定的话，我不知道该按什么来同步。
调用  room_say(小周的房间, issue: 11, needs_reply,
        请把存储格式写成项目文档，标明哪些以后不会变。小林要按它做同步。)
返回  没发出去，小周的房间有未读：
        [卡片] 小周交了断网记账的 Frame  /projects/jizhang/issues/11#frame
调用  room_say(小周的房间, issue: 11, needs_reply, 同样的话)
返回  ok
调用  room_say(小林的房间, issue: 12,
        还没定，我在问小周。你先框同步的触发和去重，格式那部分留着。)
返回  ok

        接着看小周的 Frame
调用  issue_read(issue: 11)
返回  想要的结果、Frame 全文、同项目里正在做的其他 issue 动哪里
调用  shell：在自己的空间里拉代码，看记账页现在怎么存数据
调用  room_say(小周的房间, [ 第 2 条「离线体验良好」没法检查，写成具体操作和看到的结果。,
        {decision: 退回, 回的是: 小周的 frame 卡片} ])
返回  ok，状态回到框定中

调用  room_read(小陈的房间)
返回  小陈：五家看完三家，明天请你验收。
        看过就行，不用回
调用  inbox()
返回  没有未读
结束
```

CoS 没有停下来等小周。小周回复时，会变成一条新的未读。

**第 3 轮 · 正在看 Frame，Boss 插话**

```text
notice  你有 1 个房间有未读：
        · 小周 · 记账本    2 条  回复了你的问题；等你看：断网记账的 Frame，改过了

调用  room_read(小周的房间)
返回  小周 回复「请把存储格式写成项目文档」：写好了 /projects/jizhang/docs/storage-format
      [卡片] 小周重新交了断网记账的 Frame：第 2 条改成了具体操作
调用  issue_read(issue: 11)
返回  改好的 Frame

插入  [CoS Chat] Boss：记账本怎么样了？
调用  room_say(断网记账的 Frame 改了一次，我正在看。同步在等它的存储格式，刚写好。)
        接着看刚才的 Frame
调用  room_say(小周的房间, [ 清楚了，动手吧。, {decision: 通过, 回的是: 小周的 frame 卡片} ])
返回  ok，11 变成进行中，建好 3 个 task
调用  kb_read(/projects/jizhang/docs/storage-format)
调用  room_say(小林的房间, issue: 12, 格式定了，在这个链接，按它来。id 和时间两项不会变。)
返回  ok
调用  inbox()
返回  没有未读
结束
```

小周的回复带着当初问的那句话，CoS 就知道下一步是告诉小林。

**第 4 轮 · 发消息时，对方刚好又说了一句**

```text
notice  你有 1 个房间有未读：
        · 小林 · 记账本    1 条  等你回复：「断网时改了同一笔账，以哪边为准？」

调用  room_read(小林的房间)
调用  room_say(小林的房间, issue: 12, 以最后改的为准。)
返回  没发出去。小林刚补了一句：「如果一边是删除呢？」
调用  room_say(小林的房间, issue: 12, 以最后改的为准，删除也算一次修改。)
返回  ok
调用  inbox()
返回  没有未读
结束
```

**会话太长怎么办**：一个会话装着所有项目，迟早会被 Runtime 压缩，早先的细节会丢。但消息都在房间里，状态用 `work_overview` 和 `issue_read` 随时能查，**丢了旧对话也能接着办**。Boss 的偏好和 CoS 学到的做法，写在它自己的空间里。

### Leader 和 Niuma 也是这样

```text
Leader 小周，site 在团队房间
送达    [团队房间] [卡片] 阿牛交了 Handback：本地存储
调用    task_read(task: 31)            看 Handback，对照 Brief，打开 PR
调用    room_say(团队房间, @阿牛, [ 本地存储可以了，接着做断网提示。,
          {decision: 通过, 回的是: 阿牛的 handback 卡片}, {task: 32 断网提示, brief: …} ])
结束
notice  你有 1 个房间有未读：
        · CoS          1 条  等你回复：报表要不要一起改？
调用    room_read(Leader 房间)
调用    room_say(Leader 房间, 不用，报表不在这次范围里)      site 换到 Leader 房间
结束

Niuma 阿牛，site 永远在团队房间
送达    [团队房间] 小周 @阿牛：本地存储可以了，接着做断网提示。
        [decision 通过：本地存储]  [task 32 断网提示]
调用    task_read(task: 32)            Brief 全文，和 Playbook 里怎么交 Handback
        干活
调用    room_say(团队房间, [ 做完了，真手机上还没试。, {handback: 32, 逐条结果和证据} ])
结束
```

### 先办哪一件

这是 skill 教的，Hub 只把等回复的排在前面：

1. Boss 的话最先。
2. 有人在等你的，先办。其中先办能让最多人动起来的，比如小林的问题要小周来答，就先去问小周。
3. 平常汇报最后看，没有新内容要说就不回。

### 六种来回

| 情况 | 谁先开口 | 怎么走 | 什么时候算说完 |
|---|---|---|---|
| **派活** | CoS | `issue` 卡片 → Leader 用自己的话复述 → 理解错了 CoS 当场纠正 | Leader 开始 Frame |
| **提问** | Leader | `room_say` 标上等回复 → CoS 查、想、回答。答不了就先回「我去问 Boss」，再去 CoS Chat 问 | Leader 得到明确答案 |
| **看 Frame、验收** | Leader | `frame` 或 `acceptance` 卡片 → CoS 回 `decision`：通过，或写清哪里不行 → Leader 改了再交 | 通过。来回三次还不行，CoS 停下来重新讲一遍想要什么 |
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
| 改派到一半 | 新 Leader 收到 issue、Frame、task 和之前的对话链接；原来的 Leader 收到停下的通知 |
| Leader 太多，CoS 忙不过来 | 页面上看得到它有几条未读。先看实际情况，再决定要不要调整 |

## 4.12 每一步用到哪些模块

| 步骤 | 主要模块 | 必须先做好的新东西 |
|---|---|---|
| ① 首次设置 | Node、Agent 管理、CoS | CoS 角色、两步设置、模型列表 |
| ② 聊需求 | CoS Chat、通知与投递 | CoS Chat、Boss 插话 |
| ③ 建项目 | 项目、Playbook、issue、CoS Chat | Playbook、Boss 能改、CoS 能翻页 |
| ④ 开工 | Agent 管理、Node | 模型列表 |
| ⑤ 派 issue | issue、房间、通知与投递 | 消息内容数组和卡片、未读、`inbox`、notice |
| ⑥⑦ Frame | issue | Frame、通过和退回 |
| ⑧ Brief | task | Brief、派出就叫醒 |
| ⑨ working | Runtime 驱动、Node | 模型告警、git 身份 |
| ⑩ Handback | task | Handback、接受和退回 |
| ⑪⑫ 验收 | issue | 按 Frame 逐条验收 |
| ⑬ 下一个 | CoS、issue | `work_overview`、Proposal |
| ⑭ 插手 | 房间、issue、CoS Chat | 以 CoS 名义说话、放开团队房间 |

**最底下的是「消息卡片、未读和 notice」**，⑤ 到 ⑭ 都靠它，要最先做。

## 4.13 几个关键选择

| 选择 | 选了什么 | 没选什么，为什么 |
|---|---|---|
| **CoS 怎么回 Boss** | 用 `room_say` 一条一条发，同时显示它在做什么 | 没选逐字显示 CoS 的全部输出。它同时管很多条线，输出里混着别的项目的事 |
| **CoS 怎么操作页面** | 改数据让页面刷新，用 `page_router` 直接操作 Vue Router | 没选模拟点击，PC 和手机要各教一遍，页面一改就失灵 |
| **CoS Chat 要不要复用 room** | 底层就是 room，用现有那个全 Hub 唯一的 Boss 房间；界面上不当 room 看，见 4.10 | 没选另做一套存储：site 必须指向一个房间，另做就要给 CoS 单独写一份送达、未读、补发和打断。代价是不好做逐字显示、改掉一句重新生成、多个会话，这些这次都不需要 |
| **权限** | 默认放行，必须先问的写在 Playbook，由 skill 要求 | 没选弹窗审批。它不在核心流程里，先看 skill 管不管得住 |
| **Frame 的格式** | 完成标准、范围、task 固定，其余自由写 | 没选全部自由写，那样不能逐条验收；也没选每个项目自定义字段，太重 |
| **代码目录** | Hub 只记项目在哪，Agent 自己去拉 | 没选由 Hub 管理每个分支和目录，这属于项目自己的做法 |
| **Track 要不要单独存** | 不单独存：写在 Playbook 里，issue 上是一个标签，能按它筛选 | 没选做成单独的一张表和一个页面，核心流程用不上。代价是改了 Track 名字，旧 issue 的标签要 CoS 顺手改 |
| **怎么交接** | 都是 `room_say` 带卡片，消息内容是数组 | 没选给每种交接单独做一个工具。那样对话和状态是两条线，要另外同步，工具也会多出十来个 |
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
| **CoS 不漏事** | 停下前先看一遍 `inbox` 和 `work_overview` | 有事在等 CoS，它却停了 |
| **CoS 只看不改项目代码** | 需要改就建 issue 派下去 | CoS 自己动手改了 |

**这些也先不做**，核心流程跑通后，真的需要再加：

- Frame、Handback、Playbook 的版本对比
- 两个人同时改一处时的冲突处理，先以后保存的为准
- 已读回执、等了多久这类统计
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
  PROJECT ||--o{ AGENT : "Leader 属于一个项目"
  ISSUE ||--o{ TASK : "拆成"
  AGENT ||--o{ ISSUE : "Leader 负责"
  AGENT ||--o{ TASK : "Niuma 负责"
  ROOM ||--o{ MESSAGE : "有"
  ISSUE ||--o{ MESSAGE : "谈到"
```

三条规矩：

1. **交接的内容只存在消息里。** Frame、Brief、Handback、验收、Proposal 都是消息里的卡片，issue 和 task 只记「现在用的是哪张卡片」，不另存一份。Playbook 是一篇文档，改了就覆盖。
2. **不要的就归档**，归档后默认不显示。
3. **记一行谁改了什么**，分清是 Boss 还是 CoS。现在已经有这个记录，沿用。

## 5.2 每种东西的内容

### 项目管理

| 东西 | 内容 | 来自现在的 |
|---|---|---|
| **项目** | 名字、目标、位置、状态（进行中、已归档） | `projects`，加位置 |
| 位置 | 三选一：还没有；repo 地址和默认分支；某台机器上的目录 | 现在只有 repo 地址，没有机器和目录 |
| **issue** | 编号（项目内从 1 开始）、标题、背景、想要的结果、Track 标签、优先级（高、中、低）、状态、负责的 Leader、在等哪个 issue、现在用的 Frame 和验收是哪张卡片 | `requirements` |
| Frame，`frame` 卡片 | 完成标准、动哪里和不动哪里、task 列表、按 Playbook 写的其他内容 | 新增 |
| 完成标准 | 每条一句话，用什么证明；验收时在旁边填结果和证据 | 新增 |
| **task** | 编号、标题、怎样算完成、先要做完哪些 task、负责的 Niuma、状态；Brief 在 `task` 卡片里 | `tasks` |
| Handback，`handback` 卡片 | 逐条结果、证据、没验证的 | 新增 |
| 验收，`acceptance` 卡片 | 每条标准的结果和证据 | 取代 `acceptances` |
| Proposal，`proposal` 卡片 | 标题、背景、几个方案、推荐哪个；采纳后记下变成了哪个 issue | 新增 |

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
| **消息** | 内容数组（文字、图片、引用、卡片）、作者、是不是 Boss 说的、哪个 issue、@ 了谁、要不要回复、回复的是哪条、Boss 当时在看的 URL | `messages`，正文改成数组 |
| **已读位置** | 谁、哪个房间、看到第几条 | `cursors`，沿用 |
| **site** | 每个 Agent 现在在哪个房间。Boss 没有 | `agent_sites`，去掉 Boss 那一行 |
| **系统通知** | 给谁、什么事、URL | `notices`，沿用 |

### Runtime

| 东西 | 内容 | 来自现在的 |
|---|---|---|
| **Agent** | 名字、角色（CoS、Leader、Niuma）、属于哪个项目、哪位 Leader 的、机器、Runtime、模型、状态 | `agents`，Secretary 换成 CoS，加上项目 |
| **机器** | 名字、在不在线、有哪些 Runtime 和模型 | `nodes`，加上模型 |

## 5.3 谁能改什么

Hub 只检查「这件事是不是归你」，不检查先后顺序。

| | Boss | CoS | Leader | Niuma |
|---|---|---|---|---|
| 项目、Playbook | 能改 | 能改 | 只看，建议用说的 | 只看 |
| issue 的内容、优先级、派给谁 | 能改 | 能改 | 只看 | 只看 |
| Frame | 通过、退回 | 通过、退回 | 提交自己负责的 | 只看 |
| task 和 Brief | 能改 | 能改 | 改自己负责的 issue 里的 | 说卡住、记进展 |
| Handback | 接受、退回 | 接受、退回 | 接受、退回自己团队的 | 提交自己的 |
| 验收 | 通过、退回、重新打开 | 通过、退回 | 提交自己负责的 | 只看 |
| Proposal | 决定 | 决定 | 提交 | 告诉 Leader |
| 创建和停止 Agent | 都能 | Leader 和 Niuma | 自己的 Niuma | 不能 |
| skill | 能改 | 能改 | 只看 | 只看 |

CoS 能改 task，是给特殊情况留的。平时由 Leader 做，skill 要求它不越过 Leader。

## 5.4 两个动作的过程

**通过 Frame**：CoS 发 `decision` 卡片 → 同一次保存里，issue 变成进行中，按 Frame 的列表建好 task。中途重新交 Frame 再通过时，不自动动已有的 task，由 Leader 自己加减。

**改派 issue**：CoS 在新 Leader 的房间发 `issue` 卡片，在原来的房间说一声停下。没做完的 task 由新 Leader 重新派。

## 5.5 从零开始

- 新版用一份全新的数据结构，不带旧的升级步骤。
- 打开旧数据目录时，**停下来说明**：这是旧版数据，新版不能用，请先备份，再指定一个新目录。**不改、不删旧目录里的任何东西。**
- 文档、白板继续存成文件，和现在一样；其他都在数据库里。

---

# 六、页面

## 6.1 有哪些页面

```mermaid
flowchart TB
  N["导航"] --> P["项目"]
  N --> T["团队"]
  N --> S["设置"]
  P --> P1["一个项目"]
  P1 --> A["issue"] --> A1["一个 issue<br/>Frame、task、验收、对话"]
  P1 --> C["Playbook"]
  P1 --> D["文档"]
  P1 --> E["Proposal"]
  T --> T1["一个 Agent<br/>在做什么、房间、配置"]
  S --> S1["机器、skill、CoS、访问、通知"]
  CH["CoS Chat 浮在所有页面上"]
```

| 页面 | URL |
|---|---|
| 项目列表 | `/projects` |
| 所有项目的 issue | `/issues` |
| 一个项目，默认显示 issue | `/projects/{项目}/issues` |
| 一个 issue | `/projects/{项目}/issues/{编号}`，加 `#frame` `#task-31` `#review` `#talk` 定位 |
| Playbook | `/projects/{项目}/playbook#frame` |
| 文档 | `/projects/{项目}/docs/{路径}` |
| Proposal | `/projects/{项目}/proposals#{Proposal}` |
| 团队 | `/team` |
| 一个 Agent | `/team/{Agent}`，配置在 `/team/{Agent}/config#model` |
| 房间 | `/rooms/{房间}#msg-{消息}` |
| 设置 | `/settings/{哪一类}` |

## 6.2 PC

### 整体

```text
┌────────┬────────────────────────────────────────────────┐
│ 项目   │ 记账本                                          │
│  记账本 │ issue   Playbook   文档   Proposal              │
│  行业… │                                                 │
│ 团队   │ （当前页面）                                     │
│ 设置   │                                                 │
│        │                          ┌─ CoS ──────────── _ ┐│
│        │                          │ 在看断网记账的 Frame ││
│        │                          │                      ││
│        │                          │ Boss：这个先做       ││
│        │                          │ CoS：改好了，看这里  ││
│        │                          │ [ 说点什么…        ] ││
│ CoS 出错时，这里顶部出现提示        └──────────────────────┘│
└────────┴────────────────────────────────────────────────┘
```

- **聊天窗**可以拖动、调大小、最小化，位置记在这台电脑上。最小化后是一个小条，显示 CoS 在做什么、有没有新回复。
- 按 `⌘K` 搜索，按 `⌘J` 展开或收起聊天。

### 项目列表

每个项目一张卡：名字、目标、**几件进行中、几件卡住、几件在等 CoS**、最近一次动静。一眼看出哪个项目有问题。

### issue 列表

```text
记账本 · 未完成 ▾   Track ▾   Leader ▾   优先级 ▾            [新建]
───────────────────────────────────────────────────────────
#11 断网记账          进行中    小周   task 1/3   高   2 分钟前
#12 联网后自动同步    待确认    小林   等 CoS 看   高   刚刚
#13 导出报表          待开始    —                 低   昨天
```

- 默认只显示未完成的。筛选条件写进 URL，能存成书签。
- 每行写明**现在卡在谁手上**，不用点进去猜。
- 归档的默认隐藏，筛选里能打开。

### 一个 issue

```text
#11 断网记账      [进行中]  小周 ▾  高 ▾  Track：记账 ▾        ⋯
┌───────────────────────────────────────┬──────────────────┐
│ 背景和想要的结果                  [改] │ 对话              │
│                                       │ 只显示这个 issue  │
│ Frame · CoS 已通过                    │                   │
│  ✓ 飞行模式记三笔，重启后都在  录屏    │ 小周：…           │
│  ○ 联网后多三笔，不重复        测试    │ CoS：…            │
│  动：记账页、本地存储   不动：报表      │ CoS（Boss 说的）：…│
│                                       │                   │
│ task                                  │                   │
│  31 本地存储   完成     阿牛   ▸       │                   │
│  32 断网提示   进行中   阿牛   ▸       │                   │
│                                       │                   │
│ 验收   还没提交                        │                   │
│ 改动记录 ▸                             │ [ 以 CoS 的名义说…]│
└───────────────────────────────────────┴──────────────────┘
```

- **从上到下就是流程**：想要什么 → Frame → task → 验收。
- 点开 task，在原地看 Brief 和 Handback。
- 每条完成标准旁边放证据和 CoS 的判断，图片直接能看。
- 右边是 Leader 房间里和这个 issue 有关的话。Boss 在这里说，就是在 Leader 房间说。
- `⋯` 里有取消、改派、归档；完成之后有重新打开。

### 团队

按项目分组：Leader 下面是它的 Niuma。每个人写明**状态、正在做哪个 task、几条未读**。点进去有三块：在做什么、房间、配置。

### 设置

机器（接入、状态、有哪些模型）、skill（列表和编辑）、CoS（模型、skill、它自己的空间）、访问（换令牌）、通知（CoS 回复时要不要弹出浏览器通知）。

## 6.3 手机

手机上主要是**聊、看、插手**。

```text
┌──────────────────┐   ┌──────────────────┐   ┌──────────────────┐
│ 记账本        筛选│   │ ‹ #11 断网记账    │   │ #11 断网记账      │
│                  │   │ 进行中 · 小周      │   │ Frame             │
│ #11 断网记账      │   │ 目标 Frame task 对话│   ├──────────────────┤
│ 进行中 小周 1/3   │   │ ───────────────── │   │ CoS               │
│                  │   │ Frame             │   │ Boss：这个先做     │
│ #12 联网同步      │   │ ✓ 飞行模式记三笔   │   │ CoS：改好了        │
│ 待确认 等 CoS 看  │   │ ○ 联网后不重复     │   │                  │
│                  │   │                  │   │                  │
│ [跟 CoS 说…     ]│   │ [跟 CoS 说…     ]│   │ [ 说点什么…  发送]│
│ 项目  团队  设置  │   │                  │   │                  │
└──────────────────┘   └──────────────────┘   └──────────────────┘
     列表                  一个 issue              聊天半屏展开
```

| | PC | 手机 |
|---|---|---|
| **导航** | 左侧一直在 | 底部三个，进到详情就收起，左上角返回 |
| **CoS Chat** | 浮动窗口，能拖能缩 | 底部一条，点开是半屏，打字时全屏 |
| **CoS 翻页** | 后面的页面换掉，聊天窗不动 | 聊天收成半屏，露出上面的页面 |
| **issue** | 左边内容、右边对话 | 一页到底，顶部标签跳到对应位置，对话是其中一段 |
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

这是整个 restart 的 Frame。**下面 P0 和 P1 的用例、真实试跑全部通过，这个需求就算完成**；后面每个 issue 的完成标准都从这里分出来。

## 7.1 范围

**第一批**，也就是这次要完成的：

首次设置、CoS、CoS Chat、`page_router`、项目、Playbook、issue、Frame、task 和 Brief、Handback、验收、site 和 notice、`interrupt`、Boss 看所有房间并插手，以及去掉 Secretary、会议、验收页。只做 PC 页面。

**第二批**，第一批通过后再做，不影响这次算不算完成：

手机页面、Proposal 卡片和页面、模型不可用时自动通知、记录 CoS 跑过的命令、所有项目的 issue 总表、白板挂到 issue 上。

第一批里没有 Proposal 卡片，Leader 在房间里提，CoS 直接建 issue。

## 7.2 怎么测

| | 测什么 | 怎么跑 |
|---|---|---|
| **自动用例** | Hub 的能力对不对 | 用照剧本行动的假 Agent，在一次性的临时目录里起一个 Hub，用浏览器走一遍。每次提交都能跑，结果稳定 |
| **真实试跑** | 真的 Agent 能不能把流程走完，skill 管不管用 | 用真的 Runtime 和模型，在隔离的 Hub 上跑，留下记录 |

自动用例通过，不代表真的 Agent 会这么做，所以两种都要过。

## 7.3 自动用例

一共 39 条。先看优先级和分批，再看每条的内容。

| 优先级 | 意思 | 条数 |
|---|---|---|
| **P0** | 没有它，一个 issue 走不到完成 | 17 |
| **P1** | 流程能走，但 Boss 没法放心离开，或者没法插手 | 17 |
| **P2** | 少了也能用，这次不做也算完成 | 5 |

```mermaid
flowchart LR
  M1["第 1 步 消息通<br/>6 条 P0"] --> M2["第 2 步 走完一圈<br/>11 条 P0"]
  M2 --> R1["真实试跑 T1、T2<br/>一个项目一个 issue"]
  R1 --> M3["第 3 步 看得见、能插手<br/>9 条 P1"]
  R1 --> M4["第 4 步 稳<br/>8 条 P1"]
  M3 --> R2["真实试跑 T3 到 T5"]
  M4 --> R2
  R2 --> D["完成"]
```

| 步骤 | 做完之后能怎样 | 用例 |
|---|---|---|
| **第 1 步 消息通** | 装好就能和 CoS 聊；Leader 找 CoS，CoS 一定知道 | S1、C3、N1、N2、N3、N4 |
| **第 2 步 走完一圈** | 一个 issue 从派出走到完成，再接着下一个，不用 Boss | I1、L1、L2、L3、L4、L5、L7、L8、L9、L10、A3 |
| **第 3 步 看得见、能插手** | Boss 看得到所有事，随时能说话、能改；CoS 能带着 Boss 看页面 | C1、C2、C5、C8、I2、I3、B1、B2、N7 |
| **第 4 步 稳** | 断线、重启、卡住都接得住；旧的入口去干净 | S3、C4、L6、N5、N6、A1、A4、A5 |
| **以后** | 和第二批一起做 | S2、C6、C7、B3、A2 |

- **第 2 步做完就先真实试跑一次**，只用一个项目、一个 issue。方向不对能早点发现，不用等全部做完。
- 第 3、第 4 步互不依赖，可以并行。
- 前一步的用例没全过，不开始依赖它的下一步。

### 首次设置

| 编号 | 优先级 | 哪一步 | 用例 | 通过的标准 |
|---|---|---|---|---|
| S1 | P0 | 第 1 步 | 全新的 Hub，走完两步 | CoS 启动，聊天展开，收到 CoS 的第一句话 |
| S2 | P2 | 以后 | 机器上没有可用的 Runtime | 页面说明缺什么；装好后点重新检测，能继续，不用重来 |
| S3 | P1 | 第 4 步 | 用新版打开旧数据目录 | 停下并说明原因；目录里的文件一个都没变 |

### CoS Chat 和页面

| 编号 | 优先级 | 哪一步 | 用例 | 通过的标准 |
|---|---|---|---|---|
| C1 | P1 | 第 3 步 | Boss 在某个 issue 页说「这个先做」 | CoS 收到这句话，同时收到当时的 URL |
| C2 | P1 | 第 3 步 | CoS 正在干活时 Boss 说话 | 这句话在当前这一轮里就送到，不用等这一轮结束 |
| C3 | P0 | 第 1 步 | Boss 不停换页面，同时 Leader 给 CoS 发消息 | CoS 的 site 一直是 CoS Chat，消息一条不漏 |
| C4 | P1 | 第 4 步 | 聊到一半重启 Hub | 聊天记录还在，CoS 接着原来的会话 |
| C5 | P1 | 第 3 步 | CoS 调用 `page_router` 打开 `/team/{Leader}/config#model` | Boss 不用点，页面直接跳过去，模型那一项在可见范围内；聊天窗和没发出去的字都还在 |
| C6 | P2 | 以后 | Boss 开着两个窗口 | 只有刚才说话的那个窗口跳转 |
| C7 | P2 | 以后 | Boss 有没保存的内容时 CoS 翻页 | 页面不动，内容还在，CoS 收到没翻成的原因 |
| C8 | P1 | 第 3 步 | CoS 改了 Boss 正在看的 issue | 不刷新就看到新内容 |

### 项目和 issue

| 编号 | 优先级 | 哪一步 | 用例 | 通过的标准 |
|---|---|---|---|---|
| I1 | P0 | 第 2 步 | CoS 用工具建项目、Playbook 和两个 issue | 页面上都看得到，issue 状态是待开始 |
| I2 | P1 | 第 3 步 | Boss 在页面上改 issue 的优先级 | 马上生效；CoS 收到通知；记录写明是 Boss 改的 |
| I3 | P1 | 第 3 步 | 按 Track、Leader、状态、优先级筛选 | 结果正确；刷新后筛选还在；归档的默认不显示 |

### 一圈

| 编号 | 优先级 | 哪一步 | 用例 | 通过的标准 |
|---|---|---|---|---|
| L1 | P0 | 第 2 步 | CoS 派 issue | 状态变成框定中；Leader 被叫醒；`issue_read` 里有背景、想要的结果、项目位置和 Playbook |
| L2 | P0 | 第 2 步 | Leader 交 Frame | 状态变成待确认；CoS 收到 notice |
| L3 | P0 | 第 2 步 | CoS 退回 Frame | 状态回到框定中；Leader 收到退回的原因 |
| L4 | P0 | 第 2 步 | CoS 通过 Frame | 状态变成进行中；task 按 Frame 建好，一个不多一个不少 |
| L5 | P0 | 第 2 步 | Leader 把 task 派给一位 Niuma | 这位 Niuma 被叫醒并读到 Brief；同一房间的另一位没有被叫醒 |
| L6 | P1 | 第 4 步 | Niuma 说卡住了 | task 变成卡住；Leader 被叫醒 |
| L7 | P0 | 第 2 步 | Niuma 交 Handback，Leader 先退回，再接受 | 状态依次是待检查、进行中、待检查、完成；每次对方都被叫醒 |
| L8 | P0 | 第 2 步 | Leader 请验收，CoS 先退回，再通过 | 状态依次是待验收、进行中、待验收、完成；每次对方都被叫醒 |
| L9 | P0 | 第 2 步 | 从 I1 到 L8 连着走完，CoS 接着派第二个 issue | 中间 Boss 没有任何操作 |
| L10 | P0 | 第 2 步 | 一条消息里放两张卡片，其中一张不合规矩 | 整条都没发出去，说明了原因；issue 和 task 的状态都没变。改对后再发，两张同时生效 |

### site 和 notice

| 编号 | 优先级 | 哪一步 | 用例 | 通过的标准 |
|---|---|---|---|---|
| N1 | P0 | 第 1 步 | CoS 在忙时，三位 Leader 先后发消息 | 这一轮结束前不打扰；结束后只收到一条 notice，列出三个房间 |
| N2 | P0 | 第 1 步 | CoS 读完一个房间 | `inbox` 里只剩另外两个 |
| N3 | P0 | 第 1 步 | Leader 在团队房间时，CoS 在 Leader 房间说话 | Leader 空闲时收到 notice，`room_read` 能读到 |
| N4 | P0 | 第 1 步 | CoS 去 Leader 房间说话 | 说完 site 还是 CoS Chat |
| N5 | P1 | 第 4 步 | 发消息时，对方刚好又说了一句 | 先不发出去，返回新的那句；再发一次就成功 |
| N6 | P1 | 第 4 步 | 机器断线、Hub 重启，各来一次 | 恢复后该收到的都收到，没有丢；同一个动作没有做两遍 |
| N7 | P1 | 第 3 步 | CoS 对正在干活的 Leader 带 `interrupt` 说「停下」 | 在 Leader 当前这一轮里就送到 |

### Boss 插手

| 编号 | 优先级 | 哪一步 | 用例 | 通过的标准 |
|---|---|---|---|---|
| B1 | P1 | 第 3 步 | Boss 打开团队房间 | 看得到 Leader 和 Niuma 的全部对话 |
| B2 | P1 | 第 3 步 | Boss 在 Leader 房间说话 | Leader 收到的内容里，作者是 CoS，没有任何「Boss」的痕迹；CoS 收到 notice，写明是 Boss 说的；页面上有「Boss」标记 |
| B3 | P2 | 以后 | Boss 看过 Leader 房间 | CoS 的未读数不变 |

### 边界

| 编号 | 优先级 | 哪一步 | 用例 | 通过的标准 |
|---|---|---|---|---|
| A1 | P1 | 第 4 步 | Leader 甲给 Leader 乙的 issue 交 Frame | 被拒绝，并说明原因 |
| A2 | P2 | 以后 | 三个角色各自列出工具 | 只看到自己能用的 |
| A3 | P0 | 第 2 步 | 两个项目同时在走 | 每个 Agent 收到的都只有自己项目的内容 |
| A4 | P1 | 第 4 步 | 查页面和工具清单 | 没有 Secretary、会议、验收页、审批卡的入口 |
| A5 | P1 | 第 4 步 | Niuma 在 repo 项目里提交代码 | 提交成功，作者是它自己的名字 |

## 7.4 真实试跑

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

1. P0 和 P1 的 34 条自动用例全部通过，而且连跑三次都通过。P2 不影响。
2. T1 到 T5 都有记录，T3 通过。
3. 现在就有的 6 个 E2E 失败已经修好，或者因为功能去掉而删除，没有跳过的。
4. 五种 Runtime 原有的测试仍然通过。`interrupt` 和 Boss 插话至少在 Claude Code 上真实跑通，其他 Runtime 写明支不支持。
5. Boss 自己用过一遍，说可以。

---

# 后面的部分（第七部分确认后写）

8. **skill 和 Playbook**：每个角色的 skill 写什么，新项目的 Playbook 从什么样子开始
9. **issue 拆解**：按 Track 拆，每个 issue 写明负责让上面哪几条用例通过，以及先后顺序和并行方式
10. **怎么切换、有哪些风险**
