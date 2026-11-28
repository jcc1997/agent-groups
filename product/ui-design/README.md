# UI 设计交付

## 两层结构

- Layer 1 通用框架：[`ui-framework.md`](ui-framework.md)（原则 / 色彩方法 / 排版 / 状态 / 动效 / 组件清单 / review checklist）
- Layer 2 项目主题：[`visual-system.md`](visual-system.md)（Agent Groups 的具体 token / 组件视觉 / 品牌气质）
- 机器可读 token：[`theme-tokens.json`](theme-tokens.json)

- [design-brief.md](design-brief.md)：诊断、参考、方向、取舍（32KB）
- [prototype/index.html](prototype/index.html)：单文件视觉原型（v3.0，已合并最新结构；白板 HTML 以 base64 内联，会议里全屏打开需求决议白板）
- [screenshots/](screenshots/)：设计版截图
- [screenshots-v1.5/](screenshots-v1.5/)：配置页/创建 leader/提亮背景后的补充截图
- [screenshots-v2/](screenshots-v2/)：搜索/通知/团队/项目设置/诊断/附件/白板整合截图
- [whiteboard/index.html](whiteboard/index.html)：需求决议白板实现源（多页、PC 居中悬浮讨论、真实 mermaid、移动端 tab）；改后运行 `node scripts/bundle-ui-prototype.mjs` 打包进主原型
- [whiteboard/screenshots/](whiteboard/screenshots/)：白板截图
- [prototype-coverage.md](prototype-coverage.md)：原型覆盖清单与未做项

## 打开

```bash
open product/ui-design/prototype/index.html
```

首次带 `?token=demo-token` 可模拟 token 访问；引导可跳过。会议房间点「白板」会全屏嵌入白板源。
