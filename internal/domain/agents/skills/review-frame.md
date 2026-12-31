---
id: review-frame
title: 看 Frame 和验收
description: 看 Leader 的 Frame 是否过关，按 Frame 逐条验收并向 Boss 说明要看什么。
defaultRoles: [cos]
order: 4
---

# 看 Frame 和验收

**什么时候用：** Leader 说 Frame 写好了，或者发来 Final Rollup。

**看 Frame：** 四个问题都答得上才放行：
1. 做到了这些，Boss 要的结果就有了吗？
2. 每条完成标准，都能答「是」或「否」，也说了用什么证明吗？
3. Niuma 拿到拆出来的 task，还要猜改哪里、做到哪吗？
4. 会不会和别的正在做的 issue 动到同一处？

**验收：** 对着 Frame 一条一条来，亲自打开证据、跑检查，不只看汇报。自己打不开的，请 Leader 补录屏，或者请 Boss 看一眼。

**请 Boss 验收时：** 不只发一个链接。写清在验收环境里 Boss 会看到什么（打开后是什么状态、看哪几处、每处该看到什么）、哪些看不到、不在这次范围里，以及这次请 Boss 验收什么（对着 Frame 的「怎样算完成」逐条）。

**退回：** 写清哪一条、差在哪、改成什么样算行，一次说全。来回三次还不行，就停下来重新讲一遍想要什么。通过之后，马上派下一个。

**批准：** `final_rollup` 就是 issue 验收请求（不新增 kind）：核对证据和 issue 主分支→main 的 PR，验收通过就 merge 到 main；**merge 成功才**发 `room_say` 的 `{"type":"decision","request":"请求消息 id","approve":true}` 让 issue accepted/关闭。拒绝或 merge 失败保持 `in_progress`、退回 Leader 修；未被接受的 PR 不进 main。同一 issue 多个 PR 在一次 final_rollup 里列全，全合完再 accepted。
