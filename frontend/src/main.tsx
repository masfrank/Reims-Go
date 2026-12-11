import React from 'react'
import ReactDOM from 'react-dom/client'
import { App } from './App'
import { ErrorBoundary } from './components/ErrorBoundary'
import { applyCachedThemeTokensSync } from './lib/themeEngine'
import './styles/app.css'
import './styles/v2-shell.css'
import './styles/v2-workbench.css'
import './styles/v2-inspector.css'
import './styles/v2-pages.css'
import './styles/v2-wizard.css'
import './styles/v2-images.css'
import './components/proxy/proxy.css'
import { events } from './wails'

// Inline cached theme tokens before first paint to prevent FOUC.
applyCachedThemeTokensSync()

let lastReportedErr = ''
let lastReportedAt = 0

function reportUIError(msg: string) {
  const trimmed = msg.trim()
  if (!trimmed) return
  // Benign Chromium ResizeObserver delivery notice fired during rapid layout/resize.
  if (trimmed.includes('ResizeObserver loop completed with undelivered notifications') || trimmed.includes('ResizeObserver loop limit exceeded')) {
    return
  }
  const now = Date.now()
  if (trimmed === lastReportedErr && now - lastReportedAt < 5000) return
  lastReportedErr = trimmed
  lastReportedAt = now
  events.emitUIError(trimmed.slice(0, 1500))
}

window.addEventListener('error', (e) => {
  const msg = e.error instanceof Error ? `${e.error.message}\n${e.error.stack ?? ''}` : (e.message || 'Unknown window error')
  reportUIError(`window.error: ${msg}`)
})
window.addEventListener('unhandledrejection', (e) => {
  const r = e.reason
  const msg = r instanceof Error ? `${r.message}\n${r.stack ?? ''}` : String(r ?? 'Unknown rejection')
  reportUIError(`unhandledrejection: ${msg}`)
})

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <ErrorBoundary>
      <App />
    </ErrorBoundary>
  </React.StrictMode>,
)
