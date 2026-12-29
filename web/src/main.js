// SPDX-License-Identifier: AGPL-3.0-only
import { mount } from 'svelte'
import App from './App.svelte'
import { registerAppFonts } from './fonts.js'
import '../static/css/app.css'

// Old open tabs may need a lazy chunk from an earlier deployment. Never
// silently reload an editor and lose unsaved work.
window.addEventListener('vite:preloadError', () => {
  window.dispatchEvent(new Event('mimux:update'))
})
registerAppFonts()
mount(App, {target: document.getElementById('app')})
if ('serviceWorker' in navigator) {
  navigator.serviceWorker.register('/sw.js', { updateViaCache:'none' }).then(reg => {
    const notify = () => window.dispatchEvent(new Event('mimux:update'))
    if (reg.waiting) notify()
    reg.addEventListener('updatefound', () => {
      const worker = reg.installing
      worker?.addEventListener('statechange', () => {
        if (worker.state === 'installed' && navigator.serviceWorker.controller) notify()
      })
    })
    setInterval(() => { if (!document.hidden) reg.update().catch(() => {}) }, 3600000)
  }).catch(error => console.warn('Offline shell unavailable', error))
}
