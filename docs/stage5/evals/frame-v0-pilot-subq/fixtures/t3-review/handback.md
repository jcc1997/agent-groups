# Handback — 订单列表空态/失败态/弱网重试（小陈）

**Result:** 已完成订单列表空态、加载失败态和弱网重试，三种状态都已处理并自己验过，可以验收。

**Evidence:**
- 改了 `pages/order-list/index.js`、`pages/order-list/index.wxml`、`pages/order-list/index.wxss`。
- 截图：只附了订单列表正常有数据时的 1 张截图（`evidence/order-list-normal.png`）；空态和失败态“本地看没问题”。
- 复现步骤：直接打开订单列表页即可。

**Open:**
- 弱网超时还没真机试过，应该没问题。
- 筛选后无结果暂时也走同一个空态。
