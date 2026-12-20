# CP1 复审·轮 3 继任者交付证据摘要（LEAD-11）

- 需求：`req_20261220T025808_8974e46b`（LEAD-11：StartAgent 的 start-time RUNTIME_UNAVAILABLE guard 专用单测）
- 任务：`task_20261220T030952_7c0b2e4b`（CP1 复审·轮 3 换手）
- 分支：`lead/cp1-r3-successor`，已 push 到 `origin`；基线 `a12908bdfd6ad593e49e80cd9d02c31166ed6f1c`
- 提交：`b629a6f4ad1cc9113f8293396df186ddb8a59add`
- 文件：`internal/app/nodes_start_test.go`（新增，128 行，仅测试；`git diff a12908b..b629a6f` 无其它改动）

## 自测（同 SHA b629a6f）

- 焦点用例：`go test ./internal/app -run TestStartAgentRejectsRuntimeAfterNodeCapabilityRefresh -count=1 -v`
  → PASS（0.05s；改后复跑 PASS 0.13s）
- 对照实验（证明用例能抓住 guard 缺失）：临时把 `internal/app/nodes.go` 的
  `if runtimeName != "" && !nodeHasRuntime(node, runtimeName)` 改为 `if false && ...`
  → FAIL `nodes_start_test.go:59: start with runtime removed from node capabilities must fail`；
  恢复后 `git diff -- internal/app/nodes.go` 为空，用例 PASS。
- `go test ./internal/app -count=1` → `ok agent-groups/internal/app 30.756s`
- `make lint web-check test-web test-preview`（umask 0022）→ exit 0
  （gofmt/vet、vue-tsc、Web 8 files / 64 passed、preview 8/8 passed）
- `make check`（同 SHA，umask 0022 起）→ 未绿：既有 R1 `TestRuntimeConformance/dsh`
  时序 flake（`two_consecutive_turns` / `followup`，均 `state ... = "running"; want idle`）。
  6 次尝试均失败于该已知 flake 族（另首跑在默认 umask 0077 下叠加 node 权限误报
  `TestInstallNodeUpdateFailureKeepsOldBinary` 700 vs 755，及既有 app 已知 flake
  `TestM66RevokeNodeReconcile`、`TestTaskAssignRejectsNonRunnableTargetsAndMarksRunnableInProgress`）。
  未改断言、未跳过；R1 flake 归因另有 in_progress 任务 `task_20261220T030250_03be111d`。

## 日志（本目录）

- `check-b629a6f.log` sha256 `f39777804c7c07ca34720f7991bd8783113c9c25ffcb47f957274d08332ca10e`（首跑，默认 umask 0077）
- `check-b629a6f-rerun.log` sha256 `7e9ee4b60f5fed89e57547b0e0b07b46cb6a58aab55750758a85c60a20d0d8f5`
- `check-b629a6f-rerun2.log` sha256 `c8aaf06b39c03c83206b882f5dd499b9520b01d14dea9e6363d9c9c135ee52ba`
- `check-b629a6f-umask022.log` sha256 `f9f62442390bb5aa395d947a58c3870247060e2be8b3f29c8a21091ae72a387c`
- `check-b629a6f-umask022-p1.log` sha256 `f7ee25d79da5205d5c4365ce82bfb40e3a8fd5d617c7170874d9b8b9c96290a7`
- `check-b629a6f-umask022-attempt5.log` sha256 `ecb474b3b16bcdaeec048753478701eccb4b5a08c25c2c8bb91ad48c09888711`
- `gates-b629a6f.log` sha256 `a34d76f84ed00dbe7bd0c8105b7583147622c929efce09e638307caa9c1d1d20`

## 未做/未验证

- 未在 GitHub 开 PR（无 gh CLI）；分支已 push，可由 Leader/集成人开 PR。
- 未跑 `make verify`（`make check` 已被既有 R1 flake 阻断；按边界不部署）。
- 未在真实模型/真机验证（纯 app 单测 + 本地 stub 节点连接）。
