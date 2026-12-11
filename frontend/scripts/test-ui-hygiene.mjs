// Guards UI hygiene rules via TypeScript AST:
// 1. Dropdowns must use the custom themed Select component, never native <select>.
// 2. Persistent app/runtime settings belong in backend Go config, not ad-hoc
//    localStorage keys; localStorage access is ratcheted to existing UI-only files.
import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const srcDir = path.resolve(__dirname, '..', 'src')

const LOCAL_STORAGE_ALLOWLIST = new Set([
  'App.tsx',
  'components/LogPanel.tsx',
  'components/vmPage/installCard.tsx',
  'lib/themeEngine.ts',
  'lib/useAppUpdate.ts',
  'lib/useAppearance.ts',
  'lib/vmIconPrefs.ts',
])

export function findNativeSelects(sourceText, filePath = 'sample.tsx') {
  const sf = ts.createSourceFile(filePath, sourceText, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX)
  const findings = []
  function visit(node) {
    if ((ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) && ts.isIdentifier(node.tagName) && node.tagName.text === 'select') {
      const pos = sf.getLineAndCharacterOfPosition(node.getStart(sf))
      findings.push(`${filePath}:${pos.line + 1}:${pos.character + 1}`)
    }
    ts.forEachChild(node, visit)
  }
  visit(sf)
  return findings
}

export function usesLocalStorage(sourceText, filePath = 'sample.ts') {
  const kind = filePath.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS
  const sf = ts.createSourceFile(filePath, sourceText, ts.ScriptTarget.Latest, true, kind)
  let found = false
  function visit(node) {
    if (found) return
    if (ts.isIdentifier(node) && node.text === 'localStorage') {
      const parent = node.parent
      // Ignore property names on other objects (e.g. foo.localStorage), keep bare localStorage or window.localStorage
      if (!ts.isPropertyAccessExpression(parent) || parent.expression === node || (ts.isIdentifier(parent.expression) && (parent.expression.text === 'window' || parent.expression.text === 'globalThis'))) {
        found = true
        return
      }
    }
    ts.forEachChild(node, visit)
  }
  visit(sf)
  return found
}

function walkSources(dir, exts, out = []) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) walkSources(full, exts, out)
    else if (exts.some((ext) => entry.name.endsWith(ext))) out.push(full)
  }
  return out
}

test('detector self-test: catches native <select> and ignores custom <Select> and comments', () => {
  const bad = findNativeSelects('export const A = () => <div><select><option /></select><select /></div>')
  assert.equal(bad.length, 2)
  const good = findNativeSelects('// native <select> is avoided\nexport const B = () => <Select value="a" />')
  assert.deepEqual(good, [])
})

test('detector self-test: catches bare and window.localStorage access', () => {
  assert.equal(usesLocalStorage('localStorage.setItem("k", "v")'), true)
  assert.equal(usesLocalStorage('window.localStorage.getItem("k")'), true)
  assert.equal(usesLocalStorage('// localStorage comment only\nexport const x = 1'), false)
})

test('frontend uses custom Select instead of native <select> elements', () => {
  const files = walkSources(srcDir, ['.tsx'])
  assert.ok(files.length > 10, `expected >10 tsx files, found ${files.length}`)
  const violations = []
  for (const file of files) {
    const rel = path.relative(srcDir, file).split(path.sep).join('/')
    violations.push(...findNativeSelects(fs.readFileSync(file, 'utf8'), rel))
  }
  assert.deepEqual(violations, [], `native <select> found; use the themed Select control from ui/settings.tsx`)
})

test('localStorage access stays within the UI-only allowlist (no fake settings toggles)', () => {
  const files = walkSources(srcDir, ['.ts', '.tsx'])
  const seen = new Set()
  const unexpected = []
  for (const file of files) {
    const rel = path.relative(srcDir, file).split(path.sep).join('/')
    if (!usesLocalStorage(fs.readFileSync(file, 'utf8'), rel)) continue
    if (LOCAL_STORAGE_ALLOWLIST.has(rel)) seen.add(rel)
    else unexpected.push(rel)
  }
  const stale = [...LOCAL_STORAGE_ALLOWLIST].filter((rel) => !seen.has(rel))
  assert.deepEqual(unexpected, [], `unexpected localStorage usage in ${unexpected.join(', ')}; persist settings in backend Go config instead`)
  assert.deepEqual(stale, [], `stale LOCAL_STORAGE_ALLOWLIST entries: ${stale.join(', ')}`)
})
