# HTML 还原验收清单（Vue 原型）

- 基准：`product/ui-design/prototype/index.html` + `product/ui-design/screenshots/`
- 原则：Vue 版是同一套视觉/间距/状态的原生实现，不是重新设计；先还原，再谈优化。

## 全局

- 顶栏：56px；品牌 logo + wordmark；右侧连接 / 搜索 / 主题 / 设置；无通知按钮。
- 左侧导航：196px；34px 行高；图标 + 文字；active 浅底 + 左侧铜线（原版行为）。
- 页面内容：main padding 32px 40px；page title 40px serif；page sub 13px muted。
- 内容最大宽度：settings 176 + 720 + 48；leader 280 + workspace；project 列表 + 内容。

## 设置页

- 左目录 sticky；每行左侧 1px hairline；active 线变铜色、文字变深、编号铜色；
- 右侧所有 section 纵向堆叠，不是一次只显示一个；
- section：border-top hairline；set-head 34px 编号列 + 22px serif 标题；desc 12px；body 12px 行式；
- 数量：访问 / 运行时 / Agents / 外观 / 原型 / 数据 / 关于。

## Leader

- 列表 280px，行式，active 浅底 + 铜线；点击后列表收起有宽度动画；
- room：sheet 边框、12px 圆角；room head 22px padding；room tabs 22px gap；
- 直聊 timeline 760px 最大宽，18px 间隙；消息头像 24px 方形/圆形按原样；
- 审批/知会消息卡在消息体内，不占顶部上下文；
- 会议：Leader workspace 内，board 作为 room 内容，不替换 Leader 页；
- 移动端：页面栈；根页显示 APP tabbar；detail 隐藏 APP tabbar；back 回列表。

## 白板

- 页 tabs 在会议内容顶部；白板/讨论局部切换在内容层，不叠底部导航；
- 白板正文 max-width ~760；块块间距 7–10px；表格/列表/图与原文一致；
- 讨论面板 max-width 320，消息靠上，不拉伸；
- 不出现 iframe。

## 对照方式

每个页面 1440 和 390 各截一张，和原 HTML 同页面截图并排检查：
1. 外框尺寸/间距；
2. 字体层级；
3. active/empty/error；
4. 移动端导航层级。
