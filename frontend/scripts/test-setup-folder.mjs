import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import test from 'node:test'
import { loadTestModule } from './load-test-module.mjs'

const {
  DATA_ROOT_CHECK_DEBOUNCE_MS,
  resolveVisibleDataRootCheck,
  shouldShowCustomFreeHint,
} = await loadTestModule(`export * from './lib/setupFolder'`)

const appCSSPath = path.resolve(import.meta.dirname, '..', 'src', 'styles', 'app.css')

test('typing additional custom characters keeps the previous custom check visible without flickering', () => {
  const prevCheck = {
    source: 'custom',
    result: { path: 'D:\\V', free_gb: 500, system: false, external: false, has_config: false },
  }
  const nextSelection = { path: 'D:\\VM', source: 'custom', immediate: false }
  const visible = resolveVisibleDataRootCheck(nextSelection, prevCheck)
  assert.equal(visible, prevCheck.result)
  assert.equal(shouldShowCustomFreeHint(nextSelection, visible), true)
  assert.ok(DATA_ROOT_CHECK_DEBOUNCE_MS >= 100 && DATA_ROOT_CHECK_DEBOUNCE_MS <= 300)
})

test('switching between preset and custom selections does not leak stale notices or free-space hints', () => {
  const presetCheck = {
    source: 'preset',
    result: { path: 'C:\\Data\\reims-go', free_gb: 120, system: true, external: false, has_config: false },
  }
  const customSelection = { path: 'D', source: 'custom', immediate: false }
  assert.equal(resolveVisibleDataRootCheck(customSelection, presetCheck), null)
  assert.equal(shouldShowCustomFreeHint(customSelection, null), false)

  const customCheck = {
    source: 'custom',
    result: { path: 'D:\\VMs', free_gb: 500, system: false, external: false, has_config: false },
  }
  const presetSelection = { path: 'D:\\Data\\reims-go', source: 'preset', immediate: true }
  assert.equal(resolveVisibleDataRootCheck(presetSelection, customCheck), null)
  assert.equal(shouldShowCustomFreeHint(presetSelection, presetCheck.result), false)
})

test('an empty selection or an error result hides the custom free-space hint', () => {
  const validCustom = {
    source: 'custom',
    result: { path: 'D:\\VMs', free_gb: 500, system: false, external: false, has_config: false },
  }
  assert.equal(resolveVisibleDataRootCheck({ path: '', source: 'custom', immediate: false }, validCustom), null)

  const errCheck = {
    source: 'custom',
    result: { path: 'D:\\', free_gb: 0, system: false, external: false, has_config: false, error: 'choose a folder, not a whole drive' },
  }
  const sel = { path: 'D:\\', source: 'custom', immediate: false }
  const visible = resolveVisibleDataRootCheck(sel, errCheck)
  assert.equal(visible?.error, 'choose a folder, not a whole drive')
  assert.equal(shouldShowCustomFreeHint(sel, visible), false)
})

test('folder setup renders a persistent feedback slot inside top-anchored setup layout', async () => {
  const css = fs.readFileSync(appCSSPath, 'utf8')
  const setupBlock = css.match(/\.setup\s*\{[^}]*\}/)?.[0] ?? ''
  assert.match(setupBlock, /align-items\s*:\s*start/)
  assert.match(setupBlock, /scrollbar-gutter\s*:\s*stable/)
  assert.doesNotMatch(setupBlock, /place-items\s*:\s*center/)

  const feedbackBlock = css.match(/\.setup-feedback\s*\{[^}]*\}/)?.[0] ?? ''
  assert.match(feedbackBlock, /min-height\s*:\s*\d+px/)
  assert.match(feedbackBlock, /overflow-wrap\s*:\s*anywhere/)

  globalThis.window = {}
  try {
    const { render } = await loadTestModule(`
      import { createElement } from 'react'
      import { renderToStaticMarkup } from 'react-dom/server.edge'
      import { TooltipProvider } from './ui/controls'
      import { Setup } from './components/Setup'
      export function render() {
        const state = {
          host: { os: 'windows', arch: 'amd64', whpx: 'ready', total_ram_gb: 16, avail_ram_gb: 12, free_disk_gb: 100 },
          config: { locale: 'auto', runtime_channel: 'stable' },
          runtimes: [],
        }
        return renderToStaticMarkup(createElement(TooltipProvider, null,
          createElement(Setup, { locale: 'en-US', state, stage: 'folder' })))
      }
    `)
    const markup = render()
    assert.match(markup, /class="setup-choices"/)
    assert.match(markup, /class="setup-feedback"/)
    assert.match(markup, /Choose a data folder/)
  } finally {
    delete globalThis.window
  }
})
