import test from 'node:test'
import assert from 'node:assert/strict'
import {
  UPSTREAM_NAME,
  UPSTREAM_REF,
  UPSTREAM_URL,
  VERIFICATION_STEPS,
  findConflictHotspots,
  formatStatusReport,
  parseAheadBehind,
  parseCliArgs,
  runSyncCommand,
} from './sync-upstream.mjs'

function makeMockRunner(handlers = {}) {
  const calls = []
  const execCalls = []
  const logs = []
  const errors = []
  const runner = {
    git(args) {
      calls.push(args)
      const key = args.join(' ')
      if (Object.hasOwn(handlers, key)) {
        const val = handlers[key]
        return typeof val === 'function' ? val(args) : val
      }
      throw new Error(`Unexpected git command in mock: git ${key}`)
    },
    exec(cmd, args) {
      execCalls.push([cmd, ...args])
      if (handlers.onExec) {
        handlers.onExec(cmd, args)
      }
    },
    log(msg) {
      logs.push(msg)
    },
    error(msg) {
      errors.push(msg)
    },
  }
  return { runner, calls, execCalls, logs, errors }
}

test('parseAheadBehind parses tab and space counts and rejects malformed input', () => {
  assert.deepEqual(parseAheadBehind('3\t5\n'), { ahead: 3, behind: 5 })
  assert.deepEqual(parseAheadBehind('0 0'), { ahead: 0, behind: 0 })
  assert.throws(() => parseAheadBehind(''), /Invalid rev-list/)
  assert.throws(() => parseAheadBehind('abc 1'), /Invalid rev-list/)
})

test('findConflictHotspots normalizes paths, deduplicates, and sorts overlaps', () => {
  const forkFiles = [
    './internal\\proxybridge\\stack.go',
    'docs/fork-claude-shield.md',
    'internal/app/macos_settings.go',
    'internal/plugin/builtin/builtin.go',
  ]
  const upstreamFiles = [
    'internal/plugin/builtin/builtin.go',
    'internal/app/macos_settings.go',
    'internal/app/macos_settings.go',
    'README.md',
  ]
  assert.deepEqual(findConflictHotspots(forkFiles, upstreamFiles), [
    'internal/app/macos_settings.go',
    'internal/plugin/builtin/builtin.go',
  ])
  assert.deepEqual(findConflictHotspots(['a.go'], ['b.go']), [])
})

test('parseCliArgs handles defaults, subcommands, flags, and rejects invalid arguments', () => {
  assert.deepEqual(parseCliArgs([]), {
    command: 'status',
    noFetch: false,
    noVerify: false,
    allowBranch: false,
  })
  assert.deepEqual(parseCliArgs(['init']), {
    command: 'init',
    noFetch: false,
    noVerify: false,
    allowBranch: false,
  })
  assert.deepEqual(parseCliArgs(['merge', '--no-verify', '--no-fetch', '--allow-branch']), {
    command: 'merge',
    noFetch: true,
    noVerify: true,
    allowBranch: true,
  })
  assert.deepEqual(parseCliArgs(['verify']), {
    command: 'verify',
    noFetch: false,
    noVerify: false,
    allowBranch: false,
  })
  assert.equal(parseCliArgs(['--help']).command, 'help')
  assert.throws(() => parseCliArgs(['bogus']), /Unknown subcommand/)
  assert.throws(() => parseCliArgs(['--unknown']), /Unknown flag/)
  assert.throws(() => parseCliArgs(['status', '--no-verify']), /--no-verify/)
  assert.throws(() => parseCliArgs(['init', '--no-fetch']), /--no-fetch/)
})

test('formatStatusReport renders branch, divergence, dirty state, and hotspots', () => {
  const report = formatStatusReport({
    branch: 'main',
    headSha: 'abc1234',
    upstreamSha: 'def5678',
    ahead: 2,
    behind: 4,
    forkFiles: ['a.go', 'b.go'],
    upstreamFiles: ['b.go', 'c.go', 'd.go'],
    hotspots: ['b.go'],
    dirty: true,
  })
  assert.match(report, /Branch: main \(abc1234\) vs upstream\/main \(def5678\)/)
  assert.match(report, /Divergence: 2 ahead, 4 behind/)
  assert.match(report, /fork=2, upstream=3/)
  assert.match(report, /dirty/)
  assert.match(report, /Conflict hotspots \(1\):\n  - b\.go/)
})

test('runSyncCommand init adds upstream, disables push, and fetches', () => {
  const { runner, calls, logs } = makeMockRunner({
    remote: 'origin\n',
    [`remote add ${UPSTREAM_NAME} ${UPSTREAM_URL}`]: '',
    [`remote set-url --push ${UPSTREAM_NAME} no_push`]: '',
    [`fetch ${UPSTREAM_NAME} main --no-tags`]: '',
  })
  const res = runSyncCommand(parseCliArgs(['init']), runner)
  assert.equal(res.exitCode, 0)
  assert.equal(calls.length, 4)
  assert.ok(logs.some((line) => line.includes('push disabled')))
})

test('runSyncCommand status fails clearly when upstream remote is missing', () => {
  const { runner } = makeMockRunner({ remote: 'origin\n' })
  assert.throws(
    () => runSyncCommand(parseCliArgs(['status']), runner),
    /sync-upstream\.mjs init/,
  )
})

test('runSyncCommand merge refuses dirty tree or non-main branch without --allow-branch', () => {
  const wrongBranch = makeMockRunner({
    remote: 'origin\nupstream\n',
    'rev-parse --abbrev-ref HEAD': 'feature-x\n',
  })
  assert.throws(
    () => runSyncCommand(parseCliArgs(['merge']), wrongBranch.runner),
    /Refusing to merge on branch "feature-x"/,
  )

  const dirtyTree = makeMockRunner({
    remote: 'origin\nupstream\n',
    'rev-parse --abbrev-ref HEAD': 'main\n',
    'status --porcelain': ' M README.md\n',
  })
  assert.throws(
    () => runSyncCommand(parseCliArgs(['merge']), dirtyTree.runner),
    /uncommitted changes/,
  )
})

test('runSyncCommand merge performs clean merge and runs verification suite', () => {
  const { runner, execCalls, logs } = makeMockRunner({
    remote: 'origin\nupstream\n',
    'rev-parse --abbrev-ref HEAD': 'main\n',
    'status --porcelain': '',
    'fetch upstream main --no-tags': '',
    'rev-parse --short HEAD': '1111111\n',
    [`rev-parse --short ${UPSTREAM_REF}`]: '2222222\n',
    [`rev-list --left-right --count HEAD...${UPSTREAM_REF}`]: '1\t2\n',
    [`merge-base HEAD ${UPSTREAM_REF}`]: '0000000\n',
    'diff --name-only 0000000..HEAD': 'docs/fork-claude-shield.md\n',
    [`diff --name-only 0000000..${UPSTREAM_REF}`]: 'README.md\n',
    [`merge --no-edit ${UPSTREAM_REF}`]: 'Merge made\n',
  })

  const res = runSyncCommand(parseCliArgs(['merge']), runner)
  assert.equal(res.exitCode, 0)
  assert.equal(res.merged, true)
  assert.equal(execCalls.length, VERIFICATION_STEPS.length)
  assert.ok(logs.some((line) => line.includes(`Merged ${UPSTREAM_REF} cleanly`)))
})

test('runSyncCommand merge reports conflicted files and guidance on conflict', () => {
  const { runner, execCalls, errors } = makeMockRunner({
    remote: 'origin\nupstream\n',
    'rev-parse --abbrev-ref HEAD': 'main\n',
    'status --porcelain': '',
    'rev-parse --short HEAD': '1111111\n',
    [`rev-parse --short ${UPSTREAM_REF}`]: '2222222\n',
    [`rev-list --left-right --count HEAD...${UPSTREAM_REF}`]: '1\t1\n',
    [`merge-base HEAD ${UPSTREAM_REF}`]: '0000000\n',
    'diff --name-only 0000000..HEAD': 'internal/app/macos_settings.go\n',
    [`diff --name-only 0000000..${UPSTREAM_REF}`]: 'internal/app/macos_settings.go\n',
    [`merge --no-edit ${UPSTREAM_REF}`]: () => {
      throw new Error('CONFLICT (content): Merge conflict in internal/app/macos_settings.go')
    },
    'diff --name-only --diff-filter=U': 'internal/app/macos_settings.go\n',
  })

  const res = runSyncCommand(parseCliArgs(['merge', '--no-fetch']), runner)
  assert.equal(res.exitCode, 1)
  assert.equal(res.conflict, true)
  assert.deepEqual(res.unmerged, ['internal/app/macos_settings.go'])
  assert.equal(execCalls.length, 0)
  assert.ok(errors.some((line) => line.includes('git merge --continue')))
})
