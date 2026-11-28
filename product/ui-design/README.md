# UI 设计交付

## 两层结构

- Layer 1 通用框架：[`ui-framework.md`](ui-framework.md)（原则 / 色彩方法 / 排版 / 状态 / 动效 / 组件清单 / review checklist）
- Layer 2 项目主题：[`visual-system.md`](visual-system.md)（Agent Groups 的具体 token / 组件视觉 / 品牌气质）
- 机器可读 token：[`theme-tokens.json`](theme-tokens.json)

- [design-brief.md](design-brief.md)：诊断、参考、方向、取舍（32KB）
- [prototype-vue/](prototype-vue/)：**新 canonical 原型**（Vue 3.6 Vapor + TS + Vite，显式路由/嵌套层级）
- [prototype/index.html](prototype/index.html)：旧单文件视觉参考（会议页原生白板，不再继续改）
- [screenshots/](screenshots/)：设计版截图
- [screenshots-v1.5/](screenshots-v1.5/)：配置页/创建 leader/提亮背景后的补充截图
- [screenshots-v2/](screenshots-v2/)：搜索/通知/团队/项目设置/诊断/附件/白板整合截图
- [whiteboard/index.html](whiteboard/index.html)：需求决议白板设计源 / 独立原型（多页、PC 居中悬浮讨论、真实 mermaid、移动端 tab）；主原型已有简化 native 版，不再依赖 iframe
- [whiteboard/screenshots/](whiteboard/screenshots/)：白板截图
- [prototype-coverage.md](prototype-coverage.md)：原型覆盖清单与未做项

## 打开

```bash
open product/ui-design/prototype/index.html
```

首次带 `?token=demo-token` 可模拟 token 访问；引导可跳过。会议房间点「白板」会全屏嵌入白板源。
