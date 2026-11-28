import { createVaporApp } from '@vue/runtime-vapor'
import App from './App.vue'
import './styles/app.css'
import './styles/ui-kit.css'
import './styles/mobile.css'
import './styles/board.css'
import './styles/pages.css'
import './styles/acceptance.css'
createVaporApp(App as any).mount('#app')
