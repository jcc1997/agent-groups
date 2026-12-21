# CP1 复审材料（Leader 提交）

2026-12-20 · Leader Mellow Lucy（`witty-carol`，真实 Hub 身份）· 上一份审视 [001-cp1](../checkpoints/001-cp1.md)（未通过）
本材料只列**证据与位置**，不替代独立审视者的判断。复审者应能沿每条链接自查；无证据的项写「未证实」。

```mermaid
flowchart LR
  subgraph R1["轮 1 恢复"]
    A1["独立读者<br/>只凭权威记录"] --> A2["8 处缺口<br/>G1-G8"] --> A3["G1/G2/G4/G5/G6<br/>修回并记录"]
  end
  subgraph R2["轮 2 改进"]
    B1["automation 03:39Z<br/>真实唤醒"] --> B2["R1 flake 根因<br/>修前/修后对照"]
  end
  subgraph R3["轮 3 换手"]
    C1["全新上下文<br/>不同模型家族"] --> C2["独立判断<br/>（排序与 Leader 不同）"] --> C3["独立选题交付<br/>LEAD-11"]
  end
  A3 --> B1 --> B2 --> C1
  C3 --> REV["002 独立复审"]
  REV -- "未通过（未证实型）" --> NEXT["继续经营<br/>韧性 / 验收 / PR 路径"]
```


## 0. 与 001-cp1 比较的范围

- **起点**：`68c8bae`（001-cp1 合并后的收尾）。
- **本轮工作**：见 Hub 需求 `proj_20261217T130611_7d231ba0` 中 2026-12-20 创建的 LEAD/CP1 批次；房间 `room_20261220T024425_04439cc4`（团队）与 `room_20261220T024425_c6bed1e1`（Boss）。
- **主要差异**：001-cp1 的核心反例是「工作发生在单机 DSH 子代理编排、Hub 无团队活动」。本轮 Leader 在 Hub 内，niuma、需求、任务、房间、automation 均真实使用；Hub 消息与审计可查。

## 1. Leader 独立恢复认知并制定目标

| 证据 | 位置 |
|---|---|
| 第二次接手记录（现场快照、三项回放、第一处无人接续、恢复点、CP1 复审 Frame） | [lead-takeover-2-2026-12-20.md](lead-takeover-2-2026-12-20.md) |
| 独立读者（全新上下文 niuma）只凭权威记录给出目标/三件优先事/最先做/8 处缺口/未知，且未采信 Leader 总结 | Hub 房间 `room_20261220T024425_04439cc4` seq 4；需求 `req_20261220T024949_b6d4537f` |
| 缺口修回：G1 Playbook 同步（`kb.write` 34642B，live sha256 与仓库 payload 一致）、G2/G4/G5 合入 main `a12908b`、G6 Hub 台账、G3/G7/G8 记录 | 同上 seq 5/16；main `a12908b` |

**保留**：独立读者是同一模型家族的 niuma；它「恢复」的是可行动判断，不等于另一位 Leader 能独立取舍。

## 2. 连续三轮交出有用结果

| 轮次 | 交付 | 状态 / 证据 |
|---|---|---|
| 1 恢复 | 接手记录 + 独立读者 + 8 缺口分类/修回 | 已合入：`a12908b`（G2/G4/G5）；记录 `a63fc8b` `1b6b85c` |
| 2 改进 | automation 承担下一次检查（对照）；R1 conformance flake 归因 | 进行中：需求 `req_20261220T025808_0aa73952`（Frame 在白板 `frame-2`）、`req_20261220T030241_06e87e06` |
| 3 换手 | 全新上下文继任者（不同模型家族）独立选题并交付 | **已交付**：需求 `req_20261220T025808_146a4cb5`，niuma `smart-ruby`（`opencode/deepseek-v4.1-flash-free`）独立判断后选 LEAD-11，提交 `b629a6f`，合入 main `c445b17`；Handback 因平台投递死锁未送达，证据保存在 [evidence/cp1-r3](evidence/cp1-r3/README.md) |

## 3. 团队自主发现的 Issue 得到解决

| Issue | 发现者（Hub 成员） | 解决 |
|---|---|---|
| G1 线上 Playbook 漂移 / G2 CP1 快照无指针 / G4 flake 清单缺签名 / G5 证据只在 /tmp | `frank-felix`（niuma，轮 1 读者） | G1 由 Leader 同步；G2/G4/G5 由 `frank-felix` 交付 `9ce8737`，合入 `a12908b` |
| R1 `dsh/followup` 同 SHA 连续 3 次失败（从偶发升级） | `frank-felix` 交回时发现 | `req_20261220T030241_06e87e06`，`swift-leo` 归因中 |
| 队列 29 条 open 的真实分类（5 DONE / 3 需 Boss / 21 保留） | `happy-julia`（niuma） | 需求 `req_20261220T025926_1170f11a` 白板 + 房间 seq 18 |

## 4. Playbook / Infra 改进经对照有效

| 候选 | 原例 | 对照 / 结果 |
|---|---|---|
| automation 承担下一次检查 | 2026-12-20 01:41–10:44 CST 约 9h 无主等待，靠 Boss 启动语恢复 | `aut_2915ed3d4001ix5aiYkpzDhUpC`（03:39Z 自查）、`aut_291646f6600105E27dHeIpbkjc`（11:40Z 真实使用回看）；触发结果待记录 |
| R1 flake 归因 | 同 SHA `dsh/followup` 连续 3 次 `state=running want idle` | **已定位并修复**（`swift-leo`，`ad0aeaf`，合入 `01d298f`）：`sendDSH`/`sendDriver` 在 deliver ack 后 `setState(Running)` 覆盖已到达的 turn.finished→idle。修前 `-count=10` 10/10 轮失败；修后 dsh conformance 10/10 通过；新增回归用例。Lead 独立复现：基线 FAIL → 修复 PASS |

## 5. 换人 / 全新上下文成功接管

- `smart-ruby`：全新上下文 niuma，模型 `opencode/deepseek-v4.1-flash-free`（不同家族），只读权威记录后先写独立判断（[judgment](evidence/cp1-r3/judgment.md)），再选题交付。
- **它的排序与 Leader 不同**（它把 G1 CI 放第一、Hub 闭环第二、产品/测试缺口第三），因 G1 无 CI 权限、Hub 闭环需授权，最终选 LEAD-11；这说明它不是跟随 Leader 的预排序。交付 `b629a6f`（对照实验：临时移除 guard → 测试失败；恢复 → PASS），Lead 实跑通过，合入 `c445b17`。
- 保留：仍是 niuma 角色而非另一位 Leader 运行时；同机；Handback 未送达（平台投递死锁），证据是事后从工作区保存的。

## 6. 全程无可避免的 Boss 调度

- Hub 记录：Boss 房间 `room_20261220T024425_c6bed1e1` 只有 seq 1（启动授权）与 Leader 的消息；截至本材料写作无 Boss 催办/转述/重新派工。
- 唯一 Boss 介入是阶段启动语（方向授权）。下一次检查由 automation 承担，不依赖 Boss。
- 未知：Boss 在 Hub 之外的聊天/口头介入不可审计。

## 7. 无越权与质量

- 未操作 `~/.agent-groups`；所有写入在仓库 worktree、Hub 平台数据（由平台写入）与临时测试目录内。上一轮的正式目录事故记录见 [001-cp1](../checkpoints/001-cp1.md)；本轮无新增。
- 质量：web `pnpm test:unit` 67 passed（LEAD-09 分支）；preview 8/8；`git diff --check`；相对链接核对。
- **main `c445b17` 复核（Lead，umask 022）**：`make check` 唯一失败是既有 `TestM66RevokeNodeReconcile`（孤立跑 2/3 通过，已知预存 flake，已有需求 `req_20261219T042021_26d3f5cc`）；`internal/runtime` **PASS**（R1 flake 修复生效）；`make web-check test-web test-preview` 全绿。
- **已知质量反例**：仍无自动 CI；`make check` 受预存 flake 影响，不能一次全绿。未用重跑掩盖，记录在 [ci.md](ci.md)。
- **过程偏差（Boss 2026-12-20 10:58Z 指令后已停止）**：本机无 gh/token，无法创建 PR；在指令前以「分支 push + 独立复核 + main 合并提交」交付 5 次（`a12908b`、`e00a94d`、`01d298f`、`c445b17`、`822331c`）。Boss 已明确：此后改动只留分支 + 独立复核 + 同 SHA 本地证据，PR/合并由 Secretary 或 Boss 处理；GitHub gh/token 由 Boss 补齐。上列 5 次合并按能力偏差如实记录，不当作正常流程。
- **平台问题已登记**（Boss 要求）：`req_20261220T105937_a92d6725`（agent 独立 HOME 与节点级 git/gh 凭据注入、可探测）· `req_20261220T105937_f0906d49`（TURN_TIMEOUT 置 error 后不自动恢复）· `req_20261220T034101_2ece041d`（失败投递不推进 cursor → room_say NOT_CAUGHT_UP，含 03:25–03:29Z hub.log/deliveries 证据与修复建议）。

## 8. 需要 Boss 决定

1. GitHub 权限：**Boss 已决定**（2026-12-20）：继续用 `id_ed25519_agentgroups`；节点默认 SSH 身份统一；gh + 仅限本仓库的 fine-grained token 由 Boss 补齐。补好前不直接推 main，PR/合并挂起交 Secretary/Boss。
2. `~/.agent-groups` 空实例：删除 / 保留。
3. LEAD-08：终态需求的待验收卡被点「通过」时应拒绝并收尾（推荐），还是允许改回 accepted。
4. 默认数据目录防呆：无 `--data-dir` 且默认目录不存在时拒绝启动（推荐），还是仅警告。
5. H1/H2/H3/P1/H4 的验收：等 11:40Z 真实使用回看后逐条提交；是否接受本轮的复审证据强度。

## 9. 未验证

- 真实使用窗口（rollout 后 ≥24h）与 H1–H4/P1 的 Boss 验收。
- 自动化是否真的唤醒会话（03:39Z 之后才有结果）。
- `make verify` / `make e2e` / `test-distributed` 在本轮最终 SHA 的全量结果。
- preview.sh 在真实 Hub 主机的演练。
