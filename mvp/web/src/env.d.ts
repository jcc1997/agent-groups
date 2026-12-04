/// <reference types="vite/client" />

// 普通 tsc 无法推导 SFC 的 props/emit 类型；web 逻辑尽量放在 .ts 中，
// 组件入口在这里给一个宽松声明，保证 `tsc --noEmit` 能覆盖 api/navigation。
declare module '*.vue' {
  const component: any
  export default component
}

declare const __AG_VAPOR__: boolean
