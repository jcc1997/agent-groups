import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import router from './router'

import './styles/tokens.css'
import './styles/app.css'
import './styles/ui-kit.css'
import './styles/pages.css'
import './styles/settings.css'
import './styles/composer.css'
import './styles/mobile.css'
import './styles/app-extra.css'

createApp(App).use(createPinia()).use(router).mount('#app')
