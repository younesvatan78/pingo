import './style.css'
import { mount } from 'svelte'
import App from './App.svelte'

// Pingo is an app window, not a web page: no zooming with a trackpad pinch, Ctrl+scroll or
// Ctrl +/-/0. (Windows also turns pinch zoom off in WebView2; this covers WebKitGTK on Linux.)
const noZoom = (e) => e.preventDefault()
window.addEventListener('wheel', (e) => e.ctrlKey && e.preventDefault(), { passive: false })
for (const g of ['gesturestart', 'gesturechange', 'gestureend']) window.addEventListener(g, noZoom, { passive: false })
window.addEventListener('keydown', (e) => {
  if ((e.ctrlKey || e.metaKey) && ['+', '=', '-', '_', '0'].includes(e.key)) e.preventDefault()
})

export default mount(App, { target: document.getElementById('app') })
