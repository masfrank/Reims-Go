#!/usr/bin/env node
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
export const DEFAULT_REPO_ROOT = path.resolve(__dirname, '..')

export function sidecarBinaryName(goos = process.platform === 'win32' ? 'windows' : process.platform) {
  return goos === 'windows' ? 'reims-proxy-host.exe' : 'reims-proxy-host'
}

export function defaultOutZipName(rawManifest, goos, goarch) {
  let version = '1.0.0'
  try {
    const manifest = JSON.parse(rawManifest)
    if (manifest && typeof manifest.version === 'string' && manifest.version.trim()) {
      version = manifest.version.trim()
    }
  } catch (err) {
    throw new Error(`Invalid plugin.json manifest: ${err.message}`)
  }
  return `reims.proxy.host-${version}-${goos}-${goarch}.zip`
}

export function buildTargetManifest(rawManifest, goos) {
  const manifest = JSON.parse(rawManifest)
  manifest.entry = {
    ...(manifest.entry || {}),
    sidecar: `bin/${sidecarBinaryName(goos)}`,
  }
  return `${JSON.stringify(manifest, null, 2)}\n`
}

export function parseBuildArgs(argv) {
  const opts = {
    stageOnly: false,
    outZip: '',
    stageDir: '',
    packer: '',
    goos: process.platform === 'win32' ? 'windows' : process.platform,
    goarch: process.arch === 'arm64' ? 'arm64' : 'amd64',
  }
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i]
    if (arg === '--stage-only') {
      opts.stageOnly = true
    } else if (arg === '--out' && i + 1 < argv.length) {
      opts.outZip = argv[++i]
    } else if (arg === '--stage-dir' && i + 1 < argv.length) {
      opts.stageDir = argv[++i]
    } else if (arg === '--packer' && i + 1 < argv.length) {
      opts.packer = argv[++i]
    } else if (arg === '--goos' && i + 1 < argv.length) {
      opts.goos = argv[++i]
    } else if (arg === '--goarch' && i + 1 < argv.length) {
      opts.goarch = argv[++i]
    } else if (arg === '-h' || arg === '--help') {
      opts.help = true
    } else {
      throw new Error(`Unknown argument: ${arg}`)
    }
  }
  return opts
}

function copyTree(srcDir, dstDir) {
  fs.mkdirSync(dstDir, { recursive: true })
  for (const ent of fs.readdirSync(srcDir, { withFileTypes: true })) {
    const src = path.join(srcDir, ent.name)
    const dst = path.join(dstDir, ent.name)
    if (ent.isDirectory()) {
      copyTree(src, dst)
    } else if (ent.name !== 'README.md') {
      fs.copyFileSync(src, dst)
    }
  }
}

export function buildProxyHostPlugin(repoRoot = DEFAULT_REPO_ROOT, opts = parseBuildArgs([])) {
  const srcRoot = path.join(repoRoot, 'plugins', 'proxy-host')
  const runBase = path.join(repoRoot, '.debug', 'runs', 'proxy-host-plugin')
  const stageDir = opts.stageDir ? path.resolve(opts.stageDir) : path.join(runBase, 'stage')
  const manifestRaw = fs.readFileSync(path.join(srcRoot, 'plugin.json'), 'utf8')
  const outZip = opts.outZip ? path.resolve(opts.outZip) : path.join(runBase, defaultOutZipName(manifestRaw, opts.goos, opts.goarch))

  fs.rmSync(stageDir, { recursive: true, force: true })
  copyTree(srcRoot, stageDir)

  fs.writeFileSync(path.join(stageDir, 'plugin.json'), buildTargetManifest(manifestRaw, opts.goos), 'utf8')

  const binPath = path.join(stageDir, 'bin', sidecarBinaryName(opts.goos))
  fs.mkdirSync(path.dirname(binPath), { recursive: true })

  const env = { ...process.env, GOOS: opts.goos, GOARCH: opts.goarch }
  execFileSync('go', ['build', '-trimpath', '-ldflags', '-s -w', '-o', binPath, './cmd/reims-proxy-host'], {
    cwd: repoRoot,
    env,
    stdio: 'inherit',
  })

  if (!opts.stageOnly) {
    fs.mkdirSync(path.dirname(outZip), { recursive: true })
    if (opts.packer) {
      execFileSync(path.resolve(opts.packer), ['plugin', 'pack', '--out', outZip, stageDir], {
        cwd: repoRoot,
        stdio: 'inherit',
      })
    } else {
      execFileSync('go', ['run', '.', 'plugin', 'pack', '--out', outZip, stageDir], {
        cwd: repoRoot,
        stdio: 'inherit',
      })
    }
  }
  return { stageDir, binPath, outZip: opts.stageOnly ? '' : outZip }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const parsed = parseBuildArgs(process.argv.slice(2))
    if (parsed.help) {
      console.log('Usage: node scripts/build-proxy-host-plugin.mjs [--stage-only] [--stage-dir dir] [--out file.zip] [--goos os] [--goarch arch] [--packer exe]')
    } else {
      const res = buildProxyHostPlugin(DEFAULT_REPO_ROOT, parsed)
      console.log(`[proxy-host-plugin] staged=${res.stageDir}${res.outZip ? ` zip=${res.outZip}` : ''}`)
    }
  } catch (err) {
    console.error(`[proxy-host-plugin] ${err.message}`)
    process.exitCode = 1
  }
}
