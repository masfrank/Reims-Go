#!/usr/bin/env node
import { execFileSync } from 'node:child_process'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

export const UPSTREAM_NAME = 'upstream'
export const UPSTREAM_URL = 'https://github.com/Nwflower/Reims-Go.git'
export const UPSTREAM_BRANCH = 'main'
export const UPSTREAM_REF = `${UPSTREAM_NAME}/${UPSTREAM_BRANCH}`

export const VERIFICATION_STEPS = [
  { label: 'debug hygiene check', cmd: 'node', args: ['scripts/debug/check.mjs'] },
  { label: 'ADR index check', cmd: 'node', args: ['scripts/docs/adr-index.mjs', 'check'] },
  { label: 'file size stop-line check', cmd: 'node', args: ['--test', 'frontend/scripts/test-file-size.mjs'] },
  { label: 'upstream sync unit tests', cmd: 'node', args: ['--test', 'scripts/sync-upstream.test.mjs'] },
  { label: 'Go architecture tests', cmd: 'go', args: ['test', './internal/archtest'] },
]

export function parseAheadBehind(raw) {
  const trimmed = String(raw ?? '').trim()
  const match = /^(\d+)\s+(\d+)$/.exec(trimmed)
  if (!match) {
    throw new Error(`Invalid rev-list ahead/behind output: ${JSON.stringify(raw)}`)
  }
  return {
    ahead: Number.parseInt(match[1], 10),
    behind: Number.parseInt(match[2], 10),
  }
}

function normalizeGitPath(filePath) {
  return String(filePath ?? '').trim().replaceAll('\\', '/').replace(/^\.\//, '')
}

export function findConflictHotspots(forkFiles, upstreamFiles) {
  const forkSet = new Set()
  for (const file of forkFiles ?? []) {
    const norm = normalizeGitPath(file)
    if (norm !== '') forkSet.add(norm)
  }
  const hotspots = new Set()
  for (const file of upstreamFiles ?? []) {
    const norm = normalizeGitPath(file)
    if (norm !== '' && forkSet.has(norm)) {
      hotspots.add(norm)
    }
  }
  return [...hotspots].sort((a, b) => a.localeCompare(b))
}

export function formatStatusReport({
  branch,
  headSha,
  upstreamSha,
  ahead,
  behind,
  upstreamFiles = [],
  forkFiles = [],
  hotspots = [],
  dirty = false,
}) {
  const lines = [
    `Branch: ${branch} (${headSha}) vs ${UPSTREAM_REF} (${upstreamSha})`,
    `Divergence: ${ahead} ahead, ${behind} behind`,
    `Changed since merge-base: fork=${forkFiles.length}, upstream=${upstreamFiles.length}`,
    `Working tree: ${dirty ? 'dirty (uncommitted changes present)' : 'clean'}`,
  ]
  if (hotspots.length === 0) {
    lines.push('Conflict hotspots: none')
  } else {
    lines.push(`Conflict hotspots (${hotspots.length}):`)
    for (const file of hotspots) {
      lines.push(`  - ${file}`)
    }
  }
  return lines.join('\n')
}

export function parseCliArgs(argv) {
  const args = [...(argv ?? [])]
  let command = ''
  let noFetch = false
  let noVerify = false
  let allowBranch = false

  for (const token of args) {
    if (token === '-h' || token === '--help') {
      return { command: 'help', noFetch: false, noVerify: false, allowBranch: false }
    }
    if (token.startsWith('-')) {
      if (token === '--no-fetch') {
        noFetch = true
      } else if (token === '--no-verify') {
        noVerify = true
      } else if (token === '--allow-branch') {
        allowBranch = true
      } else {
        throw new Error(`Unknown flag: ${token}`)
      }
      continue
    }
    if (command !== '') {
      throw new Error(`Unexpected argument: ${token}`)
    }
    if (!['init', 'status', 'merge', 'verify'].includes(token)) {
      throw new Error(`Unknown subcommand: ${token}`)
    }
    command = token
  }

  if (command === '') {
    command = 'status'
  }
  if (noVerify && command !== 'merge') {
    throw new Error(`--no-verify is only supported with "merge"`)
  }
  if (allowBranch && command !== 'merge') {
    throw new Error(`--allow-branch is only supported with "merge"`)
  }
  if (noFetch && command !== 'status' && command !== 'merge') {
    throw new Error(`--no-fetch is only supported with "status" and "merge"`)
  }

  return { command, noFetch, noVerify, allowBranch }
}

export function usageText() {
  return [
    'Usage: node scripts/sync-upstream.mjs <command> [options]',
    '',
    'Commands:',
    '  init                 Configure upstream remote (fetch only) and fetch upstream/main',
    '  status               Fetch upstream/main and report divergence + conflict hotspots (default)',
    '  merge                Merge upstream/main into main and run post-merge checks',
    '  verify               Run the post-merge verification checks standalone',
    '',
    'Options:',
    '  --no-fetch           Skip "git fetch upstream main --no-tags" (status, merge)',
    '  --no-verify          Skip post-merge verification suite (merge)',
    '  --allow-branch       Allow merge on a branch other than main (merge)',
    '  -h, --help           Show this help message',
  ].join('\n')
}

function splitNonEmptyLines(raw) {
  return String(raw ?? '')
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line !== '')
}

function ensureUpstreamExists(runner) {
  const remotes = splitNonEmptyLines(runner.git(['remote']))
  if (!remotes.includes(UPSTREAM_NAME)) {
    throw new Error(
      `Upstream remote "${UPSTREAM_NAME}" is not configured. Run: node scripts/sync-upstream.mjs init`,
    )
  }
}

function collectStatusSnapshot(runner) {
  const branch = runner.git(['rev-parse', '--abbrev-ref', 'HEAD']).trim()
  const headSha = runner.git(['rev-parse', '--short', 'HEAD']).trim()
  const upstreamSha = runner.git(['rev-parse', '--short', UPSTREAM_REF]).trim()
  const { ahead, behind } = parseAheadBehind(
    runner.git(['rev-list', '--left-right', '--count', `HEAD...${UPSTREAM_REF}`]),
  )
  const mergeBase = runner.git(['merge-base', 'HEAD', UPSTREAM_REF]).trim()
  const forkFiles = splitNonEmptyLines(runner.git(['diff', '--name-only', `${mergeBase}..HEAD`]))
  const upstreamFiles = splitNonEmptyLines(
    runner.git(['diff', '--name-only', `${mergeBase}..${UPSTREAM_REF}`]),
  )
  const hotspots = findConflictHotspots(forkFiles, upstreamFiles)
  const dirty = runner.git(['status', '--porcelain']).trim() !== ''
  return { branch, headSha, upstreamSha, ahead, behind, forkFiles, upstreamFiles, hotspots, dirty }
}

function runVerifySuite(runner) {
  for (const step of VERIFICATION_STEPS) {
    runner.log(`[sync-upstream] Running ${step.label}: ${step.cmd} ${step.args.join(' ')}`)
    runner.exec(step.cmd, step.args)
  }
  runner.log('[sync-upstream] All verification checks passed.')
}

export function runSyncCommand(parsed, runner) {
  if (parsed.command === 'help') {
    runner.log(usageText())
    return { exitCode: 0 }
  }

  if (parsed.command === 'init') {
    const remotes = splitNonEmptyLines(runner.git(['remote']))
    if (!remotes.includes(UPSTREAM_NAME)) {
      runner.git(['remote', 'add', UPSTREAM_NAME, UPSTREAM_URL])
      runner.log(`[sync-upstream] Added remote ${UPSTREAM_NAME} -> ${UPSTREAM_URL}`)
    } else {
      const currentUrl = runner.git(['remote', 'get-url', UPSTREAM_NAME]).trim()
      if (currentUrl !== UPSTREAM_URL) {
        runner.git(['remote', 'set-url', UPSTREAM_NAME, UPSTREAM_URL])
        runner.log(`[sync-upstream] Updated remote ${UPSTREAM_NAME} -> ${UPSTREAM_URL}`)
      }
    }
    runner.git(['remote', 'set-url', '--push', UPSTREAM_NAME, 'no_push'])
    runner.git(['fetch', UPSTREAM_NAME, UPSTREAM_BRANCH, '--no-tags'])
    runner.log(`[sync-upstream] Configured ${UPSTREAM_NAME} (push disabled) and fetched ${UPSTREAM_REF}.`)
    return { exitCode: 0 }
  }

  if (parsed.command === 'verify') {
    runVerifySuite(runner)
    return { exitCode: 0 }
  }

  ensureUpstreamExists(runner)

  if (parsed.command === 'status') {
    if (!parsed.noFetch) {
      runner.git(['fetch', UPSTREAM_NAME, UPSTREAM_BRANCH, '--no-tags'])
    }
    const snapshot = collectStatusSnapshot(runner)
    runner.log(formatStatusReport(snapshot))
    return { exitCode: 0, snapshot }
  }

  // merge
  const branch = runner.git(['rev-parse', '--abbrev-ref', 'HEAD']).trim()
  if (!parsed.allowBranch && branch !== UPSTREAM_BRANCH) {
    throw new Error(
      `Refusing to merge on branch "${branch}" (expected "${UPSTREAM_BRANCH}"). Switch to "${UPSTREAM_BRANCH}" or pass --allow-branch.`,
    )
  }
  if (runner.git(['status', '--porcelain']).trim() !== '') {
    throw new Error('Working tree has uncommitted changes. Commit, stash, or clean before merging.')
  }
  if (!parsed.noFetch) {
    runner.git(['fetch', UPSTREAM_NAME, UPSTREAM_BRANCH, '--no-tags'])
  }

  const snapshot = collectStatusSnapshot(runner)
  runner.log(formatStatusReport(snapshot))

  if (snapshot.behind === 0) {
    runner.log(`Already up to date with ${UPSTREAM_REF}.`)
    return { exitCode: 0, merged: false, snapshot }
  }

  try {
    runner.git(['merge', '--no-edit', UPSTREAM_REF])
  } catch (mergeErr) {
    let unmerged = []
    try {
      unmerged = splitNonEmptyLines(runner.git(['diff', '--name-only', '--diff-filter=U']))
    } catch (diffErr) {
      runner.error(`[sync-upstream] Failed to inspect unmerged files: ${diffErr.message}`)
    }
    runner.error(`[sync-upstream] Merge of ${UPSTREAM_REF} encountered conflicts: ${mergeErr.message}`)
    if (unmerged.length > 0) {
      runner.error('Conflicted files:')
      for (const file of unmerged) {
        runner.error(`  - ${file}`)
      }
    }
    runner.error(
      [
        'Next steps:',
        '  1. Inspect conflicts with: git status',
        '  2. Resolve conflicts in the listed files',
        '  3. Stage and complete merge: git add <files> && git merge --continue',
        '  4. Run checks: node scripts/sync-upstream.mjs verify',
      ].join('\n'),
    )
    return { exitCode: 1, merged: false, conflict: true, unmerged, snapshot }
  }

  runner.log(`[sync-upstream] Merged ${UPSTREAM_REF} cleanly.`)
  if (!parsed.noVerify) {
    runVerifySuite(runner)
  }
  return { exitCode: 0, merged: true, snapshot }
}

export function createDefaultRunner(repoRoot) {
  return {
    git(args) {
      return execFileSync('git', args, {
        cwd: repoRoot,
        encoding: 'utf8',
        stdio: ['ignore', 'pipe', 'pipe'],
      })
    },
    exec(cmd, args) {
      execFileSync(cmd, args, {
        cwd: repoRoot,
        stdio: 'inherit',
      })
    },
    log(msg) {
      console.log(msg)
    },
    error(msg) {
      console.error(msg)
    },
  }
}

function main(argv) {
  const __dirname = path.dirname(fileURLToPath(import.meta.url))
  const repoRoot = path.resolve(__dirname, '..')
  const parsed = parseCliArgs(argv)
  const result = runSyncCommand(parsed, createDefaultRunner(repoRoot))
  if (result.exitCode !== 0) {
    process.exitCode = result.exitCode
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    main(process.argv.slice(2))
  } catch (err) {
    console.error(`[sync-upstream] ${err.message}`)
    process.exitCode = 1
  }
}
