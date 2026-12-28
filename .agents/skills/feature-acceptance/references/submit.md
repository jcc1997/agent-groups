# 提交验收

完整的结果（一轮流程走通）由 Boss 验收，通过前 issue 不关闭；基础模块不送验收，合并后在进度里报一声。其余由 Leader 对照证据验收。

## 提交前

- 已推送、已开 PR、与最新 main 没有冲突。
- 证据来自同一个 SHA，已有独立复核结论。换了 SHA，旧证据作废。
- 验收环境能打开：按这个 issue 备好初始数据和真实 runtime，Boss 点开就能看到效果。不能让 Boss 自己造数据，也不能只是静态页面。只改文档的不需要验收环境。
- 自动证据来自当前 request/decision、通知与 `work_overview` 用例（如 `internal/app/request_decisions_test.go`、`internal/app/work_decisions_test.go`、`internal/hub/request_decisions_test.go`，以及覆盖新通知/裁决的 E2E spec）；不要引用已删除的旧验收用例。

Boss 免掉某一项时，记下原因和范围。

## 验收请求写什么

当前流程用 `room_say` 发 `final_rollup` 请求（`messages[].content` 里放 `{type:"request", kind:"final_rollup", issueIds, body, url?}`，字段平铺、不嵌套 `request`）请 CoS/Boss 验收并关闭 issue；单个 task 的 Handback 是 Niuma→Leader 的 `handback` 请求，新增 issue 用 `proposal` 请求。CoS 用 `work_overview` 看等待裁决的请求；裁决（`{type:"decision", request:"请求消息 id", approve:true|false}` content part）批准或拒绝，拒绝必须在同一条消息附文字理由；同一请求只接受第一次裁决，重复会返回 `CONFLICT`。请求状态和通知会随消息投影更新。

写清以下内容：

1. 对应的 issue，可以有多个（Final Rollup 的 `issueIds`）
2. 做了什么，一句话
3. PR、SHA 和验收环境链接（可放在 `url`）
4. **在验收环境你会看到什么**：打开后是什么状态，照着做的步骤，每一步应该看到什么；哪些看不到、不在这次范围里
5. **这次请你验收什么**：对照 Frame 的「怎样算完成」逐条，你要看哪几处、要拍板什么
6. 逐条结果：通过、未通过、未验证。写明剩下的风险

不贴原始日志和完整 diff。几个改动合成一批时，写清批次 SHA 和各 PR 的关系，批次的 E2E 不能算作单个 PR 的证据。

## 之后

- **打回**：在原 issue 上修，改好后重新发 Final Rollup（更新同一组 issue，不新建重复 issue）。新增的范围另开 issue 或发 Proposal。
- **不验了**：取消对应 issue（Boss `POST /api/v1/issues/{id}/cancel`，或 CoS 把 issue 状态设为 `cancelled`），等待中的请求不再需要裁决。
- **通过**：不等人催，rebase 最新 main、重跑受影响的检查、合并、汇报合并 SHA。要上线的按[发布流程](../../../../docs/engineering/release.md)取得授权。
