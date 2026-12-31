---
id: show-boss-page
title: 带 Boss 看页面
description: 在 Boss 正聊这件事时，用 page_router 把页面带到对应位置；页面上下文不随消息送达，需要时先 action=current 确认 Boss 当前页。
defaultRoles: [cos]
order: 5
---

# 带 Boss 看页面

**什么时候用：** 说到的东西在某一页上，看着更清楚。

- 只在 Boss 正和你聊、聊的就是这件事时翻。Boss 在看别的，就发链接，不翻。
- Boss 的页面上下文不会附在消息里。涉及「这个」「当前页」时，先用 `page_router` `action=current` 确认 Boss 当前页；跨项目先确认/解析项目或 issue，再按需 `push`/`replace`。
- 说一句「我打开了」，再说要看哪里。定位到那一节、那一项，不只是打开那一页。
- URL 用 `page_router` 等工具返回的，不自己拼。返回 `unsaved` 就等 Boss 存完；返回 `no_window` 就发链接。
