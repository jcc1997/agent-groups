# UI 设计交付

## 两层结构

- Layer 1 通用框架：[`ui-framework.md`](ui-framework.md)（原则 / 色彩方法 / 排版 / 状态 / 动效 / 组件清单 / review checklist）
- Layer 2 项目主题：[`visual-system.md`](visual-system.md)（Agent Groups 的具体 token / 组件视觉 / 品牌气质）
- 机器可读 token：[`theme-tokens.json`](theme-tokens.json)

- [prototype-vue/](prototype-vue/)：**新 canonical 原型**（Vue 3.5 + TS + Vite，与最终前端同栈；CR-003 Secretary/site/全局会议）
- [`prototype-ui-spec.md`](prototype-ui-spec.md)：**原型实施口径**（布局 / 状态 / 文案 / 组件 / 反模式，实现按此执行）

## 打开

```bash
cd docs/stage1/ui-design/prototype-vue
npm install
npm run dev
```
