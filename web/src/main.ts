import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import router from './router'

import './styles/tokens.css'
import './styles/app.css'
import './styles/ui-kit.css'
import './styles/board.css'
import './styles/composer.css'
import './styles/pages.css'
import './styles/skills.css'
import './styles/cos.css'
import './styles/message-width.css'
import './styles/thread.css'
import './styles/settings.css'

createApp(App).use(createPinia()).use(router).mount('#app')
