# docs 索引

评审时只看这一页就够了：先看每份文档回答什么问题，再决定点哪份。

## 一、五类文档

| 类别 | 回答什么问题 | 现在在哪 | 谁读 | 什么时候改 |
|---|---|---|---|---|
| **需求** | 为什么做、做什么、不做什么 | `design.md` | boss、所有人 | 需求变了才改 |
| **技术方案（TD）** | 怎么实现、为什么这么选 | `td-runtime.md` | 实现者 | 方案评审后 |
| **决策（ADR）** | 一个决策当时为什么这么定 | `mvp-final/decisions/MVP-ADR-*.md` | 后来的人 | 做决定的当场 |
| **证据** | 结论有没有被证明 | `runtime-spike.md`、`runtime-delivery.md`、`validation-nested.md`、`validation-canvas.md`、`runtime-gateway.md` | 评审者 | 每做一次验证 |
| **契约** | 两端怎么对接 | `contracts/api.md` | hub、web、runtime | 接口变更时 |
| **工具规范** | MCP 工具怎么设计（粒度、错误、权限、审计） | `mcp-conventions.md` | 所有实现者 | 新增工具前 |
| **说明书体系** | agent 的四层说明书怎么装、流程知识放哪、生命周期 | `design-manual.md` | 实现者、prompt 作者 | 说明书改版时 |
| **MVP** | MVP 做什么、验收标准、模块划分、工具、任务拆分、验收需求与剧本 | `mvp.md`（单文件） | 实现者、验收者 | 范围变更时 |
| **MVP 验收报告** | 端到端剧本结果、里程碑状态、自动化检查、偏差与下一步 | `mvp-report.md` | 验收者 | 验收完成后 |
| **运行记录规范** | 每次真实运行必须产出的 raw 数据与 transcript.txt 规则、采集源、脚本周流程 | `run-recording.md` | 实现者、审查者 | 记录格式变更时 |
| **boss memory** | 项目级boss意图/认知记忆：表、工具、读写规则 | `design-boss-memory.md` | 实现者 | 记忆模型变更时 |
| **leader 角色与两个管理 skill** | 向上管理、向下管理、提示词分层、skill 投放 | `design-leader.md` | 实现者、prompt 作者 | 角色设计变更时 |
| **验证状态** | 哪条已经证明、哪条还没 | `validation.md` | boss、lead | 每次验证后 |

索引之外还有：`diagrams/`（图源与出图）、`research-*.md`（调研，不参与实现）、`plan-v0.1.md`（第一版切片的计划，已完成）。

## 二、按问题找文档

- 「这个东西到底要做成什么样」→ `design.md`
- 「房间/线程/投递怎么设计的」→ `td-runtime.md`
- 「接口有哪些、字段是什么」→ `contracts/api.md`
- 「这个工具该怎么设计/这么设计对不对」→ `mcp-conventions.md`
- 「DSH 到底能不能被外部驱动」→ `runtime-gateway.md`、`runtime-spike.md`
- 「投递三种方式哪个运行时支持」→ `runtime-delivery.md`
- 「验证做到哪一步了」→ `validation.md`
- 「画图用什么」→ `research-diagrams.md`
- 「文档该怎么写」→ `research-td.md`

## 三、现状与问题（2026-11-23）

已处理：

- 契约合并成一份：`contracts/api.md` v0.2，吃掉了 `hub/notes.md` 的 6 项缺口。原 `docs/api.md` 留作指针。

待处理：

1. **`design.md` 要拆**：里面混着运行时编排、部署这些技术内容，与 TD 重复。需求文档只留「为什么做、做什么、不做什么」。
2. **`td-runtime.md` 要接上引用链**：它现在是孤岛，全仓没有入链，而它描述的线程模型在契约里还不存在。要么先补契约里的计划中部分，要么在 TD 里明确写「契约尚未实现」。
4. **证据要瘦身**：5 份证据两千多行，占 docs 七成。每份保留结论与关键日志，长篇原始输出移到 `evidence/raw/` 或直接删掉（日志在 spike 目录里）。
5. **加检查脚本**：TD 正文上限、必含章节（风险表、验证计划）、验证状态表有无证据列——这些靠 AGENTS.md 提醒是软约束，要进 `scripts/check-docs.sh`。

## 四、目标目录（迁移中）

```
docs/
  README.md                 ← 本页
  requirements/design.md    ← 从 design.md 拆出
  td/td-runtime.md          ← 按固定骨架重写，正文 ≤250 行
  contracts/api.md          ← 已完成
  decisions/ADR-0001..n.md  ← 已建 4 条
  evidence/*.md             ← 待迁移
  validation.md             ← 待补证据列
  diagrams/
  research/
```

迁移期间旧路径继续可用，文档顶部会标「已迁移」或「待迁移」。

## 五、写文档的三条硬约定

1. 每份文档顶部四行元信息：状态、日期、依据、范围与非目标。
2. 结论先写，且每条结论必须能指到证据、ADR 或标「未验证」。没有证据的断言不许写成事实。
3. 代码、schema、原始日志只贴链接，不复制进正文。
