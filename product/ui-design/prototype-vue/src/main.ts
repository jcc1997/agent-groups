import { createVaporApp } from '@vue/runtime-vapor'
import App from './App.vue'
import './styles/app.css'
createVaporApp(App as any).mount('#app')
