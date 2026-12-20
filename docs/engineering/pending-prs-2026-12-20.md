# 待开 PR / 待合并分支清单（2026-12-20）

> 背景：执行主机没有 `gh` 与 GitHub token，Leader 只能 `git push` 分支。Boss 2026-12-20 指示：**不再直接推 main**，改动按「分支 push + 独立复核 + 本地同 SHA 证据」交付，PR/合并由 Secretary 或 Boss 处理。本页给可粘贴的 PR 信息。
>
> 已直接合入 main（Boss 指示前，属能力偏差，需追认或驳回）：`a12908b`、`e00a94d`、`01d298f`、`c445b17`、`822331c`。

## 一、需要 PR 的分支（有未合并提交）

| 分支 | Hub 需求 | 内容 | 复核 | 本地证据 |
|---|---|---|---|---|
| `lead/m66-flake` @ `30d2b98` | `req_20261219T042021_26d3f5cc` | 修 M66 flake：`completeDeliverySuccess` 先写 cursor 再落 applied | 作者 frank-felix；Lead rebase 到 822331c 并独立复跑 | `go test ./internal/app -run '^TestM66RevokeNodeReconcile$' -count=20` → ok（改前 6/20 失败）；`-race -count=3` → ok |
| `lead/docs-followups` @ `7041bbf` | `req_20261220T025808_146a4cb5` | ci.md umask 误报 + R1 已修复标注；room_read 说明；NOT_CAUGHT_UP hint + 断言 | 作者 smart-ruby；Lead 审计 diff | `go test ./internal/app -run 'TestRoomSayGateRequiresCaughtUp|TestDelivery...'` 2/2；`TestRoomSay|TestDelivery|TestOffice` ok |
| `lead/cp1-rereview-2` @ `3ef9254` | `req_20261220T104330_a8a2e2ad` | `002-cp1-rereview.md`：独立复审（未通过，未证实型） | 审视者 upbeat-felix（全新上下文，muse-ember 模型） | 报告内逐条证据；独立复跑 LEAD-11/R1 回归/preview 8/8 |
| `lead/delivery-deadlock` @ `9e4a8f0` | `req_20261220T034101_2ece041d` | `delivery-deadlock-investigation.md` + 确定性复现测试（无产品改动） | 作者 upbeat-felix；Lead 待审 | 复现用例：期望行为版失败 3.09s，characterization 通过 0.09s；既有排水/闸门回归 PASS |
| `lead/cp1-rereview-r1` @ `456abad` | `req_20261220T024949_b6d4537f` | CP1 材料增补：Boss 指令与平台缺陷登记（此文档） | Leader 自写记录 | 相对链接核对、`git diff --check` |
| `lead/state-ownership-audit` | `req_20261220T030241_06e87e06` | 其它 runtime 的 ack 后状态写入审计 | 进行中 | 待 Handback |

## 二、已合入、无需 PR（历史）

`lead/cp1-r1-gaps` → `a12908b` · `req/req_20261220T025028_30692bf0-router-query` → `e00a94d` · `lead/r1-flake-attribution` → `01d298f` · `lead/cp1-r3-successor` → `c445b17` · `lead/cp1-rereview-r1`（前一版） → `822331c`

## 三、空分支 / 可删除

- `lead/lead-11-start-guard`（wt-lead-11）：任务已取消，无提交；worktree 可删。

## 四、PR 模板

```text
需求：<Hub 需求 id>（<标题>）
结果：<一句话>
分支/提交：<branch> @ <sha>
证据：
- <命令> → <通过/失败/跳过数>
- <对照实验>
复核：<reviewer> → <APPROVE / ...>
未验证：<...>
能力偏差：执行主机无 gh/token；分支由 Leader push，PR 由 Boss/Secretary 创建。
```

## 五、需要 Boss 的 GitHub 侧动作

1. 给节点注入仅限 `jcc1997/agent-groups` 的 fine-grained token 并安装 `gh`（Boss 已说要补）。
2. 对上表分支开 PR；对 Boss 指示前的 5 次直推决定追认或驳回。
3. 远端 required checks / 分支保护（G1 落地后）。
