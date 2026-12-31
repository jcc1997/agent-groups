---
id: write-frame
title: 写 Frame
description: 接到 issue 先看真实材料，先写怎样算完成，再倒推动哪里和拆哪些 task。
defaultRoles: [leader]
order: 6
---

# 写 Frame

**什么时候用：** 接到 issue，或者做到一半发现原来的 Frame 不对。

1. 先看真实的代码或资料，不凭标题写。
2. 先写怎样算完成。每条能答「是」或「否」，写明用什么证明，能写成测试的先写成测试。
3. 从完成标准倒推：动哪里、不动哪里、拆成哪些 task、谁先谁后。
4. 不清楚、而且会改变做法的，去问 CoS，带上自己的建议。不影响做法的自己定，写明假设。
5. 太大就建议拆成几个 issue；情况还不明，就先做一个小的调查。
6. 写好后用 `issue_update` 写回 issue，只改 frame 字段。
