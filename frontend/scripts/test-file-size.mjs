// Enforces the 750-line file stop line (D1) across hand-written frontend and
// repository script sources, with a ratcheting baseline for pre-existing large files.
import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(__dirname, '..', '..')

const MAX_LINES = 750
const SOURCE_EXTS = new Set(['.ts', '.tsx', '.css', '.mjs', '.js', '.cjs'])
const SKIP_DIRS = new Set(['.git', '.debug', 'node_modules', 'dist', 'build', 'wailsjs'])

// Pre-existing files above MAX_LINES. They may not grow past their recorded
// ceiling, and entries must be removed once the file is split below MAX_LINES.
const OVERSIZE_FILES = {
  'frontend/scripts/test-auto-resolution.mjs': 785,
  'frontend/src/styles/app.css': 2145,
  'scripts/ci/pr-review.mjs': 959,
}

function isGeneratedSource(relPath, raw) {
  if (relPath.endsWith('.gen.ts') || relPath.endsWith('.d.ts')) return true
  const head = raw.slice(0, 512)
  return head.includes('Code generated') && head.includes('DO NOT EDIT')
}

function countLines(raw) {
  const norm = raw.replace(/\r\n/g, '\n').replace(/\n$/, '')
  if (norm === '') return 0
  return norm.split('\n').length
}

function walkSources(dir, out = []) {
  if (!fs.existsSync(dir)) return out
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (SKIP_DIRS.has(entry.name)) continue
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) {
      walkSources(full, out)
      continue
    }
    if (!SOURCE_EXTS.has(path.extname(entry.name).toLowerCase())) continue
    out.push(full)
  }
  return out
}

test('hand-written frontend and script files stay within the 750-line stop line', () => {
  const roots = [
    path.join(repoRoot, 'frontend', 'src'),
    path.join(repoRoot, 'frontend', 'scripts'),
    path.join(repoRoot, 'scripts'),
  ]
  const files = roots.flatMap((dir) => walkSources(dir))
  const seen = new Set()
  const violations = []

  for (const full of files) {
    const rel = path.relative(repoRoot, full).replace(/\\/g, '/')
    const raw = fs.readFileSync(full, 'utf8')
    if (isGeneratedSource(rel, raw)) continue

    const lines = countLines(raw)
    if (Object.hasOwn(OVERSIZE_FILES, rel)) {
      seen.add(rel)
      const ceiling = OVERSIZE_FILES[rel]
      if (lines > ceiling) {
        violations.push(`${rel}: ${lines} lines, exceeding recorded ceiling ${ceiling} (stop line ${MAX_LINES})`)
      } else if (lines <= MAX_LINES) {
        violations.push(`${rel}: ${lines} lines (<= ${MAX_LINES}); remove stale entry from OVERSIZE_FILES`)
      }
      continue
    }
    if (lines > MAX_LINES) {
      violations.push(`${rel}: ${lines} lines, over the ${MAX_LINES}-line stop line; split by responsibility`)
    }
  }

  for (const rel of Object.keys(OVERSIZE_FILES)) {
    if (!seen.has(rel)) {
      violations.push(`OVERSIZE_FILES contains missing or generated file ${rel}; remove stale entry`)
    }
  }

  assert.deepEqual(violations, [])
})
