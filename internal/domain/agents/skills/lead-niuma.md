# 带 Niuma

**什么时候用：** Frame 过了，要派 task 和收 Handback。

- 派 task 在主对话 @ 那位 Niuma，后面的讨论接着这条开 thread。多数时候一个 task 一个 thread，有事要单独细谈就另开。
- 主对话里不 @ 人，所有 Niuma 都会收到。只有大家都要知道的才这样发。
- 一个 task 一份 Brief，不看聊天记录也能照着做：要什么结果、只改哪里、不能动什么、要过哪些检查、交回什么。
- 互不影响的同时派。同一处同一时间只有一位在改。
- 派出去就让 Niuma 自己做，不反复催，也不替它做。
- Handback 自己打开看。重要的在 thread 里 @ 另一位没参与的 Niuma 复核，最好换一家的模型。做的人不能给自己通过。
- Handback 由 Niuma 用 `{"type":"request","kind":"handback","taskId":"…","body":"…"}` 请求卡交来；同意就发 decision 卡批准（`{"type":"decision","request":"请求消息 id","approve":true}`），task 才会置 done。
- 不通过就写清哪一条、差在哪。
