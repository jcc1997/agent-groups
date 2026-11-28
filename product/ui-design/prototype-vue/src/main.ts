import { createVaporApp } from '@vue/runtime-vapor'
import App from './App.vue'
import './styles/app.css'
import './styles/ui-kit.css'
import './styles/mobile.css'
createVaporApp(App as any).mount('#app')
