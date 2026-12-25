# 本轮规划

2026-12-25 · 分支 `feat/boss-layer-tracks` · [方法论](../concepts.md) · [我们的 Playbook](playbook.md)

**目标**：[交出第一个可用的版本](strategy.md)。一个没参与过项目的人，能装好 Hub，和 CoS 聊着建起第一个项目，离开，再回来看到可信的结果。

这里只列 issue：为什么做、做完能看到什么。动哪块代码、拆成哪些 task，由接手的 Leader 来 Frame。

## 首批 issue

| Track | # | issue | 做完能看到什么 | 强度 |
|---|---|---|---|---|
| **CoS** | C1 | Setup 和 CoS Chat | 第一次打开，接入 Node、创建 CoS，进去后 CoS Chat 已经展开，之后在每个页面都能用 | 标准 |
| | C2 | CoS 能替 Boss 操作 | Boss 在界面上能做的事，CoS 也能做，结果一样；重复提交只生效一次 | 重 |
| | C3 | 聊着建起项目 | 在 CoS Chat 里建项目、准备目录或 repo、聊出 Playbook、建首批 issue 和首个 Leader，然后开工 | 标准 |
| | C4 | 团队只看到一个 Boss | 团队消息先由 CoS 处理，同一件事只回应一次；团队能看到的地方找不到 CoS | 重 |
| | C5 | 移除 Secretary | 新库里没有 Secretary；旧库历史可读，旧凭证不能再写 | 重 |
| | C6 | Boss 和 CoS 共用界面 | Boss 选中一条 issue 说「这个」，CoS 知道是哪个；CoS 能打开、标出、锁住一段；PC 和手机各一套。见[体验](#体验) | 重 |
| **项目管理** | P1 | 项目有 Track | issue 归在 Track 下，可以按 Track 看；不绑定 Leader | 重 |
| | P2 | 看清走到哪一步 | 每个 issue 和 task 显示走到哪一步、在谁手上：issue → Frame → task → Brief → working → Handback | 标准 |
| | P3 | Rollup | Boss 离开一天回来，第一屏看懂做完了什么、哪些可以一起验收、谁在做什么 | 标准 |
| | P4 | Proposal | Leader 提议一个 issue，Boss 选做、先不做或再看看，结果回到 Leader | 标准 |
| **沟通** | S1 | 按时叫醒 Leader | Leader 能按项目定的节奏汇报，Hub 重启后也不漏、不重复 | 重 |
| **文档和知识** | D1 | Playbook 存在 Hub 里 | Boss 和 CoS 能看能改；Leader 和 Niuma 接到活就能读到这个项目的那份；Leader 只能提修改建议。见[下方](#playbook-怎么存怎么读) | 重 |
| **Runtime** | R1 | CoS 能在 Node 上运行 | 创建 CoS 时选 Node 和模型；重启后接着之前的对话 | 重 |
| **方法论** | M1 | 提示词和 skill 跟上六个词 | 新 Leader 不用额外解释，就会按六个词做事；内置 skill [`run-a-track`](../../internal/domain/agents/skills/run-a-track.md) 注册启用 | 标准 |
| **Infra** | I1 | 本地检查能完整跑通 | 干净环境里 `make check` 和 `make e2e` 稳定通过 | 标准 |
| | I2 | 干净机器上能装好 | 没参与过的人只看文档，装好并打开 Setup | 标准 |

现状：issue 和 task 在代码里已经有了，issue 叫「需求」。Hub 没有定时叫醒 Leader 的能力。`run-a-track` 的正文已写好，还没注册。

### Playbook 怎么存、怎么读

- **存**：每个项目一份，按六个词分段，每次修改留一个版本。不放进项目知识库，因为 Leader 能直接写那里。
- **改**：Boss 在界面上改，CoS 在对话里改。Leader 提修改建议，Boss 或 CoS 确认后生效。Niuma 有意见写在 Handback 里。
- **送到**：Leader 接到 issue 时附上整份，Niuma 接到 task 时附上 Brief 和 Handback 两段，都写明版本。
- **查**：Leader 和 Niuma 有一个只读工具，按手上的 issue 或 task 找到对应项目的 Playbook，不用自己判断是哪个项目。
- **更新**：新版本从下一个 issue 或 task 开始用，不打断正在做的。
- **没有 Playbook 也能干活**：照方法论里的通用意思做，Leader 可以从第一个真实 issue 里整理一版建议。

## 先后

```text
I1 → P1 D1 R1 C2 并行 → C1 C6 → C3 P2 M1 S1 并行 → P3 P4 C4 并行 → C5 I2 → 整体验收
```

原[工程卡](../boss-workspace/frame.md)按旧思路切分，只作实现参考。

## 体验

页面是主体，**CoS Chat 浮在页面上，走到哪都在**。

**Boss 和 CoS 共用一个界面**，靠两条通道：

- **共用数据**：两边改同一份数据，走同样的规则，页面自动更新。CoS 不模拟点击。
- **共用视线**：页面告诉 CoS，Boss 在看什么、选中了什么；CoS 可以打开某一页、标出某一处、锁住正在写的那段。只对 Boss 正在用来聊天的那个页面生效；页面没开着，CoS 照常干活。

**切换页面**：Boss 正和 CoS 聊这件事，就直接带过去；Boss 在看别的或正在编辑，只在浮窗里给「去看看」。

**锁**：只锁 CoS 正在写的那一段，写完就解开并标出改了哪里。Boss 随时可以点「我来改」接管。锁只管编辑，不影响查看和聊天。

| | PC | 手机 |
|---|---|---|
| 收起 | 底部一条输入框，显示 CoS 在忙什么 | 一样 |
| 聊天 | 浮窗，可以拖动 | 从底部拉起半屏，打字时自动拉满 |
| 专心聊 | 展开成大窗 | 全屏 |

第一次进来还没有内容，聊天直接展开在中间，项目建出来后缩成浮窗。PC 和手机是两套界面代码，彻底分开，只共用数据和上面两条通道。

开发中再定，先按最简单的做：Boss 回来的第一屏怎么排；怎样看到并纠正 CoS 替自己说过、做过的事。

## Review 和验收强度

| 强度 | 用在哪里 | Review | 检查 |
|---|---|---|---|
| **轻** | 文档、文案 | 作者自查，Boss 过目 | 链接、`git diff --check`、相关文档测试 |
| **标准** | 界面、普通功能 | 一位独立复核人 | `make check`、`make e2e`，桌面和手机截图 |
| **重** | 身份、权限、消息投递、数据迁移 | 先写会失败的测试；由不同模型家族的复核人主动找反例 | 标准检查，加旧库升级、重启、断线重试、越权 |

**Boss 只在三个点验收**，其余由复核人放行，在 Rollup 里告知。发布另行授权。

1. 方法论和我们自己的 Playbook
2. C3 完成后，从 CoS Chat 建项目到首个 Leader 开工
3. 整体验收，发布之前

## 整体验收

在一台干净的机器上，由没参与过项目的人只看文档安装，用真实 Agent 走一遍。软件项目和研究项目各一次。

1. 接入 Node，创建 CoS，在 CoS Chat 里建好项目、Playbook、首批 issue 和首个 Leader。
2. 关掉页面。Leader 至少完成两个 issue，第二个没有人催。
3. 其间 Leader 发起一次验收邀请，提出一个 Proposal。
4. 回来后一分钟内能说出：做完了什么、什么在等自己、有什么新想法。
5. 停掉 CoS，已有的工作仍然继续。
6. 重启 Hub，工作和记录都还在，没有重复发送。
7. 检查 Leader 和 Niuma 收到的全部内容，看不出 CoS 的存在。
