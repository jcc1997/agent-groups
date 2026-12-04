import { createApp, createVaporApp } from 'vue'
import App from './App.vue'
import './styles.css'

// Vite 在构建时注入；AG_VAPOR=0 可回退到标准 DOM 渲染。
declare const __AG_VAPOR__: boolean

if (__AG_VAPOR__) {
  createVaporApp(App).mount('#app')
} else {
  createApp(App).mount('#app')
}
