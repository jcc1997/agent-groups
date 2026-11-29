import { createVaporApp } from '@vue/runtime-vapor'
import App from './App.vue'
import './styles/tokens.css'
import './styles/app.css'
import './styles/ui-kit.css'
import './styles/mobile.css'
import './styles/board.css'
import './styles/pages.css'
createVaporApp(App as any).mount('#app')
